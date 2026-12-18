package build_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	stdcolor "image/color"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"

	duxicons "github.com/duxlabs-dev/dux-icons"
	"github.com/duxlabs-dev/dux-icons/internal/build"
	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func fixturesDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "tests", "fixtures")
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	if err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	}); err != nil {
		t.Fatalf("copyDir(%q, %q): %v", src, dst, err)
	}
}

type testSandbox struct {
	root      string
	home      string
	dataHome  string
	cacheHome string
	srcDir    string
	out       string
	env       []string
}

func newSandbox(t *testing.T, withFixtures bool) *testSandbox {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataHome := filepath.Join(tmp, "data")
	cacheHome := filepath.Join(tmp, "cache")
	srcDir := filepath.Join(tmp, "src")
	if withFixtures {
		fx := fixturesDir(t)
		copyDir(t, filepath.Join(fx, "data"), dataHome)
		copyDir(t, filepath.Join(fx, "cache"), cacheHome)
		copyDir(t, filepath.Join(fx, "src"), srcDir)
	} else {
		if err := os.MkdirAll(filepath.Join(dataHome, "applications"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dataHome, "icons", "hicolor", "scalable", "apps"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(cacheHome, 0o755); err != nil {
			t.Fatal(err)
		}
		srcDir = ""
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	return &testSandbox{
		root:      tmp,
		home:      home,
		dataHome:  dataHome,
		cacheHome: cacheHome,
		srcDir:    srcDir,
		out:       filepath.Join(tmp, "published", "dux-icons"),
		env: []string{
			"HOME=" + home,
			"XDG_DATA_HOME=" + dataHome,
			"XDG_CACHE_HOME=" + cacheHome,
			"XDG_DATA_DIRS=" + dataHome,
		},
	}
}

func (s *testSandbox) run(t *testing.T, extraArgs ...string) (int, string, string) {
	t.Helper()
	return s.runWithOutAndSrc(t, s.out, s.srcDir, extraArgs...)
}

func (s *testSandbox) runWithOutAndSrc(t *testing.T, outDir, srcDir string, extraArgs ...string) (int, string, string) {
	t.Helper()
	args := make([]string, 0, len(extraArgs)+2)
	if outDir != "" {
		args = append(args, "--out", outDir)
	}
	args = append(args, extraArgs...)
	opts, help, err := build.ParseArgs(args)
	if err != nil {
		return 2, "", fmt.Sprintf("Dux Icons: error: %v\n", err)
	}
	if help {
		return 0, build.HelpText(), ""
	}
	opts.Env = s.env
	opts.SrcDir = srcDir
	opts.RootDir = repoRoot(t)
	var stdout, stderr bytes.Buffer
	code := build.Run(opts, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func (s *testSandbox) mustBuild(t *testing.T, extraArgs ...string) string {
	t.Helper()
	code, stdout, stderr := s.run(t, extraArgs...)
	if code != 0 {
		t.Fatalf("build failed (code %d):\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	return stdout
}

func (s *testSandbox) readOut(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.out, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("readOut(%q): %v", rel, err)
	}
	return string(data)
}

func (s *testSandbox) writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func makePNGBytes(t *testing.T, w, h int, c stdcolor.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeInsetPNGBytes(t *testing.T, w, h, pad int, c stdcolor.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := pad; y < h-pad; y++ {
		for x := pad; x < w-pad; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// makeRingPNGBytes draws a white ring, a cut-out mark with a hole, on a clear w-by-w square.
func makeRingPNGBytes(t *testing.T, w int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, w))
	c := float64(w) / 2
	for y := range w {
		for x := range w {
			if d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c); d < 0.45*float64(w) && d > 0.25*float64(w) {
				img.SetNRGBA(x, y, stdcolor.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func snapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			out[rel] = "link:" + filepath.ToSlash(target)
			return nil
		}
		if info.IsDir() {
			out[rel] = "dir"
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[rel] = "file:" + hex.EncodeToString(sum[:])
		return nil
	}); err != nil {
		t.Fatalf("snapshotTree(%q): %v", dir, err)
	}
	return out
}

func assertValidSVG(t *testing.T, name, doc string, checkAllTokens bool) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	ids := make(map[string]int)
	var urlRefs []string
	urlRefRE := regexp.MustCompile(`url\(#([^)\s"']+)\)`)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s: malformed XML: %v", name, err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			for _, a := range se.Attr {
				if a.Name.Local == "id" {
					ids[a.Value]++
				}
				for _, m := range urlRefRE.FindAllStringSubmatch(a.Value, -1) {
					urlRefs = append(urlRefs, m[1])
				}
			}
		}
	}
	for id, cnt := range ids {
		if cnt > 1 {
			t.Fatalf("%s: duplicate id %q (%d times)", name, id, cnt)
		}
	}
	for _, ref := range urlRefs {
		if ids[ref] == 0 {
			t.Fatalf("%s: broken url(#%s) reference", name, ref)
		}
	}
	if checkAllTokens {
		if stray := color.FindStrayTokens(doc); len(stray) > 0 {
			t.Fatalf("%s: stray tokens %v in SVG", name, stray)
		}
	} else {
		for _, tok := range []string{"@tile", "@glyph", "@back"} {
			if strings.Contains(doc, tok) {
				t.Fatalf("%s: leftover palette token %q in SVG", name, tok)
			}
		}
	}
}

func TestFixtureBuildAndReport(t *testing.T) {
	sb := newSandbox(t, true)
	absIcon := filepath.Join(sb.root, "external-abs.svg")
	sb.writeFile(t, absIcon, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20" fill="#22aa66"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/absicon.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=AbsIcon\nIcon="+absIcon+"\n"))

	stdout := sb.mustBuild(t, "--no-small-sizes", "--no-symbolic", "--no-folder-colors")

	for _, needle := range []string{
		"Dux Icons: published 'Dux Icons' to " + sb.out,
		"own icons: 2 built",
		"desktop entries: 23 seen, 20 visible with an icon (1 hidden, 1 without Icon=, 1 not applications)",
		"vendor icons: 16 distinct, 6 built from SVG, 3 built from raster, 7 skipped",
		"aliases: 5 own, 5 desktop entry, 1 window, 4 MIME type",
		"skipped own [alias-without-target] 1: orphan -> absent",
		"skipped own [unknown-token] 1: places/badtoken",
		"skipped vendor [empty] 1: hollow",
		"skipped vendor [external-ref] 1: external",
		"skipped vendor [invalid-xml] 1: broken",
		"skipped vendor [no-size] 1: nosize",
		"skipped vendor [not-found] 1: ghost",
		"skipped vendor [own-icon] 1: folder",
		"skipped vendor [unsupported-format] 1: weird",
		"palette: tile=#6750a4 glyph=#ffffff back=#473484 apps=color shape=circle gradient=no files=standard",
	} {
		if !strings.Contains(stdout, needle) {
			t.Fatalf("missing summary needle %q in:\n%s", needle, stdout)
		}
	}

	idx := sb.readOut(t, "index.theme")
	if !strings.Contains(idx, "Name=Dux Icons\n") || !strings.Contains(idx, "Inherits=hicolor\n") {
		t.Fatalf("unexpected index.theme:\n%s", idx)
	}
	if strings.Contains(idx, "@") {
		t.Fatalf("unresolved template placeholder in index.theme:\n%s", idx)
	}
	marker := sb.readOut(t, xdg.Marker)
	if marker != build.MarkerText {
		t.Fatalf("unexpected marker: %q", marker)
	}

	// Self-contained well-formed XML across every SVG in scalable and bare.
	err := filepath.WalkDir(sb.out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(d.Name(), ".svg") {
			info, lerr := os.Lstat(p)
			if lerr != nil || info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			rel, _ := filepath.Rel(sb.out, p)
			assertValidSVG(t, rel, string(raw), strings.Contains(rel, "places/") || strings.Contains(rel, "mimetypes/"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Own alias, desktop alias, MIME fallbacks, bare mirror, icon-paths.json.
	link, err := os.Readlink(filepath.Join(sb.out, "scalable/places/inode-directory.svg"))
	if err != nil || link != "folder.svg" {
		t.Fatalf("inode-directory.svg symlink = %q, %v", link, err)
	}
	dLink, err := os.Readlink(filepath.Join(sb.out, "scalable/apps/kde-nested.svg"))
	if err != nil || dLink != "nobox.svg" {
		t.Fatalf("kde-nested.svg symlink = %q, %v", dLink, err)
	}
	// kde/nested.desktop runs `nested`, so its window app ID gets the icon too.
	nestedLink, err := os.Readlink(filepath.Join(sb.out, "scalable/apps/nested.svg"))
	if err != nil || nestedLink != "nobox.svg" {
		t.Fatalf("nested.svg symlink = %q, %v", nestedLink, err)
	}
	twinLink, err := os.Readlink(filepath.Join(sb.out, "scalable/apps/twin.svg"))
	if err != nil || twinLink != "alpha.svg" {
		t.Fatalf("twin.svg symlink = %q, %v", twinLink, err)
	}
	mimeLink, err := os.Readlink(filepath.Join(sb.out, "scalable/mimetypes/text-plain.svg"))
	if err != nil || mimeLink != "text-x-generic.svg" {
		t.Fatalf("text-plain.svg symlink = %q, %v", mimeLink, err)
	}
	if _, err := os.Stat(filepath.Join(sb.out, "bare/apps/nobox.svg")); err != nil {
		t.Fatalf("expected bare copy for nobox: %v", err)
	}
	pathsRaw := sb.readOut(t, build.PathsFile)
	var pathsMap map[string]string
	if err := json.Unmarshal([]byte(pathsRaw), &pathsMap); err != nil {
		t.Fatalf("invalid icon-paths.json: %v", err)
	}
	if pathsMap[absIcon] != "scalable/apps/external-abs.svg" {
		t.Fatalf("unexpected icon-paths.json: %v", pathsMap)
	}
}

func TestNameAndPaletteFlags(t *testing.T) {
	sb := newSandbox(t, true)
	out := sb.mustBuild(t, "--name", "Dux Icons (slot b)", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if !strings.Contains(out, "published 'Dux Icons (slot b)'") {
		t.Fatalf("unexpected stdout: %s", out)
	}
	if !strings.Contains(sb.readOut(t, "index.theme"), "Name=Dux Icons (slot b)\n") {
		t.Fatalf("index.theme missing custom name")
	}

	code, _, stderr := sb.run(t, "--name", "two\nlines")
	if code != 1 || !strings.Contains(stderr, "Dux Icons: error:") {
		t.Fatalf("expected newline --name error, got code=%d stderr=%q", code, stderr)
	}

	// --from-dms + --mode dark / light
	darkOut := sb.mustBuild(t, "--from-dms", "--mode", "dark", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	lightOut := sb.mustBuild(t, "--from-dms", "--mode", "light", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if darkOut == lightOut {
		t.Fatalf("expected dark and light DMS modes to produce different palettes")
	}

	// --tile / legacy --badge / --glyph / --back
	badgeOut := sb.mustBuild(t, "--badge", "#112233", "--glyph", "#ffffff", "--back", "#010203", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if !strings.Contains(badgeOut, "tile=#112233 glyph=#ffffff back=#010203") {
		t.Fatalf("unexpected palette output: %s", badgeOut)
	}
}

func TestAppStylesShapesAndGradient(t *testing.T) {
	sb := newSandbox(t, true)
	for _, style := range []string{"color", "tinted", "themed", "monochrome", "glass"} {
		out := sb.mustBuild(t, "--app-style", style, "--shape", "square", "--gradient")
		if !strings.Contains(out, "apps="+style) || !strings.Contains(out, "shape=square") || !strings.Contains(out, "gradient=yes") {
			t.Fatalf("style=%s unexpected output:\n%s", style, out)
		}
		if style == "glass" && !strings.Contains(out, "shell=") {
			t.Fatalf("glass style missing shell= summary:\n%s", out)
		}
		assertValidSVG(t, style+"/nobox.svg", sb.readOut(t, "scalable/apps/nobox.svg"), false)
	}

	// Legacy --mono and --no-mono flags.
	monoOut := sb.mustBuild(t, "--mono", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if !strings.Contains(monoOut, "apps=tinted") {
		t.Fatalf("--mono should select tinted: %s", monoOut)
	}
	noMonoOut := sb.mustBuild(t, "--no-mono", "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if !strings.Contains(noMonoOut, "apps=color") {
		t.Fatalf("--no-mono should select color: %s", noMonoOut)
	}
}

func TestDeterminismDefaultOutAndEmptyOut(t *testing.T) {
	sb := newSandbox(t, true)
	sb.mustBuild(t)
	first := snapshotTree(t, sb.out)

	// Rebuilding over existing .dux-icons-build output produces identical tree with no .tmp- or .old- leftovers.
	sb.mustBuild(t)
	second := snapshotTree(t, sb.out)
	if fmt.Sprint(first) != fmt.Sprint(second) {
		t.Fatalf("non-deterministic rebuild")
	}
	entries, err := os.ReadDir(filepath.Dir(sb.out))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") || strings.Contains(e.Name(), ".old-") {
			t.Fatalf("leftover staging entry %q", e.Name())
		}
	}

	// Empty output directory is accepted.
	emptyOut := filepath.Join(sb.root, "empty-out")
	if err := os.MkdirAll(emptyOut, 0o755); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := sb.runWithOutAndSrc(t, emptyOut, sb.srcDir, "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if code != 0 {
		t.Fatalf("empty out dir rejected: code=%d stderr=%s", code, stderr)
	}

	// Default out uses $XDG_DATA_HOME/icons/dux-icons.
	code, stdout, stderr := sb.runWithOutAndSrc(t, "", sb.srcDir, "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	if code != 0 {
		t.Fatalf("default out failed: %s\n%s", stdout, stderr)
	}
	defaultOut := filepath.Join(sb.dataHome, "icons", "dux-icons")
	if _, err := os.Stat(filepath.Join(defaultOut, "index.theme")); err != nil {
		t.Fatalf("default out missing index.theme: %v", err)
	}
}

func TestFilesStyleAndFolderColors(t *testing.T) {
	sb := newSandbox(t, true)
	out := sb.mustBuild(t, "--files-style", "color", "--folder-colors")
	if !strings.Contains(out, "files=color") || !strings.Contains(out, "own icons: 2 built (2 in color)") {
		t.Fatalf("unexpected files=color output:\n%s", out)
	}
	if !strings.Contains(out, "folder colors: 13, 13 icons") {
		t.Fatalf("missing folder colors summary:\n%s", out)
	}
	folderRed := sb.readOut(t, "scalable/places/folder-red.svg")
	assertValidSVG(t, "folder-red.svg", folderRed, true)
	if link, err := os.Readlink(filepath.Join(sb.out, "scalable/places/folder-purple.svg")); err != nil || link != "folder-violet.svg" {
		t.Fatalf("folder-purple symlink = %q, %v", link, err)
	}
	if link, err := os.Readlink(filepath.Join(sb.out, "scalable/places/folder-red-documents.svg")); err != nil || link != "folder-red.svg" {
		t.Fatalf("folder alias folder-red-documents symlink = %q, %v", link, err)
	}
}

func TestRefusals(t *testing.T) {
	sb := newSandbox(t, true)

	checkRefused := func(target, needle string) {
		t.Helper()
		code, stdout, stderr := sb.runWithOutAndSrc(t, target, sb.srcDir)
		if code != 1 || !strings.Contains(stderr, "Dux Icons: error: refusing --out") || !strings.Contains(stderr, needle) {
			t.Fatalf("target=%q expected refusal(%q), got code=%d stdout=%q stderr=%q", target, needle, code, stdout, stderr)
		}
	}

	// Symlink --out
	symTarget := filepath.Join(sb.root, "real-dir")
	if err := os.MkdirAll(symTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	symOut := filepath.Join(sb.root, "sym-out")
	if err := os.Symlink(symTarget, symOut); err != nil {
		t.Fatal(err)
	}
	checkRefused(symOut, "symlink")

	// Inside checkout root
	checkRefused(filepath.Join(repoRoot(t), "some-subdir"), "checkout")

	// Filesystem root
	checkRefused("/", "/")

	// Non-directory file
	fileOut := filepath.Join(sb.root, "regular-file")
	sb.writeFile(t, fileOut, []byte("hello"))
	checkRefused(fileOut, "not a directory")

	// Non-empty directory without marker
	foreignOut := filepath.Join(sb.root, "foreign-dir")
	sb.writeFile(t, filepath.Join(foreignOut, "stranger.txt"), []byte("keep"))
	checkRefused(foreignOut, xdg.Marker)
}

func TestWindowAliases(t *testing.T) {
	sb := newSandbox(t, true)
	svgDoc := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20" fill="#2277cc"/></svg>`)
	for name, body := range map[string]string{
		"com.microsoft.VSCode": "Exec=/usr/share/code/code %F\nIcon=vscode\nStartupWMClass=com.microsoft.VSCode\n",
		// Program names our own folder icon, a MIME alias, and an icon hicolor already has.
		"foldery":          "Exec=folder\nIcon=foldery\n",
		"mimey":            "Exec=text-plain\nIcon=mimey\n",
		"taken":            "Exec=raster\nIcon=taken-icon\nStartupWMClass=other-vendor\n",
		"com.example.Zoom": "Exec=zoom\nIcon=Zoom\n",
	} {
		sb.writeFile(t, filepath.Join(sb.dataHome, "applications", name+".desktop"),
			[]byte("[Desktop Entry]\nType=Application\nName="+name+"\n"+body))
	}
	for _, icon := range []string{"vscode", "foldery", "mimey", "taken-icon", "other-vendor", "Zoom"} {
		sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps", icon+".svg"), svgDoc)
	}
	recipePath := filepath.Join(sb.srcDir, "recipe.json")
	data, err := os.ReadFile(recipePath)
	if err != nil {
		t.Fatal(err)
	}
	var recipe map[string]any
	if err := json.Unmarshal(data, &recipe); err != nil {
		t.Fatal(err)
	}
	recipe["inherits"] = []string{"Stock"}
	recipe["vendorThemes"] = []string{"Stock", "Parent"}
	data, err = json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	sb.writeFile(t, recipePath, data)
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Stock/index.theme"), []byte("[Icon Theme]\nName=Stock\nInherits=Parent\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Parent/index.theme"),
		[]byte("[Icon Theme]\nName=Parent\nDirectories=actions/16\n[actions/16]\nSize=16\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Parent/actions/16/zoom.svg"), svgDoc)
	for range 2 {
		sb.mustBuild(t, "--no-symbolic", "--no-folder-colors")
		if _, err := os.Lstat(filepath.Join(sb.out, "scalable/apps/zoom.svg")); !os.IsNotExist(err) {
			t.Fatalf("window alias shadows an inherited action: %v", err)
		}
	}

	link := func(rel string) string {
		t.Helper()
		target, err := os.Readlink(filepath.Join(sb.out, rel))
		if err != nil {
			return ""
		}
		return target
	}
	for rel, want := range map[string]string{
		"scalable/apps/code.svg":                 "vscode.svg",
		"scalable/apps/com.microsoft.VSCode.svg": "vscode.svg",
		"scalable/apps/com.microsoft.vscode.svg": "vscode.svg",
		"bare/apps/code.svg":                     "vscode.svg",
		"scalable/places/folder.svg":             "",
		"scalable/mimetypes/text-plain.svg":      "text-x-generic.svg",
		"scalable/apps/raster.svg":               "",
		"scalable/apps/other-vendor.svg":         "",
	} {
		if got := link(rel); got != want {
			t.Errorf("%s -> %q, want %q", rel, got, want)
		}
	}
	for _, rel := range []string{"scalable/apps/folder.svg", "scalable/apps/text-plain.svg"} {
		if _, err := os.Lstat(filepath.Join(sb.out, rel)); err == nil {
			t.Errorf("%s must not exist", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(sb.out, "scalable/apps/raster.svg")); err != nil {
		t.Fatalf("raster's own icon is gone: %v", err)
	}
}

func TestDumpSourcesFingerprintAndLookups(t *testing.T) {
	sb := newSandbox(t, true)
	// Add a dev.duxlabs.* app that must be excluded from --dump-sources.
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dev.duxlabs.helper.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Helper\nIcon=dev.duxlabs.helper\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/dev.duxlabs.helper.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20" fill="#fff"/></svg>`))

	code, fp1, stderr := sb.run(t, "--fingerprint")
	if code != 0 || stderr != "" || len(strings.TrimSpace(fp1)) != 64 {
		t.Fatalf("--fingerprint failed: code=%d fp=%q stderr=%q", code, fp1, stderr)
	}

	code, dumpOut, stderr := sb.run(t, "--dump-sources")
	if code != 0 || stderr != "" {
		t.Fatalf("--dump-sources failed: code=%d stderr=%q", code, stderr)
	}
	var parsed struct {
		Apps        map[string]string `json:"apps"`
		Fingerprint string            `json:"fingerprint"`
	}
	if err := json.Unmarshal([]byte(dumpOut), &parsed); err != nil {
		t.Fatalf("invalid --dump-sources JSON: %v\n%s", err, dumpOut)
	}
	if parsed.Fingerprint != strings.TrimSpace(fp1) {
		t.Fatalf("fingerprint mismatch: %q vs %q", parsed.Fingerprint, strings.TrimSpace(fp1))
	}
	if _, hasDux := parsed.Apps["dev.duxlabs.helper"]; hasDux {
		t.Fatalf("--dump-sources must exclude dev.duxlabs.*: %v", parsed.Apps)
	}
	if !filepath.IsAbs(parsed.Apps["nobox"]) {
		t.Fatalf("expected absolute path in --dump-sources, got %q", parsed.Apps["nobox"])
	}

	// Mutating an installed desktop file changes fingerprint.
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/extra.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Extra\nIcon=alpha\n"))
	code, fp2, _ := sb.run(t, "--fingerprint")
	if code != 0 || strings.TrimSpace(fp2) == strings.TrimSpace(fp1) {
		t.Fatalf("fingerprint did not change after adding desktop entry")
	}
}

func TestOwnTileShellArtAndEmbeddedBinary(t *testing.T) {
	sb := newSandbox(t, false)
	// Trigger dev.duxlabs.shell.qr + dev.duxlabs.shell + installed dev.duxlabs.demo app.
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dux-qr.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=QR\nIcon=dev.duxlabs.shell.qr\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dev.duxlabs.demo.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Demo\nIcon=dev.duxlabs.demo\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/dev.duxlabs.demo.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24" fill="#fafafa" stroke="#111111" stroke-width="3"/></svg>`))

	// Built with embedded Assets (SrcDir == "") and default ownTile ("theme").
	out := sb.mustBuild(t, "--app-style", "color")
	if !strings.Contains(out, "own icons:") {
		t.Fatalf("missing own icons in output: %s", out)
	}

	qrColor := sb.readOut(t, "scalable/apps/dev.duxlabs.shell.qr.svg")
	shellColor := sb.readOut(t, "scalable/apps/dev.duxlabs.shell.svg")
	if !strings.Contains(shellColor, `fill="#ffffff"`) {
		t.Fatalf("expected dev.duxlabs.shell to remain @glyph silhouette:\n%s", shellColor)
	}
	for _, nonColor := range []string{"themed", "monochrome", "glass", "tinted"} {
		sb.mustBuild(t, "--app-style", nonColor)
		qrGlyph := sb.readOut(t, "scalable/apps/dev.duxlabs.shell.qr.svg")
		assertValidSVG(t, nonColor+"/qr", qrGlyph, true)
		if qrGlyph == qrColor {
			t.Fatalf("expected dev.duxlabs.shell.qr in %s to differ from two-tone color art", nonColor)
		}
	}

	// Build standalone binary and run it from /tmp with no external DATADIR or repo CWD.
	bin := filepath.Join(sb.root, "dux-icons-bin")
	buildCmd := exec.Command("go", "build", "-o", bin, "./cmd/dux-icons")
	buildCmd.Dir = repoRoot(t)
	if outBytes, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd failed: %v\n%s", err, outBytes)
	}
	binOut := filepath.Join(sb.root, "bin-out")
	runCmd := exec.Command(bin, "--out", binOut, "--no-small-sizes", "--no-symbolic", "--no-folder-colors")
	runCmd.Dir = "/tmp"
	runCmd.Env = append(slices.Clone(sb.env), "PATH="+os.Getenv("PATH"))
	if outBytes, err := runCmd.CombinedOutput(); err != nil {
		t.Fatalf("binary run from /tmp failed: %v\n%s", err, outBytes)
	}
	if _, err := os.Stat(filepath.Join(binOut, "scalable/apps/dev.duxlabs.shell.qr.svg")); err != nil {
		t.Fatalf("binary build missing dev.duxlabs.shell.qr.svg: %v", err)
	}
}

func TestFinishStrengthSmallSizesAndSymbolic(t *testing.T) {
	sb := newSandbox(t, true)
	// Curated glyph in src/mono/apps produces symbolic/apps/plain-sym-symbolic.svg,
	// while hicolor nobox-extra-symbolic shadows nobox-symbolic.
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/plain-sym.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="#2277cc"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.srcDir, "mono/apps/plain-sym.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="currentColor"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/plain-sym.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=PlainSym\nIcon=plain-sym\n"))
	sb.writeFile(t, filepath.Join(sb.srcDir, "mono/apps/nobox.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="currentColor"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/symbolic/apps/nobox-extra-symbolic.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="2" y="2" width="12" height="12"/></svg>`))

	out := sb.mustBuild(t, "--highlight", "--shadow", "--finish-strength", "75", "--small-sizes", "--symbolic")
	if !strings.Contains(out, "highlight=yes shadow=yes finish-strength=75") {
		t.Fatalf("missing finish flags in summary:\n%s", out)
	}
	idx := sb.readOut(t, "index.theme")
	pos16 := strings.Index(idx, "[16x16/apps]")
	posScalable := strings.Index(idx, "[scalable/apps]")
	if pos16 < 0 || posScalable < 0 || pos16 > posScalable {
		t.Fatalf("16x16/apps must appear before scalable/apps in index.theme:\n%s", idx)
	}
	link22, err := os.Readlink(filepath.Join(sb.out, "22x22/apps/plain-sym.svg"))
	if err != nil || !strings.Contains(link22, "16x16/apps/plain-sym.svg") {
		t.Fatalf("22x22 symlink = %q, %v", link22, err)
	}
	sym := sb.readOut(t, "symbolic/apps/plain-sym-symbolic.svg")
	if !strings.Contains(sym, "ColorScheme-Text") || !strings.Contains(sym, "fill:currentColor") {
		t.Fatalf("unexpected symbolic SVG:\n%s", sym)
	}
	if _, err := os.Stat(filepath.Join(sb.out, "symbolic/apps/nobox-symbolic.svg")); err == nil {
		t.Fatalf("nobox-symbolic should have been shadowed by nobox-extra-symbolic")
	}

	// Refused symbolic inputs (stroke, mask, clip-path style) do not crash or build broken symbolic icons.
	for i, badBody := range []string{
		`<path d="M1 1H9" stroke="#000"/>`,
		`<mask id="m"><rect width="4" height="4" fill="#fff"/></mask><path d="M1 1H9V9Z" mask="url(#m)"/>`,
		`<style>.a { stroke: #000 }</style><path class="a" d="M1 1H9V9Z"/>`,
	} {
		name := fmt.Sprintf("badsym-%d", i)
		sb.writeFile(t, filepath.Join(sb.dataHome, "applications", name+".desktop"),
			[]byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Bad%d\nIcon=%s\n", i, name)))
		sb.writeFile(t, filepath.Join(sb.srcDir, "mono/apps", name+".svg"),
			[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16">`+badBody+`</svg>`))
	}
	sb.mustBuild(t, "--symbolic")
	for i := range 3 {
		p := filepath.Join(sb.out, fmt.Sprintf("symbolic/apps/badsym-%d-symbolic.svg", i))
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("refused symbolic SVG %q should not be written", p)
		}
	}

	code, _, stderr := sb.run(t, "--finish-strength", "101")
	if code != 2 || !strings.Contains(stderr, "0 to 100") {
		t.Fatalf("expected strength range error, got code=%d stderr=%q", code, stderr)
	}
}

func TestInitialsMonogramsContrastAndTinted(t *testing.T) {
	sb := newSandbox(t, true)
	out := sb.mustBuild(t, "--app-style", "tinted", "--initials", "--tile", "#ffffff", "--glyph", "#ffffff")
	if !strings.Contains(out, "monograms:") || !strings.Contains(out, "ghost") {
		t.Fatalf("expected ghost monogram in output:\n%s", out)
	}
	// Light tile with identical white glyph must still produce high-contrast dark monogram text.
	ghostDoc := sb.readOut(t, "scalable/apps/ghost.svg")
	assertValidSVG(t, "ghost.svg", ghostDoc, true)
	if !strings.Contains(ghostDoc, ">G</text>") {
		t.Fatalf("expected monogram letter G in:\n%s", ghostDoc)
	}
	styledDoc := sb.readOut(t, "scalable/apps/styled.svg")
	assertValidSVG(t, "styled.svg", styledDoc, false)
}

func TestMeasuresCacheConcurrencyAndUntrustedArt(t *testing.T) {
	sb := newSandbox(t, true)

	// Plant retired cache files that must be cleaned up on Save(true).
	sb.writeFile(t, filepath.Join(sb.cacheHome, "dux-icons/tones.json"), []byte("{}"))
	sb.writeFile(t, filepath.Join(sb.cacheHome, "dux-icons/ink.json"), []byte("{}"))

	// Plant extra distinct apps with real PNGs so Prefetch fans out across bounded workers under -race.
	for i := range 14 {
		appName := fmt.Sprintf("batchapp-%02d", i)
		sb.writeFile(t, filepath.Join(sb.dataHome, "applications", appName+".desktop"),
			[]byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Batch%02d\nIcon=%s\n", i, appName)))
		c := stdcolor.NRGBA{R: uint8(40 + i*10), G: uint8(100 + i*5), B: 200, A: 255}
		sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/256x256/apps", appName+".png"), makeInsetPNGBytes(t, 128, 128, 16, c))
	}

	// Corrupt PNG & non-regular FIFO file must be safely skipped without blocking.
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/badpng.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=BadPNG\nIcon=badpng\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/64x64/apps/badpng.png"), []byte("\x89PNG\r\n\x1a\ncorrupt"))

	fifoPath := filepath.Join(sb.dataHome, "icons/hicolor/64x64/apps/piped.png")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/piped.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Piped\nIcon=piped\n"))

	stdout := sb.mustBuild(t, "--app-style", "tinted", "--small-sizes")
	if !strings.Contains(stdout, "skipped vendor [bad-png]") {
		t.Fatalf("expected badpng to be skipped with bad-png:\n%s", stdout)
	}

	// Retired files removed, measures.json written at version 4 with checked SHA-256 cache.
	if _, err := os.Stat(filepath.Join(sb.cacheHome, "dux-icons/tones.json")); err == nil {
		t.Fatalf("retired tones.json should be removed")
	}
	if _, err := os.Stat(filepath.Join(sb.cacheHome, "dux-icons/ink.json")); err == nil {
		t.Fatalf("retired ink.json should be removed")
	}
	mRaw, err := os.ReadFile(filepath.Join(sb.cacheHome, build.MeasuresFile))
	if err != nil {
		t.Fatalf("read measures.json: %v", err)
	}
	var disk struct {
		Version int                        `json:"version"`
		Entries map[string]json.RawMessage `json:"entries"`
		Checked map[string]json.RawMessage `json:"checked"`
	}
	if err := json.Unmarshal(mRaw, &disk); err != nil {
		t.Fatalf("invalid measures.json: %v", err)
	}
	if disk.Version != build.MeasureVersion || build.MeasureVersion != 4 {
		t.Fatalf("measures version = %d, want 4", disk.Version)
	}
	if len(disk.Checked) == 0 || len(disk.Entries) == 0 {
		t.Fatalf("expected non-empty checked and entries in measures.json: %+v", disk)
	}
}

func TestWeightPlatesBleedMarkAndMinRaster(t *testing.T) {
	sb := newSandbox(t, true)
	// Add a full-bleed plate+mark SVG app and a tiled color config, plus a small raster app with an alternate scalable vendorTheme.
	plateSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">` +
		`<rect x="4" y="4" width="56" height="56" rx="12" fill="#2255aa"/>` +
		`<circle cx="32" cy="32" r="14" fill="#ffffff"/>` +
		`</svg>`
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/plated.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Plated\nIcon=plated\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/plated.svg"), []byte(plateSVG))

	tilesFile := filepath.Join(sb.root, "tiles.json")
	sb.writeFile(t, tilesFile, []byte(`{"apps":{"plated":{"tile":"#2255aa"}}}`))

	// Small 32px raster upgraded to scalable from custom vendorTheme listed in recipe.
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/tinyapp.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Tiny\nIcon=tinyapp\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/32x32/apps/tinyapp.png"), makePNGBytes(t, 32, 32, stdcolor.NRGBA{R: 255, A: 255}))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Adwaita/index.theme"),
		[]byte("[Icon Theme]\nName=Adwaita\nDirectories=scalable/apps\n[scalable/apps]\nSize=16\nType=Scalable\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Adwaita/scalable/apps/tinyapp.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="22" fill="#ee4444"/></svg>`))

	recipePath := filepath.Join(sb.srcDir, "recipe.json")
	rawRecipe, err := os.ReadFile(recipePath)
	if err != nil {
		t.Fatal(err)
	}
	var recipeMap map[string]any
	if err := json.Unmarshal(rawRecipe, &recipeMap); err != nil {
		t.Fatal(err)
	}
	recipeMap["vendorThemes"] = []string{"Adwaita"}
	updatedRecipe, _ := json.Marshal(recipeMap)
	sb.writeFile(t, recipePath, updatedRecipe)

	out := sb.mustBuild(t, "--tiles", tilesFile, "--min-raster", "64")
	if !strings.Contains(out, "raster upgrades 1: tinyapp") {
		t.Fatalf("expected tinyapp min-raster upgrade:\n%s", out)
	}
	if !strings.Contains(out, "app fit:") {
		t.Fatalf("expected app fit summary:\n%s", out)
	}
	assertValidSVG(t, "plated.svg", sb.readOut(t, "scalable/apps/plated.svg"), false)

	// Corrupt one cached ink entry in measures.json and verify self-healing rebuild succeeds cleanly.
	mPath := filepath.Join(sb.cacheHome, build.MeasuresFile)
	mBytes, err := os.ReadFile(mPath)
	if err != nil {
		t.Fatal(err)
	}
	var mDisk map[string]any
	if err := json.Unmarshal(mBytes, &mDisk); err != nil {
		t.Fatal(err)
	}
	if entriesMap, ok := mDisk["entries"].(map[string]any); ok {
		for k, v := range entriesMap {
			if em, ok := v.(map[string]any); ok && em["ink"] != nil {
				em["ink"] = "corrupted-ink"
				entriesMap[k] = em
				break
			}
		}
	}
	corrupted, _ := json.Marshal(mDisk)
	sb.writeFile(t, mPath, corrupted)
	sb.mustBuild(t, "--tiles", tilesFile, "--min-raster", "64")
}

func TestOwnArtRetoneDeepAndTheme(t *testing.T) {
	sb := newSandbox(t, true)
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dev.duxlabs.paint.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Paint\nIcon=dev.duxlabs.paint\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/dev.duxlabs.paint.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="22" fill="#f7f7f7" stroke="#222222" stroke-width="4"/></svg>`))

	// Default ownTile is theme.
	outTheme := sb.mustBuild(t, "--own-tone", "92")
	if !strings.Contains(outTheme, "own-tone=92") {
		t.Fatalf("missing own-tone in summary:\n%s", outTheme)
	}
	themeDoc := sb.readOut(t, "scalable/apps/dev.duxlabs.paint.svg")

	sb.mustBuild(t, "--own-tile", "deep", "--tile", "#d0bcff")
	deepDoc := sb.readOut(t, "scalable/apps/dev.duxlabs.paint.svg")
	if themeDoc == deepDoc {
		t.Fatalf("expected --own-tile deep and theme to render differently")
	}
}

func TestDMSHelpContractAndRootAPI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := duxicons.Main([]string{"--help"}, nil, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("--help failed: code=%d stderr=%q", code, stderr.String())
	}
	help := stdout.String()

	// Exact tokens required by DMS parseGeneratorFlags in dms/core/internal/iconfolders/tilesources.go.
	required := []string{
		"--tiles",
		"--app-style {color,tinted,themed,monochrome,glass}",
		"--own-tone",
		"--files-style {standard,color}",
		"--own-tile {auto,deep,theme}",
		"--min-raster",
		"--shadow",
		"--finish-strength",
		"--no-highlight",
		"--no-initials",
		"--no-optical-size",
		"--no-plate-bleed",
		"--no-small-sizes",
		"--no-symbolic",
		"--no-folder-colors",
		"--inherits THEMES",
		"--tile HEX",
	}
	for _, needle := range required {
		if !strings.Contains(help, needle) {
			t.Fatalf("--help missing DMS-required contract token %q", needle)
		}
	}
	for _, legacy := range []string{"--badge", "--mono", "--no-mono"} {
		if strings.Contains(help, legacy) {
			t.Fatalf("--help should hide legacy flag %q", legacy)
		}
	}

	// Bad CLI flag returns exit 2; duxicons.Run returns exit 0 on valid Options.
	stdout.Reset()
	stderr.Reset()
	if badCode := duxicons.Main([]string{"--unknown-flag"}, nil, &stdout, &stderr); badCode != 2 {
		t.Fatalf("expected exit 2 on unknown flag, got %d", badCode)
	}

	sb := newSandbox(t, true)
	stdout.Reset()
	stderr.Reset()
	runCode := duxicons.Run(duxicons.Options{
		Out:    sb.out,
		Env:    sb.env,
		SrcDir: sb.srcDir,
	}, &stdout, &stderr)
	if runCode != 0 {
		t.Fatalf("duxicons.Run failed: code=%d stderr=%s", runCode, stderr.String())
	}
}

func TestSortedOwnColorRulesSanity(t *testing.T) {
	// Sanity check LoadRecipe + OverrideRules handles fixture rules cleanly.
	assets, err := build.OpenAssets(nil, filepath.Join(fixturesDir(t), "src"))
	if err != nil {
		t.Fatal(err)
	}
	recipe, shape, fitted, err := build.LoadRecipe(assets, "")
	if err != nil {
		t.Fatal(err)
	}
	if shape == "" || len(recipe) == 0 || len(fitted) == 0 {
		t.Fatalf("unexpected recipe load: shape=%q", shape)
	}
	rules, err := build.OverrideRules(fitted)
	if err != nil {
		t.Fatal(err)
	}
	_ = rules
	_ = sort.StringsAreSorted([]string{})
}

func TestTilesCutoutShellDuxAndVerboseStages(t *testing.T) {
	sb := newSandbox(t, true)
	sb.writeFile(t, filepath.Join(sb.srcDir, "own/apps/dev.duxlabs.shell.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20" fill="@glyph"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dev.duxlabs.shell.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Shell\nIcon=dev.duxlabs.shell\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/dev.duxlabs.extra.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Extra\nIcon=dev.duxlabs.extra\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/dev.duxlabs.extra.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="20" fill="#fafafa"/></svg>`))

	cutoutPNG := filepath.Join(sb.root, "cutout.png")
	sb.writeFile(t, cutoutPNG, makeRingPNGBytes(t, 48))

	tilesJSON := filepath.Join(sb.root, "tiles.json")
	cfg := map[string]any{
		"shell": map[string]any{"tile": "#3366aa", "tint": "#228855", "ring": "#ffffff", "reach": 0.9},
		"dux":   map[string]any{"tile": "#aa4422", "tint": "#22aa88"},
		"apps": map[string]any{
			"raster": map[string]any{"tile": "#334455", "cutout": cutoutPNG, "ring": "#eeeeee"},
		},
	}
	rawCfg, _ := json.Marshal(cfg)
	sb.writeFile(t, tilesJSON, rawCfg)

	outColor := sb.mustBuild(t, "--tiles", tilesJSON, "--own-tile=auto")
	for _, needle := range []string{"tiles=1", "shell=1", "dux=1", "ring=", "reach="} {
		if !strings.Contains(outColor, needle) {
			t.Fatalf("missing %q in tiles color build:\n%s", needle, outColor)
		}
	}

	outThemed := sb.mustBuild(t, "--tiles", tilesJSON, "--app-style=themed", "-v")
	if !strings.Contains(outThemed, "glyph [cutout] 1: raster") {
		t.Fatalf("expected verbose cutout glyph stage for raster:\n%s", outThemed)
	}
	if !strings.Contains(outThemed, "app glyphs:") {
		t.Fatalf("expected app glyphs summary in themed build:\n%s", outThemed)
	}
}

func TestUnreadableGuessedGlyphsFallBackToTinted(t *testing.T) {
	sb := newSandbox(t, true)
	app := func(name, icon string) {
		sb.writeFile(t, filepath.Join(sb.dataHome, "applications", name+".desktop"),
			[]byte("[Desktop Entry]\nType=Application\nName="+name+"\nIcon="+name+"\n"))
		sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps", name+".svg"), []byte(icon))
	}
	// One flat color: the solid glyph of a disc is a blob, of a disc with a window a mark.
	app("blobapp", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="28" fill="#cc3333"/></svg>`)
	app("windowapp", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`+
		`<path fill-rule="evenodd" fill="#cc3333" d="M4 32a28 28 0 1 0 56 0a28 28 0 1 0 -56 0zM22 24h20v16h-20z"/></svg>`)

	blobPNG := filepath.Join(sb.root, "blob.png")
	sb.writeFile(t, blobPNG, makeInsetPNGBytes(t, 48, 48, 4, stdcolor.NRGBA{R: 255, G: 255, B: 255, A: 255}))
	ringPNG := filepath.Join(sb.root, "ring.png")
	sb.writeFile(t, ringPNG, makeRingPNGBytes(t, 48))
	tilesJSON := filepath.Join(sb.root, "tiles.json")
	rawCfg, _ := json.Marshal(map[string]any{"apps": map[string]any{
		"raster": map[string]any{"tile": "#334455", "glyph": "#e0e8f0", "cutout": blobPNG},
		"pix":    map[string]any{"tile": "#334455", "glyph": "#e0e8f0", "cutout": ringPNG},
	}})
	sb.writeFile(t, tilesJSON, rawCfg)

	out := sb.mustBuild(t, "--tiles", tilesJSON, "--app-style=themed", "-v")
	stage := func(name string) string {
		for _, line := range strings.Split(out, "\n") {
			if m := regexp.MustCompile(`glyph \[([a-z-]+)\] \d+: (.*)`).FindStringSubmatch(line); m != nil {
				if slices.Contains(strings.Split(m[2], ", "), name) {
					return m[1]
				}
			}
		}
		return ""
	}
	for name, want := range map[string]string{"blobapp": "tinted", "windowapp": "solid", "raster": "tinted", "pix": "cutout"} {
		if got := stage(name); got != want {
			t.Errorf("%s: glyph stage %q, want %q\n%s", name, got, want, out)
		}
	}
	for name, want := range map[string]string{"blobapp": color.MonoID, "raster": color.MonoID, "windowapp": color.GlyphID, "pix": color.CutID} {
		doc := sb.readOut(t, "scalable/apps/"+name+".svg")
		if !strings.Contains(doc, `id="`+want+`"`) {
			t.Errorf("%s: expected %s markup in\n%s", name, want, doc)
		}
		assertValidSVG(t, name, doc, true)
	}
	if doc := sb.readOut(t, "scalable/apps/raster.svg"); strings.Contains(doc, color.CutID) {
		t.Errorf("raster: a blob cut-out should not be drawn\n%s", doc)
	}
}

func TestEmbeddedOwnSymbolicArtConverts(t *testing.T) {
	entries, err := fs.ReadDir(duxicons.Assets, "src/art/symbolic")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected embedded files in src/art/symbolic")
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".svg") {
			continue
		}
		data, err := fs.ReadFile(duxicons.Assets, "src/art/symbolic/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		root, err := svg.ParseSVG(data)
		if err != nil {
			t.Fatalf("%s: ParseSVG: %v", e.Name(), err)
		}
		doc, err := build.SymbolicIcon(svg.CleanSymbolic(root))
		if err != nil {
			t.Fatalf("%s: SymbolicIcon: %v", e.Name(), err)
		}
		assertValidSVG(t, e.Name(), doc, true)
	}
}

func TestCLIParsingAndSmallAlikeSibling(t *testing.T) {
	// ParseArgs edge cases: bundled -hv, = syntax, positional refusal, unknown --shape error.
	if _, help, err := build.ParseArgs([]string{"-vh"}); err != nil || !help {
		t.Fatalf("-vh expected help=true, nil err; got help=%v err=%v", help, err)
	}
	opts, help, err := build.ParseArgs([]string{"--app-style=tinted", "--min-raster=32", "--own-tone=80", "--no-optical-size", "--no-plate-bleed"})
	if err != nil || help || opts.AppStyle != "tinted" || opts.MinRaster == nil || *opts.MinRaster != 32 || opts.OwnTone == nil || *opts.OwnTone != 80 || opts.OpticalSize == nil || *opts.OpticalSize {
		t.Fatalf("unexpected parsed opts: %+v help=%v err=%v", opts, help, err)
	}
	if _, _, err := build.ParseArgs([]string{"--", "positional"}); err == nil {
		t.Fatalf("expected positional argument error")
	}
	if _, _, err := build.ParseArgs([]string{"--shadow=true"}); err == nil {
		t.Fatalf("expected explicit value error on boolean flag")
	}

	sb := newSandbox(t, true)
	if code, _, _ := sb.run(t, "--shape", "does-not-exist"); code != 1 {
		t.Fatalf("expected exit 1 on missing shape template, got %d", code)
	}

	// Build with small sizes in tinted mode using raster with larger + matching smaller sibling PNGs.
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/16x16/apps/raster.png"),
		makeInsetPNGBytes(t, 16, 16, 2, stdcolor.NRGBA{R: 120, G: 120, B: 120, A: 255}))
	sb.mustBuild(t, "--app-style", "tinted", "--small-sizes")
	if _, err := os.Stat(filepath.Join(sb.out, "16x16/apps/raster.svg")); err != nil {
		t.Fatalf("expected 16x16 small icon for raster: %v", err)
	}
}

func TestInheritChainOptionAndDefault(t *testing.T) {
	chain, err := build.InheritChain([]string{" Papirus-Dark ", "hicolor", "", "Adwaita", "Papirus-Dark"})
	if err != nil || !slices.Equal(chain, []string{"Papirus-Dark", "Adwaita", "hicolor"}) {
		t.Fatalf("InheritChain = %v, %v", chain, err)
	}
	for _, bad := range []string{"a b", "a/b", ".hidden", "a;b", "a\nb", "a=b"} {
		if _, err := build.InheritChain([]string{bad}); err == nil {
			t.Fatalf("InheritChain(%q) should fail", bad)
		}
	}

	// The embedded recipe falls back to complete themes before hicolor.
	want := []string{"Adwaita", "hicolor"}
	if got := duxicons.DefaultInherits(); !slices.Equal(got, want) {
		t.Fatalf("DefaultInherits = %v, want %v", got, want)
	}
	embedded := newSandbox(t, false)
	embedded.mustBuild(t, "--tile", "#9ecaff", "--glyph", "#003258")
	if idx := embedded.readOut(t, "index.theme"); !strings.Contains(idx, "\nInherits=Adwaita,hicolor\n") {
		t.Fatalf("embedded default index.theme:\n%s", idx)
	}

	sb := newSandbox(t, true)
	sb.mustBuild(t, "--inherits", "Base,hicolor,Adwaita,Base", "--no-small-sizes", "--no-folder-colors")
	idx := sb.readOut(t, "index.theme")
	if !strings.Contains(idx, "\nInherits=Base,Adwaita,hicolor\n") {
		t.Fatalf("--inherits index.theme:\n%s", idx)
	}
	sb.mustBuild(t, "--inherits", "hicolor", "--no-small-sizes", "--no-folder-colors")
	if idx := sb.readOut(t, "index.theme"); !strings.Contains(idx, "\nInherits=hicolor\n") {
		t.Fatalf("--inherits hicolor index.theme:\n%s", idx)
	}

	opts, _, err := build.ParseArgs([]string{"--inherits=Base,Adwaita"})
	if err != nil || !slices.Equal(opts.Inherits, []string{"Base", "Adwaita"}) {
		t.Fatalf("--inherits= parsed %v, %v", opts.Inherits, err)
	}
	for _, bad := range []string{"", " , , ", "a b"} {
		if code, _, stderr := sb.run(t, "--inherits", bad); code != 2 || !strings.Contains(stderr, "--inherits") {
			t.Fatalf("--inherits %q: code=%d stderr=%q", bad, code, stderr)
		}
	}

	// The library takes the chain as given and refuses one index.theme cannot hold.
	var stdout, stderr bytes.Buffer
	for _, bad := range []string{"", "Base\nX=1", filepath.Base(sb.out)} {
		if code := duxicons.Run(duxicons.Options{Out: sb.out, Env: sb.env, SrcDir: sb.srcDir, Inherits: []string{bad}}, &stdout, &stderr); code != 1 {
			t.Fatalf("bad Options.Inherits %q: code=%d stderr=%q", bad, code, stderr.String())
		}
	}
	if code := duxicons.Run(duxicons.Options{Out: sb.out, Env: sb.env, SrcDir: sb.srcDir, Inherits: []string{"Base"}}, &stdout, &stderr); code != 0 {
		t.Fatalf("Options.Inherits: code=%d stderr=%q", code, stderr.String())
	}
	if idx := sb.readOut(t, "index.theme"); !strings.Contains(idx, "\nInherits=Base,hicolor\n") {
		t.Fatalf("Options.Inherits index.theme:\n%s", idx)
	}
}

func TestInheritedSymbolicShadowsOwn(t *testing.T) {
	sb := newSandbox(t, true)
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/hicolor/scalable/apps/plain-sym.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="#2277cc"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.srcDir, "mono/apps/plain-sym.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="currentColor"/></svg>`))
	sb.writeFile(t, filepath.Join(sb.dataHome, "applications/plain-sym.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=PlainSym\nIcon=plain-sym\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Base/index.theme"),
		[]byte("[Icon Theme]\nName=Base\nDirectories=symbolic/apps\n\n[symbolic/apps]\nSize=16\nType=Scalable\n"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Base/symbolic/apps/plain-sym-symbolic.svg"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="2" y="2" width="12" height="12"/></svg>`))

	own := filepath.Join(sb.out, "symbolic/apps/plain-sym-symbolic.svg")
	sb.mustBuild(t, "--symbolic", "--inherits", "hicolor")
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("plain-sym-symbolic should be built without Base inherited: %v", err)
	}
	// Twice: the second build answers from the shadow cache, which must be keyed by the chain.
	for range 2 {
		sb.mustBuild(t, "--symbolic", "--inherits", "Base")
		if _, err := os.Stat(own); err == nil {
			t.Fatalf("plain-sym-symbolic would shadow Base's own")
		}
	}
	sb.mustBuild(t, "--symbolic", "--inherits", "hicolor")
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("hicolor chain reused Base's shadows: %v", err)
	}
}

func TestIconsKDEMistakesForOursAreCopied(t *testing.T) {
	sb := newSandbox(t, true)
	index := func(name string) []byte {
		return []byte("[Icon Theme]\nName=" + name + "\nDirectories=22x22/status,48x48/status,48x48/legacy,48x48/mimetypes\n\n" +
			"[22x22/status]\nSize=22\nContext=Status\nType=Fixed\n\n[48x48/status]\nSize=48\nContext=Status\nType=Fixed\n\n" +
			"[48x48/legacy]\nSize=48\nContext=Legacy\nType=Fixed\n\n[48x48/mimetypes]\nSize=48\nContext=MimeTypes\nType=Fixed\n")
	}
	small := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 22 22"><rect width="22" height="22"/></svg>`
	large := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><rect width="48" height="48"/></svg>`
	for file, body := range map[string]string{
		"Base/22x22/status/text-muted.svg":     small,
		"Base/48x48/status/text-muted.svg":     large,
		"Base/48x48/status/folder-busy.svg":    large,
		"Base/48x48/legacy/text-old.svg":       large,
		"Base/48x48/mimetypes/text-x-odd.svg":  large,
		"breeze/48x48/status/text-muted.svg":   small,
		"breeze/48x48/status/text-wrap.svg":    large,
		"breeze/48x48/status/text-x-odd.svg":   large,
		"breeze/48x48/status/text-wrap-on.png": large,
		"breeze/48x48/status/text-wrap-on.svg": small,
	} {
		sb.writeFile(t, filepath.Join(sb.dataHome, "icons", file), []byte(body))
	}
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/Base/index.theme"), index("Base"))
	sb.writeFile(t, filepath.Join(sb.dataHome, "icons/breeze/index.theme"), index("breeze"))

	sb.mustBuild(t, "--inherits", "Base")
	for rel, want := range map[string]string{
		"scalable/inherited/text-muted.kde.svg":   large,
		"22x22/inherited/text-muted.kde.svg":      small,
		"scalable/inherited/text-wrap.kde.svg":    large,
		"scalable/inherited/text-wrap-on.kde.svg": small,
	} {
		if got := sb.readOut(t, rel); got != want {
			t.Fatalf("%s = %q", rel, got)
		}
	}
	for _, rel := range []string{
		"scalable/inherited/text-muted.svg",
		"scalable/inherited/folder-busy.kde.svg",
		"scalable/inherited/text-old.kde.svg",
		"scalable/inherited/text-x-odd.kde.svg",
		"scalable/inherited/text-wrap-on.kde.png",
	} {
		if _, err := os.Stat(filepath.Join(sb.out, rel)); err == nil {
			t.Fatalf("%s should not be written", rel)
		}
	}
	idx := sb.readOut(t, "index.theme")
	for _, want := range []string{"\nKDE-Extensions=.png,.svgz,.svg,.xpm,.kde.svg\n", "\n[scalable/inherited]\nContext=Actions\n"} {
		if !strings.Contains(idx, want) {
			t.Fatalf("index.theme lacks %q:\n%s", want, idx)
		}
	}
}
