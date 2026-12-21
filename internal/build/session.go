package build

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/template"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

// Capabilities lists the generator options supported by this build of Dux Icons.
var Capabilities = []string{
	"highlight",
	"own-tile",
	"initials",
	"optical-size",
	"plate-bleed",
	"min-raster",
	"small-sizes",
	"symbolic",
	"folder-colors",
	"app-style-glass",
	"shadow",
	"finish-strength",
	"inherits",
	"shape-none",
}

// BuildResult summarizes a completed Dux Icons build.
type BuildResult struct {
	Fingerprint string
	Files       int
	Links       int
	Warnings    []string
}

// Session caches opened assets, XDG lookups, fingerprint, and icon measurements across source listing and build.
type Session struct {
	opts        Options
	dirs        *xdg.Dirs
	assets      *Assets
	shape       string
	untiled     bool
	recipe      map[string]any
	fit         FitConfig
	fingerprint string
	measures    *Measures
}

// Fingerprint computes the build input digest for opts without running a build.
func Fingerprint(opts Options) (string, error) {
	dirs := xdg.NewDirs(envSliceToMap(opts.Env))
	assets, err := OpenAssets(opts.Assets, opts.SrcDir)
	if err != nil {
		return "", err
	}
	return xdg.Fingerprint(dirs, assets.RawFS, assets.SrcDir)
}

// OpenSession prepares assets, lookups, fingerprint, recipe, and fit options for single-pass listing and building.
func OpenSession(opts Options) (*Session, error) {
	dirs := xdg.NewDirs(envSliceToMap(opts.Env))
	assets, err := OpenAssets(opts.Assets, opts.SrcDir)
	if err != nil {
		return nil, err
	}
	digest, err := xdg.Fingerprint(dirs, assets.RawFS, assets.SrcDir)
	if err != nil {
		return nil, err
	}
	untiled := opts.Shape == color.NoShape
	requested := opts.Shape
	if untiled {
		requested = ""
	}
	_, shape, recipe, err := LoadRecipe(assets, requested)
	if err != nil {
		return nil, err
	}
	fit, err := FitOptions(opts, recipe)
	if err != nil {
		return nil, err
	}
	return &Session{
		opts:        opts,
		dirs:        dirs,
		assets:      assets,
		shape:       shape,
		untiled:     untiled,
		recipe:      recipe,
		fit:         fit,
		fingerprint: digest,
	}, nil
}

// Fingerprint returns the input digest captured when the session opened.
func (s *Session) Fingerprint() string {
	if s == nil {
		return ""
	}
	return s.fingerprint
}

// VendorSources resolves each eligible app icon's source file and warms shared measurement state.
func (s *Session) VendorSources() (map[string]string, error) {
	if s.measures == nil {
		s.measures = NewMeasures(s.dirs, s.assets.SrcFS, nil)
	}
	defer s.measures.Save(false)
	sources, err := vendorSourcesWithMeasures(s.recipe, s.dirs, s.assets, s.fit, s.measures)
	if err != nil {
		return nil, err
	}
	if s.dirs.Lookups != nil {
		s.dirs.Lookups.Save()
	}
	if sources == nil {
		return map[string]string{}, nil
	}
	return maps.Clone(sources), nil
}

// Build renders and publishes the icon theme using optional in-memory tile overrides.
func (s *Session) Build(tilesCfg *color.TilesConfig, stdout, stderr io.Writer) (BuildResult, error) {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	started := time.Now()
	opts := s.opts

	var out string
	if opts.Out != "" {
		absOut, err := filepath.Abs(opts.Out)
		if err != nil {
			return BuildResult{}, color.NewBuildError("invalid --out %s: %v", opts.Out, err)
		}
		out = absOut
	} else {
		out = filepath.Join(s.dirs.DataHome, "icons", DefaultOutName)
	}
	if err := CheckOutDir(out, opts.RootDir); err != nil {
		return BuildResult{}, err
	}

	palette, err := LoadPalette(opts, s.recipe, s.dirs, s.assets)
	if err != nil {
		return BuildResult{}, err
	}

	var (
		tiles    color.TilesConfig
		hasTiles bool
	)
	switch {
	case tilesCfg != nil:
		tiles, err = NormalizeTiles(*tilesCfg, palette)
		hasTiles = true
	case opts.TilesData != nil:
		tiles, err = NormalizeTiles(*opts.TilesData, palette)
		hasTiles = true
	case opts.Tiles != "":
		tiles, err = LoadTiles(opts.Tiles, palette)
		hasTiles = true
	}
	if err != nil {
		return BuildResult{}, err
	}

	appStyle := opts.AppStyle
	if appStyle == "" {
		appStyle, err = RecipeAppStyle(s.recipe)
		if err != nil {
			return BuildResult{}, err
		}
	} else if !slices.Contains(color.AppStyles[:], appStyle) {
		return BuildResult{}, color.NewBuildError("app style must be one of %s: %q", strings.Join(color.AppStyles[:], ", "), appStyle)
	}

	var strength float64
	if opts.FinishStrength != nil {
		strength = *opts.FinishStrength
		if math.IsNaN(strength) || strength < 0 || strength > 100 {
			return BuildResult{}, color.NewBuildError("needs a strength from 0 to 100, not %v", strength)
		}
	} else if rawStrength, exists := s.recipe["finishStrength"]; exists && rawStrength != nil {
		v, ok := asFiniteFloat(rawStrength)
		if !ok || v < 0 || v > 100 {
			return BuildResult{}, color.NewBuildError("recipe 'finishStrength' must be a number from 0 to 100: %v", rawStrength)
		}
		strength = v
	} else {
		strength = color.FinishStrength
	}

	if appStyle == "glass" {
		tiles, err = color.GlassTiles(tiles, palette, strength)
		if err != nil {
			return BuildResult{}, err
		}
	}

	gradient := boolFromRecipe(s.recipe, "gradient", opts.Gradient)
	highlight := boolFromRecipe(s.recipe, "highlight", opts.Highlight)
	shadow := boolFromRecipe(s.recipe, "shadow", opts.Shadow)

	filesStyle := opts.FilesStyle
	if filesStyle == "" {
		if raw, exists := s.recipe["filesStyle"]; exists && raw != nil {
			st, ok := raw.(string)
			if !ok {
				st = fmt.Sprint(raw)
			}
			filesStyle = st
		} else {
			filesStyle = "standard"
		}
	}
	if !slices.Contains(color.FilesStyles[:], filesStyle) {
		return BuildResult{}, color.NewBuildError("recipe 'filesStyle' must be one of %s: %q", strings.Join(color.FilesStyles[:], ", "), filesStyle)
	}

	ownTile := opts.OwnTile
	if ownTile == "" {
		if raw, exists := s.recipe["ownTile"]; exists && raw != nil {
			ot, ok := raw.(string)
			if !ok {
				ot = fmt.Sprint(raw)
			}
			ownTile = ot
		} else {
			ownTile = "theme"
		}
	}
	if !slices.Contains(color.OwnTiles[:], ownTile) {
		return BuildResult{}, color.NewBuildError("recipe 'ownTile' must be one of %s: %q", strings.Join(color.OwnTiles[:], ", "), ownTile)
	}
	if opts.OwnTone != nil && (math.IsNaN(*opts.OwnTone) || *opts.OwnTone < 0 || *opts.OwnTone > 100) {
		return BuildResult{}, color.NewBuildError("needs a lightness from 0 to 100, not %v", *opts.OwnTone)
	}

	monograms := boolFromRecipe(s.recipe, "initials", opts.Initials)

	templates, err := template.NewTemplates(
		s.assets.RootFS,
		s.shape,
		gradient,
		template.WithHighlight(highlight),
		template.WithShadow(shadow),
		template.WithStrength(strength),
	)
	if err != nil {
		return BuildResult{}, err
	}
	baseTmplDoc, err := templates.Get(tileOrPalette(nil, palette))
	if err != nil {
		return BuildResult{}, err
	}

	smallSizes := boolFromRecipe(s.recipe, "smallSizes", opts.SmallSizes)
	var smallTmpl *template.Templates
	if smallSizes {
		smallTmpl, err = template.NewTemplates(s.assets.RootFS, s.shape, false, template.WithFlat(true))
		if err != nil {
			return BuildResult{}, err
		}
	}

	inherits, err := resolveInherits(opts.Inherits, s.recipe)
	if err != nil {
		return BuildResult{}, err
	}
	if outputTheme := filepath.Base(out); slices.Contains(inherits, outputTheme) {
		return BuildResult{}, color.NewBuildError("cannot inherit the output theme %q", outputTheme)
	}
	symbolic := boolFromRecipe(s.recipe, "symbolic", opts.Symbolic)
	folderColors := boolFromRecipe(s.recipe, "folderColors", opts.FolderColors)

	indexTemplate, err := s.assets.readIndexTemplate()
	if err != nil {
		return BuildResult{}, err
	}
	name := IndexName(indexTemplate)
	if opts.Name != nil {
		name = *opts.Name
	}

	theme := NewTheme()
	theme.Untiled = s.untiled
	report := NewReport()
	// Fitting only places art on a tile.
	fit := s.fit
	if s.untiled {
		fit = FitConfig{}
	}
	if isFitStyle(appStyle) && (fit.Optical || fit.Bleed) {
		_ = ink.TileZone(templates.Text(), svg.MarkupOutlines)
	}

	if err := BuildOwn(
		theme, s.recipe, s.assets, baseTmplDoc, palette, report,
		tiles.Shell, templates, filesStyle, appStyle, smallTmpl, opts.OwnTone,
	); err != nil {
		return BuildResult{}, err
	}
	if err := BuildOwnAliases(theme, s.assets, report); err != nil {
		return BuildResult{}, err
	}
	if folderColors {
		if err := BuildFolderColors(theme, s.recipe, s.assets, templates, palette, report, filesStyle); err != nil {
			return BuildResult{}, err
		}
	}
	var autoCutouts *rasterDiskCache
	if opts.AutoCutout && isGlyphStyle(appStyle) {
		autoCutouts = newRasterDiskCache(s.dirs.CacheHome, "cutouts")
	}
	rasterCache := newRasterDiskCache(s.dirs.CacheHome, "rasters")
	if err := buildVendorWithMeasures(
		theme, s.recipe, s.dirs, s.assets, templates, palette, appStyle, report,
		tiles, opts.OwnTone, ownTile, monograms, smallTmpl, symbolic, inherits, fit, s.measures, autoCutouts, rasterCache,
	); err != nil {
		return BuildResult{}, err
	}

	BuildFallbacks(theme, s.dirs, report)
	BuildWindowAliases(theme, s.dirs, inherits, report)
	BuildInherited(theme, s.dirs, inherits, report)

	if len(theme.Paths) > 0 {
		listed := make(map[string]string, len(theme.Paths))
		for iconPath, iconName := range theme.Paths {
			listed[iconPath] = theme.Names[iconName]
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		if err := enc.Encode(listed); err != nil {
			return BuildResult{}, color.NewBuildError("cannot encode %s: %v", PathsFile, err)
		}
		theme.Files[PathsFile] = buf.Bytes()
	}

	index, err := RenderIndex(
		indexTemplate,
		name,
		inherits,
		theme.Contexts(),
		theme.Contexts(SmallDir(color.SmallSizes[0]), SmallDir(color.SmallSizes[1]), SmallDir(color.SmallSizes[2])),
		theme.Contexts(color.Symbolic),
		theme.kdeExtensions,
	)
	if err != nil {
		return BuildResult{}, err
	}

	if err := Publish(out, opts.RootDir, theme, index); err != nil {
		return BuildResult{}, err
	}
	autoCutouts.prune()
	rasterCache.prune()
	if s.dirs.Lookups != nil {
		s.dirs.Lookups.Save()
	}
	elapsed := time.Since(started).Seconds()

	for _, warning := range report.Warnings {
		fmt.Fprintf(stderr, "%s: warning: %s\n", Product, warning)
	}
	fmt.Fprintf(stdout, "%s: published '%s' to %s\n", Product, name, out)
	for _, line := range Summarize(report, opts.Verbose) {
		fmt.Fprintf(stdout, "  %s\n", line)
	}

	var extra strings.Builder
	if hasTiles {
		fmt.Fprintf(&extra, " tiles=%d", report.Get("tiles"))
	}
	if tiles.Shell != nil {
		fmt.Fprintf(&extra, " shell=%d", report.Get("tiles-shell"))
	}
	if tiles.Dux != nil {
		fmt.Fprintf(&extra, " dux=%d", report.Get("tiles-dux"))
	}
	for _, key := range []string{"ring", "reach"} {
		if n := report.Get("tiles-" + key); n > 0 {
			fmt.Fprintf(&extra, " %s=%d", key, n)
		}
	}
	if opts.OwnTone != nil {
		fmt.Fprintf(&extra, " own-tone=%s", color.Fmt(*opts.OwnTone, 2))
	}
	if highlight {
		extra.WriteString(" highlight=yes")
	}
	if shadow {
		extra.WriteString(" shadow=yes")
	}
	if strength != color.FinishStrength {
		fmt.Fprintf(&extra, " finish-strength=%s", color.Fmt(strength))
	}
	shapeLabel := s.shape
	if s.untiled {
		shapeLabel = color.NoShape
	}
	gradLabel := "no"
	if gradient {
		gradLabel = "yes"
	}
	fmt.Fprintf(
		stdout,
		"  palette: tile=%s glyph=%s back=%s apps=%s shape=%s gradient=%s files=%s%s\n",
		palette.Tile, palette.Glyph, palette.Back, appStyle, shapeLabel, gradLabel, filesStyle, extra.String(),
	)
	fmt.Fprintf(stdout, "  %d files, %d symlinks, built in %.2fs\n", len(theme.Files), len(theme.Links), elapsed)
	fmt.Fprintf(stdout, "  fingerprint: %s\n", s.fingerprint)

	return BuildResult{
		Fingerprint: s.fingerprint,
		Files:       len(theme.Files),
		Links:       len(theme.Links),
		Warnings:    slices.Clone(report.Warnings),
	}, nil
}
