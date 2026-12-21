package svg_test

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	duxicons "github.com/duxlabs-dev/dux-icons"
	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/template"
)

func fixturesPath(parts ...string) string {
	all := append([]string{"..", "..", "tests", "fixtures"}, parts...)
	return filepath.Join(all...)
}

func assertSkipReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected Skip(%q), got nil", want)
	}
	got, ok := color.SkipReason(err)
	if !ok {
		t.Fatalf("expected *color.SkipError, got %T (%v)", err, err)
	}
	if want != "" && got != want {
		t.Fatalf("SkipReason = %q, want %q", got, want)
	}
}

func mustParseSVG(t *testing.T, markup string) *svg.Element {
	t.Helper()
	root, err := svg.ParseSVG([]byte(markup))
	if err != nil {
		t.Fatalf("ParseSVG failed: %v\nmarkup: %s", err, markup)
	}
	return root
}

func mustSlot(t *testing.T, padding float64, offset ...float64) color.Slot {
	t.Helper()
	var off [2]float64
	if len(offset) >= 2 {
		off = [2]float64{offset[0], offset[1]}
	}
	s, err := color.NewSlot(padding, off)
	if err != nil {
		t.Fatalf("NewSlot(%v, %v): %v", padding, off, err)
	}
	return s
}

func wrapSVG(t *testing.T, content string) *svg.Element {
	t.Helper()
	return mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">`+content+`</svg>`)
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLengthsAndViewport(t *testing.T) {
	// ParseLength absolute units.
	cases := []struct {
		in   string
		want float64
	}{
		{"48", 48},
		{" 48px ", 48},
		{"36pt", 48},
		{"25.4mm", 96},
		{"2.54cm", 96},
		{"1in", 96},
		{"3pc", 48},
		{"1.5e1", 15},
	}
	for _, tc := range cases {
		got, ok := svg.ParseLength(tc.in)
		if !ok || math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("ParseLength(%q) = (%v, %v), want (%v, true)", tc.in, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "100%", "2em", "abc", "12 px px"} {
		if _, ok := svg.ParseLength(bad); ok {
			t.Errorf("ParseLength(%q) unexpectedly succeeded", bad)
		}
	}

	// ViewBox mapping.
	tr, vp, err := svg.PlaceViewport(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"/>`), mustSlot(t, 0.2))
	if err != nil {
		t.Fatal(err)
	}
	if tr != "translate(12.8 12.8) scale(1.6)" {
		t.Errorf("transform = %q", tr)
	}
	for i, want := range [4]float64{12.8, 12.8, 38.4, 38.4} {
		if math.Abs(vp[i]-want) > 1e-4 {
			t.Errorf("viewport[%d] = %v, want %v", i, vp[i], want)
		}
	}

	// Origin and offset.
	tr, _, err = svg.PlaceViewport(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-8,-8 16 16"/>`), mustSlot(t, 0.25, 0.0, -2.0))
	if err != nil || tr != "translate(32 30) scale(2)" {
		t.Errorf("origin/offset = (%q, %v)", tr, err)
	}

	// Missing viewBox falls back to width/height with units.
	tr, vp, err = svg.PlaceViewport(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="32pt" height="16pt"/>`), mustSlot(t, 0.16))
	if err != nil || tr != "translate(10.24 21.12) scale(1.02)" {
		t.Errorf("fallback = (%q, %v)", tr, err)
	}
	for i, want := range [4]float64{10.24, 21.12, 43.52, 21.76} {
		if math.Abs(vp[i]-want) > 1e-4 {
			t.Errorf("vp[%d] = %v, want %v", i, vp[i], want)
		}
	}

	// Width only derives height from viewBox aspect ratio.
	_, vp, err = svg.PlaceViewport(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="10mm" viewBox="0 0 20 10"/>`), mustSlot(t, 0.25))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [4]float64{16, 24, 32, 16} {
		if math.Abs(vp[i]-want) > 1e-4 {
			t.Errorf("width-only vp[%d] = %v, want %v", i, vp[i], want)
		}
	}

	// preserveAspectRatio="none" stretches.
	tr, _, err = svg.PlaceViewport(
		mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10" viewBox="0 0 10 10" preserveAspectRatio="none"/>`),
		mustSlot(t, 0.25),
	)
	if err != nil || tr != "translate(16 24) scale(3.2 1.6)" {
		t.Errorf("aspect none = (%q, %v)", tr, err)
	}

	// preserveAspectRatio meet and slice.
	aspectCases := []struct {
		aspect string
		want   string
	}{
		{"", "translate(24 24) scale(1.6)"},
		{"xMinYMid meet", "translate(16 24) scale(1.6)"},
		{"xMaxYMax", "translate(32 24) scale(1.6)"},
		{"xMinYMin slice", "translate(16 24) scale(3.2)"},
		{"xMidYMax slice", "translate(16 8) scale(3.2)"},
	}
	for _, tc := range aspectCases {
		doc := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10" viewBox="0 0 10 10" preserveAspectRatio="` + tc.aspect + `"/>`
		tr, vp, err := svg.PlaceViewport(mustParseSVG(t, doc), mustSlot(t, 0.25))
		if err != nil || tr != tc.want {
			t.Errorf("aspect %q: got (%q, %v), want %q", tc.aspect, tr, err, tc.want)
		}
		for i, want := range [4]float64{16, 24, 32, 16} {
			if math.Abs(vp[i]-want) > 1e-4 {
				t.Errorf("aspect %q vp[%d] = %v, want %v", tc.aspect, i, vp[i], want)
			}
		}
	}

	// Unusable sizes are skipped.
	skipCases := []struct {
		markup string
		reason string
	}{
		{`<svg xmlns="http://www.w3.org/2000/svg"/>`, "no-size"},
		{`<svg xmlns="http://www.w3.org/2000/svg" width="100%" height="100%"/>`, "no-size"},
		{`<svg xmlns="http://www.w3.org/2000/svg" width="24"/>`, "no-size"},
		{`<svg xmlns="http://www.w3.org/2000/svg" width="0" height="24"/>`, "no-size"},
		{`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 0 24"/>`, "empty-viewbox"},
	}
	for _, tc := range skipCases {
		_, _, err := svg.PlaceViewport(mustParseSVG(t, tc.markup), mustSlot(t, 0.16))
		assertSkipReason(t, err, tc.reason)
	}

	// Malformed viewBox is ignored when width/height exist.
	tr, _, err = svg.PlaceViewport(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 -5 x"/>`), mustSlot(t, 0.25))
	if err != nil || tr != "translate(16 16) scale(1.333333)" {
		t.Errorf("malformed viewBox fallback = (%q, %v)", tr, err)
	}
}

func TestScopeCSS(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`.a{fill:red}`, `#S .c-a{fill:red}`},
		{`circle { fill: #ffcc00 }`, `#S circle{fill: #ffcc00}`},
		{`#mark, g > .dot.big{x:1}`, `#S #c-mark,#S g > .c-dot.c-big{x:1}`},
		{`*{y:2}`, `#S *{y:2}`},
		{`svg{fill:red}`, `#S{fill:red}`},
		{`SVG:hover{fill:red}`, `#S:hover{fill:red}`},
		{`:root .a{fill:red}`, `#S .c-a{fill:red}`},
		{`:ROOT[data-x="a.b"] .a{fill:red}`, `#S[data-x="a.b"] .c-a{fill:red}`},
		{`svg.dark path{fill:red}`, `#S.c-dark path{fill:red}`},
		{`svgfoo{fill:red}`, `#S svgfoo{fill:red}`},
		{`svg-icon{fill:red}`, `#S svg-icon{fill:red}`},
		{`.a{fill:#fff;opacity:.5;stroke:url(#g);mask:url('#m')}`, `#S .c-a{fill:#fff;opacity:.5;stroke:url(#c-g);mask:url(#c-m)}`},
		{`[class~="a.b"] .x{c:d}`, `#S [class~="a.b"] .c-x{c:d}`},
		{`.a:not(.b){c:d}`, `#S .c-a:not(.c-b){c:d}`},
		{
			`<!-- /* note { */ @charset "utf-8"; @import url("x.css");` + "\n" +
				`.a{b:c} @media (min-width: 1px) { .d , e {f:g} } @font-face{font-family:"X.y"} -->`,
			`#S .c-a{b:c}@media (min-width: 1px){#S .c-d,#S e{f:g}}@font-face{font-family:"X.y"}`,
		},
	}
	for _, tc := range cases {
		got, err := svg.ScopeCSS(tc.in, "S", "c-")
		if err != nil {
			t.Fatalf("ScopeCSS(%q) error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ScopeCSS(%q):\n got: %q\nwant: %q", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{`.a{b:c`, `.a}`, `garbage`, `{a:b}`} {
		_, err := svg.ScopeCSS(bad, "S", "c-")
		assertSkipReason(t, err, "css")
	}
}

func TestParseSVGSecurityAndGzip(t *testing.T) {
	// Plain internal literal entities (like alpha.svg's &accent;) resolve safely without DTD fetching.
	alphaBytes, err := os.ReadFile(fixturesPath("data", "icons", "hicolor", "scalable", "apps", "alpha.svg"))
	if err != nil {
		t.Fatal(err)
	}
	alphaRoot, err := svg.ParseSVG(alphaBytes)
	if err != nil {
		t.Fatalf("expected alpha.svg literal entity to parse cleanly, got %v", err)
	}
	alphaSlot, _ := color.NewSlot(0, [2]float64{0, 0})
	alphaInlined, err := svg.InlineSVG(alphaRoot, alphaSlot, true)
	if err != nil {
		t.Fatalf("InlineSVG(alpha.svg) failed: %v", err)
	}
	if !strings.Contains(alphaInlined, `stop-color="#ff8800"`) {
		t.Fatalf("expected &accent; entity to expand to #ff8800 in %s", alphaInlined)
	}

	// Nested entity expansions, external DTD refs, and malformed XML must be rejected cleanly.
	entityCases := []struct {
		name string
		data []byte
	}{
		{
			"billion laughs",
			[]byte(`<!DOCTYPE lolz [
<!ENTITY lol "lol">
<!ENTITY lol1 "&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;">
<!ENTITY lol2 "&lol1;&lol1;&lol1;&lol1;&lol1;&lol1;&lol1;&lol1;&lol1;&lol1;">
]><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><text>&lol2;</text></svg>`),
		},
		{
			"unused entity in doctype",
			[]byte(`<!DOCTYPE svg [ <!ENTITY secret SYSTEM "file:///etc/passwd"> ]><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8"/></svg>`),
		},
		{
			"lowercase entity keyword",
			[]byte(`<!DOCTYPE svg [ <!entity x "y"> ]><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8"/></svg>`),
		},
		{
			"unknown entity reference",
			[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><text>&custom;</text></svg>`),
		},
		{"trailing garbage", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect/></svg>trailing`)},
		{"multiple roots", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/><svg xmlns="http://www.w3.org/2000/svg"/>`)},
		{"mismatched tags", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect></svg>`)},
		{"not xml", []byte(`not xml at all`)},
	}
	for _, tc := range entityCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svg.ParseSVG(tc.data)
			assertSkipReason(t, err, "invalid-xml")
		})
	}

	// Plain DOCTYPE without <!ENTITY is stripped cleanly.
	docWithDoctype := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
<!-- comment -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"
     xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape"
     xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd"
     xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
     id="svg1" width="48" height="48" viewBox="0 0 48 48" fill="#102030"
     inkscape:version="1.3" sodipodi:docname="alpha.svg" onload="init()" onclick="hack()">
  <title>Alpha</title>
  <desc>Desc</desc>
  <sodipodi:namedview id="namedview1" pagecolor="#ffffff"/>
  <metadata id="metadata1"><rdf:RDF/></metadata>
  <foreignObject width="10" height="10"><div/></foreignObject>
  <defs id="defs1">
    <linearGradient id="grad" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#ff8800"/>
      <stop offset="1" stop-color="#ffffff"/>
    </linearGradient>
    <linearGradient id="grad2" xlink:href="#grad" gradientTransform="rotate(90)"/>
    <rect id="tile" width="12" height="12" rx="2" inkscape:label="tile"/>
  </defs>
  <clipPath id="clip"><rect width="48" height="30"/></clipPath>
  <rect id="bg" x="4" y="4" width="40" height="40" rx="8" fill="url(#grad)" style="stroke:url(#grad2);stroke-width:2"/>
  <use xlink:href="#tile" x="10" y="10"/>
  <use href="#tile" x="26" y="26" clip-path="url('#clip')"/>
  <text x="6" y="42" font-size="6">a <tspan font-weight="bold">b</tspan> &lt;c&gt;</text>
  <script>init = function() {}</script>
</svg>`
	content, err := svg.InlineSVG(mustParseSVG(t, docWithDoctype), mustSlot(t, 0.16), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"inkscape", "sodipodi", "rdf", "metadata", "namedview", "<title", "<desc", "<script", "<foreignObject", "onload", "onclick", "DOCTYPE", "<?xml", "<!--"} {
		if strings.Contains(content, gone) {
			t.Errorf("inlined content unexpectedly contains %q: %s", gone, content)
		}
	}
	tree := wrapSVG(t, content)
	ids := make(map[string]int)
	var hrefs []string
	for _, el := range tree.Iter() {
		if id := el.Attr("id"); id != "" {
			ids[id]++
			if !strings.HasPrefix(id, "c-") && !strings.HasPrefix(id, "dx-") {
				t.Errorf("unprefixed id %q", id)
			}
		}
		if h := el.Href(); h != "" {
			hrefs = append(hrefs, h)
		}
	}
	for id, cnt := range ids {
		if cnt != 1 {
			t.Errorf("duplicate id %q", id)
		}
	}
	if strings.Join(hrefs, ",") != "#c-grad,#c-tile,#c-tile" {
		t.Errorf("hrefs = %v", hrefs)
	}
	if !strings.Contains(content, `>a <tspan font-weight="bold">b</tspan> &lt;c&gt;</text>`) {
		t.Errorf("missing escaped text/tspan in %s", content)
	}
	if !strings.Contains(content, `<defs><mask id="c-clip" `) || strings.Contains(content, "clip-path") {
		t.Errorf("bare clipPath not a <mask> in <defs>: %s", content)
	}

	// Non-SVG roots.
	for _, notSVG := range []string{`<html xmlns="http://www.w3.org/1999/xhtml"/>`, `<svg xmlns="http://example.invalid/other"/>`} {
		_, err := svg.ParseSVG([]byte(notSVG))
		assertSkipReason(t, err, "not-svg")
	}

	// Gzip valid fixture (.svgz).
	svgz, err := os.ReadFile(fixturesPath("data", "icons", "hicolor", "scalable", "apps", "zipped.svgz"))
	if err != nil {
		t.Fatal(err)
	}
	zRoot, err := svg.ParseSVG(svgz)
	if err != nil {
		t.Fatal(err)
	}
	zInlined, err := svg.InlineSVG(zRoot, mustSlot(t, 0.16), false)
	if err != nil || !strings.Contains(zInlined, `<path id="c-z"`) {
		t.Errorf("zipped.svgz inline = (%q, %v)", zInlined, err)
	}

	// Bad gzip.
	_, err = svg.ParseSVG([]byte("\x1f\x8bnot really gzip"))
	assertSkipReason(t, err, "bad-gzip")

	// Gzip bomb exceeding MaxSourceBytes is rejected without unbounded inflation.
	payload := append([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><!--`), bytes.Repeat([]byte("A"), raster.MaxSourceBytes)...)
	payload = append(payload, []byte(`--><rect width="8" height="8"/></svg>`)...)
	bomb := gzipBytes(t, payload)
	_, err = svg.ParseSVG(bomb)
	assertSkipReason(t, err, "too-large")
}

func TestInlineSVGBehavior(t *testing.T) {
	slot := mustSlot(t, 0.16)

	// Root becomes group preserving presentation attrs and dropping viewBox/version/transform.
	out, err := svg.InlineSVG(mustParseSVG(t,
		`<svg xmlns="http://www.w3.org/2000/svg" id="top" class="a b" fill="none" stroke="#000" `+
			`width="8" height="8" viewBox="0 0 8 8" version="1.1" transform="rotate(5)"><path d="M0 0h8"/></svg>`,
	), slot, false)
	if err != nil {
		t.Fatal(err)
	}
	want := `<g id="c-top" transform="translate(10.24 10.24) scale(5.44)" class="c-a c-b" fill="none" stroke="#000"><path d="M0 0h8"/></g>`
	if out != want {
		t.Errorf("root attrs:\n got: %s\nwant: %s", out, want)
	}

	// No namespace treated as SVG.
	out, err = svg.InlineSVG(mustParseSVG(t, `<svg viewBox="0 0 8 8"><rect width="8" height="8"/></svg>`), slot, false)
	if err != nil || out != `<g id="dx-content" transform="translate(10.24 10.24) scale(5.44)"><rect width="8" height="8"/></g>` {
		t.Errorf("no-ns = (%q, %v)", out, err)
	}

	// Viewport clipped with mask; no mask when clip=false or overflow visible/auto.
	clipped, err := svg.InlineSVG(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10" viewBox="0 0 10 10"><rect width="99" height="99"/></svg>`), slot, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(clipped, `<mask id="dx-clip" maskUnits="userSpaceOnUse" x="10.24" y="21.12" width="43.52" height="21.76"><rect x="10.24" y="21.12" width="43.52" height="21.76" fill="#fff"/></mask><g mask="url(#dx-clip)">`) {
		t.Errorf("unexpected clip mask: %s", clipped)
	}
	if strings.Contains(clipped, "clip-path") {
		t.Errorf("must not use clip-path: %s", clipped)
	}
	for _, ov := range []string{` overflow="visible"`, ` overflow="auto"`, ` style="fill:red;overflow:visible"`} {
		o, err := svg.InlineSVG(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"`+ov+`><rect width="8" height="8"/></svg>`), slot, true)
		if err != nil || strings.Contains(o, "<mask") {
			t.Errorf("overflow %q should omit mask: (%s, %v)", ov, o, err)
		}
	}

	// Styled SVG fixture: style hoisted before content and scoped.
	styledBytes, err := os.ReadFile(fixturesPath("data", "icons", "hicolor", "scalable", "apps", "styled.svg"))
	if err != nil {
		t.Fatal(err)
	}
	styledOut, err := svg.InlineSVG(mustParseSVG(t, string(styledBytes)), slot, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(styledOut, "<style") != 1 || !strings.HasPrefix(styledOut, `<style type="text/css">`) {
		t.Errorf("style placement unexpected: %s", styledOut)
	}
	styledTree := wrapSVG(t, styledOut)
	var styleText string
	for _, el := range styledTree.Iter() {
		if el.Local == "style" {
			styleText = el.IterText()
		}
	}
	if !strings.HasPrefix(styleText, `#dx-content{stroke-linecap: round;}#dx-content .c-plate{fill: #20304a;}`) {
		t.Errorf("scoped style prefix wrong: %q", styleText)
	}
	if !strings.Contains(styleText, `#dx-content circle{fill: #ffcc00;}`) ||
		!strings.Contains(styleText, `#dx-content #c-mark{stroke: url(#c-ink); stroke-width: 2; fill: none;}`) {
		t.Errorf("scoped rules missing: %q", styleText)
	}
	if !strings.Contains(styledOut, `class="c-dot c-big"`) || !strings.Contains(styledOut, `id="c-ink"`) {
		t.Errorf("class/id rewrite missing: %s", styledOut)
	}

	// A <clipPath> becomes a <mask>, wrapped in <defs> only outside one.
	docClip := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8">%s<rect width="8" height="8" clip-path="url(#k)"/></svg>`
	bareClip, err := svg.InlineSVG(mustParseSVG(t, strings.ReplaceAll(docClip, "%s", `<clipPath id="k"><rect width="4" height="4"/></clipPath>`)), slot, false)
	if err != nil || !strings.Contains(bareClip, `<defs><mask id="c-k" `) || !strings.Contains(bareClip, `<rect width="4" height="4" style="`+clipPaint+`"/></g></mask></defs>`) {
		t.Errorf("bare clipPath = (%s, %v)", bareClip, err)
	}
	nestedClip, err := svg.InlineSVG(mustParseSVG(t, strings.ReplaceAll(docClip, "%s", `<defs><g><clipPath id="k"><rect width="4" height="4"/></clipPath></g></defs>`)), slot, false)
	if err != nil || strings.Count(nestedClip, "<defs>") != 1 {
		t.Errorf("nested clipPath = (%s, %v)", nestedClip, err)
	}

	// External refs skipped, data URI and <a> kept.
	extBase := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 8 8">%s</svg>`
	for _, body := range []string{
		`<image xlink:href="photo.png" width="8" height="8"/>`,
		`<image href="file:///tmp/photo.png" width="8" height="8"/>`,
		`<use xlink:href="sprites.svg#a"/>`,
		`<linearGradient id="g" href="https://example.invalid/g.svg#g"/><rect fill="url(#g)" width="8" height="8"/>`,
	} {
		_, err := svg.InlineSVG(mustParseSVG(t, strings.ReplaceAll(extBase, "%s", body)), slot, true)
		assertSkipReason(t, err, "external-ref")
	}
	dataImg, err := svg.InlineSVG(mustParseSVG(t, strings.ReplaceAll(extBase, "%s", `<image href=" data:image/png;base64,AAAA" width="8" height="8"/>`)), slot, true)
	if err != nil || !strings.Contains(dataImg, `href="data:image/png;base64,AAAA"`) {
		t.Errorf("data image = (%s, %v)", dataImg, err)
	}
	linkOut, err := svg.InlineSVG(mustParseSVG(t, strings.ReplaceAll(extBase, "%s", `<a href="https://example.invalid/"><rect width="8" height="8"/></a>`)), slot, true)
	if err != nil || !strings.Contains(linkOut, `href="https://example.invalid/"`) {
		t.Errorf("link = (%s, %v)", linkOut, err)
	}

	// Empty document after stripping non-rendered elements.
	_, err = svg.InlineSVG(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><title>t</title></svg>`), slot, true)
	assertSkipReason(t, err, "empty")

	// InlineSVGSlots produces one result per slot in a single walk.
	multi, err := svg.InlineSVGSlots(
		mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8"/></svg>`),
		[]color.Slot{slot, mustSlot(t, 0)},
		false,
	)
	if err != nil || len(multi) != 2 || multi[0] == multi[1] || !strings.Contains(multi[1], "scale(8)") {
		t.Errorf("InlineSVGSlots = (%v, %v)", multi, err)
	}
}

func TestPathPointsExtentAndFitGlyph(t *testing.T) {
	boxOf := func(d string) [4]float64 {
		pts, err := svg.PathPoints(d, nil)
		if err != nil {
			t.Fatalf("PathPoints(%q): %v", d, err)
		}
		x0, y0, x1, y1 := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
		for _, p := range pts[1:] {
			x0 = math.Min(x0, p[0])
			y0 = math.Min(y0, p[1])
			x1 = math.Max(x1, p[0])
			y1 = math.Max(y1, p[1])
		}
		return [4]float64{x0, y0, x1, y1}
	}
	assertBox := func(got, want [4]float64, tol float64, label string) {
		t.Helper()
		for i := range 4 {
			if math.Abs(got[i]-want[i]) > tol {
				t.Errorf("%s box[%d] = %v, want %v (full=%v)", label, i, got[i], want[i], got)
			}
		}
	}

	assertBox(boxOf("M10 10C10 0 30 0 30 10"), [4]float64{10, 2.5, 30, 10}, 1e-9, "cubic")
	assertBox(boxOf("M10 10Q20-10 30 10"), [4]float64{10, 0, 30, 10}, 1e-9, "quad")
	for _, arc := range []string{"M0 10a10 10 0 0 1 20 0", "M0 10a10 10 0 0120 0"} {
		assertBox(boxOf(arc), [4]float64{0, 0, 20, 10}, 1e-6, arc)
	}
	assertBox(boxOf("m5 5h10v10h-10z m20 0l1 1"), [4]float64{5, 5, 26, 15}, 1e-9, "relative")
	assertBox(boxOf("M0 10C0 0 10 0 10 10S20 20 20 10"), [4]float64{0, 2.5, 20, 17.5}, 1e-9, "smooth-S")
	assertBox(boxOf("M0 10Q5 0 10 10T20 10"), [4]float64{0, 5, 20, 15}, 1e-9, "smooth-T")

	for _, badPath := range []string{"M10", "10 10", "M0 0 Z 5 5", "M0 0 A 5 5 0 2 0 10 0"} {
		if _, err := svg.PathPoints(badPath, nil); err == nil {
			t.Errorf("PathPoints(%q) expected error", badPath)
		}
	}

	// ParseTransform matrix, rotate with center, skewX/skewY.
	m := svg.ParseTransform("translate(10 20) rotate(90 0 0) scale(2 3)")
	px, py := m.Apply(1, 0)
	if math.Abs(px-10) > 1e-9 || math.Abs(py-22) > 1e-9 {
		t.Errorf("ParseTransform apply(1,0) = (%v, %v), want (10, 22)", px, py)
	}
	rc := svg.ParseTransform("rotate(90 10 20)")
	rx, ry := rc.Apply(10, 20)
	if math.Abs(rx-10) > 1e-9 || math.Abs(ry-20) > 1e-9 {
		t.Errorf("rotate center moved: (%v, %v)", rx, ry)
	}
	sk := svg.ParseTransform("skewX(45) skewY(0) matrix(1 0 0 1 2 3)")
	sx, sy := sk.Apply(0, 1)
	if math.Abs(sx-6) > 1e-9 || math.Abs(sy-4) > 1e-9 {
		t.Errorf("skew+matrix = (%v, %v), want (6, 4)", sx, sy)
	}

	// SVGExtent with transforms, strokes, and hidden elements.
	extRoot := mustParseSVG(t,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`+
			`<defs><rect width="100" height="100"/></defs><path d="M0 0h100v100H0z" fill="none"/>`+
			`<g transform="translate(10 0) scale(2)"><rect x="0" y="10" width="5" height="5"/></g>`+
			`<line x1="40" y1="50" x2="60" y2="50" stroke="#000" stroke-width="4"/>`+
			`<circle cx="50" cy="90" r="2" style="display:none"/></svg>`,
	)
	ext, ok, err := svg.SVGExtent(extRoot)
	if err != nil || !ok {
		t.Fatalf("SVGExtent = (%v, %v, %v)", ext, ok, err)
	}
	assertBox(ext, [4]float64{10, 20, 62, 52}, 1e-9, "extent")

	_, ok, err = svg.SVGExtent(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg"><text>a</text></svg>`))
	if err != nil || ok {
		t.Errorf("text extent should be unknown (ok=false), got (%v, %v)", ok, err)
	}

	// FitGlyph spans GlyphSize of the drawn box.
	fgRoot := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect x="2" y="4" width="12" height="6"/></svg>`)
	markup, err := svg.FitGlyph(fgRoot, color.GlyphSize, true)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`translate\(([-\d.]+) ([-\d.]+)\) scale\(([-\d.]+)\)`)
	matches := re.FindAllStringSubmatch(markup, 2)
	if len(matches) < 2 {
		t.Fatalf("expected 2 transforms in FitGlyph output: %s", markup)
	}
	pf := func(s string) float64 {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	a, b, k := pf(matches[0][1]), pf(matches[0][2]), pf(matches[0][3])
	t1, t2, s := pf(matches[1][1]), pf(matches[1][2]), pf(matches[1][3])
	half := color.Canvas * color.GlyphSize / 2
	if math.Abs(k*(t1+s*2)+a-(32-half)) > 1e-2 ||
		math.Abs(k*(t1+s*14)+a-(32+half)) > 1e-2 ||
		math.Abs(k*(t2+s*7)+b-32) > 1e-2 {
		t.Errorf("FitGlyph alignment mismatch: %s", markup)
	}
}

func TestCleanSymbolicAndEdgeCases(t *testing.T) {
	doc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><defs><style>` +
		`.a{color:#f00}.r{fill:none;stroke:CurrentColor!important;stroke-width:2}.h{display:none}.g{fill:url(#g)}` +
		`.keep{background-color:#f00;my-stop-color:#0f0;stop-color:rgb(255,0,0);flood-color:white;lighting-color:CurrentColor}` +
		`</style></defs><path class="a" style="fill:currentColor" d="M0 0h4v4z"/><rect fill="CurrentColor"/></svg>`
	root := svg.CleanSymbolic(mustParseSVG(t, doc))
	var css string
	for _, el := range root.Iter() {
		if el.Local == "style" {
			css = el.IterText()
		}
	}
	wantCSS := `.a{color:#000}.r{fill:none;stroke:#000!important;stroke-width:2}.h{display:none}.g{fill:url(#g)}` +
		`.keep{background-color:#f00;my-stop-color:#0f0;stop-color:#000;flood-color:#000;lighting-color:#000}`
	if css != wantCSS {
		t.Errorf("CleanSymbolic css:\n got: %q\nwant: %q", css, wantCSS)
	}
	inlined, err := svg.InlineSVG(root, mustSlot(t, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(inlined), "currentcolor") {
		t.Errorf("currentColor remained after CleanSymbolic: %s", inlined)
	}
	if !strings.Contains(inlined, `style="fill:#000"`) || !strings.Contains(inlined, `fill="#000"`) {
		t.Errorf("attribute currentColor not replaced: %s", inlined)
	}

	// Edge case: paint declaration at index 0.
	zeroRoot := svg.CleanSymbolic(mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><style>color:red</style></svg>`))
	for _, el := range zeroRoot.Iter() {
		if el.Local == "style" && el.IterText() != "color:#000" {
			t.Errorf("index-0 CleanSymbolic css = %q, want color:#000", el.IterText())
		}
	}
}

func TestStripSVGPlateAndDropElements(t *testing.T) {
	zen := `<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024" viewBox="0 0 1024 1024" fill="none">` +
		`<g clip-path="url(#c)"><path d="M0 0h1024v1024H0z" fill="none"/>` +
		`<rect width="1024" height="1024" rx="185" fill="#202020"/>` +
		`<circle cx="512" cy="512" r="134" stroke="#F2F0E3" stroke-width="30"/></g>` +
		`<defs><clipPath id="c"><rect width="1024" height="1024" fill="white"/></clipPath></defs></svg>`
	root := mustParseSVG(t, zen)
	stripped, err := svg.StripSVGPlate(root)
	if err != nil || !stripped {
		t.Fatalf("StripSVGPlate(zen) = (%v, %v), want (true, nil)", stripped, err)
	}
	out, _ := svg.InlineSVG(root, mustSlot(t, 0), false)
	if strings.Contains(out, "#202020") || !strings.Contains(out, "<circle") || !strings.Contains(out, `<g mask="url(#c-c)">`) {
		t.Errorf("zen plate stripping mismatch: %s", out)
	}

	for _, plate := range []string{
		`<rect width="1024" height="1024" fill="url(#g)"/>`,
		`<rect width="700" height="700" fill="#202020"/>`,
		`<path d="M0 0h1024v1024H0z" fill="#202020"/>`,
	} {
		r := mustParseSVG(t, strings.ReplaceAll(zen, `<rect width="1024" height="1024" rx="185" fill="#202020"/>`, plate))
		ok, err := svg.StripSVGPlate(r)
		if err != nil || ok {
			t.Errorf("plate %q unexpectedly stripped: (%v, %v)", plate, ok, err)
		}
	}

	// Unpainted artboards are skipped and the real plate behind them is stripped.
	for _, artboard := range []string{
		`<rect width="64" height="64" fill="#fff" fill-opacity="0"/>`,
		`<rect width="64" height="64" style="fill:#fff;fill-opacity:0"/>`,
		`<rect width="64" height="64" fill="#fff" opacity="0%"/>`,
		`<rect width="64" height="64" fill="transparent"/>`,
	} {
		r := mustParseSVG(t,
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`+artboard+
				`<rect width="64" height="64" fill="#202020"/><circle cx="32" cy="32" r="9" fill="#fff"/></svg>`,
		)
		ok, err := svg.StripSVGPlate(r)
		if err != nil || !ok {
			t.Fatalf("artboard %q: (%v, %v)", artboard, ok, err)
		}
		ext, extOK, err := svg.SVGExtent(r)
		if err != nil || !extOK || ext != [4]float64{23, 23, 41, 41} {
			t.Errorf("artboard %q extent = (%v, %v, %v)", artboard, ext, extOK, err)
		}
	}

	// Plates kept when removing would break references or empty the icon.
	head := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 64 64">`
	dot := `<circle cx="32" cy="32" r="9" fill="#fff"/>`
	keptCases := []string{
		`<defs><rect id="bg" width="64" height="64" fill="#202020"/><mask id="m"><use href="#bg"/></mask></defs><use xlink:href="#bg"/><g mask="url(#m)">` + dot + `</g>`,
		`<rect id="bg" width="64" height="64" fill="#202020"/><clipPath id="c"><use href="#bg"/></clipPath>` + dot,
		`<defs><linearGradient id="g"><stop stop-color="#fff"/></linearGradient></defs><rect width="64" height="64" fill="#202020"/>`,
		`<rect width="64" height="64" fill="#202020"/><circle cx="32" cy="32" r="9" fill="#fff" fill-opacity="0"/>`,
	}
	for _, body := range keptCases {
		r := mustParseSVG(t, head+body+`</svg>`)
		before := len(r.Iter())
		ok, err := svg.StripSVGPlate(r)
		if err != nil || ok || len(r.Iter()) != before {
			t.Errorf("kept plate %q modified: (%v, %v)", body, ok, err)
		}
	}

	// DropElements errors.
	rDrop := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect/><circle/></svg>`)
	for _, bad := range [][]int{{-1}, {0}, {99}, {1, 1}} {
		_, err := svg.DropElements(rDrop, bad)
		assertSkipReason(t, err, "mark")
	}
	if _, err := svg.DropElements(rDrop, []int{1}); err != nil {
		t.Fatalf("DropElements([1]): %v", err)
	}
	if len(rDrop.Iter()) != 2 || rDrop.Children[0].Local != "circle" {
		t.Errorf("after DropElements([1]): %+v", rDrop.Children)
	}
}

func TestPaintColorsSVGTintAndLevels(t *testing.T) {
	gradRoot := mustParseSVG(t,
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs>`+
			`<linearGradient id="g1"><stop stop-color="#ff0000"/><stop offset="1" style="stop-color:#0000ff"/></linearGradient>`+
			`<linearGradient id="g2" xlink:href="#g1" x2="1"/>`+
			`<radialGradient id="g3" href="#g2"/>`+
			`<linearGradient id="own" href="#g1"><stop stop-color="#00ff00"/></linearGradient>`+
			`<linearGradient id="a" href="#b"/><linearGradient id="b" href="#a"/></defs></svg>`,
	)
	ids := make(map[string]*svg.Element)
	for _, el := range gradRoot.Iter() {
		if id := el.Attr("id"); id != "" {
			ids[id] = el
		}
	}
	for _, paint := range []string{"url(#g2)", "url(#g3)"} {
		got := svg.PaintColors(paint, ids)
		if len(got) != 2 || got[0] != [3]uint8{255, 0, 0} || got[1] != [3]uint8{0, 0, 255} {
			t.Errorf("PaintColors(%q) = %v", paint, got)
		}
	}
	if got := svg.PaintColors("url(#own)", ids); len(got) != 1 || got[0] != [3]uint8{0, 255, 0} {
		t.Errorf("PaintColors(own) = %v", got)
	}
	if got := svg.PaintColors("url(#a)", ids); len(got) != 0 {
		t.Errorf("PaintColors(cycle) = %v, want empty", got)
	}

	tint := func(body string) (string, func(string) float64) {
		r := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">`+body+`</svg>`)
		mode, row, err := svg.SVGTint(r)
		if err != nil {
			t.Fatal(err)
		}
		if row[4] > 0 {
			t.Fatalf("positive alpha offset %v in %s", row[4], body)
		}
		alpha := func(hex string) float64 {
			rgb, err := color.RGB01(hex)
			if err != nil {
				t.Fatal(err)
			}
			v := row[0]*rgb[0] + row[1]*rgb[1] + row[2]*rgb[2] + row[3]
			v = math.Max(0, math.Min(1, v))
			return math.Round(v*1e6) / 1e6
		}
		return mode, alpha
	}

	mode, alpha := tint(`<rect width="5" height="5" style="fill:#ddd"/><path d="M0 0h9v9H0z"/><circle cx="5" cy="5" r="2" fill="#784421"/>`)
	if mode != "luma-holes" || alpha("#000000") != 1 || alpha("#784421") != 1 || alpha("#dddddd") != 0 {
		t.Errorf("luma-holes: mode=%q alphas=(%v,%v,%v)", mode, alpha("#000000"), alpha("#784421"), alpha("#dddddd"))
	}

	mode, alpha = tint(
		`<defs><pattern id="p"><rect fill="#f00"/><rect fill="#d70000"/><rect fill="#af0000"/><rect fill="#870000"/><rect fill="#5f0000"/></pattern></defs>` +
			`<path d="M3 3h6v6H3z" style="fill:#080808"/><path d="M1 1h7v7H1z" style="fill:url(#p)"/>`,
	)
	if mode != "depth" || alpha("#080808") != 0 || alpha("#5f0000") != 1 || alpha("#ff0000") != 1 {
		t.Errorf("depth: mode=%q alphas=(%v,%v,%v)", mode, alpha("#080808"), alpha("#5f0000"), alpha("#ff0000"))
	}

	mode, _ = tint(`<path d="M0 0h10v10H0z" opacity="0.2"/><path d="M1 1h8v8H1z" fill="#ff9f05"/>`)
	if mode != "depth" {
		t.Errorf("faint shadow mode = %q, want depth", mode)
	}
	mode, _ = tint(`<path d="M0 0h9v9z" fill="#3050a0"/><circle r="2" fill="rgb(40,70,150)"/>`)
	if mode != "solid" {
		t.Errorf("solid mode = %q, want solid", mode)
	}

	// A rainbow of segments has no lightness split that keeps its parts whole.
	mode, _ = tint(`<path d="M0 0h2v9H0z" fill="#7b5233"/><path d="M2 0h1v9H2z" fill="#6c4a94"/><path d="M3 0h1v9H3z" fill="#3a6fc4"/>` +
		`<path d="M4 0h2v9H4z" fill="#9ccd5f"/><path d="M6 0h1v9H6z" fill="#f2d86b"/><path d="M7 0h2v9H7z" fill="#fb9168"/>`)
	if mode != "solid" {
		t.Errorf("rainbow mode = %q, want solid", mode)
	}
	// One hue on each side of the cut still splits by lightness.
	mode, _ = tint(`<path d="M0 0h9v9H0z" fill="#f59a23"/><circle cx="5" cy="5" r="2" fill="#1d2f8a"/><circle cx="2" cy="2" r="1" fill="#2a3f9e"/>`)
	if mode == "solid" {
		t.Errorf("two-hue mode = %q, want a lightness split", mode)
	}

	_, alpha = tint(`<linearGradient id="g"><stop stop-color="#000"/><stop offset="1" stop-color="#fff"/></linearGradient><path d="M0 0h9v9H0z" fill="url(#g)"/><path d="M0 0h2v2H0z" fill="#fff"/>`)
	midCount := 0
	for v := 0; v < 256; v += 8 {
		a := alpha(color.ToHex([3]uint8{uint8(v), uint8(v), uint8(v)}))
		if a > 0 && a < 1 {
			midCount++
		}
	}
	if midCount > 2 {
		t.Errorf("gradient ramp too shallow: %d intermediate steps", midCount)
	}

	// ToneLevels and SVGTones with outlines=true.
	if _, ok := svg.ToneLevels(nil); ok {
		t.Errorf("ToneLevels(nil) should be false")
	}
	levels, ok := svg.ToneLevels([]raster.Tone{{Luma: 0.1, Weight: 0.25}, {Luma: 0.5, Weight: 0.5}, {Luma: 0.9, Weight: 0.25}})
	if !ok || levels != [3]float64{0.1, 0.5, 0.9} {
		t.Errorf("ToneLevels = (%v, %v)", levels, ok)
	}
	outlineDoc := mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect x="10" y="10" width="44" height="44" fill="none" stroke="#fff" stroke-width="2"/></svg>`)
	tones, err := svg.SVGTones(outlineDoc, true)
	if err != nil || len(tones) != 1 || math.Abs(tones[0].Luma-1.0) > 1e-9 || tones[0].Weight <= 0 {
		t.Errorf("SVGTones(outlines=true) = (%v, %v)", tones, err)
	}
}

func TestCutoutMarkup(t *testing.T) {
	tmp := t.TempDir()
	pngPath := filepath.Join(tmp, "cut.png")
	pngBytes, err := raster.EncodePNG(2, 2, bytes.Repeat([]byte{255, 255, 255, 255}, 4))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	markup, err := svg.CutoutMarkup(pngPath, color.GlyphSize, "#e5efff")
	if err != nil {
		t.Fatal(err)
	}
	side := color.Canvas * color.GlyphSize / (1.0 - 2.0*color.CutoutMargin)
	for _, want := range []string{
		`<mask id="dx-cut" maskUnits="userSpaceOnUse"`,
		`xlink:href="data:image/png;base64,`,
		`fill="#e5efff" mask="url(#dx-cut)"/>`,
		`width="` + color.Fmt(side) + `"`,
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("CutoutMarkup missing %q: %s", want, markup)
		}
	}

	for _, bad := range []string{filepath.Join(tmp, "missing.png"), "relative.png"} {
		_, err := svg.CutoutMarkup(bad, color.GlyphSize, "#e5efff")
		assertSkipReason(t, err, "cutout-unreadable")
	}
	textPath := filepath.Join(tmp, "text.png")
	if err := os.WriteFile(textPath, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svg.CutoutMarkup(textPath, color.GlyphSize, "#e5efff")
	assertSkipReason(t, err, "bad-png")
}

func TestSVGGridAndBudgets(t *testing.T) {
	doc := func(body string) *svg.Element {
		return mustParseSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`+body+`</svg>`)
	}

	// Nonzero fill + stroke.
	ring := doc(`<path d="M4 4H60V60H4Z M16 16V48H48V16Z"/><line x1="0" y1="2" x2="64" y2="2" stroke="#f00" stroke-width="2"/>`)
	grid, err := svg.SVGGrid(ring)
	if err != nil {
		t.Fatal(err)
	}
	at := func(x, y float64) int {
		return grid.N*int(y*float64(grid.N)/64.0) + int(x*float64(grid.N)/64.0)
	}
	if grid.Alpha[at(32, 32)] != 0 || grid.Alpha[at(8, 32)] != 1 || grid.Alpha[at(32, 2)] <= 0.9 || grid.Color(at(32, 2))[0] <= 0.9 {
		t.Errorf("nonzero fill/stroke grid unexpected: center=%v edge=%v line=%v/%v",
			grid.Alpha[at(32, 32)], grid.Alpha[at(8, 32)], grid.Alpha[at(32, 2)], grid.Color(at(32, 2)))
	}

	// Evenodd vs nonzero holes.
	center := grid.N / 2 * (grid.N + 1)
	filled, err := svg.SVGGrid(doc(`<path d="M8 8H56V56H8Z M20 20H44V44H20Z" fill-rule="nonzero"/>`))
	if err != nil {
		t.Fatal(err)
	}
	holed, err := svg.SVGGrid(doc(`<path d="M8 8H56V56H8Z M20 20H44V44H20Z" fill-rule="evenodd"/>`))
	if err != nil {
		t.Fatal(err)
	}
	if filled.Alpha[center] != 1 || holed.Alpha[center] != 0 {
		t.Errorf("evenodd mismatch: filled=%v holed=%v", filled.Alpha[center], holed.Alpha[center])
	}

	// CSS cascade, !important, hidden elements, and reliability checks.
	css := `<style>.bg { display: none } #ghost{visibility:hidden} rect.faint{opacity:0}</style>`
	mark := `<rect x="40" y="40" width="12" height="12" fill="#f00"/>`
	for _, hidden := range []string{
		`<rect class="bg" width="64" height="64" fill="#fff"/>`,
		`<rect id="ghost" width="64" height="64"/>`,
		`<rect class="faint big" width="64" height="64"/>`,
		`<rect width="64" height="64" display="none"/>`,
		`<rect width="64" height="64" style="opacity:0"/>`,
		`<rect width="64" height="64" visibility="hidden"/>`,
		`<rect width="64" height="64" fill="none"/>`,
		`<g style="display:none"><rect width="64" height="64"/></g>`,
	} {
		r := doc(css + hidden + mark)
		if !svg.SVGReliable(r, nil) {
			t.Errorf("expected reliable for %s", hidden)
		}
		ext, ok, err := svg.SVGExtent(r)
		if err != nil || !ok || ext != [4]float64{40, 40, 52, 52} {
			t.Errorf("hidden %s extent = (%v, %v, %v)", hidden, ext, ok, err)
		}
	}

	// Cascade !important tests.
	impCases := []struct {
		body string
		want [4]float64
	}{
		{`<style>.hide { display:none!important }</style><rect class="hide" style="display:inline" width="64" height="64"/>`, [4]float64{40, 40, 52, 52}},
		{`<style>#a { fill: none !important } rect { fill: #000 }</style><rect id="a" width="64" height="64"/>`, [4]float64{40, 40, 52, 52}},
		{`<style>.a { display: none !important }</style><rect class="a" style="display: inline ! IMPORTANT" width="64" height="64"/>`, [4]float64{0, 0, 64, 64}},
		{`<style>#a { display: inline !important } .a { display: none !important }</style><rect id="a" class="a" width="64" height="64"/>`, [4]float64{0, 0, 64, 64}},
	}
	for _, tc := range impCases {
		ext, ok, err := svg.SVGExtent(doc(tc.body + mark))
		if err != nil || !ok || ext != tc.want {
			t.Errorf("!important %q = (%v, %v, %v), want %v", tc.body, ext, ok, err, tc.want)
		}
	}

	// Unreliable documents.
	for _, body := range []string{
		`<style>rect { transform: scale(2) }</style><rect width="10" height="10"/>`,
		`<rect width="4" height="4" style="transform: translate(30px, 0)"/>`,
		`<path d="M0 0H4" stroke="#000" style="marker-end: url(#m)"/>`,
		`<path d="M0 0H64" stroke="#000" stroke-width="10%"/>`,
		`<style>g .bg { display: none }</style><g><rect class="bg" width="64" height="64"/></g>`,
		`<style>@media screen { .a { fill: none } }</style><rect class="a" width="64" height="64"/>`,
		`<style>.m { mask: url(#m) }</style><rect class="m" width="9" height="9"/>`,
		`<mask id="m"><rect width="9" height="9" fill="#fff"/></mask><g mask="url(#m)"><rect width="64" height="64"/></g>`,
		`<clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="1" height="1"/></clipPath><rect width="64" height="64" clip-path="url(#c)"/>`,
		`<clipPath id="c"><text>W</text></clipPath><rect width="64" height="64" clip-path="url(#c)"/>`,
		`<defs><g id="u"><rect width="64" height="64" clip-path="url(#c)"/></g></defs><clipPath id="c"><rect width="9" height="9"/></clipPath><use href="#u"/>`,
		`<text x="0" y="60" font-size="60">W</text>`,
		`<image width="64" height="64" href="data:image/png;base64,AA=="/>`,
	} {
		g, err := svg.SVGGrid(doc(body + mark))
		if err != nil || g.Reliable {
			t.Errorf("expected unreliable grid for %s: (reliable=%v, err=%v)", body, g != nil && g.Reliable, err)
		}
	}

	// Reliable clipPath trims what it hides.
	clippedGrid, err := svg.SVGGrid(doc(`<clipPath id="c" transform="translate(4 0)"><rect x="4" y="8" width="12" height="20"/></clipPath><g transform="translate(10 10)"><rect width="64" height="64" fill="#0a0" clip-path="url(#c)"/></g>`))
	if err != nil || !clippedGrid.Reliable {
		t.Fatalf("clipped grid = (%v, %v)", clippedGrid, err)
	}
	if clippedGrid.Alpha[at(10, 20)] != 0 || clippedGrid.Alpha[at(24, 28)] != 1 {
		t.Errorf("clip trimming wrong: outside=%v inside=%v", clippedGrid.Alpha[at(10, 20)], clippedGrid.Alpha[at(24, 28)])
	}

	// ColorScheme-Text + pseudo-class rule with no drawing props keeps SVGReliable true.
	if !svg.SVGReliable(doc(`<style>.ColorScheme-Text { color: #fff } a:hover { color: red }</style>`+mark), nil) {
		t.Errorf("non-drawing pseudo rule should stay reliable")
	}

	// Reference bomb capped by SVGWork.
	var levels strings.Builder
	levels.WriteString(`<path id="l0" d="M0 0h1v1z"/>`)
	for i := 1; i <= 6; i++ {
		levels.WriteString(`<g id="l` + strconv.Itoa(i) + `">` + strings.Repeat(`<use href="#l`+strconv.Itoa(i-1)+`"/>`, 10) + `</g>`)
	}
	bombRoot := doc(`<defs>` + levels.String() + `</defs><use href="#l6"/>`)
	start := time.Now()
	_, err = svg.Shapes(bombRoot)
	assertSkipReason(t, err, "svg-complex")
	if time.Since(start) > 5*time.Second {
		t.Errorf("reference bomb took too long: %v", time.Since(start))
	}

	// Grid work budget capped by SVGGridWork.
	zigzag := "M0 0" + strings.Repeat("L64 64L0 64", 1000)
	_, err = svg.SVGGrid(doc(`<path d="` + zigzag + `" fill="none" stroke="#000" stroke-width="64"/>`))
	assertSkipReason(t, err, "svg-complex")

	// Stylesheet work budget bounded across passes on the same root.
	var rules strings.Builder
	for i := range 4000 {
		rules.WriteString(".a{fill:#" + strconv.FormatInt(int64(i%4096), 16) + "}")
	}
	one := `<path class="a" d="M8 8H56V56H8Z"/>`
	complexDoc := doc(`<style>` + rules.String() + `</style>` + strings.Repeat(one, 200))
	if svg.SVGReliable(complexDoc, nil) {
		t.Errorf("expected complex stylesheet to fail SVGReliable")
	}
	_, err = svg.Shapes(complexDoc)
	assertSkipReason(t, err, "svg-complex")

	// Empty-rule huge stylesheet does not trip budget.
	if !svg.SVGReliable(doc(`<style>`+strings.Repeat("a ", 400000)+`</style>`+one), nil) {
		t.Errorf("ruleless stylesheet should stay reliable")
	}
}

func TestMarkupOutlinesAndTemplates(t *testing.T) {
	// Every shipped template's @tile shape outlines cleanly.
	for _, shape := range template.Shapes(nil) {
		data, err := fs.ReadFile(duxicons.Assets, "src/templates/"+shape+".svg")
		if err != nil {
			t.Fatal(err)
		}
		matches := template.TileShapeRE.FindAllString(string(data), -1)
		if len(matches) == 0 {
			t.Fatalf("no TileShapeRE match in %s", shape)
		}
		for _, m := range matches {
			rings, closed, err := svg.MarkupOutlines(m)
			if err != nil || !closed || len(rings) == 0 || len(rings[0]) < 3 {
				t.Errorf("MarkupOutlines(%s, %q) = (%d rings, %v, %v)", shape, m, len(rings), closed, err)
			}
		}
	}

	// Rounded rect, circle, ellipse, line, polyline, polygon, malformed XML/path.
	for _, tc := range []struct {
		markup string
		closed bool
		minPts int
	}{
		{`<rect x="2" y="2" width="20" height="10" rx="4"/>`, true, 28},
		{`<circle cx="32" cy="32" r="10"/>`, true, 48},
		{`<ellipse cx="10" cy="10" rx="5" ry="3"/>`, true, 48},
		{`<line x1="0" y1="0" x2="10" y2="10"/>`, false, 2},
		{`<polyline points="0,0 5,5 10,0"/>`, false, 3},
		{`<polygon points="0,0 10,0 10,10"/>`, true, 3},
	} {
		rings, closed, err := svg.MarkupOutlines(tc.markup)
		if err != nil || closed != tc.closed || len(rings) != 1 || len(rings[0]) < tc.minPts {
			t.Errorf("MarkupOutlines(%s) = (%v, %v, %v)", tc.markup, len(rings), closed, err)
		}
	}
	for _, bad := range []string{`<text>hi</text>`, `<rect width="0" height="10"/>`, `<path d="M10"/>`, `<broken`} {
		if _, _, err := svg.MarkupOutlines(bad); err == nil {
			t.Errorf("MarkupOutlines(%s) unexpectedly succeeded", bad)
		}
	}
}

func TestConcurrentSafety(t *testing.T) {
	sharedDoc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">` +
		`<style>.plate{fill:#203040} .mark{fill:#fff;stroke:#123;stroke-width:2}</style>` +
		`<rect class="plate" width="64" height="64"/><circle class="mark" cx="32" cy="32" r="12"/></svg>`
	sharedRoot := mustParseSVG(t, sharedDoc)

	slot := mustSlot(t, 0.16)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 20 {
				// Concurrent calls on a shared *Element root.
				if !svg.SVGReliable(sharedRoot, nil) {
					t.Errorf("sharedRoot unreliable")
					return
				}
				if _, ok, err := svg.SVGExtent(sharedRoot); err != nil || !ok {
					t.Errorf("sharedRoot extent: %v %v", ok, err)
					return
				}
				if _, err := svg.SVGGrid(sharedRoot); err != nil {
					t.Errorf("sharedRoot grid: %v", err)
					return
				}

				// Concurrent parses & mutations on independent roots.
				r, err := svg.ParseSVG([]byte(sharedDoc))
				if err != nil {
					t.Errorf("goroutine %d iter %d ParseSVG: %v", id, i, err)
					return
				}
				if _, err := svg.InlineSVG(r, slot, true); err != nil {
					t.Errorf("InlineSVG: %v", err)
					return
				}
				if _, _, err := svg.SVGTint(r); err != nil {
					t.Errorf("SVGTint: %v", err)
					return
				}
				svg.CleanSymbolic(r)
				if _, err := svg.FitGlyph(r, color.GlyphSize, true); err != nil {
					t.Errorf("FitGlyph: %v", err)
					return
				}
				if _, err := xml.Marshal(id); err != nil {
					t.Errorf("marshal: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
}
