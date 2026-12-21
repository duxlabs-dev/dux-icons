package xdg

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

// Glyphs resolves monochrome/symbolic glyphs from src (embedded or disk) and installed themes.
type Glyphs struct {
	Src  fs.FS
	Dirs *Dirs

	mu          sync.Mutex
	curated     map[string]string
	curatedErr  error
	curatedDone bool
	symbolic    map[string]string
	themed      map[string]string
}

// NewGlyphs constructs a Glyphs resolver backed by src (rooted at src/) and dirs.
func NewGlyphs(src fs.FS, dirs *Dirs) *Glyphs {
	return &Glyphs{
		Src:  src,
		Dirs: dirs,
	}
}

// ReadSrc reads a file inside the src fs.FS (e.g., returned by Own or Curated).
func (g *Glyphs) ReadSrc(rel string) ([]byte, error) {
	if g.Src == nil {
		return nil, fs.ErrNotExist
	}
	return fs.ReadFile(g.Src, path.Clean(rel))
}

// Own returns the relative path inside Src for our own symbolic glyph (<name>-symbolic.svg), if present.
func (g *Glyphs) Own(name string) (string, bool) {
	if g.Src == nil {
		return "", false
	}
	rel := path.Join("art", "symbolic", name+SymbolicSuffix)
	info, err := fs.Stat(g.Src, rel)
	if err != nil || info.IsDir() {
		return "", false
	}
	return rel, true
}

func (g *Glyphs) curatedIndex() (map[string]string, error) {
	g.mu.Lock()
	if g.curatedDone {
		idx, err := g.curated, g.curatedErr
		g.mu.Unlock()
		return idx, err
	}
	g.mu.Unlock()

	index := make(map[string]string)
	if g.Src != nil {
		entries, err := fs.ReadDir(g.Src, "mono/apps")
		if err == nil {
			for _, e := range entries {
				if e.IsDir() || path.Ext(e.Name()) != ".svg" {
					continue
				}
				stem := strings.ToLower(strings.TrimSuffix(e.Name(), ".svg"))
				if _, exists := index[stem]; !exists {
					index[stem] = path.Join("mono", "apps", e.Name())
				}
			}
		}

		aliasesPath := "mono/aliases.json"
		raw, rerr := fs.ReadFile(g.Src, aliasesPath)
		if rerr == nil {
			if berr := loadCuratedAliases(raw, aliasesPath, index); berr != nil {
				g.mu.Lock()
				g.curatedErr = berr
				g.curatedDone = true
				g.mu.Unlock()
				return nil, berr
			}
		} else if !errors.Is(rerr, fs.ErrNotExist) {
			berr := color.NewBuildError("cannot read %s: %v", aliasesPath, rerr)
			g.mu.Lock()
			g.curatedErr = berr
			g.curatedDone = true
			g.mu.Unlock()
			return nil, berr
		}
	}

	g.mu.Lock()
	if !g.curatedDone {
		g.curated = index
		g.curatedDone = true
	}
	idx, err := g.curated, g.curatedErr
	g.mu.Unlock()
	return idx, err
}

func loadCuratedAliases(raw []byte, aliasesPath string, index map[string]string) error {
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return color.NewBuildError("cannot read %s: %v", aliasesPath, err)
	}
	appsRaw, ok := parsed["apps"].(map[string]any)
	if !ok {
		return color.NewBuildError(`%s must be {"apps": {"<glyph>": ["<icon name>", ...]}}`, aliasesPath)
	}
	stems := make([]string, 0, len(appsRaw))
	for k := range appsRaw {
		stems = append(stems, k)
	}
	slices.Sort(stems)
	for _, stem := range stems {
		target, okTarget := index[strings.ToLower(stem)]
		namesList, okList := appsRaw[stem].([]any)
		if !okTarget || !okList {
			return color.NewBuildError("%s: '%s' must name a file in mono/apps and list icon names", aliasesPath, stem)
		}
		for _, n := range namesList {
			s, okStr := n.(string)
			if !okStr {
				return color.NewBuildError("%s: '%s' must name a file in mono/apps and list icon names", aliasesPath, stem)
			}
			key := strings.ToLower(s)
			if _, exists := index[key]; !exists {
				index[key] = target
			}
		}
	}
	return nil
}

// Curated returns the relative path inside Src for the first matching curated glyph in mono/apps.
func (g *Glyphs) Curated(names []string) (string, error) {
	index, err := g.curatedIndex()
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if found, ok := index[strings.ToLower(name)]; ok {
			return found, nil
		}
	}
	return "", nil
}

func symbolicDirIndex(folders []string) map[string]string {
	index := make(map[string]string)
	for _, folder := range folders {
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, SymbolicSuffix) && len(name) > len(SymbolicSuffix) {
				key := strings.ToLower(strings.TrimSuffix(name, SymbolicSuffix))
				if _, exists := index[key]; !exists {
					index[key] = filepath.Join(folder, name)
				}
			}
		}
	}
	return index
}

func (g *Glyphs) symbolicIndex() map[string]string {
	g.mu.Lock()
	if g.symbolic != nil {
		idx := g.symbolic
		g.mu.Unlock()
		return idx
	}
	g.mu.Unlock()

	var folders []string
	for _, base := range g.Dirs.IconBases() {
		folders = append(folders,
			filepath.Join(base, "hicolor", "symbolic", "apps"),
			filepath.Join(base, "hicolor", "scalable", "apps"),
		)
	}
	idx := symbolicDirIndex(folders)

	g.mu.Lock()
	if g.symbolic == nil {
		g.symbolic = idx
	} else {
		idx = g.symbolic
	}
	g.mu.Unlock()
	return idx
}

func (g *Glyphs) themeIndex() map[string]string {
	g.mu.Lock()
	if g.themed != nil {
		idx := g.themed
		g.mu.Unlock()
		return idx
	}
	g.mu.Unlock()

	var folders []string
	for _, root := range ThemeRoots(g.Dirs) {
		folders = append(folders, ThemeAppDirs(root)...)
	}
	idx := symbolicDirIndex(folders)

	g.mu.Lock()
	if g.themed == nil {
		g.themed = idx
	} else {
		idx = g.themed
	}
	g.mu.Unlock()
	return idx
}

// ThemeAppDirs returns an installed theme's application directories ordered: symbolic first, scalable next, then largest pixels.
func ThemeAppDirs(root string) []string {
	raw, err := raster.ReadSource(filepath.Join(root, "index.theme"))
	if err != nil {
		return nil
	}
	text := strings.ToValidUTF8(string(raw), "\ufffd")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	sections := make(map[string]map[string]string)
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
		} else if section != "" {
			if k, v, ok := strings.Cut(line, "="); ok {
				sec := sections[section]
				if sec == nil {
					sec = make(map[string]string)
					sections[section] = sec
				}
				key := strings.TrimSpace(k)
				if _, exists := sec[key]; !exists {
					sec[key] = strings.TrimSpace(v)
				}
			}
		}
	}

	head := sections["Icon Theme"]
	seenDirs := make(map[string]bool)
	var listed []string
	for _, listKey := range []string{"Directories", "ScaledDirectories"} {
		for _, item := range strings.Split(head[listKey], ",") {
			d := strings.TrimSpace(item)
			if d != "" && !seenDirs[d] {
				seenDirs[d] = true
				listed = append(listed, d)
			}
		}
	}

	type appDirEntry struct {
		notSymbolic bool
		notScalable bool
		negPixels   int
		rel         string
	}
	var ranked []appDirEntry
	for _, rel := range listed {
		parts := strings.Split(rel, "/")
		if strings.HasPrefix(rel, "/") || slices.Contains(parts, "..") {
			continue
		}
		keys := sections[rel]
		if keys["Context"] != "Applications" && !slices.Contains(parts, "apps") {
			continue
		}
		pixels := 0
		if szStr := keys["Size"]; szStr != "" {
			if sz, err1 := strconv.ParseInt(szStr, 10, 64); err1 == nil && sz >= 0 && sz <= 100000 {
				scale := int64(1)
				if scStr := keys["Scale"]; scStr != "" {
					if sc, err2 := strconv.ParseInt(scStr, 10, 64); err2 == nil && sc >= 0 && sc <= 1000 {
						scale = sc
					} else {
						scale = 0
					}
				}
				pixels = int(sz * scale)
			}
		}
		symbolic := strings.Contains(strings.ToLower(rel), "symbolic")
		ranked = append(ranked, appDirEntry{
			notSymbolic: !symbolic,
			notScalable: keys["Type"] != "Scalable",
			negPixels:   -pixels,
			rel:         rel,
		})
	}

	sort.Slice(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if a.notSymbolic != b.notSymbolic {
			return !a.notSymbolic
		}
		if a.notScalable != b.notScalable {
			return !a.notScalable
		}
		if a.negPixels != b.negPixels {
			return a.negPixels < b.negPixels
		}
		return a.rel < b.rel
	})

	out := make([]string, len(ranked))
	for i, r := range ranked {
		out[i] = filepath.Join(root, r.rel)
	}
	return out
}

// ThemeRoots returns installed icon themes (excluding hicolor, own themes, and published builds), sorted by theme name.
func ThemeRoots(dirs *Dirs) []string {
	roots := make(map[string][]string)
	for _, base := range dirs.IconBases() {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if name == "hicolor" || isOwnThemeName(name) {
				continue
			}
			root := filepath.Join(base, name)
			if !isRegularFollow(filepath.Join(root, "index.theme")) {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, Marker)); err == nil {
				continue
			}
			roots[name] = append(roots[name], root)
		}
	}

	names := make([]string, 0, len(roots))
	for n := range roots {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		li, lj := strings.ToLower(names[i]), strings.ToLower(names[j])
		if li != lj {
			return li < lj
		}
		return names[i] < names[j]
	})

	var out []string
	for _, n := range names {
		out = append(out, roots[n]...)
	}
	return out
}

func isOwnThemeName(name string) bool {
	for _, glob := range OwnThemeGlobs {
		if ok, err := path.Match(glob, name); err == nil && ok {
			return true
		}
	}
	return false
}

func (g *Glyphs) firstMatch(index map[string]string, names []string) (string, bool) {
	roots := g.Dirs.IconRoots()
	for _, name := range names {
		p, ok := index[strings.ToLower(name)]
		if ok && isRegularFollow(p) && g.Dirs.SourceAllowed(p, roots) && !IsPublished(p) {
			return p, true
		}
	}
	return "", false
}

func (g *Glyphs) lookup(kind string, names []string, buildIdx func() map[string]string) (string, bool) {
	lookups := g.Dirs.Lookups
	if lookups == nil {
		return g.firstMatch(buildIdx(), names)
	}
	key := strings.Join(append([]string{kind}, names...), "\n")
	known, exists := lookups.getGlyph(key)
	if exists {
		if known == nil {
			return "", false
		}
		if *known != "" && isRegularFollow(*known) && g.Dirs.SourceAllowed(*known, g.Dirs.IconRoots()) {
			return *known, true
		}
	}
	found, ok := g.firstMatch(buildIdx(), names)
	if !ok {
		lookups.FoundGlyph(key, nil)
		return "", false
	}
	lookups.FoundGlyph(key, &found)
	return found, true
}

// Symbolic returns the app's own symbolic icon path in hicolor, if any.
func (g *Glyphs) Symbolic(names []string) (string, bool) {
	return g.lookup("symbolic", names, g.symbolicIndex)
}

// ThemeSymbolic returns a symbolic icon path for the app from an installed third-party theme, if any.
func (g *Glyphs) ThemeSymbolic(names []string) (string, bool) {
	return g.lookup("theme-symbolic", names, g.themeIndex)
}
