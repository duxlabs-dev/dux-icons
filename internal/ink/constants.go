// Package ink measures vendor art weight on the 64x64 canvas, detects backing plates,
// and computes optical, bleed, reach, and mark-alone placements inside template tile shapes.
package ink

import (
	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

const (
	InkGridSize = raster.InkGridSize
	InkSamples  = raster.InkSampleCount
	InkAlpha    = 0.5
	InkFaint    = 0.15

	OpticalCover   = 0.5
	OpticalDensity = 0.25
	OpticalPull    = 0.5
	OpticalShift   = 0.04
	OpticalMargin  = 4.0
	OpticalSpan    = 1.08

	PlateAlpha      = 250.0 / 255.0
	PlateRim        = 0.1
	PlateLightNear  = 26.0
	PlateChromaNear = 6.5
	PlateStarts     = 3
	PlateFitSteps   = 3
	PlateMinFitted  = 16
	PlateMaxCover   = 0.97
	PlateSpan       = 0.6
	PlateBandFill   = 0.72
	PlateFill       = 0.7
	PlateSolid      = 0.95
	PlateBand       = 3
	PlateMark       = 0.03

	BleedOver   = 0.5
	BleedRatio  = 1.16
	BleedMargin = 1.0
	BleedID     = color.BleedID

	SmallAlikeSlack = 3
	SmallAlikeTone  = 0.08

	// A guessed glyph is judged as drawn at LegibleDock pixels.
	LegibleDock     = 48.0
	LegibleMinGrid  = 8
	LegibleSolid    = 0.8
	LegibleMinSide  = 12
	LegibleMaxBlur  = 0.72
	LegibleBlobFill = 0.6
	LegibleMinHoles = 0.05
)

var (
	OpticalScale    = [2]float64{0.5, 2.0}
	PlateOuter      = [2]float64{0.16, 0.32}
	PlateBandShare  = [2]float64{0.55, 0.6}
	PlateArtCover   = [2]float64{0.3, 0.15}
	PlateSquareBand = [2]float64{0.8, 0.95}
	PlateRoundBand  = [2]float64{0.8, 0.93}
	MarkNear        = [2]float64{6.0, 2.0}
	FitStyles       = [2]string{"color", "tinted"}
)

// Point is a 2D coordinate in canvas units.
type Point = [2]float64

// Run records the inclusive column span and active cell count of a single grid row.
type Run struct {
	First int
	Last  int
	Count int
}

// PlateData is the JSON-serializable representation of a detected backing Plate.
type PlateData struct {
	Box   [4]float64 `json:"box"`
	Cover float64    `json:"cover"`
	Color string     `json:"color"`
	Runs  string     `json:"runs"`
	Marks string     `json:"marks"`
	Cells string     `json:"cells"`
}

// InkData is the JSON-serializable representation of Ink measurements for caching.
type InkData struct {
	Box      [4]float64 `json:"box"`
	Cover    float64    `json:"cover"`
	Center   Point      `json:"center"`
	Runs     string     `json:"runs"`
	Reliable *bool      `json:"reliable,omitempty"`
	Plate    *PlateData `json:"plate,omitempty"`
}
