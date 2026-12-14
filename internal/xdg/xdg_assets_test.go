package xdg_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	duxicons "github.com/duxlabs-dev/dux-icons"
	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

func extFixtureEnv(t *testing.T) (map[string]string, string) {
	t.Helper()
	tmp := xdg.RealPath(t.TempDir())
	home := filepath.Join(tmp, "home")
	dataHome := filepath.Join(home, ".local", "share")
	cacheHome := filepath.Join(tmp, "cache")
	if err := os.MkdirAll(dataHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheHome, 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":           home,
		"XDG_DATA_HOME":  dataHome,
		"XDG_DATA_DIRS":  xdg.RealPath(filepath.Join("..", "..", "tests", "fixtures", "data")),
		"XDG_CACHE_HOME": cacheHome,
	}
	return env, dataHome
}

func extWriteFile(t *testing.T, p string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGlyphsFSAndThemes(t *testing.T) {
	srcSub, err := fs.Sub(duxicons.Assets, "src")
	if err != nil {
		t.Fatal(err)
	}
	env, dataHome := extFixtureEnv(t)
	dirs := xdg.NewDirs(env)
	gEmbed := xdg.NewGlyphs(srcSub, dirs)

	ownPath, ok := gEmbed.Own("dev.duxlabs.files")
	if !ok || ownPath != "art/symbolic/dev.duxlabs.files-symbolic.svg" {
		t.Fatalf("Own = (%q, %v)", ownPath, ok)
	}
	data, err := gEmbed.ReadSrc(ownPath)
	if err != nil || !strings.Contains(string(data), "<svg") {
		t.Fatalf("ReadSrc(%q) failed: %v", ownPath, err)
	}
	curPath, err := gEmbed.Curated([]string{"nothing", "Ghostty"})
	if err != nil || curPath != "mono/apps/com.mitchellh.ghostty.svg" {
		t.Fatalf("Curated(Ghostty) = (%q, %v)", curPath, err)
	}
	for name, want := range map[string]string{
		"Alacritty":          "mono/apps/Alacritty.svg",
		"com.slack.Slack":    "mono/apps/slack.svg",
		"virt-manager":       "mono/apps/virt-manager.svg",
		"obs":                "mono/apps/com.obsproject.Studio.svg",
		"org.gnome.Software": "",
	} {
		got, err := gEmbed.Curated([]string{name})
		if err != nil || got != want {
			t.Errorf("Curated(%q) = (%q, %v), want %q", name, got, err, want)
		}
	}
	if none, err := gEmbed.Curated([]string{"google-chrome"}); err != nil || none != "" {
		t.Fatalf("Curated(google-chrome) = (%q, %v)", none, err)
	}

	badFS := fstest.MapFS{
		"mono/apps/foo.svg": &fstest.MapFile{Data: []byte("<svg/>")},
		"mono/aliases.json": &fstest.MapFile{Data: []byte(`{"apps": {"missing": ["bar"]}}`)},
	}
	_, cerr := xdg.NewGlyphs(badFS, dirs).Curated([]string{"bar"})
	if _, isBuildErr := cerr.(*color.BuildError); !isBuildErr {
		t.Fatalf("expected *color.BuildError, got %T (%v)", cerr, cerr)
	}

	papirus := filepath.Join(dataHome, "icons", "Papirus")
	extWriteFile(t, filepath.Join(papirus, "index.theme"), []byte(
		"[Icon Theme]\nName=P\nDirectories=16x16/apps,64x64/apps,16x16/symbolic/apps,22x22/symbolic/apps,"+
			"16x16/places,scalable/apps,../up/apps\n"+
			"[16x16/apps]\nSize=16\nContext=Applications\n[64x64/apps]\nSize=64\nContext=Applications\n"+
			"[16x16/symbolic/apps]\nSize=16\nContext=Applications\n[22x22/symbolic/apps]\nSize=22\n"+
			"[16x16/places]\nSize=16\nContext=Places\n[scalable/apps]\nSize=64\nType=Scalable\n",
	))
	gotAppDirs := xdg.ThemeAppDirs(papirus)
	wantRel := []string{"22x22/symbolic/apps", "16x16/symbolic/apps", "scalable/apps", "64x64/apps", "16x16/apps"}
	for i, p := range gotAppDirs {
		rel, _ := filepath.Rel(papirus, p)
		gotAppDirs[i] = filepath.ToSlash(rel)
	}
	if !slices.Equal(gotAppDirs, wantRel) {
		t.Fatalf("ThemeAppDirs = %v, want %v", gotAppDirs, wantRel)
	}

	for _, theme := range []string{"aaa-dms-1", "Aardvark", "Beta", "dux-icons"} {
		extWriteFile(t, filepath.Join(dataHome, "icons", theme, "index.theme"), []byte(
			"[Icon Theme]\nName="+theme+"\nDirectories=16x16/symbolic/apps\n[16x16/symbolic/apps]\nSize=16\nContext=Applications\n",
		))
		extWriteFile(t, filepath.Join(dataHome, "icons", theme, "16x16", "symbolic", "apps", "themy-symbolic.svg"), []byte("<svg/>"))
	}
	extWriteFile(t, filepath.Join(dataHome, "icons", "Aardvark", xdg.Marker), []byte("dux-icons 1\n"))
	roots := xdg.ThemeRoots(dirs)
	if len(roots) != 2 || filepath.Base(roots[0]) != "Beta" || filepath.Base(roots[1]) != "Papirus" {
		t.Fatalf("ThemeRoots = %v, want [Beta Papirus]", roots)
	}
	sym, ok := gEmbed.ThemeSymbolic([]string{"Themy"})
	if !ok || !strings.Contains(sym, filepath.Join("Beta", "16x16", "symbolic", "apps", "themy-symbolic.svg")) {
		t.Fatalf("ThemeSymbolic = (%q, %v)", sym, ok)
	}
}

func TestEmbeddedFingerprint(t *testing.T) {
	env, _ := extFixtureEnv(t)
	fpEmbed, err := xdg.Fingerprint(xdg.NewDirs(env), duxicons.Assets, "")
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(fpEmbed) {
		t.Fatalf("embedded Fingerprint = (%q, %v)", fpEmbed, err)
	}
}
