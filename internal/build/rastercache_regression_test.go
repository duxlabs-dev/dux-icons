package build_test

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	duxicons "github.com/duxlabs-dev/dux-icons"
)

func areaPNG(t *testing.T, w, h int, c stdcolor.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := h / 8; y < h*7/8; y++ {
		for x := w / 8; x < w*7/8; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if w == 512 && h == 512 {
		// A literal DEFLATE stream keeps the two symlink targets the same size.
		enc.CompressionLevel = png.NoCompression
	}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGlyphStylesCacheOnlyEmbeddedRasters(t *testing.T) {
	sb := newSandbox(t, false)
	for _, name := range []string{"virt-manager", "fallback-raster"} {
		sb.writeFile(t, filepath.Join(sb.dataHome, "applications", name+".desktop"), []byte(
			"[Desktop Entry]\nType=Application\nName="+name+"\nIcon="+name+"\n"))
		disk := filepath.Join(sb.dataHome, "icons/hicolor/512x512/apps", name+".png")
		sb.writeFile(t, disk, areaPNG(t, 512, 512, stdcolor.NRGBA{R: 30, G: 120, B: 200, A: 255}))
	}
	cache := filepath.Join(sb.cacheHome, "dux-icons", "rasters")
	check := func(style string, count int) {
		t.Helper()
		sb.mustBuild(t, "--tile", "#d0bcff", "--glyph", "#381e72", "--app-style", style)
		entries, err := os.ReadDir(cache)
		if err != nil || len(entries) != count {
			t.Fatalf("%s cache entries = %v, %v, want %d", style, entries, err, count)
		}
		if w, h := embeddedPNGDims(t, sb.readOut(t, "scalable/apps/fallback-raster.svg")); w != 192 || h != 192 {
			t.Fatalf("%s fallback embedded dimensions = %dx%d", style, w, h)
		}
		if style != "color" && strings.Contains(sb.readOut(t, "scalable/apps/virt-manager.svg"), "data:image/png") {
			t.Fatalf("%s emitted raster art for a curated glyph", style)
		}
	}
	check("themed", 1)
	check("monochrome", 1)
	check("color", 2)
	check("themed", 1)
}

// A flatpak-style export symlink keeps its path while its target changes; ostree gives every file mtime 0.
func TestEmbedRasterCacheAfterSymlinkRetarget(t *testing.T) {
	sb := newSandbox(t, false)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/fp.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=FP\nIcon=fp\n"))
	red := areaPNG(t, 512, 512, stdcolor.NRGBA{R: 200, G: 30, B: 30, A: 255})
	blue := areaPNG(t, 512, 512, stdcolor.NRGBA{R: 30, G: 30, B: 200, A: 255})
	if len(red) != len(blue) {
		t.Fatalf("encodings differ in size: %d vs %d", len(red), len(blue))
	}
	epoch := time.Unix(0, 0)
	for name, data := range map[string][]byte{"a/fp.png": red, "b/fp.png": blue} {
		p := filepath.Join(sb.dataHome, "app", name)
		sb.writeFile(t, p, data)
		if err := os.Chtimes(p, epoch, epoch); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(sb.dataHome, "icons/hicolor/512x512/apps/fp.png")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../../app/a/fp.png", link); err != nil {
		t.Fatal(err)
	}
	opts := duxicons.Options{Out: sb.out, Env: sb.env, Tile: "#d0bcff", Glyph: "#381e72", AppStyle: "color"}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
	redDoc := sb.readOut(t, "scalable/apps/fp.svg")
	next := link + ".new"
	if err := os.Symlink("../../../../app/b/fp.png", next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, link); err != nil {
		t.Fatal(err)
	}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
	if sb.readOut(t, "scalable/apps/fp.svg") == redDoc {
		t.Fatal("after the icon changed, the build still embeds the old cached raster")
	}
}

// A PNG DecodePNG refuses (over MaxDecodePixels or interlaced) never gets a cache entry, so every build retries it.
func TestEmbedRasterCacheSkipsUndecodablePNG(t *testing.T) {
	sb := newSandbox(t, false)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/huge.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=Huge\nIcon=huge\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/512x512/apps/huge.png"),
		areaPNG(t, 4096, 1100, stdcolor.NRGBA{R: 30, G: 120, B: 200, A: 255}))
	opts := duxicons.Options{Out: sb.out, Env: sb.env, Tile: "#d0bcff", Glyph: "#381e72", AppStyle: "color"}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
	cache := filepath.Join(sb.cacheHome, "dux-icons", "rasters")
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one negative cache entry: %v, %v", entries, err)
	}
	entry := filepath.Join(cache, entries[0].Name())
	mtime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(entry, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
	if w, h := embeddedPNGDims(t, sb.readOut(t, "scalable/apps/huge.svg")); w != 4096 || h != 1100 {
		t.Fatalf("embedded source dimensions changed to %dx%d", w, h)
	}
	if info, err := os.Stat(entry); err != nil || info.Size() != 0 || !info.ModTime().Equal(mtime) {
		t.Fatalf("negative marker was replaced: %v, %v", info, err)
	}
}
