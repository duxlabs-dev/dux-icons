package build

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

func TestSVGMeasureSkipsUnreliableGrid(t *testing.T) {
	root, err := svg.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
		<mask id="m"><rect width="64" height="64" fill="white"/><circle cx="32" cy="32" r="10" fill="black"/></mask>
		<circle cx="32" cy="32" r="24" mask="url(#m)"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if l, measured := svgGlyphLegibility(root, color.SolidAlpha, color.GlyphSize); measured || !legible(l, measured) {
		t.Fatalf("a mask must keep an SVG glyph unmeasured: %+v, measured=%v", l, measured)
	}
}

func TestSuppliedCutoutGatePersistsAndInvalidates(t *testing.T) {
	dir := t.TempDir()
	dirs := &xdg.Dirs{CacheHome: dir}
	path := filepath.Join(dir, "cutout.png")
	writeMark := func(open bool) {
		t.Helper()
		img := image.NewNRGBA(image.Rect(0, 0, 48, 48))
		for y := 3; y < 45; y++ {
			for x := 3; x < 45; x++ {
				if !open || x < 13 || x >= 35 || y < 13 || y >= 35 {
					img.SetNRGBA(x, y, stdcolor.NRGBA{R: 255, G: 255, B: 255, A: 255})
				}
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeMark(false)
	measures := NewMeasures(dirs, nil, nil)
	if _, ok := measures.cutoutMask(path); ok {
		t.Fatal("expected solid cutout to be rejected")
	}
	measures.Save(false)
	measures = NewMeasures(dirs, nil, nil)
	if len(measures.known) != 1 {
		t.Fatalf("expected one saved gate decision, got %d", len(measures.known))
	}
	if _, ok := measures.cutoutMask(path); ok || measures.dirty || len(measures.used) != 1 {
		t.Fatal("warm build did not reuse the cached rejection")
	}
	writeMark(true)
	if _, ok := measures.cutoutMask(path); !ok || !measures.dirty {
		t.Fatal("changed cutout should get a fresh acceptance")
	}
}

func TestSVGMeasureAppliesAlphaCoefficient(t *testing.T) {
	root, err := svg.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
		<rect x="8" y="8" width="48" height="48" fill-opacity="0.9"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	// The matrix produces 0.9 at input alpha 0.9. SourceGraphic then leaves 0.81 coverage.
	l, measured := svgGlyphLegibility(root, [5]float64{0, 0, 0, -4, 4.5}, color.GlyphSize)
	if !measured || l.Side < 20 || l.Blur > 0.2 {
		t.Fatalf("expected a crisp measured square: %+v, measured=%v", l, measured)
	}
}
