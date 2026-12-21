package svg

import (
	"encoding/base64"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

var (
	cssPaintRE          = regexp.MustCompile(`(?i)((?:fill|stroke|color|stop-color|flood-color|lighting-color)\s*:\s*)([^;}!]*)`)
	cssContextOpacityRE = regexp.MustCompile(`(?i)((?:fill-opacity|stroke-opacity)\s*:\s*)context-(?:fill|stroke)-opacity`)
	currentColorRE      = regexp.MustCompile(`(?i)(?:currentcolor|context-fill|context-stroke)`)
	contextOpacityRE    = regexp.MustCompile(`(?i)context-(?:fill|stroke)-opacity`)

	xpmNamed = map[string][3]uint8{
		"black":   {0, 0, 0},
		"white":   {255, 255, 255},
		"red":     {255, 0, 0},
		"green":   {0, 255, 0},
		"blue":    {0, 0, 255},
		"yellow":  {255, 255, 0},
		"cyan":    {0, 255, 255},
		"magenta": {255, 0, 255},
		"gray":    {190, 190, 190},
		"grey":    {190, 190, 190},
	}
)

func replaceCSSPaint(css string) string {
	var b strings.Builder
	last := 0
	changed := false
	for pos := 0; pos < len(css); {
		m := cssPaintRE.FindStringSubmatchIndex(css[pos:])
		if m == nil {
			break
		}
		matchStart := pos + m[0]
		matchEnd := pos + m[1]
		if matchStart > 0 {
			prev, _ := utf8.DecodeLastRuneInString(css[:matchStart])
			if prev == '_' || prev == '-' || unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				pos = matchStart + 1
				continue
			}
		}
		prefix := css[pos+m[2] : pos+m[3]]
		value := strings.TrimSpace(css[pos+m[4] : pos+m[5]])
		_, isSolid := SolidRGB(value)
		if strings.EqualFold(value, "currentcolor") ||
			strings.EqualFold(value, "context-fill") ||
			strings.EqualFold(value, "context-stroke") ||
			isSolid {
			b.WriteString(css[last:matchStart])
			b.WriteString(prefix)
			b.WriteString("#000")
			last = matchEnd
			changed = true
		}
		pos = matchEnd
	}
	out := css
	if changed {
		b.WriteString(css[last:])
		out = b.String()
	}
	return cssContextOpacityRE.ReplaceAllString(out, "${1}1")
}

var (
	cssContextPaintRE = regexp.MustCompile(`(?i)((?:fill|stroke|color|stop-color|flood-color|lighting-color)\s*:\s*)context-(?:fill|stroke)`)
	contextPaintRE    = regexp.MustCompile(`(?i)context-(?:fill|stroke)`)
)

func replaceCSSContextPaint(css string) string {
	out := cssContextPaintRE.ReplaceAllString(css, "${1}#000")
	return cssContextOpacityRE.ReplaceAllString(out, "${1}1")
}

func isPaintAttr(name string) bool {
	switch strings.ToLower(name) {
	case "fill", "stroke", "color", "stop-color", "flood-color", "lighting-color",
		"fill-opacity", "stroke-opacity", "stop-opacity", "flood-opacity", "opacity",
		"style":
		return true
	default:
		return false
	}
}

// NormalizeContextPaint rewrites Mozilla-proprietary context-fill/stroke and context-*-opacity values to #000 and 1.
func NormalizeContextPaint(root *Element) *Element {
	changed := false
	for _, el := range root.Iter() {
		if el.Local == "style" {
			css := el.IterText()
			replaced := replaceCSSContextPaint(css)
			if replaced != css {
				el.Children = nil
				el.Text = replaced
				changed = true
			}
		}
		for i := range el.Attrs {
			if !isPaintAttr(el.Attrs[i].Name) {
				continue
			}
			if !strings.Contains(strings.ToLower(el.Attrs[i].Value), "context-") {
				continue
			}
			var val string
			if strings.EqualFold(el.Attrs[i].Name, "style") {
				val = replaceCSSContextPaint(el.Attrs[i].Value)
			} else {
				val = contextOpacityRE.ReplaceAllString(el.Attrs[i].Value, "1")
				val = contextPaintRE.ReplaceAllString(val, "#000")
			}
			if val != el.Attrs[i].Value {
				el.Attrs[i].Value = val
				changed = true
			}
		}
	}
	if changed {
		root.invalidateStyles()
	}
	return root
}

// CleanSymbolic converts currentColor, Mozilla context-fill/stroke, and stylesheet paint colors in root to solid black (#000).
func CleanSymbolic(root *Element) *Element {
	for _, el := range root.Iter() {
		if el.Local == "style" {
			css := el.IterText()
			el.Children = nil
			el.Text = replaceCSSPaint(css)
		}
		for i := range el.Attrs {
			if !isPaintAttr(el.Attrs[i].Name) {
				continue
			}
			lower := strings.ToLower(el.Attrs[i].Value)
			if !strings.Contains(lower, "currentcolor") && !strings.Contains(lower, "context-") {
				continue
			}
			if strings.EqualFold(el.Attrs[i].Name, "style") {
				el.Attrs[i].Value = replaceCSSPaint(el.Attrs[i].Value)
			} else {
				val := contextOpacityRE.ReplaceAllString(el.Attrs[i].Value, "1")
				val = currentColorRE.ReplaceAllString(val, "#000")
				el.Attrs[i].Value = val
			}
		}
	}
	root.invalidateStyles()
	return root
}

// SolidRGB parses a single solid CSS/SVG paint color (hex, rgb(...), or basic named colors).
func SolidRGB(value string) ([3]uint8, bool) {
	text := strings.ToLower(strings.TrimSpace(value))
	if text == "" {
		return [3]uint8{}, false
	}
	if strings.HasPrefix(text, "rgb(") {
		nums := numberRE.FindAllString(text, -1)
		if len(nums) < 3 {
			return [3]uint8{}, false
		}
		scale := 1.0
		if strings.Contains(text, "%") {
			scale = 2.55
		}
		var out [3]uint8
		for i := range 3 {
			f, err := strconv.ParseFloat(nums[i], 64)
			if err != nil || !isFinite(f) {
				return [3]uint8{}, false
			}
			v := int(math.RoundToEven(f * scale))
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			out[i] = uint8(v)
		}
		return out, true
	}
	if rgb, ok := xpmNamed[text]; ok {
		return rgb, true
	}
	rgb, err := color.ParseHex(text)
	if err != nil {
		return [3]uint8{}, false
	}
	return rgb, true
}

// ReferencedIDs returns every element ID referenced by href, xlink:href, or url(#id) across root.
func ReferencedIDs(root *Element) map[string]bool {
	found := make(map[string]bool)
	for _, el := range root.Iter() {
		if href := el.Href(); strings.HasPrefix(href, "#") {
			found[href[1:]] = true
		}
		for _, a := range el.Attrs {
			for _, id := range findURLRefIDs(a.Value) {
				found[id] = true
			}
		}
		if el.Local == "style" {
			for _, id := range findURLRefIDs(el.IterText()) {
				found[id] = true
			}
		}
	}
	return found
}

// StripSVGPlate removes a solid backing plate (first drawn rect/circle/ellipse covering >= PlateCover of canvas)
// when more art follows and removing it breaks no references or non-rendered containers.
func StripSVGPlate(root *Element) (bool, error) {
	canvas, hasCanvas := DocumentBox(root)
	shapes, err := Shapes(root)
	if err != nil {
		return false, err
	}
	if !hasCanvas {
		return false, nil
	}
	type drawnShape struct {
		shape Shape
		box   *[4]float64
		known bool
	}
	var drawn []drawnShape
	for _, s := range shapes {
		box, known := ShapeBox(s.Element, s.Local, s.CTM, s.State)
		if box != nil || !known {
			drawn = append(drawn, drawnShape{shape: s, box: box, known: known})
		}
	}
	if len(drawn) < 2 {
		return false, nil
	}
	first := drawn[0]
	local := first.shape.Local
	if (local != "rect" && local != "circle" && local != "ellipse") || first.box == nil || !first.known {
		return false, nil
	}
	if _, ok := SolidRGB(first.shape.State["fill"]); !ok {
		return false, nil
	}
	w := math.Min(first.box[2], canvas[2]) - math.Max(first.box[0], canvas[0])
	h := math.Min(first.box[3], canvas[3]) - math.Max(first.box[1], canvas[1])
	area := (canvas[2] - canvas[0]) * (canvas[3] - canvas[1])
	if w <= 0 || h <= 0 || w*h < color.PlateCover*area {
		return false, nil
	}
	parents := root.parentMap()
	referenced := ReferencedIDs(root)
	node := first.shape.Element
	for node != root {
		parent := parents[node]
		if parent == nil || referenced[node.Attr("id")] || noRenderElements[parent.Local] {
			return false, nil
		}
		node = parent
	}
	removeChild(parents[first.shape.Element], first.shape.Element)
	return true, nil
}

// PaintColors resolves a paint string to its sRGB color list (plain color, gradient stops, or pattern tiles).
func PaintColors(value string, ids map[string]*Element) [][3]uint8 {
	refID, isURL := firstURLRefID(value)
	if !isURL {
		rgb, ok := SolidRGB(value)
		if !ok {
			return nil
		}
		return [][3]uint8{rgb}
	}
	target := ids[refID]
	seen := make(map[*Element]bool)
	for target != nil && len(target.Children) == 0 && !seen[target] {
		seen[target] = true
		href := target.Href()
		if strings.HasPrefix(href, "#") {
			target = ids[href[1:]]
		} else {
			target = nil
		}
	}
	if target == nil {
		return nil
	}
	var colors [][3]uint8
	for _, el := range target.Iter() {
		props, _ := propsOf(el, nil)
		for _, paint := range [3]string{el.Attr("stop-color"), props["stop-color"], props["fill"]} {
			if rgb, ok := SolidRGB(paint); ok {
				colors = append(colors, rgb)
			}
		}
	}
	return colors
}

// SVGTones returns weighted paint luminances across all drawn shapes in root.
func SVGTones(root *Element, outlines bool) ([]raster.Tone, error) {
	paints, err := svgPaints(root, outlines)
	if err != nil {
		return nil, err
	}
	tones := make([]raster.Tone, len(paints))
	for i, p := range paints {
		tones[i] = raster.Tone{Luma: color.Luma(p.rgb), Weight: p.weight}
	}
	return tones, nil
}

type paintTone struct {
	rgb    [3]uint8
	weight float64
}

// svgPaints returns each drawn shape's paint colors with their weights.
func svgPaints(root *Element, outlines bool) ([]paintTone, error) {
	ids := root.idMap()
	canvas, hasCanvas := DocumentBox(root)
	shapes, err := Shapes(root)
	if err != nil {
		return nil, err
	}
	var paints []paintTone
	for _, s := range shapes {
		box, known := ShapeBox(s.Element, s.Local, s.CTM, s.State)
		area := 0.0
		if known && box != nil && hasCanvas {
			w := math.Min(box[2], canvas[2]) - math.Max(box[0], canvas[0])
			h := math.Min(box[3], canvas[3]) - math.Max(box[1], canvas[1])
			area = math.Max(0.0, w) * math.Max(0.0, h)
		}
		filled, stroked := Paints(s.State)
		specs := [2]struct {
			key   string
			on    bool
			opKey string
		}{
			{"fill", filled, "fill-opacity"},
			{"stroke", stroked, "stroke-opacity"},
		}
		for _, sp := range specs {
			if !sp.on {
				continue
			}
			colors := PaintColors(s.State[sp.key], ids)
			painted := area
			if outlines && sp.key == "stroke" && known && box != nil {
				strokeW, okW := ParseLength(s.State["stroke-width"])
				if !okW || strokeW == 0 {
					strokeW = 1.0
				}
				painted = math.Min(area, 2.0*(box[2]-box[0]+box[3]-box[1])*strokeW*s.CTM.ScaleFactor())
			}
			count := len(colors)
			if count < 1 {
				count = 1
			}
			weight := painted * Opacity(s.State["opacity"]) * Opacity(s.State[sp.opKey]) / float64(count)
			for _, rgb := range colors {
				paints = append(paints, paintTone{rgb: rgb, weight: weight})
			}
		}
	}
	return paints, nil
}

// SVGTint selects the monochrome glyph tint mode ("solid", "luma-holes", or "depth") and feColorMatrix alpha row for root.
func SVGTint(root *Element) (string, [5]float64, error) {
	paints, err := svgPaints(root, false)
	if err != nil {
		return "", [5]float64{}, err
	}
	tones := make([]raster.Tone, len(paints))
	lumas := make([]float64, len(paints))
	for i, p := range paints {
		tones[i] = raster.Tone{Luma: color.Luma(p.rgb), Weight: p.weight}
		lumas[i] = tones[i].Luma
	}
	slices.Sort(lumas)
	lumas = slices.Compact(lumas)
	if len(lumas) == 0 || lumas[len(lumas)-1]-lumas[0] < color.ToneSpread {
		return "solid", color.SolidAlpha, nil
	}
	gapIdx := 0
	maxGap := -1.0
	for i := 0; i < len(lumas)-1; i++ {
		if g := lumas[i+1] - lumas[i]; g > maxGap {
			maxGap = g
			gapIdx = i
		}
	}
	low, high := lumas[gapIdx], lumas[gapIdx+1]
	cut := (low + high) / 2.0
	// Lightness does not separate a logo whose parts differ in hue on both sides of the cut.
	if splitsHues(paints, cut) {
		return "solid", color.SolidAlpha, nil
	}
	k := math.Max(color.TintRampMin, 2.0/(high-low))
	var dark, light float64
	for _, t := range tones {
		if t.Luma < cut {
			dark += t.Weight
		} else if t.Luma > cut {
			light += t.Weight
		}
	}
	w0, w1, w2 := 0.2126*k, 0.7152*k, 0.0722*k
	if dark >= light {
		return "luma-holes", [5]float64{-w0, -w1, -w2, k * cut, 0.0}, nil
	}
	return "depth", [5]float64{w0, w1, w2, -k * cut, 0.0}, nil
}

// splitsHues reports whether the chromatic paints darker and lighter than cut each span TintHueSpread of hue.
func splitsHues(paints []paintTone, cut float64) bool {
	var sides [2][]float64
	for _, p := range paints {
		lab := color.RGBToLab(p.rgb)
		if math.Hypot(lab[1], lab[2]) < color.TintHueChroma {
			continue
		}
		side := 0
		if color.Luma(p.rgb) > cut {
			side = 1
		}
		sides[side] = append(sides[side], math.Atan2(lab[2], lab[1])*180/math.Pi)
	}
	// spread is the narrowest arc of the hue circle holding every hue.
	spread := func(hues []float64) float64 {
		if len(hues) < 2 {
			return 0
		}
		slices.Sort(hues)
		gap := hues[0] + 360 - hues[len(hues)-1]
		for i := 1; i < len(hues); i++ {
			gap = max(gap, hues[i]-hues[i-1])
		}
		return 360 - gap
	}
	return spread(sides[0]) >= color.TintHueSpread && spread(sides[1]) >= color.TintHueSpread
}

// ToneLevels returns (low, body, high) weighted luminance percentiles at TintLevels and the median.
func ToneLevels(tones []raster.Tone) ([3]float64, bool) {
	ranked := make([]raster.Tone, 0, len(tones))
	total := 0.0
	for _, t := range tones {
		if t.Weight > 0 {
			ranked = append(ranked, t)
			total += t.Weight
		}
	}
	if len(ranked) == 0 || total <= 0 {
		return [3]float64{}, false
	}
	slices.SortFunc(ranked, func(a, b raster.Tone) int {
		if a.Luma < b.Luma {
			return -1
		}
		if a.Luma > b.Luma {
			return 1
		}
		if a.Weight < b.Weight {
			return -1
		}
		if a.Weight > b.Weight {
			return 1
		}
		return 0
	})
	at := func(share float64) float64 {
		seen := 0.0
		target := share * total
		for _, t := range ranked {
			seen += t.Weight
			if seen >= target {
				return t.Luma
			}
		}
		return ranked[len(ranked)-1].Luma
	}
	return [3]float64{at(color.TintLevels[0]), at(0.5), at(color.TintLevels[1])}, true
}

// CutoutMarkup returns a masked <rect> painted in colorHex using the PNG at absolute path as its alpha mask.
func CutoutMarkup(path string, size float64, colorHex string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", color.NewSkip("cutout-unreadable")
	}
	data, err := raster.ReadSource(path)
	if err != nil {
		return "", color.NewSkip("cutout-unreadable")
	}
	w, h, err := raster.PNGCheck(data)
	if err != nil {
		return "", err
	}
	return NewCutoutMask(data, w, h).Markup(size, colorHex), nil
}

// CutoutMask holds an encoded PNG and its dimensions for reuse across slots.
type CutoutMask struct {
	encoded       string
	width, height int
}

// NewCutoutMask encodes an already validated PNG as a luminance mask.
func NewCutoutMask(data []byte, w, h int) CutoutMask {
	return CutoutMask{encoded: base64.StdEncoding.EncodeToString(data), width: w, height: h}
}

// Markup paints the mask as a single-color glyph at size.
func (m CutoutMask) Markup(size float64, colorHex string) string {
	side := color.Canvas * size / (1.0 - 2.0*color.CutoutMargin)
	maxSide := float64(max(m.width, m.height))
	fw, fh := side*float64(m.width)/maxSide, side*float64(m.height)/maxSide
	x := color.Fmt((color.Canvas - fw) / 2.0)
	y := color.Fmt((color.Canvas - fh) / 2.0)
	ws, hs := color.Fmt(fw), color.Fmt(fh)
	return fmt.Sprintf(
		`<mask id="%s" maskUnits="userSpaceOnUse" x="%s" y="%s" width="%s" height="%s">`+
			`<image x="%s" y="%s" width="%s" height="%s" preserveAspectRatio="none" `+
			`xlink:href="data:image/png;base64,%s"/></mask>`+
			`<rect x="%s" y="%s" width="%s" height="%s" fill="%s" mask="url(#%s)"/>`,
		color.CutID, x, y, ws, hs, x, y, ws, hs, m.encoded, x, y, ws, hs, color.EscAttr(colorHex), color.CutID,
	)
}

func clampGridBound(v float64, ceil bool, n int) int {
	if v <= 0 {
		return 0
	}
	if v >= float64(n) {
		return n
	}
	if ceil {
		return min(n, max(0, int(math.Ceil(v))))
	}
	return min(n, max(0, int(math.Floor(v))))
}

// FillCells returns cell indices of an n-by-n grid enclosed by rings using nonzero or evenodd winding.
func FillCells(rings [][][2]float64, n int, evenodd bool) []int {
	type crossing struct {
		x    float64
		turn int
	}
	crossings := make(map[int][]crossing)
	for _, ring := range rings {
		m := len(ring)
		for i := range m {
			p0, p1 := ring[i], ring[(i+1)%m]
			x0, y0, x1, y1 := p0[0], p0[1], p1[0], p1[1]
			if y0 == y1 || !isFinite(x0) || !isFinite(y0) || !isFinite(x1) || !isFinite(y1) {
				continue
			}
			first := clampGridBound(math.Min(y0, y1)-0.5, true, n)
			last := clampGridBound(math.Max(y0, y1)-0.5, true, n)
			turn := -1
			if y1 > y0 {
				turn = 1
			}
			for row := first; row < last; row++ {
				x := x0 + (float64(row)+0.5-y0)*(x1-x0)/(y1-y0)
				crossings[row] = append(crossings[row], crossing{x: x, turn: turn})
			}
		}
	}
	var cells []int
	for row, found := range crossings {
		if len(found) < 2 {
			continue
		}
		slices.SortFunc(found, func(a, b crossing) int {
			if a.x < b.x {
				return -1
			}
			if a.x > b.x {
				return 1
			}
			if a.turn < b.turn {
				return -1
			}
			if a.turn > b.turn {
				return 1
			}
			return 0
		})
		winding := 0
		for i := 0; i < len(found)-1; i++ {
			winding += found[i].turn
			inside := winding != 0
			if evenodd {
				inside = winding%2 != 0
			}
			if inside {
				c0 := clampGridBound(found[i].x-0.5, true, n)
				c1 := clampGridBound(found[i+1].x-0.5, true, n)
				base := row * n
				for col := c0; col < c1; col++ {
					cells = append(cells, base+col)
				}
			}
		}
	}
	return cells
}

// StrokeCells returns the set of n-by-n grid cell indices whose centers lie within half of rings' segments.
func StrokeCells(rings [][][2]float64, closed bool, half float64, n int) map[int]bool {
	cells := make(map[int]bool)
	half = math.Max(half, 0.5)
	for _, ring := range rings {
		m := len(ring)
		if m == 0 {
			continue
		}
		limit := m - 1
		if closed {
			limit = m
		}
		for i := range limit {
			p0, p1 := ring[i], ring[(i+1)%m]
			x0, y0, x1, y1 := p0[0], p0[1], p1[0], p1[1]
			if !isFinite(x0) || !isFinite(y0) || !isFinite(x1) || !isFinite(y1) {
				continue
			}
			dx, dy := x1-x0, y1-y0
			span := dx*dx + dy*dy
			r0 := clampGridBound(math.Min(y0, y1)-half, false, n)
			r1 := clampGridBound(math.Max(y0, y1)+half, true, n)
			c0 := clampGridBound(math.Min(x0, x1)-half, false, n)
			c1 := clampGridBound(math.Max(x0, x1)+half, true, n)
			for row := r0; row < r1; row++ {
				py := float64(row) + 0.5
				base := row * n
				for col := c0; col < c1; col++ {
					px := float64(col) + 0.5
					t := 0.0
					if span != 0 {
						t = math.Max(0.0, math.Min(1.0, ((px-x0)*dx+(py-y0)*dy)/span))
					}
					if math.Hypot(px-x0-t*dx, py-y0-t*dy) <= half {
						cells[base+col] = true
					}
				}
			}
		}
	}
	return cells
}

// GridWork estimates the cell visits FillCells (half==0) or StrokeCells performs on an n-by-n grid.
func GridWork(rings [][][2]float64, half float64, n int) int {
	work := 0
	fn := float64(n)
	for _, ring := range rings {
		m := len(ring)
		for i := range m {
			p0, p1 := ring[i], ring[(i+1)%m]
			x0, y0, x1, y1 := p0[0], p0[1], p1[0], p1[1]
			if !isFinite(x0) || !isFinite(y0) || !isFinite(x1) || !isFinite(y1) {
				continue
			}
			rowsSpan := math.Min(fn, math.Max(y0, y1)+half+1) - math.Max(0, math.Min(y0, y1)-half-1)
			rows := 0
			if rowsSpan > 0 {
				rows = int(math.Ceil(rowsSpan))
			}
			cols := 1
			if half != 0 {
				colsSpan := math.Min(fn, math.Max(x0, x1)+half+1) - math.Max(0, math.Min(x0, x1)-half-1)
				if colsSpan > 1 {
					cols = int(math.Ceil(colsSpan))
				}
			}
			work += 1 + rows*cols
		}
	}
	return work
}

func transformRings(rings [][][2]float64, m Matrix) [][][2]float64 {
	out := make([][][2]float64, len(rings))
	for i, ring := range rings {
		tr := make([][2]float64, len(ring))
		for j, pt := range ring {
			px, py := m.Apply(pt[0], pt[1])
			tr[j] = [2]float64{px, py}
		}
		out[i] = tr
	}
	return out
}

// ClipCells returns the set of n-by-n grid cells kept by clipPath, or nil when clipPath cannot be traced.
// A <use> child is traced through to the shape it shows, resolved in ids.
func ClipCells(clip *Element, ids map[string]*Element, matrix Matrix, n int) map[int]bool {
	if clip == nil || clip.Attr("clipPathUnits") == "objectBoundingBox" {
		return nil
	}
	clipRule := func(el *Element) string {
		rule := declarations(el.Attr("style"))["clip-rule"]
		if rule == "" {
			rule = el.Attr("clip-rule")
		}
		return strings.TrimSpace(rule)
	}
	base := Mul(matrix, ParseTransform(clip.Attr("transform")))
	baseRule := clipRule(clip)
	cells := make(map[int]bool)
	for _, child := range clip.Children {
		if dropElements[child.Local] {
			continue
		}
		node := child
		m := Mul(base, ParseTransform(node.Attr("transform")))
		rule := baseRule
		for depth := 0; ; depth++ {
			if r := clipRule(node); r != "" && r != "inherit" {
				rule = r
			}
			if node.Local != "use" {
				break
			}
			href := node.Href()
			if depth >= MaxUseDepth || !strings.HasPrefix(href, "#") || ids[href[1:]] == nil {
				return nil
			}
			x, _ := ParseLength(node.Attr("x"))
			y, _ := ParseLength(node.Attr("y"))
			node = ids[href[1:]]
			m = Mul(Mul(m, Matrix{1, 0, 0, 1, x, y}), ParseTransform(node.Attr("transform")))
		}
		if node.Local == "image" || node.Local == "line" {
			return nil
		}
		rings, _, ok := Outlines(node, node.Local)
		if !ok {
			return nil
		}
		for _, c := range FillCells(transformRings(rings, m), n, rule == "evenodd") {
			cells[c] = true
		}
	}
	return cells
}

// SVGGrid renders root onto an InkGrid matching unpadded InlineSVG placement.
func SVGGrid(root *Element) (*raster.InkGrid, error) {
	grid := raster.NewInkGrid(raster.InkGridSize)
	clips := make(Clips)
	grid.Reliable = SVGReliable(root, clips)

	type clipCacheKey struct {
		clip *Element
		ctm  Matrix
	}
	kept := make(map[clipCacheKey]map[int]bool)
	n := grid.N
	k := float64(n) / color.Canvas

	full := color.Slot{X: 0, Y: 0, Size: color.Canvas}
	tx, ty, sx, sy, vp, err := ViewportMap(root, full)
	if err != nil {
		return nil, err
	}
	place := Matrix{sx * k, 0, 0, sy * k, tx * k, ty * k}
	clipBox := [4]float64{vp[0]*k - 0.5, vp[1]*k - 0.5, (vp[0]+vp[2])*k - 0.5, (vp[1]+vp[3])*k - 0.5}
	ids := root.idMap()

	shapes, err := Shapes(root)
	if err != nil {
		return nil, err
	}

	visible := func(cells []int) []int {
		if clipBox[0] <= 0 && clipBox[1] <= 0 && clipBox[2] >= float64(n-1) && clipBox[3] >= float64(n-1) {
			return cells
		}
		out := make([]int, 0, len(cells))
		for _, c := range cells {
			col := float64(c % n)
			row := float64(c / n)
			if clipBox[0] <= col && col <= clipBox[2] && clipBox[1] <= row && row <= clipBox[3] {
				out = append(out, c)
			}
		}
		return out
	}

	work := SVGGridWork
	spend := func(rings [][][2]float64, half float64) error {
		work -= GridWork(rings, half, n)
		if work < 0 {
			return color.NewSkip("svg-complex")
		}
		return nil
	}

	paintRGB := func(value string) [3]float64 {
		colors := PaintColors(value, ids)
		if len(colors) == 0 {
			colors = [][3]uint8{{128, 128, 128}}
		}
		var sum [3]float64
		for _, c := range colors {
			sum[0] += float64(c[0])
			sum[1] += float64(c[1])
			sum[2] += float64(c[2])
		}
		cnt := float64(len(colors)) * 255.0
		return [3]float64{sum[0] / cnt, sum[1] / cnt, sum[2] / cnt}
	}

	draw := func(el *Element, cells []int, rgb [3]float64, alpha float64) {
		for _, ref := range clips[el] {
			key := clipCacheKey{clip: ref.Clip, ctm: ref.CTM}
			mask, cached := kept[key]
			if !cached {
				mask = ClipCells(ref.Clip, ids, Mul(place, ref.CTM), n)
				kept[key] = mask
			}
			if mask == nil {
				grid.Reliable = false
			} else {
				filtered := make([]int, 0, len(cells))
				for _, c := range cells {
					if mask[c] {
						filtered = append(filtered, c)
					}
				}
				cells = filtered
			}
		}
		grid.Paint(cells, rgb, alpha)
	}

	for _, s := range shapes {
		filled, stroked := Paints(s.State)
		filled = filled || s.Local == "image"
		var rings [][][2]float64
		var closed, ok bool
		if filled || stroked {
			rings, closed, ok = Outlines(s.Element, s.Local)
		}
		if s.Local == "image" || (!ok && (filled || stroked)) {
			grid.Reliable = false
		}
		if !ok {
			continue
		}
		m := Mul(place, s.CTM)
		placed := transformRings(rings, m)
		opacity := Opacity(s.State["opacity"])
		if filled && s.Local != "line" {
			alpha := 1.0
			if s.Local != "image" {
				alpha = opacity * Opacity(s.State["fill-opacity"])
			}
			evenodd := strings.TrimSpace(s.State["fill-rule"]) == "evenodd"
			if err := spend(placed, 0.0); err != nil {
				return nil, err
			}
			cells := visible(FillCells(placed, n, evenodd))
			fillVal := ""
			if s.Local != "image" {
				fillVal = s.State["fill"]
			}
			draw(s.Element, cells, paintRGB(fillVal), alpha)
		}
		if stroked && s.Local != "image" {
			width, okW := ParseLength(s.State["stroke-width"])
			if !okW {
				grid.Reliable = false
			}
			if !okW || width == 0 {
				width = 1.0
			}
			half := width / 2.0 * m.ScaleFactor()
			alpha := opacity * Opacity(s.State["stroke-opacity"])
			if err := spend(placed, half); err != nil {
				return nil, err
			}
			cellSet := StrokeCells(placed, closed, half, n)
			sorted := make([]int, 0, len(cellSet))
			for c := range cellSet {
				sorted = append(sorted, c)
			}
			slices.Sort(sorted)
			draw(s.Element, visible(sorted), paintRGB(s.State["stroke"]), alpha)
		}
	}
	return grid, nil
}
