package build

import (
	"compress/zlib"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

const embedRasterWorkers = 3

var embedRasterVersion = fmt.Sprintf("embed-raster-v1:%d", raster.EmbedRasterSide)

func isCacheableRasterExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

func checkPNGBytes(checks *PNGChecks, data []byte) (int, int, error) {
	if checks != nil {
		return checks.Check(data)
	}
	return raster.PNGCheck(data)
}

// cachedEmbedRaster returns a validated cached PNG, or a hit with empty data for an unsupported source.
func cachedEmbedRaster(entry rasterCacheEntry, checks *PNGChecks) ([]byte, int, int, bool) {
	if entry.file == "" {
		return nil, 0, 0, false
	}
	data, err := raster.ReadSource(entry.file)
	if err != nil {
		return nil, 0, 0, false
	}
	if len(data) == 0 {
		return nil, 0, 0, true
	}
	w, h, err := checkPNGBytes(checks, data)
	if err != nil || max(w, h) > raster.EmbedRasterSide {
		return nil, 0, 0, false
	}
	return data, w, h, true
}

// downsampleEmbedRaster area-downsamples oversized PNG/JPEG bytes and caches the result.
func downsampleEmbedRaster(
	entry rasterCacheEntry,
	kind string,
	data []byte,
	checks *PNGChecks,
) (mime string, out []byte, ow, oh int, ok bool) {
	var (
		img *image.NRGBA
		err error
	)
	switch kind {
	case "png":
		img, err = raster.DecodePNG(data)
	case "jpeg":
		img, err = raster.DecodeJPEG(data)
	default:
		return "", nil, 0, 0, false
	}
	if err != nil || img == nil {
		entry.write(nil)
		return "", nil, 0, 0, false
	}
	scaled := raster.Downsample(img, raster.EmbedRasterSide)
	encoded, err := raster.EncodeNRGBAPNGLevel(scaled, zlib.DefaultCompression)
	if err != nil {
		return "", nil, 0, 0, false
	}
	ow, oh = scaled.Rect.Dx(), scaled.Rect.Dy()
	if checks != nil {
		_, _, _ = checks.Check(encoded)
	}
	entry.write(encoded)
	return "image/png", encoded, ow, oh, true
}

// prefetchEmbedRasters warms the embed raster cache in parallel for oversized disk rasters missing from cacheDir.
func prefetchEmbedRasters(cache *rasterDiskCache, items []likelySource, checks *PNGChecks) {
	seen := make(map[string]bool, len(items))
	var pending []rasterCacheEntry
	for _, it := range items {
		p := it.Source.DiskPath
		if p == "" || seen[p] || !isCacheableRasterExt(p) {
			continue
		}
		seen[p] = true
		entry := cache.entry(p, embedRasterVersion)
		if entry.file == "" {
			continue
		}
		if cinfo, err := os.Stat(entry.file); err == nil && cinfo.Mode().IsRegular() {
			cache.use(entry)
			continue
		}
		if strings.EqualFold(filepath.Ext(p), ".png") {
			header, err := raster.ReadSourceLimit(entry.source, raster.MaxSourceBytes, 33)
			if err != nil {
				continue
			}
			if raster.Sniff(header) == "png" {
				w, h, err := raster.PNGDecodeSize(header)
				if err != nil {
					cache.use(entry)
					entry.write(nil)
					continue
				}
				if max(w, h) <= raster.EmbedRasterSide {
					continue
				}
			}
		}
		cache.use(entry)
		pending = append(pending, entry)
	}
	if len(pending) == 0 {
		return
	}
	workers := min(embedRasterWorkers, runtime.GOMAXPROCS(0), len(pending))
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
				data, err := raster.ReadSource(entry.source)
				if err != nil {
					continue
				}
				kind := raster.Sniff(data)
				var w, h int
				switch kind {
				case "png":
					w, h, err = raster.PNGDecodeSize(data)
				case "jpeg":
					w, h, err = raster.JPEGSize(data)
				default:
					continue
				}
				if err != nil {
					entry.write(nil)
					continue
				}
				if max(w, h) <= raster.EmbedRasterSide {
					continue
				}
				downsampleEmbedRaster(entry, kind, data, checks)
			}
		}()
	}
	wg.Wait()
}
