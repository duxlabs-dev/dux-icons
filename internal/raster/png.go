package raster

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

type pngPass struct {
	x0, y0, dx, dy int
}

var adam7Passes = []pngPass{
	{0, 0, 8, 8},
	{4, 0, 8, 8},
	{0, 4, 4, 8},
	{2, 0, 4, 4},
	{0, 2, 2, 4},
	{1, 0, 2, 2},
	{0, 1, 1, 2},
}

var pngChannels = map[uint8]int{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}

type pngMeta struct {
	width, height int
	depth         int
	colorType     uint8
	interlace     uint8
}

// PNGSize reads the width and height from a PNG IHDR chunk without decoding the pixel stream.
func PNGSize(data []byte) (int, int, error) {
	if len(data) < 33 || string(data[:8]) != PNGSignature || string(data[12:16]) != "IHDR" {
		return 0, 0, color.NewSkip("bad-png")
	}
	w := int(binary.BigEndian.Uint32(data[16:20]))
	h := int(binary.BigEndian.Uint32(data[20:24]))
	return w, h, nil
}

// PNGDecodeSize checks whether the PNG header meets DecodePNG's size and interlace limits.
func PNGDecodeSize(data []byte) (int, int, error) {
	if _, _, err := PNGSize(data); err != nil {
		return 0, 0, err
	}
	meta, err := parseIHDR(data[16:29])
	if err != nil {
		return 0, 0, err
	}
	if meta.interlace != 0 || int64(meta.width)*int64(meta.height) > MaxDecodePixels {
		return 0, 0, color.NewSkip("png-format")
	}
	return meta.width, meta.height, nil
}

// PNGCheck validates chunk structure, CRCs, dimensions, and bounded IDAT decompression matching IHDR scanlines.
func PNGCheck(data []byte) (int, int, error) {
	meta, err := checkPNG(data, true)
	if err != nil {
		return 0, 0, err
	}
	return meta.width, meta.height, nil
}

func checkPNG(data []byte, verifyScanlines bool) (pngMeta, error) {
	if !bytes.HasPrefix(data, []byte(PNGSignature)) {
		return pngMeta{}, color.NewSkip("bad-png")
	}

	var meta pngMeta
	var idat [][]byte
	var palette, trns []byte
	seen := make(map[string]bool)
	pos, ended, closed := 8, false, false

	for !ended {
		if pos+12 > len(data) {
			return pngMeta{}, color.NewSkip("bad-png")
		}
		length := binary.BigEndian.Uint32(data[pos : pos+4])
		kindBytes := data[pos+4 : pos+8]
		end64 := int64(pos) + 12 + int64(length)
		if length >= 1<<31 || end64 > int64(len(data)) || !isASCIIAlpha(kindBytes) {
			return pngMeta{}, color.NewSkip("bad-png")
		}
		end := int(end64)
		kind := string(kindBytes)

		critical := kind[0] >= 'A' && kind[0] <= 'Z'
		if critical || kind == "tRNS" {
			wantCRC := binary.BigEndian.Uint32(data[end-4 : end])
			if crc32.ChecksumIEEE(data[pos+4:end-4]) != wantCRC {
				return pngMeta{}, color.NewSkip("bad-png")
			}
		}

		if (kind == "IHDR") != (pos == 8) || (kind == "IDAT" && closed) {
			return pngMeta{}, color.NewSkip("bad-png")
		}
		if (kind == "PLTE" || kind == "tRNS") && (seen[kind] || len(idat) > 0 || (kind == "PLTE" && seen["tRNS"])) {
			return pngMeta{}, color.NewSkip("bad-png")
		}
		seen[kind] = true
		body := data[pos+8 : end-4]

		switch kind {
		case "IHDR":
			if length != 13 {
				return pngMeta{}, color.NewSkip("bad-png")
			}
			var err error
			meta, err = parseIHDR(body)
			if err != nil {
				return pngMeta{}, err
			}
		case "IDAT":
			idat = append(idat, body)
		case "PLTE":
			palette = body
		case "tRNS":
			trns = body
		case "IEND":
			if length != 0 {
				return pngMeta{}, color.NewSkip("bad-png")
			}
			ended = true
		default:
			if critical {
				return pngMeta{}, color.NewSkip("bad-png")
			}
		}
		closed = closed || (len(idat) > 0 && kind != "IDAT")
		pos = end
	}

	if len(idat) == 0 {
		return pngMeta{}, color.NewSkip("bad-png")
	}
	entries := len(palette) / 3
	if seen["PLTE"] && (entries == 0 || len(palette)%3 != 0 || meta.colorType == 0 || meta.colorType == 4 || entries > 256) {
		return pngMeta{}, color.NewSkip("bad-png")
	}
	if meta.colorType == 3 && (entries <= 0 || entries > (1<<meta.depth)) {
		return pngMeta{}, color.NewSkip("bad-png")
	}
	if seen["tRNS"] && !validTRNS(meta.colorType, entries, len(trns)) {
		return pngMeta{}, color.NewSkip("bad-png")
	}

	if verifyScanlines {
		if err := checkScanlines(meta, idat); err != nil {
			return pngMeta{}, err
		}
	}
	return meta, nil
}

func isASCIIAlpha(b []byte) bool {
	for _, c := range b {
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
			return false
		}
	}
	return true
}

func parseIHDR(head []byte) (pngMeta, error) {
	w := binary.BigEndian.Uint32(head[0:4])
	h := binary.BigEndian.Uint32(head[4:8])
	if w == 0 || w > MaxRasterSide || h == 0 || h > MaxRasterSide {
		return pngMeta{}, color.NewSkip("bad-image-size")
	}
	depth := head[8]
	colorType := head[9]
	method := head[10]
	filtering := head[11]
	interlace := head[12]

	if !validPNGDepth(colorType, depth) || method != 0 || filtering != 0 || interlace > 1 {
		return pngMeta{}, color.NewSkip("bad-png")
	}
	return pngMeta{
		width:     int(w),
		height:    int(h),
		depth:     int(depth),
		colorType: colorType,
		interlace: interlace,
	}, nil
}

func validPNGDepth(colorType, depth uint8) bool {
	switch colorType {
	case 0:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8 || depth == 16
	case 2, 4, 6:
		return depth == 8 || depth == 16
	case 3:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8
	default:
		return false
	}
}

func validTRNS(colorType uint8, paletteEntries, length int) bool {
	switch colorType {
	case 0:
		return length == 2
	case 2:
		return length == 6
	case 3:
		return length >= 1 && length <= paletteEntries
	default:
		return false
	}
}

type scanPass struct {
	stride int
	rows   int
}

func checkScanlines(meta pngMeta, idat [][]byte) error {
	channels := pngChannels[meta.colorType]
	passes := []pngPass{{0, 0, 1, 1}}
	if meta.interlace == 1 {
		passes = adam7Passes
	}

	var plan []scanPass
	var expected int64
	for _, p := range passes {
		if meta.width <= p.x0 || meta.height <= p.y0 {
			continue
		}
		pw := (meta.width - p.x0 + p.dx - 1) / p.dx
		ph := (meta.height - p.y0 + p.dy - 1) / p.dy
		if pw > 0 && ph > 0 {
			stride := (pw*channels*meta.depth + 7) / 8
			plan = append(plan, scanPass{stride: stride, rows: ph})
			expected += int64(ph) * int64(1+stride)
		}
	}

	readers := make([]io.Reader, len(idat))
	for i, c := range idat {
		readers[i] = bytes.NewReader(c)
	}
	zr, err := zlib.NewReader(io.MultiReader(readers...))
	if err != nil {
		return color.NewSkip("bad-png")
	}
	defer zr.Close()

	lr := io.LimitReader(zr, expected+1)
	buf := make([]byte, PNGInflateStep)
	var total int64
	passIdx, rowInPass, posInRow := 0, 0, 0

	for {
		n, rerr := lr.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > expected {
				return color.NewSkip("bad-png")
			}
			off := 0
			for off < n && passIdx < len(plan) {
				sp := plan[passIdx]
				if posInRow == 0 {
					if buf[off] > 4 {
						return color.NewSkip("bad-png")
					}
					posInRow = 1
					off++
					continue
				}
				rem := sp.stride + 1 - posInRow
				avail := n - off
				if avail < rem {
					posInRow += avail
					off = n
				} else {
					off += rem
					posInRow = 0
					rowInPass++
					if rowInPass == sp.rows {
						passIdx++
						rowInPass = 0
					}
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return color.NewSkip("bad-png")
		}
	}

	if total != expected {
		return color.NewSkip("bad-png")
	}
	return nil
}

// DecodePNG validates a PNG against bomb/size/interlace limits and decodes it to straight 8-bit NRGBA.
func DecodePNG(data []byte) (*image.NRGBA, error) {
	if _, _, err := PNGDecodeSize(data); err != nil {
		return nil, err
	}
	// Keep the container checks, including palette and transparency lengths.
	// The bounded decoder validates the scanlines while it inflates them.
	if _, err := checkPNG(data, false); err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, color.NewSkip("bad-png")
	}
	return toNRGBA(img), nil
}

// EncodePNG writes an 8-bit RGBA PNG with filter 0 on every scanline at BestCompression.
func EncodePNG(width, height int, rgba []byte) ([]byte, error) {
	return encodePNG(width, height, rgba, zlib.BestCompression)
}

func encodePNG(width, height int, rgba []byte, level int) ([]byte, error) {
	if width <= 0 || height <= 0 || width > MaxRasterSide || height > MaxRasterSide {
		return nil, color.NewSkip("bad-image-size")
	}
	stride := width * 4
	if len(rgba) != stride*height {
		return nil, color.NewSkip("bad-image-size")
	}

	var zbuf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&zbuf, level)
	if err != nil {
		return nil, err
	}
	zero := []byte{0}
	for y := range height {
		if _, err := zw.Write(zero); err != nil {
			return nil, err
		}
		if _, err := zw.Write(rgba[y*stride : (y+1)*stride]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // RGBA

	var out bytes.Buffer
	out.Grow(len(PNGSignature) + 12 + len(ihdr) + 12 + zbuf.Len() + 12)
	out.WriteString(PNGSignature)
	writePNGChunk(&out, "IHDR", ihdr[:])
	writePNGChunk(&out, "IDAT", zbuf.Bytes())
	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

// EncodeNRGBAPNG encodes an *image.NRGBA as an 8-bit RGBA PNG at BestCompression.
func EncodeNRGBAPNG(img *image.NRGBA) ([]byte, error) {
	return EncodeNRGBAPNGLevel(img, zlib.BestCompression)
}

// EncodeNRGBAPNGLevel encodes an *image.NRGBA as an 8-bit RGBA PNG using the given zlib level.
func EncodeNRGBAPNGLevel(img *image.NRGBA, level int) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if img.Stride == w*4 && b.Min == (image.Point{}) {
		return encodePNG(w, h, img.Pix[:w*h*4], level)
	}
	rgba := make([]byte, w*h*4)
	for y := range h {
		off := img.PixOffset(b.Min.X, b.Min.Y+y)
		copy(rgba[y*w*4:(y+1)*w*4], img.Pix[off:off+w*4])
	}
	return encodePNG(w, h, rgba, level)
}

func writePNGChunk(out *bytes.Buffer, kind string, payload []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	out.Write(lenBuf[:])
	out.WriteString(kind)
	out.Write(payload)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(kind))
	_, _ = crc.Write(payload)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	out.Write(crcBuf[:])
}
