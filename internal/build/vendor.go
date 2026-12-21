package build

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/template"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

var (
	symbolicRefused = map[string]bool{
		"mask": true, "clipPath": true, "filter": true, "pattern": true,
		"image": true, "text": true, "foreignObject": true, "switch": true,
	}
	symbolicOtherCSSRE  = regexp.MustCompile(`(?i)fill\s*:\s*none|(?:clip-path|mask|filter)\s*:`)
	symbolicStrokeCSSRE = regexp.MustCompile(`(?i)stroke\s*:\s*`)
	artPlateRE          = regexp.MustCompile(`<[A-Za-z][^<>]*\sdata-dux-plate="true"[^<>]*/>`)
	artPlateFillRE      = regexp.MustCompile(`fill="[^"]*"`)
)

func hasSymbolicRefusedCSS(css string) bool {
	if symbolicOtherCSSRE.MatchString(css) {
		return true
	}
	for _, loc := range symbolicStrokeCSSRE.FindAllStringIndex(css, -1) {
		tail := css[loc[1]:]
		if len(tail) < 4 || !strings.EqualFold(tail[:4], "none") {
			return true
		}
	}
	return false
}

// adaptArtPlate redraws a marked replacement-art plate with the active tile shape.
func adaptArtPlate(content string, templates *template.Templates) string {
	if templates == nil {
		return content
	}
	marked := artPlateRE.FindString(content)
	if marked == "" {
		return content
	}
	fill := artPlateFillRE.FindString(marked)
	if fill == "" {
		return content
	}
	var shapes strings.Builder
	for _, shape := range template.TileShapeRE.FindAllString(templates.Text(), -1) {
		shapes.WriteString(strings.ReplaceAll(shape, `fill="@tile"`, fill))
	}
	if shapes.Len() == 0 {
		return content
	}
	return strings.Replace(content, marked, shapes.String(), 1)
}

// VendorContents loads sf once and renders it as inline SVG or raster markup for each slot in slots.
func VendorContents(srcFS fs.FS, pngChecks *PNGChecks, sf sourceFile, slots []color.Slot) (string, []string, error) {
	kind, emit, err := prepareVendorContents(srcFS, pngChecks, nil, false, sf, slots)
	if err != nil {
		return "", nil, err
	}
	markups, err := emit()
	return kind, markups, err
}

// prepareVendorContents checks the source while deferring raster scaling and
// embedding until the caller knows the art will be emitted.
func prepareVendorContents(
	srcFS fs.FS,
	pngChecks *PNGChecks,
	rasterCache *rasterDiskCache,
	downsample bool,
	sf sourceFile,
	slots []color.Slot,
) (string, func() ([]string, error), error) {
	var entry rasterCacheEntry
	if downsample && rasterCache != nil && isCacheableRasterExt(sf.DiskPath) {
		entry = rasterCache.entry(sf.DiskPath, embedRasterVersion)
		cached, w, h, hit := cachedEmbedRaster(entry, pngChecks)
		if len(cached) > 0 {
			return "raster", func() ([]string, error) {
				rasterCache.use(entry)
				return rasterMarkups("image/png", cached, w, h, slots)
			}, nil
		}
		if entry.source != "" {
			sf.DiskPath = entry.source
		}
		if hit {
			downsample = false
		}
	}
	data, err := readSourceBytes(srcFS, sf)
	if err != nil {
		return "", nil, err
	}
	kind := raster.Sniff(data)
	if kind == "svg" {
		root, err := svg.ParseSVG(data)
		if err != nil {
			return "", nil, err
		}
		markups, err := svg.InlineSVGSlots(root, slots, true)
		if err != nil {
			return "", nil, err
		}
		return "svg", func() ([]string, error) { return markups, nil }, nil
	}

	var (
		mime string
		w, h int
	)
	switch kind {
	case "png":
		mime = "image/png"
		w, h, err = checkPNGBytes(pngChecks, data)
	case "jpeg":
		mime = "image/jpeg"
		w, h, err = raster.JPEGSize(data)
	case "xpm":
		mime = "image/png"
		data, w, h, err = raster.XPMToPNG(data)
		kind = "png"
		entry = rasterCacheEntry{}
	default:
		return "", nil, color.NewSkip("unsupported-format")
	}
	if err != nil {
		return "", nil, err
	}
	return "raster", func() ([]string, error) {
		rasterCache.use(entry)
		if downsample && max(w, h) > raster.EmbedRasterSide {
			if m, out, ow, oh, ok := downsampleEmbedRaster(entry, kind, data, pngChecks); ok {
				return rasterMarkups(m, out, ow, oh, slots)
			}
		}
		return rasterMarkups(mime, data, w, h, slots)
	}, nil
}

func rasterMarkups(mime string, data []byte, w, h int, slots []color.Slot) ([]string, error) {
	markups := make([]string, len(slots))
	for i, slot := range slots {
		m, err := raster.ImageMarkup(mime, data, w, h, slot)
		if err != nil {
			return nil, err
		}
		markups[i] = m
	}
	return markups, nil
}

// VendorContent loads sf and renders it into a single slot.
func VendorContent(srcFS fs.FS, pngChecks *PNGChecks, sf sourceFile, slot color.Slot) (string, string, error) {
	kind, markups, err := VendorContents(srcFS, pngChecks, sf, []color.Slot{slot})
	if err != nil {
		return "", "", err
	}
	return kind, markups[0], nil
}

func readSVG(srcFS fs.FS, sf sourceFile) (*svg.Element, error) {
	data, err := readSourceBytes(srcFS, sf)
	if err != nil {
		return nil, err
	}
	if raster.Sniff(data) != "svg" {
		return nil, color.NewSkip("not-svg")
	}
	root, err := svg.ParseSVG(data)
	if err != nil {
		return nil, err
	}
	return svg.NormalizeContextPaint(root), nil
}

type loadedVendor struct {
	kind       string
	content    string
	bare       string
	emitRaster func() ([]string, error)
}

type likelySource struct {
	Name   string
	Source sourceFile
}

func sortedRecordIcons(record *xdg.AppRecord) []string {
	icons := append([]string(nil), record.Icons...)
	sort.Slice(icons, func(i, j int) bool {
		pi, pj := xdg.IsIconPath(icons[i]), xdg.IsIconPath(icons[j])
		if pi != pj {
			return !pi
		}
		return icons[i] < icons[j]
	})
	return icons
}

func resolveVendorSource(
	name string,
	record *xdg.AppRecord,
	icons *xdg.VendorIcons,
	assets *Assets,
	taken bool,
	load func(sourceFile) (loadedVendor, error),
) (sourceFile, loadedVendor, error) {
	if !color.NameRE.MatchString(name) {
		return sourceFile{}, loadedVendor{}, color.NewSkip("bad-name")
	}
	if taken {
		return sourceFile{}, loadedVendor{}, color.NewSkip("own-icon")
	}

	var candidates []func() (sourceFile, error)
	if artSF, ok := assets.artOverride(name); ok {
		candidates = append(candidates, func() (sourceFile, error) {
			return artSF, nil
		})
	}
	for _, iconVal := range sortedRecordIcons(record) {
		val := iconVal
		candidates = append(candidates, func() (sourceFile, error) {
			p, err := icons.Resolve(val)
			if err != nil {
				return sourceFile{}, err
			}
			return sourceFile{DiskPath: p}, nil
		})
	}

	var firstSkip error
	for _, getCandidate := range candidates {
		sf, err := getCandidate()
		if err != nil {
			if _, ok := color.SkipReason(err); ok {
				if firstSkip == nil {
					firstSkip = err
				}
				continue
			}
			return sourceFile{}, loadedVendor{}, err
		}
		loaded, err := load(sf)
		if err != nil {
			if _, ok := color.SkipReason(err); ok {
				if firstSkip == nil {
					firstSkip = err
				}
				continue
			}
			return sourceFile{}, loadedVendor{}, err
		}
		return sf, loaded, nil
	}
	if firstSkip != nil {
		return sourceFile{}, loadedVendor{}, firstSkip
	}
	return sourceFile{}, loadedVendor{}, color.NewSkip("not-found")
}

// LikelySources predicts the source file each non-own app icon will use in build order for cache prefetching.
func LikelySources(wanted map[string]*xdg.AppRecord, icons *xdg.VendorIcons, assets *Assets, taken map[string]string) []likelySource {
	names := make([]string, 0, len(wanted))
	for name := range wanted {
		names = append(names, name)
	}
	sort.Strings(names)

	var found []likelySource
	for _, name := range names {
		if _, exists := taken[name]; strings.HasPrefix(name, color.OurApps) || exists {
			continue
		}
		if artSF, ok := assets.artOverride(name); ok {
			found = append(found, likelySource{Name: name, Source: artSF})
			continue
		}
		for _, iconVal := range sortedRecordIcons(wanted[name]) {
			if p, err := icons.Resolve(iconVal); err == nil {
				found = append(found, likelySource{Name: name, Source: sourceFile{DiskPath: p}})
				break
			}
		}
	}
	return found
}

func upgradeSource(
	name string,
	record *xdg.AppRecord,
	sf sourceFile,
	loaded loadedVendor,
	icons *xdg.VendorIcons,
	minimum int,
	load func(sourceFile) (loadedVendor, error),
) (sourceFile, loadedVendor, bool, error) {
	if minimum <= 0 || sf.FromArt || sf.DiskPath == "" {
		return sf, loaded, false, nil
	}
	side, ok := raster.RasterSide(sf.DiskPath)
	if !ok || side >= minimum {
		return sf, loaded, false, nil
	}
	betterPath, ok := icons.Scalable(xdg.GlyphNames(name, record))
	if !ok {
		return sf, loaded, false, nil
	}
	betterSF := sourceFile{DiskPath: betterPath}
	betterLoaded, err := load(betterSF)
	if err != nil {
		if _, isSkip := color.SkipReason(err); isSkip {
			return sf, loaded, false, nil
		}
		return sourceFile{}, loadedVendor{}, false, err
	}
	return betterSF, betterLoaded, true, nil
}

// MonogramLetter picks the uppercase initial letter/digit from desktop entry Names or falls back to icon name.
func MonogramLetter(name string, record *xdg.AppRecord) string {
	var keys []string
	for k := range record.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var firsts []rune
	counts := make(map[rune]int)
	for _, k := range keys {
		for _, r := range record.Labels[k] {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				u := unicode.ToUpper(r)
				firsts = append(firsts, u)
				counts[u]++
				break
			}
		}
	}
	if len(firsts) > 0 {
		best := firsts[0]
		bestCount := counts[best]
		for _, r := range firsts[1:] {
			if counts[r] > bestCount {
				best = r
				bestCount = counts[r]
			}
		}
		return string(best)
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

// MonogramMarkup renders a centered bold sans letter spanning size of the 64x64 canvas.
func MonogramMarkup(letter, fill string, size float64) string {
	if size == 0 {
		size = color.MonogramSize
	}
	capHeight := color.Canvas * size
	return fmt.Sprintf(
		`<text x="%s" y="%s" fill="%s" font-family="sans-serif" font-size="%s" font-weight="bold" text-anchor="middle">%s</text>`,
		color.Fmt(color.Canvas/2.0),
		color.Fmt((color.Canvas+capHeight)/2.0),
		fill,
		color.Fmt(capHeight/color.MonogramCap),
		color.EscText(letter),
	)
}

func appGlyph(
	name string,
	record *xdg.AppRecord,
	sf sourceFile,
	sourceKind string,
	srcFS fs.FS,
	glyphs *xdg.Glyphs,
	tile color.Tile,
	palette color.Palette,
	monogram *string,
	scale float64,
	measures *Measures,
	autoCutouts *rasterDiskCache,
) (string, string, string, error) {
	glyphColor := tile.Glyph
	bareColor := palette.Tile
	if tile.Bare != "" {
		bareColor = tile.Bare
	}

	drawn := func(root *svg.Element, alphaRow [5]float64) (string, string, error) {
		markups, err := svg.FitGlyphSizes(root, []float64{color.GlyphSize * scale, color.BareGlyphSize}, true)
		if err != nil {
			return "", "", err
		}
		w1, err := color.GlyphWrap(markups[0], glyphColor, alphaRow)
		if err != nil {
			return "", "", err
		}
		w2, err := color.GlyphWrap(markups[1], bareColor, alphaRow)
		if err != nil {
			return "", "", err
		}
		return w1, w2, nil
	}

	names := xdg.GlyphNames(name, record)

	tryGlyphSF := func(stage string, candidate sourceFile, ok bool) (string, string, string, bool, error) {
		if !ok {
			return "", "", "", false, nil
		}
		root, err := readSVG(srcFS, candidate)
		if err != nil {
			if _, isSkip := color.SkipReason(err); isSkip {
				return "", "", "", false, nil
			}
			return "", "", "", false, err
		}
		fg, bg, err := drawn(svg.CleanSymbolic(root), color.SolidAlpha)
		if err != nil {
			if _, isSkip := color.SkipReason(err); isSkip {
				return "", "", "", false, nil
			}
			return "", "", "", false, err
		}
		return stage, fg, bg, true, nil
	}

	if strings.HasPrefix(name, color.OurApps) {
		ownRel, ownOK := glyphs.Own(name)
		if st, fg, bg, hit, err := tryGlyphSF("own", sourceFile{SrcRel: ownRel}, ownOK); err != nil {
			return "", "", "", err
		} else if hit {
			return st, fg, bg, nil
		}
	}

	curatedRel, cerr := glyphs.Curated(names)
	if cerr != nil {
		return "", "", "", cerr
	}
	if st, fg, bg, hit, err := tryGlyphSF("curated", sourceFile{SrcRel: curatedRel}, curatedRel != ""); err != nil {
		return "", "", "", err
	} else if hit {
		return st, fg, bg, nil
	}

	var symSF sourceFile
	var symOK bool
	if sourceKind == "svg" && strings.HasSuffix(sf.baseName(), xdg.SymbolicSuffix) {
		symSF, symOK = sf, true
	} else if symPath, ok := glyphs.Symbolic(names); ok {
		symSF, symOK = sourceFile{DiskPath: symPath}, true
	}
	if st, fg, bg, hit, err := tryGlyphSF("symbolic", symSF, symOK); err != nil {
		return "", "", "", err
	} else if hit {
		return st, fg, bg, nil
	}

	if themedPath, ok := glyphs.ThemeSymbolic(names); ok {
		if st, fg, bg, hit, err := tryGlyphSF("theme-symbolic", sourceFile{DiskPath: themedPath}, true); err != nil {
			return "", "", "", err
		} else if hit {
			return st, fg, bg, nil
		}
	}

	if monogram != nil {
		return "monogram",
			MonogramMarkup(*monogram, glyphColor, color.MonogramSize),
			MonogramMarkup(*monogram, bareColor, color.MonogramSize*color.BareGlyphSize/color.GlyphSize),
			nil
	}

	var source *svg.Element
	if sourceKind == "svg" {
		var err error
		source, err = readSVG(srcFS, sf)
		if _, skip := color.SkipReason(err); err != nil && !skip {
			return "", "", "", err
		}
	}
	if source != nil {
		stripped, err := svg.StripSVGPlate(source)
		if _, skip := color.SkipReason(err); err != nil && !skip {
			return "", "", "", err
		}
		if stripped {
			fg, bg, err := drawn(source, color.SolidAlpha)
			if err == nil {
				return "plate", fg, bg, nil
			}
			if _, skip := color.SkipReason(err); !skip {
				return "", "", "", err
			}
			// A rejected stripped glyph must fall back to the complete SVG.
			source, err = readSVG(srcFS, sf)
			if _, skip := color.SkipReason(err); err != nil && !skip {
				return "", "", "", err
			}
		}
	}

	// Guessed glyphs below are kept only when they read; the rest fall back to tinted art.
	if autoCutouts != nil && tile.Cutout == "" && sourceKind == "raster" {
		if data, dims := autoCutout(autoCutouts, sf.DiskPath, measures.PNGChecker()); len(data) > 0 {
			mask := svg.NewCutoutMask(data, dims[0], dims[1])
			return "cutout", mask.Markup(color.GlyphSize, glyphColor), mask.Markup(color.BareGlyphSize, bareColor), nil
		}
	}
	if tile.Cutout != "" {
		if mask, ok := measures.cutoutMask(tile.Cutout); ok {
			return "cutout", mask.Markup(color.GlyphSize, glyphColor), mask.Markup(color.BareGlyphSize, bareColor), nil
		}
	}

	if source != nil {
		guess, err := measures.glyphGuess(sf, source, color.GlyphSize*scale)
		if err != nil {
			if _, isSkip := color.SkipReason(err); !isSkip {
				return "", "", "", err
			}
		} else if guess.Readable {
			fg, bg, derr := drawn(source, guess.Row)
			if derr == nil {
				return guess.Stage, fg, bg, nil
			}
			if _, isSkip := color.SkipReason(derr); !isSkip {
				return "", "", "", derr
			}
		}
	}

	return "tinted", "", "", nil
}

// legible keeps a glyph that could not be measured, as before the check existed.
func legible(l ink.Legibility, measured bool) bool {
	return !measured || l.Readable()
}

func isFitStyle(style string) bool {
	for _, s := range ink.FitStyles {
		if style == s {
			return true
		}
	}
	return false
}

type builtGlyphApp struct {
	name      string
	record    *xdg.AppRecord
	source    sourceFile
	hasSource bool
}

// BuildVendor processes all installed desktop app icons into theme and records counts/skips/fits/stages.
func BuildVendor(
	theme *Theme,
	recipe map[string]any,
	dirs *xdg.Dirs,
	assets *Assets,
	templates *template.Templates,
	palette color.Palette,
	appStyle string,
	report *Report,
	tiles color.TilesConfig,
	ownTone *float64,
	ownTile string,
	monograms bool,
	small *template.Templates,
	symbolic bool,
	fit FitConfig,
) error {
	inherits, err := resolveInherits(nil, recipe)
	if err != nil {
		return err
	}
	var rasterCache *rasterDiskCache
	if dirs != nil {
		rasterCache = newRasterDiskCache(dirs.CacheHome, "rasters")
	}
	return buildVendorWithMeasures(
		theme, recipe, dirs, assets, templates, palette, appStyle, report,
		tiles, ownTone, ownTile, monograms, small, symbolic, inherits, fit, nil, nil, rasterCache,
	)
}

func buildVendorWithMeasures(
	theme *Theme,
	recipe map[string]any,
	dirs *xdg.Dirs,
	assets *Assets,
	templates *template.Templates,
	palette color.Palette,
	appStyle string,
	report *Report,
	tiles color.TilesConfig,
	ownTone *float64,
	ownTile string,
	monograms bool,
	small *template.Templates,
	symbolic bool,
	inherits []string,
	fit FitConfig,
	existingMeasures *Measures,
	autoCutouts, rasterCache *rasterDiskCache,
) error {
	if ownTile == "" {
		ownTile = "theme"
	}
	fitting := isFitStyle(appStyle) && (fit.Optical || fit.Bleed)
	var wantsSlice []string
	if appStyle == "tinted" {
		wantsSlice = append(wantsSlice, "tones")
	}
	if fitting {
		wantsSlice = append(wantsSlice, "ink")
	}
	if small != nil {
		wantsSlice = append(wantsSlice, "small")
	}
	measures := existingMeasures
	if measures == nil {
		measures = NewMeasures(dirs, assets.SrcFS, wantsSlice)
	} else {
		measures.SetWants(wantsSlice)
	}

	themes := recipeStrings(recipe, "vendorThemes", nil)
	icons := xdg.NewVendorIcons(dirs, themes)
	glyphs := xdg.NewGlyphs(assets.SrcFS, dirs)
	contrast := 1.0
	if c, ok := asFiniteFloat(recipe["monoContrast"]); ok {
		contrast = c
	}

	wanted := xdg.VendorApps(dirs, icons, report.XDGReport(), monograms)
	apps, dux := tiles.Apps, tiles.Dux

	inked := func(tile *color.Tile) bool {
		bleeds := fit.Bleed && appStyle == "color" && tile != nil && tile.Ring == ""
		return fitting && (bleeds || (fit.Optical && (tile == nil || tile.Reach == 0)))
	}

	glyphStyle := isGlyphStyle(appStyle)
	needMeasurePrefetch := isFitStyle(appStyle) && len(wantsSlice) > 0
	needEmbedPrefetch := rasterCache != nil && !glyphStyle && fit.MinRaster == 0
	if needMeasurePrefetch || needEmbedPrefetch || autoCutouts != nil {
		likely := LikelySources(wanted, icons, assets, theme.Names)
		if autoCutouts != nil {
			prefetchAutoCutouts(autoCutouts, likely, apps)
		}
		if needEmbedPrefetch {
			prefetchEmbedRasters(rasterCache, likely, measures.PNGChecker())
		}
		if needMeasurePrefetch {
			items := make([]PrefetchItem, 0, len(likely))
			for _, cand := range likely {
				itemWants := make(map[string]bool, 3)
				if appStyle == "tinted" {
					itemWants["tones"] = true
				}
				if small != nil {
					itemWants["small"] = true
				}
				var appTile *color.Tile
				if t, ok := apps[cand.Name]; ok {
					tc := t
					appTile = &tc
				}
				if inked(appTile) {
					itemWants["ink"] = true
				}
				items = append(items, PrefetchItem{Source: cand.Source, Wants: itemWants})
			}
			measures.Prefetch(items)
		}
	}

	tint := palette.Tile
	if dux != nil {
		tint = dux.Tint
		if tint == "" {
			tint = dux.Tile
		}
	}
	ownDeep := ownTile == "deep" || (ownTile == "auto" && (len(apps) > 0 || dux != nil))

	fullSlot := color.Slot{Size: color.Canvas}
	names := make([]string, 0, len(wanted))
	for name := range wanted {
		names = append(names, name)
	}
	sort.Strings(names)

	var pendingAliases []aliasPair
	var glyphApps []builtGlyphApp

	for _, name := range names {
		record := wanted[name]
		report.Add("vendor-icons")
		artScale, err := AppArtScale(name, recipe)
		if err != nil {
			return err
		}

		var nameSlot *color.Slot
		load := func(sf sourceFile) (loadedVendor, error) {
			slot, err := LayoutFor("apps", name, recipe, false)
			if err != nil {
				return loadedVendor{}, err
			}
			nameSlot = &slot
			kind, emit, err := prepareVendorContents(assets.SrcFS, measures.PNGChecker(), rasterCache, true, sf, []color.Slot{slot, fullSlot})
			if err != nil {
				return loadedVendor{}, err
			}
			if kind == "raster" {
				return loadedVendor{kind: kind, emitRaster: emit}, nil
			}
			markups, err := emit()
			if err != nil {
				return loadedVendor{}, err
			}
			if sf.FromArt {
				markups[0] = adaptArtPlate(markups[0], templates)
			}
			return loadedVendor{kind: kind, content: markups[0], bare: markups[1]}, nil
		}

		_, taken := theme.Names[name]
		sf, loaded, err := resolveVendorSource(name, record, icons, assets, taken, load)
		hasSource := err == nil
		if err != nil {
			if reason, isSkip := color.SkipReason(err); isSkip {
				report.Skip("vendor", reason, name)
				if reason == "bad-name" || reason == "own-icon" {
					continue
				}
				if !monograms {
					glyphApps = append(glyphApps, builtGlyphApp{name: name, record: record})
					continue
				}
				loaded = loadedVendor{kind: "monogram"}
			} else {
				return err
			}
		} else {
			var upgraded bool
			sf, loaded, upgraded, err = upgradeSource(name, record, sf, loaded, icons, fit.MinRaster, load)
			if err != nil {
				return err
			}
			if upgraded {
				report.AddFit("min-raster", name)
			}
		}

		kind, content, bare := loaded.kind, loaded.content, loaded.bare
		var letter *string
		if kind == "monogram" {
			l := MonogramLetter(name, record)
			letter = &l
		}

		ours := strings.HasPrefix(name, color.OurApps)
		var tile *color.Tile
		if ours {
			tile = dux
		} else if t, ok := apps[name]; ok {
			tc := t
			tile = &tc
		}
		how := "none"

		var tiled color.Tile
		if tile != nil {
			tiled = *tile
		} else if isGlyphStyle(appStyle) && tiles.Shell != nil {
			tiled = *tiles.Shell
		} else {
			tiled = tileOrPalette(nil, palette)
		}

		var (
			stage       string
			measuredInk *ink.Ink
			slot        color.Slot
			haveSlot    bool
		)
		getSlot := func() (color.Slot, error) {
			if haveSlot {
				return slot, nil
			}
			if nameSlot != nil {
				slot = *nameSlot
				haveSlot = true
				return slot, nil
			}
			var lerr error
			slot, lerr = LayoutFor("apps", name, recipe, false)
			if lerr == nil {
				haveSlot = true
			}
			return slot, lerr
		}

		if glyphStyle {
			var fg, bg string
			stage, fg, bg, err = appGlyph(
				name, record, sf, kind, assets.SrcFS, glyphs, tiled, palette, letter, artScale, measures, autoCutouts,
			)
			if err != nil {
				return err
			}
			if stage != "tinted" {
				content, bare = fg, bg
			}
			report.Stage(stage, name)
		}
		if loaded.emitRaster != nil && (!glyphStyle || stage == "tinted") {
			markups, err := loaded.emitRaster()
			if err != nil {
				return err
			}
			content, bare = markups[0], markups[1]
		}
		if !glyphStyle && letter != nil {
			fgColor, err := color.Contrasting(tiled.Glyph, []string{tiled.Tile})
			if err != nil {
				return err
			}
			content = MonogramMarkup(*letter, fgColor, color.MonogramSize)
			offColor, err := color.Contrasting(palette.Tile, []string{palette.Glyph})
			if err != nil {
				return err
			}
			bare = MonogramMarkup(*letter, offColor, color.MonogramSize*color.BareGlyphSize/color.GlyphSize)
		} else if !glyphStyle && !ours && isFitStyle(appStyle) {
			if inked(tile) {
				measuredInk = measures.Ink(sf)
			}
			s, err := getSlot()
			if err != nil {
				return err
			}
			var markFn func() (string, *ink.Ink, bool)
			if kind == "svg" {
				sfCopy := sf
				slotCopy := s
				markFn = func() (string, *ink.Ink, bool) {
					drop, aloneInk, ok := measures.Mark(sfCopy)
					if !ok {
						return "", nil, false
					}
					root, err := readSVG(assets.SrcFS, sfCopy)
					if err != nil {
						return "", nil, false
					}
					dropped, err := svg.DropElements(root, drop)
					if err != nil {
						return "", nil, false
					}
					parts, err := svg.InlineSVGSlots(dropped, []color.Slot{slotCopy}, true)
					if err != nil || len(parts) == 0 {
						return "", nil, false
					}
					return parts[0], aloneInk, true
				}
			}
			zone := ink.TileZone(templates.Text(), svg.MarkupOutlines)
			content, how = ink.FitVendor(content, measuredInk, s, tile, templates, zone, appStyle, fit.Optical, fit.Bleed, markFn)
			if artScale != 1 {
				content = template.Grow(content, artScale)
			}
			if how != "none" {
				report.AddFit(how, name)
			}
		} else if !glyphStyle && tile != nil && tile.Reach > 0 {
			s, err := getSlot()
			if err != nil {
				return err
			}
			content = template.Grow(content, template.ReachScale(tile.Reach, s, templates.Inset(), tile.Ring != ""))
		}

		var levelsPtr *[3]float64
		if (appStyle == "tinted" || stage == "tinted") && letter == nil {
			grad := templates.Gradient() && tiled.Reach == 0
			var wants []map[string]bool
			under := palette
			if stage == "tinted" {
				// A glyph style's own fallback: its bare copy keeps the style's bare color.
				wants = append(wants, map[string]bool{"tones": true})
				if tiled.Bare != "" {
					under.Tile = tiled.Bare
				}
				if appStyle == "monochrome" || appStyle == "glass" {
					bareLCH, err := color.LCHOf(under.Tile)
					if err != nil {
						return err
					}
					glyphLCH, err := color.LCHOf(under.Glyph)
					if err != nil {
						return err
					}
					if appStyle == "monochrome" && tiled.Bare == "" {
						bareLCH[1] = 0
						under.Tile = color.LCH(bareLCH[0], 0, bareLCH[2])
					}
					under.Glyph = color.LCH(glyphLCH[0], bareLCH[1], bareLCH[2])
				}
			}
			bleed := false
			if lv, full, ok := measures.Tones(sf, wants...); ok {
				levelsPtr, bleed = &lv, full
			}
			content, bare, err = color.TintVendor(content, bare, levelsPtr, bleed, tiled, under, contrast, grad, templates.Tones())
			if err != nil {
				return err
			}
		} else if appStyle == "color" && ours && ownDeep {
			if ownTone != nil {
				content, err = color.Retone(content, tint, *ownTone)
			} else {
				content, err = color.Retone(content, tint)
			}
			if err != nil {
				return err
			}
			deep, err := color.DeepTile(tiled)
			if err != nil {
				return err
			}
			tiled, err = color.ClearEdge(deep, content)
			if err != nil {
				return err
			}
			bare, err = color.RetoneBare(bare, palette.Tile)
			if err != nil {
				return err
			}
		} else if appStyle == "color" && ours {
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
		}

		tiny := ""
		if small != nil {
			var scale float64
			if isGlyphStyle(appStyle) && stage != "tinted" {
				scale = template.SmallScale(color.GlyphSize, small.Inset(), true)
			} else if !isGlyphStyle(appStyle) && (how == "bleed" || how == "mark" || (tile != nil && tile.Reach > 0)) {
				scale = 1.0
			} else {
				s, err := getSlot()
				if err != nil {
					return err
				}
				scale = template.SmallScale(s.Size/color.Canvas, small.Inset(), false)
				if how == "optical" || how == "plate" {
					zone := ink.TileZone(small.Text(), svg.MarkupOutlines)
					_, _, _, outline := ink.OpticalFit(measuredInk, s, tile, zone)
					if artScale != 1 {
						for i, p := range outline {
							outline[i] = ink.Point{
								color.Canvas/2 + artScale*(p[0]-color.Canvas/2),
								color.Canvas/2 + artScale*(p[1]-color.Canvas/2),
							}
						}
					}
					scale = ink.SmallGrowth(outline, zone, tile != nil && tile.Ring != "", scale)
				}
			}
			drawn := content
			if kind == "raster" && isGlyphStyle(appStyle) && stage == "tinted" {
				if smallData := measures.Small(sf, false, levelsPtr); smallData != nil {
					drawn = raster.SwapSmallRaster(content, smallData)
				}
			} else if kind == "raster" && !isGlyphStyle(appStyle) {
				if smallData := measures.Small(sf, !ours, levelsPtr); smallData != nil {
					drawn = raster.SwapSmallRaster(content, smallData)
				}
			}
			smallDoc, err := small.Get(tiled)
			if err != nil {
				return err
			}
			tiny = template.Assemble(smallDoc, template.Grow(drawn, scale))
			report.Add("small")
		}

		tmplDoc, err := templates.Get(tiled)
		if err != nil {
			return err
		}
		theme.AddIcon("apps", name, template.Assemble(tmplDoc, content), bare, tiny)
		glyphApps = append(glyphApps, builtGlyphApp{name: name, record: record, source: sf, hasSource: hasSource})
		for _, iconVal := range record.Icons {
			if xdg.IsIconPath(iconVal) {
				theme.Paths[iconVal] = name
			}
		}
		report.Add("vendor-" + kind)
		if letter != nil && (!isGlyphStyle(appStyle) || stage == "monogram") {
			report.Monograms = append(report.Monograms, name)
		}
		if hasSource && sf.FromArt {
			report.Add("vendor-art")
		}
		if tile != nil {
			if ours {
				report.Add("tiles-dux")
			} else {
				report.Add("tiles")
			}
			reportTile(report, *tile)
		}
		for _, alias := range record.Aliases {
			pendingAliases = append(pendingAliases, aliasPair{alias: alias, target: name})
		}
		for _, window := range record.Windows {
			if strings.HasSuffix(window, "-symbolic") {
				continue
			}
			// hicolor and pixmaps already answer this name, maybe with another app's icon.
			if icons.Inherited(window) {
				report.Skip("window", "inherited", window)
				continue
			}
			theme.windows = append(theme.windows, aliasPair{alias: window, target: name})
		}
	}

	sort.Slice(pendingAliases, func(i, j int) bool {
		if pendingAliases[i].alias != pendingAliases[j].alias {
			return pendingAliases[i].alias < pendingAliases[j].alias
		}
		return pendingAliases[i].target < pendingAliases[j].target
	})
	for _, pair := range pendingAliases {
		if theme.AddAlias(pair.alias, pair.target, "") {
			report.Add("alias-desktop")
		}
	}

	if symbolic {
		reserved := make(map[string]bool, len(wanted))
		for name, record := range wanted {
			reserved[name] = true
			for _, alias := range record.Aliases {
				reserved[alias] = true
			}
		}
		shadows := xdg.SymbolicShadows(dirs, inherits)
		if err := BuildAppSymbolics(theme, assets.SrcFS, glyphApps, glyphs, shadows, reserved, report); err != nil {
			return err
		}
	}

	measures.Save(fitting || appStyle == "tinted")
	return nil
}

func symbolicShape(shape svg.Shape) (string, error) {
	filled, stroked := svg.Paints(shape.State)
	if stroked {
		return "", color.NewSkip("symbolic-stroke")
	}
	if !filled {
		return "", nil
	}
	type attrKV struct{ key, val string }
	var geom []attrKV
	local := shape.Local
	switch local {
	case "polygon", "polyline":
		local = "path"
		geom = []attrKV{{"d", "M" + strings.TrimSpace(shape.Element.Attr("points")) + "Z"}}
	case "ellipse":
		cx, _ := svg.ParseLength(shape.Element.Attr("cx"))
		cy, _ := svg.ParseLength(shape.Element.Attr("cy"))
		rx, _ := svg.ParseLength(shape.Element.Attr("rx"))
		ry, _ := svg.ParseLength(shape.Element.Attr("ry"))
		local = "path"
		d := fmt.Sprintf("M%s %sA%s %s 0 1 0 %s %sA%s %s 0 1 0 %s %sZ",
			color.Fmt(cx-rx), color.Fmt(cy),
			color.Fmt(rx), color.Fmt(ry), color.Fmt(cx+rx), color.Fmt(cy),
			color.Fmt(rx), color.Fmt(ry), color.Fmt(cx-rx), color.Fmt(cy),
		)
		geom = []attrKV{{"d", d}}
	case "path":
		if v, ok := shape.Element.LookupAttr("d"); ok {
			geom = append(geom, attrKV{"d", v})
		}
	case "rect":
		for _, k := range []string{"x", "y", "width", "height", "rx", "ry"} {
			if v, ok := shape.Element.LookupAttr(k); ok {
				geom = append(geom, attrKV{k, v})
			}
		}
	case "circle":
		for _, k := range []string{"cx", "cy", "r"} {
			if v, ok := shape.Element.LookupAttr(k); ok {
				geom = append(geom, attrKV{k, v})
			}
		}
	default:
		return "", color.NewSkip("symbolic-shape")
	}
	for _, g := range geom {
		if strings.Contains(g.val, "%") {
			return "", color.NewSkip("symbolic-shape")
		}
	}

	attrs := []string{fmt.Sprintf(`class="ColorScheme-Text" fill="%s" style="fill:currentColor"`, SymbolicColor)}
	if strings.TrimSpace(shape.State["fill-rule"]) == "evenodd" {
		attrs = append(attrs, `fill-rule="evenodd"`)
	}
	opacity := svg.Opacity(shape.State["opacity"]) * svg.Opacity(shape.State["fill-opacity"])
	if opacity < 1.0 {
		attrs = append(attrs, fmt.Sprintf(`opacity="%s"`, color.Fmt(opacity)))
	}
	if shape.CTM != svg.Identity {
		m := make([]string, 6)
		for i, v := range shape.CTM {
			m[i] = color.Fmt(v, 6)
		}
		attrs = append(attrs, fmt.Sprintf(`transform="matrix(%s)"`, strings.Join(m, " ")))
	}
	for _, g := range geom {
		attrs = append(attrs, fmt.Sprintf(`%s="%s"`, g.key, color.EscAttr(g.val)))
	}
	return fmt.Sprintf("<%s %s/>", local, strings.Join(attrs, " ")), nil
}

// SymbolicIcon builds a GTK/KDE-recolorable 16x16 symbolic SVG from filled vector shapes in root.
func SymbolicIcon(root *svg.Element) (string, error) {
	for _, el := range root.Iter() {
		if el.Local == "" {
			continue
		}
		if symbolicRefused[el.Local] {
			return "", color.NewSkip("symbolic-effects")
		}
		if el.Local == "style" && hasSymbolicRefusedCSS(el.IterText()) {
			return "", color.NewSkip("symbolic-effects")
		}
		for _, attr := range []string{"clip-path", "mask", "filter"} {
			v := strings.TrimSpace(el.Attr(attr))
			if v != "" && v != "none" {
				return "", color.NewSkip("symbolic-effects")
			}
		}
		if hasSymbolicRefusedCSS(el.Attr("style")) {
			return "", color.NewSkip("symbolic-effects")
		}
	}
	if !svg.SVGReliable(root, nil) {
		return "", color.NewSkip("symbolic-effects")
	}
	shapes, err := svg.Shapes(root)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, s := range shapes {
		part, err := symbolicShape(s)
		if err != nil {
			return "", err
		}
		sb.WriteString(part)
	}
	extent, ok, err := svg.SVGExtent(root)
	if err != nil {
		return "", err
	}
	if sb.Len() == 0 || !ok || extent[2] <= extent[0] || extent[3] <= extent[1] {
		return "", color.NewSkip("empty")
	}
	span := max(extent[2]-extent[0], extent[3]-extent[1])
	scale := 16.0 * SymbolicSpan / span
	shiftX := 8.0 - scale*(extent[0]+extent[2])/2.0
	shiftY := 8.0 - scale*(extent[1]+extent[3])/2.0
	return fmt.Sprintf(
		`%s<g transform="translate(%s %s) scale(%s)">%s</g></svg>`+"\n",
		SymbolicHead, color.Fmt(shiftX), color.Fmt(shiftY), color.Fmt(scale, 6), sb.String(),
	), nil
}

func appSymbolic(
	name string,
	record *xdg.AppRecord,
	sf sourceFile,
	hasSource bool,
	srcFS fs.FS,
	glyphs *xdg.Glyphs,
) (string, string, bool, error) {
	names := xdg.GlyphNames(name, record)
	ownSymbolic := hasSource && strings.HasSuffix(sf.baseName(), xdg.SymbolicSuffix)

	tryCandidate := func(stage string, candidate sourceFile, ok bool) (string, string, bool, error) {
		if !ok {
			return "", "", false, nil
		}
		root, err := readSVG(srcFS, candidate)
		if err != nil {
			if _, isSkip := color.SkipReason(err); isSkip {
				return "", "", false, nil
			}
			return "", "", false, err
		}
		doc, err := SymbolicIcon(svg.CleanSymbolic(root))
		if err != nil {
			if _, isSkip := color.SkipReason(err); isSkip {
				return "", "", false, nil
			}
			return "", "", false, err
		}
		return stage, doc, true, nil
	}

	if strings.HasPrefix(name, color.OurApps) {
		if rel, ok := glyphs.Own(name); ok {
			if st, doc, hit, err := tryCandidate("own", sourceFile{SrcRel: rel}, true); err != nil {
				return "", "", false, err
			} else if hit {
				return st, doc, true, nil
			}
		}
	}

	curatedRel, cerr := glyphs.Curated(names)
	if cerr != nil {
		return "", "", false, cerr
	}
	if curatedRel != "" {
		if st, doc, hit, err := tryCandidate("curated", sourceFile{SrcRel: curatedRel}, true); err != nil {
			return "", "", false, err
		} else if hit {
			return st, doc, true, nil
		}
	}

	if ownSymbolic {
		if st, doc, hit, err := tryCandidate("symbolic", sf, true); err != nil {
			return "", "", false, err
		} else if hit {
			return st, doc, true, nil
		}
	} else if p, ok := glyphs.Symbolic(names); ok {
		if st, doc, hit, err := tryCandidate("symbolic", sourceFile{DiskPath: p}, true); err != nil {
			return "", "", false, err
		} else if hit {
			return st, doc, true, nil
		}
	}

	if p, ok := glyphs.ThemeSymbolic(names); ok {
		if st, doc, hit, err := tryCandidate("theme-symbolic", sourceFile{DiskPath: p}, true); err != nil {
			return "", "", false, err
		} else if hit {
			return st, doc, true, nil
		}
	}
	return "", "", false, nil
}

// BuildAppSymbolics writes <name>-symbolic icons and unshadowed aliases for built apps.
func BuildAppSymbolics(
	theme *Theme,
	srcFS fs.FS,
	apps []builtGlyphApp,
	glyphs *xdg.Glyphs,
	shadows map[string]bool,
	reserved map[string]bool,
	report *Report,
) error {
	sortedApps := append([]builtGlyphApp(nil), apps...)
	sort.Slice(sortedApps, func(i, j int) bool {
		return sortedApps[i].name < sortedApps[j].name
	})

	free := func(name string) bool {
		target := name + "-symbolic"
		if shadows[name] || reserved[target] {
			return false
		}
		_, exists := theme.Names[target]
		return !exists
	}

	for _, app := range sortedApps {
		target := app.name + "-symbolic"
		if strings.HasSuffix(app.name, "-symbolic") || !free(app.name) {
			continue
		}
		_, doc, ok, err := appSymbolic(app.name, app.record, app.source, app.hasSource, srcFS, glyphs)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		theme.AddSymbolic("apps", target, doc)
		report.Add("symbolic")
		aliases := append([]string(nil), app.record.Aliases...)
		sort.Strings(aliases)
		for _, alias := range aliases {
			if free(alias) {
				theme.AddAlias(alias+"-symbolic", target, "")
			}
		}
	}
	return nil
}

// cacheArtSource exposes embedded art to DMS's path-based logo sampler.
func cacheArtSource(dirs *xdg.Dirs, assets *Assets, sf sourceFile) (string, error) {
	data, err := readSourceBytes(assets.SrcFS, sf)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	dir := filepath.Join(dirs.CacheHome, "dux-icons", "art")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%x-%s", sum[:8], sf.baseName())
	out := filepath.Join(dir, name)
	if info, err := os.Lstat(out); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		return out, nil
	}
	tmp, err := os.CreateTemp(dir, ".art-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, out); err != nil {
		return "", err
	}
	return out, nil
}

// VendorSources returns app icon name -> resolved source path (skipping own icons and dev.duxlabs.*).
func VendorSources(recipe map[string]any, dirs *xdg.Dirs, assets *Assets, fit FitConfig) (map[string]string, error) {
	measures := NewMeasures(dirs, assets.SrcFS, nil)
	defer measures.Save(false)
	return vendorSourcesWithMeasures(recipe, dirs, assets, fit, measures)
}

func vendorSourcesWithMeasures(recipe map[string]any, dirs *xdg.Dirs, assets *Assets, fit FitConfig, measures *Measures) (map[string]string, error) {
	own := NewTheme()
	neutral := color.Palette{Tile: "#000000", Glyph: "#ffffff", Back: "#000000"}
	if err := BuildOwn(own, recipe, assets, "@content", neutral, NewReport(), nil, nil, "standard", "color", nil, nil); err != nil {
		return nil, err
	}
	if err := BuildOwnAliases(own, assets, NewReport()); err != nil {
		return nil, err
	}
	icons := xdg.NewVendorIcons(dirs, recipeStrings(recipe, "vendorThemes", nil))
	wanted := xdg.VendorApps(dirs, icons, NewReport().XDGReport(), false)

	names := make([]string, 0, len(wanted))
	for name := range wanted {
		names = append(names, name)
	}
	sort.Strings(names)

	sources := make(map[string]string)
	fullSlot := color.Slot{Size: color.Canvas}
	for _, name := range names {
		if strings.HasPrefix(name, color.OurApps) {
			continue
		}
		record := wanted[name]
		load := func(sf sourceFile) (loadedVendor, error) {
			kind, markup, err := VendorContent(assets.SrcFS, measures.PNGChecker(), sf, fullSlot)
			if err != nil {
				return loadedVendor{}, err
			}
			return loadedVendor{kind: kind, content: markup}, nil
		}
		_, taken := own.Names[name]
		sf, loaded, err := resolveVendorSource(name, record, icons, assets, taken, load)
		if err != nil {
			if _, isSkip := color.SkipReason(err); isSkip {
				continue
			}
			return nil, err
		}
		sf, _, _, err = upgradeSource(name, record, sf, loaded, icons, fit.MinRaster, load)
		if err != nil {
			return nil, err
		}
		if sf.DiskPath != "" {
			absPath, aerr := filepath.Abs(sf.DiskPath)
			if aerr != nil {
				sources[name] = sf.DiskPath
			} else {
				sources[name] = absPath
			}
		} else if sf.FromArt {
			path, err := cacheArtSource(dirs, assets, sf)
			if err != nil {
				return nil, err
			}
			sources[name] = path
		} else {
			sources[name] = assets.srcDisplayPath(sf.SrcRel)
		}
	}
	return sources, nil
}
