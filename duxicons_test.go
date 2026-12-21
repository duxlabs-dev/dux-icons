package duxicons_test

import (
	"bytes"
	"encoding/json"
	"image"
	imgcolor "image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	duxicons "github.com/duxlabs-dev/dux-icons"
)

func paintTestImage(n int, fn func(ex, ey float64) (imgcolor.NRGBA, bool)) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	half := float64(n) / 2
	for y := range n {
		for x := range n {
			if c, ok := fn((float64(x)+0.5-half)/half, (float64(y)+0.5-half)/half); ok {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestCapabilitiesIncludesRequiredFlags(t *testing.T) {
	caps := duxicons.Capabilities()
	want := []string{
		"highlight", "own-tile", "initials", "optical-size", "plate-bleed",
		"min-raster", "small-sizes", "symbolic", "folder-colors",
		"app-style-glass", "shadow", "finish-strength", "inherits", "shape-none",
	}
	if !slices.Equal(caps, want) {
		t.Fatalf("Capabilities() = %v, want %v", caps, want)
	}
	caps[0] = "mutated"
	if duxicons.Capabilities()[0] != "highlight" {
		t.Fatalf("Capabilities() returned a shared backing slice")
	}
}

func TestMeasurePlateSpreadAndReach(t *testing.T) {
	blue := imgcolor.NRGBA{R: 0x1e, G: 0x88, B: 0xe5, A: 255}
	white := imgcolor.NRGBA{R: 255, G: 255, B: 255, A: 255}
	red := imgcolor.NRGBA{R: 0xe5, G: 0x39, B: 0x35, A: 255}
	green := imgcolor.NRGBA{R: 0x2e, G: 0x7d, B: 0x32, A: 255}
	yellow := imgcolor.NRGBA{R: 0xfd, G: 0xd8, B: 0x35, A: 255}
	quadrants := func(ex, ey float64) imgcolor.NRGBA {
		return []imgcolor.NRGBA{red, green, blue, yellow}[btoi(ex > 0)+2*btoi(ey > 0)]
	}
	roundedSquare := func(ex, ey, side, radius float64) bool {
		cx, cy := max(math.Abs(ex)-(side-radius), 0), max(math.Abs(ey)-(side-radius), 0)
		return math.Hypot(cx, cy) <= radius
	}

	tests := []struct {
		name      string
		draw      func(ex, ey float64) (imgcolor.NRGBA, bool)
		wantPlate bool
		wantRim   bool
		wantRGB   imgcolor.NRGBA
		near      float64
		wantReach float64
	}{
		{
			name: "round plate under mark",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				r := math.Hypot(ex, ey)
				if r < 0.3 {
					return white, true
				}
				return blue, r <= 1
			},
			wantPlate: true, wantRGB: blue, wantReach: 1.0,
		},
		{
			name: "multi-color logo without plate",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				return quadrants(ex, ey), math.Hypot(ex, ey) <= 0.9
			},
			wantPlate: false, wantReach: 0.9,
		},
		{
			name: "framed logo detects rim plate",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if max(math.Abs(ex), math.Abs(ey)) > 0.88 {
					g := uint8(150 + 60*ey)
					return imgcolor.NRGBA{R: g, G: g, B: g, A: 255}, true
				}
				return quadrants(ex, ey), true
			},
			wantPlate: true, wantRim: true, wantRGB: imgcolor.NRGBA{R: 150, G: 150, B: 150}, near: 12, wantReach: math.Sqrt2,
		},
		{
			name: "shaded rounded square plate",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if math.Abs(ex) < 0.3 && math.Abs(ey) < 0.3 {
					return white, true
				}
				g := uint8(0x23 - 29*(ex+ey)/2)
				return imgcolor.NRGBA{R: g, G: g, B: g, A: 255}, roundedSquare(ex, ey, 0.95, 0.3)
			},
			wantPlate: true, wantRGB: imgcolor.NRGBA{R: 0x23, G: 0x23, B: 0x23}, near: 6, wantReach: 0.65*math.Sqrt2 + 0.3,
		},
		{
			name: "monochrome block is not a plate",
			draw: func(float64, float64) (imgcolor.NRGBA, bool) {
				return blue, true
			},
			wantPlate: false, wantReach: math.Sqrt2,
		},
		{
			name: "open silhouette is not a plate",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if math.Hypot(ex, ey) < 0.3 {
					return white, true
				}
				return blue, math.Abs(ex-ey) < 0.35 || math.Abs(ex+ey) < 0.35
			},
			wantPlate: false, wantReach: math.Sqrt2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			img := paintTestImage(128, tc.draw)
			got := duxicons.MeasurePlate(img)
			if got.Plated != tc.wantPlate {
				t.Fatalf("Plated = %v, want %v", got.Plated, tc.wantPlate)
			}
			if got.Rim != tc.wantRim {
				t.Fatalf("Rim = %v, want %v", got.Rim, tc.wantRim)
			}
			if tc.wantPlate {
				for i, wantCh := range [3]uint8{tc.wantRGB.R, tc.wantRGB.G, tc.wantRGB.B} {
					if diff := math.Abs(float64(got.Plate[i]) - float64(wantCh)); diff > tc.near {
						t.Fatalf("Plate[%d] = %d, want %d (tol %.1f)", i, got.Plate[i], wantCh, tc.near)
					}
				}
			}
			spread := duxicons.Spread(img)
			if len(spread) != duxicons.SpreadBuckets {
				t.Fatalf("len(Spread) = %d, want %d", len(spread), duxicons.SpreadBuckets)
			}
			reach := duxicons.Reach(img)
			if math.Abs(reach-tc.wantReach) > 0.02 {
				t.Fatalf("Reach = %.4f, want %.4f", reach, tc.wantReach)
			}
			if reach != slices.Max(spread) {
				t.Fatalf("Reach = %v != max(Spread) = %v", reach, slices.Max(spread))
			}
		})
	}

	empty := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	if m := duxicons.MeasurePlate(empty); m.Plated {
		t.Fatalf("expected Plated=false on empty image")
	}
	if r := duxicons.Reach(empty); r != 0 {
		t.Fatalf("Reach(empty) = %v, want 0", r)
	}
}

func isolatedEnv(t *testing.T) (env []string, dataHome, cacheHome string) {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataHome = filepath.Join(tmp, "data")
	cacheHome = filepath.Join(tmp, "cache")
	emptySys := filepath.Join(tmp, "sys")
	for _, d := range []string{home, filepath.Join(dataHome, "applications"), filepath.Join(dataHome, "icons/hicolor/scalable/apps"), filepath.Join(cacheHome, "dms"), emptySys} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	desktop := "[Desktop Entry]\nType=Application\nName=Demo\nIcon=org.demo.App\nExec=demo\n"
	if err := os.WriteFile(filepath.Join(dataHome, "applications", "org.demo.App.desktop"), []byte(desktop), 0o644); err != nil {
		t.Fatal(err)
	}
	svgIcon := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24" fill="#1e88e5"/></svg>`
	if err := os.WriteFile(filepath.Join(dataHome, "icons/hicolor/scalable/apps/org.demo.App.svg"), []byte(svgIcon), 0o644); err != nil {
		t.Fatal(err)
	}
	rasterImg := paintTestImage(64, func(float64, float64) (imgcolor.NRGBA, bool) {
		return imgcolor.NRGBA{R: 255, G: 255, B: 255, A: 255}, true
	})
	var buf bytes.Buffer
	if err := png.Encode(&buf, rasterImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "cutout.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	env = []string{
		"HOME=" + home,
		"XDG_DATA_HOME=" + dataHome,
		"XDG_CACHE_HOME=" + cacheHome,
		"XDG_DATA_DIRS=" + emptySys,
	}
	return env, dataHome, cacheHome
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			tree[rel] = "L:" + target
			return nil
		}
		if d.IsDir() {
			tree[rel] = "D"
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		tree[rel] = "F:" + string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestFingerprintAndSessionParityWithCLI(t *testing.T) {
	env, dataHome, _ := isolatedEnv(t)
	tmp := filepath.Dir(dataHome)
	cutout := filepath.Join(tmp, "cutout.png")

	var fpOut, fpErr bytes.Buffer
	if code := duxicons.Main([]string{"--fingerprint"}, env, &fpOut, &fpErr); code != 0 {
		t.Fatalf("CLI --fingerprint failed (%d): %s", code, fpErr.String())
	}
	cliFP := strings.TrimSpace(fpOut.String())
	libFP, err := duxicons.Fingerprint(env)
	if err != nil {
		t.Fatalf("Fingerprint() error: %v", err)
	}
	if libFP != cliFP {
		t.Fatalf("Fingerprint() = %q, CLI = %q", libFP, cliFP)
	}

	tiles := duxicons.TilesConfig{
		Apps: map[string]duxicons.Tile{
			"org.demo.App": {
				Tile:   "#334455",
				Glyph:  "#dbe9ff",
				Back:   "#1a2530",
				Ring:   "#88ccff",
				Cutout: cutout,
				Reach:  1.15,
			},
		},
		Shell: &duxicons.Tile{Tile: "#223344", Glyph: "#ddeeff", Back: "#111b24", Bare: "#9ecaff"},
		Dux:   &duxicons.Tile{Tile: "#223344", Glyph: "#ddeeff", Back: "#111b24", Tint: "#69b2ff"},
	}
	tilesBytes, err := json.Marshal(tiles)
	if err != nil {
		t.Fatal(err)
	}
	tilesFile := filepath.Join(tmp, "tiles.json")
	if err := os.WriteFile(tilesFile, tilesBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, style := range []string{"color", "tinted", "themed", "glass"} {
		t.Run(style, func(t *testing.T) {
			cliOutDir := filepath.Join(tmp, "cli-"+style)
			libOutDir := filepath.Join(tmp, "lib-"+style)

			var stdout, stderr bytes.Buffer
			cliArgs := []string{
				"--out", cliOutDir,
				"--name", "Dux Icons",
				"--tile", "#69b2ff",
				"--glyph", "#003055",
				"--back", "#2e6da4",
				"--app-style", style,
				"--shape", "squircle",
				"--tiles", tilesFile,
				"--files-style", "color",
			}
			if code := duxicons.Main(cliArgs, env, &stdout, &stderr); code != 0 {
				t.Fatalf("CLI build failed (%d): %s", code, stderr.String())
			}

			name := "Dux Icons"
			sess, err := duxicons.OpenSession(duxicons.Options{
				Out:        libOutDir,
				Name:       &name,
				Tile:       "#69b2ff",
				Glyph:      "#003055",
				Back:       "#2e6da4",
				AppStyle:   style,
				Shape:      "squircle",
				FilesStyle: "color",
				Env:        env,
			})
			if err != nil {
				t.Fatalf("OpenSession error: %v", err)
			}
			if sess.Fingerprint() != cliFP {
				t.Fatalf("sess.Fingerprint() = %q, want %q", sess.Fingerprint(), cliFP)
			}
			sources, err := sess.VendorSources()
			if err != nil {
				t.Fatalf("VendorSources error: %v", err)
			}
			if _, ok := sources["org.demo.App"]; !ok {
				t.Fatalf("expected org.demo.App in sources, got %v", sources)
			}
			res, err := sess.Build(&tiles)
			if err != nil {
				t.Fatalf("sess.Build error: %v", err)
			}
			if res.Fingerprint != cliFP || res.Files == 0 {
				t.Fatalf("unexpected BuildResult: %+v", res)
			}

			cliTree := snapshotTree(t, cliOutDir)
			libTree := snapshotTree(t, libOutDir)
			if !reflect.DeepEqual(libTree, cliTree) {
				t.Fatalf("session build output differed from CLI output for style %s", style)
			}
		})
	}
}
