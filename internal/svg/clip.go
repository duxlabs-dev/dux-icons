package svg

import (
	"fmt"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

// QtSvg ignores clip-path, so InlineSVG turns every <clipPath> into a luminance <mask> of the
// same geometry painted white, and every clip-path reference into a mask reference.

const (
	// clipMaskReach is how many document sizes a converted mask's region reaches past the
	// document on each side, so it never crops what the clip would keep.
	clipMaskReach = 100
	// clipCycleWork caps the clipPaths visited when checking one clip for reference cycles.
	clipCycleWork = 1000
	// clipPaint paints clip geometry as an opaque white mask whatever the vendor painted it.
	clipPaint        = "fill:#fff;fill-opacity:1;stroke:none;opacity:1"
	clipGroupOpacity = "opacity:1!important"
)

var (
	// clipShapes are the elements a <use> inside a <clipPath> may reference.
	clipShapes = map[string]bool{
		"path": true, "rect": true, "circle": true, "ellipse": true,
		"line": true, "polyline": true, "polygon": true, "text": true, "use": true,
	}
	// clipDropProps are paint and effect properties that have no meaning in clip geometry.
	clipDropProps = map[string]bool{
		"fill": true, "fill-opacity": true, "fill-rule": true, "opacity": true,
		"filter": true, "mask": true, "clip-path": true, "clip-rule": true,
		"paint-order": true, "marker": true, "marker-start": true, "marker-mid": true, "marker-end": true,
	}
)

// clipState resolves clip references for one document being inlined.
type clipState struct {
	ids    map[string]*Element
	root   *Element
	active bool
	styles *Styles
	css    map[string]bool
	refs   map[string]bool
	region string
	edges  map[string][]string
	cyclic map[string]bool
}

func newClipState(root *Element) *clipState {
	c := &clipState{root: root}
	elements := root.Iter()
	for _, el := range elements {
		if el.Local == "clipPath" {
			c.active = true
			break
		}
	}
	if !c.active {
		return c
	}
	c.ids, c.css = root.idMap(), make(map[string]bool)
	for _, el := range elements {
		switch el.Local {
		case "style":
			text := el.IterText()
			for _, name := range [5]string{"clip-path", "clip-rule", "mask", "display", "visibility"} {
				if strings.Contains(text, name) {
					c.css[name] = true
				}
			}
		}
	}
	if len(c.css) > 0 {
		if s, err := StylesOf(root); err == nil {
			c.styles = s
		}
	}
	box, ok := DocumentBox(root)
	size := 0.0
	if ok {
		size = max(box[2]-box[0], box[3]-box[1])
	}
	if size <= 0 || !isFinite(size) {
		box, size = [4]float64{}, color.Canvas
	}
	pad := size * clipMaskReach
	c.region = fmt.Sprintf(
		`maskUnits="userSpaceOnUse" x="%s" y="%s" width="%s" height="%s"`,
		color.Fmt(box[0]-pad), color.Fmt(box[1]-pad), color.Fmt(box[2]-box[0]+2*pad), color.Fmt(box[3]-box[1]+2*pad),
	)
	return c
}

// prop returns el's cascaded value for name from its attribute, the stylesheet and its style.
func (c *clipState) prop(el *Element, name string) string {
	val := el.Attr(name)
	var cssNormal, cssImportant map[string]string
	if c.styles != nil && c.css[name] {
		if n, i, err := c.styles.Match(el); err == nil {
			cssNormal, cssImportant = n, i
		}
	}
	inline, marked := cascade(el.Attr("style"))
	for _, layer := range [4]map[string]string{cssNormal, inline, cssImportant, marked} {
		if v, ok := layer[name]; ok {
			val = v
		}
	}
	val = strings.TrimSpace(val)
	if val == "inherit" {
		return ""
	}
	return val
}

// clipID returns the id of the <clipPath> el is clipped by, or "".
func (c *clipState) clipID(el *Element) string {
	id, ok := firstURLRefID(c.prop(el, "clip-path"))
	if !ok {
		return ""
	}
	if target := c.ids[id]; target == nil || target.Local != "clipPath" {
		return ""
	}
	return id
}

// maskValue returns el's mask property when it masks anything, or "".
func (c *clipState) maskValue(el *Element) string {
	v := c.prop(el, "mask")
	if v == "none" {
		return ""
	}
	return v
}

// clipEdges lists the clipPaths the mask made from clipPath id refers to.
func (c *clipState) clipEdges(id string) []string {
	if found, ok := c.edges[id]; ok {
		return found
	}
	if c.edges == nil {
		c.edges = make(map[string][]string)
	}
	var found []string
	for _, el := range c.ids[id].Iter() {
		node := el
		for depth := 0; node != nil && depth <= MaxUseDepth; depth++ {
			if ref := c.clipID(node); ref != "" {
				found = append(found, ref)
			}
			if node.Local != "use" {
				break
			}
			href := node.Href()
			if !strings.HasPrefix(href, "#") {
				break
			}
			node = c.ids[href[1:]]
		}
	}
	c.edges[id] = found
	return found
}

// isCyclic reports whether clipPath id reaches itself through clip references.
func (c *clipState) isCyclic(id string) bool {
	if found, ok := c.cyclic[id]; ok {
		return found
	}
	if c.cyclic == nil {
		c.cyclic = make(map[string]bool)
	}
	seen := map[string]bool{}
	stack := append([]string(nil), c.clipEdges(id)...)
	found := false
	for work := 0; len(stack) > 0; work++ {
		if work > clipCycleWork {
			found = true
			break
		}
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if next == id {
			found = true
			break
		}
		if seen[next] {
			continue
		}
		seen[next] = true
		stack = append(stack, c.clipEdges(next)...)
	}
	c.cyclic[id] = found
	return found
}

// referenced reports whether any element in el's subtree has an id something refers to.
func (c *clipState) referenced(el *Element) bool {
	if c.refs == nil {
		c.refs = ReferencedIDs(c.root)
	}
	for _, e := range el.Iter() {
		if id := e.Attr("id"); id != "" && c.refs[id] {
			return true
		}
	}
	return false
}

func styleDecls(style string) []string {
	var decls []string
	for start := 0; start < len(style); {
		end := cssFind(style, start, ";")
		if end < 0 {
			end = len(style)
		}
		if d := strings.TrimSpace(style[start:end]); d != "" {
			decls = append(decls, d)
		}
		start = end + 1
	}
	return decls
}

func declName(decl string) string {
	name, _, _ := strings.Cut(decl, ":")
	return strings.ToLower(strings.TrimSpace(name))
}

// omitConvertedClips drops clip references handled by the masks on individual elements.
func (c *clipState) omitConvertedClips(block string) string {
	if !strings.Contains(block, "clip-path") {
		return block
	}
	decls := styleDecls(block)
	kept := decls[:0]
	for _, d := range decls {
		if _, val, _ := strings.Cut(d, ":"); declName(d) == "clip-path" {
			if id, ok := firstURLRefID(val); ok && c.ids[id] != nil && c.ids[id].Local == "clipPath" {
				continue
			}
		}
		kept = append(kept, d)
	}
	return strings.Join(kept, ";")
}

// editAttrs drops attributes and style declarations named in drop, then appends style and extra.
// A style it does not change is kept as written.
func editAttrs(attrs []Attr, drop func(name string) bool, style string, extra ...Attr) []Attr {
	out := make([]Attr, 0, len(attrs)+len(extra)+1)
	for _, a := range attrs {
		if a.Name == "style" {
			decls := styleDecls(a.Value)
			var kept []string
			for _, d := range decls {
				if !drop(declName(d)) {
					kept = append(kept, d)
				}
			}
			if style != "" {
				kept = append(kept, style)
				style = ""
			} else if len(kept) == len(decls) {
				kept = []string{a.Value}
			}
			if len(kept) > 0 {
				out = append(out, Attr{Name: "style", Value: strings.Join(kept, ";")})
			}
			continue
		}
		if !drop(a.Name) {
			out = append(out, a)
		}
	}
	if style != "" {
		out = append(out, Attr{Name: "style", Value: style})
	}
	return append(out, extra...)
}

func (in *svgInliner) maskRef(id string) string {
	return "url(#" + in.prefix + id + ")"
}

// setMask makes ref el's only mask, inline when a stylesheet could override the attribute.
func (in *svgInliner) setMask(attrs []Attr, ref string) []Attr {
	drop := func(n string) bool { return n == "mask" || n == "clip-path" }
	if in.clips.styles != nil && (in.clips.css["clip-path"] || in.clips.css["mask"]) {
		return editAttrs(attrs, drop, "mask:"+ref+"!important")
	}
	return editAttrs(attrs, drop, "", Attr{Name: "mask", Value: ref})
}

// clipRefs turns el's clip-path into a mask. When el already has a mask, the clip moves to a
// wrapping group that takes over el's transform, which is returned as wrap.
func (in *svgInliner) clipRefs(el *Element, attrs []Attr) (out, wrap []Attr) {
	id := in.clips.clipID(el)
	if id == "" {
		return attrs, nil
	}
	mask := in.clips.maskValue(el)
	if mask == "" {
		return in.setMask(attrs, in.maskRef(id)), nil
	}
	for i, a := range attrs {
		if a.Name == "transform" {
			wrap = append(wrap, a)
			attrs = append(attrs[:i:i], attrs[i+1:]...)
			break
		}
	}
	wrap = append(wrap, Attr{Name: "mask", Value: in.maskRef(id)})
	return in.setMask(attrs, rewriteURLRefs(mask, in.prefix)), wrap
}

// rootClip strips the root's clip-path and returns the mask id its content should wear.
func (in *svgInliner) rootClip(root *Element, attrs []Attr) ([]Attr, string) {
	id := in.clips.clipID(root)
	if id == "" {
		return attrs, ""
	}
	return editAttrs(attrs, func(n string) bool { return n == "clip-path" }, ""), in.prefix + id
}

// clipMask writes clipPath el as a <mask> of its geometry painted white.
func (in *svgInliner) clipMask(el *Element, ctx inlineCtx) error {
	id := el.Attr("id")
	if id == "" {
		return nil
	}
	in.drawn++
	units := "userSpaceOnUse"
	if strings.TrimSpace(el.Attr("clipPathUnits")) == "objectBoundingBox" {
		units = "objectBoundingBox"
	}
	rule := in.clips.prop(el, "clip-rule")
	if rule == "" {
		rule = ctx.clipRule
	}
	if rule == "" {
		rule = "nonzero"
	}
	group := []Attr{{Name: "fill-rule", Value: rule}}
	group = append(group, clipGroupStyle(nil))
	if t := el.Attr("transform"); t != "" {
		group = append(group, Attr{Name: "transform", Value: t})
	}
	if ref := in.clips.clipID(el); ref != "" && !in.clips.isCyclic(ref) {
		group = append(group, Attr{Name: "mask", Value: in.maskRef(ref)})
	}
	if !ctx.defs {
		in.out.WriteString("<defs>")
	}
	fmt.Fprintf(&in.out, `<mask id="%s" %s maskContentUnits="%s"><g`, color.EscAttr(in.prefix+id), in.clips.region, units)
	in.writeAttrs(group)
	in.out.WriteByte('>')
	if err := in.children(el, inlineCtx{defs: true, clip: true, depth: ctx.depth}); err != nil {
		return err
	}
	in.out.WriteString("</g></mask>")
	// Ids inside the clip stay usable by whatever else refers to them.
	for _, child := range el.Children {
		if in.clips.referenced(child) {
			if err := in.element(child, inlineCtx{defs: true}); err != nil {
				return err
			}
		}
	}
	if !ctx.defs {
		in.out.WriteString("</defs>")
	}
	return nil
}

// clipGeometry returns el's clip-rule and the attributes that carry the rest of its clip
// behaviour onto its mask copy.
func (in *svgInliner) clipGeometry(el *Element) (string, []Attr) {
	var attrs []Attr
	for _, key := range [2]string{"display", "visibility"} {
		if v := in.clips.prop(el, key); v != "" {
			attrs = append(attrs, Attr{Name: key, Value: v})
		}
	}
	if ref := in.clips.clipID(el); ref != "" && !in.clips.isCyclic(ref) {
		attrs = append(attrs, Attr{Name: "mask", Value: in.maskRef(ref)})
	}
	return in.clips.prop(el, "clip-rule"), attrs
}

// clipGroupStyle keeps vendor g rules off a synthetic group and preserves visibility resolved
// for the source element, when the group is a copy of a use.
func clipGroupStyle(geometry []Attr) Attr {
	display, visibility := "inline", "visible"
	for _, attr := range geometry {
		switch attr.Name {
		case "display":
			display = attr.Value
		case "visibility":
			visibility = attr.Value
		}
	}
	return Attr{Name: "style", Value: clipGroupOpacity + ";display:" + display + "!important;visibility:" + visibility + "!important"}
}

// clipContent writes one element of a clipPath as white mask geometry.
func (in *svgInliner) clipContent(el *Element, ctx inlineCtx) error {
	if noRenderElements[el.Local] {
		return nil
	}
	if el.Local == "use" {
		if done, err := in.clipUse(el, ctx); done || err != nil {
			return err
		}
	}
	in.drawn++
	attrs, err := in.attrs(el, el.Local, nil)
	if err != nil {
		return err
	}
	rule, geometry := in.clipGeometry(el)
	paint := clipPaint
	if rule != "" {
		paint += ";fill-rule:" + rule
	}
	drop := func(n string) bool {
		return clipDropProps[n] || strings.HasPrefix(n, "stroke") ||
			n == "id" || n == "class" || n == "display" || n == "visibility"
	}
	attrs = editAttrs(attrs, drop, paint, geometry...)
	ctx.text = ctx.text || textElements[el.Local]
	return in.open(el, attrs, ctx)
}

// clipUse writes a <use> inside a clipPath as a copy of the shape it shows, so the copy is
// painted white whatever paint the original carries.
func (in *svgInliner) clipUse(el *Element, ctx inlineCtx) (bool, error) {
	href := el.Href()
	if !strings.HasPrefix(href, "#") || ctx.depth >= MaxUseDepth {
		return false, nil
	}
	target := in.clips.ids[href[1:]]
	if target == nil || !clipShapes[target.Local] || target.Space != color.SVGNS && target.Space != "" {
		return false, nil
	}
	in.drawn++
	in.copied += len(target.Iter())
	if in.copied > SVGWork {
		return true, color.NewSkip("svg-complex")
	}
	transform := strings.TrimSpace(el.Attr("transform"))
	x, _ := ParseLength(el.Attr("x"))
	y, _ := ParseLength(el.Attr("y"))
	if x != 0 || y != 0 {
		transform = strings.TrimSpace(fmt.Sprintf("%s translate(%s %s)", transform, color.Fmt(x), color.Fmt(y)))
	}
	var group []Attr
	if transform != "" {
		group = append(group, Attr{Name: "transform", Value: transform})
	}
	rule, geometry := in.clipGeometry(el)
	if rule != "" {
		group = append(group, Attr{Name: "fill-rule", Value: rule})
	}
	group = append(group, geometry...)
	group = append(group, clipGroupStyle(geometry))
	in.out.WriteString("<g")
	in.writeAttrs(group)
	in.out.WriteByte('>')
	ctx.depth++
	if err := in.element(target, ctx); err != nil {
		return true, err
	}
	in.out.WriteString("</g>")
	return true, nil
}
