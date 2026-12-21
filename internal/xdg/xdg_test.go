package xdg

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

func fixturesDir() string {
	return filepath.Join("..", "..", "tests", "fixtures")
}

func fixtureEnv(t *testing.T) (map[string]string, string, string, string) {
	t.Helper()
	tmp := RealPath(t.TempDir())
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
		"XDG_DATA_DIRS":  RealPath(filepath.Join(fixturesDir(), "data")),
		"XDG_CACHE_HOME": cacheHome,
	}
	return env, tmp, home, dataHome
}

func writeFile(t *testing.T, p string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDirsEnvIsolation(t *testing.T) {
	env, tmp, home, dataHome := fixtureEnv(t)
	dirs := NewDirs(env)
	if dirs.Home != home || dirs.DataHome != dataHome || dirs.CacheHome != filepath.Join(tmp, "cache") {
		t.Fatalf("unexpected Dirs fields: %+v", dirs)
	}
	for _, d := range dirs.Data {
		if d == "/usr/share" || d == "/usr/local/share" {
			t.Fatalf("host dir leaked into Dirs.Data: %v", dirs.Data)
		}
	}
	wantBases := []string{
		filepath.Join(dataHome, "icons"),
		filepath.Join(home, ".icons"),
		filepath.Join(env["XDG_DATA_DIRS"], "icons"),
	}
	if !slices.Equal(dirs.IconBases(), wantBases) {
		t.Fatalf("IconBases = %v, want %v", dirs.IconBases(), wantBases)
	}

	// Default XDG_DATA_DIRS when unset or relative-only.
	defDirs := NewDirs(map[string]string{
		"HOME":          home,
		"XDG_DATA_DIRS": "relative/only",
	})
	wantData := []string{
		filepath.Join(home, ".local", "share"),
		"/usr/local/share",
		"/usr/share",
		filepath.Join(home, ".local", "share", "flatpak", "exports", "share"),
		"/var/lib/flatpak/exports/share",
	}
	if !slices.Equal(defDirs.Data, wantData) {
		t.Fatalf("default Dirs.Data = %v, want %v", defDirs.Data, wantData)
	}

	// IconRoots includes Flatpak export root (../../) and Nix/Guix stores.
	roots := defDirs.IconRoots()
	if !slices.Contains(roots, "/nix/store") || !slices.Contains(roots, "/gnu/store") {
		t.Fatalf("missing store roots in %v", roots)
	}
	if !slices.Contains(roots, "/var/lib/flatpak") {
		t.Fatalf("missing flatpak base root in %v", roots)
	}
}

func TestWithinAndSymlinksOutsideIconRoots(t *testing.T) {
	env, tmp, _, dataHome := fixtureEnv(t)
	outside := filepath.Join(tmp, "private", "secret.svg")
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20"/></svg>`)
	writeFile(t, outside, svg)

	apps := filepath.Join(dataHome, "icons", "hicolor", "scalable", "apps")
	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(apps, "leak.svg")); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(dataHome, "icons", "shared.svg")
	writeFile(t, shared, svg)
	kept := filepath.Join(apps, "kept.svg")
	if err := os.Symlink(shared, kept); err != nil {
		t.Fatal(err)
	}

	icons := NewVendorIcons(NewDirs(env), nil)
	_, err := icons.Resolve("leak")
	if reason, ok := color.SkipReason(err); !ok || reason != "not-found" {
		t.Fatalf("Resolve(leak) = %v, want Skip(not-found)", err)
	}
	got, err := icons.Resolve("kept")
	if err != nil || got != kept {
		t.Fatalf("Resolve(kept) = (%q, %v), want %q", got, err, kept)
	}
	// Absolute path in desktop entry works anywhere.
	got, err = icons.Resolve(outside)
	if err != nil || got != outside {
		t.Fatalf("Resolve(outside abs) = (%q, %v), want %q", got, err, outside)
	}

	// Nonexistent tail through symlink inside vs outside root.
	if !Within(filepath.Join(dataHome, "icons", "future", "icon.svg"), icons.Dirs.IconRoots()) {
		t.Fatal("Within failed for nonexistent child under icon root")
	}
	if Within(filepath.Join(tmp, "private", "missing.svg"), icons.Dirs.IconRoots()) {
		t.Fatal("Within falsely accepted path outside icon root")
	}
}

func TestSymlinkToSystemFileOutsideIconRoots(t *testing.T) {
	var target string
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release", "/etc/hosts"} {
		if real := RealPath(p); isRegularFollow(real) && systemFile(real) {
			target = real
			break
		}
	}
	if target == "" {
		t.Skip("no root-owned world-readable file on this host")
	}
	env, _, _, dataHome := fixtureEnv(t)
	link := filepath.Join(dataHome, "icons", "hicolor", "48x48", "apps", "firefox.png")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	icons := NewVendorIcons(NewDirs(env), nil)
	got, err := icons.Resolve("firefox")
	if err != nil || got != link {
		t.Fatalf("Resolve(firefox) = (%q, %v), want %q", got, err, link)
	}
}

func TestDesktopEntriesAndVendorApps(t *testing.T) {
	env, tmp, _, dataHome := fixtureEnv(t)
	dirs := NewDirs(env)
	entries := DesktopEntries(dirs)
	if len(entries) != 22 {
		t.Fatalf("fixture DesktopEntries len = %d, want 22", len(entries))
	}

	icons := NewVendorIcons(dirs, []string{"Stock"})
	var rep Report
	apps := VendorApps(dirs, icons, &rep, false)
	if rep.Counts["entries"] != 22 || rep.Counts["entries-visible"] != 19 ||
		rep.Counts["entries-hidden"] != 1 || rep.Counts["entries-no-icon"] != 1 || rep.Counts["entries-not-app"] != 1 {
		t.Fatalf("unexpected Report counts: %+v", rep.Counts)
	}
	if rec, ok := apps["alpha"]; !ok || !slices.Contains(rec.Aliases, "twin") {
		t.Fatalf("alpha record = %+v", apps["alpha"])
	}
	if rec, ok := apps["zipped"]; !ok || !slices.Contains(rec.Aliases, "actions") {
		t.Fatalf("zipped record = %+v (actions action section Icon=ghost must be ignored)", apps["zipped"])
	}
	if rec, ok := apps["nobox"]; !ok || !slices.Contains(rec.Aliases, "kde-nested") {
		t.Fatalf("kde-nested record = %+v", apps["nobox"])
	}

	// User entry shadows system entry.
	writeFile(t, filepath.Join(dataHome, "applications", "styled.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=styled\nIcon=styled\nHidden=true\n",
	))
	dirs2 := NewDirs(env)
	var rep2 Report
	apps2 := VendorApps(dirs2, NewVendorIcons(dirs2, nil), &rep2, false)
	if rep2.Counts["entries-hidden"] != 2 {
		t.Fatalf("entries-hidden = %d, want 2", rep2.Counts["entries-hidden"])
	}
	if _, exists := apps2["styled"]; exists {
		t.Fatal("shadowed hidden styled app should not appear in VendorApps")
	}

	// Two distinct absolute files sharing one basename become two apps keyed by entry ID.
	one := filepath.Join(tmp, "one", "icon.svg")
	two := filepath.Join(tmp, "two", "icon.svg")
	writeFile(t, one, []byte("<svg/>"))
	writeFile(t, two, []byte("<svg/>"))
	writeFile(t, filepath.Join(dataHome, "applications", "one-app.desktop"), []byte("[Desktop Entry]\nType=Application\nIcon="+one+"\n"))
	writeFile(t, filepath.Join(dataHome, "applications", "two-app.desktop"), []byte("[Desktop Entry]\nType=Application\nIcon="+two+"\n"))
	dirs3 := NewDirs(env)
	apps3 := VendorApps(dirs3, NewVendorIcons(dirs3, nil), nil, true)
	if _, ok := apps3["icon"]; ok {
		t.Fatal("colliding basename should split by entry ID")
	}
	if _, ok := apps3["one-app"]; !ok {
		t.Fatal("missing one-app")
	}
	if _, ok := apps3["two-app"]; !ok {
		t.Fatal("missing two-app")
	}
	// iconless=true includes plain.desktop (entry without Icon=).
	if _, ok := apps3["plain"]; !ok {
		t.Fatal("iconless=true should include plain")
	}

	if !IsIconPath("/a/b.png") || !IsIconPath("~/a.png") || IsIconPath("alpha") {
		t.Fatal("IsIconPath mismatch")
	}
	gnames := GlyphNames("alpha", apps["alpha"])
	if !slices.Equal(gnames, []string{"alpha", "alpha", "hidden", "twin"}) {
		t.Fatalf("GlyphNames = %v", gnames)
	}
}

func TestVendorIconsResolutionAndThemes(t *testing.T) {
	env, tmp, _, dataHome := fixtureEnv(t)

	// Theme resolution with Stock, ignoring ../escape and symbolic, largest pixels first.
	stock := filepath.Join(dataHome, "icons", "Stock")
	writeFile(t, filepath.Join(stock, "16x16", "apps", "stock-thing.svg"), []byte("<svg/>"))
	writeFile(t, filepath.Join(stock, "64x64", "apps", "stock-thing.svg"), []byte("<svg/>"))
	writeFile(t, filepath.Join(stock, "symbolic", "apps", "stock-thing.svg"), []byte("<svg/>"))
	writeFile(t, filepath.Join(stock, "index.theme"), []byte(
		"[Icon Theme]\nName=Stock\nDirectories=16x16/apps,64x64/apps,symbolic/apps,../escape\n"+
			"[16x16/apps]\nSize=16\n[64x64/apps]\nSize=64\n[symbolic/apps]\nSize=512\n[../escape]\nSize=999\n",
	))
	unlisted := filepath.Join(dataHome, "icons", "Unlisted")
	writeFile(t, filepath.Join(unlisted, "64x64", "apps", "other-thing.svg"), []byte("<svg/>"))
	writeFile(t, filepath.Join(unlisted, "index.theme"), []byte("[Icon Theme]\nName=Unlisted\nDirectories=64x64/apps\n[64x64/apps]\nSize=64\n"))

	// 64x64@2x (128px) beats 96x96 (96px) in hicolor.
	writeFile(t, filepath.Join(dataHome, "icons", "hicolor", "96x96", "apps", "doubled.png"), []byte("png"))
	dbl := filepath.Join(dataHome, "icons", "hicolor", "64x64@2x", "apps", "doubled.png")
	writeFile(t, dbl, []byte("png"))

	// Published theme marker blocks resolution even through symlinks.
	pub := filepath.Join(tmp, "published")
	writeFile(t, filepath.Join(pub, Marker), []byte("dux-icons 1\n"))
	writeFile(t, filepath.Join(pub, "scalable", "apps", "nobox.svg"), []byte("<svg/>"))
	if err := os.Symlink(filepath.Join(pub, "scalable", "apps", "nobox.svg"), filepath.Join(dataHome, "icons", "loose.svg")); err != nil {
		t.Fatal(err)
	}

	dirs := NewDirs(env)
	icons := NewVendorIcons(dirs, []string{"Stock"})

	gotAlpha, err := icons.Resolve("alpha")
	if err != nil || !strings.HasSuffix(gotAlpha, filepath.Join("scalable", "apps", "alpha.svg")) {
		t.Fatalf("Resolve(alpha) = (%q, %v)", gotAlpha, err)
	}
	gotRaster, err := icons.Resolve("raster")
	if err != nil || !strings.HasSuffix(gotRaster, filepath.Join("256x256", "apps", "raster.png")) {
		t.Fatalf("Resolve(raster) = (%q, %v)", gotRaster, err)
	}
	gotDbl, err := icons.Resolve("doubled")
	if err != nil || gotDbl != dbl {
		t.Fatalf("Resolve(doubled) = (%q, %v), want %q", gotDbl, err, dbl)
	}
	gotStock, err := icons.Resolve("stock-thing")
	if err != nil || !strings.HasSuffix(gotStock, filepath.Join("64x64", "apps", "stock-thing.svg")) {
		t.Fatalf("Resolve(stock-thing) = (%q, %v)", gotStock, err)
	}
	if _, err := icons.Resolve("other-thing"); err == nil {
		t.Fatal("unlisted theme icon should not resolve")
	}
	if _, err := icons.Resolve("loose"); err == nil {
		t.Fatal("symlink into .dux-icons-build published theme must be rejected")
	}
	gotScalable, ok := icons.Scalable([]string{"stock-thing"})
	if !ok || gotScalable != gotStock {
		t.Fatalf("Scalable = (%q, %v)", gotScalable, ok)
	}
}

func TestMimeGenericIcons(t *testing.T) {
	env, _, _, _ := fixtureEnv(t)
	got := MimeGenericIcons(NewDirs(env))
	want := map[string]string{
		"application/pdf":   "x-office-document",
		"application/x-pdf": "x-office-document",
		"application/x-foo": "application-x-generic",
		"image/png":         "image-x-generic",
		"inode/directory":   "folder",
		"text/plain":        "text-x-generic",
		"text/x-python":     "text-x-script",
	}
	if len(got) != len(want) {
		t.Fatalf("MimeGenericIcons = %v, want %v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Fatalf("MimeGenericIcons[%q] = %q, want %q", k, got[k], w)
		}
	}
}

func TestSymbolicShadowsAndThemeChain(t *testing.T) {
	env, _, _, dataHome := fixtureEnv(t)
	writeFile(t, filepath.Join(dataHome, "icons", "Parent", "index.theme"), []byte("[Icon Theme]\nName=Parent\nInherits=Child\n"))
	writeFile(t, filepath.Join(dataHome, "icons", "Child", "index.theme"), []byte("[Icon Theme]\nName=Child\n"))
	writeFile(t, filepath.Join(dataHome, "icons", "hicolor", "symbolic", "apps", "a-b-c-symbolic.svg"), []byte("<svg/>"))
	writeFile(t, filepath.Join(dataHome, "icons", "hicolor", "16x16", "actions", "foo-bar-symbolic.symbolic.png"), []byte("png"))

	dirs := NewDirs(env)
	chain := ThemeChain(dirs, []string{"Parent"})
	if !slices.Equal(chain, []string{"Parent", "Child", "hicolor"}) {
		t.Fatalf("ThemeChain = %v", chain)
	}

	shadows := SymbolicShadows(dirs, nil)
	for _, want := range []string{"a", "a-b", "a-b-c", "foo", "foo-bar"} {
		if !shadows[want] {
			t.Fatalf("SymbolicShadows missing %q: %v", want, shadows)
		}
	}
}

func TestFileStateLookupsAndFingerprint(t *testing.T) {
	env, tmp, _, dataHome := fixtureEnv(t)
	srcDir := filepath.Join(tmp, "src")
	if err := copyDir(filepath.Join(fixturesDir(), "src"), srcDir); err != nil {
		t.Fatal(err)
	}

	if FileState(filepath.Join(tmp, "nonexistent")) != "-" {
		t.Fatal("FileState on missing file must return '-'")
	}
	st := FileState(filepath.Join(srcDir, "recipe.json"))
	if !regexp.MustCompile(`^\d+:\d+:\d+:\d+:\d+$`).MatchString(st) {
		t.Fatalf("unexpected FileState format: %q", st)
	}

	dirs := NewDirs(env)
	fp1, err := Fingerprint(dirs, nil, srcDir)
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(fp1) {
		t.Fatalf("invalid fingerprint format: %q", fp1)
	}
	cacheFile := filepath.Join(env["XDG_CACHE_HOME"], LookupsFile)
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("lookups.json was not written: %v", err)
	}

	// Stable across repeated calls and unaffected by publishing dux-icons-dms-*.
	fp2, err := Fingerprint(NewDirs(env), nil, srcDir)
	if err != nil || fp2 != fp1 {
		t.Fatalf("Fingerprint unstable: %q != %q (%v)", fp2, fp1, err)
	}
	writeFile(t, filepath.Join(dataHome, "icons", "dux-icons-dms-0123abcd", Marker), []byte("dux-icons 1\n"))
	writeFile(t, filepath.Join(dataHome, "icons", "dux-icons-dms-0123abcd", "index.theme"), []byte("[Icon Theme]\nName=Dux\nDirectories=symbolic/apps\n"))
	writeFile(t, filepath.Join(dataHome, "icons", "dux-icons-dms-0123abcd", "symbolic", "apps", "new-symbolic.svg"), []byte("<svg/>"))
	fpPublished, err := Fingerprint(NewDirs(env), nil, srcDir)
	if err != nil || fpPublished != fp1 {
		t.Fatalf("publishing dux-icons-dms-* changed fingerprint: %q != %q", fpPublished, fp1)
	}

	// Verify Lookups cache hit, version check, and corruption recovery.
	var cached map[string]any
	rawCache, err := os.ReadFile(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawCache, &cached); err != nil {
		t.Fatal(err)
	}
	if int(cached["version"].(float64)) != LookupsVersion {
		t.Fatalf("lookups.json version = %v, want %d", cached["version"], LookupsVersion)
	}
	for _, broken := range []string{"", "{", "[]", `{"version":1,"key":"x","resolved":{},"glyphs":{}}`, `{"version":5,"resolved":{"a":1}}`} {
		writeFile(t, cacheFile, []byte(broken))
		fpBroken, err := Fingerprint(NewDirs(env), nil, srcDir)
		if err != nil || fpBroken != fp1 {
			t.Fatalf("broken cache %q broke fingerprint: (%q, %v)", broken, fpBroken, err)
		}
	}

	// Track changes: new app, rewritten icon in place, new hicolor dir, edited src file, symlink store switch.
	seen := map[string]bool{fp1: true}
	addFP := func(label string) {
		t.Helper()
		fp, err := Fingerprint(NewDirs(env), nil, srcDir)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if seen[fp] {
			t.Fatalf("%s did not change fingerprint %q", label, fp)
		}
		seen[fp] = true
	}

	art := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" fill="#c33"/></svg>`
	newIcon := filepath.Join(dataHome, "icons", "hicolor", "scalable", "apps", "newapp.svg")
	writeFile(t, newIcon, []byte(art))
	writeFile(t, filepath.Join(dataHome, "applications", "newapp.desktop"), []byte("[Desktop Entry]\nType=Application\nName=newapp\nIcon=newapp\n"))
	addFP("added newapp")

	// Rewrite same length with bumped mtime.
	writeFile(t, newIcon, []byte(strings.ReplaceAll(art, "#c33", "#3c3")))
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(newIcon, future, future)
	addFP("rewrote newapp.svg in place")

	// New hicolor size dir.
	if err := os.MkdirAll(filepath.Join(dataHome, "icons", "hicolor", "128x128", "apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	addFP("created 128x128/apps")

	// Edit template in srcDir.
	tmpl := filepath.Join(srcDir, "templates", "circle.svg")
	origTmpl, _ := os.ReadFile(tmpl)
	writeFile(t, tmpl, append(origTmpl, '\n'))
	addFP("edited template in srcDir")

	// Symlink generation switch in installed theme symbolic icon.
	store := filepath.Join(dataHome, "store")
	writeFile(t, filepath.Join(store, "1", "newapp-symbolic.svg"), []byte(art))
	writeFile(t, filepath.Join(store, "2", "newapp-symbolic.svg"), []byte(strings.ReplaceAll(art, "#c33", "#111")))
	curLink := filepath.Join(store, "current")
	if err := os.Symlink(filepath.Join(store, "1"), curLink); err != nil {
		t.Fatal(err)
	}
	papirusSym := filepath.Join(dataHome, "icons", "Papirus", "symbolic", "apps", "newapp-symbolic.svg")
	if err := os.MkdirAll(filepath.Dir(papirusSym), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dataHome, "icons", "Papirus", "index.theme"), []byte(
		"[Icon Theme]\nName=Papirus\nDirectories=symbolic/apps\n[symbolic/apps]\nContext=Applications\nSize=16\n",
	))
	if err := os.Symlink(filepath.Join(curLink, "newapp-symbolic.svg"), papirusSym); err != nil {
		t.Fatal(err)
	}
	addFP("added Papirus theme symlink")

	nextLink := filepath.Join(store, "next")
	if err := os.Symlink(filepath.Join(store, "2"), nextLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(nextLink, curLink); err != nil {
		t.Fatal(err)
	}
	addFP("switched store generation symlink")

	// Rewrite desktop entry and delete it -> fingerprint changes each time.
	desktopPath := filepath.Join(dataHome, "applications", "newapp.desktop")
	writeFile(t, desktopPath, []byte("[Desktop Entry]\nType=Application\nName=newapp\nIcon=alpha\n"))
	addFP("edited newapp.desktop")
	if err := os.Remove(desktopPath); err != nil {
		t.Fatal(err)
	}
	addFP("deleted newapp.desktop")

	// Loose icon in dataHome/icons changes fingerprint.
	writeFile(t, filepath.Join(dataHome, "icons", "loose.png"), []byte{})
	addFP("added loose.png")

	// Cached gone path triggers re-lookup and repairs cache.
	staleDirs := NewDirs(env)
	if _, err := Fingerprint(staleDirs, nil, srcDir); err != nil {
		t.Fatal(err)
	}
	rawCache2, err := os.ReadFile(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	var diskCache map[string]any
	if err := json.Unmarshal(rawCache2, &diskCache); err != nil {
		t.Fatal(err)
	}
	resMap := diskCache["resolved"].(map[string]any)
	resMap["alpha"] = filepath.Join(tmp, "gone.svg")
	patched, _ := json.Marshal(diskCache)
	writeFile(t, cacheFile, patched)
	repairedDirs := NewDirs(env)
	if _, err := Fingerprint(repairedDirs, nil, srcDir); err != nil {
		t.Fatal(err)
	}
	if ptr := repairedDirs.Lookups.Resolved["alpha"]; ptr == nil || !strings.HasSuffix(*ptr, filepath.Join("scalable", "apps", "alpha.svg")) {
		t.Fatalf("expected repaired cache for alpha, got %v", ptr)
	}

	// FIFO .desktop and FIFO index.theme do not block.
	fifoDesk := filepath.Join(dataHome, "applications", "fifo.desktop")
	if err := syscall.Mkfifo(fifoDesk, 0o600); err != nil {
		t.Fatal(err)
	}
	fifoTheme := filepath.Join(dataHome, "icons", "FifoTheme", "index.theme")
	if err := os.MkdirAll(filepath.Dir(fifoTheme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifoTheme, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Fingerprint(NewDirs(env), nil, srcDir); err != nil {
		t.Fatalf("Fingerprint blocked or failed on FIFOs: %v", err)
	}

	// Unwritable cache directory still computes fingerprint cleanly without error.
	_ = os.RemoveAll(env["XDG_CACHE_HOME"])
	writeFile(t, env["XDG_CACHE_HOME"], []byte("blocker"))
	if _, err := Fingerprint(NewDirs(env), nil, srcDir); err != nil {
		t.Fatalf("Fingerprint failed with unwritable cache dir: %v", err)
	}
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

func TestSymbolicShadowsCacheFollowsChain(t *testing.T) {
	env, _, _, dataHome := fixtureEnv(t)
	writeFile(t, filepath.Join(dataHome, "icons", "Base", "index.theme"),
		[]byte("[Icon Theme]\nName=Base\nDirectories=symbolic/apps\n\n[symbolic/apps]\nSize=16\nType=Scalable\n"))
	writeFile(t, filepath.Join(dataHome, "icons", "Base", "symbolic", "apps", "only-base-symbolic.svg"), []byte("<svg/>"))

	dirs := NewDirs(env)
	dirs.Lookups = LoadLookups(dirs, []string{"Base"}, nil, "")
	if SymbolicShadows(dirs, []string{"hicolor"})["only-base"] {
		t.Fatal("hicolor chain must not see Base")
	}
	if !SymbolicShadows(dirs, []string{"Base"})["only-base"] {
		t.Fatal("Base chain must see Base")
	}
	if !slices.Equal(dirs.Lookups.ShadowChain, []string{"Base", "hicolor"}) {
		t.Fatalf("ShadowChain = %v", dirs.Lookups.ShadowChain)
	}
	if SymbolicShadows(dirs, []string{"hicolor"})["only-base"] {
		t.Fatal("hicolor chain reused Base's cached shadows")
	}

	// A theme the lookup key does not track is never cached.
	dirs.Lookups = LoadLookups(dirs, nil, nil, "")
	SymbolicShadows(dirs, []string{"Base"})
	if dirs.Lookups.ShadowChain != nil {
		t.Fatalf("untracked chain cached: %v", dirs.Lookups.ShadowChain)
	}
}
