package build

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
	"github.com/duxlabs-dev/dux-icons/internal/svg"
	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

// Bump the algorithm version when the gate changes independently of these constants.
var legibilityKey = fmt.Sprintf("v2-%x", sha256.Sum256(fmt.Append(nil, [...]float64{
	ink.LegibleDock, ink.LegibleMinGrid, ink.LegibleSolid, ink.LegibleMinSide,
	ink.LegibleMaxBlur, ink.LegibleBlobFill, ink.LegibleMinHoles, ink.InkAlpha, ink.InkFaint, color.TintHueChroma, color.TintHueSpread,
	raster.InkGridSize, raster.InkSampleCount, color.Canvas, color.GlyphGuess, color.GlyphSize, color.CutoutMargin,
})))

type glyphGuess struct {
	Stage    string     `json:"stage"`
	Row      [5]float64 `json:"row"`
	Readable bool       `json:"readable"`
}

func (m *Measures) glyphGuess(sf sourceFile, root *svg.Element, size float64) (glyphGuess, error) {
	var src *resolvedSource
	if sf.DiskPath != "" {
		src = m.keyedDisk(sf.DiskPath)
	} else {
		src = m.keyedSrc(sf)
	}
	var key string
	if src != nil {
		key = "glyph-" + legibilityKey + ":" + strconv.FormatFloat(size, 'g', -1, 64) + "\n" + src.key
		m.mu.Lock()
		entry := m.cachedLocked(key)
		if entry.Glyph != nil {
			m.used[key] = entry
			m.mu.Unlock()
			return *entry.Glyph, nil
		}
		m.mu.Unlock()
	}
	stage, row, err := svg.SVGTint(root)
	if err != nil {
		return glyphGuess{}, err
	}
	guess := glyphGuess{Stage: stage, Row: row, Readable: legible(svgGlyphLegibility(root, row, size))}
	if key != "" {
		m.mu.Lock()
		m.used[key] = MeasureEntry{Glyph: &guess}
		m.dirty = true
		m.mu.Unlock()
	}
	return guess, nil
}

// svgGlyphLegibility measures root drawn as a glyph at size through the alpha row GlyphWrap applies.
func svgGlyphLegibility(root *svg.Element, alphaRow [5]float64, size float64) (ink.Legibility, bool) {
	scale, err := svg.GlyphScale(root, size)
	if err != nil {
		return ink.Legibility{}, false
	}
	grid, err := svg.SVGGrid(root)
	if err != nil || !grid.Reliable {
		return ink.Legibility{}, false
	}
	alpha := make([]float64, len(grid.Alpha))
	for i, a := range grid.Alpha {
		if a <= 0 || alphaRow == color.SolidAlpha {
			alpha[i] = a
			continue
		}
		c := grid.Color(i)
		v := alphaRow[0]*c[0] + alphaRow[1]*c[1] + alphaRow[2]*c[2] + alphaRow[3]*a + alphaRow[4]
		alpha[i] = a * min(1, max(0, v))
	}
	return ink.MeasureLegibility(alpha, grid.N, ink.LegibleDock*scale), true
}

// cutoutMask reads the supplied PNG once and measures it as a luminance mask on a cache miss.
func (m *Measures) cutoutMask(path string) (svg.CutoutMask, bool) {
	if !filepath.IsAbs(path) {
		return svg.CutoutMask{}, false
	}
	path = xdg.RealPath(path)
	state := xdg.FileState(path)
	if state == "-" {
		return svg.CutoutMask{}, false
	}
	data, err := raster.ReadSource(path)
	if err != nil {
		return svg.CutoutMask{}, false
	}
	w, h, err := m.PNGChecker().Check(data)
	if err != nil {
		return svg.CutoutMask{}, false
	}
	if !m.cutoutReadable(path, state, data) {
		return svg.CutoutMask{}, false
	}
	return svg.NewCutoutMask(data, w, h), true
}

func (m *Measures) cutoutReadable(path, state string, data []byte) bool {
	key := "cutout-" + legibilityKey + ":" + path + "\n" + state
	// A source replaced during the read must not use or store a decision for the old file.
	cacheable := xdg.FileState(path) == state
	if cacheable {
		m.mu.Lock()
		entry := m.cachedLocked(key)
		if entry.CutoutReadable != nil {
			m.used[key] = entry
			m.mu.Unlock()
			return *entry.CutoutReadable
		}
		m.mu.Unlock()
	}
	readable := true
	if r, err := raster.DecodeRaster(data); err == nil {
		readable = cutoutRasterLegibility(r).Readable()
	}
	if cacheable {
		m.mu.Lock()
		m.used[key] = MeasureEntry{CutoutReadable: &readable}
		m.dirty = true
		m.mu.Unlock()
	}
	return readable
}

func cutoutRasterLegibility(r *raster.Raster) ink.Legibility {
	grid := raster.RasterGrid(r)
	alpha := make([]float64, len(grid.Alpha))
	for i, a := range grid.Alpha {
		if a > 0 {
			c := grid.Color(i)
			alpha[i] = a * min(1, 0.2126*c[0]+0.7152*c[1]+0.0722*c[2])
		}
	}
	span := ink.LegibleDock * color.GlyphSize / (1 - 2*color.CutoutMargin)
	return ink.MeasureLegibility(alpha, grid.N, span)
}
