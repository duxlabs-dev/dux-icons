//go:build !linux && !freebsd && !darwin && !netbsd && !openbsd && !dragonfly

package xdg

import (
	"fmt"
	"os"
)

// FileState returns "size:mtime_ns" for path on platforms without BSD/Linux stat timestamps, or "-" when stat fails.
func FileState(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// FileContentState falls back to size and mtime when platform stat data is unavailable.
func FileContentState(path string) string {
	return FileState(path)
}

// systemFile cannot tell file ownership here, so only icon roots are trusted.
func systemFile(string) bool {
	return false
}
