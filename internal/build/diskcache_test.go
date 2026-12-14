package build

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRasterCacheKeyTracksFileReplacementAtEpoch(t *testing.T) {
	dir := t.TempDir()
	path, replacement := filepath.Join(dir, "app.png"), filepath.Join(dir, "next.png")
	epoch := time.Unix(0, 0)
	for filename, data := range map[string]string{path: "old", replacement: "new"} {
		if err := os.WriteFile(filename, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filename, epoch, epoch); err != nil {
			t.Fatal(err)
		}
	}
	cache := newRasterDiskCache(dir, "cutouts")
	before := cache.entry(path, "v1")
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	after := cache.entry(path, "v1")
	if before.source != after.source || before.name == "" || after.name == "" || before.name == after.name {
		t.Fatalf("same-path replacement with fixed size and mtime must change the cache key: %v, %v", before, after)
	}
	before.write([]byte("old"))
	if _, err := os.Stat(before.file); !os.IsNotExist(err) {
		t.Fatalf("a replaced source must not write the old entry: %v", err)
	}
}

func TestRasterCacheKeySurvivesHardlinkChanges(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "app.png")
	if err := os.WriteFile(source, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := newRasterDiskCache(dir, "rasters")
	before := cache.entry(source, "v1")
	link := filepath.Join(dir, "deployment.png")
	if err := os.Link(source, link); err != nil {
		t.Fatal(err)
	}
	if after := cache.entry(source, "v1"); before.name == "" || after.name != before.name {
		t.Fatalf("hardlink creation changed the cache key: %v, %v", before, after)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if after := cache.entry(source, "v1"); after.name != before.name {
		t.Fatalf("hardlink removal changed the cache key: %v, %v", before, after)
	}
}
