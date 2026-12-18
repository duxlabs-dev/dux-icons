// Package raster provides bounded, untrusted-safe decoding, sizing, and sampling for PNG, JPEG, and XPM3 icons.
package raster

import (
	"bytes"
	"os"
	"syscall"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

const (
	MaxSourceBytes      = 8 * 1024 * 1024
	MaxRasterSide       = 4096
	MaxDecodePixels     = 2048 * 2048
	PreferredRasterSide = 256
	EmbedRasterSide     = 192
	SmallRasterSide     = 48
	SmallSampleCount    = 4
	InkGridSize         = 96
	InkSampleCount      = 2
	AnalysisSide        = InkGridSize * InkSampleCount
	TintSample          = 64
	PNGInflateStep      = 1 << 16
	PNGSignature        = "\x89PNG\r\n\x1a\n"

	// A full-bleed raster has at most BleedClear of its edge pixels below BleedAlpha.
	BleedAlpha = 250
	BleedClear = 0.02
)

// ReadSource reads a regular file up to MaxSourceBytes without blocking on FIFOs or special devices.
func ReadSource(path string) ([]byte, error) {
	return ReadSourceLimit(path, MaxSourceBytes, 0)
}

// ReadSourceLimit reads a regular file of at most limit bytes, or only its first head bytes when head > 0.
func ReadSourceLimit(path string, limit, head int) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, color.NewSkip("unreadable")
	}
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOCTTY | syscall.O_CLOEXEC
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return nil, color.NewSkip("unreadable")
	}
	defer syscall.Close(fd)

	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil || (st.Mode&syscall.S_IFMT) != syscall.S_IFREG {
		return nil, color.NewSkip("unreadable")
	}
	if head <= 0 && st.Size > int64(limit) {
		return nil, color.NewSkip("too-large")
	}

	want := head
	if want <= 0 {
		want = limit + 1
	}
	out := make([]byte, 0, min(want, int(max(st.Size, 0))+1))
	buf := make([]byte, min(want, 1<<20, int(max(st.Size, 0))+1))
	for len(out) < want {
		step := min(want-len(out), len(buf))
		n, err := syscall.Read(fd, buf[:step])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, color.NewSkip("unreadable")
		}
		if n == 0 {
			break
		}
		out = append(out, buf[:n]...)
	}
	if head <= 0 && len(out) > limit {
		return nil, color.NewSkip("too-large")
	}
	return out, nil
}

// Sniff identifies the image format of data from its leading bytes ("png", "jpeg", "xpm", "svg", or "other").
func Sniff(data []byte) string {
	if bytes.HasPrefix(data, []byte(PNGSignature)) {
		return "png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpeg"
	}
	if len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B {
		return "svg"
	}
	n := min(len(data), 256)
	head := bytes.TrimLeft(data[:n], "\xef\xbb\xbf \t\r\n")
	if bytes.HasPrefix(head, []byte("/* XPM */")) {
		return "xpm"
	}
	if bytes.HasPrefix(head, []byte("<")) {
		return "svg"
	}
	return "other"
}
