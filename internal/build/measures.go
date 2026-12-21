package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"sync"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

var (
	sizeDirRe    = regexp.MustCompile(`^(\d+)x\d+(?:@(\d+)x?)?$`)
	retiredCache = []string{"tones.json", "ink.json"}
)

type pngCheckResult struct {
	dims [2]int
	skip string
}

// PNGChecks caches raster.PNGCheck results by SHA-256 digest of the PNG bytes.
type PNGChecks struct {
	mu    sync.Mutex
	known map[string]pngCheckResult
	used  map[string]bool
	dirty bool
}

// NewPNGChecks creates an empty PNGChecks cache.
func NewPNGChecks() *PNGChecks {
	return &PNGChecks{
		known: make(map[string]pngCheckResult),
		used:  make(map[string]bool),
	}
}

// Restore loads previously saved PNG check entries, ignoring malformed entries.
func (c *PNGChecks) Restore(saved map[string]json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used = make(map[string]bool)
	c.dirty = false
	for key, raw := range saved {
		var reason string
		if json.Unmarshal(raw, &reason) == nil && reason != "" {
			c.known[key] = pngCheckResult{skip: reason}
			continue
		}
		var dims [2]int
		if json.Unmarshal(raw, &dims) == nil && dims[0] > 0 && dims[1] > 0 {
			c.known[key] = pngCheckResult{dims: dims}
		}
	}
}

// Check validates PNG data using the cache, recording hits and misses for Save.
func (c *PNGChecks) Check(data []byte) (int, int, error) {
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:])

	c.mu.Lock()
	res, ok := c.known[key]
	if ok {
		c.used[key] = true
		c.mu.Unlock()
		if res.skip != "" {
			return 0, 0, color.NewSkip(res.skip)
		}
		return res.dims[0], res.dims[1], nil
	}
	c.mu.Unlock()

	w, h, err := raster.PNGCheck(data)
	if err != nil {
		reason := "bad-png"
		if r, ok := color.SkipReason(err); ok {
			reason = r
		}
		res = pngCheckResult{skip: reason}
	} else {
		res = pngCheckResult{dims: [2]int{w, h}}
	}

	c.mu.Lock()
	c.known[key] = res
	c.used[key] = true
	c.dirty = true
	c.mu.Unlock()

	if res.skip != "" {
		return 0, 0, color.NewSkip(res.skip)
	}
	return res.dims[0], res.dims[1], nil
}

// Dump returns serializable checked entries, optionally pruned to entries used in this run.
func (c *PNGChecks) Dump(prune bool) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]any, len(c.known))
	for key, res := range c.known {
		if prune && !c.used[key] {
			continue
		}
		if res.skip != "" {
			out[key] = res.skip
		} else {
			out[key] = [2]int{res.dims[0], res.dims[1]}
		}
	}
	return out
}

func (c *PNGChecks) isDirty() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dirty
}

// MarkData holds the shapes dropped for a plate-mark isolation and the ink measurements of the remaining mark.
type MarkData struct {
	Drop []int       `json:"drop"`
	Ink  ink.InkData `json:"ink"`
}

// MeasureEntry holds measured products for one source file, distinguishing absent keys from null measurements.
type MeasureEntry struct {
	HasTones       bool
	Tones          *[3]float64
	Bleed          bool
	HasInk         bool
	Ink            *ink.InkData
	HasSmall       bool
	Small          *string
	HasMark        bool
	Mark           *MarkData
	Glyph          *glyphGuess
	CutoutReadable *bool
}

func (e MeasureEntry) isEmpty() bool {
	return !e.HasTones && !e.HasInk && !e.HasSmall && !e.HasMark
}

func (e MeasureEntry) allNil() bool {
	return e.Tones == nil && e.Ink == nil && e.Small == nil && e.Mark == nil
}

func (e MeasureEntry) hasWant(want string) bool {
	switch want {
	case "tones":
		return e.HasTones
	case "ink":
		return e.HasInk
	case "small":
		return e.HasSmall
	case "mark":
		return e.HasMark
	default:
		return false
	}
}

func (e *MeasureEntry) merge(other MeasureEntry) {
	if other.HasTones {
		e.HasTones = true
		e.Tones = other.Tones
		e.Bleed = other.Bleed
	}
	if other.HasInk {
		e.HasInk = true
		e.Ink = other.Ink
	}
	if other.HasSmall {
		e.HasSmall = true
		e.Small = other.Small
	}
	if other.HasMark {
		e.HasMark = true
		e.Mark = other.Mark
	}
}

func (e MeasureEntry) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 4)
	if e.HasTones {
		m["tones"] = e.Tones
		if e.Bleed {
			m["bleed"] = true
		}
	}
	if e.HasInk {
		m["ink"] = e.Ink
	}
	if e.HasSmall {
		m["small"] = e.Small
	}
	if e.HasMark {
		m["mark"] = e.Mark
	}
	if e.Glyph != nil {
		m["glyph"] = e.Glyph
	}
	if e.CutoutReadable != nil {
		m["cutoutReadable"] = e.CutoutReadable
	}
	return json.Marshal(m)
}

func (e *MeasureEntry) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = MeasureEntry{}
	if r, ok := raw["tones"]; ok {
		e.HasTones = true
		if !isJSONNull(r) {
			var vals [3]float64
			if err := json.Unmarshal(r, &vals); err == nil {
				e.Tones = &vals
			} else {
				e.HasTones = false
			}
		}
		if b, ok := raw["bleed"]; ok && e.HasTones {
			_ = json.Unmarshal(b, &e.Bleed)
		}
	}
	if r, ok := raw["ink"]; ok {
		e.HasInk = true
		if !isJSONNull(r) {
			var id ink.InkData
			if err := json.Unmarshal(r, &id); err == nil {
				e.Ink = &id
			} else {
				e.HasInk = false
			}
		}
	}
	if r, ok := raw["small"]; ok {
		e.HasSmall = true
		if !isJSONNull(r) {
			var s string
			if err := json.Unmarshal(r, &s); err == nil {
				e.Small = &s
			} else {
				e.HasSmall = false
			}
		}
	}
	if r, ok := raw["mark"]; ok {
		e.HasMark = true
		if !isJSONNull(r) {
			var md MarkData
			if err := json.Unmarshal(r, &md); err == nil {
				e.Mark = &md
			} else {
				e.HasMark = false
			}
		}
	}
	if r, ok := raw["glyph"]; ok {
		var guess glyphGuess
		if json.Unmarshal(r, &guess) == nil {
			switch guess.Stage {
			case "solid", "luma-holes", "depth":
				e.Glyph = &guess
			}
		}
	}
	if r, ok := raw["cutoutReadable"]; ok {
		_ = json.Unmarshal(r, &e.CutoutReadable)
	}
	return nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// SiblingRasters returns paths to the same icon in other size directories of its hicolor-style theme
// with at least need pixels on a side, smallest first, verified inside the theme or roots.
func SiblingRasters(p string, need int, roots []string, listings map[string][]string) []string {
	context := filepath.Base(filepath.Dir(p))
	sizeDir := filepath.Dir(filepath.Dir(p))
	sizeName := filepath.Base(sizeDir)
	if !sizeDirRe.MatchString(sizeName) {
		return nil
	}
	themeRoot := filepath.Dir(sizeDir)
	folders, cached := listings[themeRoot]
	if !cached {
		entries, err := os.ReadDir(themeRoot)
		if err != nil {
			listings[themeRoot] = nil
			return nil
		}
		folders = make([]string, 0, len(entries))
		for _, e := range entries {
			folders = append(folders, e.Name())
		}
		sort.Strings(folders)
		listings[themeRoot] = folders
	}
	if folders == nil {
		return nil
	}

	type cand struct {
		pixels int
		path   string
	}
	var found []cand
	baseName := filepath.Base(p)
	for _, folderName := range folders {
		m := sizeDirRe.FindStringSubmatch(folderName)
		if m == nil {
			continue
		}
		folder := filepath.Join(themeRoot, folderName)
		if folder == sizeDir {
			continue
		}
		sz, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		scale := 1
		if m[2] != "" {
			s, err := strconv.Atoi(m[2])
			if err != nil {
				continue
			}
			scale = s
		}
		pixels := sz * scale
		if pixels >= need {
			target := filepath.Join(folder, context, baseName)
			if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
				found = append(found, cand{pixels: pixels, path: target})
			}
		}
	}

	sort.Slice(found, func(i, j int) bool {
		if found[i].pixels != found[j].pixels {
			return found[i].pixels < found[j].pixels
		}
		return found[i].path < found[j].path
	})

	home := []string{xdg.RealPath(themeRoot)}
	out := make([]string, 0, len(found))
	for _, c := range found {
		if xdg.Within(c.path, home) || xdg.Within(c.path, roots) {
			out = append(out, c.path)
		}
	}
	return out
}

// RasterCopy reads p if it is a valid PNG matching dims' aspect ratio with longer side in [least, max(dims)),
// returning nil otherwise. When measured is true, interlaced or over-MaxDecodePixels PNGs are rejected.
func RasterCopy(p string, dims [2]int, least int, measured bool, checker *PNGChecks) []byte {
	w, h, ok := raster.PNGDims(p)
	if !ok {
		return nil
	}
	longer := max(w, h)
	targetLonger := max(dims[0], dims[1])
	if longer < least || longer >= targetLonger {
		return nil
	}
	if int64(w)*int64(dims[1]) != int64(h)*int64(dims[0]) {
		return nil
	}
	data, err := raster.ReadSource(p)
	if err != nil {
		return nil
	}
	cw, ch, err := checker.Check(data)
	if err != nil || cw != w || ch != h {
		return nil
	}
	if measured && (len(data) <= 28 || data[28] != 0 || int64(w)*int64(h) > raster.MaxDecodePixels) {
		return nil
	}
	return data
}

// AnalysisSource returns the smallest valid sibling PNG of at least AnalysisSide pixels if p is larger, else p.
func AnalysisSource(p string, roots []string, listings map[string][]string, checker *PNGChecks) string {
	w, h, ok := raster.PNGDims(p)
	if !ok || max(w, h) <= raster.AnalysisSide {
		return p
	}
	for _, smaller := range SiblingRasters(p, raster.AnalysisSide, roots, listings) {
		if RasterCopy(smaller, [2]int{w, h}, raster.AnalysisSide, true, checker) != nil {
			return smaller
		}
	}
	return p
}

// PlateMark returns the root.Iter() indices of elements that do not belong to plate's isolated mark,
// or nil when the plate or mark cannot be cleanly separated.
func PlateMark(root *svg.Element, plate *ink.Plate) []int {
	if root == nil || plate == nil {
		return nil
	}
	markPts := plate.Mark()
	if len(markPts) == 0 {
		return nil
	}
	tx, ty, sx, sy, _, err := svg.ViewportMap(root, color.Slot{X: 0, Y: 0, Size: color.Canvas})
	if err != nil {
		return nil
	}
	shapes, err := svg.Shapes(root)
	if err != nil {
		return nil
	}
	plateRGB, err := color.ParseHex(plate.Color)
	if err != nil {
		return nil
	}
	plateLab := color.RGBToLab(plateRGB)

	boxes := make([]*[4]float64, len(shapes))
	for i, s := range shapes {
		box, known := svg.ShapeBox(s.Element, s.Local, s.CTM, s.State)
		if !known {
			return nil
		}
		if box != nil {
			mapped := [4]float64{
				tx + sx*box[0],
				ty + sy*box[1],
				tx + sx*box[2],
				ty + sy*box[3],
			}
			boxes[i] = &mapped
		}
	}

	foundIdx := -1
	for i, s := range shapes {
		if s.Local == "image" || s.Local == "line" || boxes[i] == nil {
			continue
		}
		rgb, ok := svg.SolidRGB(s.State["fill"])
		if !ok {
			continue
		}
		if labDist(color.RGBToLab(rgb), plateLab) > ink.MarkNear[0] {
			continue
		}
		if min(svg.Opacity(s.State["opacity"]), svg.Opacity(s.State["fill-opacity"])) < 1.0 {
			continue
		}
		box := boxes[i]
		maxDiff := 0.0
		for k := range 4 {
			if d := math.Abs(box[k] - plate.Box[k]); d > maxDiff {
				maxDiff = d
			}
		}
		if maxDiff <= ink.MarkNear[1] {
			foundIdx = i
		}
	}
	if foundIdx < 0 {
		return nil
	}

	pad := ink.MarkNear[1]
	minX, minY, maxX, maxY := markPts[0][0], markPts[0][1], markPts[0][0], markPts[0][1]
	for _, pt := range markPts[1:] {
		if pt[0] < minX {
			minX = pt[0]
		}
		if pt[1] < minY {
			minY = pt[1]
		}
		if pt[0] > maxX {
			maxX = pt[0]
		}
		if pt[1] > maxY {
			maxY = pt[1]
		}
	}
	markBox := [4]float64{minX - pad, minY - pad, maxX + pad, maxY + pad}

	dropped := make([]*svg.Element, 0, foundIdx+1)
	for i := 0; i <= foundIdx; i++ {
		dropped = append(dropped, shapes[i].Element)
	}
	kept := 0
	for i := foundIdx + 1; i < len(shapes); i++ {
		box := boxes[i]
		if box == nil || box[2] <= markBox[0] || box[0] >= markBox[2] || box[3] <= markBox[1] || box[1] >= markBox[3] {
			dropped = append(dropped, shapes[i].Element)
		} else if markBox[0] <= box[0] && markBox[1] <= box[1] && box[2] <= markBox[2] && box[3] <= markBox[3] {
			kept++
		} else {
			return nil
		}
	}
	if kept == 0 {
		return nil
	}

	seenDropped := make(map[*svg.Element]bool, len(dropped))
	for _, el := range dropped {
		if seenDropped[el] {
			return nil
		}
		seenDropped[el] = true
	}

	referenced := svg.ReferencedIDs(root)
	iterAll := root.Iter()
	parents := make(map[*svg.Element]*svg.Element, len(iterAll))
	order := make(map[*svg.Element]int, len(iterAll))
	for idx, el := range iterAll {
		order[el] = idx
		for _, child := range el.Children {
			parents[child] = el
		}
	}

	for _, el := range dropped {
		node := el
		for node != root {
			parent := parents[node]
			if parent == nil || referenced[node.Attr("id")] || svg.IsNoRender(parent.Local) {
				return nil
			}
			node = parent
		}
	}

	indices := make([]int, len(dropped))
	for i, el := range dropped {
		indices[i] = order[el]
	}
	slices.Sort(indices)
	return indices
}

// MeasureMark returns the dropped indices and isolated mark ink for an SVG whose plate mark isolates cleanly.
// Mutates root by dropping the non-mark elements when successful.
func MeasureMark(root *svg.Element, measured *ink.Ink) *MarkData {
	if measured == nil || !measured.Reliable || measured.Plate == nil {
		return nil
	}
	plate := measured.Plate
	markPts := plate.Mark()
	if len(markPts) == 0 {
		return nil
	}
	dropped := PlateMark(root, plate)
	if dropped == nil {
		return nil
	}
	trimmed, err := svg.DropElements(root, dropped)
	if err != nil {
		return nil
	}
	grid, err := svg.SVGGrid(trimmed)
	if err != nil {
		return nil
	}
	markInk, err := ink.NewInk(grid)
	if err != nil || !markInk.Reliable {
		return nil
	}

	pad := ink.MarkNear[1]
	inside := markInk.Box[0] >= plate.Box[0]-pad &&
		markInk.Box[1] >= plate.Box[1]-pad &&
		markInk.Box[2] <= plate.Box[2]+pad &&
		markInk.Box[3] <= plate.Box[3]+pad

	minX, minY, maxX, maxY := markPts[0][0], markPts[0][1], markPts[0][0], markPts[0][1]
	for _, pt := range markPts[1:] {
		if pt[0] < minX {
			minX = pt[0]
		}
		if pt[1] < minY {
			minY = pt[1]
		}
		if pt[0] > maxX {
			maxX = pt[0]
		}
		if pt[1] > maxY {
			maxY = pt[1]
		}
	}
	holds := markInk.Box[0] <= minX+pad &&
		markInk.Box[1] <= minY+pad &&
		markInk.Box[2] >= maxX-pad &&
		markInk.Box[3] >= maxY-pad

	if !inside || !holds {
		return nil
	}
	return &MarkData{
		Drop: dropped,
		Ink:  markInk.Dump(),
	}
}

func labDist(a, b [3]float64) float64 {
	d0, d1, d2 := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(d0*d0 + d1*d1 + d2*d2)
}

// Measure decodes source once and computes the requested products ("tones", "ink", "small", "mark").
func Measure(srcFS fs.FS, sf sourceFile, wants map[string]bool) MeasureEntry {
	var entry MeasureEntry
	if wants["tones"] {
		entry.HasTones = true
	}
	if wants["ink"] {
		entry.HasInk = true
	}
	if wants["small"] {
		entry.HasSmall = true
	}
	if wants["mark"] {
		entry.HasMark = true
	}

	data, err := readSourceBytes(srcFS, sf)
	if err != nil {
		return entry
	}
	kind := raster.Sniff(data)
	switch kind {
	case "svg":
		if !wants["tones"] && !wants["ink"] && !wants["mark"] {
			return entry
		}
		root, err := svg.ParseSVG(data)
		if err != nil {
			return entry
		}
		if wants["tones"] {
			if tones, err := svg.SVGTones(root, true); err == nil {
				if lvls, ok := svg.ToneLevels(tones); ok {
					rounded := [3]float64{round6(lvls[0]), round6(lvls[1]), round6(lvls[2])}
					entry.Tones = &rounded
				}
			}
		}
		if wants["ink"] {
			if grid, err := svg.SVGGrid(root); err == nil {
				if measured, err := ink.NewInk(grid); err == nil {
					d := measured.Dump()
					entry.Ink = &d
				}
			}
		}
		if wants["mark"] {
			var measured *ink.Ink
			if entry.Ink != nil {
				measured, _ = ink.LoadInk(*entry.Ink)
			} else if grid, err := svg.SVGGrid(root); err == nil {
				measured, _ = ink.NewInk(grid)
			}
			entry.Mark = MeasureMark(root, measured)
		}
	case "png", "xpm":
		r, err := raster.DecodeRaster(data)
		if err != nil || r == nil {
			return entry
		}
		if wants["tones"] {
			tones := raster.RasterTones(r)
			if lvls, ok := svg.ToneLevels(tones); ok {
				rounded := [3]float64{round6(lvls[0]), round6(lvls[1]), round6(lvls[2])}
				entry.Tones = &rounded
				entry.Bleed = raster.FullBleed(r)
			}
		}
		if wants["ink"] {
			grid := raster.RasterGrid(r)
			if measured, err := ink.NewInk(grid); err == nil {
				d := measured.Dump()
				entry.Ink = &d
			}
		}
		if wants["small"] && max(r.Width, r.Height) > 2*raster.SmallRasterSide {
			if pngBytes, err := raster.SmallRaster(r); err == nil {
				encoded := base64.StdEncoding.EncodeToString(pngBytes)
				entry.Small = &encoded
			}
		}
	}
	return entry
}

func round6(v float64) float64 {
	r := math.Round(v*1e6) / 1e6
	if r == 0 {
		return 0
	}
	return r
}

type measuresDisk struct {
	Version int                        `json:"version"`
	Entries map[string]MeasureEntry    `json:"entries"`
	Checked map[string]json.RawMessage `json:"checked,omitempty"`
}

// PrefetchItem pairs a source file with the measurement products to ensure are cached.
type PrefetchItem struct {
	Source sourceFile
	Wants  map[string]bool
}

type resolvedSource struct {
	sf  sourceFile
	key string
}

// Measures caches vendor icon measurements (tones, ink, small raster, plate mark) and PNG checks on disk.
type Measures struct {
	path      string
	roots     []string
	srcFS     fs.FS
	wants     map[string]bool
	pngChecks *PNGChecks

	mu       sync.Mutex
	known    map[string]MeasureEntry
	used     map[string]MeasureEntry
	dirty    bool
	sources  map[sourceFile]*resolvedSource
	listings map[string][]string
}

// NewMeasures loads cached measurements from $XDG_CACHE_HOME/dux-icons/measures.json when valid.
func NewMeasures(dirs *xdg.Dirs, srcFS fs.FS, wants []string) *Measures {
	wantSet := make(map[string]bool, len(wants))
	for _, w := range wants {
		wantSet[w] = true
	}
	m := &Measures{
		srcFS:     srcFS,
		wants:     wantSet,
		pngChecks: NewPNGChecks(),
		known:     make(map[string]MeasureEntry),
		used:      make(map[string]MeasureEntry),
		sources:   make(map[sourceFile]*resolvedSource),
		listings:  make(map[string][]string),
	}
	if dirs != nil {
		m.path = filepath.Join(dirs.CacheHome, MeasuresFile)
		m.roots = dirs.IconRoots()
		raw, err := os.ReadFile(m.path)
		if err == nil {
			var disk measuresDisk
			if json.Unmarshal(raw, &disk) == nil && disk.Version == MeasureVersion && disk.Entries != nil {
				m.known = disk.Entries
				m.pngChecks.Restore(disk.Checked)
			}
		}
	}
	return m
}

func (m *Measures) PNGChecker() *PNGChecks {
	return m.pngChecks
}

// SetWants replaces the set of cached measurement kinds requested on lookup.
func (m *Measures) SetWants(wants []string) {
	wantSet := make(map[string]bool, len(wants))
	for _, w := range wants {
		wantSet[w] = true
	}
	m.mu.Lock()
	m.wants = wantSet
	m.mu.Unlock()
}

func (m *Measures) keyedDisk(source string) *resolvedSource {
	info, err := os.Stat(source)
	if err != nil {
		return nil
	}
	key := xdg.RealPath(source) + "\n" + strconv.FormatInt(info.Size(), 10) + "\n" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
	return &resolvedSource{sf: sourceFile{DiskPath: source}, key: key}
}

func (m *Measures) keyedSrc(sf sourceFile) *resolvedSource {
	data, err := readSourceBytes(m.srcFS, sf)
	if err != nil {
		return nil
	}
	sum := sha256.Sum256(data)
	key := "src:" + sf.SrcRel + "\n" + hex.EncodeToString(sum[:])
	return &resolvedSource{sf: sf, key: key}
}

func (m *Measures) cachedLocked(key string) MeasureEntry {
	if entry, ok := m.used[key]; ok {
		return entry
	}
	if known, ok := m.known[key]; ok {
		return known
	}
	return MeasureEntry{}
}

func (m *Measures) lookupLocked(sf sourceFile) (resolvedSource, MeasureEntry, bool) {
	if sf.DiskPath == "" {
		res, ok := m.sources[sf]
		if !ok {
			res = m.keyedSrc(sf)
			m.sources[sf] = res
		}
		if res == nil {
			return resolvedSource{}, MeasureEntry{}, false
		}
		return *res, m.cachedLocked(res.key), true
	}

	res, ok := m.sources[sf]
	if !ok {
		analysed := AnalysisSource(sf.DiskPath, m.roots, m.listings, m.pngChecks)
		res = m.keyedDisk(analysed)
		m.sources[sf] = res
	}
	if res == nil {
		return resolvedSource{}, MeasureEntry{}, false
	}
	entry := m.cachedLocked(res.key)
	if res.sf.DiskPath != sf.DiskPath && !entry.isEmpty() && entry.allNil() {
		m.used[res.key] = entry
		res = m.keyedDisk(sf.DiskPath)
		m.sources[sf] = res
		if res == nil {
			return resolvedSource{}, MeasureEntry{}, false
		}
		entry = m.cachedLocked(res.key)
	}
	return *res, entry, true
}

func (m *Measures) missingWants(entry MeasureEntry, want string, override map[string]bool) map[string]bool {
	target := m.wants
	if override != nil {
		target = override
	}
	var missing map[string]bool
	for w := range target {
		if target[w] && !entry.hasWant(w) {
			if missing == nil {
				missing = make(map[string]bool)
			}
			missing[w] = true
		}
	}
	if want != "" && !entry.hasWant(want) {
		if missing == nil {
			missing = make(map[string]bool)
		}
		missing[want] = true
	}
	return missing
}

func (m *Measures) entry(sf sourceFile, want string, override map[string]bool) MeasureEntry {
	for range 2 {
		m.mu.Lock()
		res, cur, ok := m.lookupLocked(sf)
		if !ok {
			m.mu.Unlock()
			return MeasureEntry{}
		}
		missing := m.missingWants(cur, want, override)
		m.mu.Unlock()

		if len(missing) > 0 {
			measured := Measure(m.srcFS, res.sf, missing)
			m.mu.Lock()
			cur = m.cachedLocked(res.key)
			cur.merge(measured)
			m.used[res.key] = cur
			m.dirty = true
			m.mu.Unlock()
		} else {
			m.mu.Lock()
			m.used[res.key] = cur
			m.mu.Unlock()
		}

		if res.sf.DiskPath == sf.DiskPath || !cur.allNil() {
			return cur
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if res, cur, ok := m.lookupLocked(sf); ok {
		_ = res
		return cur
	}
	return MeasureEntry{}
}

// Prefetch measures all uncached products across items using a bounded goroutine worker pool.
func (m *Measures) Prefetch(items []PrefetchItem) {
	type job struct {
		key     string
		source  sourceFile
		missing map[string]bool
		size    int64
	}

	m.mu.Lock()
	jobsMap := make(map[string]*job)
	var jobOrder []string
	for _, it := range items {
		res, cur, ok := m.lookupLocked(it.Source)
		if !ok {
			continue
		}
		missing := make(map[string]bool)
		for w, needed := range it.Wants {
			if needed && !cur.hasWant(w) {
				missing[w] = true
			}
		}
		if j, exists := jobsMap[res.key]; exists {
			for w := range missing {
				j.missing[w] = true
			}
		} else if len(missing) > 0 {
			var sz int64
			if res.sf.DiskPath != "" {
				if st, err := os.Stat(res.sf.DiskPath); err == nil {
					sz = st.Size()
				}
			}
			jobsMap[res.key] = &job{key: res.key, source: res.sf, missing: missing, size: sz}
			jobOrder = append(jobOrder, res.key)
		}
		if !cur.isEmpty() || len(missing) > 0 {
			m.used[res.key] = cur
		}
	}
	m.mu.Unlock()

	if len(jobOrder) == 0 {
		return
	}

	jobs := make([]*job, len(jobOrder))
	for i, k := range jobOrder {
		jobs[i] = jobsMap[k]
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].size != jobs[j].size {
			return jobs[i].size > jobs[j].size
		}
		return jobs[i].key < jobs[j].key
	})

	results := make([]MeasureEntry, len(jobs))
	workers := min(MeasureWorkers, max(1, runtime.GOMAXPROCS(0)), len(jobs))
	ch := make(chan int, len(jobs))
	for i := range jobs {
		ch <- i
	}
	close(ch)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range ch {
				results[idx] = Measure(m.srcFS, jobs[idx].source, jobs[idx].missing)
			}
		}()
	}
	wg.Wait()

	m.mu.Lock()
	for i, j := range jobs {
		cur := m.cachedLocked(j.key)
		cur.merge(results[i])
		m.used[j.key] = cur
	}
	m.dirty = true
	m.mu.Unlock()
}

func (m *Measures) dropField(sf sourceFile, want string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res, cur, ok := m.lookupLocked(sf)
	if !ok {
		return
	}
	switch want {
	case "ink":
		cur.HasInk = false
		cur.Ink = nil
	case "tones":
		cur.HasTones = false
		cur.Tones = nil
	case "small":
		cur.HasSmall = false
		cur.Small = nil
	case "mark":
		cur.HasMark = false
		cur.Mark = nil
	}
	m.used[res.key] = cur
}

// Ink returns the measured ink summary for sf, re-measuring if the cached data is invalid.
func (m *Measures) Ink(sf sourceFile, wants ...map[string]bool) *ink.Ink {
	var override map[string]bool
	if len(wants) > 0 {
		override = wants[0]
	}
	for range 2 {
		cur := m.entry(sf, "ink", override)
		if cur.Ink == nil {
			return nil
		}
		loaded, err := ink.LoadInk(*cur.Ink)
		if err == nil {
			return loaded
		}
		m.dropField(sf, "ink")
	}
	return nil
}

// Mark returns the dropped element indices and isolated mark ink for SVG sf.
func (m *Measures) Mark(sf sourceFile) ([]int, *ink.Ink, bool) {
	for range 2 {
		cur := m.entry(sf, "mark", map[string]bool{"mark": true})
		if cur.Mark == nil {
			return nil, nil, false
		}
		validDrop := true
		for _, idx := range cur.Mark.Drop {
			if idx < 0 {
				validDrop = false
				break
			}
		}
		if validDrop {
			loaded, err := ink.LoadInk(cur.Mark.Ink)
			if err == nil {
				return cur.Mark.Drop, loaded, true
			}
		}
		m.dropField(sf, "mark")
	}
	return nil, nil, false
}

// Levels returns the cached or freshly measured (low, body, high) luminance levels for sf.
func (m *Measures) Levels(sf sourceFile, wants ...map[string]bool) ([3]float64, bool) {
	lv, _, ok := m.Tones(sf, wants...)
	return lv, ok
}

// Tones is Levels plus whether the art is a full-bleed raster.
func (m *Measures) Tones(sf sourceFile, wants ...map[string]bool) ([3]float64, bool, bool) {
	var override map[string]bool
	if len(wants) > 0 {
		override = wants[0]
	}
	cur := m.entry(sf, "tones", override)
	if cur.Tones == nil {
		return [3]float64{}, false, false
	}
	return *cur.Tones, cur.Bleed, true
}

// Small returns PNG bytes for small-panel icons when sf is a PNG larger than twice SmallRasterSide.
func (m *Measures) Small(sf sourceFile, outline bool, levels *[3]float64) []byte {
	if sf.DiskPath == "" {
		return nil
	}
	w, h, ok := raster.PNGDims(sf.DiskPath)
	if !ok || max(w, h) <= 2*raster.SmallRasterSide {
		return nil
	}
	var measuredInk *ink.Ink
	if outline {
		measuredInk = m.Ink(sf)
	}
	m.mu.Lock()
	roots := m.roots
	listings := m.listings
	m.mu.Unlock()
	for _, sibling := range SiblingRasters(sf.DiskPath, raster.SmallRasterSide, roots, listings) {
		data := RasterCopy(sibling, [2]int{w, h}, raster.SmallRasterSide, false, m.pngChecks)
		if data != nil && m.alike(sourceFile{DiskPath: sibling}, measuredInk, levels) {
			return data
		}
	}

	for range 2 {
		cur := m.entry(sf, "small", nil)
		if cur.Small == nil {
			return nil
		}
		data, err := base64.StdEncoding.DecodeString(*cur.Small)
		if err == nil {
			if _, _, perr := m.pngChecks.Check(data); perr == nil {
				return data
			}
		}
		m.dropField(sf, "small")
	}
	return nil
}

func (m *Measures) alike(sibling sourceFile, measuredInk *ink.Ink, levels *[3]float64) bool {
	wants := make(map[string]bool, 2)
	if measuredInk != nil {
		wants["ink"] = true
	}
	if levels != nil {
		wants["tones"] = true
	}
	if measuredInk != nil {
		other := m.Ink(sibling, wants)
		if other == nil || !ink.SameOutline(measuredInk, other) {
			return false
		}
	}
	if levels != nil {
		other, ok := m.Levels(sibling, wants)
		if !ok {
			return false
		}
		for i := range 3 {
			if math.Abs(levels[i]-other[i]) > ink.SmallAlikeTone {
				return false
			}
		}
	}
	return true
}

// Save writes measures.json atomically on a best-effort basis and removes retired cache files.
func (m *Measures) Save(prune bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.path == "" {
		return
	}
	var entries map[string]MeasureEntry
	if prune {
		entries = make(map[string]MeasureEntry, len(m.used))
		for k, v := range m.used {
			entries[k] = v
		}
	} else {
		entries = make(map[string]MeasureEntry, len(m.known)+len(m.used))
		for k, v := range m.known {
			entries[k] = v
		}
		for k, v := range m.used {
			entries[k] = v
		}
	}
	keysSame := len(entries) == len(m.known)
	if keysSame {
		for k := range entries {
			if _, ok := m.known[k]; !ok {
				keysSame = false
				break
			}
		}
	}
	if !m.dirty && !m.pngChecks.isDirty() && keysSame {
		return
	}

	checkedRaw := make(map[string]json.RawMessage)
	for k, v := range m.pngChecks.Dump(prune) {
		b, err := json.Marshal(v)
		if err == nil {
			checkedRaw[k] = b
		}
	}

	payload := measuresDisk{
		Version: MeasureVersion,
		Entries: entries,
		Checked: checkedRaw,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	encoded = append(encoded, '\n')

	parent := filepath.Dir(m.path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(parent, ".measures-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, m.path); err != nil {
		return
	}
	cleanup = false
	m.dirty = false
	for _, old := range retiredCache {
		_ = os.Remove(filepath.Join(parent, old))
	}
}

// VendorInk measures and returns the Ink summary of a single disk icon file without caching.
func VendorInk(path string) *ink.Ink {
	return NewMeasures(nil, nil, []string{"tones", "ink"}).Ink(sourceFile{DiskPath: path})
}
