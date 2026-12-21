package color

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const maxColorCache = 4096
const maxContrastCache = 256

var (
	d65 = [3]float64{0.95047, 1.0, 1.08883}

	// TokenRE matches the built-in palette tokens @tile, @glyph, and @back.
	TokenRE = regexp.MustCompile(`@(tile|glyph|back)\b`)
	// NameRE validates icon and shape names.
	NameRE = regexp.MustCompile(`\A[A-Za-z0-9_+][A-Za-z0-9_.+@-]*\z`)
	// StrokeRE captures #rgb or #rrggbb colors assigned to stroke attributes or CSS properties.
	StrokeRE = regexp.MustCompile(`stroke(?:=["']|:\s*)(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))\b`)
	// StrokeLeadRE matches the stroke attribute or property prefix immediately before a color.
	StrokeLeadRE = regexp.MustCompile(`stroke(?:=["']|:\s*)$`)
	// MaskRE matches self-closing or paired <mask> elements so luminance masks are preserved during retoning.
	MaskRE = regexp.MustCompile(`(?s)(<mask\b[^>]*?/>|<mask\b[^>]*>.*?</mask>)`)

	hexRE = regexp.MustCompile(`\A#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})\z`)

	labCacheMu sync.RWMutex
	labCache   = make(map[[3]uint8][3]float64)

	lchCacheMu sync.RWMutex
	lchCache   = make(map[[3]float64]string)

	contrastCacheMu sync.RWMutex
	contrastCache   = make(map[string]string)
)

// Palette holds the core theme color tokens.
type Palette struct {
	Tile  string
	Glyph string
	Back  string
}

// Map returns the palette tokens keyed by token name ("tile", "glyph", "back").
func (p Palette) Map() map[string]string {
	m := make(map[string]string, 3)
	if p.Tile != "" {
		m["tile"] = p.Tile
	}
	if p.Glyph != "" {
		m["glyph"] = p.Glyph
	}
	if p.Back != "" {
		m["back"] = p.Back
	}
	return m
}

// Tile holds per-app or per-group tile colors and optional ring/reach/glass/cutout settings.
type Tile struct {
	Tile     string
	Glyph    string
	Back     string
	Ring     string
	Bare     string
	Cutout   string
	Tint     string
	Reach    float64
	Glass    float64
	HasGlass bool
}

// Palette returns the Tile's core tile/glyph/back Palette.
func (t Tile) Palette() Palette {
	return Palette{Tile: t.Tile, Glyph: t.Glyph, Back: t.Back}
}

// Map returns the tile's color tokens keyed by token name.
func (t Tile) Map() map[string]string {
	return t.Palette().Map()
}

// ParseHex parses a #rgb or #rrggbb hex string into 8-bit sRGB channels.
func ParseHex(value string) ([3]uint8, error) {
	text := strings.TrimSpace(value)
	if !hexRE.MatchString(text) {
		return [3]uint8{}, fmt.Errorf("invalid hex color: %q", value)
	}
	digits := text[1:]
	if len(digits) == 3 {
		return [3]uint8{
			hexNibble(digits[0]) * 17,
			hexNibble(digits[1]) * 17,
			hexNibble(digits[2]) * 17,
		}, nil
	}
	r, _ := strconv.ParseUint(digits[0:2], 16, 8)
	g, _ := strconv.ParseUint(digits[2:4], 16, 8)
	b, _ := strconv.ParseUint(digits[4:6], 16, 8)
	return [3]uint8{uint8(r), uint8(g), uint8(b)}, nil
}

func hexNibble(ch byte) uint8 {
	switch {
	case ch >= '0' && ch <= '9':
		return ch - '0'
	case ch >= 'a' && ch <= 'f':
		return ch - 'a' + 10
	default:
		return ch - 'A' + 10
	}
}

// ToHex formats 8-bit sRGB channels as lowercase #rrggbb.
func ToHex(rgb [3]uint8) string {
	return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
}

// NormalizeColor validates and normalizes a #rgb or #rrggbb value to lowercase #rrggbb.
func NormalizeColor(value, what string) (string, error) {
	rgb, err := ParseHex(value)
	if err != nil {
		return "", NewBuildError("%s is not a #rgb or #rrggbb color: %q", what, value)
	}
	return ToHex(rgb), nil
}

// RGB01 parses a hex color into sRGB channel floats in [0, 1].
func RGB01(color string) ([3]float64, error) {
	rgb, err := ParseHex(color)
	if err != nil {
		return [3]float64{}, err
	}
	return [3]float64{
		float64(rgb[0]) / 255.0,
		float64(rgb[1]) / 255.0,
		float64(rgb[2]) / 255.0,
	}, nil
}

// Luma returns the perceptual Rec.709 sRGB channel luma in [0, 1] without gamma linearization.
func Luma(rgb [3]uint8) float64 {
	return (0.2126*float64(rgb[0]) + 0.7152*float64(rgb[1]) + 0.0722*float64(rgb[2])) / 255.0
}

func toLinear(channel float64) float64 {
	if channel <= 0.04045 {
		return channel / 12.92
	}
	return math.Pow((channel+0.055)/1.055, 2.4)
}

func fromLinear(channel float64) float64 {
	if channel <= 0.0031308 {
		return channel * 12.92
	}
	return 1.055*math.Pow(channel, 1.0/2.4) - 0.055
}

// RelativeLuminance returns WCAG relative luminance for 0..1 sRGB channels.
func RelativeLuminance(rgb [3]float64) float64 {
	return 0.2126*toLinear(rgb[0]) + 0.7152*toLinear(rgb[1]) + 0.0722*toLinear(rgb[2])
}

// ContrastRatio returns the WCAG contrast ratio between two 0..1 sRGB colors.
func ContrastRatio(a, b [3]float64) float64 {
	la, lb := RelativeLuminance(a), RelativeLuminance(b)
	if la > lb {
		la, lb = lb, la
	}
	return (lb + 0.05) / (la + 0.05)
}

// RGBToLab converts an 8-bit sRGB color to CIELAB (L*, a*, b*) with goroutine-safe caching.
func RGBToLab(rgb [3]uint8) [3]float64 {
	labCacheMu.RLock()
	if cached, ok := labCache[rgb]; ok {
		labCacheMu.RUnlock()
		return cached
	}
	labCacheMu.RUnlock()

	r := toLinear(float64(rgb[0]) / 255.0)
	g := toLinear(float64(rgb[1]) / 255.0)
	b := toLinear(float64(rgb[2]) / 255.0)
	x := 0.4124564*r + 0.3575761*g + 0.1804375*b
	y := 0.2126729*r + 0.7151522*g + 0.0721750*b
	z := 0.0193339*r + 0.1191920*g + 0.9503041*b

	f := func(t float64) float64 {
		if t > 216.0/24389.0 {
			return math.Cbrt(t)
		}
		return (24389.0/27.0*t + 16.0) / 116.0
	}
	fx, fy, fz := f(x/d65[0]), f(y/d65[1]), f(z/d65[2])
	lab := [3]float64{116.0*fy - 16.0, 500.0 * (fx - fy), 200.0 * (fy - fz)}

	labCacheMu.Lock()
	if len(labCache) >= maxColorCache {
		clear(labCache)
	}
	labCache[rgb] = lab
	labCacheMu.Unlock()
	return lab
}

// LabToRGBFloat converts CIELAB (L*, a*, b*) to unclamped sRGB channel floats in [0, 1].
func LabToRGBFloat(lab [3]float64) [3]float64 {
	fy := (lab[0] + 16.0) / 116.0
	fx := fy + lab[1]/500.0
	fz := fy - lab[2]/200.0

	inv := func(t float64) float64 {
		t3 := t * t * t
		if t3 > 216.0/24389.0 {
			return t3
		}
		return (116.0*t - 16.0) / (24389.0 / 27.0)
	}
	x := inv(fx) * d65[0]
	y := inv(fy) * d65[1]
	z := inv(fz) * d65[2]
	return [3]float64{
		fromLinear(3.2404542*x - 1.5371385*y - 0.4985314*z),
		fromLinear(-0.9692660*x + 1.8760108*y + 0.0415560*z),
		fromLinear(0.0556434*x - 0.2040259*y + 1.0572252*z),
	}
}

func mod360(deg float64) float64 {
	m := math.Mod(deg, 360.0)
	if m < 0 {
		m += 360.0
	}
	if m == 360.0 {
		return 0.0
	}
	return m
}

// LCH converts CIELAB (L*, C*, hue in degrees) to the nearest in-gamut sRGB hex color,
// lowering chroma via binary search when needed.
func LCH(lightness, chroma, hue float64) string {
	key := [3]float64{lightness, chroma, hue}
	if !math.IsNaN(lightness) && !math.IsNaN(chroma) && !math.IsNaN(hue) {
		lchCacheMu.RLock()
		if cached, ok := lchCache[key]; ok {
			lchCacheMu.RUnlock()
			return cached
		}
		lchCacheMu.RUnlock()
	}

	angle := hue * math.Pi / 180.0
	cosA, sinA := math.Cos(angle), math.Sin(angle)
	at := func(c float64) [3]float64 {
		return LabToRGBFloat([3]float64{lightness, c * cosA, c * sinA})
	}
	inGamut := func(rgb [3]float64) bool {
		return rgb[0] >= -0.0005 && rgb[0] <= 1.0005 &&
			rgb[1] >= -0.0005 && rgb[1] <= 1.0005 &&
			rgb[2] >= -0.0005 && rgb[2] <= 1.0005
	}

	rgb := at(chroma)
	if !inGamut(rgb) {
		low, high := 0.0, chroma
		for i := 0; i < 24; i++ {
			mid := (low + high) / 2.0
			if inGamut(at(mid)) {
				low = mid
			} else {
				high = mid
			}
		}
		rgb = at(low)
	}
	var out [3]uint8
	for i, v := range rgb {
		n := int(math.RoundToEven(v * 255.0))
		if n < 0 {
			n = 0
		} else if n > 255 {
			n = 255
		}
		out[i] = uint8(n)
	}
	hex := ToHex(out)

	if !math.IsNaN(lightness) && !math.IsNaN(chroma) && !math.IsNaN(hue) {
		lchCacheMu.Lock()
		if len(lchCache) >= maxColorCache {
			clear(lchCache)
		}
		lchCache[key] = hex
		lchCacheMu.Unlock()
	}
	return hex
}

// LCHOf returns (L*, C*, hue in degrees [0, 360)) for a hex color.
func LCHOf(color string) ([3]float64, error) {
	rgb, err := ParseHex(color)
	if err != nil {
		return [3]float64{}, err
	}
	lab := RGBToLab(rgb)
	hue := mod360(math.Atan2(lab[2], lab[1]) * 180.0 / math.Pi)
	return [3]float64{lab[0], math.Hypot(lab[1], lab[2]), hue}, nil
}

// Toned returns color shifted to CIELAB lightness target while preserving hue and maximum in-gamut chroma.
func Toned(color string, target float64) (string, error) {
	v, err := LCHOf(color)
	if err != nil {
		return "", err
	}
	return LCH(target, v[1], v[2]), nil
}

// Darker lowers CIELAB L* by tones (defaults to 12, floor 10, ceiling 98); negative tones lighten.
// Optional args: Darker(color, tones[, floor[, ceiling]]).
func Darker(color string, opts ...float64) (string, error) {
	tones, floor, ceiling := 12.0, 10.0, 98.0
	if len(opts) > 0 {
		tones = opts[0]
	}
	if len(opts) > 1 {
		floor = opts[1]
	}
	if len(opts) > 2 {
		ceiling = opts[2]
	}
	rgb, err := ParseHex(color)
	if err != nil {
		return "", err
	}
	lightness := RGBToLab(rgb)[0]
	return Toned(color, math.Min(ceiling, math.Max(floor, lightness-tones)))
}

// Harmonize shifts hue toward source by half the angular difference, capped at HarmonizeMax (15 degrees).
func Harmonize(hue, source float64) float64 {
	diff := mod360(source-hue+180.0) - 180.0
	turn := math.Min(math.Abs(diff)/2.0, HarmonizeMax)
	return mod360(hue + math.Copysign(turn, diff))
}

// PaintTokens replaces @tile, @glyph, and @back tokens in text from palette.
func PaintTokens(text string, palette map[string]string) string {
	return TokenRE.ReplaceAllStringFunc(text, func(match string) string {
		if replacement, ok := palette[match[1:]]; ok {
			return replacement
		}
		return match
	})
}

func isWordOrAmp(r rune) bool {
	return r == '&' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isStrayTail(r rune) bool {
	return r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// FindStrayTokens returns all unresolved @name tokens not immediately preceded by a word rune or '&'.
func FindStrayTokens(text string) []string {
	var found []string
	for i := 0; i < len(text); {
		idx := strings.IndexByte(text[i:], '@')
		if idx < 0 {
			break
		}
		at := i + idx
		if at > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:at])
			if isWordOrAmp(prev) {
				i = at + 1
				continue
			}
		}
		if at+1 >= len(text) {
			break
		}
		next := text[at+1]
		if !((next >= 'A' && next <= 'Z') || (next >= 'a' && next <= 'z')) {
			i = at + 1
			continue
		}
		end := at + 2
		for end < len(text) {
			r, size := utf8.DecodeRuneInString(text[end:])
			if !isStrayTail(r) {
				break
			}
			end += size
		}
		found = append(found, text[at:end])
		i = end
	}
	return found
}

// SplitMasks splits content into alternating segments outside and inside <mask> elements.
// Even indices are art outside masks; odd indices are <mask> elements.
func SplitMasks(content string) []string {
	locs := MaskRE.FindAllStringIndex(content, -1)
	if len(locs) == 0 {
		return []string{content}
	}
	parts := make([]string, 0, len(locs)*2+1)
	pos := 0
	for _, loc := range locs {
		parts = append(parts, content[pos:loc[0]], content[loc[0]:loc[1]])
		pos = loc[1]
	}
	parts = append(parts, content[pos:])
	return parts
}

// StripMasks returns content with all <mask> elements removed.
func StripMasks(content string) string {
	parts := SplitMasks(content)
	if len(parts) == 1 {
		return parts[0]
	}
	var b strings.Builder
	for i := 0; i < len(parts); i += 2 {
		b.WriteString(parts[i])
	}
	return b.String()
}

func isColorLead(r rune) bool {
	return r == '"' || r == '\'' || r == ':' || unicode.IsSpace(r)
}

func isColorTrail(r rune) bool {
	return r == '"' || r == '\'' || r == ';' || r == ')' || r == '}' || unicode.IsSpace(r)
}

func isASCIIDigitHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func matchColorAt(s string, hashIdx int) (int, bool) {
	if hashIdx <= 0 || hashIdx+4 >= len(s) {
		return 0, false
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:hashIdx])
	if !isColorLead(prev) {
		return 0, false
	}
	for _, n := range [2]int{6, 3} {
		end := hashIdx + 1 + n
		if end >= len(s) {
			continue
		}
		ok := true
		for j := hashIdx + 1; j < end; j++ {
			if !isASCIIDigitHex(s[j]) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		trail, _ := utf8.DecodeRuneInString(s[end:])
		if isColorTrail(trail) {
			return end, true
		}
	}
	return 0, false
}

// FindColors returns all #rgb and #rrggbb color values matched by COLOR_RE, excluding url(#id).
func FindColors(s string) []string {
	var colors []string
	for i := 0; i < len(s); {
		idx := strings.IndexByte(s[i:], '#')
		if idx < 0 {
			break
		}
		hashIdx := i + idx
		if end, ok := matchColorAt(s, hashIdx); ok {
			colors = append(colors, s[hashIdx:end])
			i = end
		} else {
			i = hashIdx + 1
		}
	}
	return colors
}

// ReplaceColors replaces every COLOR_RE match in s using fn(match, originalByteStart).
func ReplaceColors(s string, fn func(match string, start int) string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		idx := strings.IndexByte(s[i:], '#')
		if idx < 0 {
			break
		}
		hashIdx := i + idx
		if end, ok := matchColorAt(s, hashIdx); ok {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:hashIdx])
			b.WriteString(fn(s[hashIdx:end], hashIdx))
			last = end
			i = end
		} else {
			i = hashIdx + 1
		}
	}
	if b.Len() == 0 && last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// FindStrokeColors returns all #rgb and #rrggbb colors following stroke= or stroke: in s.
func FindStrokeColors(s string) []string {
	matches := StrokeRE.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m[1]
	}
	return out
}

// Retone moves every non-mask color in content onto tile's hue, keeping each color's L*.
// When lightest is given, all lightnesses shift uniformly so the lightest color lands at lightest,
// clamped to OwnToneRange.
func Retone(content, tile string, lightest ...float64) (string, error) {
	if _, err := ParseHex(tile); err != nil {
		return "", err
	}
	parts := SplitMasks(content)
	shift := 0.0
	floor, ceiling := math.Inf(-1), math.Inf(1)
	if len(lightest) > 0 {
		hasMax := false
		maxTone := 0.0
		for i := 0; i < len(parts); i += 2 {
			for _, c := range FindColors(parts[i]) {
				rgb, _ := ParseHex(c)
				tone := RGBToLab(rgb)[0]
				if !hasMax || tone > maxTone {
					maxTone = tone
					hasMax = true
				}
			}
		}
		if hasMax {
			shift = lightest[0] - maxTone
		}
		floor, ceiling = OwnToneRange[0], OwnToneRange[1]
	}
	for i := 0; i < len(parts); i += 2 {
		parts[i] = ReplaceColors(parts[i], func(match string, _ int) string {
			rgb, _ := ParseHex(match)
			tone := RGBToLab(rgb)[0] + shift
			toned, _ := Toned(tile, math.Min(ceiling, math.Max(floor, tone)))
			return toned
		})
	}
	return strings.Join(parts, ""), nil
}

// MonoMatrix returns feColorMatrix values mapping content luminance onto the tile-to-glyph line.
func MonoMatrix(tile, glyph string) (string, error) {
	b, err := RGB01(tile)
	if err != nil {
		return "", err
	}
	g, err := RGB01(glyph)
	if err != nil {
		return "", err
	}
	luma := func(c [3]float64) float64 {
		return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	}
	dark, light := g, b
	if luma(g) > luma(b) {
		dark, light = b, g
	}
	var rows [4]string
	for i := 0; i < 3; i++ {
		span := light[i] - dark[i]
		rows[i] = fmt.Sprintf("%s %s %s 0 %s", Fmt(span*0.2126, 5), Fmt(span*0.7152, 5), Fmt(span*0.0722, 5), Fmt(dark[i], 5))
	}
	rows[3] = "0 0 0 1 0"
	return strings.Join(rows[:], " "), nil
}

// ContrastMatrix returns feColorMatrix values pushing luminance away from 0.5 by contrast.
func ContrastMatrix(contrast float64) string {
	row := fmt.Sprintf(
		"%s %s %s 0 %s",
		Fmt(contrast*0.2126, 5),
		Fmt(contrast*0.7152, 5),
		Fmt(contrast*0.0722, 5),
		Fmt(0.5-contrast/2.0, 5),
	)
	return row + " " + row + " " + row + " 0 0 0 1 0"
}

// MonoWrap wraps content in a duotone filter mapping luminance between palette[near] and palette.Glyph.
// near defaults to "tile" when empty; pass "back" to use palette.Back.
func MonoWrap(content string, palette Palette, contrast float64, near string) (string, error) {
	nearColor := palette.Tile
	switch near {
	case "", "tile":
		nearColor = palette.Tile
	case "back":
		nearColor = palette.Back
	case "glyph":
		nearColor = palette.Glyph
	}
	matrix, err := MonoMatrix(nearColor, palette.Glyph)
	if err != nil {
		return "", err
	}
	size := Fmt(Canvas)
	stretch := ""
	if contrast != 1.0 {
		stretch = fmt.Sprintf(`<feColorMatrix type="matrix" values="%s"/>`, ContrastMatrix(contrast))
	}
	return fmt.Sprintf(
		`<filter id="%s" filterUnits="userSpaceOnUse" x="0" y="0" width="%s" height="%s" `+
			`color-interpolation-filters="sRGB">%s<feColorMatrix type="matrix" `+
			`values="%s"/></filter><g filter="url(#%s)">%s</g>`,
		MonoID, size, size, stretch, matrix, MonoID, content,
	), nil
}

// GlyphWrap wraps content in a solid glyph filter painted in colorHex using alphaRow (defaults to SolidAlpha).
func GlyphWrap(content, colorHex string, alphaRow ...[5]float64) (string, error) {
	rgb, err := ParseHex(colorHex)
	if err != nil {
		return "", err
	}
	row := SolidAlpha
	if len(alphaRow) > 0 {
		row = alphaRow[0]
	}
	size := Fmt(Canvas)
	rgbStr := fmt.Sprintf(
		"0 0 0 0 %s 0 0 0 0 %s 0 0 0 0 %s",
		Fmt(float64(rgb[0])/255.0, 5),
		Fmt(float64(rgb[1])/255.0, 5),
		Fmt(float64(rgb[2])/255.0, 5),
	)
	alphaStr := fmt.Sprintf(
		"%s %s %s %s %s",
		Fmt(row[0], 5), Fmt(row[1], 5), Fmt(row[2], 5), Fmt(row[3], 5), Fmt(row[4], 5),
	)
	edge := ""
	if row != SolidAlpha {
		edge = `<feComposite in2="SourceGraphic" operator="in"/>`
	}
	return fmt.Sprintf(
		`<filter id="%s" filterUnits="userSpaceOnUse" x="0" y="0" width="%s" height="%s" `+
			`color-interpolation-filters="sRGB"><feColorMatrix type="matrix" values="%s %s"/>%s</filter>`+
			`<g filter="url(#%s)">%s</g>`,
		GlyphID, size, size, rgbStr, alphaStr, edge, GlyphID, content,
	), nil
}

// Contrasting returns color, or the nearest tone achieving at least ratio (default TintContrast)
// against every background color.
func Contrasting(color string, backgrounds []string, ratio ...float64) (string, error) {
	targetRatio := TintContrast
	if len(ratio) > 0 {
		targetRatio = ratio[0]
	}
	if len(backgrounds) == 0 {
		return color, nil
	}
	key := color + "|" + strings.Join(backgrounds, ",") + "|" + strconv.FormatFloat(targetRatio, 'g', -1, 64)
	contrastCacheMu.RLock()
	if cached, ok := contrastCache[key]; ok {
		contrastCacheMu.RUnlock()
		return cached, nil
	}
	contrastCacheMu.RUnlock()

	under := make([][3]float64, len(backgrounds))
	var sumL float64
	for i, bg := range backgrounds {
		u, err := RGB01(bg)
		if err != nil {
			return "", err
		}
		under[i] = u
		lchB, _ := LCHOf(bg)
		sumL += lchB[0]
	}
	clearContrast := func(cand string) (float64, error) {
		c01, err := RGB01(cand)
		if err != nil {
			return 0, err
		}
		minR := math.Inf(1)
		for _, u := range under {
			if cr := ContrastRatio(c01, u); cr < minR {
				minR = cr
			}
		}
		return minR, nil
	}

	var result string
	if initial, err := clearContrast(color); err != nil {
		return "", err
	} else if initial >= targetRatio {
		result = color
	} else {
		lchC, _ := LCHOf(color)
		lightness := lchC[0]
		above := lightness >= sumL/float64(len(backgrounds))
		passes := [2]struct {
			up     bool
			source string
		}{
			{up: above, source: color},
			{up: !above, source: backgrounds[0]},
		}
		found := false
		for _, p := range passes {
			for step := 1; step <= 200; step++ {
				delta := float64(step) / 2.0
				if !p.up {
					delta = -delta
				}
				target := math.Min(100.0, math.Max(0.0, lightness+delta))
				cand, err := Toned(p.source, target)
				if err != nil {
					return "", err
				}
				cr, _ := clearContrast(cand)
				if cr >= targetRatio {
					result = cand
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			blackCR, _ := clearContrast("#000000")
			whiteCR, _ := clearContrast("#ffffff")
			if whiteCR > blackCR {
				result = "#ffffff"
			} else {
				result = "#000000"
			}
		}
	}

	contrastCacheMu.Lock()
	if len(contrastCache) >= maxContrastCache {
		clear(contrastCache)
	}
	contrastCache[key] = result
	contrastCacheMu.Unlock()
	return result, nil
}

// ClearEnd returns color or its nearest tone achieving TintContrast against every background,
// preferring the side opposite glyph and falling back to glyph itself.
func ClearEnd(color, glyph string, backgrounds []string) (string, error) {
	if len(backgrounds) == 0 {
		return color, nil
	}
	under := make([][3]float64, len(backgrounds))
	var sumL float64
	for i, bg := range backgrounds {
		u, err := RGB01(bg)
		if err != nil {
			return "", err
		}
		under[i] = u
		lchB, _ := LCHOf(bg)
		sumL += lchB[0]
	}
	isClear := func(cand string) (bool, error) {
		c01, err := RGB01(cand)
		if err != nil {
			return false, err
		}
		for _, u := range under {
			if ContrastRatio(c01, u) < TintContrast {
				return false, nil
			}
		}
		return true, nil
	}
	if ok, err := isClear(color); err != nil {
		return "", err
	} else if ok {
		return color, nil
	}
	lchC, err := LCHOf(color)
	if err != nil {
		return "", err
	}
	lchG, err := LCHOf(glyph)
	if err != nil {
		return "", err
	}
	lightness := lchC[0]
	signs := [2]float64{1, -1}
	if lchG[0] >= sumL/float64(len(backgrounds)) {
		signs = [2]float64{-1, 1}
	}
	for _, sign := range signs {
		for step := 1; step <= 200; step++ {
			target := lightness + sign*float64(step)/2.0
			if target < 0.0 || target > 100.0 {
				break
			}
			cand, err := Toned(color, target)
			if err != nil {
				return "", err
			}
			if ok, _ := isClear(cand); ok {
				return cand, nil
			}
		}
	}
	return glyph, nil
}

// TintPoint is a (luminance, glyph-color share) control point on a tint ramp.
type TintPoint struct {
	Luma  float64
	Share float64
}

// TintCurve computes the piecewise luminance-to-color mix curve from near toward glyph across levels.
// Full-bleed art (bleed) keeps its own tone order on a straight ramp instead of lifting its body to the glyph.
func TintCurve(levels [3]float64, glyph, near string, backgrounds []string, bleed bool) ([]TintPoint, error) {
	low, body, high := levels[0], levels[1], levels[2]
	if high-low < ToneSpread {
		return []TintPoint{{Luma: 0.0, Share: 1.0}}, nil
	}
	tiles := make([][3]float64, len(backgrounds))
	for i, bg := range backgrounds {
		u, err := RGB01(bg)
		if err != nil {
			return nil, err
		}
		tiles[i] = u
	}
	g, err := RGB01(glyph)
	if err != nil {
		return nil, err
	}
	n, err := RGB01(near)
	if err != nil {
		return nil, err
	}
	rising := RelativeLuminance(g) > RelativeLuminance(n)
	if bleed {
		// A picture has no silhouette to lift off the tile; inverting it would print a negative.
		if rising {
			return []TintPoint{{Luma: low, Share: 0.0}, {Luma: high, Share: 1.0}}, nil
		}
		return []TintPoint{{Luma: low, Share: 1.0}, {Luma: high, Share: 0.0}}, nil
	}
	share := (body - low) / (high - low)
	atBody := share
	if !rising {
		atBody = 1.0 - share
	}
	if atBody < 0.5 {
		rising = !rising
		atBody = share
		if !rising {
			atBody = 1.0 - share
		}
	}

	mixed := func(u float64) [3]float64 {
		return [3]float64{
			n[0] + (g[0]-n[0])*u,
			n[1] + (g[1]-n[1])*u,
			n[2] + (g[2]-n[2])*u,
		}
	}
	need := 1.0
	for step := 100; step >= 0; step-- {
		u := float64(step) / 100.0
		m := mixed(u)
		minCR := math.Inf(1)
		for _, t := range tiles {
			if cr := ContrastRatio(m, t); cr < minCR {
				minCR = cr
			}
		}
		if minCR < TintContrast {
			break
		}
		need = u
	}
	atBody = math.Max(atBody, math.Max(need, TintBody))
	ends := [2]float64{0.0, 1.0}
	if !rising {
		ends = [2]float64{1.0, 0.0}
	}
	if math.Min(body-low, high-body) < 1e-3 {
		return []TintPoint{
			{Luma: low, Share: ends[0]},
			{Luma: high, Share: ends[1]},
		}, nil
	}
	return []TintPoint{
		{Luma: low, Share: ends[0]},
		{Luma: body, Share: atBody},
		{Luma: high, Share: ends[1]},
	}, nil
}

// TintWrap wraps content in a two-step feColorMatrix filter mixing near toward glyph along points.
func TintWrap(content, glyph, near string, points []TintPoint) (string, error) {
	if len(points) == 0 {
		return "", fmt.Errorf("tint points cannot be empty")
	}
	g, err := RGB01(glyph)
	if err != nil {
		return "", err
	}
	n, err := RGB01(near)
	if err != nil {
		return "", err
	}
	size := Fmt(Canvas)
	segCount := len(points) - 1
	rows := make([]string, 0, 4)
	steps := make([]float64, 3)
	for i := 0; i < segCount; i++ {
		x0, x1 := points[i].Luma, points[i+1].Luma
		a := 1.0 / (x1 - x0)
		rows = append(rows, fmt.Sprintf("%s %s %s 0 %s", Fmt(0.2126*a, 5), Fmt(0.7152*a, 5), Fmt(0.0722*a, 5), Fmt(-x0*a, 5)))
		if i < 3 {
			steps[i] = points[i+1].Share - points[i].Share
		}
	}
	for len(rows) < 3 {
		rows = append(rows, "0 0 0 0 0")
	}
	rows = append(rows, "0 0 0 1 0")

	mix := make([]string, 0, 4)
	for i := 0; i < 3; i++ {
		var w [3]string
		for s := 0; s < 3; s++ {
			w[s] = Fmt((g[i]-n[i])*steps[s], 5)
		}
		offset := Fmt(n[i]+(g[i]-n[i])*points[0].Share, 5)
		mix = append(mix, fmt.Sprintf("%s %s %s 0 %s", w[0], w[1], w[2], offset))
	}
	mix = append(mix, "0 0 0 1 0")

	measure := ""
	if segCount > 0 {
		measure = fmt.Sprintf(`<feColorMatrix type="matrix" values="%s"/>`, strings.Join(rows, " "))
	}
	return fmt.Sprintf(
		`<filter id="%s" filterUnits="userSpaceOnUse" x="0" y="0" width="%s" height="%s" `+
			`color-interpolation-filters="sRGB">%s<feColorMatrix type="matrix" values="%s"/></filter>`+
			`<g filter="url(#%s)">%s</g>`,
		MonoID, size, size, measure, strings.Join(mix, " "), MonoID, content,
	), nil
}
