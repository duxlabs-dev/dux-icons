package build

import (
	"path/filepath"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/ink"
	"github.com/duxlabs-dev/dux-icons/internal/raster"
)

// autoCutout caches accepted PNGs and empty results for logos without a readable mark.
func autoCutout(cache *rasterDiskCache, path string, checks *PNGChecks) ([]byte, [2]int) {
	var dims [2]int
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg":
	default:
		return nil, dims
	}
	entry := cache.entry(path, "auto-cutout-v1:"+legibilityKey)
	if entry.file == "" {
		return nil, dims
	}
	cache.use(entry)
	if data, err := raster.ReadSource(entry.file); err == nil {
		if len(data) == 0 {
			return nil, dims
		}
		if w, h, err := checks.Check(data); err == nil {
			return data, [2]int{w, h}
		}
	}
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
