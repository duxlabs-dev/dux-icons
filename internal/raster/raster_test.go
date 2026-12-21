package raster

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	stdcolor "image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

func fixturesPath(parts ...string) string {
	all := append([]string{"..", "..", "tests", "fixtures"}, parts...)
	return filepath.Join(all...)
}

func assertSkipReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected Skip(%q), got nil", want)
	}
	got, ok := color.SkipReason(err)
	if !ok {
		t.Fatalf("expected *color.SkipError, got %T (%v)", err, err)
	}
	if want != "" && got != want {
		t.Fatalf("SkipReason = %q, want %q", got, want)
	}
}

func makePNGChunk(kind string, payload []byte) []byte {
	var buf bytes.Buffer
	writePNGChunk(&buf, kind, payload)
	return buf.Bytes()
}

func makePNGStream(width, height int, stream []byte, interlace byte) []byte {
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8
	ihdr[9] = 6
	ihdr[12] = interlace

	var out bytes.Buffer
	out.WriteString(PNGSignature)
	out.Write(makePNGChunk("IHDR", ihdr[:]))
	out.Write(makePNGChunk("IDAT", stream))
	out.Write(makePNGChunk("IEND", nil))
	return out.Bytes()
}

func makeCustomPNG(width, height int, depth, colorType byte, raw []byte, extra ...struct {
	kind string
	data []byte
}) []byte {
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = depth
	ihdr[9] = colorType

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(raw)
	_ = zw.Close()

	var out bytes.Buffer
	out.WriteString(PNGSignature)
	out.Write(makePNGChunk("IHDR", ihdr[:]))
	for _, c := range extra {
		out.Write(makePNGChunk(c.kind, c.data))
	}
	out.Write(makePNGChunk("IDAT", zbuf.Bytes()))
	out.Write(makePNGChunk("IEND", nil))
	return out.Bytes()
}

func compressZlib(raw []byte) []byte {
	var buf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	return buf.Bytes()
}

func makeFilteredRGBAPNG(size int, filters []byte, paint func(x, y int) [4]uint8) []byte {
	bpp := 4
	stride := size * bpp
	prev := make([]byte, stride)
	var raw bytes.Buffer
	for y := range size {
		row := make([]byte, stride)
		for x := range size {
			px := paint(x, y)
			copy(row[x*4:x*4+4], px[:])
		}
		kind := filters[y%len(filters)]
		raw.WriteByte(kind)
		for x := range stride {
			var a, b, c byte
			if x >= bpp {
				a = row[x-bpp]
				c = prev[x-bpp]
			}
			b = prev[x]
			var pred byte
			switch kind {
			case 1:
				pred = a
			case 2:
				pred = b
			case 3:
				pred = byte((int(a) + int(b)) / 2)
			case 4:
				p := int(a) + int(b) - int(c)
				pa, pb, pc := p-int(a), p-int(b), p-int(c)
				if pa < 0 {
					pa = -pa
				}
				if pb < 0 {
					pb = -pb
				}
				if pc < 0 {
					pc = -pc
				}
				if pa <= pb && pa <= pc {
					pred = a
				} else if pb <= pc {
					pred = b
				} else {
					pred = c
				}
			}
			raw.WriteByte(row[x] - pred)
		}
		prev = row
	}
	return makeCustomPNG(size, size, 8, 6, raw.Bytes())
}

func TestReadSource(t *testing.T) {
	tmp := t.TempDir()

	// FIFO must be refused immediately without blocking.
	fifo := filepath.Join(tmp, "pipe.png")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	start := time.Now()
	_, err := ReadSource(fifo)
	assertSkipReason(t, err, "unreadable")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("ReadSource blocked on FIFO for %v", time.Since(start))
	}

	// Symlink to FIFO must also be refused immediately.
	fifoLink := filepath.Join(tmp, "pipe-link.png")
	if err := os.Symlink(fifo, fifoLink); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSource(fifoLink)
	assertSkipReason(t, err, "unreadable")

	// Directory and missing file must skip as unreadable.
	_, err = ReadSource(tmp)
	assertSkipReason(t, err, "unreadable")
	_, err = ReadSource(filepath.Join(tmp, "missing.png"))
	assertSkipReason(t, err, "unreadable")

	// Size cap and head read.
	big := filepath.Join(tmp, "big.svg")
	data := bytes.Repeat([]byte("<"), 100)
	if err := os.WriteFile(big, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSourceLimit(big, 99, 0)
	assertSkipReason(t, err, "too-large")

	got, err := ReadSourceLimit(big, 100, 0)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("ReadSourceLimit(100) = (%d, %v), want 100 bytes", len(got), err)
	}
	head, err := ReadSourceLimit(big, 10, 4)
	if err != nil || string(head) != "<<<<" {
		t.Fatalf("ReadSourceLimit(head=4) = (%q, %v), want <<<<", head, err)
	}

	// Symlink to regular file works.
	link := filepath.Join(tmp, "ok.svg")
	if err := os.Symlink(big, link); err != nil {
		t.Fatal(err)
	}
	got, err = ReadSource(link)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("ReadSource(symlink) failed: %v", err)
	}
}

func TestPNGBombRefusedWithoutInflatingIt(t *testing.T) {
	var zbuf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&zbuf, zlib.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<20)
	for range 64 {
		if _, err := zw.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	bomb := makePNGStream(16, 16, zbuf.Bytes(), 0)

	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	_, _, err = PNGCheck(bomb)
	assertSkipReason(t, err, "bad-png")
	_, err = DecodeRaster(bomb)
	assertSkipReason(t, err, "bad-png")

	runtime.ReadMemStats(&mAfter)
	allocDelta := mAfter.TotalAlloc - mBefore.TotalAlloc
	// 64 MiB bomb must never be inflated: total allocations stay well below a few MiB.
	if allocDelta > 4*1024*1024 {
		t.Fatalf("bomb inflated too much memory: allocated %d bytes", allocDelta)
	}
}

func TestPNGMalformedAndLimits(t *testing.T) {
	good := makeFilteredRGBAPNG(8, []byte{0}, func(x, y int) [4]uint8 {
		return [4]uint8{uint8(x * 30), uint8(y * 30), 90, 255}
	})
	w, h, err := PNGCheck(good)
	if err != nil || w != 8 || h != 8 {
		t.Fatalf("PNGCheck(good) = (%d, %d, %v), want (8, 8, nil)", w, h, err)
	}

	idatIdx := bytes.Index(good, []byte("IDAT")) - 4
	iendIdx := bytes.Index(good, []byte("IEND")) - 4
	idatLen := binary.BigEndian.Uint32(good[idatIdx : idatIdx+4])

	replaceBytes := func(src []byte, off int, repl []byte) []byte {
		cp := append([]byte(nil), src...)
		copy(cp[off:], repl)
		return cp
	}
	var lenPlus100 [4]byte
	binary.BigEndian.PutUint32(lenPlus100[:], idatLen+100)
	var hugeLen [4]byte
	binary.BigEndian.PutUint32(hugeLen[:], 0x7FFFFFF0)

	cases := []struct {
		name   string
		data   []byte
		reason string
	}{
		{"truncated", good[:idatIdx+20], "bad-png"},
		{"no end", good[:iendIdx], "bad-png"},
		{"length past end", replaceBytes(good, idatIdx, lenPlus100[:]), "bad-png"},
		{"huge length", replaceBytes(good, idatIdx, hugeLen[:]), "bad-png"},
		{"bad crc", replaceBytes(good, idatIdx+8+int(idatLen), []byte{0, 0, 0, 0}), "bad-png"},
		{"short stream", makePNGStream(8, 8, compressZlib(make([]byte, 8*33-1)), 0), "bad-png"},
		{"long stream", makePNGStream(8, 8, compressZlib(make([]byte, 8*33+1)), 0), "bad-png"},
		{"bad filter", makePNGStream(1, 1, compressZlib([]byte{7, 0, 0, 0, 0}), 0), "bad-png"},
		{"too wide", makePNGStream(MaxRasterSide+1, 1, compressZlib(nil), 0), "bad-image-size"},
		{"zero width", makePNGStream(0, 8, compressZlib(nil), 0), "bad-image-size"},
		{"bad signature", []byte("not a png"), "bad-png"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := PNGCheck(tc.data)
			assertSkipReason(t, err, tc.reason)
			_, err = DecodeRaster(tc.data)
			if tc.name != "bad signature" {
				assertSkipReason(t, err, tc.reason)
			}
		})
	}

	// Valid 4096x2048 (> MaxDecodePixels, <= MaxRasterSide) passes PNGCheck, skipped by DecodeRaster.
	wideRaw := make([]byte, (4096*4+1)*2048)
	wide := makePNGStream(4096, 2048, compressZlib(wideRaw), 0)
	w, h, err = PNGCheck(wide)
	if err != nil || w != 4096 || h != 2048 {
		t.Fatalf("PNGCheck(4096x2048) = (%d, %d, %v)", w, h, err)
	}
	_, err = DecodeRaster(wide)
	assertSkipReason(t, err, "png-format")
}

func TestPNGInterlacedCheckedNotDecoded(t *testing.T) {
	// Adam7 on 2x2 pixels: pass 1 (1px), pass 6 (1px), pass 7 (row of 2px).
	rows := make([]byte, (1+4)+(1+4)+(1+8))
	data := makePNGStream(2, 2, compressZlib(rows), 1)
	w, h, err := PNGCheck(data)
	if err != nil || w != 2 || h != 2 {
		t.Fatalf("PNGCheck(interlaced) = (%d, %d, %v), want (2, 2, nil)", w, h, err)
	}
	_, err = DecodeRaster(data)
	assertSkipReason(t, err, "png-format")
}

func TestPNGDecodeAllFiltersAndColorTypes(t *testing.T) {
	paint := func(x, y int) [4]uint8 {
		return [4]uint8{
			uint8((x*37 + y) % 256),
			uint8((y * 53) % 256),
			uint8((x * y) % 256),
			uint8((x + y*7) % 256),
		}
	}
	for _, filters := range [][]byte{{0}, {1}, {2}, {3}, {4}, {0, 1, 2, 3, 4}} {
		pngBytes := makeFilteredRGBAPNG(9, filters, paint)
		r, err := DecodeRaster(pngBytes)
		if err != nil {
			t.Fatalf("filters %v: %v", filters, err)
		}
		for y := range 9 {
			for x := range 9 {
				got := r.Image.NRGBAAt(x, y)
				want := paint(x, y)
				if got != (stdcolor.NRGBA{want[0], want[1], want[2], want[3]}) {
					t.Fatalf("filters %v at (%d,%d) = %v, want %v", filters, x, y, got, want)
				}
			}
		}
	}

	// Palette (depth 2) + tRNS preserving straight RGB.
	pal := []byte{255, 0, 0, 0, 0, 255}
	palPNG := makeCustomPNG(4, 1, 2, 3, []byte{0, 0b00010000},
		struct {
			kind string
			data []byte
		}{"PLTE", pal},
		struct {
			kind string
			data []byte
		}{"tRNS", []byte{0x80}},
	)
	r, err := DecodeRaster(palPNG)
	if err != nil {
		t.Fatalf("palette png: %v", err)
	}
	if got := r.Image.NRGBAAt(0, 0); got != (stdcolor.NRGBA{255, 0, 0, 128}) {
		t.Fatalf("palette pixel 0 = %v, want {255 0 0 128}", got)
	}
	if got := r.Image.NRGBAAt(1, 0); got != (stdcolor.NRGBA{0, 0, 255, 255}) {
		t.Fatalf("palette pixel 1 = %v, want {0 0 255 255}", got)
	}

	// 16-bit gray with tRNS.
	gray16 := makeCustomPNG(2, 1, 16, 0, []byte{0, 0x12, 0x34, 0xab, 0xcd},
		struct {
			kind string
			data []byte
		}{"tRNS", []byte{0xab, 0xcd}},
	)
	r, err = DecodeRaster(gray16)
	if err != nil {
		t.Fatalf("gray16 png: %v", err)
	}
	if got := r.Image.NRGBAAt(0, 0); got != (stdcolor.NRGBA{0x12, 0x12, 0x12, 255}) {
		t.Fatalf("gray16 pixel 0 = %v", got)
	}
	if got := r.Image.NRGBAAt(1, 0); got.A != 0 {
		t.Fatalf("gray16 keyed pixel 1 alpha = %d, want 0", got.A)
	}

	// 2-bit gray with keyed tRNS.
	keyed := makeCustomPNG(4, 1, 2, 0, []byte{0, 0b00011011},
		struct {
			kind string
			data []byte
		}{"tRNS", []byte{0x00, 0x02}},
	)
	r, err = DecodeRaster(keyed)
	if err != nil {
		t.Fatalf("gray2 keyed png: %v", err)
	}
	wantY := []uint8{0, 85, 170, 255}
	wantA := []uint8{255, 255, 0, 255}
	for x := range 4 {
		got := r.Image.NRGBAAt(x, 0)
		if got.R != wantY[x] || got.A != wantA[x] {
			t.Fatalf("gray2 pixel %d = %v, want Y=%d A=%d", x, got, wantY[x], wantA[x])
		}
	}

	// Guard against tRNS longer than PLTE (stdlib image/png would panic without checkPNG).
	badTRNS := makeCustomPNG(1, 1, 8, 3, []byte{0, 0},
		struct {
			kind string
			data []byte
		}{"PLTE", []byte{1, 2, 3}},
		struct {
			kind string
			data []byte
		}{"tRNS", []byte{1, 2}},
	)
	_, err = DecodeRaster(badTRNS)
	assertSkipReason(t, err, "bad-png")
}

func TestSniffAndFixtureSizes(t *testing.T) {
	pngData, err := ReadSource(fixturesPath("data", "icons", "hicolor", "256x256", "apps", "raster.png"))
	if err != nil {
		t.Fatal(err)
	}
	w, h, err := PNGSize(pngData)
	if err != nil || w != 8 || h != 4 {
		t.Fatalf("PNGSize(raster.png) = (%d, %d, %v), want (8, 4, nil)", w, h, err)
	}

	photoData, err := ReadSource(fixturesPath("data", "pixmaps", "photo.png"))
	if err != nil {
		t.Fatal(err)
	}
	if Sniff(photoData) != "jpeg" {
		t.Fatalf("Sniff(photo.png) = %q, want jpeg", Sniff(photoData))
	}
	w, h, err = JPEGSize(photoData)
	if err != nil || w != 10 || h != 6 {
		t.Fatalf("JPEGSize(photo.png) = (%d, %d, %v), want (10, 6, nil)", w, h, err)
	}

	xpmData, err := ReadSource(fixturesPath("data", "pixmaps", "pix.xpm"))
	if err != nil {
		t.Fatal(err)
	}
	if Sniff(xpmData) != "xpm" {
		t.Fatalf("Sniff(pix.xpm) = %q, want xpm", Sniff(xpmData))
	}

	weirdData, err := ReadSource(fixturesPath("data", "pixmaps", "weird.png"))
	if err != nil {
		t.Fatal(err)
	}
	if Sniff(weirdData) != "other" {
		t.Fatalf("Sniff(weird.png) = %q, want other", Sniff(weirdData))
	}

	if Sniff([]byte("\xef\xbb\xbf\n <?xml version='1.0'?><svg/>")) != "svg" {
		t.Fatal("Sniff(BOM + svg) failed")
	}
	svgzData, err := ReadSource(fixturesPath("data", "icons", "hicolor", "scalable", "apps", "zipped.svgz"))
	if err != nil {
		t.Fatal(err)
	}
	if Sniff(svgzData) != "svg" {
		t.Fatalf("Sniff(zipped.svgz) = %q, want svg", Sniff(svgzData))
	}

	_, _, err = PNGSize([]byte(PNGSignature))
	assertSkipReason(t, err, "bad-png")
	_, _, err = JPEGSize([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	assertSkipReason(t, err, "bad-jpeg")
}

func TestJPEGDecodeAndLimits(t *testing.T) {
	photoData, err := ReadSource(fixturesPath("data", "pixmaps", "photo.png"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecodeRaster(photoData)
	if err != nil || r.Width != 10 || r.Height != 6 || r.Format != "jpeg" {
		t.Fatalf("DecodeRaster(photo.png) = (%+v, %v)", r, err)
	}

	// Encode a tiny valid JPEG, then patch SOF0 dimensions to exceed MaxRasterSide / MaxDecodePixels.
	var jbuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if err := jpeg.Encode(&jbuf, img, nil); err != nil {
		t.Fatal(err)
	}
	validJPEG := jbuf.Bytes()

	// Find SOF0 (0xFF 0xC0) and forge width = MaxRasterSide+1.
	sofIdx := bytes.Index(validJPEG, []byte{0xFF, 0xC0})
	if sofIdx < 0 {
		t.Fatal("missing SOF0 in encoded JPEG")
	}
	tooWide := append([]byte(nil), validJPEG...)
	binary.BigEndian.PutUint16(tooWide[sofIdx+5:sofIdx+7], 1)
	binary.BigEndian.PutUint16(tooWide[sofIdx+7:sofIdx+9], MaxRasterSide+1)
	_, err = DecodeRaster(tooWide)
	assertSkipReason(t, err, "bad-image-size")

	tooManyPixels := append([]byte(nil), validJPEG...)
	binary.BigEndian.PutUint16(tooManyPixels[sofIdx+5:sofIdx+7], 2049)
	binary.BigEndian.PutUint16(tooManyPixels[sofIdx+7:sofIdx+9], 2048)
	_, err = DecodeRaster(tooManyPixels)
	assertSkipReason(t, err, "bad-image-size")

	// Truncated JPEG data must skip cleanly.
	_, err = DecodeRaster(validJPEG[:len(validJPEG)/2])
	assertSkipReason(t, err, "bad-jpeg")
}

func TestXPM(t *testing.T) {
	xpmData, err := ReadSource(fixturesPath("data", "pixmaps", "pix.xpm"))
	if err != nil {
		t.Fatal(err)
	}
	pngBytes, w, h, err := XPMToPNG(xpmData)
	if err != nil || w != 4 || h != 2 {
		t.Fatalf("XPMToPNG(pix.xpm) = (%d, %d, %v)", w, h, err)
	}
	pw, ph, err := PNGCheck(pngBytes)
	if err != nil || pw != 4 || ph != 2 {
		t.Fatalf("PNGCheck(XPMToPNG) = (%d, %d, %v)", pw, ph, err)
	}
	r, err := DecodeRaster(xpmData)
	if err != nil || r.Format != "xpm" {
		t.Fatalf("DecodeRaster(pix.xpm) = (%+v, %v)", r, err)
	}
	clear := stdcolor.NRGBA{0, 0, 0, 0}
	red := stdcolor.NRGBA{255, 0, 0, 255}
	black := stdcolor.NRGBA{0, 0, 0, 255}
	gray := stdcolor.NRGBA{128, 128, 128, 255}
	want := [][]stdcolor.NRGBA{
		{clear, red, black, clear},
		{red, black, black, gray},
	}
	for y := range 2 {
		for x := range 4 {
			if got := r.Image.NRGBAAt(x, y); got != want[y][x] {
				t.Fatalf("pix.xpm (%d,%d) = %v, want %v", x, y, got, want[y][x])
			}
		}
	}

	// cpp=2, #rgb, #rrrrggggbbbb, named colors, fallback m/g keys, comments.
	multi := []byte(`/* XPM */
static char *m[] = {
/* header */
"3 1 3 2",
"aa c #f0a",
"bb m #123456789abc",
"cc g cyan",
"aabbcc"
};`)
	rm, err := DecodeRaster(multi)
	if err != nil {
		t.Fatalf("multi-cpp XPM: %v", err)
	}
	if got := rm.Image.NRGBAAt(0, 0); got != (stdcolor.NRGBA{0xff, 0x00, 0xaa, 255}) {
		t.Fatalf("aa = %v", got)
	}
	if got := rm.Image.NRGBAAt(1, 0); got != (stdcolor.NRGBA{0x12, 0x56, 0x9a, 255}) {
		t.Fatalf("bb = %v", got)
	}
	if got := rm.Image.NRGBAAt(2, 0); got != (stdcolor.NRGBA{0, 255, 255, 255}) {
		t.Fatalf("cc = %v", got)
	}

	badCases := []struct {
		src    string
		reason string
	}{
		{`/* XPM */ static char *x[] = {"1 1 1 1", "a c PapayaWhip", "a"};`, "xpm-color"},
		{`/* XPM */ static char *x[] = {"2 1 1 1", "a c #fff", "a"};`, "bad-xpm"},
		{`/* XPM */ static char *x[] = {"1 1 1 1", "a c #fff", "b"};`, "bad-xpm"},
		{`/* XPM */ static char *x[] = {};`, "bad-xpm"},
		{`/* XPM */ static char *x[] = {"1 1 1 5", "aaaaa c #fff", "aaaaa"};`, "bad-xpm"},
		{`/* XPM */ static char *x[] = {"4097 1 1 1", "a c #fff", "a"};`, "bad-xpm"},
	}
	for _, tc := range badCases {
		_, _, _, err := XPMToPNG([]byte(tc.src))
		assertSkipReason(t, err, tc.reason)
	}
}

func TestImageMarkupAndSwapSmallRaster(t *testing.T) {
	slot, err := color.NewSlot(0.25, [2]float64{0, 0})
	if err != nil {
		t.Fatal(err)
	}
	markup, err := ImageMarkup("image/png", []byte("abc"), 8, 4, slot)
	if err != nil {
		t.Fatal(err)
	}
	want := `<image x="16" y="24" width="32" height="16" preserveAspectRatio="none" xlink:href="data:image/png;base64,YWJj"/>`
	if markup != want {
		t.Fatalf("ImageMarkup = %s, want %s", markup, want)
	}
	_, err = ImageMarkup("image/png", []byte("abc"), 0, 4, slot)
	assertSkipReason(t, err, "bad-image-size")

	swapped := SwapSmallRaster(markup, []byte("xyz"))
	if !strings.Contains(swapped, base64.StdEncoding.EncodeToString([]byte("xyz"))) {
		t.Fatalf("SwapSmallRaster did not replace payload: %s", swapped)
	}
	if SwapSmallRaster(markup+markup, []byte("xyz")) != markup+markup {
		t.Fatal("SwapSmallRaster should leave multiple URIs unchanged")
	}
}

func TestInkGridTonesAndSmallRaster(t *testing.T) {
	// 64x64 disc for RasterGrid.
	discPNG := makeFilteredRGBAPNG(64, []byte{0}, func(x, y int) [4]uint8 {
		if math.Hypot(float64(x)+0.5-32, float64(y)+0.5-32) <= 30 {
			return [4]uint8{0, 0, 0, 255}
		}
		return [4]uint8{0, 0, 0, 0}
	})
	dr, err := DecodeRaster(discPNG)
	if err != nil {
		t.Fatal(err)
	}
	grid := RasterGrid(dr)
	if grid.N != InkGridSize || len(grid.Alpha) != InkGridSize*InkGridSize {
		t.Fatalf("grid size = %d / %d", grid.N, len(grid.Alpha))
	}
	var sumAlpha float64
	for _, a := range grid.Alpha {
		sumAlpha += a
	}
	cover := sumAlpha / float64(InkGridSize*InkGridSize)
	expectedDiscCover := math.Pi * 30 * 30 / (64 * 64)
	if math.Abs(cover-expectedDiscCover) > 0.02 {
		t.Fatalf("disc cover = %.4f, want ~%.4f", cover, expectedDiscCover)
	}

	// RasterTones on 4x5 RGBA PNG.
	var raw bytes.Buffer
	var wantTones []Tone
	for y := range 5 {
		raw.WriteByte(0)
		for x := range 4 {
			r, g, b, a := uint8(x*60), uint8(y*50), uint8(200-x*40), uint8(255-y*30)
			raw.Write([]byte{r, g, b, a})
			luma := (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255.0
			wantTones = append(wantTones, Tone{Luma: luma, Weight: float64(a) / 255.0})
		}
	}
	tonePNG := makeCustomPNG(4, 5, 8, 6, raw.Bytes())
	tr, err := DecodeRaster(tonePNG)
	if err != nil {
		t.Fatal(err)
	}
	gotTones := RasterTones(tr)
	if len(gotTones) != len(wantTones) {
		t.Fatalf("RasterTones len = %d, want %d", len(gotTones), len(wantTones))
	}
	for i := range wantTones {
		if math.Abs(gotTones[i].Luma-wantTones[i].Luma) > 1e-12 || math.Abs(gotTones[i].Weight-wantTones[i].Weight) > 1e-12 {
			t.Fatalf("tone[%d] = %+v, want %+v", i, gotTones[i], wantTones[i])
		}
	}

	// SmallRaster on 300x300 solid color -> 48x48 PNG with exact color.
	rgba300 := bytes.Repeat([]byte{40, 90, 200, 255}, 300*300)
	bigPNG, err := EncodePNG(300, 300, rgba300)
	if err != nil {
		t.Fatal(err)
	}
	br, err := DecodeRaster(bigPNG)
	if err != nil {
		t.Fatal(err)
	}
	smallBytes, err := SmallRaster(br)
	if err != nil {
		t.Fatal(err)
	}
	sw, sh, err := PNGCheck(smallBytes)
	if err != nil || sw != 48 || sh != 48 {
		t.Fatalf("SmallRaster size = (%d, %d, %v), want (48, 48, nil)", sw, sh, err)
	}
	sr, err := DecodeRaster(smallBytes)
	if err != nil {
		t.Fatal(err)
	}
	if px := sr.Image.NRGBAAt(0, 0); px != (stdcolor.NRGBA{40, 90, 200, 255}) {
		t.Fatalf("SmallRaster pixel = %v, want {40 90 200 255}", px)
	}

	// Non-square 300x150 -> 48x24 PNG.
	rectBytes := bytes.Repeat([]byte{10, 20, 30, 255}, 300*150)
	rectPNG, err := EncodePNG(300, 150, rectBytes)
	if err != nil {
		t.Fatal(err)
	}
	rr, err := DecodeRaster(rectPNG)
	if err != nil {
		t.Fatal(err)
	}
	smallRect, err := SmallRaster(rr)
	if err != nil {
		t.Fatal(err)
	}
	rw, rh, err := PNGCheck(smallRect)
	if err != nil || rw != 48 || rh != 24 {
		t.Fatalf("SmallRaster(300x150) = (%d, %d, %v), want (48, 24, nil)", rw, rh, err)
	}

	// Verify CRC check directly on EncodePNG.
	ihdrOffset := 8 + 4
	if crc32.ChecksumIEEE(smallBytes[ihdrOffset:ihdrOffset+4+13]) != binary.BigEndian.Uint32(smallBytes[ihdrOffset+17:ihdrOffset+21]) {
		t.Fatal("EncodePNG IHDR CRC mismatch")
	}
}

func TestFullBleed(t *testing.T) {
	const side = 64
	edge := func(x, y, in int) bool { return x < in || y < in || x >= side-in || y >= side-in }
	for name, tc := range map[string]struct {
		clear func(x, y int) bool
		alpha uint8
		want  bool
	}{
		"opaque square": {func(x, y int) bool { return false }, 0, true},
		"one clear dot": {func(x, y int) bool { return x == 0 && y == 0 }, 0, true},
		"clear margin":  {func(x, y int) bool { return edge(x, y, 2) }, 0, false},
		"soft rim":      {func(x, y int) bool { return edge(x, y, 1) }, 200, false},
		"rounded plate": {func(x, y int) bool {
			dx, dy := math.Max(math.Abs(float64(x)+0.5-32)-24, 0), math.Max(math.Abs(float64(y)+0.5-32)-24, 0)
			return math.Hypot(dx, dy) > 8
		}, 0, false},
	} {
		data := makeFilteredRGBAPNG(side, []byte{0}, func(x, y int) [4]uint8 {
			if tc.clear(x, y) {
				return [4]uint8{90, 60, 30, tc.alpha}
			}
			return [4]uint8{90, 60, 30, 255}
		})
		r, err := DecodeRaster(data)
		if err != nil {
			t.Fatal(err)
		}
		if got := FullBleed(r); got != tc.want {
			t.Errorf("%s: FullBleed = %v, want %v", name, got, tc.want)
		}
	}
	if FullBleed(nil) {
		t.Error("FullBleed(nil) = true")
	}
}

func TestDownsample(t *testing.T) {
	// Images already at or below maxSide are returned unchanged.
	small := image.NewNRGBA(image.Rect(0, 0, 128, 96))
	if got := Downsample(small, EmbedRasterSide); got != small {
		t.Fatal("Downsample should return images <= maxSide unchanged")
	}

	// Non-square 400x200 scales to 192x96 with premultiplied alpha edge cleanliness (no dark fringe).
	src := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			src.SetNRGBA(x, y, stdcolor.NRGBA{R: 200, G: 100, B: 50, A: 255})
		}
		// Right half is transparent black {0, 0, 0, 0}.
	}
	dst := Downsample(src, 192)
	if dst.Bounds().Dx() != 192 || dst.Bounds().Dy() != 96 {
		t.Fatalf("Downsample(400x200, 192) = %dx%d, want 192x96", dst.Bounds().Dx(), dst.Bounds().Dy())
	}
	if px := dst.NRGBAAt(10, 10); px != (stdcolor.NRGBA{200, 100, 50, 255}) {
		t.Fatalf("opaque interior = %v, want {200 100 50 255}", px)
	}
	if px := dst.NRGBAAt(180, 10); px != (stdcolor.NRGBA{0, 0, 0, 0}) {
		t.Fatalf("transparent interior = %v, want {0 0 0 0}", px)
	}
	// Seam pixel straddling opaque and transparent halves must keep RGB={200,100,50} with partial alpha.
	seam := dst.NRGBAAt(95, 10)
	if seam.A > 0 && seam.A < 255 && (seam.R != 200 || seam.G != 100 || seam.B != 50) {
		t.Fatalf("seam pixel had premultiply fringe: %v", seam)
	}

	// Checkerboard 256x256 downsampled to 128x128 averages evenly to mid-gray.
	chk := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 200
			}
			chk.SetNRGBA(x, y, stdcolor.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	avg := Downsample(chk, 128)
	if px := avg.NRGBAAt(64, 64); px != (stdcolor.NRGBA{100, 100, 100, 255}) {
		t.Fatalf("checkerboard average = %v, want {100 100 100 255}", px)
	}

	encoded, err := EncodeNRGBAPNGLevel(dst, zlib.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	w, h, err := PNGCheck(encoded)
	if err != nil || w != 192 || h != 96 {
		t.Fatalf("EncodeNRGBAPNGLevel = (%d, %d, %v), want (192, 96, nil)", w, h, err)
	}
}
