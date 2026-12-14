package ink

import "math"

// Legibility describes a one-color glyph as it reads at dock size.
type Legibility struct {
	// Side is the glyph's longer side in dock pixels.
	Side int
	// Fill is the inked share of the glyph's square box.
	Fill float64
	// Holes is the share of the glyph's outline left open inside it.
	Holes float64
	// Blur is the share of drawn pixels too faint or too fine to come out as ink.
	Blur float64
}

// MeasureLegibility resamples an n-by-n glyph coverage map spanning span dock pixels and measures it there.
func MeasureLegibility(alpha []float64, n int, span float64) Legibility {
	if n <= 0 || len(alpha) != n*n || !(span > 0) {
		return Legibility{}
	}
	m := min(n, max(LegibleMinGrid, int(math.Round(span))))
	dock := resample(alpha, n, m)

	x0, y0, x1, y1 := m, m, -1, -1
	inked, drawn, solid := 0, 0, 0
	for i, a := range dock {
		if a > InkFaint {
			drawn++
		}
		if a >= LegibleSolid {
			solid++
		}
		if a < InkAlpha {
			continue
		}
		inked++
		col, row := i%m, i/m
		x0, y0 = min(x0, col), min(y0, row)
		x1, y1 = max(x1, col), max(y1, row)
	}
	if inked == 0 {
		return Legibility{Blur: 1}
	}
	sideCells := max(x1-x0, y1-y0) + 1

	// Clear pixels in the box that no path from its border reaches are holes.
	w, h := x1-x0+3, y1-y0+3
	seen := make([]bool, w*h)
	bare := func(x, y int) bool {
		return x < 0 || y < 0 || x >= m || y >= m || dock[y*m+x] < InkAlpha
	}
	open := func(c, r int) bool { return bare(c+x0-1, r+y0-1) }
	stack := []int{0}
	seen[0] = true
	reached := 0
	for len(stack) > 0 {
		at := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		reached++
		c, r := at%w, at/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nc, nr := c+d[0], r+d[1]
			if nc < 0 || nr < 0 || nc >= w || nr >= h {
				continue
			}
			if k := nr*w + nc; !seen[k] && open(nc, nr) {
				seen[k] = true
				stack = append(stack, k)
			}
		}
	}
	holes := w*h - inked - reached

	return Legibility{
		Side:  int(math.Round(float64(sideCells) * span / float64(m))),
		Fill:  float64(inked) / float64(sideCells*sideCells),
		Holes: float64(holes) / float64(holes+inked),
		Blur:  float64(drawn-solid) / float64(drawn),
	}
}

// Readable reports whether the glyph reads as a mark: big enough, crisp, and not a featureless blob.
func (l Legibility) Readable() bool {
	switch {
	case l.Side < LegibleMinSide:
		return false
	case l.Blur > LegibleMaxBlur:
		return false
	case l.Fill > LegibleBlobFill && l.Holes < LegibleMinHoles:
		return false
	}
	return true
}

// resample box-filters an n-by-n map down to m-by-m by area.
func resample(src []float64, n, m int) []float64 {
	if m == n {
		return src
	}
	type tap struct {
		at int
		w  float64
	}
	ratio := float64(n) / float64(m)
	taps := make([][]tap, m)
	for t := range m {
		lo, hi := float64(t)*ratio, float64(t+1)*ratio
		for s := int(lo); s < n && float64(s) < hi; s++ {
			if w := math.Min(hi, float64(s+1)) - math.Max(lo, float64(s)); w > 0 {
				taps[t] = append(taps[t], tap{s, w / ratio})
			}
		}
	}
	out := make([]float64, m*m)
	for r := range m {
		for c := range m {
			sum := 0.0
			for _, tr := range taps[r] {
				row := tr.at * n
				for _, tc := range taps[c] {
					sum += src[row+tc.at] * tr.w * tc.w
				}
			}
			out[r*m+c] = sum
		}
	}
	return out
}
