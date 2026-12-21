package color

const (
	Bare         = "bare"
	BareTemplate = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 64 64">@content</svg>` + "\n"
	Scalable     = "scalable"
	Symbolic     = "symbolic"
	// NoShape draws app icons without a tile; fitting still follows the recipe's shape.
	NoShape = "none"

	SVGNS   = "http://www.w3.org/2000/svg"
	XLinkNS = "http://www.w3.org/1999/xlink"
	XMLNS   = "http://www.w3.org/XML/1998/namespace"

	FinishStrength     = 50.0
	OwnLightTile       = 55.0
	OwnDeepChroma      = 1.4
	OwnEdgeGap         = 32.0
	OwnEdgeFloor       = 12.0
	OwnThemeLightTile  = 53.0
	OwnBareFront       = 60.0
	RingWidth          = 3.0
	HighlightWidth     = 1.5
	HighlightShade     = 0.09
	HighlightFade      = 0.55
	HighlightLightTile = 65.0

	GlassContrast     = 3.1
	GlassSheenBase    = 0.28
	GlassSheenCap     = 0.4
	GlassSheenFade    = 0.6
	GlassSpecularBase = 0.16
	GlassSpecularCap  = 0.28
	GlassSpecularFade = 0.12
	GlassBackGap      = 30.0

	// A luma glyph guess is declined when both sides of its cut hold colors this chromatic and this far apart in hue.
	TintHueChroma = 25.0
	TintHueSpread = 60.0

	GlyphSize        = 0.58
	BareGlyphSize    = 0.84
	MonogramSize     = 0.4
	MonogramCap      = 0.72
	GlyphGuess       = 0.85
	CutoutMargin     = 0.06
	PlateCover       = 0.85
	ToneSpread       = 0.12
	TintRampMin      = 30.0
	TintContrast     = 3.0
	TintBody         = 0.75
	TintSample       = 64
	ColorFill        = 0.9
	ColorRim         = RingWidth
	ColorThemeChroma = 40.0
	ColorHueless     = 4.0
	HarmonizeMax     = 15.0
)

var (
	SmallSizes        = [3]int{16, 22, 24}
	GradientTones     = [2]float64{8.0, 10.0}
	OwnToneRange      = [2]float64{4.0, 98.0}
	OwnDeepTones      = [2]float64{40.0, 100.0}
	OwnTiles          = [3]string{"auto", "deep", "theme"}
	OwnBodyTones      = [2]float64{98.5, 90.0}
	OwnBodyChroma     = [4]float64{0.14, 6.0, 0.42, 20.0}
	OwnThemeChroma    = [3]float64{38.0, 46.0, 34.0}
	HighlightTop      = [2]float64{0.2, 0.1}
	HighlightCap      = [2]float64{0.6, 0.3}
	AppStyles         = [5]string{"color", "tinted", "themed", "monochrome", "glass"}
	GlyphStyles       = [3]string{"themed", "monochrome", "glass"}
	FilesStyles       = [2]string{"standard", "color"}
	ColorContexts     = [3]string{"places", "mimetypes", "status"}
	GlassOpacity      = [2]float64{0.3, 0.9}
	GlassFloors       = [3]float64{0.12, 0.3, 0.8}
	GlassRim          = [2]float64{0.68, 0.18}
	GlassRimCap       = [2]float64{0.9, 0.4}
	GlassTones        = [2]float64{18.0, 90.0}
	GlassChroma       = [2]float64{28.0, 8.0}
	SolidAlpha        = [5]float64{0.0, 0.0, 0.0, 1.0, 0.0}
	TintLevels        = [2]float64{0.02, 0.98}
	FolderColorChroma = [2]float64{40.0, 14.0}
	FolderColorRange  = [2]float64{6.0, 99.0}
)

// ColorTones maps each color-style role to its CIELAB (L*, C*) at category chroma 1.
var ColorTones = map[string][2]float64{
	"top":    {95.5, 8.0},
	"bottom": {80.0, 36.0},
	"back":   {70.0, 46.0},
	"fold":   {72.0, 40.0},
	"rim":    {59.0, 64.0},
	"mark":   {41.5, 63.0},
}

// FolderTones maps each color-style folder role to its CIELAB (L*, C*) at category chroma 1.
var FolderTones = map[string][2]float64{
	"back_top":      {55.0, 50.0},
	"back_bottom":   {41.0, 54.0},
	"back_rim":      {43.0, 56.0},
	"paper_top":     {99.0, 2.0},
	"paper_bottom":  {92.0, 7.5},
	"paper2_top":    {93.5, 7.0},
	"paper2_bottom": {85.0, 14.0},
	"shadow":        {38.0, 48.0},
	"cavity_top":    {32.0, 48.0},
	"cavity_bottom": {43.0, 52.0},
	"front_top":     {90.0, 15.0},
	"front_bottom":  {74.0, 44.0},
	"rim_top":       {72.0, 38.0},
	"rim_mid":       {55.0, 56.0},
	"rim_bottom":    {45.0, 58.0},
	"shine":         {98.5, 3.5},
	"mark":          {35.5, 56.0},
}

// FolderSpec defines a folder-<color> variant's CIELAB hue, chroma scale, color-style L* shift,
// and optional standard-style (tile, glyph) L* overrides.
type FolderSpec struct {
	Hue            float64
	ChromaScale    float64
	LightnessShift float64
	StandardTones  *[2]float64
}

// FolderColors lists the supported folder-<color> variants.
var FolderColors = map[string]FolderSpec{
	"red":     {Hue: 30.0, ChromaScale: 1.0, LightnessShift: 0.0},
	"orange":  {Hue: 58.0, ChromaScale: 1.0, LightnessShift: 4.0},
	"yellow":  {Hue: 90.0, ChromaScale: 1.0, LightnessShift: 16.0, StandardTones: &[2]float64{84.0, 28.0}},
	"green":   {Hue: 140.0, ChromaScale: 0.9, LightnessShift: 0.0},
	"cyan":    {Hue: 205.0, ChromaScale: 0.85, LightnessShift: 4.0},
	"blue":    {Hue: 268.0, ChromaScale: 1.0, LightnessShift: 0.0},
	"violet":  {Hue: 305.0, ChromaScale: 1.0, LightnessShift: 0.0},
	"magenta": {Hue: 335.0, ChromaScale: 1.0, LightnessShift: 0.0},
	"pink":    {Hue: 355.0, ChromaScale: 0.6, LightnessShift: 12.0},
	"brown":   {Hue: 62.0, ChromaScale: 0.5, LightnessShift: -12.0, StandardTones: &[2]float64{42.0, 90.0}},
	"grey":    {Hue: 0.0, ChromaScale: 0.0, LightnessShift: 0.0},
	"black":   {Hue: 0.0, ChromaScale: 0.0, LightnessShift: -30.0, StandardTones: &[2]float64{24.0, 88.0}},
	"white":   {Hue: 0.0, ChromaScale: 0.0, LightnessShift: 22.0, StandardTones: &[2]float64{95.0, 38.0}},
}

// FolderColorAliases maps alternative folder color names to canonical FolderColors keys.
var FolderColorAliases = map[string]string{
	"purple": "violet",
}

// FileCategorySpec defines a color-style file category's hue, relative chroma, and icon names.
type FileCategorySpec struct {
	HasHue bool
	Hue    float64
	Chroma float64
	Icons  []string
}

// FileCategories maps file categories for the color files style.
var FileCategories = map[string]FileCategorySpec{
	"text":         {HasHue: false, Chroma: 0.12, Icons: []string{"text-x-generic"}},
	"pdf":          {HasHue: true, Hue: 32.0, Chroma: 1.0, Icons: []string{"application-pdf"}},
	"presentation": {HasHue: true, Hue: 58.0, Chroma: 1.0, Icons: []string{"x-office-presentation"}},
	"audio":        {HasHue: true, Hue: 84.0, Chroma: 1.0, Icons: []string{"audio-x-generic"}},
	"font":         {HasHue: true, Hue: 85.0, Chroma: 0.3, Icons: []string{"font-x-generic"}},
	"archive":      {HasHue: true, Hue: 110.0, Chroma: 1.0, Icons: []string{"package-x-generic"}},
	"spreadsheet":  {HasHue: true, Hue: 140.0, Chroma: 1.0, Icons: []string{"x-office-spreadsheet"}},
	"script":       {HasHue: true, Hue: 168.0, Chroma: 0.9, Icons: []string{"text-x-script"}},
	"image":        {HasHue: true, Hue: 196.0, Chroma: 1.0, Icons: []string{"image-x-generic"}},
	"optical":      {HasHue: true, Hue: 226.0, Chroma: 0.85, Icons: []string{"media-optical"}},
	"html":         {HasHue: true, Hue: 250.0, Chroma: 1.0, Icons: []string{"text-html"}},
	"executable":   {HasHue: true, Hue: 250.0, Chroma: 0.32, Icons: []string{"application-x-executable"}},
	"document":     {HasHue: true, Hue: 278.0, Chroma: 1.0, Icons: []string{"x-office-document"}},
	"video":        {HasHue: true, Hue: 310.0, Chroma: 1.0, Icons: []string{"video-x-generic"}},
}
