package xdg

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

// DesktopEntry holds a freedesktop desktop file ID (without .desktop) and its [Desktop Entry] keys.
type DesktopEntry struct {
	ID   string
	Keys map[string]string
}

// AppRecord aggregates desktop entry references to one vendor application icon.
type AppRecord struct {
	Icons   []string
	Aliases []string
	Labels  map[string]string
	// Windows are unambiguous window app IDs (StartupWMClass, Exec program) to alias the icon under.
	Windows []string
}

// Report accumulates discovery and build counters.
type Report struct {
	Counts map[string]int
}

// Add increments counter key by amount.
func (r *Report) Add(key string, amount int) {
	if r == nil {
		return
	}
	if r.Counts == nil {
		r.Counts = make(map[string]int)
	}
	r.Counts[key] += amount
}

// ReadDesktopEntry reads and parses the [Desktop Entry] section of path via bounded ReadSource.
func ReadDesktopEntry(path string) (map[string]string, bool) {
	data, err := raster.ReadSource(path)
	if err != nil {
		return nil, false
	}
	text := strings.ToValidUTF8(string(data), "\ufffd")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	entry := make(map[string]string)
	inGroup := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inGroup = line == "[Desktop Entry]"
			continue
		}
		if !inGroup {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		if _, exists := entry[k]; !exists {
			entry[k] = strings.TrimSpace(val)
		}
	}
	return entry, true
}

// DesktopEntries collects all .desktop entries under dirs.Data/applications, first data dir winning per ID.
func DesktopEntries(dirs *Dirs) []DesktopEntry {
	dirs.mu.Lock()
	if dirs.entriesSet {
		entries := dirs.Entries
		dirs.mu.Unlock()
		return entries
	}
	dirs.mu.Unlock()

	seen := make(map[string]map[string]string)
	for _, base := range dirs.Data {
		apps := filepath.Join(base, "applications")
		info, err := os.Stat(apps)
		if err != nil || !info.IsDir() {
			continue
		}
		walkDesktopFiles(apps, "", func(rel, full string) {
			if !strings.HasSuffix(rel, ".desktop") {
				return
			}
			entryID := strings.TrimSuffix(strings.ReplaceAll(rel, "/", "-"), ".desktop")
			if _, exists := seen[entryID]; exists {
				return
			}
			if entry, ok := ReadDesktopEntry(full); ok {
				seen[entryID] = entry
			}
		})
	}

	entries := make([]DesktopEntry, 0, len(seen))
	for id, keys := range seen {
		entries = append(entries, DesktopEntry{ID: id, Keys: keys})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ID < entries[j].ID
	})

	dirs.mu.Lock()
	dirs.Entries = entries
	dirs.entriesSet = true
	dirs.mu.Unlock()
	return entries
}

// walkDesktopFiles walks dir recursively in sorted order (follows symlinked root, skips symlinked subdirs).
func walkDesktopFiles(dir, relPrefix string, fn func(rel, full string)) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var subdirs []string
	for _, item := range items {
		name := item.Name()
		if item.IsDir() {
			subdirs = append(subdirs, name)
			continue
		}
		rel := name
		if relPrefix != "" {
			rel = relPrefix + "/" + name
		}
		fn(rel, filepath.Join(dir, name))
	}
	for _, sub := range subdirs {
		nextRel := sub
		if relPrefix != "" {
			nextRel = relPrefix + "/" + sub
		}
		walkDesktopFiles(filepath.Join(dir, sub), nextRel, fn)
	}
}

// IsIconPath reports whether icon is an absolute or ~/ home-relative path rather than a theme icon name.
func IsIconPath(icon string) bool {
	return strings.HasPrefix(icon, "/") || strings.HasPrefix(icon, "~/")
}

// VendorApps extracts the requested vendor application icons and metadata from DesktopEntries.
func VendorApps(dirs *Dirs, icons *VendorIcons, report *Report, iconless bool) map[string]*AppRecord {
	type appItem struct {
		name, icon, entryID, label string
		windows                    []string
		shown                      bool
	}
	type missingItem struct {
		entryID, label string
		windows        []string
		shown          bool
	}

	var entries []appItem
	var missing []missingItem

	for _, de := range DesktopEntries(dirs) {
		report.Add("entries", 1)
		if t, ok := de.Keys["Type"]; ok && t != "Application" {
			report.Add("entries-not-app", 1)
			continue
		}
		if strings.EqualFold(de.Keys["Hidden"], "true") {
			report.Add("entries-hidden", 1)
			continue
		}
		icon := de.Keys["Icon"]
		if icon == "" {
			report.Add("entries-no-icon", 1)
			missing = append(missing, missingItem{entryID: de.ID, label: de.Keys["Name"], windows: WindowNames(de.Keys), shown: shown(de.Keys)})
			continue
		}
		report.Add("entries-visible", 1)
		name := icon
		if IsIconPath(icon) {
			name = filepath.Base(icon)
		}
		ext := filepath.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		if isVendorExt(strings.ToLower(ext)) && stem != "" {
			name = stem
		}
		entries = append(entries, appItem{
			name: name, icon: icon, entryID: de.ID, label: de.Keys["Name"],
			windows: WindowNames(de.Keys), shown: shown(de.Keys),
		})
	}

	files := make(map[string]map[string]bool)
	for _, it := range entries {
		if IsIconPath(it.icon) {
			set := files[it.name]
			if set == nil {
				set = make(map[string]bool)
				files[it.name] = set
			}
			expanded := it.icon
			if icons != nil {
				expanded = icons.Expand(it.icon)
			} else if strings.HasPrefix(it.icon, "~/") {
				expanded = filepath.Join(dirs.Home, it.icon[2:])
			}
			set[RealPath(expanded)] = true
		}
	}

	type recordSets struct {
		icons   map[string]bool
		aliases map[string]bool
		labels  map[string]string
	}
	builders := make(map[string]*recordSets)
	// claims maps a window name to every icon name an entry would give it; a NoDisplay
	// entry (a helper or daemon) can make a name ambiguous but never claims one alone.
	claims := make(map[string]map[string]bool)
	offered := make(map[string]bool)
	claim := func(window, target string, shown bool) {
		set := claims[window]
		if set == nil {
			set = make(map[string]bool)
			claims[window] = set
		}
		set[target] = true
		offered[window] = offered[window] || shown
	}
	for _, it := range entries {
		name := it.name
		if IsIconPath(it.icon) && len(files[name]) > 1 {
			name = it.entryID
		}
		rec := builders[name]
		if rec == nil {
			rec = &recordSets{
				icons:   make(map[string]bool),
				aliases: make(map[string]bool),
				labels:  make(map[string]string),
			}
			builders[name] = rec
		}
		rec.icons[it.icon] = true
		rec.labels[it.entryID] = it.label
		if it.entryID != name {
			rec.aliases[it.entryID] = true
		}
		for _, w := range it.windows {
			claim(w, name, it.shown)
		}
	}
	for _, m := range missing {
		for _, w := range m.windows {
			claim(w, m.entryID, m.shown)
		}
	}

	// A window name is kept only when one icon claims it and no app or entry already owns it.
	owned := make(map[string]bool, len(builders)+len(entries)+len(missing))
	for name := range builders {
		owned[name] = true
	}
	for _, it := range entries {
		owned[it.entryID] = true
	}
	for _, m := range missing {
		owned[m.entryID] = true
	}
	windows := make(map[string][]string)
	for w, targets := range claims {
		if len(targets) != 1 || owned[w] || !offered[w] {
			continue
		}
		for target := range targets {
			windows[target] = append(windows[target], w)
		}
	}
	for _, list := range windows {
		slices.Sort(list)
	}

	wanted := make(map[string]*AppRecord, len(builders))
	for name, b := range builders {
		wanted[name] = &AppRecord{
			Icons:   sortedKeys(b.icons),
			Aliases: sortedKeys(b.aliases),
			Labels:  b.labels,
			Windows: windows[name],
		}
	}

	if iconless {
		taken := make(map[string]bool, len(wanted))
		for name, rec := range wanted {
			taken[name] = true
			for _, alias := range rec.Aliases {
				taken[alias] = true
			}
		}
		for _, m := range missing {
			if !taken[m.entryID] {
				wanted[m.entryID] = &AppRecord{
					Labels:  map[string]string{m.entryID: m.label},
					Windows: windows[m.entryID],
				}
			}
		}
	}
	return wanted
}

// shown reports whether an entry appears in menus (not NoDisplay).
func shown(keys map[string]string) bool {
	return !strings.EqualFold(keys["NoDisplay"], "true")
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

var vendorIconAliases = map[string][]string{
	"jamesdsp": {"me.timschneeberger.jdsp4linux"},
}

// GlyphNames returns the ordered candidate names for an app's glyph: icon name, Icon= basenames, then entry aliases.
func GlyphNames(name string, record *AppRecord) []string {
	names := make([]string, 0, 1+len(record.Icons)+len(record.Aliases))
	names = append(names, name)
	icons := slices.Clone(record.Icons)
	slices.Sort(icons)
	for _, icon := range icons {
		base := filepath.Base(icon)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if isVendorExt(strings.ToLower(ext)) && stem != "" {
			names = append(names, stem)
		} else {
			names = append(names, base)
		}
	}
	aliases := slices.Clone(record.Aliases)
	slices.Sort(aliases)
	names = append(names, aliases...)
	for _, n := range slices.Clone(names) {
		if extra, ok := vendorIconAliases[n]; ok {
			names = append(names, extra...)
		}
	}
	return names
}
