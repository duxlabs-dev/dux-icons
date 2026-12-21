package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/template"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

var (
	indexNameRE   = regexp.MustCompile(`(?m)^Name=(.*)$`)
	controlCharRE = regexp.MustCompile(`[\x00-\x1f]`)
)

// SmallDir returns the fixed-size directory name ("16x16", "22x22", "24x24") for a small panel size.
func SmallDir(size int) string {
	return fmt.Sprintf("%dx%d", size, size)
}

// RelPath computes a clean slash-separated relative path from start to target without touching the filesystem.
func RelPath(target, start string) string {
	to := strings.Split(target, "/")
	base := strings.Split(start, "/")
	common := 0
	for common < len(to) && common < len(base) && to[common] == base[common] {
		common++
	}
	parts := make([]string, 0, len(base)-common+len(to)-common)
	for i := 0; i < len(base)-common; i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, to[common:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}

// Theme collects the generated icon theme files, symlinks, lookup names, and path-icon mappings in memory.
type Theme struct {
	Files map[string][]byte
	Links map[string]string
	Names map[string]string
	Paths map[string]string
	// Untiled publishes each app's tile-free copy as its icon.
	Untiled bool

	windows       []aliasPair
	kdeExtensions []string
}

type aliasPair struct{ alias, target string }

// NewTheme constructs an empty Theme.
func NewTheme() *Theme {
	return &Theme{
		Files: make(map[string][]byte),
		Links: make(map[string]string),
		Names: make(map[string]string),
		Paths: make(map[string]string),
	}
}

// AddIcon adds an icon in context under scalable, and optional bare and fixed-size panel copies.
func (t *Theme) AddIcon(context, name, svgDoc, bare, small string) {
	if t.Untiled && context == "apps" && bare != "" {
		svgDoc = template.Assemble(color.BareTemplate, bare)
		if small != "" {
			small = svgDoc
		}
	}
	rel := color.Scalable + "/" + context + "/" + name + ".svg"
	t.Files[rel] = []byte(svgDoc)
	t.Names[name] = rel
	if bare != "" {
		t.Files[color.Bare+"/"+context+"/"+name+".svg"] = []byte(template.Assemble(color.BareTemplate, bare))
	}
	if small != "" {
		first := SmallDir(color.SmallSizes[0])
		real := first + "/" + context + "/" + name + ".svg"
		if small == svgDoc {
			t.Links[real] = RelPath(rel, path.Dir(real))
		} else {
			t.Files[real] = []byte(small)
		}
		for _, size := range color.SmallSizes[1:] {
			folder := SmallDir(size) + "/" + context
			t.Links[folder+"/"+name+".svg"] = RelPath(real, folder)
		}
	}
}

// AddSymbolic adds a scalable symbolic icon under symbolic/context/name.svg.
func (t *Theme) AddSymbolic(context, name, svgDoc string) {
	rel := color.Symbolic + "/" + context + "/" + name + ".svg"
	t.Files[rel] = []byte(svgDoc)
	t.Names[name] = rel
}

// AddAlias symlinks name to target (plus its bare and small-size mirrors when scalable).
func (t *Theme) AddAlias(name, target, context string) bool {
	if _, exists := t.Names[name]; exists {
		return false
	}
	real, ok := t.Names[target]
	if !ok || !color.NameRE.MatchString(name) {
		return false
	}
	top := strings.SplitN(real, "/", 2)[0]
	folder := path.Dir(real)
	if context != "" {
		folder = top + "/" + context
	}
	t.Links[folder+"/"+name+".svg"] = RelPath(real, folder)
	t.Names[name] = real
	if top != color.Scalable {
		return true
	}
	trees := make([]string, 0, 1+len(color.SmallSizes))
	trees = append(trees, color.Bare)
	for _, size := range color.SmallSizes {
		trees = append(trees, SmallDir(size))
	}
	suffix := strings.TrimPrefix(real, color.Scalable)
	folderSuffix := strings.TrimPrefix(folder, color.Scalable)
	for _, tree := range trees {
		mirror := tree + suffix
		_, inFiles := t.Files[mirror]
		_, inLinks := t.Links[mirror]
		if inFiles || inLinks {
			mirrorFolder := tree + folderSuffix
			t.Links[mirrorFolder+"/"+name+".svg"] = RelPath(mirror, mirrorFolder)
		}
	}
	return true
}

// AddKDEOnly copies an installed icon under an extension only KIconLoader looks for, so other
// toolkits keep finding the name where they did.
func (t *Theme) AddKDEOnly(name string, icon xdg.ThemeIcon) {
	ext := kdeOnlyExtension + icon.Ext
	if !slices.Contains(t.kdeExtensions, ext) {
		t.kdeExtensions = append(t.kdeExtensions, ext)
		sort.Strings(t.kdeExtensions)
	}
	largest := color.Scalable + "/" + InheritedContext + "/" + name + ext
	t.Files[largest] = icon.Largest
	for size, data := range icon.Sized {
		folder := SmallDir(size) + "/" + InheritedContext
		if bytes.Equal(data, icon.Largest) {
			t.Links[folder+"/"+name+ext] = RelPath(largest, folder)
			continue
		}
		t.Files[folder+"/"+name+ext] = data
	}
}

// Contexts returns sorted distinct directory contexts under tops (defaulting to scalable).
func (t *Theme) Contexts(tops ...string) []string {
	if len(tops) == 0 {
		tops = []string{color.Scalable}
	}
	seen := make(map[string]bool)
	collect := func(p string) {
		parts := strings.Split(p, "/")
		if len(parts) > 1 && slices.Contains(tops, parts[0]) {
			seen[parts[1]] = true
		}
	}
	for p := range t.Files {
		collect(p)
	}
	for p := range t.Links {
		collect(p)
	}
	out := make([]string, 0, len(seen))
	for ctx := range seen {
		out = append(out, ctx)
	}
	sort.Strings(out)
	return out
}

// Report accumulates build counters, skipped icons, glyph stages, monograms, fit modes, and warnings.
type Report struct {
	Counts    map[string]int
	Skips     map[string]map[string][]string
	Warnings  []string
	Stages    map[string][]string
	Monograms []string
	Fits      map[string][]string
}

// NewReport constructs an initialized Report.
func NewReport() *Report {
	return &Report{
		Counts: make(map[string]int),
		Skips: map[string]map[string][]string{
			"own":    make(map[string][]string),
			"vendor": make(map[string][]string),
		},
		Stages: make(map[string][]string),
		Fits:   make(map[string][]string),
	}
}

// Stage records which glyph stage drew app name.
func (r *Report) Stage(stage, name string) {
	r.Stages[stage] = append(r.Stages[stage], name)
}

// Add increments counter key by amount (default 1).
func (r *Report) Add(key string, amount ...int) {
	delta := 1
	if len(amount) > 0 {
		delta = amount[0]
	}
	r.Counts[key] += delta
}

// Get returns the counter value for key.
func (r *Report) Get(key string) int {
	return r.Counts[key]
}

// Skip records a skipped icon under group ("own" or "vendor") and reason.
func (r *Report) Skip(group, reason, name string) {
	if r.Skips[group] == nil {
		r.Skips[group] = make(map[string][]string)
	}
	r.Skips[group][reason] = append(r.Skips[group][reason], name)
}

// AddFit records the fit mode ("optical", "plate", "bleed", "mark", "reach", "min-raster") used for name.
func (r *Report) AddFit(how, name string) {
	r.Fits[how] = append(r.Fits[how], name)
}

// TotalSkips returns the total skipped items under group.
func (r *Report) TotalSkips(group string) int {
	total := 0
	for _, list := range r.Skips[group] {
		total += len(list)
	}
	return total
}

// XDGReport returns an xdg.Report view backed by r.Counts.
func (r *Report) XDGReport() *xdg.Report {
	return &xdg.Report{Counts: r.Counts}
}

func capitalizeContext(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	for i := 1; i < len(runes); i++ {
		runes[i] = unicode.ToLower(runes[i])
	}
	return string(runes)
}

// IndexName extracts Name= from an index.theme.in template, falling back to Product.
func IndexName(tmpl string) string {
	if m := indexNameRE.FindStringSubmatch(tmpl); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return Product
}

// RenderIndex fills @inherits, @directories, @sections, and Name= in index.theme.in, and lists
// kdeExtensions after the extensions KIconLoader looks for by default.
func RenderIndex(tmpl, name string, inherits, contexts, small, symbolic, kdeExtensions []string) (string, error) {
	if strings.TrimSpace(name) == "" || controlCharRE.MatchString(name) {
		return "", color.NewBuildError("--name cannot be written to index.theme: %q", name)
	}
	type dirSpec struct {
		rel  string
		keys string
	}
	var listed []dirSpec
	for _, size := range color.SmallSizes {
		keys := fmt.Sprintf("Size=%d\nType=Fixed", size)
		for _, ctx := range small {
			listed = append(listed, dirSpec{rel: SmallDir(size) + "/" + ctx, keys: keys})
		}
	}
	for _, ctx := range contexts {
		listed = append(listed, dirSpec{rel: color.Scalable + "/" + ctx, keys: ScalableKeys})
	}
	for _, ctx := range symbolic {
		listed = append(listed, dirSpec{rel: color.Symbolic + "/" + ctx, keys: SymbolicKeys})
	}

	directories := make([]string, len(listed))
	sections := make([]string, len(listed))
	for i, item := range listed {
		directories[i] = item.rel
		ctx := strings.Split(item.rel, "/")[1]
		ctxLabel, ok := Contexts[ctx]
		if !ok {
			ctxLabel = capitalizeContext(ctx)
		}
		sections[i] = fmt.Sprintf("[%s]\nContext=%s\n%s\n", item.rel, ctxLabel, item.keys)
	}

	loc := indexNameRE.FindStringIndex(tmpl)
	if loc == nil {
		return "", color.NewBuildError("index.theme.in has no Name= line")
	}
	nameLine := "Name=" + name
	if len(kdeExtensions) > 0 {
		nameLine += "\nKDE-Extensions=" + strings.Join(slices.Concat(kdeDefaultExtensions, kdeExtensions), ",")
	}
	text := tmpl[:loc[0]] + nameLine + tmpl[loc[1]:]

	replacements := [][2]string{
		{"@inherits", strings.Join(inherits, ",")},
		{"@directories", strings.Join(directories, ",")},
		{"@sections", strings.TrimRight(strings.Join(sections, "\n"), "\n")},
	}
	for _, rep := range replacements {
		if !strings.Contains(text, rep[0]) {
			return "", color.NewBuildError("index.theme.in is missing %s", rep[0])
		}
		text = strings.ReplaceAll(text, rep[0], rep[1])
	}
	return strings.TrimRight(text, "\n") + "\n", nil
}

func isColorContext(ctx string) bool {
	for _, c := range color.ColorContexts {
		if ctx == c {
			return true
		}
	}
	return false
}

func isGlyphStyle(style string) bool {
	for _, s := range color.GlyphStyles {
		if style == s {
			return true
		}
	}
	return false
}

func tileOrPalette(tile *color.Tile, palette color.Palette) color.Tile {
	if tile != nil {
		return *tile
	}
	return color.Tile{
		Tile:  palette.Tile,
		Glyph: palette.Glyph,
		Back:  palette.Back,
	}
}

func reportTile(report *Report, tile color.Tile) {
	if tile.Ring != "" {
		report.Add("tiles-ring")
	}
	if tile.Reach > 0 {
		report.Add("tiles-reach")
	}
}

// BuildOwn renders own/<context>/<name>.svg icons (plus src/art/apps overrides in color style) into theme.
func BuildOwn(
	theme *Theme,
	recipe map[string]any,
	assets *Assets,
	defaultTemplate string,
	palette color.Palette,
	report *Report,
	shell *color.Tile,
	templates *template.Templates,
	filesStyle string,
	appStyle string,
	small *template.Templates,
	ownTone *float64,
) error {
	if filesStyle == "" {
		filesStyle = "standard"
	}
	if appStyle == "" {
		appStyle = "color"
	}
	entries, err := listOwnIcons(assets.SrcFS)
	if err != nil {
		return err
	}
	fullSlot := color.Slot{Size: color.Canvas}
	for _, entry := range entries {
		context, name := entry.Context, entry.Name
		rel := context + "/" + name
		var tile *color.Tile
		if context == "apps" {
			tile = shell
		}

		if !color.NameRE.MatchString(context) || !color.NameRE.MatchString(name) {
			report.Skip("own", "bad-name", rel)
			continue
		}
		text, err := readSrcUTF8(assets.SrcFS, entry.Rel)
		if err != nil {
			if reason, ok := color.SkipReason(err); ok {
				report.Skip("own", reason, rel)
				continue
			}
			return err
		}

		tokenMap := palette.Map()
		if tile != nil {
			tokenMap = tile.Map()
		}
		painted := color.PaintTokens(text, tokenMap)
		if len(color.FindStrayTokens(painted)) > 0 {
			report.Skip("own", "unknown-token", rel)
			continue
		}

		if filesStyle == "color" && isColorContext(context) {
			rendered, err := template.ColorIcon(text, context, name, palette, nil)
			if err != nil {
				if reason, ok := color.SkipReason(err); ok {
					report.Skip("own", reason, rel)
					continue
				}
				return err
			}
			theme.AddIcon(context, name, rendered, "", "")
			report.Add("own")
			report.Add("own-color")
			continue
		}

		slot, err := LayoutFor(context, name, recipe, true)
		if err != nil {
			return err
		}

		var content, bare string
		artSF, hasArt := sourceFile{}, false
		if context == "apps" && appStyle == "color" {
			artSF, hasArt = assets.artOverride(name)
		}

		if hasArt {
			artRoot, err := readSVG(assets.SrcFS, artSF)
			if err != nil {
				if reason, ok := color.SkipReason(err); ok {
					report.Skip("own", reason, rel)
					continue
				}
				return err
			}
			parts, err := svg.InlineSVGSlots(artRoot, []color.Slot{slot, fullSlot}, false)
			if err != nil {
				if reason, ok := color.SkipReason(err); ok {
					report.Skip("own", reason, rel)
					continue
				}
				return err
			}
			content, bare = parts[0], parts[1]
			if tile != nil && tile.Reach > 0 && templates != nil {
				content = template.Grow(content, template.ReachScale(tile.Reach, slot, templates.Inset(), tile.Ring != ""))
			}
			tiled := tileOrPalette(tile, palette)
			tint := palette.Tile
			if tile != nil && tile.Tint != "" {
				tint = tile.Tint
			}
			if ownTone != nil {
				content, err = color.RetoneForTile(content, tint, tiled.Tile, *ownTone)
			} else {
				content, err = color.RetoneForTile(content, tint, tiled.Tile)
			}
			if err != nil {
				return err
			}
			bare, err = color.RetoneBare(bare, palette.Tile)
			if err != nil {
				return err
			}
		} else {
			root, err := svg.ParseSVG([]byte(painted))
			if err != nil {
				if reason, ok := color.SkipReason(err); ok {
					report.Skip("own", reason, rel)
					continue
				}
				return err
			}
			if isGlyphStyle(appStyle) && context == "apps" {
				content, err = svg.FitGlyph(root, color.GlyphSize, false)
				if err != nil {
					if reason, ok := color.SkipReason(err); ok {
						report.Skip("own", reason, rel)
						continue
					}
					return err
				}
				report.Stage("own", name)
			} else {
				content, err = svg.InlineSVG(root, slot, false)
				if err != nil {
					if reason, ok := color.SkipReason(err); ok {
						report.Skip("own", reason, rel)
						continue
					}
					return err
				}
			}
			if tile != nil && tile.Reach > 0 && appStyle == "color" && templates != nil {
				content = template.Grow(content, template.ReachScale(tile.Reach, slot, templates.Inset(), tile.Ring != ""))
			}
			if context == "apps" {
				bareColor := palette.Tile
				if tile != nil && tile.Bare != "" {
					bareColor = tile.Bare
				}
				untiledMap := palette.Map()
				untiledMap["glyph"] = bareColor
				untiled := color.PaintTokens(text, untiledMap)
				untiledRoot, err := svg.ParseSVG([]byte(untiled))
				if err != nil {
					if reason, ok := color.SkipReason(err); ok {
						report.Skip("own", reason, rel)
						continue
					}
					return err
				}
				bare, err = svg.InlineSVG(untiledRoot, fullSlot, false)
				if err != nil {
					if reason, ok := color.SkipReason(err); ok {
						report.Skip("own", reason, rel)
						continue
					}
					return err
				}
			}
		}

		tiny := ""
		if small != nil && context == "apps" {
			var scale float64
			if isGlyphStyle(appStyle) {
				scale = template.SmallScale(color.GlyphSize, small.Inset(), true)
			} else if tile != nil && tile.Reach > 0 && appStyle == "color" {
				scale = 1.0
			} else {
				scale = template.SmallScale(slot.Size/color.Canvas, small.Inset(), false)
			}
			tiled := tileOrPalette(tile, palette)
			smallDoc, err := small.Get(tiled)
			if err != nil {
				return err
			}
			tiny = template.Assemble(smallDoc, template.Grow(content, scale))
			report.Add("small")
		}

		tmplDoc := defaultTemplate
		if tile != nil {
			if templates == nil {
				return color.NewBuildError("templates required for shell tile")
			}
			tmplDoc, err = templates.Get(*tile)
			if err != nil {
				return err
			}
		}
		theme.AddIcon(context, name, template.Assemble(tmplDoc, content), bare, tiny)
		report.Add("own")
		if tile != nil {
			report.Add("tiles-shell")
			reportTile(report, *tile)
		}
	}
	return nil
}

func loadAliases(assets *Assets) (map[string]map[string][]string, bool, error) {
	if assets == nil || assets.SrcFS == nil {
		return nil, false, nil
	}
	raw, err := fs.ReadFile(assets.SrcFS, "aliases.json")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, color.NewBuildError("cannot read %s: %v", assets.srcDisplayPath("aliases.json"), err)
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, false, color.NewBuildError("cannot read %s: %v", assets.srcDisplayPath("aliases.json"), err)
	}
	top, ok := parsed.(map[string]any)
	if !ok {
		return nil, false, color.NewBuildError("%s is not a JSON object", assets.srcDisplayPath("aliases.json"))
	}
	displayPath := assets.srcDisplayPath("aliases.json")
	out := make(map[string]map[string][]string, len(top))
	for ctx, rawMapping := range top {
		mappingMap, ok := rawMapping.(map[string]any)
		if !ok || !color.NameRE.MatchString(ctx) {
			return nil, false, color.NewBuildError("%s: '%s' must map icon names to lists of aliases", displayPath, ctx)
		}
		m := make(map[string][]string, len(mappingMap))
		for target, rawAliases := range mappingMap {
			if rawAliases == nil {
				m[target] = nil
				continue
			}
			list, ok := rawAliases.([]any)
			if !ok {
				return nil, false, color.NewBuildError("%s: '%s' must map icon names to lists of aliases", displayPath, ctx)
			}
			aliases := make([]string, 0, len(list))
			for _, a := range list {
				s, ok := a.(string)
				if !ok {
					s = fmt.Sprint(a)
				}
				aliases = append(aliases, s)
			}
			sort.Strings(aliases)
			m[target] = aliases
		}
		out[ctx] = m
	}
	return out, true, nil
}

// BuildOwnAliases creates symlink aliases defined in src/aliases.json.
func BuildOwnAliases(theme *Theme, assets *Assets, report *Report) error {
	data, ok, err := loadAliases(assets)
	if err != nil || !ok {
		return err
	}
	ownIcons := make(map[string]bool, len(theme.Names))
	for k := range theme.Names {
		ownIcons[k] = true
	}
	contexts := make([]string, 0, len(data))
	for ctx := range data {
		contexts = append(contexts, ctx)
	}
	sort.Strings(contexts)
	for _, ctx := range contexts {
		mapping := data[ctx]
		targets := make([]string, 0, len(mapping))
		for t := range mapping {
			targets = append(targets, t)
		}
		sort.Strings(targets)
		for _, target := range targets {
			for _, alias := range mapping[target] {
				if ownIcons[alias] {
					report.Warnings = append(report.Warnings, fmt.Sprintf("aliases.json: '%s' (alias of '%s') is already an own icon; remove the alias", alias, target))
				} else if _, exists := theme.Names[alias]; exists {
					report.Warnings = append(report.Warnings, fmt.Sprintf("aliases.json: '%s' is listed more than once; '%s' is ignored", alias, target))
				} else if theme.AddAlias(alias, target, ctx) {
					report.Add("alias-own")
				} else {
					report.Skip("own", "alias-without-target", fmt.Sprintf("%s -> %s", alias, target))
				}
			}
		}
	}
	return nil
}

// BuildFolderColors generates folder-<color> variants and their aliases in places.
func BuildFolderColors(
	theme *Theme,
	recipe map[string]any,
	assets *Assets,
	templates *template.Templates,
	palette color.Palette,
	report *Report,
	filesStyle string,
) error {
	if filesStyle == "" {
		filesStyle = "standard"
	}
	entries, err := listOwnIcons(assets.SrcFS)
	if err != nil {
		return err
	}
	colorNames := make([]string, 0, len(color.FolderColors))
	for c := range color.FolderColors {
		colorNames = append(colorNames, c)
	}
	sort.Strings(colorNames)

	for _, entry := range entries {
		context, name := entry.Context, entry.Name
		suffix, isFolder := color.FolderSuffix(name)
		if (context != "places" && context != "status") || !isFolder || !color.NameRE.MatchString(name) {
			continue
		}
		text, err := readSrcUTF8(assets.SrcFS, entry.Rel)
		if err != nil {
			if reason, ok := color.SkipReason(err); ok {
				report.Skip("own", reason, context+"/"+name)
				continue
			}
			return err
		}
		inlined := ""
		haveInlined := false
		for _, colorName := range colorNames {
			spec := color.FolderColors[colorName]
			var svgDoc string
			if filesStyle == "color" {
				specCopy := spec
				svgDoc, err = template.ColorIcon(text, context, name, palette, &specCopy)
			} else {
				hued, ferr := color.FolderPalette(palette, spec)
				if ferr != nil {
					return ferr
				}
				if !haveInlined {
					if len(color.FindStrayTokens(color.PaintTokens(text, hued.Map()))) > 0 {
						err = color.NewSkip("unknown-token")
						break
					}
					slot, lerr := LayoutFor(context, name, recipe, true)
					if lerr != nil {
						return lerr
					}
					root, perr := svg.ParseSVG([]byte(text))
					if perr != nil {
						err = perr
						break
					}
					inlined, err = svg.InlineSVG(root, slot, false)
					if err != nil {
						break
					}
					haveInlined = true
				}
				tmplDoc, terr := templates.Get(color.Tile{Tile: hued.Tile, Glyph: hued.Glyph, Back: hued.Back})
				if terr != nil {
					return terr
				}
				svgDoc = template.Assemble(tmplDoc, color.PaintTokens(inlined, hued.Map()))
			}
			if err != nil {
				break
			}
			theme.AddIcon("places", "folder-"+colorName+suffix, svgDoc, "", "")
			report.Add("folder-colors")
		}
		if err != nil {
			if reason, ok := color.SkipReason(err); ok {
				report.Skip("own", reason, context+"/"+name)
				continue
			}
			return err
		}
	}

	aliases, hasAliases, err := loadAliases(assets)
	if err != nil {
		return err
	}
	type aliasPair struct{ alias, target string }
	var pairs []aliasPair
	if hasAliases {
		for _, mapping := range aliases {
			for target, list := range mapping {
				if _, ok := color.FolderSuffix(target); !ok {
					continue
				}
				for _, alias := range list {
					if _, ok := color.FolderSuffix(alias); ok {
						pairs = append(pairs, aliasPair{alias: alias, target: target})
					}
				}
			}
		}
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].alias != pairs[j].alias {
				return pairs[i].alias < pairs[j].alias
			}
			return pairs[i].target < pairs[j].target
		})
		for _, colorName := range colorNames {
			for _, p := range pairs {
				aSuf, _ := color.FolderSuffix(p.alias)
				tSuf, _ := color.FolderSuffix(p.target)
				theme.AddAlias("folder-"+colorName+aSuf, "folder-"+colorName+tSuf, "")
			}
		}
	}

	aliasColorKeys := make([]string, 0, len(color.FolderColorAliases))
	for a := range color.FolderColorAliases {
		aliasColorKeys = append(aliasColorKeys, a)
	}
	sort.Strings(aliasColorKeys)
	for _, aliasColor := range aliasColorKeys {
		targetColor := color.FolderColorAliases[aliasColor]
		prefix := "folder-" + targetColor
		var matches []string
		for name := range theme.Names {
			if name == prefix || strings.HasPrefix(name, prefix+"-") {
				matches = append(matches, name)
			}
		}
		sort.Strings(matches)
		for _, name := range matches {
			theme.AddAlias("folder-"+aliasColor+strings.TrimPrefix(name, prefix), name, "")
		}
	}
	return nil
}

// BuildFallbacks creates MIME generic icon symlinks when absent from the theme.
func BuildFallbacks(theme *Theme, dirs *xdg.Dirs, report *Report) {
	generics := xdg.MimeGenericIcons(dirs)
	kinds := make([]string, 0, len(generics))
	for k := range generics {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		if theme.AddAlias(strings.ReplaceAll(kind, "/", "-"), generics[kind], "") {
			report.Add("alias-mime")
		}
	}
}

// BuildWindowAliases adds the pending window app ID aliases last, so they never take a name
// the theme or another app's entry already uses.
func BuildWindowAliases(theme *Theme, dirs *xdg.Dirs, inherits []string, report *Report) {
	pairs := slices.Clone(theme.windows)
	theme.windows = nil
	names := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if _, taken := theme.Names[pair.alias]; !taken {
			names = append(names, pair.alias)
		}
	}
	blocked := xdg.InheritedThemeIcons(dirs, inherits, names)
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].alias != pairs[j].alias {
			return pairs[i].alias < pairs[j].alias
		}
		return pairs[i].target < pairs[j].target
	})
	for _, pair := range pairs {
		if blocked[pair.alias] {
			report.Skip("window", "inherited", pair.alias)
			continue
		}
		if theme.AddAlias(pair.alias, pair.target, "") {
			report.Add("alias-window")
		}
	}
}

// InheritedContext is the directory context of the icons copied from installed themes.
const InheritedContext = "inherited"

const (
	kdeOnlyExtension = ".kde"
	kdeFallbackTheme = "breeze"
)

var (
	kdeDefaultExtensions = []string{".png", ".svgz", ".svg", ".xpm"}
	// KIconLoader drops a theme directory with any other Context.
	kdeContexts   = []string{"", "Actions", "Animations", "Applications", "Categories", "Devices", "Emblems", "Emotes", "International", "Places", "Status"}
	kdeMediaTypes = []string{"text", "application", "image", "audio", "inode", "video", "message", "model", "multipart", "x-content", "x-epoc"}
)

// kdeFallback is the name KIconLoader ends on when a theme lacks name: it shortens the name a word at
// a time inside each theme before asking the next one, and reads a leading media type as a file type.
func kdeFallback(name string, has func(string) bool) string {
	generic := strings.HasSuffix(name, "-x-generic")
	symbolic := strings.HasSuffix(name, "-symbolic")
	for name != "" {
		if has(name) {
			return name
		}
		if generic {
			return ""
		}
		if symbolic {
			name = strings.TrimSuffix(name, "-symbolic")
			if has(name) {
				return name
			}
		}
		cut := strings.LastIndex(name, "-")
		switch {
		case cut > 1:
			name = strings.TrimSuffix(name[:cut], "-x")
			if symbolic {
				name += "-symbolic"
			}
		case slices.Contains(kdeMediaTypes, name):
			name += "-x-generic"
			generic = true
		default:
			return ""
		}
	}
	return ""
}

// BuildInherited copies, for KIconLoader alone, the installed icons it would answer with one of the
// theme's app or file-type icons, from the themes it would have reached: the inherit chain, its own
// fallback theme, then hicolor.
func BuildInherited(theme *Theme, dirs *xdg.Dirs, inherits []string, report *Report) {
	has := func(name string) bool {
		_, ok := theme.Names[name]
		return ok
	}
	mistaken := make(map[string]bool)
	wanted := func(name string) bool {
		if answer, known := mistaken[name]; known {
			return answer
		}
		landing := ""
		if !has(name) && color.NameRE.MatchString(name) {
			landing = kdeFallback(name, has)
		}
		context := ""
		if parts := strings.Split(theme.Names[landing], "/"); len(parts) > 1 {
			context = parts[1]
		}
		mistaken[name] = context == "apps" || context == "mimetypes"
		return mistaken[name]
	}
	chain := xdg.ThemeChain(dirs, inherits)
	sources := slices.Insert(chain, len(chain)-1, kdeFallbackTheme)
	found := xdg.ThemeIcons(dirs, sources, color.SmallSizes[:], kdeContexts, wanted)
	for name, icon := range found {
		theme.AddKDEOnly(name, icon)
		report.Add("inherited")
	}
}

// Summarize formats the build summary lines in the CLI output format.
func Summarize(report *Report, verbose bool) []string {
	get := report.Get
	ownLine := fmt.Sprintf("own icons: %d built", get("own"))
	if c := get("own-color"); c > 0 {
		ownLine += fmt.Sprintf(" (%d in color)", c)
	}
	entriesLine := fmt.Sprintf(
		"desktop entries: %d seen, %d visible with an icon (%d hidden, %d without Icon=, %d not applications)",
		get("entries"), get("entries-visible"), get("entries-hidden"), get("entries-no-icon"), get("entries-not-app"),
	)
	vendorLine := fmt.Sprintf(
		"vendor icons: %d distinct, %d built from SVG, %d built from raster, %d skipped",
		get("vendor-icons"), get("vendor-svg"), get("vendor-raster"), report.TotalSkips("vendor"),
	)
	if va := get("vendor-art"); va > 0 {
		vendorLine += fmt.Sprintf(" (%d from src/art)", va)
	}
	aliasLine := fmt.Sprintf(
		"aliases: %d own, %d desktop entry, %d window, %d MIME type",
		get("alias-own"), get("alias-desktop"), get("alias-window"), get("alias-mime"),
	)
	lines := []string{ownLine, entriesLine, vendorLine, aliasLine}

	if s := get("small"); s > 0 {
		lines = append(lines, fmt.Sprintf("small sizes: %d apps", s))
	}
	if sym := get("symbolic"); sym > 0 {
		lines = append(lines, fmt.Sprintf("symbolic: %d apps", sym))
	}
	if n := get("inherited"); n > 0 {
		lines = append(lines, fmt.Sprintf("inherited icons: %d copied", n))
	}
	if fc := get("folder-colors"); fc > 0 {
		lines = append(lines, fmt.Sprintf("folder colors: %d, %d icons", len(color.FolderColors), fc))
	}
	if len(report.Stages) > 0 {
		var parts []string
		for _, stage := range GlyphStages {
			if list := report.Stages[stage]; len(list) > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", len(list), stage))
			}
		}
		if len(parts) > 0 {
			lines = append(lines, "app glyphs: "+strings.Join(parts, ", "))
		}
	}

	listed := func(names []string) string {
		sorted := append([]string(nil), names...)
		sort.Strings(sorted)
		shown := sorted
		if !verbose && len(sorted) > 6 {
			shown = append(append([]string(nil), sorted[:6]...), fmt.Sprintf("... %d more (-v lists all)", len(sorted)-6))
		}
		return fmt.Sprintf("%d: %s", len(sorted), strings.Join(shown, ", "))
	}

	if len(report.Monograms) > 0 {
		lines = append(lines, "monograms: "+listed(report.Monograms))
	}
	if len(report.Fits) > 0 {
		hows := make([]string, 0, len(report.Fits))
		for how := range report.Fits {
			hows = append(hows, how)
		}
		sort.Strings(hows)
		parts := make([]string, len(hows))
		for i, how := range hows {
			parts[i] = fmt.Sprintf("%d %s", len(report.Fits[how]), how)
		}
		lines = append(lines, "app fit: "+strings.Join(parts, ", "))
		if mr, ok := report.Fits["min-raster"]; ok {
			lines = append(lines, "raster upgrades "+listed(mr))
		}
	}
	if len(report.Warnings) > 0 {
		lines = append(lines, fmt.Sprintf("warnings: %d (printed to stderr)", len(report.Warnings)))
	}
	for _, group := range []string{"own", "vendor"} {
		reasons := make([]string, 0, len(report.Skips[group]))
		for r := range report.Skips[group] {
			reasons = append(reasons, r)
		}
		sort.Strings(reasons)
		for _, reason := range reasons {
			lines = append(lines, fmt.Sprintf("skipped %s [%s] %s", group, reason, listed(report.Skips[group][reason])))
		}
	}
	if verbose {
		if list := report.Skips["window"]["inherited"]; len(list) > 0 {
			lines = append(lines, "skipped window [inherited] "+listed(list))
		}
		for _, stage := range GlyphStages {
			if list := report.Stages[stage]; len(list) > 0 {
				lines = append(lines, fmt.Sprintf("glyph [%s] %s", stage, listed(list)))
			}
		}
	}
	return lines
}
