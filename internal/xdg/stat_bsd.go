//go:build freebsd || darwin || netbsd || openbsd || dragonfly

package xdg

import (
	"fmt"
	"syscall"
)

// FileState returns "dev:ino:size:mtime_ns:ctime_ns" for path, or "-" when stat fails.
func FileState(path string) string {
	return fileState(path, true)
}

// FileContentState tracks file identity, size, and mtime without link-count changes.
func FileContentState(path string) string {
	return fileState(path, false)
}

func fileState(path string, changeTime bool) string {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return "-"
	}
	if changeTime {
		return fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev, st.Ino, st.Size, st.Mtimespec.Nano(), st.Ctimespec.Nano())
	}
	return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, st.Size, st.Mtimespec.Nano())
}

// systemFile reports whether path resolves to a world-readable file owned by root, which holds nothing private.
func systemFile(path string) bool {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false
	}
	return st.Uid == 0 && st.Mode&0o004 != 0
}
