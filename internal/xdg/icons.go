package xdg

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

// VendorExtensions lists supported vendor icon file extensions in priority order.
var VendorExtensions = []string{".svg", ".svgz", ".png", ".xpm"}

func isVendorExt(ext string) bool {
	return ext == ".svg" || ext == ".svgz" || ext == ".png" || ext == ".xpm"
}

type iconCandidate struct {
	isOtherContext int
	kind0          int
	kind1          int
	rootOrder      int
	sizeDir        string
	context        string
	path           string
}

// VendorIcons resolves desktop Icon= values against hicolor, pixmaps, loose icons, and listed vendor themes.
type VendorIcons struct {
	Dirs   *Dirs
	Themes []string

	mu        sync.Mutex
	themeDirs map[string][]string
	index     map[string][]iconCandidate
}

// NewVendorIcons constructs a VendorIcons resolver for dirs and fallback themes.
func NewVendorIcons(dirs *Dirs, themes []string) *VendorIcons {
	return &VendorIcons{
		Dirs:      dirs,
		Themes:    slices.Clone(themes),
		themeDirs: make(map[string][]string),
	}
}

var sizeDirPixelsRe = regexp.MustCompile(`^(\d+)x\d+(?:@(\d+)x?)?$`)

func (v *VendorIcons) hicolor() map[string][]iconCandidate {
	v.mu.Lock()
	if v.index != nil {
		idx := v.index
		v.mu.Unlock()
		return idx
	}
	v.mu.Unlock()

	index := make(map[string][]iconCandidate)
	for rootOrder, base := range v.Dirs.IconBases() {
		root := filepath.Join(base, "hicolor")
		sizeEntries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, sizeEntry := range sizeEntries {
			sizeName := sizeEntry.Name()
			if sizeName == "symbolic" || !isDirFollow(filepath.Join(root, sizeName)) {
				continue
			}
			pixels := parseSizeDirPixels(sizeName)
			scalable := strings.HasPrefix(sizeName, "scalable")
			sizePath := filepath.Join(root, sizeName)

			contextEntries, err := os.ReadDir(sizePath)
			if err != nil {
				continue
			}
			for _, ctxEntry := range contextEntries {
				ctxName := ctxEntry.Name()
				ctxPath := filepath.Join(sizePath, ctxName)
				if !isDirFollow(ctxPath) {
					continue
				}
				names, err := os.ReadDir(ctxPath)
				if err != nil {
					continue
				}
				isOther := 1
				if ctxName == "apps" {
					isOther = 0
				}
				for _, f := range names {
					fname := f.Name()
					ext := filepath.Ext(fname)
					stem := strings.TrimSuffix(fname, ext)
					lowerExt := strings.ToLower(ext)
					if !isVendorExt(lowerExt) {
						continue
					}
					var k0, k1 int
					switch {
					case lowerExt == ".svg" || lowerExt == ".svgz":
						if scalable {
							k0, k1 = 0, 0
						} else {
							k0, k1 = 1, -pixels
						}
					case lowerExt == ".xpm":
						k0, k1 = 4, -pixels
					case pixels >= raster.PreferredRasterSide:
						k0, k1 = 2, pixels
					default:
						k0, k1 = 3, -pixels
					}
					index[stem] = append(index[stem], iconCandidate{
						isOtherContext: isOther,
						kind0:          k0,
						kind1:          k1,
						rootOrder:      rootOrder,
						sizeDir:        sizeName,
						context:        ctxName,
						path:           filepath.Join(ctxPath, fname),
					})
				}
			}
		}
	}

	for _, candidates := range index {
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.isOtherContext != b.isOtherContext {
				return a.isOtherContext < b.isOtherContext
			}
			if a.kind0 != b.kind0 {
				return a.kind0 < b.kind0
			}
			if a.kind1 != b.kind1 {
				return a.kind1 < b.kind1
			}
			if a.rootOrder != b.rootOrder {
				return a.rootOrder < b.rootOrder
			}
			if a.sizeDir != b.sizeDir {
				return a.sizeDir < b.sizeDir
			}
			if a.context != b.context {
				return a.context < b.context
			}
			return a.path < b.path
		})
	}

	v.mu.Lock()
	if v.index == nil {
		v.index = index
	} else {
		index = v.index
	}
	v.mu.Unlock()
	return index
}

func parseSizeDirPixels(name string) int {
	m := sizeDirPixelsRe.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	size, err1 := strconv.ParseInt(m[1], 10, 64)
	if err1 != nil || size <= 0 || size > 100000 {
		return 0
	}
	scale := int64(1)
	if m[2] != "" {
		s, err2 := strconv.ParseInt(m[2], 10, 64)
		if err2 != nil || s <= 0 || s > 1000 {
			return 0
		}
		scale = s
	}
	return int(size * scale)
}

func (v *VendorIcons) directories(root string) []string {
	v.mu.Lock()
	if cached, ok := v.themeDirs[root]; ok {
		v.mu.Unlock()
		return cached
	}
	v.mu.Unlock()

	found := []string{}
	for _, dir := range themeDirs(root) {
		if !strings.Contains(strings.ToLower(dir.rel), "symbolic") {
			found = append(found, filepath.Join(root, dir.rel))
		}
	}

	v.mu.Lock()
	v.themeDirs[root] = found
	v.mu.Unlock()
	return found
}

type themeDir struct {
	rel     string
	context string
	size    int
	scale   int
	pixels  int
}

// themeDirs lists the sized directories root's index.theme declares, largest first.
func themeDirs(root string) []themeDir {
	rawBytes, err := raster.ReadSource(filepath.Join(root, "index.theme"))
	text := ""
	if err == nil {
		text = strings.ToValidUTF8(string(rawBytes), "\ufffd")
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	}

	sizes := make(map[string]map[string]string)
	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
		} else if section != "" {
			if k, val, ok := strings.Cut(line, "="); ok {
				sec := sizes[section]
				if sec == nil {
					sec = make(map[string]string)
					sizes[section] = sec
				}
				sec[strings.TrimSpace(k)] = strings.TrimSpace(val)
			}
		}
	}

	var ranked []themeDir
	for rel, keys := range sizes {
		sizeVal, hasSize := keys["Size"]
		parts := strings.Split(rel, "/")
		if !hasSize || strings.HasPrefix(rel, "/") || slices.Contains(parts, "..") {
			continue
		}
		szStr := keys["MaxSize"]
		if szStr == "" {
			szStr = sizeVal
		}
		sz, err1 := strconv.ParseInt(szStr, 10, 64)
		if err1 != nil || sz > 100000 {
			continue
		}
		scale := int64(1)
		if scStr := keys["Scale"]; scStr != "" {
			sc, err2 := strconv.ParseInt(scStr, 10, 64)
			if err2 != nil || sc > 1000 {
				continue
			}
			scale = sc
		}
		size, _ := strconv.Atoi(sizeVal)
		ranked = append(ranked, themeDir{rel: rel, context: keys["Context"], size: size, scale: int(scale), pixels: int(sz * scale)})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].pixels != ranked[j].pixels {
			return ranked[i].pixels > ranked[j].pixels
		}
		return ranked[i].rel < ranked[j].rel
	})
	return ranked
}

func (v *VendorIcons) themed(name string) (string, bool) {
	for _, theme := range v.Themes {
		for _, base := range v.Dirs.IconBases() {
			folders := v.directories(filepath.Join(base, theme))
			candidates := make([]string, 0, len(folders)*len(VendorExtensions))
			for _, folder := range folders {
				for _, ext := range VendorExtensions {
					candidates = append(candidates, filepath.Join(folder, name+ext))
				}
			}
			if found, ok := v.first(candidates, false); ok {
				return found, true
			}
		}
	}
	return "", false
}

// Scalable looks up a scalable .svg or .svgz icon across listed vendor themes for the first matching name.
func (v *VendorIcons) Scalable(names []string) (string, bool) {
	exts := []string{".svg", ".svgz"}
	for _, name := range names {
		for _, theme := range v.Themes {
			for _, base := range v.Dirs.IconBases() {
				folders := v.directories(filepath.Join(base, theme))
				candidates := make([]string, 0, len(folders)*len(exts))
				for _, folder := range folders {
					for _, ext := range exts {
						candidates = append(candidates, filepath.Join(folder, name+ext))
					}
				}
				if found, ok := v.first(candidates, false); ok {
					return found, true
				}
			}
		}
	}
	return "", false
}

// IsPublished reports whether path lies inside a directory tree published by dux-icons (marked with .dux-icons-build).
func IsPublished(path string) bool {
	real := RealPath(path)
	dir := filepath.Dir(real)
	for {
		if _, err := os.Stat(filepath.Join(dir, Marker)); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// IsPublished reports whether path belongs to a published dux-icons theme.
func (v *VendorIcons) IsPublished(path string) bool {
	return IsPublished(path)
}

func (v *VendorIcons) first(candidates []string, anywhere bool) (string, bool) {
	var roots []string
	if !anywhere {
		roots = v.Dirs.IconRoots()
	}
	for _, candidate := range candidates {
		if isRegularFollow(candidate) && (anywhere || v.Dirs.SourceAllowed(candidate, roots)) && !IsPublished(candidate) {
			return candidate, true
		}
	}
	return "", false
}

// Expand replaces a leading ~/ in icon with Dirs.Home.
func (v *VendorIcons) Expand(icon string) string {
	if strings.HasPrefix(icon, "~/") {
		return filepath.Join(v.Dirs.Home, icon[2:])
	}
	return icon
}

// Resolve locates the source icon file for icon, using Dirs.Lookups when cached and applicable.
func (v *VendorIcons) Resolve(icon string) (string, error) {
	lookups := v.Dirs.Lookups
	if lookups == nil || !slices.Equal(lookups.Themes, v.Themes) || strings.Contains(icon, "/") {
		return v.resolveUncached(icon)
	}
	known, exists := lookups.getResolved(icon)
	if exists {
		if known == nil {
			return "", color.NewSkip("not-found")
		}
		if *known != "" && isRegularFollow(*known) && v.Dirs.SourceAllowed(*known, v.Dirs.IconRoots()) {
			return *known, nil
		}
	}
	found, err := v.resolveUncached(icon)
	if err != nil {
		lookups.Found(icon, nil)
		return "", err
	}
	lookups.Found(icon, &found)
	return found, nil
}

func (v *VendorIcons) resolveUncached(icon string) (string, error) {
	if icon == "" || strings.Contains(icon, "\n") || strings.HasPrefix(icon, "image:") {
		return "", color.NewSkip("not-found")
	}
	icon = v.Expand(icon)
	if strings.HasPrefix(icon, "/") {
		found, ok := v.first([]string{icon}, true)
		if !ok {
			return "", color.NewSkip("not-found")
		}
		return found, nil
	}

	names := []string{icon}
	ext := filepath.Ext(icon)
	stem := strings.TrimSuffix(icon, ext)
	if isVendorExt(strings.ToLower(ext)) && stem != "" {
		names = append(names, stem)
	}

	for _, name := range names {
		if found, ok := v.inherited(name); ok {
			return found, nil
		}
	}
	for _, name := range names {
		if found, ok := v.themed(name); ok {
			return found, nil
		}
	}
	return "", color.NewSkip("not-found")
}

// inherited finds name in hicolor, pixmaps or loose icon files, where any theme's lookup ends.
func (v *VendorIcons) inherited(name string) (string, bool) {
	var candidates []string
	for _, cand := range v.hicolor()[name] {
		candidates = append(candidates, cand.path)
	}
	for _, base := range v.Dirs.Data {
		for _, e := range VendorExtensions {
			candidates = append(candidates, filepath.Join(base, "pixmaps", name+e))
		}
	}
	for _, base := range v.Dirs.IconBases() {
		for _, e := range VendorExtensions {
			candidates = append(candidates, filepath.Join(base, name+e))
		}
	}
	return v.first(candidates, false)
}

// Inherited reports whether name already has an icon in hicolor, pixmaps or loose icon files.
func (v *VendorIcons) Inherited(name string) bool {
	_, ok := v.inherited(name)
	return ok
}

// InheritedThemeIcons finds exact names in any context in the installed inheritance chain.
func InheritedThemeIcons(dirs *Dirs, inherits, names []string) map[string]bool {
	blocked := make(map[string]bool)
	if len(names) == 0 {
		return blocked
	}
	chain := ThemeChain(dirs, inherits)
	lookups := dirs.Lookups
	if lookups != nil && !lookups.covers(chain) {
		lookups = nil
	}
	prefix := "/inherited/" + strings.Join(chain, ",") + "/"
	pending := make(map[string]bool)
	for _, name := range names {
		if lookups != nil {
			if found, ok := lookups.getResolved(prefix + name); ok {
				blocked[name] = found != nil
				continue
			}
		}
		pending[name] = true
	}
	if len(pending) == 0 {
		return blocked
	}
	for _, base := range dirs.IconBases() {
		for _, theme := range chain {
			index := filepath.Join(base, theme, "index.theme")
			for _, folder := range ThemeDirectories(index) {
				for _, file := range listNames(folder) {
					ext := filepath.Ext(file)
					name := strings.TrimSuffix(file, ext)
					if !pending[name] || !isVendorExt(strings.ToLower(ext)) {
						continue
					}
					path := filepath.Join(folder, file)
					if !isRegularFollow(path) {
						continue
					}
					blocked[name] = true
					delete(pending, name)
					if lookups != nil {
						lookups.Found(prefix+name, &path)
					}
				}
			}
		}
	}
	if lookups != nil {
		for name := range pending {
			lookups.Found(prefix+name, nil)
		}
	}
	return blocked
}

// ThemeIcon is an installed icon in one format: its largest file, and the files drawn for the sizes asked for.
type ThemeIcon struct {
	Ext     string
	Largest []byte
	Sized   map[int][]byte
}

type themeFile struct {
	path  string
	size  int
	scale int
}

// ThemeIcons reads each icon name wanted accepts from the first of themes that draws it in a directory
// of one of contexts. A theme that only files the name under MimeTypes keeps it from the themes after it.
func ThemeIcons(dirs *Dirs, themes []string, sizes []int, contexts []string, wanted func(name string) bool) map[string]ThemeIcon {
	found := make(map[string]ThemeIcon)
	settled := make(map[string]bool)
	roots := dirs.IconRoots()
	for i, theme := range themes {
		if slices.Contains(themes[:i], theme) {
			continue
		}
		drawn := make(map[string][]themeFile)
		fileTypes := make(map[string]bool)
		for _, folder := range themeFolders(dirs, theme) {
			isFileTypes := folder.context == "MimeTypes"
			if !isFileTypes && !slices.Contains(contexts, folder.context) {
				continue
			}
			for _, file := range dirNames(folder.path) {
				name := strings.TrimSuffix(file, filepath.Ext(file))
				if extRank(file) == len(VendorExtensions) || settled[name] || !wanted(name) {
					continue
				}
				if isFileTypes {
					fileTypes[name] = true
					continue
				}
				drawn[name] = append(drawn[name], themeFile{path: filepath.Join(folder.path, file), size: folder.size, scale: folder.scale})
			}
		}
		for name, files := range drawn {
			if icon, ok := readThemeIcon(files, sizes, roots); ok {
				found[name] = icon
				settled[name] = true
			}
		}
		for name := range fileTypes {
			if _, isDrawn := drawn[name]; !isDrawn {
				settled[name] = true
			}
		}
	}
	return found
}

type themeFolder struct {
	path    string
	context string
	size    int
	scale   int
}

// themeFolders lists a theme's directories in every icon base, largest first, as its first index.theme
// declares them: toolkits read one index for all the bases.
func themeFolders(dirs *Dirs, theme string) []themeFolder {
	bases := dirs.IconBases()
	var declared []themeDir
	for _, base := range bases {
		if declared = themeDirs(filepath.Join(base, theme)); len(declared) > 0 {
			break
		}
	}
	folders := make([]themeFolder, 0, len(declared)*len(bases))
	for _, dir := range declared {
		for _, base := range bases {
			folders = append(folders, themeFolder{path: filepath.Join(base, theme, dir.rel), context: dir.context, size: dir.size, scale: dir.scale})
		}
	}
	return folders
}

// readThemeIcon reads files, listed largest first, in the best format any of them has.
func readThemeIcon(files []themeFile, sizes []int, roots []string) (ThemeIcon, bool) {
	sort.SliceStable(files, func(i, j int) bool {
		return extRank(files[i].path) < extRank(files[j].path)
	})
	icon := ThemeIcon{Sized: make(map[int][]byte)}
	for _, file := range files {
		ext := strings.ToLower(filepath.Ext(file.path))
		if icon.Ext != "" && ext != icon.Ext {
			break
		}
		_, filled := icon.Sized[file.size]
		sized := file.scale == 1 && slices.Contains(sizes, file.size) && !filled
		if icon.Ext != "" && !sized {
			continue
		}
		if !Within(file.path, roots) || IsPublished(file.path) {
			continue
		}
		data, err := raster.ReadSource(file.path)
		if err != nil {
			continue
		}
		if icon.Ext == "" {
			icon.Ext, icon.Largest = ext, data
		}
		if sized {
			icon.Sized[file.size] = data
		}
	}
	return icon, icon.Ext != ""
}

// dirNames lists dir unsorted and untyped, and never waits on a FIFO declared as a directory.
func dirNames(dir string) []string {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	return names
}

func extRank(file string) int {
	rank := slices.Index(VendorExtensions, strings.ToLower(filepath.Ext(file)))
	if rank < 0 {
		return len(VendorExtensions)
	}
	return rank
}

var (
	sectionHeaderRe = regexp.MustCompile(`(?m)^[ \t]*\[([^\]\r\n]*)\][ \t]*\r?$`)
	inheritsRe      = regexp.MustCompile(`(?m)^\s*Inherits\s*=(.*)$`)
)

// ThemeDirectories lists every directory declared as an INI section in an installed theme's index.theme.
func ThemeDirectories(indexPath string) []string {
	data, err := raster.ReadSource(indexPath)
	if err != nil {
		return nil
	}
	text := strings.ToValidUTF8(string(data), "\ufffd")
	root := filepath.Dir(indexPath)
	var found []string
	for _, m := range sectionHeaderRe.FindAllStringSubmatch(text, -1) {
		section := m[1]
		if section == "Icon Theme" || strings.HasPrefix(section, "/") || slices.Contains(strings.Split(section, "/"), "..") {
			continue
		}
		found = append(found, filepath.Join(root, section))
	}
	return found
}

// ThemeChain returns the installed theme inheritance chain starting from inherits with "hicolor" last.
func ThemeChain(dirs *Dirs, inherits []string) []string {
	var chain []string
	queue := make([]string, 0, len(inherits)+1)
	queue = append(queue, inherits...)
	queue = append(queue, "hicolor")

	for len(queue) > 0 {
		name := strings.TrimSpace(queue[0])
		queue = queue[1:]
		if name == "" || slices.Contains(chain, name) || strings.Contains(name, "/") || strings.HasPrefix(name, ".") {
			continue
		}
		chain = append(chain, name)
		for _, base := range dirs.IconBases() {
			data, err := raster.ReadSource(filepath.Join(base, name, "index.theme"))
			if err != nil {
				continue
			}
			text := strings.ToValidUTF8(string(data), "\ufffd")
			if m := inheritsRe.FindStringSubmatch(text); m != nil {
				queue = append(queue, strings.Split(m[1], ",")...)
			}
			break
		}
	}

	out := make([]string, 0, len(chain))
	for _, c := range chain {
		if c != "hicolor" {
			out = append(out, c)
		}
	}
	out = append(out, "hicolor")
	return out
}

// SymbolicShadows returns icon names whose <name>-symbolic would shadow an existing symbolic icon in inherits' chain.
func SymbolicShadows(dirs *Dirs, inherits []string) map[string]bool {
	if len(inherits) == 0 {
		inherits = []string{"hicolor"}
	}
	chain := ThemeChain(dirs, inherits)
	lookups := dirs.Lookups
	if lookups != nil && !lookups.covers(chain) {
		lookups = nil
	}
	if lookups != nil {
		if shadows, ok := lookups.getShadows(chain); ok {
			blocked := make(map[string]bool, len(shadows))
			for _, s := range shadows {
				blocked[s] = true
			}
			return blocked
		}
	}

	blocked := make(map[string]bool)
	roots := dirs.IconRoots()
	for _, base := range dirs.IconBases() {
		for _, theme := range chain {
			root := filepath.Join(base, theme)
			folderSet := make(map[string]bool)
			for _, size := range listNames(root) {
				sizePath := filepath.Join(root, size)
				for _, ctx := range listNames(sizePath) {
					folderSet[filepath.Join(sizePath, ctx)] = true
				}
			}
			for _, td := range ThemeDirectories(filepath.Join(root, "index.theme")) {
				folderSet[td] = true
			}
			var folders []string
			for f := range folderSet {
				if Within(f, roots) {
					folders = append(folders, f)
				}
			}
			slices.Sort(folders)
			for _, folder := range folders {
				for _, file := range listNames(folder) {
					ext := filepath.Ext(file)
					stem := strings.TrimSuffix(file, ext)
					stem = strings.TrimSuffix(stem, ".symbolic")
					if !strings.HasSuffix(stem, "-symbolic") || !isVendorExt(strings.ToLower(ext)) {
						continue
					}
					parts := strings.Split(strings.TrimSuffix(stem, "-symbolic"), "-")
					for end := 1; end <= len(parts); end++ {
						blocked[strings.Join(parts[:end], "-")] = true
					}
				}
			}
		}
	}

	if lookups != nil {
		lookups.setShadows(chain, sortedKeys(blocked))
	}
	return blocked
}

func isDirFollow(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isRegularFollow(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
