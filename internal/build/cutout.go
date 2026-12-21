package build

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

var autoCutoutVersion = "auto-cutout-v2:" + legibilityKey

func autoCutoutEntry(cache *rasterDiskCache, path string) (rasterCacheEntry, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg":
	default:
		return rasterCacheEntry{}, false
	}
	entry := cache.entry(path, autoCutoutVersion)
	return entry, entry.file != ""
}

// autoCutout caches accepted PNGs and empty results for logos without a readable mark.
func autoCutout(cache *rasterDiskCache, path string, checks *PNGChecks) ([]byte, [2]int) {
	entry, ok := autoCutoutEntry(cache, path)
	if !ok {
		return nil, [2]int{}
	}
	cache.use(entry)
	if data, err := raster.ReadSource(entry.file); err == nil {
		if len(data) == 0 {
			return nil, [2]int{}
		}
		if w, h, err := checks.Check(data); err == nil {
			return data, [2]int{w, h}
		}
	}
	return cutAutoCutout(entry)
}

// cutAutoCutout cuts one logo and caches the result; safe for parallel workers.
func cutAutoCutout(entry rasterCacheEntry) ([]byte, [2]int) {
	var dims [2]int
	data, err := raster.ReadSource(entry.source)
	if err != nil {
		return nil, dims
	}
	source, err := raster.DecodeRaster(data)
	if err != nil {
		entry.write(nil)
		return nil, dims
	}
	var encoded []byte
	if mark, _, ok := ink.Cutout(source.Image); ok {
		cut := &raster.Raster{Width: mark.Rect.Dx(), Height: mark.Rect.Dy(), Image: mark}
		if legible(cutoutRasterLegibility(cut), true) {
			encoded, err = raster.EncodeNRGBAPNG(mark)
			if err != nil {
				return nil, dims
			}
			dims = [2]int{cut.Width, cut.Height}
		}
	}
	entry.write(encoded)
	return encoded, dims
}

// prefetchAutoCutouts cuts uncached raster logos in parallel ahead of the app loop.
func prefetchAutoCutouts(cache *rasterDiskCache, items []likelySource, tiles map[string]color.Tile) {
	seen := make(map[string]bool, len(items))
	var pending []rasterCacheEntry
	for _, it := range items {
		p := it.Source.DiskPath
		if p == "" || seen[p] || tiles[it.Name].Cutout != "" {
			continue
		}
		seen[p] = true
		entry, ok := autoCutoutEntry(cache, p)
		if !ok {
			continue
		}
		if info, err := os.Stat(entry.file); err == nil && info.Mode().IsRegular() {
			continue
		}
		cache.use(entry)
		pending = append(pending, entry)
	}
	if len(pending) == 0 {
		return
	}
	workers := min(MeasureWorkers, max(1, runtime.GOMAXPROCS(0)), len(pending))
	ch := make(chan rasterCacheEntry, len(pending))
	for _, entry := range pending {
		ch <- entry
	}
	close(ch)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entry := range ch {
				cutAutoCutout(entry)
			}
		}()
	}
	wg.Wait()
}
