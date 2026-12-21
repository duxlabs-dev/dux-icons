package build_test

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

// picturePNG is a full-bleed w-by-w picture, dark to light from left to right, mostly dark like a photo.
func picturePNG(t *testing.T, w int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, w))
	for y := range w {
		for x := range w {
			v := uint8(math.Round(255 * (0.04 + 0.9*math.Pow(float64(x)/float64(w-1), 1.6))))
			img.SetNRGBA(x, y, stdcolor.NRGBA{R: v, G: v, B: v / 2, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var (
	monoFilterRe = regexp.MustCompile(`<filter id="` + color.MonoID + `"[^>]*>(.*?)</filter>`)
	matrixRe     = regexp.MustCompile(`<feColorMatrix type="matrix" values="([^"]+)"/>`)
)

// tintedLuminance runs an sRGB gray through the doc's tint filter and returns the result's relative luminance.
func tintedLuminance(t *testing.T, doc string, gray float64) float64 {
	t.Helper()
	m := monoFilterRe.FindStringSubmatch(doc)
	if m == nil {
		t.Fatalf("no tint filter in\n%s", doc)
	}
	px := [4]float64{gray, gray, gray, 1}
	for _, mm := range matrixRe.FindAllStringSubmatch(m[1], -1) {
		fields := strings.Fields(mm[1])
		if len(fields) != 20 {
			t.Fatalf("bad color matrix %q", mm[1])
		}
		var next [4]float64
		for row := range 4 {
			sum := 0.0
			for col := range 5 {
				v, err := strconv.ParseFloat(fields[row*5+col], 64)
				if err != nil {
					t.Fatal(err)
				}
				if col < 4 {
					v *= px[col]
				}
				sum += v
			}
			next[row] = min(max(sum, 0), 1)
		}
		px = next
	}
	return color.RelativeLuminance([3]float64{px[0], px[1], px[2]})
}

// A full-bleed picture keeps its tone order when tinted instead of printing as a negative.
func TestTintedFullBleedPictureKeepsToneOrder(t *testing.T) {
	for _, scheme := range []struct{ name, tile, glyph string }{
		{"dark", "#3a403a", "#dfe5dc"},
		{"light", "#dbe0d7", "#2f332e"},
	} {
		for _, style := range []string{"tinted", "monochrome"} {
			t.Run(scheme.name+"/"+style, func(t *testing.T) {
				sb := newSandbox(t, false)
				sb.writeFile(t, filepath.Join(sb.dataHome, "applications", "game.desktop"),
					[]byte("[Desktop Entry]\nType=Application\nName=Game\nIcon=steam_icon_1\n"))
				sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/256x256/apps/steam_icon_1.png"), picturePNG(t, 256))
				// Two builds cover the cached measures.
				for range 2 {
					sb.mustBuild(t, "--app-style", style, "--tile", scheme.tile, "--glyph", scheme.glyph, "--no-auto-cutout")
					for _, rel := range []string{"scalable/apps/steam_icon_1.svg", "bare/apps/steam_icon_1.svg"} {
						doc := sb.readOut(t, rel)
						dark, mid, light := tintedLuminance(t, doc, 0.1), tintedLuminance(t, doc, 0.4), tintedLuminance(t, doc, 0.85)
						if !(dark < mid && mid < light) {
							t.Errorf("%s: tone order lost: %.3f, %.3f, %.3f for dark, mid, light", rel, dark, mid, light)
						} else if ratio := (light + 0.05) / (dark + 0.05); ratio < 3 {
							t.Errorf("%s: picture flattened to %.2f:1 between its dark and light parts", rel, ratio)
						}
					}
				}
			})
		}
	}
}
