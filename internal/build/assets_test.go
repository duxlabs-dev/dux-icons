package build

import (
	"os"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/template"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

func TestBundledAppArtOverrides(t *testing.T) {
	assets := &Assets{SrcFS: os.DirFS("../../src")}
	for name, want := range map[string]string{
		"slack":                 "art/apps/slack.svg",
		"com.slack.Slack":       "art/apps/slack.svg",
		"ghostty":               "art/apps/com.mitchellh.ghostty.svg",
		"com.mitchellh.ghostty": "art/apps/com.mitchellh.ghostty.svg",
		"org.gnome.Software":    "art/apps/org.gnome.Software.svg",
	} {
		got, ok := assets.artOverride(name)
		if !ok || got.SrcRel != want || !got.FromArt {
			t.Errorf("artOverride(%q) = (%+v, %v), want %q", name, got, ok, want)
		}
	}
	if got, ok := assets.artOverride("Alacritty"); ok || got.SrcRel != "" {
		t.Errorf("unexpected Alacritty color override: (%+v, %v)", got, ok)
	}
}

func TestBundledReplacementVectors(t *testing.T) {
	for _, rel := range []string{
		"art/apps/slack.svg",
		"art/apps/com.mitchellh.ghostty.svg",
		"art/apps/org.gnome.Software.svg",
	} {
		data, err := os.ReadFile("../../src/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		root, err := svg.ParseSVG(data)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if _, err := svg.InlineSVGSlots(root, []color.Slot{{Size: 48, X: 8, Y: 8}}, true); err != nil {
			t.Errorf("%s inline: %v", rel, err)
		}
	}
	for _, rel := range []string{
		"mono/apps/slack.svg",
		"mono/apps/com.mitchellh.ghostty.svg",
		"mono/apps/Alacritty.svg",
		"mono/apps/virt-manager.svg",
		"mono/apps/com.obsproject.Studio.svg",
	} {
		data, err := os.ReadFile("../../src/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		root, err := svg.ParseSVG(data)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if _, err := svg.FitGlyph(svg.CleanSymbolic(root), color.GlyphSize, true); err != nil {
			t.Errorf("%s glyph: %v", rel, err)
		}
	}
}

func TestCacheArtSource(t *testing.T) {
	cache := t.TempDir()
	assets := &Assets{SrcFS: os.DirFS("../../src")}
	dirs := &xdg.Dirs{CacheHome: cache}
	sf := sourceFile{SrcRel: "art/apps/slack.svg", FromArt: true}
	first, err := cacheArtSource(dirs, assets, sf)
	if err != nil {
		t.Fatal(err)
	}
	second, err := cacheArtSource(dirs, assets, sf)
	if err != nil || first != second {
		t.Fatalf("cache path changed: %q != %q (%v)", first, second, err)
	}
	got, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../src/art/apps/slack.svg")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("cached art differs from embedded source")
	}
}

func TestAppArtScale(t *testing.T) {
	raw, err := loadJSONDisk("../../src/recipe.json")
	if err != nil {
		t.Fatal(err)
	}
	recipe := raw.(map[string]any)
	for name, want := range map[string]float64{
		"slack":                   0.9,
		"com.mitchellh.ghostty":   0.88,
		"ghostty":                 0.88,
		"Alacritty":               0.86,
		"com.alacritty.Alacritty": 0.86,
		"org.gnome.Software":      1,
		"com.slack.Slack":         0.9,
	} {
		got, err := AppArtScale(name, recipe)
		if err != nil || got != want {
			t.Errorf("AppArtScale(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	recipe["overrides"] = []any{map[string]any{"match": "apps/bad", "scale": 0}}
	if _, err := AppArtScale("bad", recipe); err == nil {
		t.Error("zero app art scale should fail")
	}
}

func TestAdaptiveSlackPlate(t *testing.T) {
	data, err := os.ReadFile("../../src/art/apps/slack.svg")
	if err != nil {
		t.Fatal(err)
	}
	root, err := svg.ParseSVG(data)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := svg.InlineSVGSlots(root, []color.Slot{{Size: 52.48, X: 5.76, Y: 5.76}, {Size: 64}}, true)
	if err != nil {
		t.Fatal(err)
	}
	for shape, want := range map[string]string{
		"circle":   "<circle",
		"squircle": "<path",
		"rounded":  "<rect",
		"square":   "<rect",
	} {
		templates, err := template.NewTemplates(os.DirFS("../.."), shape, false)
		if err != nil {
			t.Fatal(err)
		}
		got := adaptArtPlate(parts[0], templates)
		if strings.Contains(got, "data-dux-plate") || !strings.Contains(got, want) {
			t.Errorf("%s plate was not replaced with the tile shape", shape)
		}
		if !strings.Contains(got, "#f4f4f6") {
			t.Errorf("%s plate lost its fill", shape)
		}
	}
	if !strings.Contains(parts[1], "data-dux-plate") {
		t.Error("bare Slack artwork should keep its source plate")
	}
}
