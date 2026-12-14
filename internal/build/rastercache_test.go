package build_test

import (
	"bytes"
	"encoding/base64"
	"image"
	stdcolor "image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	duxicons "github.com/duxlabs-dev/dux-icons"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

var embeddedPNGRe = regexp.MustCompile(`data:image/png;base64,([A-Za-z0-9+/=]+)`)

func embeddedPNGDims(t *testing.T, svgDoc string) (int, int) {
	t.Helper()
	m := embeddedPNGRe.FindStringSubmatch(svgDoc)
	if m == nil {
		t.Fatalf("expected embedded PNG in SVG")
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatalf("decode embedded PNG base64: %v", err)
	}
	w, h, err := raster.PNGSize(raw)
	if err != nil {
		t.Fatalf("embedded PNG size: %v", err)
	}
	return w, h
}

func TestEmbedRasterDownsampleAndCache(t *testing.T) {
	sb := newSandbox(t, false)
	bigJPGPath := filepath.Join(sb.dataHome, "icons/hicolor/512x512/apps/big-jpg.jpg")
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/big-png.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=BigPNG\nIcon=big-png\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/big-jpg.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=BigJPG\nIcon="+bigJPGPath+"\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/small-png.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=SmallPNG\nIcon=small-png\n"))

	bigPNGPath := filepath.Join(sb.dataHome, "icons/hicolor/512x512/apps/big-png.png")
	bigImg := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := 64; y < 448; y++ {
		for x := 64; x < 448; x++ {
			bigImg.SetNRGBA(x, y, stdcolor.NRGBA{R: 50, G: 110, B: 220, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	sb.writeFile(t, bigPNGPath, pngBuf.Bytes())

	rectImg := image.NewNRGBA(image.Rect(0, 0, 512, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 512; x++ {
			rectImg.SetNRGBA(x, y, stdcolor.NRGBA{R: 210, G: 90, B: 40, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, rectImg, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	sb.writeFile(t, bigJPGPath, jpgBuf.Bytes())

	smallPNGPath := filepath.Join(sb.dataHome, "icons/hicolor/64x64/apps/small-png.png")
	smallImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 8; y < 56; y++ {
		for x := 8; x < 56; x++ {
			smallImg.SetNRGBA(x, y, stdcolor.NRGBA{R: 90, G: 190, B: 80, A: 255})
		}
	}
	var smallBuf bytes.Buffer
	if err := png.Encode(&smallBuf, smallImg); err != nil {
		t.Fatal(err)
	}
	sb.writeFile(t, smallPNGPath, smallBuf.Bytes())

	opts := duxicons.Options{
		Out: sb.out, Env: sb.env, Tile: "#d0bcff", Glyph: "#381e72", AppStyle: "color",
	}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("cold build exited %d", code)
	}

	w, h := embeddedPNGDims(t, sb.readOut(t, "scalable/apps/big-png.svg"))
	if w != raster.EmbedRasterSide || h != raster.EmbedRasterSide {
		t.Fatalf("big-png embedded size = %dx%d, want %dx%d", w, h, raster.EmbedRasterSide, raster.EmbedRasterSide)
	}
	w, h = embeddedPNGDims(t, sb.readOut(t, "scalable/apps/big-jpg.svg"))
	if w != raster.EmbedRasterSide || h != raster.EmbedRasterSide/2 {
		t.Fatalf("big-jpg embedded size = %dx%d, want %dx%d", w, h, raster.EmbedRasterSide, raster.EmbedRasterSide/2)
	}
	w, h = embeddedPNGDims(t, sb.readOut(t, "scalable/apps/small-png.svg"))
	if w != 64 || h != 64 {
		t.Fatalf("small-png embedded size = %dx%d, want 64x64", w, h)
	}
	if !strings.Contains(sb.readOut(t, "scalable/apps/small-png.svg"), base64.StdEncoding.EncodeToString(smallBuf.Bytes())) {
		t.Fatal("small-png should embed original bytes untouched")
	}

	cacheDir := filepath.Join(sb.cacheHome, "dux-icons", "rasters")
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("raster cache entries = %v, %v; want 2 (big-png and big-jpg only)", entries, err)
	}
	firstCache := filepath.Join(cacheDir, entries[0].Name())
	mtime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(firstCache, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	wantBig := sb.readOut(t, "scalable/apps/big-png.svg")
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("warm build exited %d", code)
	}
	if got := sb.readOut(t, "scalable/apps/big-png.svg"); got != wantBig {
		t.Fatal("warm build changed cached output")
	}
	info, err := os.Stat(firstCache)
	if err != nil || !info.ModTime().Equal(mtime) {
		t.Fatalf("warm build rewrote cached raster: %v, %v", info, err)
	}

	// Corrupt cache file must be detected and regenerated cleanly.
	if err := os.WriteFile(firstCache, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("recovery build exited %d", code)
	}
	if got := sb.readOut(t, "scalable/apps/big-png.svg"); got != wantBig {
		t.Fatal("recovery build did not match original downsampled output")
	}

	// Modifying source mtime replaces its cache entry after publishing.
	old := make(map[string]bool)
	for _, entry := range entries {
		old[entry.Name()] = true
	}
	if err := os.Chtimes(bigPNGPath, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	badName := "Cannot\npublish"
	opts.Name = &badName
	if code := duxicons.Run(opts, io.Discard, io.Discard); code != 1 {
		t.Fatalf("build with an invalid index name exited %d", code)
	}
	if entries, err := os.ReadDir(cacheDir); err != nil || len(entries) != 3 {
		t.Fatalf("failed build should leave all entries in place: %v, %v", entries, err)
	}
	opts.Name = nil
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("invalidated build exited %d", code)
	}
	entries, err = os.ReadDir(cacheDir)
	if err != nil || len(entries) != 2 || old[entries[0].Name()] == old[entries[1].Name()] {
		t.Fatalf("successful build should replace one cache entry: %v, %v", entries, err)
	}
}
