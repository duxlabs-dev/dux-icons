package xdg

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

var embeddedSrcCache sync.Map

func listNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

type pathState struct {
	Path  string `json:"p"`
	State string `json:"s"`
}

type dirListing struct {
	Path    string   `json:"p"`
	Present bool     `json:"present"`
	Names   []string `json:"n"`
}

type baseListing struct {
	Path  string   `json:"p"`
	Names []string `json:"n"`
}

type lookupInputsPayload struct {
	Version      int           `json:"version"`
	Runtime      string        `json:"runtime"`
	BinaryState  string        `json:"binary"`
	Themes       []string      `json:"themes"`
	SrcDir       string        `json:"srcDir"`
	SrcFiles     []pathState   `json:"srcFiles"`
	Desktops     []pathState   `json:"desktops"`
	Pixmaps      []pathState   `json:"pixmaps"`
	MIME         []pathState   `json:"mime"`
	BaseLoose    []baseListing `json:"baseLoose"`
	HicolorIndex []pathState   `json:"hicolorIndex"`
	HicolorExtra []pathState   `json:"hicolorExtra"`
	HicolorDirs  []dirListing  `json:"hicolorDirs"`
	HicolorCtxs  []pathState   `json:"hicolorCtxs"`
	ThemeIndex   []pathState   `json:"themeIndex"`
	ThemeDirs    []pathState   `json:"themeDirs"`
	RootIndex    []pathState   `json:"rootIndex"`
	RootAppDirs  []pathState   `json:"rootAppDirs"`
}

// LookupInputs returns canonical JSON describing every input a vendor lookup depends on.
func LookupInputs(dirs *Dirs, themes []string, assets fs.FS, srcDir string) []byte {
	exeState := "-"
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeState = FileState(exe)
	}
	payload := lookupInputsPayload{
		Version:     LookupsVersion,
		Runtime:     runtime.Version(),
		BinaryState: exeState,
		Themes:      slices.Clone(themes),
		SrcDir:      srcDir,
	}

	if srcDir != "" {
		tmpl := filepath.Join(filepath.Dir(srcDir), "index.theme.in")
		payload.SrcFiles = append(payload.SrcFiles, pathState{Path: tmpl, State: FileState(tmpl)})
		walkDiskSorted(srcDir, func(p string) {
			payload.SrcFiles = append(payload.SrcFiles, pathState{Path: p, State: FileState(p)})
		})
	} else if assets != nil {
		if efs, ok := assets.(embed.FS); ok {
			if cached, ok := embeddedSrcCache.Load(efs); ok {
				payload.SrcFiles = cached.([]pathState)
			} else {
				files := hashFSAssets(assets)
				embeddedSrcCache.Store(efs, files)
				payload.SrcFiles = files
			}
		} else {
			payload.SrcFiles = hashFSAssets(assets)
		}
	}

	for _, base := range dirs.Data {
		apps := filepath.Join(base, "applications")
		if isDirFollow(apps) {
			walkDesktopFiles(apps, "", func(rel, full string) {
				if strings.HasSuffix(rel, ".desktop") {
					payload.Desktops = append(payload.Desktops, pathState{Path: full, State: FileState(full)})
				}
			})
		}
		pix := filepath.Join(base, "pixmaps")
		payload.Pixmaps = append(payload.Pixmaps, pathState{Path: pix, State: FileState(pix)})
		for _, mf := range MIMEFiles {
			mp := filepath.Join(base, "mime", mf)
			payload.MIME = append(payload.MIME, pathState{Path: mp, State: FileState(mp)})
		}
	}

	for _, base := range dirs.IconBases() {
		loose := []string{}
		for _, n := range listNames(base) {
			if isVendorExt(strings.ToLower(filepath.Ext(n))) {
				loose = append(loose, n)
			}
		}
		payload.BaseLoose = append(payload.BaseLoose, baseListing{
			Path:  base,
			Names: loose,
		})

		root := filepath.Join(base, "hicolor")
		index := filepath.Join(root, "index.theme")
		payload.HicolorIndex = append(payload.HicolorIndex, pathState{Path: index, State: FileState(index)})
		rootSlashes := strings.Count(root, "/")
		for _, td := range ThemeDirectories(index) {
			if strings.Count(td, "/") > rootSlashes+2 {
				payload.HicolorExtra = append(payload.HicolorExtra, pathState{Path: td, State: FileState(td)})
			}
		}
		for _, size := range listNames(root) {
			sizeDir := filepath.Join(root, size)
			ctxs := listNames(sizeDir)
			payload.HicolorDirs = append(payload.HicolorDirs, dirListing{
				Path:    sizeDir,
				Present: ctxs != nil,
				Names:   ctxs,
			})
			for _, ctx := range ctxs {
				cp := filepath.Join(sizeDir, ctx)
				payload.HicolorCtxs = append(payload.HicolorCtxs, pathState{Path: cp, State: FileState(cp)})
			}
		}
		for _, theme := range themes {
			ti := filepath.Join(base, theme, "index.theme")
			payload.ThemeIndex = append(payload.ThemeIndex, pathState{Path: ti, State: FileState(ti)})
			for _, td := range ThemeDirectories(ti) {
				payload.ThemeDirs = append(payload.ThemeDirs, pathState{Path: td, State: FileState(td)})
			}
		}
	}

	for _, root := range ThemeRoots(dirs) {
		index := filepath.Join(root, "index.theme")
		payload.RootIndex = append(payload.RootIndex, pathState{Path: index, State: FileState(index)})
		for _, ad := range ThemeAppDirs(root) {
			payload.RootAppDirs = append(payload.RootAppDirs, pathState{Path: ad, State: FileState(ad)})
		}
	}

	encoded, _ := json.Marshal(payload)
	return encoded
}

func hashFSAssets(assets fs.FS) []pathState {
	hasSrcSub := false
	if _, err := fs.Stat(assets, "src"); err == nil {
		hasSrcSub = true
	}
	var out []pathState
	_ = fs.WalkDir(assets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if hasSrcSub && p != "index.theme.in" && !strings.HasPrefix(p, "src/") {
			return nil
		}
		data, rerr := fs.ReadFile(assets, p)
		if rerr != nil {
			out = append(out, pathState{Path: p, State: "-"})
			return nil
		}
		sum := sha256.Sum256(data)
		out = append(out, pathState{Path: p, State: hex.EncodeToString(sum[:])})
		return nil
	})
	return out
}

func walkDiskSorted(dir string, fn func(path string)) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var subdirs []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			subdirs = append(subdirs, p)
			continue
		}
		fn(p)
	}
	for _, sub := range subdirs {
		walkDiskSorted(sub, fn)
	}
}

// LookupKey returns the SHA-256 hex digest of LookupInputs.
func LookupKey(dirs *Dirs, themes []string, assets fs.FS, srcDir string) string {
	sum := sha256.Sum256(LookupInputs(dirs, themes, assets, srcDir))
	return hex.EncodeToString(sum[:])
}

// Lookups caches resolved vendor icon and glyph lookups under $XDG_CACHE_HOME/dux-icons/lookups.json.
type Lookups struct {
	Path     string
	Key      string
	Themes   []string
	Resolved map[string]*string
	Glyphs   map[string]*string
	Shadows  []string
	// ShadowChain is the inherit chain Shadows was taken from.
	ShadowChain []string
	Dirty       bool

	mu         sync.Mutex
	shadowsSet bool
}

type lookupsDisk struct {
	Version  int                `json:"version"`
	Key      string             `json:"key"`
	Resolved map[string]*string `json:"resolved"`
	Glyphs   map[string]*string `json:"glyphs"`
	Shadows  []string           `json:"shadows"`
	Chain    []string           `json:"shadowChain"`
}

// LoadLookups loads cached lookups when valid and matching LookupKey, otherwise returns a clean dirty Lookups.
func LoadLookups(dirs *Dirs, themes []string, assets fs.FS, srcDir string) *Lookups {
	themesCopy := slices.Clone(themes)
	key := LookupKey(dirs, themesCopy, assets, srcDir)
	cachePath := filepath.Join(dirs.CacheHome, LookupsFile)

	raw, err := os.ReadFile(cachePath)
	if err == nil {
		var disk lookupsDisk
		if json.Unmarshal(raw, &disk) == nil &&
			disk.Version == LookupsVersion &&
			disk.Key == key &&
			disk.Resolved != nil &&
			disk.Glyphs != nil {
			return &Lookups{
				Path:        cachePath,
				Key:         key,
				Themes:      themesCopy,
				Resolved:    disk.Resolved,
				Glyphs:      disk.Glyphs,
				Shadows:     disk.Shadows,
				ShadowChain: disk.Chain,
				shadowsSet:  disk.Shadows != nil,
			}
		}
	}
	return &Lookups{
		Path:     cachePath,
		Key:      key,
		Themes:   themesCopy,
		Resolved: make(map[string]*string),
		Glyphs:   make(map[string]*string),
		Dirty:    true,
	}
}

func (l *Lookups) getResolved(icon string) (*string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.Resolved[icon]
	return v, ok
}

func (l *Lookups) getGlyph(key string) (*string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.Glyphs[key]
	return v, ok
}

// covers reports whether the key tracks every theme in chain, so cached shadows stay valid for it.
func (l *Lookups) covers(chain []string) bool {
	for _, theme := range chain {
		if theme != "hicolor" && !slices.Contains(l.Themes, theme) {
			return false
		}
	}
	return true
}

func (l *Lookups) getShadows(chain []string) ([]string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.shadowsSet || !slices.Equal(l.ShadowChain, chain) {
		return nil, false
	}
	return slices.Clone(l.Shadows), true
}

func (l *Lookups) setShadows(chain, shadows []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Shadows = slices.Clone(shadows)
	l.ShadowChain = slices.Clone(chain)
	l.shadowsSet = true
	l.Dirty = true
}

// Found records the resolved path (or nil when not found) for a vendor icon lookup.
func (l *Lookups) Found(icon string, path *string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, exists := l.Resolved[icon]
	if !exists || !equalStrPtr(cur, path) {
		l.Resolved[icon] = copyStrPtr(path)
		l.Dirty = true
	}
}

// FoundGlyph records the resolved path (or nil when not found) for a symbolic glyph lookup.
func (l *Lookups) FoundGlyph(key string, path *string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, exists := l.Glyphs[key]
	if !exists || !equalStrPtr(cur, path) {
		l.Glyphs[key] = copyStrPtr(path)
		l.Dirty = true
	}
}

func equalStrPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func copyStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	s := *p
	return &s
}

// Save atomically writes lookups.json when Dirty; errors are ignored on a best-effort basis.
func (l *Lookups) Save() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.Dirty {
		return
	}
	disk := lookupsDisk{
		Version:  LookupsVersion,
		Key:      l.Key,
		Resolved: l.Resolved,
		Glyphs:   l.Glyphs,
		Shadows:  l.Shadows,
		Chain:    l.ShadowChain,
	}
	if !l.shadowsSet {
		disk.Shadows = nil
		disk.Chain = nil
	}
	data, err := json.Marshal(disk)
	if err != nil {
		return
	}
	data = append(data, '\n')

	if WriteCacheFile(l.Path, data) == nil {
		l.Dirty = false
	}
}

// WriteCacheFile atomically publishes cache data, creating its parent directory if needed.
func WriteCacheFile(path string, data []byte) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(parent, ".cache-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// LoadRecipe reads recipe.json from srcDir (when non-empty) or assets.
func LoadRecipe(assets fs.FS, srcDir string) (map[string]any, fs.FS, error) {
	var raw []byte
	var err error
	var srcFS fs.FS
	var origin string

	if srcDir != "" {
		origin = filepath.Join(srcDir, "recipe.json")
		raw, err = os.ReadFile(origin)
		srcFS = os.DirFS(srcDir)
	} else {
		if assets == nil {
			return nil, nil, color.NewBuildError("missing file: recipe.json")
		}
		if _, serr := fs.Stat(assets, "src/recipe.json"); serr == nil {
			origin = "src/recipe.json"
			raw, err = fs.ReadFile(assets, origin)
			sub, subErr := fs.Sub(assets, "src")
			if subErr != nil {
				return nil, nil, color.NewBuildError("cannot read %s: %v", origin, subErr)
			}
			srcFS = sub
		} else {
			origin = "recipe.json"
			raw, err = fs.ReadFile(assets, origin)
			srcFS = assets
		}
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, color.NewBuildError("missing file: %s", origin)
		}
		return nil, nil, color.NewBuildError("cannot read %s: %v", origin, err)
	}
	var recipe map[string]any
	if err := json.Unmarshal(raw, &recipe); err != nil || recipe == nil {
		return nil, nil, color.NewBuildError("%s is not a JSON object", origin)
	}
	return recipe, srcFS, nil
}

func recipeThemes(recipe map[string]any) []string {
	raw, ok := recipe["vendorThemes"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		out = append(out, fmt.Sprint(v))
	}
	return out
}

// Fingerprint returns a 64-char hex SHA-256 digest covering lookup inputs and resolved vendor/symbolic icon states.
func Fingerprint(dirs *Dirs, assets fs.FS, srcDir string) (string, error) {
	recipe, srcFS, err := LoadRecipe(assets, srcDir)
	if err != nil {
		return "", err
	}
	themes := recipeThemes(recipe)
	dirs.Lookups = LoadLookups(dirs, themes, assets, srcDir)
	icons := NewVendorIcons(dirs, dirs.Lookups.Themes)
	glyphs := NewGlyphs(srcFS, dirs)

	apps := VendorApps(dirs, icons, nil, false)
	appNames := make([]string, 0, len(apps))
	for name := range apps {
		appNames = append(appNames, name)
	}
	sort.Strings(appNames)

	type fpSource struct {
		Name  string `json:"n"`
		Kind  string `json:"k"`
		Path  string `json:"p"`
		State string `json:"s"`
	}
	var sources []fpSource

	for _, name := range appNames {
		record := apps[name]
		sortedIcons := slices.Clone(record.Icons)
		slices.Sort(sortedIcons)
		for _, icon := range sortedIcons {
			resolved, rerr := icons.Resolve(icon)
			p := resolved
			if rerr != nil {
				if IsIconPath(icon) {
					p = icons.Expand(icon)
				} else {
					p = ""
				}
			}
			st := "-"
			if p != "" {
				st = FileState(p)
			}
			sources = append(sources, fpSource{Name: name, Kind: icon, Path: p, State: st})
		}

		names := GlyphNames(name, record)
		if sym, ok := glyphs.Symbolic(names); ok {
			sources = append(sources, fpSource{Name: name, Kind: "symbolic", Path: sym, State: FileState(sym)})
		}
		if tsym, ok := glyphs.ThemeSymbolic(names); ok {
			sources = append(sources, fpSource{Name: name, Kind: "theme-symbolic", Path: tsym, State: FileState(tsym)})
		}
	}

	dirs.Lookups.Save()
	envelope := struct {
		Key     string     `json:"key"`
		Sources []fpSource `json:"sources"`
	}{
		Key:     dirs.Lookups.Key,
		Sources: sources,
	}
	encoded, _ := json.Marshal(envelope)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
