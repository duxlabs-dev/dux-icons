package duxicons

import (
	"io"
	"slices"

	"github.com/duxlabs-dev/dux-icons/internal/build"
	"github.com/duxlabs-dev/dux-icons/internal/color"
	"github.com/duxlabs-dev/dux-icons/internal/template"
)

func init() {
	template.DefaultAssets = Assets
	build.DefaultAssets = Assets
}

// Options configures a Dux Icons build, fingerprint, or source dump.
type Options = build.Options

// Tile configures per-app, shell, or Dux app tile colors and optional effects in memory.
type Tile struct {
	Tile   string  `json:"tile"`
	Glyph  string  `json:"glyph"`
	Back   string  `json:"back"`
	Ring   string  `json:"ring,omitempty"`
	Bare   string  `json:"bare,omitempty"`
	Cutout string  `json:"cutout,omitempty"`
	Tint   string  `json:"tint,omitempty"`
	Reach  float64 `json:"reach,omitempty"`
}

// TilesConfig supplies per-app and palette overrides directly without writing a temp JSON file.
type TilesConfig struct {
	Apps  map[string]Tile `json:"apps"`
	Shell *Tile           `json:"shell,omitempty"`
	Dux   *Tile           `json:"dux,omitempty"`
}

// BuildResult reports the input fingerprint, file counts, and warnings of a finished build.
type BuildResult struct {
	Fingerprint string
	Files       int
	Links       int
	Warnings    []string
}

// Session holds opened assets, lookups, fingerprint, and caches across source discovery and build.
type Session struct {
	inner *build.Session
}

// Capabilities returns the optional build flags and features supported by this version of Dux Icons.
func Capabilities() []string {
	return slices.Clone(build.Capabilities)
}

// DefaultInherits returns the themes a build inherits when Options.Inherits is empty, hicolor last.
func DefaultInherits() []string {
	chain, err := build.DefaultInherits(Options{})
	if err != nil {
		return []string{"hicolor"}
	}
	return chain
}

// Fingerprint returns the input digest covering embedded assets and installed desktop/icon paths.
func Fingerprint(env []string) (string, error) {
	return build.Fingerprint(Options{Env: env})
}

// OpenSession prepares a reusable session for source discovery and single-pass theme generation.
func OpenSession(opts Options) (*Session, error) {
	s, err := build.OpenSession(opts)
	if err != nil {
		return nil, err
	}
	return &Session{inner: s}, nil
}

// Fingerprint returns the input digest captured when the session opened.
func (s *Session) Fingerprint() string {
	if s == nil || s.inner == nil {
		return ""
	}
	return s.inner.Fingerprint()
}

// VendorSources returns eligible vendor app icon names mapped to their resolved source file paths.
func (s *Session) VendorSources() (map[string]string, error) {
	return s.inner.VendorSources()
}

// Build renders and publishes the icon theme using optional in-memory tile overrides.
func (s *Session) Build(tiles *TilesConfig) (BuildResult, error) {
	res, err := s.inner.Build(toInternalTiles(tiles), nil, nil)
	if err != nil {
		return BuildResult{}, err
	}
	return BuildResult{
		Fingerprint: res.Fingerprint,
		Files:       res.Files,
		Links:       res.Links,
		Warnings:    res.Warnings,
	}, nil
}

// Run executes a build, fingerprint, or source dump with opts.
func Run(opts Options, stdout, stderr io.Writer) int {
	return build.Run(opts, stdout, stderr)
}

// Main parses CLI arguments and executes the Dux Icons command.
func Main(args []string, env []string, stdout, stderr io.Writer) int {
	return build.Main(args, env, stdout, stderr)
}

func toInternalTile(t Tile) color.Tile {
	return color.Tile{
		Tile:   t.Tile,
		Glyph:  t.Glyph,
		Back:   t.Back,
		Ring:   t.Ring,
		Bare:   t.Bare,
		Cutout: t.Cutout,
		Tint:   t.Tint,
		Reach:  t.Reach,
	}
}

func toInternalTiles(cfg *TilesConfig) *color.TilesConfig {
	if cfg == nil {
		return nil
	}
	out := &color.TilesConfig{
		Apps: make(map[string]color.Tile, len(cfg.Apps)),
	}
	for name, tile := range cfg.Apps {
		out.Apps[name] = toInternalTile(tile)
	}
	if cfg.Shell != nil {
		t := toInternalTile(*cfg.Shell)
		out.Shell = &t
	}
	if cfg.Dux != nil {
		t := toInternalTile(*cfg.Dux)
		out.Dux = &t
	}
	return out
}
