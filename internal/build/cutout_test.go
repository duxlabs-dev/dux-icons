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
	"github.com/duxlabs-dev/dux-icons/internal/color"
)

func TestRasterLogoCutoutOptInAndCache(t *testing.T) {
	sb := newSandbox(t, false)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/example-cutout.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=Example\nIcon=example-cutout\n"))
	logoPath := filepath.Join(sb.dataHome, "icons/hicolor/128x128/apps/example-cutout.png")
	logo := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := 19; y < 109; y++ {
		for x := 19; x < 109; x++ {
			if d := x - y; d > -10 && d < 10 || x+y > 117 && x+y < 137 {
				logo.SetNRGBA(x, y, stdcolor.NRGBA{R: 40, G: 90, B: 200, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, logo); err != nil {
		t.Fatal(err)
	}
	sb.writeFile(t, logoPath, buf.Bytes())
	const icon = "scalable/apps/example-cutout.svg"
	cache := filepath.Join(sb.cacheHome, "dux-icons", "cutouts")
	opts := duxicons.Options{Out: sb.out, Env: sb.env, Tile: "#d0bcff", Glyph: "#381e72", AppStyle: "themed"}
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("library build exited %d", code)
	}
	if doc := sb.readOut(t, icon); strings.Contains(doc, color.CutID) {
		t.Fatal("library generated a cutout without opt-in")
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("library build created a cutout cache: %v", err)
	}
	opts.AutoCutout = true
	if code := duxicons.Run(opts, io.Discard, os.Stderr); code != 0 {
		t.Fatalf("opt-in library build exited %d", code)
	}
	want := sb.readOut(t, icon)
	if !strings.Contains(want, color.CutID) {
		t.Fatal("expected a cutout for the open raster mark")
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache: %v, %v", entries, err)
	}
	entry := filepath.Join(cache, entries[0].Name())
	mtime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(entry, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	sb.mustBuild(t, "--tile", opts.Tile, "--glyph", opts.Glyph, "--app-style", opts.AppStyle)
	if got := sb.readOut(t, icon); got != want {
		t.Fatal("CLI did not use the same cutout as the opt-in library")
	}
	info, err := os.Stat(entry)
	if err != nil || !info.ModTime().Equal(mtime) {
		t.Fatalf("warm build rewrote its cached cutout: %v, %v", info, err)
	}
	if err := os.Chtimes(logoPath, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	badName := "Cannot\npublish"
	opts.Name = &badName
	if code := duxicons.Run(opts, io.Discard, io.Discard); code != 1 {
		t.Fatalf("build with an invalid index name exited %d", code)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("failed build pruned the previous cutout: %v", err)
	}
	sb.mustBuild(t, "--tile", opts.Tile, "--glyph", opts.Glyph, "--app-style", opts.AppStyle)
	if entries, err := os.ReadDir(cache); err != nil || len(entries) != 1 || entries[0].Name() == filepath.Base(entry) {
		t.Fatalf("successful build should keep only the current cutout: %v, %v", entries, err)
	}
}
