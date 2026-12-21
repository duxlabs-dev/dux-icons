// Adapted from Dux Shell colorseed tests, copyright (c) 2025 Avenge Media LLC (MIT). See LICENSE.

package ink

import (
	"image"
	imgcolor "image/color"
	"math"
	"testing"
)

func gray(v uint8) imgcolor.NRGBA {
	return imgcolor.NRGBA{R: v, G: v, B: v, A: 255}
}

// alphaAt reads the cut-out at a point given as a fraction of its side.
func alphaAt(img *image.NRGBA, fx, fy float64) uint8 {
	return img.NRGBAAt(int(fx*float64(CutoutDim)), int(fy*float64(CutoutDim))).A
}

// markBounds is the box of the cut-out's at least half opaque pixels.
func markBounds(img *image.NRGBA) image.Rectangle {
	box := image.Rectangle{}
	for y := range CutoutDim {
		for x := range CutoutDim {
			if img.NRGBAAt(x, y).A >= 128 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

func TestCutout(t *testing.T) {
	white, red, green, blue := gray(255),
		imgcolor.NRGBA{R: 0xe5, G: 0x39, B: 0x35, A: 255},
		imgcolor.NRGBA{R: 0x2e, G: 0x7d, B: 0x32, A: 255},
		imgcolor.NRGBA{R: 0x1e, G: 0x88, B: 0xe5, A: 255}
	plus := func(ex, ey float64) bool {
		return (math.Abs(ex) < 0.4 && math.Abs(ey) < 0.1) || (math.Abs(ex) < 0.1 && math.Abs(ey) < 0.4)
	}
	tests := []struct {
		name  string
		draw  func(ex, ey float64) (imgcolor.NRGBA, bool)
		stage string
		// Points of the cut-out, as fractions of its side, that must be the mark and that must be clear.
		mark, clear [][2]float64
	}{
		{
			name: "a plus on a round plate keeps the plus alone",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if plus(ex, ey) {
					return white, true
				}
				return blue, math.Hypot(ex, ey) <= 1
			},
			stage: StagePlateStrip,
			mark:  [][2]float64{{0.5, 0.5}, {0.1, 0.5}, {0.5, 0.9}},
			clear: [][2]float64{{0.2, 0.2}, {0.8, 0.8}, {0.02, 0.02}},
		},
		{
			// A flat plate color is up to 60 away from the plate at its top and bottom.
			name: "a plate shaded top to bottom strips as cleanly",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if plus(ex, ey) {
					return white, true
				}
				shade := uint8(90 + 35*ey)
				return imgcolor.NRGBA{R: shade / 3, G: shade / 2, B: shade + 60, A: 255}, math.Hypot(ex, ey) <= 1
			},
			stage: StagePlateStrip,
			mark:  [][2]float64{{0.5, 0.5}, {0.5, 0.9}},
			clear: [][2]float64{{0.2, 0.2}, {0.8, 0.8}, {0.2, 0.8}, {0.8, 0.2}},
		},
		{
			name: "an open silhouette keeps its shape, its dark half fainter",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if math.Abs(ex-ey) < 0.3 {
					return imgcolor.NRGBA{R: 0x1e, G: 0x88, B: 0xe5, A: 255}, true
				}
				return imgcolor.NRGBA{R: 0x0b, G: 0x34, B: 0x58, A: 255}, math.Abs(ex+ey) < 0.3
			},
			stage: StageDepthSil,
			mark:  [][2]float64{{0.5, 0.5}, {0.15, 0.15}},
			clear: [][2]float64{{0.5, 0.1}, {0.1, 0.5}},
		},
		{
			name: "a full-bleed circle of two colors loses its white ring and the seam between them",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				r := math.Hypot(ex, ey)
				switch {
				case r > 1:
					return imgcolor.NRGBA{}, false
				case r > 0.35 && r < 0.5:
					return white, true
				case r <= 0.35:
					return blue, true
				case ex < 0:
					return red, true
				}
				return green, true
			},
			stage: StageCutoutSil,
			mark:  [][2]float64{{0.5, 0.5}, {0.2, 0.5}, {0.8, 0.5}},
			clear: [][2]float64{{0.31, 0.5}, {0.69, 0.5}, {0.5, 0.1}, {0.5, 0.9}},
		},
		{
			// Ghostty: a shaded bevel round a dark, dotted screen with a bright ghost.
			name: "a framed dark tile keeps its bright marks and its frame",
			draw: func(ex, ey float64) (imgcolor.NRGBA, bool) {
				if max(math.Abs(ex), math.Abs(ey)) > 0.85 {
					return gray(uint8(120 + 100*(ex+ey)/2)), true
				}
				if math.Abs(ex) < 0.25 && math.Abs(ey) < 0.25 {
					return white, true
				}
				if (int((ex+1)*12)+int((ey+1)*12))%2 == 0 {
					return imgcolor.NRGBA{R: 0x08, G: 0x18, B: 0x70, A: 255}, true
				}
				return imgcolor.NRGBA{R: 0x10, G: 0x18, B: 0x40 + uint8(10*ex), A: 255}, true
			},
			stage: StageTileLuma,
			mark:  [][2]float64{{0.5, 0.5}},
			clear: [][2]float64{{0.25, 0.5}, {0.5, 0.75}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
			paintCutout(img, tc.draw)
			cut, stage, ok := Cutout(img)
			if !ok || stage != tc.stage || cut.Bounds() != image.Rect(0, 0, CutoutDim, CutoutDim) {
				t.Fatalf("cutout stage = %q, ok=%v, want %q and a framed mark", stage, ok, tc.stage)
			}
			for i := 0; i < len(cut.Pix); i += 4 {
				if cut.Pix[i] != 255 || cut.Pix[i+1] != 255 || cut.Pix[i+2] != 255 {
					t.Fatalf("expected white RGB at pixel %d", i/4)
				}
			}
			for _, p := range tc.mark {
				if a := alphaAt(cut, p[0], p[1]); a <= 128 {
					t.Errorf("mark at %v has alpha %d, want > 128", p, a)
				}
			}
			for _, p := range tc.clear {
				if a := alphaAt(cut, p[0], p[1]); a >= 16 {
					t.Errorf("clear point at %v has alpha %d, want < 16", p, a)
				}
			}

			box := markBounds(cut)
			long := max(box.Dx(), box.Dy())
			if math.Abs(float64(long)-float64(CutoutDim)/(1+2*cutoutMargin)) > 6 ||
				math.Abs(float64(box.Min.X+box.Max.X)/2-CutoutDim/2) > 3 ||
				math.Abs(float64(box.Min.Y+box.Max.Y)/2-CutoutDim/2) > 3 {
				t.Errorf("mark is not centered at the expected size: %v", box)
			}
		})
	}

	_, _, ok := Cutout(image.NewNRGBA(image.Rect(0, 0, 64, 64)))
	if ok {
		t.Fatal("an empty logo produced a cutout")
	}
}

// The darker of two parts of an open logo keeps less alpha, so a fold still reads.
func TestCutoutDepthShades(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	paintCutout(img, func(ex, ey float64) (imgcolor.NRGBA, bool) {
		if math.Abs(ex-ey) < 0.3 {
			return imgcolor.NRGBA{R: 0x1e, G: 0x88, B: 0xe5, A: 255}, true
		}
		return imgcolor.NRGBA{R: 0x0b, G: 0x34, B: 0x58, A: 255}, math.Abs(ex+ey) < 0.3
	})
	cut, _, ok := Cutout(img)
	if !ok {
		t.Fatal("could not cut out the logo")
	}
	light, dark := alphaAt(cut, 0.15, 0.15), alphaAt(cut, 0.85, 0.15)
	if light != 255 || math.Abs(depthFloor*255-float64(dark)) > 8 {
		t.Errorf("light alpha = %d, dark alpha = %d", light, dark)
	}
}

// A light body outlined in near-black on a plate cuts to a solid body with its lines cut out.
func TestCutoutOutlinedBodyOnPlate(t *testing.T) {
	pink := imgcolor.NRGBA{R: 0xfa, G: 0xa2, B: 0xca, A: 255}
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	paintCutout(img, func(ex, ey float64) (imgcolor.NRGBA, bool) {
		r := math.Hypot(ex, ey)
		switch {
		case math.Hypot(math.Abs(ex)-0.2, ey+0.1) < 0.08:
			return gray(0), true
		case r <= 0.5:
			return gray(255), true
		case r <= 0.58:
			return gray(0), true
		}
		return pink, r <= 1
	})
	cut, stage, ok := Cutout(img)
	if !ok || stage != StagePlateStrip {
		t.Fatalf("cutout stage = %q, ok=%v, want %q", stage, ok, StagePlateStrip)
	}
	// The body spans the frame: e maps to 0.5 + e/(1+2·cutoutMargin).
	at := func(ex, ey float64) uint8 {
		s := 1 + 2*cutoutMargin
		return alphaAt(cut, 0.5+ex/s, 0.5+ey/s)
	}
	for _, p := range [][2]float64{{0, 0}, {0, 0.25}, {-0.35, 0.2}} {
		if a := at(p[0], p[1]); a < 250 {
			t.Errorf("body at %v has alpha %d, want solid", p, a)
		}
	}
	for _, p := range [][2]float64{{0.2, -0.1}, {-0.2, -0.1}} {
		if a := at(p[0], p[1]); a >= 16 {
			t.Errorf("eye at %v has alpha %d, want clear", p, a)
		}
	}
	if a := alphaAt(cut, 0.01, 0.5); a >= 16 {
		t.Errorf("outline has alpha %d, want clear", a)
	}
}

// A face one pixel across has no radius to measure the inner square by, so it is no tile.
func TestTileLumaNeedsAFace(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 10))
	for y := range 10 {
		v := uint8(0)
		if y >= 8 {
			v = 255
		}
		img.SetNRGBA(1, y, gray(v))
	}
	_, ok := tileLuma(img)
	if ok {
		t.Fatal("a one-pixel face counted as a tile")
	}
}

func paintCutout(img *image.NRGBA, draw func(float64, float64) (imgcolor.NRGBA, bool)) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			ex := 2*float64(x-b.Min.X)/float64(b.Dx()-1) - 1
			ey := 2*float64(y-b.Min.Y)/float64(b.Dy()-1) - 1
			if pixel, ok := draw(ex, ey); ok {
				img.SetNRGBA(x, y, pixel)
			}
		}
	}
}
