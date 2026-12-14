package svg

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

// Matrix is a 2D affine matrix [a, b, c, d, e, f] mapping (x, y) to (a*x + c*y + e, b*x + d*y + f).
type Matrix [6]float64

// Identity is the 2D identity transformation matrix.
var Identity = Matrix{1.0, 0.0, 0.0, 1.0, 0.0, 0.0}

var (
	numberRE        = regexp.MustCompile(`[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?`)
	anchoredNumberR = regexp.MustCompile(`^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?`)
	transformRE     = regexp.MustCompile(`(matrix|translate|scale|rotate|skewX|skewY)\s*\(([^)]*)\)`)
)

// Mul returns the composition m * n of two 2D affine matrices.
func Mul(m, n Matrix) Matrix {
	return Matrix{
		m[0]*n[0] + m[2]*n[1],
		m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3],
		m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4],
		m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

// Apply transforms point (x, y) by m.
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// ScaleFactor returns the square root of the absolute determinant of m's linear part.
func (m Matrix) ScaleFactor() float64 {
	return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
}

// ParseTransform parses an SVG transform attribute into a Matrix.
func ParseTransform(text string) Matrix {
	m := Identity
	for _, match := range transformRE.FindAllStringSubmatch(text, -1) {
		kind, raw := match[1], match[2]
		nums := numberRE.FindAllString(raw, -1)
		v := make([]float64, 0, len(nums))
		valid := true
		for _, s := range nums {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil || !isFinite(f) {
				valid = false
				break
			}
			v = append(v, f)
		}
		if !valid || len(v) == 0 {
			continue
		}
		var step Matrix
		switch kind {
		case "matrix":
			if len(v) != 6 {
				continue
			}
			step = Matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
		case "translate":
			ty := 0.0
			if len(v) > 1 {
				ty = v[1]
			}
			step = Matrix{1, 0, 0, 1, v[0], ty}
		case "scale":
			sy := v[0]
			if len(v) > 1 {
				sy = v[1]
			}
			step = Matrix{v[0], 0, 0, sy, 0, 0}
		case "rotate":
			a := v[0] * math.Pi / 180.0
			cx, cy := 0.0, 0.0
			if len(v) > 2 {
				cx, cy = v[1], v[2]
			}
			c, s := math.Cos(a), math.Sin(a)
			step = Matrix{c, s, -s, c, cx - c*cx + s*cy, cy - s*cx - c*cy}
		case "skewX":
			t := math.Tan(v[0] * math.Pi / 180.0)
			step = Matrix{1, 0, t, 1, 0, 0}
		case "skewY":
			t := math.Tan(v[0] * math.Pi / 180.0)
			step = Matrix{1, t, 0, 1, 0, 0}
		default:
			continue
		}
		m = Mul(m, step)
	}
	return m
}

// ClipRef pairs a <clipPath> element with the transform from its clipped element to root user space.
type ClipRef struct {
	Clip *Element
	CTM  Matrix
}

// Clips maps each clipped element (and its descendants) to the active ClipRefs in paint order.
type Clips map[*Element][]ClipRef

// SVGReliable reports whether root draws solely via measurable shapes and paint.
// When clips is non-nil, traceable clip-paths on drawn elements are recorded in clips.
func SVGReliable(root *Element, clips Clips) bool {
	styles, err := StylesOf(root)
	if err != nil || !styles.Certain() {
		return false
	}
	ids := root.idMap()
	parents := root.parentMap()
	for _, el := range root.Iter() {
		if !reliableElement(el, styles, ids, parents, root, clips) {
			return false
		}
	}
	return true
}

func reliableElement(el *Element, styles *Styles, ids map[string]*Element, parents map[*Element]*Element, root *Element, clips Clips) bool {
	if el != root && movesGeometry(declarations(el.Attr("style"))) {
		return false
	}
	props, err := propsOf(el, styles)
	if err != nil {
		return false
	}
	for _, key := range [2]string{"mask", "clip-path"} {
		if _, ok := props[key]; !ok {
			if v := el.Attr(key); v != "" {
				props[key] = v
			} else {
				props[key] = "none"
			}
		}
	}
	if strings.TrimSpace(props["mask"]) != "none" {
		return false
	}
	if strings.TrimSpace(props["clip-path"]) == "none" {
		return true
	}
	clipID, ok := firstURLRefID(props["clip-path"])
	var clip *Element
	if ok {
		clip = ids[clipID]
	}
	if clips == nil || clip == nil || el.Local == "use" {
		return false
	}
	chain := []*Element{el}
	for {
		last := chain[len(chain)-1]
		p := parents[last]
		if p == nil || p == root {
			break
		}
		chain = append(chain, p)
	}
	for _, node := range chain {
		if noRenderElements[node.Local] {
			return false
		}
	}
	ctm := Identity
	for i := len(chain) - 1; i >= 0; i-- {
		ctm = Mul(ctm, ParseTransform(chain[i].Attr("transform")))
	}
	for _, node := range el.Iter() {
		clips[node] = append(clips[node], ClipRef{Clip: clip, CTM: ctm})
	}
	return true
}

// Shape holds a drawn SVG element along with its local tag name, CTM to root user space, and cascaded paint state.
type Shape struct {
	Element *Element
	Local   string
	CTM     Matrix
	State   map[string]string
}

// Shapes walks root in paint order, expanding <use> up to MaxUseDepth within the SVGWork budget.
func Shapes(root *Element) ([]Shape, error) {
	ids := root.idMap()
	styles, err := StylesOf(root)
	if err != nil {
		return nil, err
	}
	var found []Shape
	budget := SVGWork

	var walk func(el *Element, ctm Matrix, state map[string]string, depth int) error
	walk = func(el *Element, ctm Matrix, state map[string]string, depth int) error {
		budget--
		if budget < 0 {
			return color.NewSkip("svg-complex")
		}
		if (el.Space != color.SVGNS && el.Space != "") || noRenderElements[el.Local] {
			return nil
		}
		props, err := propsOf(el, styles)
		if err != nil {
			return err
		}
		if props["display"] == "none" || Opacity(props["opacity"]) <= 0 {
			return nil
		}
		nextState := make(map[string]string, len(state)+len(inheritedProps)+1)
		for k, v := range state {
			nextState[k] = v
		}
		for _, key := range inheritedProps {
			if v, ok := props[key]; ok {
				nextState[key] = v
			}
		}
		nextState["opacity"] = strconv.FormatFloat(Opacity(state["opacity"])*Opacity(props["opacity"]), 'g', -1, 64)
		if el != root {
			ctm = Mul(ctm, ParseTransform(el.Attr("transform")))
		}
		if el == root || el.Local == "g" || el.Local == "a" || el.Local == "switch" {
			for _, child := range el.Children {
				if err := walk(child, ctm, nextState, depth); err != nil {
					return err
				}
			}
		} else if el.Local == "use" {
			href := el.Href()
			if strings.HasPrefix(href, "#") {
				if target := ids[href[1:]]; target != nil && depth < MaxUseDepth {
					x, _ := ParseLength(el.Attr("x"))
					y, _ := ParseLength(el.Attr("y"))
					if err := walk(target, Mul(ctm, Matrix{1, 0, 0, 1, x, y}), nextState, depth+1); err != nil {
						return err
					}
				}
			}
		} else {
			found = append(found, Shape{Element: el, Local: el.Local, CTM: ctm, State: nextState})
		}
		return nil
	}

	initState := map[string]string{
		"fill":         "#000",
		"stroke":       "none",
		"stroke-width": "1",
		"visibility":   "visible",
	}
	if err := walk(root, Identity, initState, 0); err != nil {
		return nil, err
	}
	return found, nil
}

// Opacity parses an SVG opacity string (0..1 or percentage), defaulting to 1 when unset or invalid.
func Opacity(value string) float64 {
	text := strings.TrimSpace(value)
	if text == "" {
		return 1.0
	}
	var num float64
	var err error
	if strings.HasSuffix(text, "%") {
		num, err = strconv.ParseFloat(text[:len(text)-1], 64)
		num /= 100.0
	} else {
		num, err = strconv.ParseFloat(text, 64)
	}
	if err != nil || !isFinite(num) {
		return 1.0
	}
	if num < 0 {
		return 0.0
	}
	if num > 1 {
		return 1.0
	}
	return num
}

// Paints reports whether state paints a visible fill and/or stroke.
func Paints(state map[string]string) (filled, stroked bool) {
	vis := state["visibility"]
	if vis == "hidden" || vis == "collapse" || Opacity(state["opacity"]) <= 0 {
		return false, false
	}
	check := func(paint, def, opKey string) bool {
		val, ok := state[paint]
		if !ok {
			val = def
		}
		lower := strings.ToLower(strings.TrimSpace(val))
		return lower != "none" && lower != "transparent" && Opacity(state[opKey]) > 0
	}
	return check("fill", "#000", "fill-opacity"), check("stroke", "none", "stroke-opacity")
}

type pathScanner struct {
	d string
	i int
}

func (s *pathScanner) skip() {
	for s.i < len(s.d) {
		switch s.d[s.i] {
		case ' ', '\t', '\r', '\n', ',':
			s.i++
		default:
			return
		}
	}
}

func (s *pathScanner) command() (byte, bool) {
	s.skip()
	if s.i < len(s.d) {
		c := s.d[s.i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			s.i++
			return c, true
		}
	}
	return 0, false
}

func (s *pathScanner) more() bool {
	s.skip()
	if s.i >= len(s.d) {
		return false
	}
	c := s.d[s.i]
	return (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
}

func (s *pathScanner) number() (float64, error) {
	s.skip()
	loc := anchoredNumberR.FindStringIndex(s.d[s.i:])
	if loc == nil {
		return 0, fmt.Errorf("invalid path number at %q", s.d[s.i:])
	}
	num, err := strconv.ParseFloat(s.d[s.i:s.i+loc[1]], 64)
	if err != nil || !isFinite(num) {
		return 0, fmt.Errorf("invalid path number %q", s.d[s.i:s.i+loc[1]])
	}
	s.i += loc[1]
	return num, nil
}

func (s *pathScanner) flag() (bool, error) {
	s.skip()
	if s.i >= len(s.d) || (s.d[s.i] != '0' && s.d[s.i] != '1') {
		return false, fmt.Errorf("invalid arc flag at %q", s.d[s.i:])
	}
	v := s.d[s.i] == '1'
	s.i++
	return v, nil
}

func bezierExtrema(p [][2]float64) [][2]float64 {
	var ts []float64
	for axis := range 2 {
		if len(p) == 3 {
			den := p[0][axis] - 2*p[1][axis] + p[2][axis]
			if den != 0 {
				ts = append(ts, (p[0][axis]-p[1][axis])/den)
			}
		} else {
			a := -p[0][axis] + 3*p[1][axis] - 3*p[2][axis] + p[3][axis]
			b := 2 * (p[0][axis] - 2*p[1][axis] + p[2][axis])
			c := p[1][axis] - p[0][axis]
			if math.Abs(a) < 1e-12 {
				if b != 0 {
					ts = append(ts, -c/b)
				}
			} else if disc := b*b - 4*a*c; disc >= 0 {
				sq := math.Sqrt(disc)
				ts = append(ts, (-b+sq)/(2*a), (-b-sq)/(2*a))
			}
		}
	}
	var pts [][2]float64
	for _, t := range ts {
		if t > 0 && t < 1 {
			pts = append(pts, bezierAt(p, t))
		}
	}
	return pts
}

func bezierAt(p [][2]float64, t float64) [2]float64 {
	u := 1.0 - t
	if len(p) == 3 {
		w0, w1, w2 := u*u, 2*u*t, t*t
		return [2]float64{
			w0*p[0][0] + w1*p[1][0] + w2*p[2][0],
			w0*p[0][1] + w1*p[1][1] + w2*p[2][1],
		}
	}
	w0, w1, w2, w3 := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return [2]float64{
		w0*p[0][0] + w1*p[1][0] + w2*p[2][0] + w3*p[3][0],
		w0*p[0][1] + w1*p[1][1] + w2*p[2][1] + w3*p[3][1],
	}
}

func arcPoints(x1, y1, rx, ry, phi float64, large, sweep bool, x2, y2 float64) [][2]float64 {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || (x1 == x2 && y1 == y2) {
		return [][2]float64{{x2, y2}}
	}
	rad := phi * math.Pi / 180.0
	cos, sin := math.Cos(rad), math.Sin(rad)
	dx, dy := (x1-x2)/2.0, (y1-y2)/2.0
	xp, yp := cos*dx+sin*dy, -sin*dx+cos*dy
	grow := xp*xp/(rx*rx) + yp*yp/(ry*ry)
	if grow > 1 {
		sq := math.Sqrt(grow)
		rx *= sq
		ry *= sq
	}
	num := rx*rx*ry*ry - rx*rx*yp*yp - ry*ry*xp*xp
	den := rx*rx*yp*yp + ry*ry*xp*xp
	co := 0.0
	if den != 0 {
		co = math.Sqrt(math.Max(0.0, num/den))
	}
	if large == sweep {
		co = -co
	}
	cxp, cyp := co*rx*yp/ry, -co*ry*xp/rx
	cx, cy := cos*cxp-sin*cyp+(x1+x2)/2.0, sin*cxp+cos*cyp+(y1+y2)/2.0
	start := math.Atan2((yp-cyp)/ry, (xp-cxp)/rx)
	turn := math.Atan2((-yp-cyp)/ry, (-xp-cxp)/rx) - start
	if sweep && turn < 0 {
		turn += 2 * math.Pi
	} else if !sweep && turn > 0 {
		turn -= 2 * math.Pi
	}
	pts := make([][2]float64, 0, 24)
	for i := 1; i <= 24; i++ {
		a := start + turn*float64(i)/24.0
		ex, ey := rx*math.Cos(a), ry*math.Sin(a)
		pts = append(pts, [2]float64{cx + ex*cos - ey*sin, cy + ex*sin + ey*cos})
	}
	return pts
}

// PathPoints parses SVG path data d.
// When starts is nil, it returns points whose bounding box equals the drawn extent (including curve extrema).
// When starts is non-nil, it traces sampled outlines and appends the start index of each subpath to *starts.
func PathPoints(d string, starts *[]int) ([][2]float64, error) {
	scan := pathScanner{d: d}
	var points [][2]float64
	var x, y, startX, startY float64
	var control *[2]float64
	var prev byte

	for {
		cmd, hasCmd := scan.command()
		if !hasCmd {
			if !scan.more() {
				break
			}
			return nil, fmt.Errorf("unexpected path token in %q", d)
		}
		relative := cmd >= 'a' && cmd <= 'z'
		upper := cmd
		if relative {
			upper = cmd - ('a' - 'A')
		}
		if upper == 'Z' {
			x, y, control, prev = startX, startY, nil, 'Z'
			continue
		}
		first := true
		for first || scan.more() {
			ox, oy := 0.0, 0.0
			if relative {
				ox, oy = x, y
			}
			pair := func() ([2]float64, error) {
				px, err := scan.number()
				if err != nil {
					return [2]float64{}, err
				}
				py, err := scan.number()
				if err != nil {
					return [2]float64{}, err
				}
				return [2]float64{px + ox, py + oy}, nil
			}
			switch upper {
			case 'M':
				pt, err := pair()
				if err != nil {
					return nil, err
				}
				x, y = pt[0], pt[1]
				if first {
					startX, startY = x, y
					upper = 'L'
					if starts != nil {
						*starts = append(*starts, len(points))
					}
				}
				points = append(points, pt)
				control = nil
			case 'L':
				pt, err := pair()
				if err != nil {
					return nil, err
				}
				x, y = pt[0], pt[1]
				points = append(points, pt)
				control = nil
			case 'H':
				nx, err := scan.number()
				if err != nil {
					return nil, err
				}
				x = nx + ox
				points = append(points, [2]float64{x, y})
				control = nil
			case 'V':
				ny, err := scan.number()
				if err != nil {
					return nil, err
				}
				y = ny + oy
				points = append(points, [2]float64{x, y})
				control = nil
			case 'C', 'S', 'Q', 'T':
				smooth := upper == 'S' || upper == 'T'
				var c1 [2]float64
				if smooth {
					mirrored := false
					if control != nil {
						if upper == 'S' {
							mirrored = prev == 'C' || prev == 'S'
						} else {
							mirrored = prev == 'Q' || prev == 'T'
						}
					}
					if mirrored {
						c1 = [2]float64{2*x - control[0], 2*y - control[1]}
					} else {
						c1 = [2]float64{x, y}
					}
				} else {
					var err error
					c1, err = pair()
					if err != nil {
						return nil, err
					}
				}
				var curve [][2]float64
				var end [2]float64
				if upper == 'C' || upper == 'S' {
					c2, err := pair()
					if err != nil {
						return nil, err
					}
					end, err = pair()
					if err != nil {
						return nil, err
					}
					curve = [][2]float64{{x, y}, c1, c2, end}
					ctrl := c2
					control = &ctrl
				} else {
					var err error
					end, err = pair()
					if err != nil {
						return nil, err
					}
					curve = [][2]float64{{x, y}, c1, end}
					ctrl := c1
					control = &ctrl
				}
				if starts == nil {
					points = append(points, bezierExtrema(curve)...)
					points = append(points, end)
				} else {
					for i := 1; i < CurveSteps; i++ {
						points = append(points, bezierAt(curve, float64(i)/float64(CurveSteps)))
					}
					points = append(points, end)
				}
				x, y = end[0], end[1]
			case 'A':
				rx, err := scan.number()
				if err != nil {
					return nil, err
				}
				ry, err := scan.number()
				if err != nil {
					return nil, err
				}
				phi, err := scan.number()
				if err != nil {
					return nil, err
				}
				large, err := scan.flag()
				if err != nil {
					return nil, err
				}
				sweep, err := scan.flag()
				if err != nil {
					return nil, err
				}
				end, err := pair()
				if err != nil {
					return nil, err
				}
				points = append(points, arcPoints(x, y, rx, ry, phi, large, sweep, end[0], end[1])...)
				x, y = end[0], end[1]
				control = nil
			default:
				return nil, fmt.Errorf("unsupported path command %q", cmd)
			}
			prev = upper
			first = false
		}
	}
	return points, nil
}

func lengthAttr(el *Element, name string, defVal float64, hasDef bool) (float64, bool) {
	val, present := el.LookupAttr(name)
	if !present {
		return defVal, hasDef
	}
	return ParseLength(val)
}

func parsePointsPairs(raw string) [][2]float64 {
	nums := numberRE.FindAllString(raw, -1)
	pairs := make([][2]float64, 0, len(nums)/2)
	for i := 0; i+1 < len(nums); i += 2 {
		x, err1 := strconv.ParseFloat(nums[i], 64)
		y, err2 := strconv.ParseFloat(nums[i+1], 64)
		if err1 != nil || err2 != nil || !isFinite(x) || !isFinite(y) {
			continue
		}
		pairs = append(pairs, [2]float64{x, y})
	}
	return pairs
}

func shapePoints(el *Element, local string) ([][2]float64, bool) {
	switch local {
	case "path":
		pts, err := PathPoints(el.Attr("d"), nil)
		if err != nil {
			return nil, false
		}
		return pts, true
	case "rect", "image":
		x, okX := lengthAttr(el, "x", 0.0, true)
		y, okY := lengthAttr(el, "y", 0.0, true)
		w, okW := lengthAttr(el, "width", 0.0, false)
		h, okH := lengthAttr(el, "height", 0.0, false)
		if !okX || !okY || !okW || !okH {
			return nil, false
		}
		if w > 0 && h > 0 {
			return [][2]float64{{x, y}, {x + w, y + h}}, true
		}
		return nil, true
	case "circle", "ellipse":
		cx, okCX := lengthAttr(el, "cx", 0.0, true)
		cy, okCY := lengthAttr(el, "cy", 0.0, true)
		rAttr := "rx"
		if local == "circle" {
			rAttr = "r"
		}
		rx, okRX := lengthAttr(el, rAttr, 0.0, true)
		ry, okRY := rx, okRX
		if local != "circle" {
			ry, okRY = lengthAttr(el, "ry", 0.0, true)
		}
		if !okCX || !okCY || !okRX || !okRY {
			return nil, false
		}
		if rx <= 0 || ry <= 0 {
			return nil, true
		}
		pts := make([][2]float64, 16)
		for i := range 16 {
			a := float64(i) * math.Pi / 8.0
			pts[i] = [2]float64{cx + rx*math.Cos(a), cy + ry*math.Sin(a)}
		}
		return pts, true
	case "line":
		x1, ok1 := lengthAttr(el, "x1", 0.0, true)
		y1, ok2 := lengthAttr(el, "y1", 0.0, true)
		x2, ok3 := lengthAttr(el, "x2", 0.0, true)
		y2, ok4 := lengthAttr(el, "y2", 0.0, true)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, false
		}
		return [][2]float64{{x1, y1}, {x2, y2}}, true
	case "polyline", "polygon":
		return parsePointsPairs(el.Attr("points")), true
	default:
		return nil, false
	}
}

// ShapeBox computes (x0, y0, x1, y1) of one shape in root user space, stroke included.
// Returns (nil, true) when the shape draws nothing, and (nil, false) when geometry is unknown.
func ShapeBox(el *Element, local string, ctm Matrix, state map[string]string) (*[4]float64, bool) {
	filled, stroked := Paints(state)
	if !filled && !stroked && local != "image" {
		return nil, true
	}
	pts, known := shapePoints(el, local)
	if !known {
		return nil, false
	}
	if len(pts) == 0 {
		return nil, true
	}
	x0, y0 := ctm.Apply(pts[0][0], pts[0][1])
	x1, y1 := x0, y0
	for _, p := range pts[1:] {
		px, py := ctm.Apply(p[0], p[1])
		if px < x0 {
			x0 = px
		}
		if py < y0 {
			y0 = py
		}
		if px > x1 {
			x1 = px
		}
		if py > y1 {
			y1 = py
		}
	}
	pad := 0.0
	if stroked && local != "image" {
		w, _ := ParseLength(state["stroke-width"])
		pad = w / 2.0 * ctm.ScaleFactor()
	}
	box := [4]float64{x0 - pad, y0 - pad, x1 + pad, y1 + pad}
	return &box, true
}

// SVGExtent returns the combined user-space bounding box of all drawn shapes in root,
// or ok=false when the document is empty or contains shapes of unknown extent.
func SVGExtent(root *Element) ([4]float64, bool, error) {
	shapes, err := Shapes(root)
	if err != nil {
		return [4]float64{}, false, err
	}
	var hasBox bool
	var ext [4]float64
	for _, s := range shapes {
		box, known := ShapeBox(s.Element, s.Local, s.CTM, s.State)
		if !known {
			return [4]float64{}, false, nil
		}
		if box == nil {
			continue
		}
		if !hasBox {
			ext = *box
			hasBox = true
		} else {
			ext[0] = math.Min(ext[0], box[0])
			ext[1] = math.Min(ext[1], box[1])
			ext[2] = math.Max(ext[2], box[2])
			ext[3] = math.Max(ext[3], box[3])
		}
	}
	if !hasBox {
		return [4]float64{}, false, nil
	}
	return ext, true, nil
}

// FitGlyph renders root centered on the 64x64 canvas with its longer drawn side spanning size of the canvas.
func FitGlyph(root *Element, size float64, clip bool) (string, error) {
	markups, err := FitGlyphSizes(root, []float64{size}, clip)
	if err != nil {
		return "", err
	}
	return markups[0], nil
}

// FitGlyphSizes renders a glyph at multiple sizes using the same fitted extent and SVG markup.
func FitGlyphSizes(root *Element, sizes []float64, clip bool) ([]string, error) {
	box, share, err := glyphBox(root)
	if err != nil {
		return nil, err
	}
	full := color.Slot{X: 0, Y: 0, Size: color.Canvas}
	content, err := InlineSVG(root, full, clip)
	if err != nil {
		return nil, err
	}
	markups := make([]string, len(sizes))
	for i, size := range sizes {
		scale := glyphScale(size, box, share)
		shiftX := color.Canvas/2.0 - scale*(box[0]+box[2])/2.0
		shiftY := color.Canvas/2.0 - scale*(box[1]+box[3])/2.0
		markups[i] = fmt.Sprintf(`<g transform="translate(%s %s) scale(%s)">%s</g>`, color.Fmt(shiftX), color.Fmt(shiftY), color.Fmt(scale, 6), content)
	}
	return markups, nil
}

// GlyphScale returns how much FitGlyph at size enlarges root's unpadded canvas placement.
func GlyphScale(root *Element, size float64) (float64, error) {
	box, share, err := glyphBox(root)
	if err != nil {
		return 0, err
	}
	return glyphScale(size, box, share), nil
}

func glyphScale(size float64, box [4]float64, share float64) float64 {
	return color.Canvas * size / (math.Max(box[2]-box[0], box[3]-box[1]) * share)
}

func glyphBox(root *Element) ([4]float64, float64, error) {
	full := color.Slot{X: 0, Y: 0, Size: color.Canvas}
	tx, ty, sx, sy, vp, err := ViewportMap(root, full)
	if err != nil {
		return [4]float64{}, 0, err
	}
	vx0, vy0, vx1, vy1 := vp[0], vp[1], vp[0]+vp[2], vp[1]+vp[3]
	extent, ok, err := SVGExtent(root)
	if err != nil {
		return [4]float64{}, 0, err
	}
	box, share := [4]float64{vx0, vy0, vx1, vy1}, color.GlyphGuess
	if ok {
		x0 := math.Max(vx0, tx+sx*extent[0])
		y0 := math.Max(vy0, ty+sy*extent[1])
		x1 := math.Min(vx1, tx+sx*extent[2])
		y1 := math.Min(vy1, ty+sy*extent[3])
		if x1 > x0 && y1 > y0 {
			box = [4]float64{x0, y0, x1, y1}
			share = 1.0
		}
	}
	return box, share, nil
}

// Outlines traces one SVG shape into (subpath rings, closed, ok) in the shape's own user space.
func Outlines(el *Element, local string) ([][][2]float64, bool, bool) {
	if el == nil {
		return nil, false, false
	}
	switch local {
	case "path":
		var starts []int
		pts, err := PathPoints(el.Attr("d"), &starts)
		if err != nil {
			return nil, false, false
		}
		rings := make([][][2]float64, len(starts))
		for i, a := range starts {
			b := len(pts)
			if i+1 < len(starts) {
				b = starts[i+1]
			}
			rings[i] = pts[a:b]
		}
		return rings, true, true
	case "rect", "image":
		x, okX := lengthAttr(el, "x", 0.0, true)
		y, okY := lengthAttr(el, "y", 0.0, true)
		w, okW := lengthAttr(el, "width", 0.0, false)
		h, okH := lengthAttr(el, "height", 0.0, false)
		if !okX || !okY || !okW || !okH || w <= 0 || h <= 0 {
			return nil, false, false
		}
		rx, hasRX := lengthAttr(el, "rx", 0.0, false)
		ry, hasRY := lengthAttr(el, "ry", 0.0, false)
		if !hasRX {
			rx = ry
		}
		if !hasRY {
			ry = rx
		}
		rx = math.Min(rx, w/2.0)
		ry = math.Min(ry, h/2.0)
		if local == "image" || rx <= 0 || ry <= 0 {
			return [][][2]float64{{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}}, true, true
		}
		corners := [4][3]float64{
			{x + w - rx, y + ry, -90},
			{x + w - rx, y + h - ry, 0},
			{x + rx, y + h - ry, 90},
			{x + rx, y + ry, 180},
		}
		ring := make([][2]float64, 0, 28)
		for _, c := range corners {
			for k := range 7 {
				a := (c[2] + float64(15*k)) * math.Pi / 180.0
				ring = append(ring, [2]float64{c[0] + rx*math.Cos(a), c[1] + ry*math.Sin(a)})
			}
		}
		return [][][2]float64{ring}, true, true
	case "circle", "ellipse":
		cx, okCX := lengthAttr(el, "cx", 0.0, true)
		cy, okCY := lengthAttr(el, "cy", 0.0, true)
		rAttr := "rx"
		if local == "circle" {
			rAttr = "r"
		}
		rx, okRX := lengthAttr(el, rAttr, 0.0, true)
		ry, okRY := rx, okRX
		if local != "circle" {
			ry, okRY = lengthAttr(el, "ry", 0.0, true)
		}
		if !okCX || !okCY || !okRX || !okRY || rx <= 0 || ry <= 0 {
			return nil, false, false
		}
		ring := make([][2]float64, 48)
		for k := range 48 {
			a := float64(k) * math.Pi / 24.0
			ring[k] = [2]float64{cx + rx*math.Cos(a), cy + ry*math.Sin(a)}
		}
		return [][][2]float64{ring}, true, true
	case "line":
		x1, ok1 := lengthAttr(el, "x1", 0.0, true)
		y1, ok2 := lengthAttr(el, "y1", 0.0, true)
		x2, ok3 := lengthAttr(el, "x2", 0.0, true)
		y2, ok4 := lengthAttr(el, "y2", 0.0, true)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, false, false
		}
		return [][][2]float64{{{x1, y1}, {x2, y2}}}, false, true
	case "polyline", "polygon":
		return [][][2]float64{parsePointsPairs(el.Attr("points"))}, local == "polygon", true
	default:
		return nil, false, false
	}
}

// MarkupOutlines parses a single SVG element snippet and returns its outlines and closed flag.
func MarkupOutlines(markup string) ([][][2]float64, bool, error) {
	el, err := parseXML([]byte(markup))
	if err != nil {
		return nil, false, err
	}
	rings, closed, ok := Outlines(el, el.Local)
	if !ok {
		return nil, false, errors.New("unknown outline shape: " + el.Local)
	}
	return rings, closed, nil
}
