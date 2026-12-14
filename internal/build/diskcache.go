package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/duxlabs-dev/dux-icons/internal/xdg"
)

var rasterCacheName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// rasterDiskCache tracks entries used by one theme build. Only the build goroutine
// records use, including entries it queues for prefetch.
type rasterDiskCache struct {
	dir     string
	started time.Time
	used    map[string]bool
}

func newRasterDiskCache(cacheHome, kind string) *rasterDiskCache {
	if cacheHome == "" {
		return nil
	}
	return &rasterDiskCache{
		dir: filepath.Join(cacheHome, "dux-icons", kind), started: time.Now(),
		used: make(map[string]bool),
	}
}

type rasterCacheEntry struct {
	name   string
	file   string
	source string
	state  string
}

func (c *rasterDiskCache) entry(path, version string) rasterCacheEntry {
	if c == nil || path == "" {
		return rasterCacheEntry{}
	}
	source := xdg.RealPath(path)
	state := xdg.FileContentState(source)
	if state == "-" {
		return rasterCacheEntry{}
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s", source, state, version))
	name := hex.EncodeToString(sum[:])
	return rasterCacheEntry{name: name, file: filepath.Join(c.dir, name), source: source, state: state}
}

func (e rasterCacheEntry) write(data []byte) {
	if e.file != "" && xdg.FileContentState(e.source) == e.state {
		_ = xdg.WriteCacheFile(e.file, data)
	}
}

func (c *rasterDiskCache) use(e rasterCacheEntry) {
	if c != nil && e.name != "" {
		c.used[e.name] = true
	}
}

// prune is called only after publish. Leave files created by overlapping builds alone.
func (c *rasterDiskCache) prune() {
	if c == nil {
		return
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || c.used[entry.Name()] || !rasterCacheName.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(c.started) {
			_ = os.Remove(filepath.Join(c.dir, entry.Name()))
		}
	}
}
