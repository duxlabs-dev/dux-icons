package build_test

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/build"
	"github.com/duxlabs-dev/dux-icons/internal/color"
)

func TestTintedFallbackBareChroma(t *testing.T) {
	sb := newSandbox(t, false)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/swatch.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=Swatch\nIcon=swatch\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/swatch.svg"), []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24" fill="#91224e"/></svg>`))
	matrixRE := regexp.MustCompile(`<feColorMatrix[^>]*values="([^"]+)"`)
	for _, tc := range []struct {
		style     string
		maxChroma float64
	}{{"monochrome", 1}, {"glass", color.GlassChroma[1] + 1}} {
		t.Run(tc.style, func(t *testing.T) {
			sb.mustBuild(t, "--tile", "#ffb4a8", "--glyph", "#690003", "--app-style", tc.style)
			doc := sb.readOut(t, "bare/apps/swatch.svg")
			matrices := matrixRE.FindAllStringSubmatch(doc, -1)
			if len(matrices) == 0 || !strings.Contains(doc, color.MonoID) {
				t.Fatalf("expected a tinted fallback in %s", doc)
			}
			fields := strings.Fields(matrices[len(matrices)-1][1])
			for _, input := range []float64{0, 1} {
				var rgb [3]uint8
				for ch := range rgb {
					var out float64
					for i, field := range fields[ch*5 : ch*5+5] {
						value, err := strconv.ParseFloat(field, 64)
						if err != nil {
							t.Fatal(err)
						}
						switch i {
						case 0, 1, 2:
							out += value * input
						case 4:
							out += value
						}
					}
					rgb[ch] = uint8(math.Round(255 * min(max(out, 0), 1)))
				}
				lab := color.RGBToLab(rgb)
				if chroma := math.Hypot(lab[1], lab[2]); chroma > tc.maxChroma {
					t.Errorf("bare endpoint %v has chroma %.2f, want ≤ %.2f", rgb, chroma, tc.maxChroma)
				}
			}
		})
	}
}

func TestShapeNonePublishesBareCopies(t *testing.T) {
	sb := newSandbox(t, false)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/swatch.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=Swatch\nIcon=swatch\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/swatch.svg"), []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24" fill="#91224e"/></svg>`))
	for _, style := range []string{"color", "tinted", "themed"} {
		t.Run(style, func(t *testing.T) {
			sb.mustBuild(t, "--tile", "#9ecaff", "--glyph", "#003258", "--app-style", style, "--shape", "none")
			for _, name := range []string{"swatch", "dev.duxlabs.shell.settings"} {
				icon := sb.readOut(t, "scalable/apps/"+name+".svg")
				if bare := sb.readOut(t, "bare/apps/"+name+".svg"); icon != bare {
					t.Errorf("%s: icon differs from its bare copy:\n%s\nvs\n%s", name, icon, bare)
				}
				small := filepath.Join(sb.out, build.SmallDir(color.SmallSizes[0]), "apps", name+".svg")
				if got, err := os.ReadFile(small); err != nil || string(got) != icon {
					t.Errorf("%s: small copy is not the untiled icon (%v)", name, err)
				}
			}
			if folder := sb.readOut(t, "scalable/places/folder.svg"); folder == "" {
				t.Error("folders must still be drawn")
			}
		})
	}
	sb.mustBuild(t, "--tile", "#9ecaff", "--glyph", "#003258", "--shape", "none", "--no-small-sizes")
	if _, err := os.Lstat(filepath.Join(sb.out, build.SmallDir(color.SmallSizes[0]))); !os.IsNotExist(err) {
		t.Errorf("--no-small-sizes must write no small copies when untiled (%v)", err)
	}
	sb.mustBuild(t, "--tile", "#9ecaff", "--glyph", "#003258", "--shape", "squircle")
	if sb.readOut(t, "scalable/apps/swatch.svg") == sb.readOut(t, "bare/apps/swatch.svg") {
		t.Error("a tiled shape must not publish the bare copy")
	}
}
