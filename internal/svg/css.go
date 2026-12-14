package svg

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

var (
	cssSkipRE       = regexp.MustCompile(`(?s)/\*.*?\*/|<!--|-->`)
	cssProtectedRE  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\[[^\]]*\]`)
	cssNameRE       = regexp.MustCompile(`([.#])(-?[A-Za-z_\x{0080}-\x{ffff}][0-9A-Za-z_\x{0080}-\x{ffff}-]*)`)
	cssAtKeywordRE  = regexp.MustCompile(`^@[\w-]*`)
	cssSimpleRE     = regexp.MustCompile(`^(\*|[A-Za-z][\w-]*)?((?:[.#]-?[A-Za-z_][\w-]*)*)\z`)
	cssSimpleNameRE = regexp.MustCompile(`[.#]-?[A-Za-z_][\w-]*`)
	importantRE     = regexp.MustCompile(`(?i)!\s*important\s*\z`)
	overflowStyleRE = regexp.MustCompile(`(?:^|;)\s*overflow\s*:\s*(?:visible|auto)`)

	inheritedProps = []string{
		"fill",
		"stroke",
		"stroke-width",
		"visibility",
		"fill-opacity",
		"stroke-opacity",
		"fill-rule",
	}

	drawingProps = map[string]bool{
		"fill":           true,
		"stroke":         true,
		"stroke-width":   true,
		"visibility":     true,
		"fill-opacity":   true,
		"stroke-opacity": true,
		"fill-rule":      true,
		"opacity":        true,
		"display":        true,
		"clip-path":      true,
		"clip-rule":      true,
		"mask":           true,
	}

	geometryProps = map[string]bool{
		"transform":     true,
		"d":             true,
		"x":             true,
		"y":             true,
		"cx":            true,
		"cy":            true,
		"r":             true,
		"rx":            true,
		"ry":            true,
		"width":         true,
		"height":        true,
		"vector-effect": true,
		"marker":        true,
		"marker-start":  true,
		"marker-mid":    true,
		"marker-end":    true,
	}
)

func isCSSSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func isCSSIdentRune(r rune) bool {
	return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// scanURLRefs finds every url(#id) match in value and invokes fn(start, end, id).
func scanURLRefs(value string, fn func(start, end int, id string)) {
	for i := 0; i < len(value); {
		idx := strings.Index(value[i:], "url(")
		if idx < 0 {
			break
		}
		start := i + idx
		p := start + 4
		for p < len(value) && isCSSSpace(value[p]) {
			p++
		}
		var quote byte
		if p < len(value) && (value[p] == '\'' || value[p] == '"') {
			quote = value[p]
			p++
		}
		if p >= len(value) || value[p] != '#' {
			i = start + 4
			continue
		}
		idStart := p + 1
		idEnd := idStart
		matched := false
		if quote != 0 {
			for idEnd < len(value) && value[idEnd] != quote && value[idEnd] != ')' {
				idEnd++
			}
			if idEnd < len(value) && value[idEnd] == quote {
				q := idEnd + 1
				for q < len(value) && isCSSSpace(value[q]) {
					q++
				}
				if q < len(value) && value[q] == ')' {
					p = q + 1
					matched = true
				}
			}
		} else {
			for idEnd < len(value) && value[idEnd] != ')' && value[idEnd] != '\'' && value[idEnd] != '"' {
				idEnd++
			}
			if idEnd < len(value) && value[idEnd] == ')' {
				trimmedEnd := idEnd
				for trimmedEnd > idStart && isCSSSpace(value[trimmedEnd-1]) {
					trimmedEnd--
				}
				idEnd = trimmedEnd
				p = idEnd
				for p < len(value) && isCSSSpace(value[p]) {
					p++
				}
				if p < len(value) && value[p] == ')' {
					p++
					matched = true
				}
			}
		}
		if !matched {
			i = start + 4
			continue
		}
		fn(start, p, value[idStart:idEnd])
		i = p
	}
}

func rewriteURLRefs(value, prefix string) string {
	var b strings.Builder
	last := 0
	changed := false
	scanURLRefs(value, func(start, end int, id string) {
		if !changed {
			b.Grow(len(value))
			changed = true
		}
		b.WriteString(value[last:start])
		b.WriteString("url(#")
		b.WriteString(prefix)
		b.WriteString(id)
		b.WriteByte(')')
		last = end
	})
	if !changed {
		return value
	}
	b.WriteString(value[last:])
	return b.String()
}

func findURLRefIDs(value string) []string {
	var ids []string
	scanURLRefs(value, func(_, _ int, id string) {
		ids = append(ids, id)
	})
	return ids
}

func firstURLRefID(value string) (string, bool) {
	var found string
	var ok bool
	scanURLRefs(value, func(_, _ int, id string) {
		if !ok {
			found = id
			ok = true
		}
	})
	return found, ok
}

func cssFind(css string, start int, stops string) int {
	depth := 0
	for i := start; i < len(css); i++ {
		ch := css[i]
		if ch == '"' || ch == '\'' {
			end := i + 1
			for end < len(css) && css[end] != ch {
				if css[end] == '\\' {
					end += 2
				} else {
					end++
				}
			}
			i = end
		} else if ch == '(' || ch == '[' {
			depth++
		} else if ch == ')' || ch == ']' {
			if depth > 0 {
				depth--
			}
		} else if depth == 0 && strings.IndexByte(stops, ch) >= 0 {
			return i
		}
	}
	return -1
}

func cssBlockEnd(css string, openBrace int) (int, error) {
	depth := 0
	for i := openBrace; i < len(css); i++ {
		ch := css[i]
		if ch == '"' || ch == '\'' {
			end := i + 1
			for end < len(css) && css[end] != ch {
				if css[end] == '\\' {
					end += 2
				} else {
					end++
				}
			}
			i = end
		} else if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, color.NewSkip("css")
}

func matchCSSRoot(selector string) (int, bool) {
	if len(selector) >= 5 && strings.EqualFold(selector[:5], ":root") {
		return 5, true
	}
	if len(selector) >= 3 && strings.EqualFold(selector[:3], "svg") {
		if len(selector) == 3 {
			return 3, true
		}
		r, _ := utf8.DecodeRuneInString(selector[3:])
		if !isCSSIdentRune(r) {
			return 3, true
		}
	}
	return 0, false
}

func scopeCSSSelector(selector, scope, prefix string) (string, error) {
	selector = strings.Join(strings.Fields(selector), " ")
	if selector == "" {
		return "", color.NewSkip("css")
	}
	locs := cssProtectedRE.FindAllStringIndex(selector, -1)
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		b.WriteString(cssNameRE.ReplaceAllString(selector[last:loc[0]], "${1}"+prefix+"${2}"))
		b.WriteString(selector[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(cssNameRE.ReplaceAllString(selector[last:], "${1}"+prefix+"${2}"))
	selector = b.String()

	if end, ok := matchCSSRoot(selector); ok {
		return "#" + scope + selector[end:], nil
	}
	return "#" + scope + " " + selector, nil
}

// ScopeCSS rewrites a stylesheet so rules apply only inside #scope with class/id names prefixed.
func ScopeCSS(css, scope, prefix string) (string, error) {
	return scopeCSS(css, scope, prefix, nil)
}

func scopeCSS(css, scope, prefix string, clips *clipState) (string, error) {
	css = cssSkipRE.ReplaceAllString(css, " ")
	var out strings.Builder
	i := 0
	for i < len(css) {
		r, size := utf8.DecodeRuneInString(css[i:])
		if unicode.IsSpace(r) || css[i] == ';' {
			i += size
			continue
		}
		stop := cssFind(css, i, "{;}")
		if stop < 0 {
			if strings.TrimSpace(css[i:]) != "" {
				return "", color.NewSkip("css")
			}
			break
		}
		prelude := strings.TrimSpace(css[i:stop])
		if css[stop] == '}' {
			return "", color.NewSkip("css")
		}
		if css[stop] == ';' {
			if !strings.HasPrefix(prelude, "@") {
				return "", color.NewSkip("css")
			}
			i = stop + 1
			continue
		}
		end, err := cssBlockEnd(css, stop)
		if err != nil {
			return "", err
		}
		body := css[stop+1 : end]
		if strings.HasPrefix(prelude, "@") {
			keyword := strings.ToLower(cssAtKeywordRE.FindString(prelude))
			if keyword == "@media" || keyword == "@supports" {
				inner, err := scopeCSS(body, scope, prefix, clips)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&out, "%s{%s}", prelude, inner)
			} else {
				fmt.Fprintf(&out, "%s{%s}", prelude, strings.TrimSpace(body))
			}
		} else {
			var selectors []string
			start := 0
			for {
				comma := cssFind(prelude, start, ",")
				var piece string
				if comma < 0 {
					piece = prelude[start:]
				} else {
					piece = prelude[start:comma]
				}
				scoped, err := scopeCSSSelector(piece, scope, prefix)
				if err != nil {
					return "", err
				}
				selectors = append(selectors, scoped)
				if comma < 0 {
					break
				}
				start = comma + 1
			}
			declarations := strings.Join(strings.Fields(body), " ")
			if clips != nil && clips.styles != nil {
				declarations = clips.omitConvertedClips(declarations)
			}
			if declarations != "" {
				fmt.Fprintf(&out, "%s{%s}", strings.Join(selectors, ","), rewriteURLRefs(declarations, prefix))
			}
		}
		i = end + 1
	}
	return out.String(), nil
}

type svgInliner struct {
	prefix string
	css    []string
	out    bytes.Buffer
	drawn  int
	copied int
	clips  *clipState
}

// inlineCtx carries where an element sits while it is inlined.
type inlineCtx struct {
	text, defs, clip bool
	clipRule         string
	depth            int
}

func (in *svgInliner) attrs(el *Element, local string, skip map[string]bool) ([]Attr, error) {
	res := make([]Attr, 0, len(el.Attrs))
	for _, a := range el.Attrs {
		var qual string
		switch a.Space {
		case color.XLinkNS:
			qual = "xlink:" + a.Name
		case color.XMLNS:
			qual = "xml:" + a.Name
		case "":
			qual = a.Name
		default:
			continue
		}
		if a.Space == "" && (skip[a.Name] || strings.HasPrefix(strings.ToLower(a.Name), "on")) {
			continue
		}
		val := a.Value
		if qual == "href" || qual == "xlink:href" {
			val = strings.TrimSpace(val)
			if strings.HasPrefix(val, "#") {
				val = "#" + in.prefix + val[1:]
			} else if localHrefElements[local] && !((local == "image" || local == "feImage") && len(val) >= 5 && strings.EqualFold(val[:5], "data:")) {
				return nil, color.NewSkip("external-ref")
			}
		} else if qual == "id" {
			val = in.prefix + val
		} else if qual == "class" {
			fields := strings.Fields(val)
			for i, f := range fields {
				fields[i] = in.prefix + f
			}
			val = strings.Join(fields, " ")
		} else if strings.Contains(val, "url(") {
			val = rewriteURLRefs(val, in.prefix)
		}
		res = append(res, Attr{Name: qual, Value: val})
	}
	return res, nil
}

func (in *svgInliner) children(el *Element, ctx inlineCtx) error {
	if ctx.text && el.Text != "" {
		in.out.WriteString(color.EscText(el.Text))
	}
	for _, child := range el.Children {
		if err := in.element(child, ctx); err != nil {
			return err
		}
		if ctx.text && child.Tail != "" {
			in.out.WriteString(color.EscText(child.Tail))
		}
	}
	return nil
}

func (in *svgInliner) writeAttrs(attrs []Attr) {
	for _, a := range attrs {
		in.out.WriteByte(' ')
		in.out.WriteString(a.Name)
		in.out.WriteString(`="`)
		in.out.WriteString(color.EscAttr(a.Value))
		in.out.WriteByte('"')
	}
}

// open writes el's start tag, its children and its end tag.
func (in *svgInliner) open(el *Element, attrs []Attr, ctx inlineCtx) error {
	in.out.WriteByte('<')
	in.out.WriteString(el.Local)
	in.writeAttrs(attrs)
	beforeLen := in.out.Len()
	in.out.WriteByte('>')
	if err := in.children(el, ctx); err != nil {
		return err
	}
	if in.out.Len() == beforeLen+1 {
		in.out.Truncate(in.out.Len() - 1)
		in.out.WriteString("/>")
	} else {
		in.out.WriteString("</")
		in.out.WriteString(el.Local)
		in.out.WriteByte('>')
	}
	return nil
}

func (in *svgInliner) element(el *Element, ctx inlineCtx) error {
	if el.Space != color.SVGNS && el.Space != "" {
		return nil
	}
	if el.Local == "style" {
		kind := strings.ToLower(strings.TrimSpace(el.Attr("type")))
		if kind == "" {
			kind = "text/css"
		}
		if kind == "text/css" {
			in.css = append(in.css, el.IterText())
		}
		return nil
	}
	if dropElements[el.Local] {
		return nil
	}
	if ctx.clip {
		return in.clipContent(el, ctx)
	}
	if el.Local == "clipPath" {
		return in.clipMask(el, ctx)
	}
	in.drawn++
	attrs, err := in.attrs(el, el.Local, nil)
	if err != nil {
		return err
	}
	var wrap []Attr
	if in.clips.active {
		attrs, wrap = in.clipRefs(el, attrs)
		if rule := in.clips.prop(el, "clip-rule"); rule != "" {
			ctx.clipRule = rule
		}
	}
	if wrap != nil {
		in.out.WriteString("<g")
		in.writeAttrs(wrap)
		in.out.WriteByte('>')
	}
	ctx.text = ctx.text || textElements[el.Local]
	ctx.defs = ctx.defs || el.Local == "defs"
	if err := in.open(el, attrs, ctx); err != nil {
		return err
	}
	if wrap != nil {
		in.out.WriteString("</g>")
	}
	return nil
}

func overflowVisible(root *Element) bool {
	ov := strings.TrimSpace(root.Attr("overflow"))
	if ov == "visible" || ov == "auto" {
		return true
	}
	return overflowStyleRE.MatchString(root.Attr("style"))
}

// InlineSVG renders root inside slot with optional viewport clipping.
func InlineSVG(root *Element, slot color.Slot, clip bool) (string, error) {
	out, err := InlineSVGSlots(root, []color.Slot{slot}, clip)
	if err != nil {
		return "", err
	}
	return out[0], nil
}

// InlineSVGSlots walks root once and renders it for each slot in slots.
func InlineSVGSlots(root *Element, slots []color.Slot, clip bool) ([]string, error) {
	type placedSlot struct {
		transform string
		viewport  [4]float64
	}
	placed := make([]placedSlot, len(slots))
	for i, s := range slots {
		tr, vp, err := PlaceViewport(root, s)
		if err != nil {
			return nil, err
		}
		placed[i] = placedSlot{transform: tr, viewport: vp}
	}

	inliner := &svgInliner{prefix: color.IDPrefix, clips: newClipState(root)}
	if err := inliner.children(root, inlineCtx{}); err != nil {
		return nil, err
	}
	if inliner.drawn == 0 {
		return nil, color.NewSkip("empty")
	}

	scope := color.ScopeID
	if rootID := root.Attr("id"); rootID != "" {
		scope = color.IDPrefix + rootID
	}
	rootAttrs, err := inliner.attrs(root, "svg", rootDropAttrs)
	if err != nil {
		return nil, err
	}
	rootClip := ""
	if inliner.clips.active {
		rootAttrs, rootClip = inliner.rootClip(root, rootAttrs)
	}
	var attrB strings.Builder
	for _, a := range rootAttrs {
		attrB.WriteByte(' ')
		attrB.WriteString(a.Name)
		attrB.WriteString(`="`)
		attrB.WriteString(color.EscAttr(a.Value))
		attrB.WriteByte('"')
	}
	attrs := attrB.String()

	var cssB strings.Builder
	for _, sheet := range inliner.css {
		scoped, err := scopeCSS(sheet, scope, color.IDPrefix, inliner.clips)
		if err != nil {
			return nil, err
		}
		cssB.WriteString(scoped)
	}
	css := cssB.String()
	inner := inliner.out.String()
	if rootClip != "" {
		inner = fmt.Sprintf(`<g mask="url(#%s)">%s</g>`, color.EscAttr(rootClip), inner)
	}
	ovVisible := overflowVisible(root)

	found := make([]string, len(placed))
	for i, p := range placed {
		var parts strings.Builder
		if css != "" {
			fmt.Fprintf(&parts, `<style type="text/css">%s</style>`, color.EscText(css))
		}
		body := fmt.Sprintf(`<g id="%s" transform="%s"%s>%s</g>`, color.EscAttr(scope), p.transform, attrs, inner)
		if clip && !ovVisible {
			x := color.Fmt(p.viewport[0])
			y := color.Fmt(p.viewport[1])
			w := color.Fmt(p.viewport[2])
			h := color.Fmt(p.viewport[3])
			fmt.Fprintf(
				&parts,
				`<mask id="%s" maskUnits="userSpaceOnUse" x="%s" y="%s" width="%s" height="%s">`+
					`<rect x="%s" y="%s" width="%s" height="%s" fill="#fff"/></mask>`,
				color.ClipID, x, y, w, h, x, y, w, h,
			)
			body = fmt.Sprintf(`<g mask="url(#%s)">%s</g>`, color.ClipID, body)
		}
		parts.WriteString(body)
		found[i] = parts.String()
	}
	return found, nil
}

func cascade(text string) (normal, important map[string]string) {
	normal = make(map[string]string)
	important = make(map[string]string)
	for _, decl := range strings.Split(text, ";") {
		key, val, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(key))
		if loc := importantRE.FindStringIndex(val); loc != nil {
			important[k] = strings.TrimSpace(val[:loc[0]])
		} else {
			normal[k] = strings.TrimSpace(val)
		}
	}
	return normal, important
}

func declarations(text string) map[string]string {
	normal, important := cascade(text)
	out := make(map[string]string, len(normal)+len(important))
	for k, v := range normal {
		out[k] = v
	}
	for k, v := range important {
		out[k] = v
	}
	return out
}

func cssBlocks(css string) [][2]string {
	pieces := strings.Split(css, "}")
	var blocks [][2]string
	for i := 0; i < len(pieces)-1; i++ {
		piece := pieces[i]
		idx := strings.LastIndexByte(piece, '{')
		if idx < 0 {
			continue
		}
		head, body := piece[:idx], piece[idx+1:]
		if inner := strings.LastIndexByte(head, '{'); inner >= 0 {
			head = head[inner+1:]
		}
		blocks = append(blocks, [2]string{head, body})
	}
	return blocks
}

func movesGeometry(props map[string]string) bool {
	for key, val := range props {
		if geometryProps[key] && strings.ToLower(strings.TrimSpace(val)) != "none" {
			return true
		}
	}
	return false
}

type styleRule struct {
	spec      [3]int
	order     int
	tag       string
	names     map[string]bool
	normal    map[string]string
	important map[string]string
}

// Styles holds simple-selector stylesheet rules parsed for one SVG document under a shared work budget.
type Styles struct {
	mu      sync.Mutex
	work    int
	certain bool
	initErr error
	index   map[string][]styleRule
	matched map[*Element][2]map[string]string
}

// Certain reports whether all drawing rules in the stylesheet could be matched without geometry side effects.
func (s *Styles) Certain() bool {
	return s.certain
}

func (s *Styles) spend(work int) error {
	s.work -= work
	if s.work < 0 {
		return color.NewSkip("svg-complex")
	}
	return nil
}

// NewStyles parses the simple-selector rules in root's <style> elements under an SVGWork budget.
func NewStyles(root *Element) (*Styles, error) {
	s := &Styles{
		work:    SVGWork,
		certain: true,
		index:   make(map[string][]styleRule),
		matched: make(map[*Element][2]map[string]string),
	}
	order := 0
	for _, el := range root.Iter() {
		if el.Local != "style" {
			continue
		}
		css := cssSkipRE.ReplaceAllString(el.IterText(), " ")
		nested := strings.Contains(css, "@")
		for _, blk := range cssBlocks(css) {
			normalAll, importantAll := cascade(blk[1])
			if movesGeometry(normalAll) || movesGeometry(importantAll) {
				s.certain = false
			}
			normal := filterProps(normalAll, drawingProps)
			important := filterProps(importantAll, drawingProps)
			if len(normal) == 0 && len(important) == 0 {
				continue
			}
			for _, rawSel := range strings.Split(blk[0], ",") {
				if err := s.spend(1); err != nil {
					s.initErr = err
					return s, err
				}
				sel := strings.TrimSpace(rawSel)
				m := cssSimpleRE.FindStringSubmatch(sel)
				if nested || m == nil || sel == "" {
					s.certain = false
					continue
				}
				tag := m[1]
				if tag == "*" {
					tag = ""
				}
				nameList := cssSimpleNameRE.FindAllString(m[2], -1)
				names := make(map[string]bool, len(nameList))
				ids := 0
				key := ""
				for _, n := range nameList {
					if !names[n] {
						names[n] = true
						if n[0] == '#' {
							ids++
						}
						if key == "" || (n[0] == '#' && key[0] != '#') || ((n[0] == '#') == (key[0] == '#') && n < key) {
							key = n
						}
					}
				}
				if key == "" {
					if tag != "" {
						key = tag
					} else {
						key = "*"
					}
				}
				tagWeight := 0
				if tag != "" {
					tagWeight = 1
				}
				rule := styleRule{
					spec:      [3]int{ids, len(names) - ids, tagWeight},
					order:     order,
					tag:       tag,
					names:     names,
					normal:    normal,
					important: important,
				}
				order++
				s.index[key] = append(s.index[key], rule)
			}
		}
	}
	return s, nil
}

func filterProps(in map[string]string, allowed map[string]bool) map[string]string {
	var out map[string]string
	for k, v := range in {
		if allowed[k] {
			if out == nil {
				out = make(map[string]string)
			}
			out[k] = v
		}
	}
	return out
}

// StylesOf returns root's cached Styles, initializing it on first access.
func StylesOf(root *Element) (*Styles, error) {
	root.stylesMu.Lock()
	defer root.stylesMu.Unlock()
	if root.styles == nil {
		s, err := NewStyles(root)
		root.styles = s
		if err != nil {
			return nil, err
		}
	}
	if root.styles.initErr != nil {
		return nil, root.styles.initErr
	}
	return root.styles, nil
}

// Match returns the normal and !important stylesheet properties matching el in cascade order.
func (s *Styles) Match(el *Element) (normal, important map[string]string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	if s.work < 0 {
		return nil, nil, color.NewSkip("svg-complex")
	}
	if found, ok := s.matched[el]; ok {
		return found[0], found[1], nil
	}

	keys := make([]string, 0, 4)
	seenKeys := make(map[string]bool, 4)
	addKey := func(k string) {
		if !seenKeys[k] {
			seenKeys[k] = true
			keys = append(keys, k)
		}
	}
	addKey("*")
	addKey(el.Local)
	names := make(map[string]bool)
	for _, cls := range strings.Fields(el.Attr("class")) {
		k := "." + cls
		addKey(k)
		names[k] = true
	}
	if id := el.Attr("id"); id != "" {
		k := "#" + id
		addKey(k)
		names[k] = true
	}

	var candidates []styleRule
	for _, key := range keys {
		candidates = append(candidates, s.index[key]...)
	}
	if err := s.spend(len(candidates)); err != nil {
		return nil, nil, err
	}
	slices.SortFunc(candidates, func(a, b styleRule) int {
		for i := range 3 {
			if a.spec[i] != b.spec[i] {
				if a.spec[i] < b.spec[i] {
					return -1
				}
				return 1
			}
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})

	normal = make(map[string]string)
	important = make(map[string]string)
	for _, r := range candidates {
		if (r.tag == "" || r.tag == el.Local) && isSubset(r.names, names) {
			for k, v := range r.normal {
				normal[k] = v
			}
			for k, v := range r.important {
				important[k] = v
			}
		}
	}
	s.matched[el] = [2]map[string]string{normal, important}
	return normal, important, nil
}

func isSubset(sub, sup map[string]bool) bool {
	for k := range sub {
		if !sup[k] {
			return false
		}
	}
	return true
}

func propsOf(el *Element, styles *Styles) (map[string]string, error) {
	props := make(map[string]string)
	for _, key := range inheritedProps {
		if v, ok := el.LookupAttr(key); ok {
			props[key] = v
		}
	}
	for _, key := range [2]string{"opacity", "display"} {
		if v, ok := el.LookupAttr(key); ok {
			props[key] = v
		}
	}
	if styles != nil {
		normal, important, err := styles.Match(el)
		if err != nil {
			return nil, err
		}
		inline, marked := cascade(el.Attr("style"))
		for k, v := range normal {
			props[k] = v
		}
		for k, v := range inline {
			props[k] = v
		}
		for k, v := range important {
			props[k] = v
		}
		for k, v := range marked {
			props[k] = v
		}
		return props, nil
	}
	inline, marked := cascade(el.Attr("style"))
	for k, v := range inline {
		props[k] = v
	}
	for k, v := range marked {
		props[k] = v
	}
	return props, nil
}
