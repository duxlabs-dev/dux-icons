// Package xdg implements XDG base directory resolution, .desktop discovery, icon/glyph lookup, MIME mapping, and fingerprint caching.
package xdg

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	Marker         = ".dux-icons-build"
	LookupsVersion = 7
	LookupsFile    = "dux-icons/lookups.json"
	SymbolicSuffix = "-symbolic.svg"
)

var (
	OwnThemeGlobs = []string{"dux-icons*", "*-dms-*"}
	MIMEFiles     = []string{"generic-icons", "types", "aliases"}
)

// Dirs resolves XDG base directories and icon search paths from an environment map.
type Dirs struct {
	Home      string
	DataHome  string
	CacheHome string
	Data      []string

	Lookups *Lookups
	Entries []DesktopEntry

	mu         sync.Mutex
	entriesSet bool
	roots      []string
	rootsSet   bool
}

// NewDirs constructs Dirs strictly from env, matching the XDG Base Directory specification and Flatpak defaults.
func NewDirs(env map[string]string) *Dirs {
	home := env["HOME"]
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			home = h
		} else {
			home = "/"
		}
	}
	home = filepath.Clean(home)

	dataHome := absPath(env["XDG_DATA_HOME"])
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	cacheHome := absPath(env["XDG_CACHE_HOME"])
	if cacheHome == "" {
		cacheHome = filepath.Join(home, ".cache")
	}

	var raw []string
	for _, p := range strings.Split(env["XDG_DATA_DIRS"], ":") {
		if strings.HasPrefix(p, "/") {
			raw = append(raw, filepath.Clean(p))
		}
	}
	if len(raw) == 0 {
		raw = []string{
			"/usr/local/share",
			"/usr/share",
			filepath.Join(dataHome, "flatpak", "exports", "share"),
			"/var/lib/flatpak/exports/share",
		}
	}

	seen := make(map[string]bool, 1+len(raw))
	data := make([]string, 0, 1+len(raw))
	for _, p := range append([]string{dataHome}, raw...) {
		if !seen[p] {
			seen[p] = true
			data = append(data, p)
		}
	}

	return &Dirs{
		Home:      home,
		DataHome:  dataHome,
		CacheHome: cacheHome,
		Data:      data,
	}
}

// NewDirsFromEnv builds Dirs from the current process environment.
func NewDirsFromEnv() *Dirs {
	environ := os.Environ()
	env := make(map[string]string, len(environ))
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return NewDirs(env)
}

func absPath(v string) string {
	if strings.HasPrefix(v, "/") {
		return filepath.Clean(v)
	}
	return ""
}

// IconBases returns the ordered icon theme search bases: data_home/icons, ~/.icons, then system data/icons.
func (d *Dirs) IconBases() []string {
	bases := make([]string, 0, len(d.Data)+1)
	bases = append(bases, filepath.Join(d.Data[0], "icons"))
	bases = append(bases, filepath.Join(d.Home, ".icons"))
	for _, p := range d.Data[1:] {
		bases = append(bases, filepath.Join(p, "icons"))
	}
	return bases
}

// IconRoots returns the realpaths inside which icon-by-name lookups are allowed to resolve.
func (d *Dirs) IconRoots() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rootsSet {
		return d.roots
	}

	var raw []string
	bases := make([]string, 0, len(d.Data)+1)
	bases = append(bases, d.Data...)
	bases = append(bases, filepath.Join(d.Home, ".icons"))
	for _, base := range bases {
		raw = append(raw, RealPath(base))
		if isFlatpakExportShare(base) {
			raw = append(raw, RealPath(filepath.Dir(filepath.Dir(base))))
		}
	}
	raw = append(raw, "/nix/store", "/gnu/store")

	seen := make(map[string]bool, len(raw))
	roots := make([]string, 0, len(raw))
	for _, r := range raw {
		if !seen[r] {
			seen[r] = true
			roots = append(roots, r)
		}
	}
	d.roots = roots
	d.rootsSet = true
	return d.roots
}

func isFlatpakExportShare(p string) bool {
	cleaned := filepath.Clean(p)
	parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	n := len(parts)
	return n >= 3 && parts[n-3] == "flatpak" && parts[n-2] == "exports" && parts[n-1] == "share"
}

// RealPath resolves symlinks in path while tolerating nonexistent trailing components.
func RealPath(path string) string {
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}

	parts := splitComponents(path)
	cur := "/"
	links := 0
	for i := 0; i < len(parts); {
		part := parts[i]
		if part == "" || part == "." {
			i++
			continue
		}
		if part == ".." {
			cur = filepath.Dir(cur)
			i++
			continue
		}
		next := filepath.Join(cur, part)
		fi, err := os.Lstat(next)
		if err != nil {
			rest := append([]string{cur, part}, parts[i+1:]...)
			return filepath.Join(rest...)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			links++
			if links > 40 {
				rest := append([]string{cur, part}, parts[i+1:]...)
				return filepath.Join(rest...)
			}
			target, rerr := os.Readlink(next)
			if rerr != nil {
				rest := append([]string{cur, part}, parts[i+1:]...)
				return filepath.Join(rest...)
			}
			rem := parts[i+1:]
			tparts := splitComponents(target)
			if filepath.IsAbs(target) {
				cur = "/"
			}
			parts = make([]string, 0, len(tparts)+len(rem))
			parts = append(parts, tparts...)
			parts = append(parts, rem...)
			i = 0
			continue
		}
		cur = next
		i++
	}
	return cur
}

func splitComponents(p string) []string {
	var out []string
	for _, part := range strings.Split(p, "/") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// SourceAllowed reports whether path may be read as icon art: inside an icon root, or a public system
// file outside home, where packages often link their hicolor icons.
func (d *Dirs) SourceAllowed(path string, roots []string) bool {
	if Within(path, roots) {
		return true
	}
	return systemFile(path) && !Within(path, []string{RealPath(d.Home)})
}

// Within reports whether path, after symlink resolution, lies inside one of roots.
func Within(path string, roots []string) bool {
	real := RealPath(path)
	for _, root := range roots {
		trimmed := strings.TrimRight(root, "/")
		if trimmed == "" {
			if strings.HasPrefix(real, "/") {
				return true
			}
			continue
		}
		if real == trimmed || strings.HasPrefix(real, trimmed+"/") {
			return true
		}
	}
	return false
}
