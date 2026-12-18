package build

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

// Options configures a Dux Icons build, fingerprint, or source dump.
type Options struct {
	Out            string
	Name           *string
	Palette        string
	FromDMS        bool
	Mode           string
	Tile           string
	Glyph          string
	Back           string
	AppStyle       string
	Shape          string
	Gradient       *bool
	Tiles          string
	TilesData      *color.TilesConfig
	OwnTone        *float64
	OwnTile        string
	Initials       *bool
	FilesStyle     string
	OpticalSize    *bool
	PlateBleed     *bool
	MinRaster      *int
	Highlight      *bool
	Shadow         *bool
	FinishStrength *float64
	SmallSizes     *bool
	Symbolic       *bool
	FolderColors   *bool
	// Inherits lists the themes looked in, in order, for names the pack does not draw; empty takes recipe
	// 'inherits'. hicolor is always last.
	Inherits []string
	// AutoCutout enables generation of raster logo cutouts when no cutout is supplied.
	// Standalone builds enable this by default.
	AutoCutout  bool
	DumpSources bool
	Fingerprint bool
	Verbose     bool

	Env     []string
	Assets  fs.FS
	SrcDir  string
	RootDir string
}

const (
	Product        = "Dux Icons"
	DefaultOutName = "dux-icons"
	MarkerText     = "dux-icons 1\n"

	ScalableKeys = "Size=64\nMinSize=16\nMaxSize=512\nType=Scalable"
	SymbolicKeys = "Size=16\nMinSize=16\nMaxSize=512\nType=Scalable"

	PathsFile      = "icon-paths.json"
	MeasuresFile   = "dux-icons/measures.json"
	MeasureVersion = 5
	MeasureWorkers = 8

	SymbolicColor = "#bebebe"
	SymbolicSpan  = 0.875
	SymbolicHead  = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><defs>` +
		`<style id="current-color-scheme" type="text/css">.ColorScheme-Text { color:` + SymbolicColor + `; }` +
		`</style></defs>`
)

// GlyphStages lists the fallback chain stages for themed, monochrome, and glass app icons in priority order.
var GlyphStages = []string{
	"own",
	"curated",
	"symbolic",
	"theme-symbolic",
	"plate",
	"cutout",
	"luma-holes",
	"depth",
	"solid",
	"tinted",
	"monogram",
}

// Contexts maps directory context names to freedesktop index.theme Context= values.
var Contexts = map[string]string{
	"apps":      "Applications",
	"mimetypes": "MimeTypes",
	// KIconLoader drops a directory whose Context it does not know.
	InheritedContext: "Actions",
}

// FitConfig holds vendor icon fitting switches resolved from CLI flags and recipe defaults.
type FitConfig struct {
	Optical   bool
	Bleed     bool
	MinRaster int
}

// OverrideRule pairs glob patterns with recipe layout values.
type OverrideRule struct {
	Patterns []string
	Values   map[string]any
}

func loadJSONDisk(path string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, color.NewBuildError("missing file: %s", path)
		}
		return nil, color.NewBuildError("cannot read %s: %v", path, err)
	}
	var val any
	if err := json.Unmarshal(data, &val); err != nil {
		return nil, color.NewBuildError("cannot read %s: %v", path, err)
	}
	return val, nil
}

func loadJSONFS(srcFS fs.FS, rel, displayPath string) (any, error) {
	data, err := fs.ReadFile(srcFS, rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, color.NewBuildError("missing file: %s", displayPath)
		}
		return nil, color.NewBuildError("cannot read %s: %v", displayPath, err)
	}
	var val any
	if err := json.Unmarshal(data, &val); err != nil {
		return nil, color.NewBuildError("cannot read %s: %v", displayPath, err)
	}
	return val, nil
}

// LoadRecipe loads recipe.json, selects the target shape, and merges shape-specific fit settings into layout.
func LoadRecipe(assets *Assets, shape string) (recipe map[string]any, resolvedShape string, fitted map[string]any, err error) {
	rawRecipe, _, err := xdg.LoadRecipe(assets.RawFS, assets.SrcDir)
	if err != nil {
		return nil, "", nil, err
	}
	resolvedShape = shape
	if resolvedShape == "" {
		if rawTmpl, exists := rawRecipe["template"]; exists && rawTmpl != nil {
			tmplStr, ok := rawTmpl.(string)
			if !ok {
				return nil, "", nil, color.NewBuildError("recipe 'template' must be a string")
			}
			resolvedShape = tmplStr
		}
		if resolvedShape == "" {
			resolvedShape = "circle"
		}
	}

	var fit map[string]any
	if rawShapes, exists := rawRecipe["shapes"]; exists && rawShapes != nil {
		shapesMap, ok := rawShapes.(map[string]any)
		if !ok {
			return nil, "", nil, color.NewBuildError("recipe 'shapes' must be an object")
		}
		if rawFit, ok := shapesMap[resolvedShape]; ok && rawFit != nil {
			fitMap, ok := rawFit.(map[string]any)
			if !ok {
				return nil, "", nil, color.NewBuildError("recipe 'shapes.%s' must be an object", resolvedShape)
			}
			fit = fitMap
		}
	}

	mergedLayout := make(map[string]any)
	if rawLayout, exists := rawRecipe["layout"]; exists && rawLayout != nil {
		layoutMap, ok := rawLayout.(map[string]any)
		if !ok {
			return nil, "", nil, color.NewBuildError("recipe 'layout' must be an object")
		}
		for k, v := range layoutMap {
			mergedLayout[k] = v
		}
	}
	for k, v := range fit {
		mergedLayout[k] = v
	}

	fitted = make(map[string]any, len(rawRecipe)+1)
	for k, v := range rawRecipe {
		fitted[k] = v
	}
	fitted["layout"] = mergedLayout
	return rawRecipe, resolvedShape, fitted, nil
}

// RecipeAppStyle returns the effective appStyle from recipe ("appStyle" or legacy "mono").
func RecipeAppStyle(recipe map[string]any) (string, error) {
	rawStyle, exists := recipe["appStyle"]
	if !exists || rawStyle == nil {
		if truthy(recipe["mono"]) {
			return "tinted", nil
		}
		return "color", nil
	}
	style, ok := rawStyle.(string)
	if !ok || !slices.Contains(color.AppStyles[:], style) {
		return "", color.NewBuildError("recipe 'appStyle' must be one of %s: %v", strings.Join(color.AppStyles[:], ", "), rawStyle)
	}
	return style, nil
}

// FitOptions resolves optical sizing, plate bleed, and min-raster from CLI options and recipe.
func FitOptions(opts Options, recipe map[string]any) (FitConfig, error) {
	var minRaster int
	if opts.MinRaster != nil {
		minRaster = *opts.MinRaster
		if minRaster < 0 {
			return FitConfig{}, color.NewBuildError("the least raster side must be a whole number of pixels from 0: %d", minRaster)
		}
	} else if raw, exists := recipe["minRaster"]; exists && raw != nil {
		n, ok := asWholeNonNegInt(raw)
		if !ok {
			return FitConfig{}, color.NewBuildError("the least raster side must be a whole number of pixels from 0: %v", raw)
		}
		minRaster = n
	}

	optical := truthy(recipe["opticalSize"])
	if opts.OpticalSize != nil {
		optical = *opts.OpticalSize
	}
	bleed := truthy(recipe["plateBleed"])
	if opts.PlateBleed != nil {
		bleed = *opts.PlateBleed
	}
	return FitConfig{
		Optical:   optical,
		Bleed:     bleed,
		MinRaster: minRaster,
	}, nil
}

// OverrideRules parses and validates recipe layout override rules.
func OverrideRules(recipe map[string]any) ([]OverrideRule, error) {
	raw, exists := recipe["overrides"]
	if !exists || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		items = []any{raw}
	}
	rules := make([]OverrideRule, 0, len(items))
	for _, item := range items {
		ruleMap, ok := item.(map[string]any)
		if !ok {
			return nil, color.NewBuildError(`recipe 'overrides': each entry needs "match": a pattern or a list of patterns`)
		}
		rawMatch := ruleMap["match"]
		var patterns []string
		switch m := rawMatch.(type) {
		case string:
			patterns = []string{m}
		case []any:
			if len(m) == 0 {
				return nil, color.NewBuildError(`recipe 'overrides': each entry needs "match": a pattern or a list of patterns`)
			}
			patterns = make([]string, len(m))
			for i, p := range m {
				ps, ok := p.(string)
				if !ok {
					return nil, color.NewBuildError(`recipe 'overrides': each entry needs "match": a pattern or a list of patterns`)
				}
				patterns[i] = ps
			}
		default:
			return nil, color.NewBuildError(`recipe 'overrides': each entry needs "match": a pattern or a list of patterns`)
		}
		values := make(map[string]any, len(ruleMap))
		for k, v := range ruleMap {
			if k != "match" {
				values[k] = v
			}
		}
		rules = append(rules, OverrideRule{Patterns: patterns, Values: values})
	}
	return rules, nil
}

// AppArtScale returns the optical correction for one app's tiled artwork.
func AppArtScale(name string, recipe map[string]any) (float64, error) {
	rules, err := OverrideRules(recipe)
	if err != nil {
		return 0, err
	}
	scale := 1.0
	rel := "apps/" + name
	for _, rule := range rules {
		raw, exists := rule.Values["scale"]
		if !exists {
			continue
		}
		matched := false
		for _, pattern := range rule.Patterns {
			if matchGlob(pattern, name) || matchGlob(pattern, rel) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		v, ok := asFiniteFloat(raw)
		if !ok || v <= 0 || v > 2 {
			return 0, color.NewBuildError("recipe layout for '%s': scale needs a number above 0 and at most 2, not %v", rel, raw)
		}
		scale = v
	}
	return scale, nil
}

// LayoutFor computes the canvas Slot for a single icon using recipe layout defaults and matching overrides.
func LayoutFor(context, name string, recipe map[string]any, own bool) (color.Slot, error) {
	layout, _ := recipe["layout"].(map[string]any)
	rules, err := OverrideRules(recipe)
	if err != nil {
		return color.Slot{}, err
	}
	spec := make(map[string]any)
	rel := context + "/" + name
	for _, rule := range rules {
		matched := false
		for _, p := range rule.Patterns {
			if matchGlob(p, name) || matchGlob(p, rel) {
				matched = true
				break
			}
		}
		if matched {
			for k, v := range rule.Values {
				spec[k] = v
			}
		}
	}

	defaultPadding := 0.16
	if own {
		defaultPadding = 0.2
		if layout != nil {
			if raw, exists := layout["ownPadding"]; exists && raw != nil {
				v, ok := asFiniteFloat(raw)
				if !ok {
					return color.Slot{}, color.NewBuildError("recipe layout for '%s': invalid ownPadding %v", rel, raw)
				}
				defaultPadding = v
			}
		}
	} else if layout != nil {
		if raw, exists := layout["vendorPadding"]; exists && raw != nil {
			v, ok := asFiniteFloat(raw)
			if !ok {
				return color.Slot{}, color.NewBuildError("recipe layout for '%s': invalid vendorPadding %v", rel, raw)
			}
			defaultPadding = v
		}
	}

	padding := defaultPadding
	if raw, exists := spec["padding"]; exists {
		v, ok := asFiniteFloat(raw)
		if !ok {
			return color.Slot{}, color.NewBuildError("recipe layout for '%s': invalid padding %v", rel, raw)
		}
		padding = v
	}

	offset := [2]float64{0, 0}
	var rawOffset any
	if raw, exists := spec["offset"]; exists {
		rawOffset = raw
	} else if layout != nil {
		if raw, exists := layout["offset"]; exists && raw != nil {
			rawOffset = raw
		}
	}
	if rawOffset != nil {
		arr, ok := rawOffset.([]any)
		if !ok || len(arr) != 2 {
			return color.Slot{}, color.NewBuildError("recipe layout for '%s': offset needs two numbers", rel)
		}
		for i := range 2 {
			v, ok := asFiniteFloat(arr[i])
			if !ok {
				return color.Slot{}, color.NewBuildError("recipe layout for '%s': offset needs two numbers", rel)
			}
			offset[i] = v
		}
	}
	return color.NewSlot(padding, offset)
}

// LoadPalette resolves the theme tile, glyph, and back colors from DMS cache, palette file, or CLI overrides.
func LoadPalette(opts Options, recipe map[string]any, dirs *xdg.Dirs, assets *Assets) (color.Palette, error) {
	palette := make(map[string]string, 3)

	if opts.FromDMS {
		dmsPath := filepath.Join(dirs.CacheHome, "dms", "dms-colors.json")
		raw, err := loadJSONDisk(dmsPath)
		if err != nil {
			return color.Palette{}, err
		}
		data, ok := raw.(map[string]any)
		if !ok {
			return color.Palette{}, color.NewBuildError("%s is not a JSON object", dmsPath)
		}
		mode := opts.Mode
		if mode == "" {
			if m, ok := data["mode"].(string); ok && m != "" {
				mode = m
			} else {
				mode = "dark"
			}
		}
		allColors, _ := data["colors"].(map[string]any)
		modeColors, ok := allColors[mode].(map[string]any)
		if !ok {
			return color.Palette{}, color.NewBuildError("%s has no colors for mode '%s'", dmsPath, mode)
		}
		tokens := make(map[string]string)
		if rawToks, ok := recipe["tokens"].(map[string]any); ok {
			for k, v := range rawToks {
				if s, ok := v.(string); ok {
					tokens[k] = s
				}
			}
		}
		if badge, hasBadge := tokens["badge"]; hasBadge {
			if _, hasTile := tokens["tile"]; !hasTile {
				tokens["tile"] = badge
			}
			delete(tokens, "badge")
		}
		roles := map[string]string{"tile": "primary", "glyph": "on_primary"}
		for k, v := range tokens {
			roles[k] = v
		}
		for _, tok := range []string{"tile", "glyph", "back"} {
			role := roles[tok]
			if role != "" {
				if val, exists := modeColors[role]; exists && val != nil && val != "" {
					s, ok := val.(string)
					if !ok {
						s = fmt.Sprint(val)
					}
					norm, err := color.NormalizeColor(s, fmt.Sprintf("%s: %s", dmsPath, role))
					if err != nil {
						return color.Palette{}, err
					}
					palette[tok] = norm
					continue
				}
			}
			if tok != "back" {
				return color.Palette{}, color.NewBuildError("%s is missing '%s' for mode '%s'", dmsPath, role, mode)
			}
		}
	} else {
		var raw any
		var err error
		var origin string
		if opts.Palette != "" {
			origin = opts.Palette
			raw, err = loadJSONDisk(opts.Palette)
		} else {
			origin = assets.srcDisplayPath("palette.json")
			raw, err = loadJSONFS(assets.SrcFS, "palette.json", origin)
		}
		if err != nil {
			return color.Palette{}, err
		}
		data, ok := raw.(map[string]any)
		if !ok {
			return color.Palette{}, color.NewBuildError("%s is not a JSON object", origin)
		}
		if _, hasTile := data["tile"]; !hasTile {
			if badge, hasBadge := data["badge"]; hasBadge {
				cloned := make(map[string]any, len(data)+1)
				for k, v := range data {
					cloned[k] = v
				}
				cloned["tile"] = badge
				data = cloned
			}
		}
		cliOverrides := map[string]string{"tile": opts.Tile, "glyph": opts.Glyph, "back": opts.Back}
		for _, tok := range []string{"tile", "glyph", "back"} {
			if val, exists := data[tok]; exists {
				s, ok := val.(string)
				if !ok {
					s = fmt.Sprint(val)
				}
				norm, err := color.NormalizeColor(s, fmt.Sprintf("%s: %s", origin, tok))
				if err != nil {
					return color.Palette{}, err
				}
				palette[tok] = norm
			} else if tok != "back" && cliOverrides[tok] == "" {
				return color.Palette{}, color.NewBuildError("%s is missing '%s'", origin, tok)
			}
		}
	}

	for _, pair := range [3][2]string{{"tile", opts.Tile}, {"glyph", opts.Glyph}, {"back", opts.Back}} {
		if pair[1] != "" {
			norm, err := color.NormalizeColor(pair[1], "--"+pair[0])
			if err != nil {
				return color.Palette{}, err
			}
			palette[pair[0]] = norm
		}
	}

	if palette["back"] == "" {
		back, err := color.Darker(palette["tile"])
		if err != nil {
			return color.Palette{}, err
		}
		palette["back"] = back
	}

	return color.Palette{
		Tile:  palette["tile"],
		Glyph: palette["glyph"],
		Back:  palette["back"],
	}, nil
}

// LoadTiles parses and validates a per-app, shell, and dux tile overrides JSON file.
func LoadTiles(path string, palette color.Palette) (color.TilesConfig, error) {
	raw, err := loadJSONDisk(path)
	if err != nil {
		return color.TilesConfig{}, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return color.TilesConfig{}, color.NewBuildError(`%s must be a JSON object; its "apps", if any, an object of icon names`, path)
	}
	rawApps, hasApps := data["apps"]
	var appsMap map[string]any
	if hasApps {
		appsMap, ok = rawApps.(map[string]any)
		if !ok {
			return color.TilesConfig{}, color.NewBuildError(`%s must be a JSON object; its "apps", if any, an object of icon names`, path)
		}
	}
	_, hasShell := data["shell"]
	_, hasDux := data["dux"]
	if !hasApps && !hasShell && !hasDux {
		return color.TilesConfig{}, color.NewBuildError(`%s needs at least one of "apps", "shell" or "dux"`, path)
	}

	out := color.TilesConfig{
		Apps: make(map[string]color.Tile, len(appsMap)),
	}
	for name, rawSpec := range appsMap {
		spec, ok := rawSpec.(map[string]any)
		if !ok {
			return color.TilesConfig{}, color.NewBuildError("%s: apps.%s needs a tile color", path, name)
		}
		tile, err := color.ParseTile(spec, fmt.Sprintf("%s: apps.%s", path, name), palette)
		if err != nil {
			return color.TilesConfig{}, err
		}
		out.Apps[name] = tile
	}

	for _, key := range []string{"shell", "dux"} {
		rawSpec, exists := data[key]
		if !exists {
			continue
		}
		spec, ok := rawSpec.(map[string]any)
		if !ok {
			return color.TilesConfig{}, color.NewBuildError("%s: %s needs a tile color", path, key)
		}
		tile, err := color.ParseTile(spec, fmt.Sprintf("%s: %s", path, key), palette)
		if err != nil {
			return color.TilesConfig{}, err
		}
		tintStr := tile.Tile
		if rawTint, hasTint := spec["tint"]; hasTint {
			s, ok := rawTint.(string)
			if !ok {
				s = fmt.Sprint(rawTint)
			}
			normTint, err := color.NormalizeColor(s, fmt.Sprintf("%s: %s.tint", path, key))
			if err != nil {
				return color.TilesConfig{}, err
			}
			tintStr = normTint
		}
		tile.Tint = tintStr
		tileCopy := tile
		if key == "shell" {
			out.Shell = &tileCopy
		} else {
			out.Dux = &tileCopy
		}
	}
	return out, nil
}

// NormalizeTiles validates and normalizes an in-memory TilesConfig against palette.
func NormalizeTiles(cfg color.TilesConfig, palette color.Palette) (color.TilesConfig, error) {
	out := color.TilesConfig{
		Apps: make(map[string]color.Tile, len(cfg.Apps)),
	}
	for name, tile := range cfg.Apps {
		norm, err := normalizeTile(tile, "tiles.apps."+name, palette, false)
		if err != nil {
			return color.TilesConfig{}, err
		}
		out.Apps[name] = norm
	}
	if cfg.Shell != nil {
		norm, err := normalizeTile(*cfg.Shell, "tiles.shell", palette, true)
		if err != nil {
			return color.TilesConfig{}, err
		}
		out.Shell = &norm
	}
	if cfg.Dux != nil {
		norm, err := normalizeTile(*cfg.Dux, "tiles.dux", palette, true)
		if err != nil {
			return color.TilesConfig{}, err
		}
		out.Dux = &norm
	}
	return out, nil
}

func normalizeTile(tile color.Tile, where string, palette color.Palette, withTint bool) (color.Tile, error) {
	normTile, err := color.NormalizeColor(tile.Tile, where+".tile")
	if err != nil {
		return color.Tile{}, err
	}
	out := color.Tile{
		Tile:     normTile,
		Cutout:   tile.Cutout,
		Glass:    tile.Glass,
		HasGlass: tile.HasGlass,
	}
	glyphSrc := tile.Glyph
	if glyphSrc == "" {
		glyphSrc = palette.Glyph
	}
	normGlyph, err := color.NormalizeColor(glyphSrc, where+".glyph")
	if err != nil {
		return color.Tile{}, err
	}
	out.Glyph = normGlyph

	if tile.Back != "" {
		normBack, err := color.NormalizeColor(tile.Back, where+".back")
		if err != nil {
			return color.Tile{}, err
		}
		out.Back = normBack
	} else {
		defBack, err := color.Darker(normTile)
		if err != nil {
			return color.Tile{}, err
		}
		out.Back = defBack
	}

	if tile.Ring != "" {
		normRing, err := color.NormalizeColor(tile.Ring, where+".ring")
		if err != nil {
			return color.Tile{}, err
		}
		out.Ring = normRing
	}
	if tile.Bare != "" {
		normBare, err := color.NormalizeColor(tile.Bare, where+".bare")
		if err != nil {
			return color.Tile{}, err
		}
		out.Bare = normBare
	}
	if tile.Reach != 0 {
		if math.IsNaN(tile.Reach) || math.IsInf(tile.Reach, 0) || tile.Reach < 0 {
			return color.Tile{}, color.NewBuildError("%s.reach must be a number above 0: %v", where, tile.Reach)
		}
		out.Reach = tile.Reach
	}
	if withTint {
		if tile.Tint != "" {
			normTint, err := color.NormalizeColor(tile.Tint, where+".tint")
			if err != nil {
				return color.Tile{}, err
			}
			out.Tint = normTint
		} else {
			out.Tint = normTile
		}
	}
	return out, nil
}

func truthy(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case float64:
		return val != 0
	case string:
		return val != ""
	default:
		return true
	}
}

func asFiniteFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func asWholeNonNegInt(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || math.Trunc(f) != f {
		return 0, false
	}
	if f > float64(math.MaxInt) {
		return 0, false
	}
	return int(f), true
}

func boolFromRecipe(recipe map[string]any, key string, override *bool) bool {
	if override != nil {
		return *override
	}
	return truthy(recipe[key])
}

// InheritChain trims and dedupes themes and puts hicolor last; a name that cannot sit in Inherits= is an error.
func InheritChain(themes []string) ([]string, error) {
	chain := make([]string, 0, len(themes)+1)
	hasTheme := false
	for _, raw := range themes {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		hasTheme = true
		if name == "hicolor" || slices.Contains(chain, name) {
			continue
		}
		if strings.HasPrefix(name, ".") || strings.ContainsFunc(name, badThemeRune) {
			return nil, color.NewBuildError("cannot inherit %q: not an icon theme directory name", raw)
		}
		chain = append(chain, name)
	}
	if len(themes) > 0 && !hasTheme {
		return nil, color.NewBuildError("inherits needs at least one icon theme directory name")
	}
	return append(chain, "hicolor"), nil
}

// Toolkits split Inherits= on commas, semicolons or spaces.
func badThemeRune(r rune) bool {
	return r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == ',' || r == ';' || r == '=' || r == '"' || unicode.IsSpace(r)
}

// resolveInherits is opts' chain, else the recipe's, else hicolor alone.
func resolveInherits(themes []string, recipe map[string]any) ([]string, error) {
	if len(themes) == 0 {
		themes = recipeStrings(recipe, "inherits", []string{"hicolor"})
	}
	return InheritChain(themes)
}

// DefaultInherits returns the chain a build with opts inherits when opts.Inherits is empty.
func DefaultInherits(opts Options) ([]string, error) {
	assets, err := OpenAssets(opts.Assets, opts.SrcDir)
	if err != nil {
		return nil, err
	}
	_, _, recipe, err := LoadRecipe(assets, opts.Shape)
	if err != nil {
		return nil, err
	}
	return resolveInherits(nil, recipe)
}

func recipeStrings(recipe map[string]any, key string, fallback []string) []string {
	raw, exists := recipe[key]
	if !exists || raw == nil {
		return slices.Clone(fallback)
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		return slices.Clone(fallback)
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		out = append(out, fmt.Sprint(v))
	}
	return out
}
