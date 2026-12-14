package svg_test

import (
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/svg"
)

const clipGroupStyle = "opacity:1!important;display:inline!important;visibility:visible!important"

const clipPaint = "fill:#fff;fill-opacity:1;stroke:none;opacity:1"

func inlineClip(t *testing.T, body string) (string, *svg.Element) {
	t.Helper()
	root := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 64 64">`+body+`</svg>`)
	out, err := svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil {
		t.Fatalf("InlineSVG(%s): %v", body, err)
	}
	if strings.Contains(out, "clip-path") || strings.Contains(out, "<clipPath") {
		t.Errorf("clip-path left in %s", out)
	}
	tree := wrapSVG(t, out)
	seen := map[string]bool{}
	for _, el := range tree.Iter() {
		if id := el.Attr("id"); id != "" {
			if seen[id] {
				t.Errorf("duplicate id %q in %s", id, out)
			}
			seen[id] = true
		}
	}
	return out, tree
}

func findID(tree *svg.Element, id string) *svg.Element {
	for _, el := range tree.Iter() {
		if el.Attr("id") == id {
			return el
		}
	}
	return nil
}

func TestClipPathBecomesMask(t *testing.T) {
	clip := `<clipPath id="c"><circle cx="32" cy="32" r="20" fill="red" stroke="#000" stroke-width="9" opacity=".2"/></clipPath>`

	// Attribute reference; the clip's own paint is replaced by opaque white geometry.
	out, tree := inlineClip(t, clip+`<rect width="64" height="64" clip-path="url(#c)"/>`)
	mask := findID(tree, "c-c")
	if mask == nil || mask.Local != "mask" {
		t.Fatalf("no mask c-c in %s", out)
	}
	for key, want := range map[string]string{
		"maskUnits": "userSpaceOnUse", "maskContentUnits": "userSpaceOnUse",
		"x": "-6400", "y": "-6400", "width": "12864", "height": "12864",
	} {
		if got := mask.Attr(key); got != want {
			t.Errorf("mask %s = %q, want %q", key, got, want)
		}
	}
	if !strings.Contains(out, `<circle cx="32" cy="32" r="20" style="`+clipPaint+`"/>`) {
		t.Errorf("clip child not neutralised: %s", out)
	}
	if !strings.Contains(out, `<rect width="64" height="64" mask="url(#c-c)"/>`) {
		t.Errorf("attribute reference not rewritten: %s", out)
	}

	// Inline style reference keeps the rest of the style.
	out, _ = inlineClip(t, clip+`<rect width="64" height="64" style="fill:red;clip-path:url('#c')"/>`)
	if !strings.Contains(out, `<rect width="64" height="64" style="fill:red" mask="url(#c-c)"/>`) {
		t.Errorf("style reference not rewritten: %s", out)
	}

	// Class references become masks on the elements the cascade selects.
	out, _ = inlineClip(t, `<style>.k{clip-path:url(#c)} .p{fill:url(#c)}</style>`+clip+`<g class="k"><rect width="64" height="64"/></g>`)
	if !strings.Contains(out, `.c-p{fill:url(#c-c)}`) || !strings.Contains(out, `<g class="c-k" style="mask:url(#c-c)!important">`) {
		t.Errorf("class reference not rewritten: %s", out)
	}

	// A class on a clip child is dropped; its clip-rule still applies.
	out, _ = inlineClip(t, `<style>.e{clip-rule:evenodd;fill:url(#g)}</style><clipPath id="c"><path class="e" d="M0 0H9V9Z"/></clipPath><rect width="64" height="64" clip-path="url(#c)"/>`)
	if !strings.Contains(out, `<path d="M0 0H9V9Z" style="`+clipPaint+`;fill-rule:evenodd"/>`) {
		t.Errorf("classed clip child: %s", out)
	}
}

func TestClipPathUseUnitsAndRules(t *testing.T) {
	// <use> children become copies of the shape, white whatever the shape's own paint.
	out, tree := inlineClip(t, `<defs><path id="p" d="M0 0H9V9Z" fill="red" transform="scale(2)"/></defs>`+
		`<clipPath id="c"><use xlink:href="#p" x="3" transform="rotate(5)" clip-rule="evenodd"/></clipPath>`+
		`<g clip-path="url(#c)"><rect width="64" height="64"/></g>`)
	if !strings.Contains(out, `<g transform="rotate(5) translate(3 0)" fill-rule="evenodd" style="`+clipGroupStyle+`"><path d="M0 0H9V9Z" transform="scale(2)" style="`+clipPaint+`"/></g>`) {
		t.Errorf("use copy: %s", out)
	}
	if p := findID(tree, "c-p"); p == nil || p.Attr("fill") != "red" {
		t.Errorf("referenced shape changed: %s", out)
	}

	// objectBoundingBox units carry over; the region stays in user space.
	out, tree = inlineClip(t, `<clipPath id="c" clipPathUnits="objectBoundingBox" clip-rule="evenodd" transform="scale(.5)"><circle cx=".5" cy=".5" r=".5"/></clipPath><rect x="8" y="8" width="20" height="20" clip-path="url(#c)"/>`)
	mask := findID(tree, "c-c")
	if mask == nil || mask.Attr("maskContentUnits") != "objectBoundingBox" || mask.Attr("maskUnits") != "userSpaceOnUse" {
		t.Errorf("objectBoundingBox units: %s", out)
	}
	if !strings.Contains(out, `<g fill-rule="evenodd" style="`+clipGroupStyle+`" transform="scale(.5)"><circle`) {
		t.Errorf("clipPath rule and transform: %s", out)
	}

	// clip-rule inherited from outside the clipPath.
	out, _ = inlineClip(t, `<g clip-rule="evenodd"><clipPath id="c"><rect width="9" height="9"/></clipPath></g><rect width="64" height="64" clip-path="url(#c)"/>`)
	if !strings.Contains(out, `<g fill-rule="evenodd" style="`+clipGroupStyle+`"><rect width="9" height="9"`) {
		t.Errorf("inherited clip-rule: %s", out)
	}
}

func TestClipPathWithMaskAndCycles(t *testing.T) {
	// An element with both a clip and a mask: the clip wraps it and takes its transform.
	out, _ := inlineClip(t, `<clipPath id="c"><rect width="9" height="9"/></clipPath><mask id="m"><rect width="64" height="64" fill="#fff"/></mask>`+
		`<rect id="r" width="64" height="64" transform="translate(1 2)" clip-path="url(#c)" mask="url(#m)"/>`)
	if !strings.Contains(out, `<g transform="translate(1 2)" mask="url(#c-c)"><rect id="c-r" width="64" height="64" mask="url(#c-m)"/></g>`) {
		t.Errorf("clip with mask: %s", out)
	}

	// Root clip-path moves onto the content.
	root := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" clip-path="url(#c)"><clipPath id="c"><rect width="9" height="9"/></clipPath><rect width="64" height="64"/></svg>`)
	out, err := svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil || strings.Contains(out, "clip-path") || !strings.Contains(out, `"><g mask="url(#c-c)"><defs><mask id="c-c"`) {
		t.Errorf("root clip = (%s, %v)", out, err)
	}

	// Clips that clip each other in a loop drop the looping reference instead of recursing.
	out, _ = inlineClip(t, `<clipPath id="a" clip-path="url(#b)"><rect width="9" height="9"/></clipPath>`+
		`<clipPath id="b"><rect width="9" height="9" clip-path="url(#a)"/></clipPath>`+
		`<clipPath id="d" clip-path="url(#a)"><rect width="9" height="9"/></clipPath>`+
		`<rect width="64" height="64" clip-path="url(#d)"/>`)
	if strings.Contains(out, `mask="url(#c-a)"`) || strings.Contains(out, `mask="url(#c-b)"`) || !strings.Contains(out, `mask="url(#c-d)"`) {
		t.Errorf("clip cycle: %s", out)
	}

	// A clip child something else refers to keeps its id and paint outside the mask.
	out, tree := inlineClip(t, `<clipPath id="c"><rect id="r" width="9" height="9" fill="#123456"/></clipPath><use href="#r"/><rect width="64" height="64" clip-path="url(#c)"/>`)
	if r := findID(tree, "c-r"); r == nil || r.Attr("fill") != "#123456" || strings.Count(out, `width="9"`) != 2 {
		t.Errorf("referenced clip child: %s", out)
	}

	// References that name no clipPath, and basic shapes, are left as written.
	root = mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><style>.s{clip-path:circle(5px)}</style>`+
		`<clipPath id="c"><rect width="9" height="9"/></clipPath><linearGradient id="g"/>`+
		`<rect width="64" height="64" clip-path="url(#g)"/><rect class="s" width="9" height="9" clip-path="url(#nope)"/></svg>`)
	out, err = svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil || strings.Contains(out, "mask=") || strings.Contains(out, "mask:") ||
		!strings.Contains(out, `clip-path="url(#c-g)"`) || !strings.Contains(out, `clip-path:circle(5px)`) {
		t.Errorf("unconverted clips = (%s, %v)", out, err)
	}
}

func TestClipMaskUsesResolvedCascade(t *testing.T) {
	const opening = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`
	root := mustParseSVG(t, opening+`<style>
		.a{clip-path:url(#c)} .b{clip-path:none} .invalid{clip-path:url(#gradient)}
		g{opacity:.1;display:none;visibility:hidden}
		</style><defs><path id="p" d="M0 0H9V9Z"/><linearGradient id="gradient"/>
		<clipPath id="c"><use href="#p"/></clipPath></defs>
		<rect id="cancelled" class="a b" width="64" height="64"/>
		<rect id="inline" class="a" style="clip-path:none" width="64" height="64"/>
		<rect id="clipped" class="a" width="64" height="64"/>
		<rect id="invalid" class="invalid" width="64" height="64"/></svg>`)
	out, err := svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	tree := wrapSVG(t, out)
	if strings.Count(out, "mask:url(#c-c)") != 1 ||
		!strings.Contains(findID(tree, "c-clipped").Attr("style"), "mask:url(#c-c)") ||
		strings.Contains(out, "mask:url(#c-gradient)") {
		t.Fatalf("incorrect clip cascade: %s", out)
	}
	mask := findID(tree, "c-c")
	if strings.Count(out, clipGroupStyle) != 2 || mask.Children[0].Attr("style") != clipGroupStyle {
		t.Fatalf("synthetic groups can pick up vendor g rules: %s", out)
	}

	root = mustParseSVG(t, opening+`<style>.a{clip-path:url(#gradient)}</style>
		<linearGradient id="gradient"/><rect class="a" width="64" height="64"/></svg>`)
	out, err = svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil || strings.Contains(out, "mask:") || !strings.Contains(out, "clip-path:url(#c-gradient)") {
		t.Fatalf("invalid clip in an SVG without clip paths: %s, %v", out, err)
	}
}

func TestClipUseCopiesBudget(t *testing.T) {
	text := `<text id="t">` + strings.Repeat(`<tspan>a</tspan>`, 500) + `</text>`
	root := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><defs>`+text+`</defs>`+
		`<clipPath id="c">`+strings.Repeat(`<use href="#t"/>`, 100)+`</clipPath><rect width="64" height="64" clip-path="url(#c)"/></svg>`)
	_, err := svg.InlineSVG(root, mustSlot(t, 0), false)
	assertSkipReason(t, err, "svg-complex")
}

func TestClipCellsThroughUse(t *testing.T) {
	doc := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><defs><rect id="p" x="8" y="8" width="12" height="12"/></defs>`+
		`<clipPath id="c"><use href="#p" x="4"/></clipPath><rect width="64" height="64" fill="#0a0" style="clip-path:url(#c)"/></svg>`)
	grid, err := svg.SVGGrid(doc)
	if err != nil || !grid.Reliable {
		t.Fatalf("grid = (%v, %v)", grid, err)
	}
	at := func(x, y float64) int {
		return grid.N*int(y*float64(grid.N)/64.0) + int(x*float64(grid.N)/64.0)
	}
	if grid.Alpha[at(10, 14)] != 0 || grid.Alpha[at(18, 14)] != 1 || grid.Alpha[at(40, 40)] != 0 {
		t.Errorf("use clip trimming: left=%v inside=%v far=%v", grid.Alpha[at(10, 14)], grid.Alpha[at(18, 14)], grid.Alpha[at(40, 40)])
	}
}
