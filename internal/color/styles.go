package color

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"sync"
)

const maxGlassCache = 256

type glassKey struct {
	tint     string
	glyph    string
	strength float64
}

type glassResult struct {
	alpha float64
	glyph string
}

var (
	glassCacheMu sync.RWMutex
	glassCache   = make(map[glassKey]glassResult)
)

// TilesConfig holds parsed per-app, shell, and dux tile overrides.
type TilesConfig struct {
	Apps  map[string]Tile
	Shell *Tile
	Dux   *Tile
}

// FinishScale returns how strongly finishes draw at strength relative to FinishStrength (50).
func FinishScale(strength float64) float64 {
	return strength / FinishStrength
}

// GlassSheen returns the glass top sheen opacity at strength, capped at GlassSheenCap.
func GlassSheen(strength float64) float64 {
	return math.Min(GlassSheenCap, GlassSheenBase*FinishScale(strength))
}

// GlassFloor returns the minimum opacity of a glass tile at strength, rounded to 2 decimal places.
func GlassFloor(strength float64) float64 {
	clearFloor, middle, frosted := GlassFloors[0], GlassFloors[1], GlassFloors[2]
	scale := FinishScale(strength)
	if scale <= 1.0 {
		return math.RoundToEven((clearFloor+(middle-clearFloor)*scale)*100.0) / 100.0
	}
	return math.RoundToEven((middle+(frosted-middle)*math.Min(1.0, scale-1.0))*100.0) / 100.0
}

// ParseTile validates and normalizes a single tile specification map with defaults from palette.
func ParseTile(spec map[string]any, where string, palette Palette) (Tile, error) {
	if spec == nil {
		return Tile{}, NewBuildError("%s needs a tile color", where)
	}
	rawTile, ok := spec["tile"]
	if !ok {
		return Tile{}, NewBuildError("%s needs a tile color", where)
	}
	tileStr, ok := rawTile.(string)
	if !ok {
		return Tile{}, NewBuildError("%s.tile is not a #rgb or #rrggbb color: %v", where, rawTile)
	}
	normTile, err := NormalizeColor(tileStr, where+".tile")
	if err != nil {
		return Tile{}, err
	}
	out := Tile{Tile: normTile}

	if rawGlyph, exists := spec["glyph"]; exists {
		gs, ok := rawGlyph.(string)
		if !ok {
			return Tile{}, NewBuildError("%s.glyph is not a #rgb or #rrggbb color: %v", where, rawGlyph)
		}
		normGlyph, err := NormalizeColor(gs, where+".glyph")
		if err != nil {
			return Tile{}, err
		}
		out.Glyph = normGlyph
	} else {
		normGlyph, err := NormalizeColor(palette.Glyph, where+".glyph")
		if err != nil {
			return Tile{}, err
		}
		out.Glyph = normGlyph
	}

	if rawBack, exists := spec["back"]; exists {
		bs, ok := rawBack.(string)
		if !ok {
			return Tile{}, NewBuildError("%s.back is not a #rgb or #rrggbb color: %v", where, rawBack)
		}
		normBack, err := NormalizeColor(bs, where+".back")
		if err != nil {
			return Tile{}, err
		}
		out.Back = normBack
	} else {
		defBack, err := Darker(out.Tile)
		if err != nil {
			return Tile{}, err
		}
		out.Back = defBack
	}

	for _, key := range [2]string{"ring", "bare"} {
		if raw, exists := spec[key]; exists {
			s, ok := raw.(string)
			if !ok {
				return Tile{}, NewBuildError("%s.%s is not a #rgb or #rrggbb color: %v", where, key, raw)
			}
			norm, err := NormalizeColor(s, where+"."+key)
			if err != nil {
				return Tile{}, err
			}
			if key == "ring" {
				out.Ring = norm
			} else {
				out.Bare = norm
			}
		}
	}

	if rawReach, exists := spec["reach"]; exists {
		reach, ok := parsePositiveFiniteFloat(rawReach)
		if !ok {
			return Tile{}, NewBuildError("%s.reach must be a number above 0: %v", where, rawReach)
		}
		out.Reach = reach
	}

	if rawCutout, exists := spec["cutout"]; exists {
		if cutout, ok := rawCutout.(string); ok {
			out.Cutout = cutout
		}
	}
	return out, nil
}

func parsePositiveFiniteFloat(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	case json.Number:
		parsed, err := strconv.ParseFloat(string(n), 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0, false
	}
	return f, true
}

// GlassColors derives the glass style's default tile, glyph, back, and bare colors from palette.
func GlassColors(palette Palette) (Tile, error) {
	tileLCH, err := LCHOf(palette.Tile)
	if err != nil {
		return Tile{}, err
	}
	glyphLCH, err := LCHOf(palette.Glyph)
	if err != nil {
		return Tile{}, err
	}
	tones := GlassTones
	if glyphLCH[0] >= tileLCH[0] {
		tones = [2]float64{GlassTones[1], GlassTones[0]}
	}
	tint := LCH(tones[0], math.Min(tileLCH[1], GlassChroma[0]), tileLCH[2])
	glyph := LCH(tones[1], math.Min(tileLCH[1], GlassChroma[1]), tileLCH[2])
	back, err := Darker(tint)
	if err != nil {
		return Tile{}, err
	}
	return Tile{
		Tile:  tint,
		Glyph: glyph,
		Back:  back,
		Bare:  glyph,
	}, nil
}

// GlassAlpha computes the minimum opacity and readable glyph color for a glass tile of tint at strength.
func GlassAlpha(tint, glyph string, strength ...float64) (float64, string, error) {
	s := FinishStrength
	if len(strength) > 0 {
		s = strength[0]
	}
	key := glassKey{tint: tint, glyph: glyph, strength: s}
	glassCacheMu.RLock()
	if cached, ok := glassCache[key]; ok {
		glassCacheMu.RUnlock()
		return cached.alpha, cached.glyph, nil
	}
	glassCacheMu.RUnlock()

	color01, err := RGB01(tint)
	if err != nil {
		return 0, "", err
	}
	glyph01, err := RGB01(glyph)
	if err != nil {
		return 0, "", err
	}
	sheen := GlassSheen(s) * math.Max(0.0, 1.0-(1.0-GlyphSize)/2.0/GlassSheenFade)

	unders := func(alpha float64) [4]string {
		var out [4]string
		idx := 0
		for _, backdrop := range [2]float64{0.0, 1.0} {
			for _, lit := range [2]float64{0.0, sheen} {
				var rgb [3]uint8
				for i, c := range color01 {
					v := int(math.RoundToEven(255.0 * (lit + (1.0-lit)*(alpha*c+(1.0-alpha)*backdrop))))
					if v < 0 {
						v = 0
					} else if v > 255 {
						v = 255
					}
					rgb[i] = uint8(v)
				}
				out[idx] = ToHex(rgb)
				idx++
			}
		}
		return out
	}

	low := GlassFloor(s)
	high := math.Max(GlassOpacity[1], low)
	steps := int(math.RoundToEven((high - low) * 100.0))

	var res glassResult
	found := false
	for step := 0; step <= steps; step++ {
		alpha := math.RoundToEven((low+float64(step)/100.0)*100.0) / 100.0
		under := unders(alpha)
		minCR := math.Inf(1)
		for _, u := range under {
			u01, _ := RGB01(u)
			if cr := ContrastRatio(glyph01, u01); cr < minCR {
				minCR = cr
			}
		}
		if minCR >= GlassContrast {
			res = glassResult{alpha: alpha, glyph: glyph}
			found = true
			break
		}
	}
	if !found {
		underHigh := unders(high)
		contrasted, err := Contrasting(glyph, underHigh[:], GlassContrast)
		if err != nil {
			return 0, "", err
		}
		res = glassResult{alpha: high, glyph: contrasted}
	}

	glassCacheMu.Lock()
	if len(glassCache) >= maxGlassCache {
		clear(glassCache)
	}
	glassCache[key] = res
	glassCacheMu.Unlock()
	return res.alpha, res.glyph, nil
}

// Glass converts tile into a glass tile at strength (default FinishStrength).
func Glass(tile Tile, strength ...float64) (Tile, error) {
	s := FinishStrength
	if len(strength) > 0 {
		s = strength[0]
	}
	alpha, glyph, err := GlassAlpha(tile.Tile, tile.Glyph, s)
	if err != nil {
		return Tile{}, err
	}
	glyphLCH, err := LCHOf(glyph)
	if err != nil {
		return Tile{}, err
	}
	tileLCH, err := LCHOf(tile.Tile)
	if err != nil {
		return Tile{}, err
	}
	gap := GlassBackGap
	if glyphLCH[0] > tileLCH[0] {
		gap = -GlassBackGap
	}
	back, err := Toned(glyph, math.Min(100.0, math.Max(0.0, glyphLCH[0]+gap)))
	if err != nil {
		return Tile{}, err
	}
	out := tile
	out.Glyph = glyph
	out.Back = back
	out.Glass = alpha
	out.HasGlass = true
	return out, nil
}

// GlassTiles converts every tile in tiles (plus default shell from palette if missing) into glass tiles.
func GlassTiles(tiles TilesConfig, palette Palette, strength ...float64) (TilesConfig, error) {
	s := FinishStrength
	if len(strength) > 0 {
		s = strength[0]
	}
	var shellTile Tile
	if tiles.Shell != nil {
		shellTile = *tiles.Shell
	} else {
		var err error
		shellTile, err = GlassColors(palette)
		if err != nil {
			return TilesConfig{}, err
		}
	}
	glassApps := make(map[string]Tile, len(tiles.Apps))
	for name, t := range tiles.Apps {
		g, err := Glass(t, s)
		if err != nil {
			return TilesConfig{}, err
		}
		glassApps[name] = g
	}
	glassShell, err := Glass(shellTile, s)
	if err != nil {
		return TilesConfig{}, err
	}
	out := TilesConfig{
		Apps:  glassApps,
		Shell: &glassShell,
	}
	if tiles.Dux != nil {
		glassDux, err := Glass(*tiles.Dux, s)
		if err != nil {
			return TilesConfig{}, err
		}
		out.Dux = &glassDux
	}
	return out, nil
}

// HighlightAlpha returns (top white opacity, bottom black opacity) for the tile highlight at strength.
func HighlightAlpha(tile string, strength ...float64) (float64, float64, error) {
	s := FinishStrength
	if len(strength) > 0 {
		s = strength[0]
	}
	rgb, err := ParseHex(tile)
	if err != nil {
		return 0, 0, err
	}
	light := RGBToLab(rgb)[0] > HighlightLightTile
	scale := FinishScale(s)
	top := HighlightTop[0]
	if light {
		top = HighlightTop[1]
	}
	topAlpha := math.RoundToEven(math.Min(HighlightCap[0], top*scale)*1000.0) / 1000.0
	botAlpha := math.RoundToEven(math.Min(HighlightCap[1], HighlightShade*scale)*1000.0) / 1000.0
	return topAlpha, botAlpha, nil
}

// DeepTile moves a light tile above OwnLightTile down to OwnDeepTones while keeping any ring.
func DeepTile(tile Tile) (Tile, error) {
	rgb, err := ParseHex(tile.Tile)
	if err != nil {
		return Tile{}, err
	}
	if RGBToLab(rgb)[0] <= OwnLightTile {
		return tile, nil
	}
	var chroma, hue float64
	if tile.Ring != "" {
		ringLCH, err := LCHOf(tile.Ring)
		if err != nil {
			return Tile{}, err
		}
		chroma, hue = ringLCH[1], ringLCH[2]
	} else {
		tileLCH, err := LCHOf(tile.Tile)
		if err != nil {
			return Tile{}, err
		}
		chroma, hue = tileLCH[1]*OwnDeepChroma, tileLCH[2]
	}
	front := LCH(OwnDeepTones[0], chroma, hue)
	back, err := Darker(front)
	if err != nil {
		return Tile{}, err
	}
	glyph, err := Toned(front, OwnDeepTones[1])
	if err != nil {
		return Tile{}, err
	}
	out := tile
	out.Tile = front
	out.Back = back
	out.Glyph = glyph
	return out, nil
}

// ClearEdge shifts tile at least OwnEdgeGap L* away from the darkest non-mask stroke in content.
func ClearEdge(tile Tile, content string) (Tile, error) {
	art := StripMasks(content)
	strokes := FindStrokeColors(art)
	if len(strokes) == 0 {
		return tile, nil
	}
	rim := math.Inf(1)
	for _, c := range strokes {
		rgb, _ := ParseHex(c)
		if l := RGBToLab(rgb)[0]; l < rim {
			rim = l
		}
	}
	tileRGB, err := ParseHex(tile.Tile)
	if err != nil {
		return Tile{}, err
	}
	front := RGBToLab(tileRGB)[0]
	if math.Abs(front-rim) >= OwnEdgeGap {
		return tile, nil
	}
	target := rim - OwnEdgeGap
	if target < OwnEdgeFloor {
		target = math.Min(OwnToneRange[1], rim+OwnEdgeGap)
	}
	deep, err := Toned(tile.Tile, target)
	if err != nil {
		return Tile{}, err
	}
	back, err := Darker(deep)
	if err != nil {
		return Tile{}, err
	}
	out := tile
	out.Tile = deep
	out.Back = back
	return out, nil
}

func artTones(content string) (rim, lightest float64, ok bool) {
	art := StripMasks(content)
	colors := FindColors(art)
	if len(colors) == 0 {
		return 0, 0, false
	}
	minTone := math.Inf(1)
	maxTone := math.Inf(-1)
	for _, c := range colors {
		rgb, _ := ParseHex(c)
		l := RGBToLab(rgb)[0]
		if l < minTone {
			minTone = l
		}
		if l > maxTone {
			maxTone = l
		}
	}
	strokes := FindStrokeColors(art)
	if len(strokes) > 0 {
		minStroke := math.Inf(1)
		for _, c := range strokes {
			rgb, _ := ParseHex(c)
			if l := RGBToLab(rgb)[0]; l < minStroke {
				minStroke = l
			}
		}
		return minStroke, maxTone, true
	}
	return minTone, maxTone, true
}

func ownThemeTones(front float64, lightest *float64) [5]float64 {
	lightTile := front >= OwnThemeLightTile
	hasLightest := lightest != nil
	lVal := 0.0
	if hasLightest {
		lVal = *lightest
		if !lightTile && lVal < 75.0 {
			hasLightest = false
		}
	}
	if hasLightest && lVal < 60.0 {
		bodyHi := math.Max(8.0, lVal)
		bodyLo := math.Max(4.0, lVal-8.0)
		rim := math.Max(4.0, bodyLo-4.0)
		detail := math.Min(96.0, math.Max(86.0, front+18.0))
		accent := math.Min(98.0, detail+6.0)
		return [5]float64{bodyHi, bodyLo, rim, detail, accent}
	}
	bodyHi, bodyLo := OwnBodyTones[0], OwnBodyTones[1]
	if hasLightest {
		bodyHi = math.Min(OwnBodyTones[0], lVal)
		bodyLo = math.Max(50.0, bodyHi-8.5)
	}
	var rim, detail, accent float64
	if lightTile {
		rim = math.Max(8.0, math.Min(24.0, front-45.0))
		detail = math.Max(22.0, math.Min(38.0, front-32.0))
		accent = math.Max(8.0, rim-4.0)
	} else {
		rim = math.Max(8.0, front-22.0)
		detail = 48.0
		accent = math.Max(10.0, rim+2.0)
	}
	if hasLightest {
		rimCap := front - 22.0
		detailCap := 48.0
		if lightTile {
			rimCap = front - 45.0
			detailCap = 38.0
		}
		rim = math.Max(8.0, math.Min(24.0, math.Min(bodyLo-45.0, rimCap)))
		detail = math.Min(detailCap, math.Max(20.0, bodyLo-40.0))
		if lightTile {
			accent = math.Max(8.0, rim-4.0)
		} else {
			accent = math.Max(8.0, rim+2.0)
		}
	}
	return [5]float64{bodyHi, bodyLo, rim, detail, accent}
}

func ownRole(origL float64, stroked bool) int {
	if stroked {
		return 2
	}
	if origL >= 90.0 {
		return 0
	}
	if origL >= 72.0 {
		return 1
	}
	if origL >= 52.0 {
		return 3
	}
	return 4
}

// OwnToneMap returns the source L* -> target L* mapping that keeps own art crisp on tile.
func OwnToneMap(content, tile string, lightest *float64, stroke bool) (func(float64) float64, error) {
	rgb, err := ParseHex(tile)
	if err != nil {
		return nil, err
	}
	if _, _, ok := artTones(content); !ok {
		return func(tone float64) float64 { return tone }, nil
	}
	tones := ownThemeTones(RGBToLab(rgb)[0], lightest)
	return func(origL float64) float64 {
		return tones[ownRole(origL, stroke)]
	}, nil
}

// RetoneForTile repaints own art in tint's hue with high-contrast body, rim, and detail tones for tile.
func RetoneForTile(content, tint, tile string, lightest ...float64) (string, error) {
	tileRGB, err := ParseHex(tile)
	if err != nil {
		return "", err
	}
	tintLCH, err := LCHOf(tint)
	if err != nil {
		return "", err
	}
	if _, _, ok := artTones(content); !ok {
		return content, nil
	}
	var lPtr *float64
	if len(lightest) > 0 {
		lVal := lightest[0]
		lPtr = &lVal
	}
	front := RGBToLab(tileRGB)[0]
	chroma, hue := tintLCH[1], tintLCH[2]
	tones := ownThemeTones(front, lPtr)
	chromas := [5]float64{
		math.Min(chroma*OwnBodyChroma[0], OwnBodyChroma[1]),
		math.Min(chroma*OwnBodyChroma[2], OwnBodyChroma[3]),
		math.Min(chroma, OwnThemeChroma[0]),
		math.Min(chroma, OwnThemeChroma[1]),
		math.Min(chroma, OwnThemeChroma[2]),
	}
	parts := SplitMasks(content)
	for i := 0; i < len(parts); i += 2 {
		part := parts[i]
		parts[i] = ReplaceColors(part, func(match string, start int) string {
			leadStart := start - 12
			if leadStart < 0 {
				leadStart = 0
			}
			stroked := StrokeLeadRE.MatchString(part[leadStart:start])
			rgb, _ := ParseHex(match)
			role := ownRole(RGBToLab(rgb)[0], stroked)
			return LCH(tones[role], chromas[role], hue)
		})
	}
	return strings.Join(parts, ""), nil
}

// RetoneBare repaints own art in tint's hue for use without a tile: a light body inside a deep rim
// and deep details, so it reads on light and dark panels alike.
func RetoneBare(content, tint string) (string, error) {
	ref, err := Toned(tint, OwnBareFront)
	if err != nil {
		return "", err
	}
	return RetoneForTile(content, tint, ref)
}

// TintVendor wraps framed and bare vendor content in tinted SVG filters guaranteeing contrast.
// bleed marks art opaque to its edges, which keeps its tone order (see TintCurve).
func TintVendor(
	content, bare string,
	levels *[3]float64,
	bleed bool,
	tiled Tile,
	palette Palette,
	contrast float64,
	gradient bool,
	tones ...[2]float64,
) (string, string, error) {
	t := GradientTones
	if len(tones) > 0 {
		t = tones[0]
	}
	tile := tiled.Tile
	backgrounds := []string{tile}
	if gradient {
		upHex, err := Darker(tile, -t[0])
		if err != nil {
			return "", "", err
		}
		downHex, err := Darker(tile, t[1])
		if err != nil {
			return "", "", err
		}
		backgrounds = []string{tile, upHex, downHex}
	}
	glyph, err := Contrasting(tiled.Glyph, backgrounds)
	if err != nil {
		return "", "", err
	}
	back := tiled.Back
	under := palette.Glyph
	off, err := Contrasting(palette.Tile, []string{under})
	if err != nil {
		return "", "", err
	}
	if levels == nil {
		clearedBack, err := ClearEnd(back, glyph, backgrounds)
		if err != nil {
			return "", "", err
		}
		framed, err := MonoWrap(content, Palette{Tile: tile, Glyph: glyph, Back: clearedBack}, contrast, "back")
		if err != nil {
			return "", "", err
		}
		clearedUnder, err := ClearEnd(under, off, []string{under})
		if err != nil {
			return "", "", err
		}
		bareOut, err := MonoWrap(bare, Palette{Tile: off, Glyph: clearedUnder}, contrast, "tile")
		if err != nil {
			return "", "", err
		}
		return framed, bareOut, nil
	}
	framedCurve, err := TintCurve(*levels, glyph, back, backgrounds, bleed)
	if err != nil {
		return "", "", err
	}
	framed, err := TintWrap(content, glyph, back, framedCurve)
	if err != nil {
		return "", "", err
	}
	bareCurve, err := TintCurve(*levels, off, under, []string{under}, bleed)
	if err != nil {
		return "", "", err
	}
	bareOut, err := TintWrap(bare, off, under, bareCurve)
	if err != nil {
		return "", "", err
	}
	return framed, bareOut, nil
}

// FolderSuffix returns the folder-<color> suffix for an own folder name, or ("", false) if not colored.
func FolderSuffix(name string) (string, bool) {
	if name == "folder" {
		return "", true
	}
	if name == "user-desktop" {
		return "-desktop", true
	}
	if strings.HasPrefix(name, "folder-") {
		return strings.TrimPrefix(name, "folder"), true
	}
	return "", false
}

// FolderPalette computes the standard-style Palette for a folder color spec.
func FolderPalette(palette Palette, spec FolderSpec) (Palette, error) {
	var tileL, glyphL float64
	if spec.StandardTones != nil {
		tileL, glyphL = spec.StandardTones[0], spec.StandardTones[1]
	} else {
		tileRGB, err := ParseHex(palette.Tile)
		if err != nil {
			return Palette{}, err
		}
		glyphRGB, err := ParseHex(palette.Glyph)
		if err != nil {
			return Palette{}, err
		}
		tileL = RGBToLab(tileRGB)[0]
		glyphL = RGBToLab(glyphRGB)[0]
	}
	tileC := FolderColorChroma[0] * spec.ChromaScale
	glyphC := FolderColorChroma[1] * spec.ChromaScale
	tile := LCH(tileL, tileC, spec.Hue)
	back, err := Darker(tile)
	if err != nil {
		return Palette{}, err
	}
	return Palette{
		Tile:  tile,
		Glyph: LCH(glyphL, glyphC, spec.Hue),
		Back:  back,
	}, nil
}

// FileCategory returns the FileCategories key for own mimetype icon name, defaulting to "text".
func FileCategory(name string) string {
	for key, cat := range FileCategories {
		for _, icon := range cat.Icons {
			if icon == name {
				return key
			}
		}
	}
	return "text"
}

// ColorTonesFor computes role -> hex color for a color-style icon or folder.
// table defaults to ColorTones when nil.
func ColorTonesFor(
	context, name string,
	palette Palette,
	table map[string][2]float64,
	tint *FolderSpec,
) (map[string]string, error) {
	if table == nil {
		table = ColorTones
	}
	out := make(map[string]string, len(table))
	if tint != nil {
		low, high := FolderColorRange[0], FolderColorRange[1]
		for role, lc := range table {
			l := math.Min(high, math.Max(low, lc[0]+tint.LightnessShift))
			out[role] = LCH(l, lc[1]*tint.ChromaScale, tint.Hue)
		}
		return out, nil
	}
	tileLCH, err := LCHOf(palette.Tile)
	if err != nil {
		return nil, err
	}
	chroma, hue := tileLCH[1], tileLCH[2]
	scale := math.Min(1.0, chroma/ColorThemeChroma)
	if context == "mimetypes" {
		cat := FileCategories[FileCategory(name)]
		if !cat.HasHue {
			scale *= cat.Chroma
		} else {
			scale = cat.Chroma
			if chroma < ColorHueless {
				hue = cat.Hue
			} else {
				hue = Harmonize(cat.Hue, hue)
			}
		}
	}
	for role, lc := range table {
		out[role] = LCH(lc[0], lc[1]*scale, hue)
	}
	return out, nil
}
