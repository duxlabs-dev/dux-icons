package raster

import (
	"encoding/base64"
	"fmt"
	"image"
	stdcolor "image/color"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

// Raster holds a decoded untrusted raster image as straight 8-bit NRGBA pixels.
type Raster struct {
	Width  int
	Height int
	Format string
	Image  *image.NRGBA
}

// Tone is one sampled pixel luminance paired with its alpha weight.
type Tone struct {
	Luma   float64
	Weight float64
}

// InkGrid holds sampled art on the 96x96 canvas grid as alpha and premultiplied RGB per cell.
type InkGrid struct {
	N        int
	Reliable bool
	Alpha    []float64
	RGB      [][3]float64
}

// NewInkGrid constructs an empty InkGrid of side n (defaults to InkGridSize when n <= 0).
func NewInkGrid(n int) *InkGrid {
	if n <= 0 {
		n = InkGridSize
	}
	return &InkGrid{
		N:        n,
		Reliable: true,
		Alpha:    make([]float64, n*n),
		RGB:      make([][3]float64, n*n),
	}
}

// Paint blends rgb (0-1 channels) at alpha over cells using Porter-Duff source-over on premultiplied RGB.
func (g *InkGrid) Paint(cells []int, rgb [3]float64, alpha float64) {
	keep := 1.0 - alpha
	r0, g0, b0 := rgb[0]*alpha, rgb[1]*alpha, rgb[2]*alpha
	if alpha == 1.0 {
		for _, idx := range cells {
			a := g.Alpha[idx]
			g.Alpha[idx] = a + (1.0 - a)
			g.RGB[idx] = [3]float64{r0, g0, b0}
		}
		return
	}
	for _, idx := range cells {
		c := g.RGB[idx]
		g.Alpha[idx] += alpha * (1.0 - g.Alpha[idx])
		g.RGB[idx] = [3]float64{r0 + c[0]*keep, g0 + c[1]*keep, b0 + c[2]*keep}
	}
}

// Color returns the un-premultiplied 0-1 RGB color of cell index.
func (g *InkGrid) Color(index int) [3]float64 {
	a := g.Alpha[index]
	if a == 0 {
		a = 1.0
	}
	c := g.RGB[index]
	return [3]float64{c[0] / a, c[1] / a, c[2] / a}
}

// DecodeRaster sniffs data and decodes PNG, JPEG, or XPM3 images within size and bomb limits.
func DecodeRaster(data []byte) (*Raster, error) {
	kind := Sniff(data)
	switch kind {
	case "png":
		img, err := DecodePNG(data)
		if err != nil {
			return nil, err
		}
		return &Raster{Width: img.Rect.Dx(), Height: img.Rect.Dy(), Format: "png", Image: img}, nil
	case "jpeg":
		img, err := DecodeJPEG(data)
		if err != nil {
			return nil, err
		}
		return &Raster{Width: img.Rect.Dx(), Height: img.Rect.Dy(), Format: "jpeg", Image: img}, nil
	case "xpm":
		img, err := DecodeXPM(data)
		if err != nil {
			return nil, err
		}
		return &Raster{Width: img.Rect.Dx(), Height: img.Rect.Dy(), Format: "xpm", Image: img}, nil
	default:
		return nil, color.NewSkip("unsupported-format")
	}
}

// ImageMarkup formats a base64-encoded <image> element fitted into slot.
func ImageMarkup(mime string, data []byte, width, height int, slot color.Slot) (string, error) {
	if width <= 0 || width > MaxRasterSide || height <= 0 || height > MaxRasterSide {
		return "", color.NewSkip("bad-image-size")
	}
	x, y, w, h := slot.FitBox(float64(width), float64(height))
	encoded := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf(
		`<image x="%s" y="%s" width="%s" height="%s" preserveAspectRatio="none" xlink:href="data:%s;base64,%s"/>`,
		color.Fmt(x), color.Fmt(y), color.Fmt(w), color.Fmt(h), mime, encoded,
	), nil
}

const pngDataURI = "data:image/png;base64,"

var base64RunRe = regexp.MustCompile(`^[A-Za-z0-9+/=]*`)

// SwapSmallRaster replaces the single embedded PNG data URI in content with data, or leaves content unchanged.
func SwapSmallRaster(content string, data []byte) string {
	if len(data) == 0 || strings.Count(content, pngDataURI) != 1 {
		return content
	}
	start := strings.Index(content, pngDataURI)
	payloadStart := start + len(pngDataURI)
	match := base64RunRe.FindString(content[payloadStart:])
	return content[:start] + pngDataURI + base64.StdEncoding.EncodeToString(data) + content[payloadStart+len(match):]
}

// InkSamples returns the pixel column and row indices sampled per 96x96 InkGrid cell (-1 when off the image).
func InkSamples(width, height int) (cols [][]int, rows [][]int) {
	unit := color.Canvas / float64(InkGridSize)
	full := color.Slot{X: 0, Y: 0, Size: color.Canvas}
	bx, by, bw, bh := full.FitBox(float64(width), float64(height))

	var offsets [InkSampleCount]float64
	for k := range InkSampleCount {
		offsets[k] = (float64(k) + 0.5) / float64(InkSampleCount)
	}

	axis := func(start, span float64, size int) [][]int {
		out := make([][]int, InkGridSize)
		for i := range InkGridSize {
			cell := make([]int, InkSampleCount)
			for k, o := range offsets {
				p := int((((float64(i) + o) * unit) - start) / span * float64(size))
				if p < 0 || p >= size {
					p = -1
				}
				cell[k] = p
			}
			out[i] = cell
		}
		return out
	}

	return axis(bx, bw, width), axis(by, bh, height)
}

// SmallSamples returns the pixel columns and rows averaged into each output pixel of SmallRaster.
func SmallSamples(width, height int) (cols [][]int, rows [][]int) {
	side := max(width, height)
	axis := func(size int) [][]int {
		out := max(1, int(math.RoundToEven(float64(SmallRasterSide*size)/float64(side))))
		res := make([][]int, out)
		for p := range out {
			cell := make([]int, SmallSampleCount)
			for s := range SmallSampleCount {
				idx := int((float64(p) + (float64(s)+0.5)/float64(SmallSampleCount)) * float64(size) / float64(out))
				if idx >= size {
					idx = size - 1
				}
				if idx < 0 {
					idx = 0
				}
				cell[s] = idx
			}
			res[p] = cell
		}
		return res
	}
	return axis(width), axis(height)
}

func (r *Raster) sampleSums(cols, rows [][]int) (alpha, red, green, blue []uint64) {
	numCols := len(cols)
	alpha = make([]uint64, numCols)
	red = make([]uint64, numCols)
	green = make([]uint64, numCols)
	blue = make([]uint64, numCols)
	pix := r.Image.Pix
	stride := r.Image.Stride
	for _, y := range rows[0] {
		if y < 0 {
			continue
		}
		rowOff := y * stride
		for c, xs := range cols {
			for _, x := range xs {
				if x < 0 {
					continue
				}
				off := rowOff + x*4
				a := uint64(pix[off+3])
				if a == 0 {
					continue
				}
				alpha[c] += a
				red[c] += uint64(pix[off]) * a
				green[c] += uint64(pix[off+1]) * a
				blue[c] += uint64(pix[off+2]) * a
			}
		}
	}
	return alpha, red, green, blue
}

// RasterGrid samples r on the 96x96 canvas grid using InkSamples.
func RasterGrid(r *Raster) *InkGrid {
	grid := NewInkGrid(InkGridSize)
	cols, rows := InkSamples(r.Width, r.Height)
	count := float64(InkSampleCount * InkSampleCount)
	n := grid.N
	for j, rowCell := range rows {
		hasRow := false
		for _, y := range rowCell {
			if y >= 0 {
				hasRow = true
				break
			}
		}
		if !hasRow {
			continue
		}
		alphas, reds, greens, blues := r.sampleSums(cols, [][]int{rowCell})
		base := j * n
		for i := range n {
			a := alphas[i]
			if a == 0 {
				continue
			}
			grid.Alpha[base+i] = float64(a) / 255.0 / count
			grid.RGB[base+i] = [3]float64{
				float64(reds[i]) / 65025.0 / count,
				float64(greens[i]) / 65025.0 / count,
				float64(blues[i]) / 65025.0 / count,
			}
		}
	}
	return grid
}

// SmallRaster scales r down to SmallRasterSide pixels on its longer side using SmallSamples alpha-weighted box averaging.
func SmallRaster(r *Raster) ([]byte, error) {
	if r == nil || r.Image == nil || r.Width <= 0 || r.Height <= 0 {
		return nil, color.NewSkip("bad-image-size")
	}
	cols, rows := SmallSamples(r.Width, r.Height)
	outW, outH := len(cols), len(rows)
	count := uint64(SmallSampleCount * SmallSampleCount)
	rgba := make([]byte, 0, outW*outH*4)
	for _, ys := range rows {
		alphas, reds, greens, blues := r.sampleSums(cols, [][]int{ys})
		for i := range outW {
			a := alphas[i]
			if a == 0 {
				rgba = append(rgba, 0, 0, 0, 0)
				continue
			}
			half := a / 2
			rgba = append(
				rgba,
				uint8((reds[i]+half)/a),
				uint8((greens[i]+half)/a),
				uint8((blues[i]+half)/a),
				uint8((a+count/2)/count),
			)
		}
	}
	return EncodePNG(outW, outH, rgba)
}

// Downsample area-averages src down so its longer side is at most maxSide pixels,
// using separable premultiplied-alpha box filtering. Returns src unchanged when already small enough.
func Downsample(src *image.NRGBA, maxSide int) *image.NRGBA {
	if src == nil || maxSide <= 0 {
		return src
	}
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	side := max(sw, sh)
	if sw <= 0 || sh <= 0 || side <= maxSide {
		return src
	}
	scale := float64(maxSide) / float64(side)
	dw := max(1, int(math.Round(float64(sw)*scale)))
	dh := max(1, int(math.Round(float64(sh)*scale)))

	type tap struct {
		at int
		w  float64
	}
	makeTaps := func(from, to int) [][]tap {
		taps := make([][]tap, to)
		ratio := float64(from) / float64(to)
		for i := range to {
			lo, hi := float64(i)*ratio, float64(i+1)*ratio
			for j := int(lo); j < from && float64(j) < hi; j++ {
				if w := (min(hi, float64(j+1)) - max(lo, float64(j))) / ratio; w > 0 {
					taps[i] = append(taps[i], tap{at: j, w: w})
				}
			}
		}
		return taps
	}
	xTaps := makeTaps(sw, dw)
	yTaps := makeTaps(sh, dh)

	row := make([][4]float64, dw)
	acc := make([][4]float64, dw)
	lastRow := -1
	horizontal := func(y int) {
		rowOff := src.PixOffset(b.Min.X, b.Min.Y+y)
		for x, cols := range xTaps {
			var r, g, bl, a float64
			for _, c := range cols {
				off := rowOff + c.at*4
				pa := float64(src.Pix[off+3]) / 255.0
				if pa == 0 {
					continue
				}
				w := c.w * pa
				r += float64(src.Pix[off]) * w
				g += float64(src.Pix[off+1]) * w
				bl += float64(src.Pix[off+2]) * w
				a += w
			}
			row[x] = [4]float64{r, g, bl, a}
		}
	}

	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y, rows := range yTaps {
		dstRow := y * dst.Stride
		clear(acc)
		for _, rw := range rows {
			// Adjacent output rows can share one source row at their boundary.
			if lastRow != rw.at {
				horizontal(rw.at)
				lastRow = rw.at
			}
			for x, p := range row {
				acc[x][0] += p[0] * rw.w
				acc[x][1] += p[1] * rw.w
				acc[x][2] += p[2] * rw.w
				acc[x][3] += p[3] * rw.w
			}
		}
		for x, p := range acc {
			r, g, bl, a := p[0], p[1], p[2], p[3]
			if a <= 1e-9 {
				continue
			}
			oa := int(math.Round(a * 255.0))
			if oa <= 0 {
				continue
			}
			if oa > 255 {
				oa = 255
			}
			off := dstRow + x*4
			dst.Pix[off] = uint8(min(255, max(0, int(math.Round(r/a)))))
			dst.Pix[off+1] = uint8(min(255, max(0, int(math.Round(g/a)))))
			dst.Pix[off+2] = uint8(min(255, max(0, int(math.Round(bl/a)))))
			dst.Pix[off+3] = uint8(oa)
		}
	}
	return dst
}

// RasterTones returns (luminance, alpha) pairs for visible pixels on at most TintSample samples per axis.
func RasterTones(r *Raster) []Tone {
	if r == nil || r.Image == nil || r.Width <= 0 || r.Height <= 0 {
		return nil
	}
	cols, rows := InkSamples(r.Width, r.Height)
	xs := sampleGridCoords(cols)
	ys := sampleGridCoords(rows)
	pix := r.Image.Pix
	stride := r.Image.Stride
	var tones []Tone
	for _, y := range ys {
		rowOff := y * stride
		for _, x := range xs {
			off := rowOff + x*4
			a := pix[off+3]
			if a == 0 {
				continue
			}
			luma := (0.2126*float64(pix[off]) + 0.7152*float64(pix[off+1]) + 0.0722*float64(pix[off+2])) / 255.0
			tones = append(tones, Tone{Luma: luma, Weight: float64(a) / 255.0})
		}
	}
	return tones
}

// FullBleed reports whether r is opaque out to its edges: a picture with no silhouette of its own.
func FullBleed(r *Raster) bool {
	if r == nil || r.Image == nil || r.Width <= 0 || r.Height <= 0 {
		return false
	}
	pix, stride := r.Image.Pix, r.Image.Stride
	seeThrough, total := 0, 0
	visit := func(x, y int) {
		total++
		if pix[y*stride+x*4+3] < BleedAlpha {
			seeThrough++
		}
	}
	for x := range r.Width {
		visit(x, 0)
		visit(x, r.Height-1)
	}
	for y := 1; y < r.Height-1; y++ {
		visit(0, y)
		visit(r.Width-1, y)
	}
	return float64(seeThrough) <= BleedClear*float64(total)
}

func sampleGridCoords(cells [][]int) []int {
	seen := make(map[int]struct{})
	for _, cell := range cells {
		for _, p := range cell {
			if p >= 0 {
				seen[p] = struct{}{}
			}
		}
	}
	found := make([]int, 0, len(seen))
	for p := range seen {
		found = append(found, p)
	}
	slices.Sort(found)
	step := (len(found) + TintSample - 1) / TintSample
	if step < 1 {
		step = 1
	}
	if step == 1 {
		return found
	}
	out := make([]int, 0, (len(found)+step-1)/step)
	for i := 0; i < len(found); i += step {
		out = append(out, found[i])
	}
	return out
}

// PNGDims reads only the PNG header of path and returns its dimensions when valid.
func PNGDims(path string) (int, int, bool) {
	data, err := ReadSourceLimit(path, MaxSourceBytes, 33)
	if err != nil || Sniff(data) != "png" {
		return 0, 0, false
	}
	w, h, err := PNGSize(data)
	if err != nil {
		return 0, 0, false
	}
	return w, h, true
}

// RasterSide returns the longer side in pixels of a PNG, JPEG, or XPM file without decoding pixels.
func RasterSide(path string) (int, bool) {
	data, err := ReadSource(path)
	if err != nil {
		return 0, false
	}
	var w, h int
	switch Sniff(data) {
	case "png":
		w, h, err = PNGSize(data)
	case "jpeg":
		w, h, err = JPEGSize(data)
	case "xpm":
		w, h, err = XPMSize(data)
	default:
		return 0, false
	}
	if err != nil {
		return 0, false
	}
	return max(w, h), true
}

func toNRGBA(img image.Image) *image.NRGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if src, ok := img.(*image.NRGBA); ok && b.Min == (image.Point{}) && src.Stride == w*4 {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	switch src := img.(type) {
	case *image.NRGBA:
		for y := range h {
			so := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(dst.Pix[y*dst.Stride:(y+1)*dst.Stride], src.Pix[so:so+w*4])
		}
	case *image.NRGBA64:
		for y := range h {
			for x := range w {
				so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
				do := y*dst.Stride + x*4
				dst.Pix[do] = src.Pix[so]
				dst.Pix[do+1] = src.Pix[so+2]
				dst.Pix[do+2] = src.Pix[so+4]
				dst.Pix[do+3] = src.Pix[so+6]
			}
		}
	case *image.Gray:
		for y := range h {
			for x := range w {
				v := src.GrayAt(b.Min.X+x, b.Min.Y+y).Y
				do := y*dst.Stride + x*4
				dst.Pix[do], dst.Pix[do+1], dst.Pix[do+2], dst.Pix[do+3] = v, v, v, 255
			}
		}
	case *image.Gray16:
		for y := range h {
			for x := range w {
				v := uint8(src.Gray16At(b.Min.X+x, b.Min.Y+y).Y >> 8)
				do := y*dst.Stride + x*4
				dst.Pix[do], dst.Pix[do+1], dst.Pix[do+2], dst.Pix[do+3] = v, v, v, 255
			}
		}
	case *image.Paletted:
		pal := make([]stdcolor.NRGBA, len(src.Palette))
		for i, c := range src.Palette {
			pal[i] = stdcolor.NRGBAModel.Convert(c).(stdcolor.NRGBA)
		}
		for y := range h {
			for x := range w {
				c := pal[src.ColorIndexAt(b.Min.X+x, b.Min.Y+y)]
				do := y*dst.Stride + x*4
				dst.Pix[do], dst.Pix[do+1], dst.Pix[do+2], dst.Pix[do+3] = c.R, c.G, c.B, c.A
			}
		}
	default:
		for y := range h {
			for x := range w {
				c := stdcolor.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(stdcolor.NRGBA)
				do := y*dst.Stride + x*4
				dst.Pix[do], dst.Pix[do+1], dst.Pix[do+2], dst.Pix[do+3] = c.R, c.G, c.B, c.A
			}
		}
	}
	return dst
}
