package ink

import (
	"math"
	"testing"
)

// cutoutSpan is how many dock pixels a cut-out's grid spans.
const cutoutSpan = 31.6

func paint(n int, inked func(x, y float64) bool) []float64 {
	alpha := make([]float64, n*n)
	for r := range n {
		for c := range n {
			if inked(float64(c)+0.5, float64(r)+0.5) {
				alpha[r*n+c] = 1
			}
		}
	}
	return alpha
}

func TestLegibilitySolidBlobFails(t *testing.T) {
	n := InkGridSize
	disc := paint(n, func(x, y float64) bool { return math.Hypot(x-48, y-48) < 42 })
	l := MeasureLegibility(disc, n, cutoutSpan)
	if l.Readable() {
		t.Fatalf("a solid disc should not read as a glyph: %+v", l)
	}
	if l.Fill < LegibleBlobFill || l.Holes >= LegibleMinHoles {
		t.Fatalf("a solid disc should measure as a full outline with no holes: %+v", l)
	}
}

func TestLegibilityMarkWithHolesPasses(t *testing.T) {
	n := InkGridSize
	// A disc with a window cut through it, like a camera or a lock.
	mark := paint(n, func(x, y float64) bool {
		d := math.Hypot(x-48, y-48)
		window := math.Abs(x-48) < 14 && math.Abs(y-48) < 10
		return d < 42 && !window
	})
	l := MeasureLegibility(mark, n, cutoutSpan)
	if !l.Readable() {
		t.Fatalf("a disc with a window should read: %+v", l)
	}
	if l.Holes < LegibleMinHoles {
		t.Fatalf("the window should count as a hole: %+v", l)
	}

	// Open line art with no holes but no bulk either still reads.
	cross := paint(n, func(x, y float64) bool {
		return (math.Abs(x-y) < 6 || math.Abs(x+y-96) < 6) && x > 8 && x < 88
	})
	if l := MeasureLegibility(cross, n, cutoutSpan); !l.Readable() {
		t.Fatalf("an X should read: %+v", l)
	}
}

func TestLegibilityTinyTextFails(t *testing.T) {
	n := InkGridSize
	// Lines of text a few grid cells tall: under two dock pixels once drawn.
	text := paint(n, func(x, y float64) bool {
		line, col := int(y)%8, int(x)%3
		return x > 6 && x < 90 && y > 14 && y < 82 && line < 5 && col < 2 && (int(x)/9+int(y)/8)%4 != 0
	})
	l := MeasureLegibility(text, n, cutoutSpan)
	if l.Readable() {
		t.Fatalf("tiny text should not read as a glyph: %+v", l)
	}
	if l.Blur <= LegibleMaxBlur {
		t.Fatalf("tiny text should blur into gray at dock size: %+v", l)
	}

	// The same lines drawn large enough are crisp again.
	if l := MeasureLegibility(text, n, 4*cutoutSpan); l.Blur > LegibleMaxBlur {
		t.Fatalf("text four times larger should not blur: %+v", l)
	}
}

func TestLegibilityFaintAndSmallFail(t *testing.T) {
	n := InkGridSize
	faint := paint(n, func(x, y float64) bool { return math.Abs(x-48) < 30 && math.Abs(y-48) < 30 && int(x+y)%10 < 5 })
	for i := range faint {
		faint[i] *= 0.4
	}
	if l := MeasureLegibility(faint, n, cutoutSpan); l.Readable() {
		t.Fatalf("a faint glyph should not read: %+v", l)
	}

	speck := paint(n, func(x, y float64) bool { return math.Hypot(x-48, y-48) < 12 && math.Hypot(x-48, y-48) > 6 })
	if l := MeasureLegibility(speck, n, cutoutSpan); l.Readable() || l.Side >= LegibleMinSide {
		t.Fatalf("a ring a quarter of the glyph box should be too small: %+v", l)
	}

	if l := MeasureLegibility(make([]float64, n*n), n, cutoutSpan); l.Readable() {
		t.Fatalf("an empty glyph should not read: %+v", l)
	}
}

func TestLegibilitySideUsesDockPixels(t *testing.T) {
	n := InkGridSize
	ring := paint(n, func(x, y float64) bool {
		r := math.Hypot(x-48, y-48)
		return r < 4.5 && r > 2
	})
	if l := MeasureLegibility(ring, n, 288); l.Side != 24 || !l.Readable() {
		t.Fatalf("a magnified ring should read at dock size: %+v", l)
	}
}

func TestLegibilityDeterministicAndResampleKeepsCoverage(t *testing.T) {
	n := InkGridSize
	mark := paint(n, func(x, y float64) bool { return math.Hypot(x-40, y-52) < 30 })
	a, b := MeasureLegibility(mark, n, cutoutSpan), MeasureLegibility(mark, n, cutoutSpan)
	if a != b {
		t.Fatalf("same map measured twice differs: %+v vs %+v", a, b)
	}
	sum := func(v []float64) float64 {
		s := 0.0
		for _, x := range v {
			s += x
		}
		return s
	}
	m := 31
	down := resample(mark, n, m)
	scale := float64(n*n) / float64(m*m)
	if got, want := sum(down)*scale, sum(mark); math.Abs(got-want) > 1e-6*want {
		t.Fatalf("resample lost coverage: %v vs %v", got, want)
	}
}
