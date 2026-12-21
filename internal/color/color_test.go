package color_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

var hues = []float64{250.0, 30.0, 140.0, 300.0}

var grays = [][2]string{
	{"#777777", "#888888"},
	{"#888888", "#777777"},
	{"#808080", "#808080"},
	{"#ffffff", "#fafafa"},
	{"#000000", "#050505"},
}

type lumaWeight struct {
	luma   float64
	weight float64
}

var tintArts = map[string][]lumaWeight{
	"light marks":    {{0.85, 6}, {0.95, 3}, {0.6, 1}},
	"dark marks":     {{0.08, 6}, {0.3, 2}, {0.15, 2}},
	"iso colors":     {{0.33, 3}, {0.47, 3}, {0.6, 2}, {1.0, 1}},
	"plate and face": {{0.42, 10}, {1.0, 3}},
	"faint":          {{0.75, 5}, {0.97, 5}, {0.6, 0.4}},
}

func scheme(hue float64, dark bool) color.Palette {
	var tile, glyph string
	if dark {
		tile = color.LCH(80, 40, hue)
		glyph = color.LCH(20, 12, hue)
	} else {
		tile = color.LCH(40, 45, hue)
		glyph = color.LCH(99, 2, hue)
	}
	back, _ := color.Darker(tile)
	return color.Palette{Tile: tile, Glyph: glyph, Back: back}
}

func toneOf(t *testing.T, hex string) float64 {
	t.Helper()
	rgb, err := color.ParseHex(hex)
	if err != nil {
		t.Fatalf("ParseHex(%q): %v", hex, err)
	}
	return color.RGBToLab(rgb)[0]
}

// toneLevels computes (low, median, high) luminance levels for weighted tone distributions.
func toneLevels(tones []lumaWeight) [3]float64 {
	sorted := make([]lumaWeight, len(tones))
	copy(sorted, tones)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].luma < sorted[i].luma {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	total := 0.0
	for _, tw := range sorted {
		total += tw.weight
	}
	at := func(share float64) float64 {
		seen := 0.0
		for _, tw := range sorted {
			seen += tw.weight
			if seen >= share*total {
				return tw.luma
			}
		}
		return sorted[len(sorted)-1].luma
	}
	return [3]float64{at(color.TintLevels[0]), at(0.5), at(color.TintLevels[1])}
}

var feMatrixValuesRE = regexp.MustCompile(`<feColorMatrix type="matrix" values="([^"]+)"`)

func applySVGFilter(t *testing.T, markup string, rgb [3]float64) [3]float64 {
	t.Helper()
	c := [4]float64{rgb[0], rgb[1], rgb[2], 1.0}
	matches := feMatrixValuesRE.FindAllStringSubmatch(markup, -1)
	for _, m := range matches {
		fields := strings.Fields(m[1])
		if len(fields) != 20 {
			t.Fatalf("expected 20 matrix values, got %d in %q", len(fields), m[1])
		}
		var mat [20]float64
		for i, f := range fields {
			v, err := strconv.ParseFloat(f, 64)
			if err != nil {
				t.Fatalf("parse matrix float %q: %v", f, err)
			}
			mat[i] = v
		}
		var next [4]float64
		for r := 0; r < 4; r++ {
			sum := mat[r*5+4]
			for col := 0; col < 4; col++ {
				sum += mat[r*5+col] * c[col]
			}
			next[r] = math.Min(1.0, math.Max(0.0, sum))
		}
		c = next
	}
	return [3]float64{c[0], c[1], c[2]}
}

func tintedPairs(t *testing.T) []color.Palette {
	t.Helper()
	var pairs []color.Palette
	for _, hue := range hues {
		for _, dark := range []bool{true, false} {
			s := scheme(hue, dark)
			pairs = append(pairs, s)
			delta := -4.0
			if dark {
				delta = 4.0
			}
			closeGlyph, err := color.Toned(s.Tile, toneOf(t, s.Tile)+delta)
			if err != nil {
				t.Fatal(err)
			}
			pairs = append(pairs, color.Palette{Tile: s.Tile, Glyph: closeGlyph, Back: s.Back})
		}
	}
	for _, g := range grays {
		back, err := color.Darker(g[0])
		if err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, color.Palette{Tile: g[0], Glyph: g[1], Back: back})
	}
	return pairs
}

func TestNormalizeColorAndHex(t *testing.T) {
	got, err := color.NormalizeColor("#ABC", "x")
	if err != nil || got != "#aabbcc" {
		t.Fatalf("NormalizeColor(#ABC) = (%q, %v), want #aabbcc", got, err)
	}
	got, err = color.NormalizeColor(" #6750A4 ", "x")
	if err != nil || got != "#6750a4" {
		t.Fatalf("NormalizeColor( #6750A4 ) = (%q, %v), want #6750a4", got, err)
	}
	for _, bad := range []string{"red", "#12345", "#gggggg", `#fff"/><script>`, ""} {
		_, err := color.NormalizeColor(bad, "x")
		var be *color.BuildError
		if !errors.As(err, &be) {
			t.Fatalf("NormalizeColor(%q) err = %v, want *BuildError", bad, err)
		}
	}
}

func TestDarkerAndLabRoundTrip(t *testing.T) {
	for _, hex := range []string{"#6750a4", "#9ecaff", "#0061a4", "#ffb4ab", "#69b2ff"} {
		rgbBefore, _ := color.ParseHex(hex)
		before := color.RGBToLab(rgbBefore)
		dark, err := color.Darker(hex)
		if err != nil {
			t.Fatal(err)
		}
		rgbAfter, _ := color.ParseHex(dark)
		after := color.RGBToLab(rgbAfter)
		if diff := before[0] - after[0]; math.Abs(diff-12.0) > 0.6 {
			t.Errorf("%s: L* drop = %v, want ~12", hex, diff)
		}
		hueBefore := math.Atan2(before[2], before[1]) * 180.0 / math.Pi
		hueAfter := math.Atan2(after[2], after[1]) * 180.0 / math.Pi
		if math.Abs(hueBefore-hueAfter) > 3.0 {
			t.Errorf("%s: hue shifted %v -> %v", hex, hueBefore, hueAfter)
		}
	}

	d, err := color.Darker("#2b2b40")
	if err != nil {
		t.Fatal(err)
	}
	if l := toneOf(t, d); math.Abs(l-10.0) > 0.6 {
		t.Errorf("Darker(#2b2b40) L* = %v, want ~10", l)
	}
	d0, _ := color.Darker("#000000")
	if d0 != "#1c1c1c" && toneOf(t, d0) < 9.4 {
		t.Errorf("Darker(#000000) = %s (L*=%v), unexpected", d0, toneOf(t, d0))
	}

	for _, hex := range []string{"#000000", "#ffffff", "#6750a4", "#00ff00"} {
		rgb, _ := color.ParseHex(hex)
		out := color.LabToRGBFloat(color.RGBToLab(rgb))
		got := color.ToHex([3]uint8{
			uint8(math.RoundToEven(out[0] * 255)),
			uint8(math.RoundToEven(out[1] * 255)),
			uint8(math.RoundToEven(out[2] * 255)),
		})
		if got != hex {
			t.Errorf("Lab round trip %q -> %q", hex, got)
		}
	}
}

func TestHarmonize(t *testing.T) {
	cases := [][3]float64{
		{100, 120, 110},
		{120, 100, 110},
		{0, 100, 15},
		{350, 10, 0},
		{10, 350, 0},
		{300, 100, 315},
	}
	for _, c := range cases {
		got := color.Harmonize(c[0], c[1])
		if math.Abs(got-c[2]) > 1e-6 {
			t.Errorf("Harmonize(%v, %v) = %v, want %v", c[0], c[1], got, c[2])
		}
	}
}

func TestMonoMatrixContrastAndGlyphWrap(t *testing.T) {
	for _, pair := range [][2]string{{"#9ecaff", "#003258"}, {"#003258", "#9ecaff"}} {
		matStr, err := color.MonoMatrix(pair[0], pair[1])
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(matStr)
		if len(fields) != 20 {
			t.Fatalf("expected 20 fields, got %d", len(fields))
		}
		var vals [20]float64
		for i, f := range fields {
			vals[i], _ = strconv.ParseFloat(f, 64)
		}
		black := [3]int{
			int(math.RoundToEven(vals[4] * 255)),
			int(math.RoundToEven(vals[9] * 255)),
			int(math.RoundToEven(vals[14] * 255)),
		}
		white := [3]int{
			int(math.RoundToEven((vals[0] + vals[1] + vals[2] + vals[4]) * 255)),
			int(math.RoundToEven((vals[5] + vals[6] + vals[7] + vals[9]) * 255)),
			int(math.RoundToEven((vals[10] + vals[11] + vals[12] + vals[14]) * 255)),
		}
		if black != [3]int{0x00, 0x32, 0x58} {
			t.Errorf("%v black mapped to %v", pair, black)
		}
		if white != [3]int{0x9e, 0xca, 0xff} {
			t.Errorf("%v white mapped to %v", pair, white)
		}
		if vals[15] != 0 || vals[16] != 0 || vals[17] != 0 || vals[18] != 1 || vals[19] != 0 {
			t.Errorf("alpha row = %v", vals[15:])
		}
	}

	cm := color.ContrastMatrix(2.0)
	fields := strings.Fields(cm)
	var vals [20]float64
	for i, f := range fields {
		vals[i], _ = strconv.ParseFloat(f, 64)
	}
	for _, tc := range [][2]float64{{0.5, 0.5}, {0.25, 0.0}, {0.75, 1.0}, {0.6, 0.7}} {
		got := (vals[0]+vals[1]+vals[2])*tc[0] + vals[4]
		if math.Abs(got-tc[1]) > 1e-4 {
			t.Errorf("ContrastMatrix(2.0) at %v = %v, want %v", tc[0], got, tc[1])
		}
	}

	pal := color.Palette{Tile: "#9ecaff", Glyph: "#003258", Back: "#7ba7db"}
	w1, err := color.MonoWrap("<g/>", pal, 1.0, "")
	if err != nil || strings.Count(w1, "<feColorMatrix") != 1 {
		t.Fatalf("MonoWrap(1.0) = (%q, %v)", w1, err)
	}
	w2, err := color.MonoWrap("<g/>", pal, 2.0, "back")
	if err != nil || strings.Count(w2, "<feColorMatrix") != 2 {
		t.Fatalf("MonoWrap(2.0, back) = (%q, %v)", w2, err)
	}
	mm, _ := color.MonoMatrix("#7ba7db", "#003258")
	if strings.Index(w2, cm) >= strings.Index(w2, mm) {
		t.Errorf("contrast matrix should precede mono matrix")
	}

	solid, err := color.GlyphWrap("<g/>", "#e5efff")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(solid, `values="0 0 0 0 0.89804 0 0 0 0 0.93725 0 0 0 0 1 0 0 0 1 0"`) || strings.Contains(solid, "feComposite") {
		t.Errorf("unexpected solid GlyphWrap: %s", solid)
	}
	steep, err := color.GlyphWrap("<g/>", "#e5efff", [5]float64{3.0, 3.0, 3.0, -1.5, 0.0})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(steep, `values="0 0 0 0 0.89804 0 0 0 0 0.93725 0 0 0 0 1 3 3 3 -1.5 0"`) ||
		!strings.Contains(steep, `<feComposite in2="SourceGraphic" operator="in"/>`) {
		t.Errorf("unexpected steep GlyphWrap: %s", steep)
	}
}

func TestRegexAndMaskScanning(t *testing.T) {
	// #rgb and #rrggbb in attributes and CSS rules (including closing brace without semicolon),
	// adjacent space-separated colors, url(#id) untouched, and <mask> blocks untouched.
	if got := color.FindColors(`fill="url(#abc)" x{fill:url(#add)} y="url(#123456)"`); len(got) != 0 {
		t.Errorf("url(#id) matched colors: %v", got)
	}
	if got := color.FindColors(`d="#111 #222 #334455" style="fill:#abc;stroke:#553C9A}"`); len(got) != 5 {
		t.Errorf("expected 5 color matches across spaces/CSS, got %v", got)
	}
	if got := color.FindColors(`#abcd; #12345; #12g`); len(got) != 0 {
		t.Errorf("invalid hex lengths matched: %v", got)
	}

	// Retone with CSS closing brace and #rgb.
	cssDoc := `<style>.a{fill:#553C9A}.b{fill:#F5F0FF;}.c{fill:#abc}</style><mask id="dx-clip"><rect fill="#fff"/></mask><rect fill="url(#add)" stroke="#abc"/>`
	light := toneOf(t, "#F5F0FF")
	dark := toneOf(t, "#553C9A")
	toned, err := color.Retone(cssDoc, "#9ecaff", 70.0)
	if err != nil {
		t.Fatal(err)
	}
	wantDark, _ := color.Toned("#9ecaff", dark+70.0-light)
	want70, _ := color.Toned("#9ecaff", 70.0)
	if !strings.Contains(toned, "fill:"+wantDark+"}") {
		t.Errorf("closing-brace CSS rule not retoned: %s", toned)
	}
	if !strings.Contains(toned, "fill:"+want70+";") {
		t.Errorf("semicolon CSS rule not retoned: %s", toned)
	}
	if !strings.Contains(toned, `<mask id="dx-clip"><rect fill="#fff"/></mask>`) {
		t.Errorf("mask block was modified: %s", toned)
	}
	if !strings.Contains(toned, `fill="url(#add)"`) {
		t.Errorf("url(#add) was modified: %s", toned)
	}
	if strings.Contains(toned, `stroke="#abc"`) {
		t.Errorf("#rgb stroke attribute was not retoned: %s", toned)
	}

	// Self-closing mask followed by art and another paired mask.
	selfClosing := `<mask id="m"/><rect fill="#553C9A"/><mask id="n"><rect fill="#000"/></mask>`
	retonedSelf, err := color.Retone(selfClosing, "#9ecaff")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(retonedSelf, "#553C9A") {
		t.Errorf("art after self-closing mask was not retoned: %s", retonedSelf)
	}
	if !strings.Contains(retonedSelf, `<mask id="n"><rect fill="#000"/></mask>`) {
		t.Errorf("paired mask after art was modified: %s", retonedSelf)
	}

	// ClearEdge ignores strokes inside masks and handles #rgb outside masks.
	maskedArt := `<mask id="m"><rect stroke="#000"/></mask><rect width="40" height="40" fill="#F5F0FF" stroke="#9F7AEA" stroke-width="3"/>`
	rimL := toneOf(t, "#9F7AEA")
	cleared, err := color.ClearEdge(color.Tile{Tile: "#6750a4", Glyph: "#ffffff", Back: "#473484"}, maskedArt)
	if err != nil {
		t.Fatal(err)
	}
	if diff := math.Abs(toneOf(t, cleared.Tile) - (rimL - color.OwnEdgeGap)); diff > 0.5 {
		t.Errorf("ClearEdge moved tile to L*=%v, want %v", toneOf(t, cleared.Tile), rimL-color.OwnEdgeGap)
	}
	// Short hex #rgb stroke outside mask is recognized by ClearEdge (both below-rim and floor-bounce above-rim).
	rgbStroke := `<mask id="m"><rect stroke="#000"/></mask><rect fill="#eee" stroke="#97e"/>`
	clearedRGB, err := color.ClearEdge(color.Tile{Tile: "#6750a4", Glyph: "#ffffff", Back: "#473484"}, rgbStroke)
	if err != nil {
		t.Fatal(err)
	}
	if diff := math.Abs(toneOf(t, clearedRGB.Tile) - (toneOf(t, "#97e") - color.OwnEdgeGap)); diff > 0.5 {
		t.Errorf("ClearEdge with #97e stroke moved tile to L*=%v, want %v", toneOf(t, clearedRGB.Tile), toneOf(t, "#97e")-color.OwnEdgeGap)
	}
	// When rim - OwnEdgeGap < OwnEdgeFloor, ClearEdge moves above rim instead.
	floorStroke := `<mask id="m"><rect stroke="#000"/></mask><rect fill="#eee" stroke="#75a"/>`
	clearedFloor, err := color.ClearEdge(color.Tile{Tile: "#6750a4", Glyph: "#ffffff", Back: "#473484"}, floorStroke)
	if err != nil {
		t.Fatal(err)
	}
	if diff := math.Abs(toneOf(t, clearedFloor.Tile) - (toneOf(t, "#75a") + color.OwnEdgeGap)); diff > 0.5 {
		t.Errorf("ClearEdge with #75a floor bounce moved tile to L*=%v, want %v", toneOf(t, clearedFloor.Tile), toneOf(t, "#75a")+color.OwnEdgeGap)
	}

	retonedTile, err := color.RetoneForTile(`<mask id="m"><rect fill="#fff"/></mask><rect fill="#eee" style="stroke:#75a}" data="url(#abc)"/>`, "#9ecaff", "#9ecaff")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(retonedTile, `<mask id="m"><rect fill="#fff"/></mask>`) {
		t.Errorf("RetoneForTile modified mask: %s", retonedTile)
	}
	if !strings.Contains(retonedTile, `data="url(#abc)"`) {
		t.Errorf("RetoneForTile modified url(#abc): %s", retonedTile)
	}
	if strings.Contains(retonedTile, "#eee") || strings.Contains(retonedTile, "#75a") {
		t.Errorf("RetoneForTile missed #rgb: %s", retonedTile)
	}

	// PaintTokens and FindStrayTokens.
	painted := color.PaintTokens(`<a fill="@tile" stroke="@glyph" d="@back"/><b x="foo@bar" y="&@ent" z="@bad-tok"/>`, map[string]string{
		"tile": "#111111", "glyph": "#222222", "back": "#333333",
	})
	if !strings.Contains(painted, `fill="#111111" stroke="#222222" d="#333333"`) {
		t.Errorf("PaintTokens failed: %s", painted)
	}
	stray := color.FindStrayTokens(painted)
	if len(stray) != 1 || stray[0] != "@bad-tok" {
		t.Errorf("FindStrayTokens = %v, want [@bad-tok]", stray)
	}
}

func TestTintFloorAnd528ContrastSweep(t *testing.T) {
	// Direct Contrasting check.
	if got, err := color.Contrasting("#243240", []string{"#99cbff"}); err != nil || got != "#243240" {
		t.Fatalf("Contrasting(#243240, #99cbff) = (%q, %v)", got, err)
	}
	if got, err := color.Contrasting("#888888", []string{"#777777"}); err != nil || toneOf(t, got) <= 60 {
		t.Fatalf("Contrasting(#888888, #777777) = (%q, %v), want L*>60", got, err)
	}

	assertClears := func(c01 [3]float64, tileHex, label string) {
		t.Helper()
		tile01, _ := color.RGB01(tileHex)
		if cr := color.ContrastRatio(c01, tile01); cr < color.TintContrast-0.02 {
			t.Errorf("%s: contrast %v < %v", label, cr, color.TintContrast-0.02)
		}
	}

	for _, p := range tintedPairs(t) {
		body, err := color.Contrasting(p.Glyph, []string{p.Tile})
		if err != nil {
			t.Fatal(err)
		}
		b01, _ := color.RGB01(body)
		assertClears(b01, p.Tile, p.Tile+"/"+p.Glyph)

		tiled := color.Tile{Tile: p.Tile, Glyph: p.Glyph, Back: p.Back}
		for name, art := range tintArts {
			levels := toneLevels(art)
			framed, bare, err := color.TintVendor("", "", &levels, false, tiled, p, 2.2, false)
			if err != nil {
				t.Fatal(err)
			}
			assertClears(applySVGFilter(t, framed, [3]float64{levels[1], levels[1], levels[1]}), p.Tile, name+" framed")
			assertClears(applySVGFilter(t, bare, [3]float64{levels[1], levels[1], levels[1]}), p.Glyph, name+" bare")
		}
		// One-tone art renders in the body color throughout.
		oneTone := [3]float64{0.5, 0.5, 0.52}
		framedOne, _, err := color.TintVendor("", "", &oneTone, false, tiled, p, 2.2, false)
		if err != nil {
			t.Fatal(err)
		}
		assertClears(applySVGFilter(t, framedOne, [3]float64{0.3, 0.6, 0.1}), p.Tile, "one tone")

		// Unreadable art keeps fixed contrast, its glyph end clear of the tile.
		framedUnread, _, err := color.TintVendor("", "", nil, false, tiled, p, 2.2, false)
		if err != nil {
			t.Fatal(err)
		}
		t01, _ := color.RGB01(p.Tile)
		cr0 := color.ContrastRatio(applySVGFilter(t, framedUnread, [3]float64{0, 0, 0}), t01)
		cr1 := color.ContrastRatio(applySVGFilter(t, framedUnread, [3]float64{1, 1, 1}), t01)
		if math.Max(cr0, cr1) < color.TintContrast-0.02 {
			t.Errorf("unread contrast too low on %v: %v / %v", p, cr0, cr1)
		}
	}

	// Shaded tile is cleared top to bottom.
	tile, glyph := "#6f8fb0", "#c0d0e0"
	back, _ := color.Darker(tile)
	pal := color.Palette{Tile: tile, Glyph: glyph, Back: back}
	tiled := color.Tile{Tile: tile, Glyph: glyph, Back: back}
	levels := toneLevels(tintArts["light marks"])
	framedShaded, _, err := color.TintVendor("", "", &levels, false, tiled, pal, 2.2, true)
	if err != nil {
		t.Fatal(err)
	}
	bodyColor := applySVGFilter(t, framedShaded, [3]float64{levels[1], levels[1], levels[1]})
	upHex, _ := color.Darker(tile, -color.GradientTones[0])
	downHex, _ := color.Darker(tile, color.GradientTones[1])
	for _, shade := range []string{tile, upHex, downHex} {
		assertClears(bodyColor, shade, "shaded "+shade)
	}

	// 528-case (hue, L*) contrast sweep: 24 hues (0..345 step 15) x 22 L* values (5..89 step 4).
	count := 0
	for hueIdx := 0; hueIdx < 24; hueIdx++ {
		hue := float64(hueIdx * 15)
		for lIdx := 0; lIdx < 22; lIdx++ {
			lVal := float64(5 + lIdx*4)
			count++
			tHex := color.LCH(lVal, 40.0, hue)
			gL := 95.0
			if lVal >= 50.0 {
				gL = 15.0
			}
			gHex := color.LCH(gL, 12.0, hue)
			bHex, _ := color.Darker(tHex)
			p := color.Palette{Tile: tHex, Glyph: gHex, Back: bHex}
			td := color.Tile{Tile: tHex, Glyph: gHex, Back: bHex}

			// Test Contrasting with both contrasting glyph and close-tone glyph.
			closeGlyph := color.LCH(math.Min(100, math.Max(0, lVal+4)), 30, hue)
			for _, cand := range []string{gHex, closeGlyph} {
				c, err := color.Contrasting(cand, []string{tHex})
				if err != nil {
					t.Fatal(err)
				}
				c01, _ := color.RGB01(c)
				assertClears(c01, tHex, "528-sweep Contrasting")
			}

			// Test TintVendor on gradient tile + unreadable raster.
			lvl := toneLevels(tintArts["iso colors"])
			fr, ba, err := color.TintVendor("", "", &lvl, false, td, p, 2.2, true)
			if err != nil {
				t.Fatal(err)
			}
			assertClears(applySVGFilter(t, fr, [3]float64{lvl[1], lvl[1], lvl[1]}), tHex, "528-sweep TintVendor framed")
			assertClears(applySVGFilter(t, ba, [3]float64{lvl[1], lvl[1], lvl[1]}), gHex, "528-sweep TintVendor bare")

			frU, baU, err := color.TintVendor("", "", nil, false, td, p, 2.2, false)
			if err != nil {
				t.Fatal(err)
			}
			t01, _ := color.RGB01(tHex)
			g01, _ := color.RGB01(gHex)
			if cr := math.Max(
				color.ContrastRatio(applySVGFilter(t, frU, [3]float64{0, 0, 0}), t01),
				color.ContrastRatio(applySVGFilter(t, frU, [3]float64{1, 1, 1}), t01),
			); cr < color.TintContrast-0.02 {
				t.Errorf("528-sweep unread framed contrast %v on (%v, %v)", cr, hue, lVal)
			}
			if cr := math.Max(
				color.ContrastRatio(applySVGFilter(t, baU, [3]float64{0, 0, 0}), g01),
				color.ContrastRatio(applySVGFilter(t, baU, [3]float64{1, 1, 1}), g01),
			); cr < color.TintContrast-0.02 {
				t.Errorf("528-sweep unread bare contrast %v on (%v, %v)", cr, hue, lVal)
			}
		}
	}
	if count != 528 {
		t.Fatalf("expected 528 sweep cases, ran %d", count)
	}
}

func worstGlassContrast(t *testing.T, tile color.Tile) float64 {
	t.Helper()
	g01, _ := color.RGB01(tile.Glyph)
	t01, _ := color.RGB01(tile.Tile)
	sheen := color.GlassSheenBase * math.Max(0.0, 1.0-(1.0-color.GlyphSize)/2.0/color.GlassSheenFade)
	alpha := tile.Glass
	worst := math.Inf(1)
	for _, back := range []float64{0.0, 1.0} {
		for _, lit := range []float64{0.0, sheen} {
			under := [3]float64{
				lit + (1.0-lit)*(alpha*t01[0]+(1.0-alpha)*back),
				lit + (1.0-lit)*(alpha*t01[1]+(1.0-alpha)*back),
				lit + (1.0-lit)*(alpha*t01[2]+(1.0-alpha)*back),
			}
			if cr := color.ContrastRatio(g01, under); cr < worst {
				worst = cr
			}
		}
	}
	return worst
}

func TestClearGlass(t *testing.T) {
	for _, hue := range hues {
		for _, dark := range []bool{true, false} {
			pal := scheme(hue, dark)
			colors, err := color.GlassColors(pal)
			if err != nil {
				t.Fatal(err)
			}
			if colors.Bare != colors.Glyph {
				t.Errorf("GlassColors bare=%q != glyph=%q", colors.Bare, colors.Glyph)
			}
			tile, err := color.Glass(colors)
			if err != nil {
				t.Fatal(err)
			}
			if tile.Glass < color.GlassOpacity[0] || tile.Glass > color.GlassOpacity[1] {
				t.Errorf("glass opacity %v out of range", tile.Glass)
			}
			if w := worstGlassContrast(t, tile); w < 3.0 {
				t.Errorf("glass worst contrast %v < 3.0", w)
			}
			if (toneOf(t, tile.Glyph) > toneOf(t, tile.Tile)) != dark {
				t.Errorf("dark=%v polarity mismatch: glyph=%q tile=%q", dark, tile.Glyph, tile.Tile)
			}
			if tile.Glass > color.GlassOpacity[0] {
				clearer := tile
				clearer.Glass = math.RoundToEven((tile.Glass-0.02)*100.0) / 100.0
				if w := worstGlassContrast(t, clearer); w >= color.GlassContrast {
					t.Errorf("glass not minimal: clearer %v still hits %v", clearer.Glass, w)
				}
			}
		}
	}

	moved, err := color.Glass(color.Tile{Tile: "#1f578a", Glyph: "#3a6ea8", Back: "#0a4170"})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Glass != color.GlassOpacity[1] || moved.Glyph == "#3a6ea8" || worstGlassContrast(t, moved) < 3.0 {
		t.Errorf("unexpected moved glass tile: %+v", moved)
	}

	// Finish strength sweep 0 -> 50 -> 100.
	base := color.Tile{Tile: "#1f578a", Glyph: "#e5efff", Back: "#0a4170"}
	g0, _ := color.Glass(base, 0)
	g50, _ := color.Glass(base, 50)
	g100, _ := color.Glass(base, 100)
	if g0.Glass > g50.Glass || g50.Glass >= g100.Glass || g100.Glass < color.GlassFloors[2] {
		t.Errorf("unexpected strength progression: 0=%v 50=%v 100=%v", g0.Glass, g50.Glass, g100.Glass)
	}
	if color.GlassSheen(0) != 0 || color.GlassSheen(100) != math.Min(color.GlassSheenCap, 2*color.GlassSheenBase) {
		t.Errorf("unexpected GlassSheen values: 0=%v 100=%v", color.GlassSheen(0), color.GlassSheen(100))
	}
}

func TestOwnArtRetoning(t *testing.T) {
	artPaths, err := filepath.Glob(filepath.Join("..", "..", "src", "art", "apps", "dev.duxlabs.*.svg"))
	if err != nil || len(artPaths) == 0 {
		t.Fatalf("failed to locate src/art/apps SVGs: %v (%d found)", err, len(artPaths))
	}
	var tiles []string
	for _, hue := range hues {
		for _, dark := range []bool{true, false} {
			tiles = append(tiles, scheme(hue, dark).Tile)
		}
	}
	for _, l := range []float64{15, 20, 30, 40, 50, 53, 55, 60, 70, 80, 90} {
		tiles = append(tiles, color.LCH(l, 30, 250))
	}

	for _, p := range artPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		art := color.StripMasks(text)
		strokes := make(map[string]bool)
		for _, sc := range color.FindStrokeColors(art) {
			strokes[sc] = true
		}
		var bodyLums, detailLums []float64
		for _, c := range color.FindColors(art) {
			if strokes[c] {
				continue
			}
			l := toneOf(t, c)
			if l >= 72.0 {
				bodyLums = append(bodyLums, l)
			} else {
				detailLums = append(detailLums, l)
			}
		}

		for _, tileHex := range tiles {
			tile01, _ := color.RGB01(tileHex)
			tileL := toneOf(t, tileHex)
			content, err := color.RetoneForTile(text, tileHex, tileHex)
			if err != nil {
				t.Fatal(err)
			}
			outArt := color.StripMasks(content)
			outStrokes := color.FindStrokeColors(outArt)
			if len(outStrokes) == 0 {
				t.Fatalf("%s: no strokes after RetoneForTile", p)
			}
			rimL := math.Inf(1)
			for _, sc := range outStrokes {
				if l := toneOf(t, sc); l < rimL {
					rimL = l
				}
			}
			bodyMap, err := color.OwnToneMap(text, tileHex, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			rimHex, _ := color.Toned(tileHex, rimL)
			rim01, _ := color.RGB01(rimHex)
			var bodyColors [][3]float64
			for _, lum := range bodyLums {
				bh, _ := color.Toned(tileHex, bodyMap(lum))
				b01, _ := color.RGB01(bh)
				bodyColors = append(bodyColors, b01)
			}

			if tileL >= color.OwnThemeLightTile {
				if rimL >= tileL {
					t.Errorf("%s on %s (L=%v): rim L=%v >= tile L", filepath.Base(p), tileHex, tileL, rimL)
				}
				if cr := color.ContrastRatio(rim01, tile01); cr < 3.0 {
					t.Errorf("%s on %s: rim/tile contrast %v < 3.0", filepath.Base(p), tileHex, cr)
				}
				for _, bc := range bodyColors {
					if cr := color.ContrastRatio(rim01, bc); cr < 6.0 {
						t.Errorf("%s on %s: rim/body contrast %v < 6.0", filepath.Base(p), tileHex, cr)
					}
				}
			} else {
				if rimL >= tileL {
					t.Errorf("%s on %s (L=%v): rim L=%v >= tile L", filepath.Base(p), tileHex, tileL, rimL)
				}
				for _, bc := range bodyColors {
					if cr := color.ContrastRatio(bc, tile01); cr < 3.0 {
						t.Errorf("%s on %s: body/tile contrast %v < 3.0", filepath.Base(p), tileHex, cr)
					}
				}
			}
			for _, lum := range bodyLums {
				if bodyMap(lum) < 88.0 {
					t.Errorf("%s on %s: bodyMap(%v)=%v < 88", filepath.Base(p), tileHex, lum, bodyMap(lum))
				}
			}
			for _, lum := range detailLums {
				dh, _ := color.Toned(tileHex, bodyMap(lum))
				d01, _ := color.RGB01(dh)
				for _, bc := range bodyColors {
					if cr := color.ContrastRatio(d01, bc); cr < 3.5 {
						t.Errorf("%s on %s: detail/body contrast %v < 3.5", filepath.Base(p), tileHex, cr)
					}
				}
			}
		}
	}

	// Explicit dark own-tone on light tile.
	firstArt, err := os.ReadFile(artPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	ownTone30 := 30.0
	darkArt, err := color.OwnToneMap(string(firstArt), scheme(250, true).Tile, &ownTone30, false)
	if err != nil {
		t.Fatal(err)
	}
	if darkArt(95.0) > 30.0 || darkArt(60.0) <= 80.0 {
		t.Errorf("dark own-tone failed: 95->%v, 60->%v", darkArt(95.0), darkArt(60.0))
	}

	// DeepTile with light tile and ringed tile.
	deepLight, err := color.DeepTile(color.Tile{Tile: "#d0bcff", Glyph: "#381e72", Back: "#a08cd0"})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(toneOf(t, deepLight.Tile)-color.OwnDeepTones[0]) > 0.5 {
		t.Errorf("DeepTile L* = %v, want %v", toneOf(t, deepLight.Tile), color.OwnDeepTones[0])
	}
	deepRinged, err := color.DeepTile(color.Tile{Tile: "#f9f9f9", Ring: "#7f67be"})
	if err != nil {
		t.Fatal(err)
	}
	wantRinged, _ := color.Toned("#7f67be", color.OwnDeepTones[0])
	if deepRinged.Tile != wantRinged || deepRinged.Ring != "#7f67be" {
		t.Errorf("DeepTile ringed = %+v, want tile %q", deepRinged, wantRinged)
	}
}

func TestFolderAndFileColors(t *testing.T) {
	if s, ok := color.FolderSuffix("folder"); !ok || s != "" {
		t.Errorf("FolderSuffix(folder) = (%q, %v)", s, ok)
	}
	if s, ok := color.FolderSuffix("folder-documents"); !ok || s != "-documents" {
		t.Errorf("FolderSuffix(folder-documents) = (%q, %v)", s, ok)
	}
	if s, ok := color.FolderSuffix("user-desktop"); !ok || s != "-desktop" {
		t.Errorf("FolderSuffix(user-desktop) = (%q, %v)", s, ok)
	}
	if _, ok := color.FolderSuffix("user-home"); ok {
		t.Errorf("FolderSuffix(user-home) should be false")
	}

	for _, p := range []color.Palette{
		{Tile: "#a6c8ff", Glyph: "#273141"},
		{Tile: "#2e5ea8", Glyph: "#ffffff"},
	} {
		for name, spec := range color.FolderColors {
			hued, err := color.FolderPalette(p, spec)
			if err != nil {
				t.Fatal(err)
			}
			if gap := math.Abs(toneOf(t, hued.Tile) - toneOf(t, hued.Glyph)); gap <= 45 {
				t.Errorf("FolderPalette(%s) legibility gap = %v <= 45", name, gap)
			}
		}
	}

	// Category hue harmonization & gray theme invariance.
	for _, tc := range []struct {
		tile string
		hue  float64
	}{{"#69b2ff", 211}, {"#8cd790", 181}} {
		tones, err := color.ColorTonesFor("mimetypes", "image-x-generic", color.Palette{Tile: tc.tile}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		rimLCH, _ := color.LCHOf(tones["rim"])
		turned := math.Mod(rimLCH[2]-tc.hue+180.0, 360.0)
		if turned < 0 {
			turned += 360.0
		}
		turned -= 180.0
		if math.Abs(turned) > 3.0 {
			t.Errorf("%s image-x-generic rim hue = %v, want ~%v", tc.tile, rimLCH[2], tc.hue)
		}
	}
	grayTones, _ := color.ColorTonesFor("mimetypes", "text-x-generic", color.Palette{Tile: "#c6c6c6"}, nil, nil)
	if lch, _ := color.LCHOf(grayTones["rim"]); lch[1] >= 3 {
		t.Errorf("gray theme text-x-generic chroma = %v >= 3", lch[1])
	}
	vidTones, _ := color.ColorTonesFor("mimetypes", "video-x-generic", color.Palette{Tile: "#c6c6c6"}, nil, nil)
	if lch, _ := color.LCHOf(vidTones["rim"]); math.Abs(lch[2]-color.FileCategories["video"].Hue) > 4 {
		t.Errorf("gray theme video hue = %v", lch[2])
	}
}

func TestReferenceByteParity(t *testing.T) {
	if got := color.LCH(80, 40, 250); got != "#82cfff" {
		t.Errorf("LCH(80,40,250) = %q, want #82cfff", got)
	}
	if got, _ := color.Darker("#6750a4"); got != "#473484" {
		t.Errorf("Darker(#6750a4) = %q, want #473484", got)
	}
	if got, _ := color.Darker("#6750a4", -8); got != "#7c63ba" {
		t.Errorf("Darker(#6750a4,-8) = %q, want #7c63ba", got)
	}
	if got, _ := color.Contrasting("#888888", []string{"#777777"}); got != "#d5d5d5" {
		t.Errorf("Contrasting(#888888, #777777) = %q, want #d5d5d5", got)
	}
	g, err := color.Glass(color.Tile{Tile: "#1f578a", Glyph: "#e5efff", Back: "#0a4170"})
	if err != nil {
		t.Fatal(err)
	}
	if g.Glass != 0.85 || g.Glyph != "#e5efff" || g.Back != "#939cab" {
		t.Errorf("Glass(#1f578a, #e5efff) = %+v, want glass=0.85 glyph=#e5efff back=#939cab", g)
	}
}

func TestParseTileValidation(t *testing.T) {
	pal := color.Palette{Tile: "#6750a4", Glyph: "#ffffff", Back: "#473484"}
	for _, bad := range []map[string]any{
		{"glyph": "#112233"},
		{"tile": "blue"},
		{"tile": "#112233", "back": "#12"},
		{"tile": "#112233", "ring": "red"},
		{"tile": "#112233", "ring": nil},
		{"tile": "#112233", "reach": 0},
		{"tile": "#112233", "reach": -0.5},
		{"tile": "#112233", "reach": "0.8"},
		{"tile": "#112233", "reach": true},
		{"tile": "#112233", "reach": nil},
		{"tile": "#112233", "reach": math.NaN()},
		{"tile": "#112233", "reach": math.Inf(1)},
	} {
		if _, err := color.ParseTile(bad, "apps.alpha", pal); err == nil {
			t.Errorf("ParseTile(%v) succeeded, want error", bad)
		}
	}
}

func TestConcurrentCacheSafety(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				rgb := [3]uint8{uint8((id*17 + i) % 256), uint8((id*31 + i*3) % 256), uint8((i * 7) % 256)}
				_ = color.RGBToLab(rgb)
				hex := color.LCH(float64(20+(i%60)), 35.0, float64((id*30+i*5)%360))
				_, _ = color.Contrasting(hex, []string{"#6750a4", "#ffffff"})
				_, _, _ = color.GlassAlpha(hex, "#ffffff", float64((i%3)*50))
			}
		}(g)
	}
	wg.Wait()
}

func TestOwnArtBareReadsOnAnyPanel(t *testing.T) {
	artPaths, err := filepath.Glob(filepath.Join("..", "..", "src", "art", "apps", "dev.duxlabs.*.svg"))
	if err != nil || len(artPaths) == 0 {
		t.Fatalf("failed to locate src/art/apps SVGs: %v (%d found)", err, len(artPaths))
	}
	dark, _ := color.RGB01(color.LCH(6, 2, 250))
	light, _ := color.RGB01(color.LCH(96, 2, 250))
	for _, p := range artPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, hue := range hues {
			for _, isDark := range []bool{true, false} {
				tint := scheme(hue, isDark).Tile
				out, err := color.RetoneBare(string(data), tint)
				if err != nil {
					t.Fatal(err)
				}
				art := color.StripMasks(out)
				lightest, rim := math.Inf(-1), math.Inf(1)
				for _, c := range color.FindColors(art) {
					lightest = math.Max(lightest, toneOf(t, c))
				}
				for _, c := range color.FindStrokeColors(art) {
					rim = math.Min(rim, toneOf(t, c))
				}
				body01, _ := color.RGB01(color.LCH(lightest, 0, 0))
				rim01, _ := color.RGB01(color.LCH(rim, 0, 0))
				if r := color.ContrastRatio(body01, dark); r < 4.5 {
					t.Errorf("%s hue %v: body %.1f on a dark panel has contrast %.2f", filepath.Base(p), hue, lightest, r)
				}
				if r := color.ContrastRatio(rim01, light); r < 4.5 {
					t.Errorf("%s hue %v: rim %.1f on a light panel has contrast %.2f", filepath.Base(p), hue, rim, r)
				}
				if r := color.ContrastRatio(body01, rim01); r < 4.5 {
					t.Errorf("%s hue %v: rim %.1f against body %.1f has contrast %.2f", filepath.Base(p), hue, rim, lightest, r)
				}
			}
		}
	}
}
