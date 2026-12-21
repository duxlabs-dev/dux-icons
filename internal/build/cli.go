package build

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-icons/internal/color"
)

// HelpText returns the CLI help message matching DMS parseGeneratorFlags expectations.
func HelpText() string {
	return fmt.Sprintf(`usage: dux-icons [options]

Build the %s theme from the template, own icons and the vendor icons of installed apps.

options:
  -h, --help            show this help message and exit
  --out DIR             directory to publish the theme to (default: $XDG_DATA_HOME/icons/%s)
  --name NAME           theme name written to index.theme (default: the Name in index.theme.in)
  --palette FILE        JSON with tile, glyph and optionally back colors
  --from-dms            read colors from $XDG_CACHE_HOME/dms/dms-colors.json
  --mode {dark,light}   DMS color mode for --from-dms (default: the file's mode)
  --tile HEX            tile color, e.g. #9ecaff
  --glyph HEX           glyph color, e.g. #003258
  --back HEX            back plate color (default: the tile color 12 tones darker)
  --app-style {color,tinted,themed,monochrome,glass}
                        how app icons are drawn: 'color' keeps each app's own artwork; 'tinted' repaints it in tones
                        between the tile and glyph colors; 'themed' and 'monochrome' draw each as a one-color glyph
                        on its tile, from our own symbolic art, a glyph in src/mono/apps, the app's -symbolic icon,
                        one from an installed icon theme, its SVG without the plate, a --tiles cutout or its SVG
                        tinted when that reads at dock size, else in tones between the tile and glyph colors as
                        'tinted' draws it; the --tiles colors tell themed and monochrome apart; 'glass' draws the
                        same glyphs on a tile of tinted glass, a light glyph on a dark tint in a dark scheme and a
                        dark one on a light tint in a light scheme, the tile as
                        opaque as the glyph needs to read over any backdrop (default: recipe 'appStyle', else tinted
                        when recipe 'mono' is true, else color)
  --auto-cutout, --no-auto-cutout
                        extract a readable glyph from a raster logo when no cutout is supplied (default: on)
  --shape NAME          tile shape, a file in src/templates, or 'none' for app icons without a tile
                        (default: recipe 'template')
  --gradient, --no-gradient
                        shade the tile from lighter at the top to darker at the bottom; a glass app tile has its own
                        sheen instead (default: recipe 'gradient')
  --tiles FILE          JSON {"apps": {"<icon name>": TILE}, "shell": TILE, "dux": TILE} (each key optional), TILE
                        being {"tile": HEX, "glyph": HEX, "back": HEX, "ring": HEX, "reach": N, "cutout": PNG} with only
                        tile required: "apps" colors listed installed apps, "shell" our own app icons in src/own/apps
                        and "dux" installed dev.duxlabs.* apps, both recolored in the color style to the hue of
                        "tint": HEX (default: its tile); glyph defaults to the theme glyph, back to the tile color 12
                        tones darker; ring draws a %s-unit line of that color inside the tile edge; reach, above 0, is
                        the icon's farthest opaque pixel from its center as a fraction of its half-size, and grows
                        the icon (up to 2x) to fill the tile, which is then left flat; cutout is the app's mark as a
                        white PNG with the mark in its alpha, drawn by the themed app styles; other own icons and the
                        tile-free copies keep the theme colors
  --own-tone L          CIELAB lightness 0-100 the lightest color of a recolored dev.duxlabs.* app lands on, every
                        other color moving with it (default: each color keeps its own lightness)
  --own-tile {auto,deep,theme}
                        the tile of the installed dev.duxlabs.* apps in the color style: 'deep' moves it a deep tone
                        below their light art, 'theme' keeps the tile every other app wears and retones the art to
                        read on it, 'auto' is deep when --tiles colors apps or our apps and theme otherwise (default:
                        recipe 'ownTile', else theme)
  --initials, --no-initials
                        draw an app whose icon is found nowhere as the first letter or digit of its name on its tile
                        (default: recipe 'initials', else no)
  --files-style {standard,color}
                        how own files, folders and places are drawn: 'standard' on the tile like every other icon, or
                        'color' without it, filling the icon: folders and places in the theme hue, each file type in
                        its own category hue (archives green, video purple, ...) turned toward the theme hue, with a
                        rim that keeps them apart from dark and light panels; own app icons keep the tile in both
                        (default: recipe 'filesStyle', else standard)
  --optical-size, --no-optical-size
                        size and center app art by its visual weight instead of its bounding box, so a solid disc and
                        a thin wordmark look alike in size, and give art drawn on its own plate one margin (color and
                        tinted styles; default: recipe 'opticalSize')
  --plate-bleed, --no-plate-bleed
                        on a --tiles tile without a ring, grow art drawn on its own plate past the tile edge so the
                        plate becomes the tile, instead of a tile inside a tile (color style; default: recipe
                        'plateBleed')
  --min-raster N        when an app's best icon is a raster under N pixels, use a scalable icon of the same name from
                        the recipe's installed 'vendorThemes' instead, if one exists (default: recipe 'minRaster', else
                        0, off)
  --highlight, --no-highlight
                        give tiles a thin rim just inside their edge, lit white at the top and fading to a faint shade
                        at the bottom; a glass app tile always has its light rim (default: recipe 'highlight')
  --shadow, --no-shadow
                        the 3D finish: draw tiles a little smaller over a soft shadow below them; a glass tile shows
                        only the shadow outside it (default: recipe 'shadow')
  --finish-strength N   0-100, how strong the gradient, highlight and shadow are, %s as designed, 0 leaving them off
                        and 100 twice as strong; also how frosted a glass tile is, from clear at 0 to frosted at 100
                        (default: recipe 'finishStrength', else 50)
  --small-sizes, --no-small-sizes
                        also write app icons for 16, 22 and 24 pixel panels: a flat tile, no shading or highlight, the
                        logo grown to fill more of it (default: recipe 'smallSizes')
  --symbolic, --no-symbolic
                        also write <app>-symbolic icons that panels recolor, from our own symbolic art, a glyph in
                        src/mono/apps, the app's -symbolic icon or one from an installed theme, when it is plain
                        filled shapes; never under a name that would stand in for a more specific symbolic icon an app
                        installs (default: recipe 'symbolic')
  --folder-colors, --no-folder-colors
                        also write folder-red, folder-blue, ... and their -open and special-folder variants, which file
                        managers offer as folder colors, drawn like the theme's folders (default: recipe
                        'folderColors')
  --inherits THEMES     comma-separated icon themes to look in, in order, for icons the pack does not draw, such as
                        menu and toolbar actions; themes that are not installed are skipped and hicolor always comes
                        last (default: recipe 'inherits', else hicolor)
  --dump-sources        print JSON {"apps": {"<icon name>": "<source file>"}} for the app icons a build would frame
                        and a tile could color, then exit without building; needs no colors and takes the style
                        options too
  --fingerprint         print a digest of this tool, its src and the installed apps and icons a build reads, which
                        changes whenever a build with the same arguments could come out different, then exit without
                        building; a build prints it last and --dump-sources as its 'fingerprint', each taken before
                        reading anything else
  -v, --verbose         list every skipped icon
`, Product, DefaultOutName, color.Fmt(color.RingWidth), color.Fmt(color.FinishStrength))
}

func parseRangeFloat(value, kind string) (float64, error) {
	v, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(v) || v < 0 || v > 100 {
		return 0, fmt.Errorf("needs a %s from 0 to 100, not %q", kind, value)
	}
	return v, nil
}

func boolPtr(v bool) *bool {
	return &v
}

// ParseArgs parses GNU-style CLI flags into Options. The boolean result reports whether -h/--help was requested.
func ParseArgs(args []string) (Options, bool, error) {
	opts := Options{AutoCutout: true}
	var extras []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			extras = append(extras, args[i+1:]...)
			break
		}
		if arg == "-h" || arg == "--help" {
			return opts, true, nil
		}
		if arg == "-v" || arg == "--verbose" {
			opts.Verbose = true
			continue
		}
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			for j := 1; j < len(arg); j++ {
				switch arg[j] {
				case 'h':
					return opts, true, nil
				case 'v':
					opts.Verbose = true
				default:
					return opts, false, fmt.Errorf("unrecognized arguments: %s", arg)
				}
			}
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			extras = append(extras, arg)
			continue
		}

		name, val, hasEq := strings.Cut(arg, "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("argument %s: expected one argument", name)
			}
			i++
			return args[i], nil
		}
		noVal := func() error {
			if hasEq {
				return fmt.Errorf("argument %s: ignored explicit argument %q", name, val)
			}
			return nil
		}

		switch name {
		case "--out":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Out = v
		case "--name":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Name = &v
		case "--palette":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Palette = v
		case "--from-dms":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.FromDMS = true
		case "--mode":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			if v != "dark" && v != "light" {
				return opts, false, fmt.Errorf("argument --mode: invalid choice: %q (choose from dark, light)", v)
			}
			opts.Mode = v
		case "--tile", "--badge":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Tile = v
		case "--glyph":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Glyph = v
		case "--back":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Back = v
		case "--app-style":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			if !slices.Contains(color.AppStyles[:], v) {
				return opts, false, fmt.Errorf("argument --app-style: invalid choice: %q (choose from %s)", v, strings.Join(color.AppStyles[:], ", "))
			}
			opts.AppStyle = v
		case "--mono":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.AppStyle = "tinted"
		case "--no-mono":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.AppStyle = "color"
		case "--shape":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Shape = v
		case "--gradient":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Gradient = boolPtr(true)
		case "--no-gradient":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Gradient = boolPtr(false)
		case "--tiles":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			opts.Tiles = v
		case "--own-tone":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			tone, err := parseRangeFloat(v, "lightness")
			if err != nil {
				return opts, false, fmt.Errorf("argument --own-tone: %v", err)
			}
			opts.OwnTone = &tone
		case "--own-tile":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			if !slices.Contains(color.OwnTiles[:], v) {
				return opts, false, fmt.Errorf("argument --own-tile: invalid choice: %q (choose from %s)", v, strings.Join(color.OwnTiles[:], ", "))
			}
			opts.OwnTile = v
		case "--initials":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Initials = boolPtr(true)
		case "--no-initials":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Initials = boolPtr(false)
		case "--files-style":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			if !slices.Contains(color.FilesStyles[:], v) {
				return opts, false, fmt.Errorf("argument --files-style: invalid choice: %q (choose from %s)", v, strings.Join(color.FilesStyles[:], ", "))
			}
			opts.FilesStyle = v
		case "--optical-size":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.OpticalSize = boolPtr(true)
		case "--no-optical-size":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.OpticalSize = boolPtr(false)
		case "--plate-bleed":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.PlateBleed = boolPtr(true)
		case "--no-plate-bleed":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.PlateBleed = boolPtr(false)
		case "--min-raster":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return opts, false, fmt.Errorf("argument --min-raster: invalid int value: %q", v)
			}
			opts.MinRaster = &n
		case "--highlight":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Highlight = boolPtr(true)
		case "--no-highlight":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Highlight = boolPtr(false)
		case "--shadow":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Shadow = boolPtr(true)
		case "--no-shadow":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Shadow = boolPtr(false)
		case "--finish-strength":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			s, err := parseRangeFloat(v, "strength")
			if err != nil {
				return opts, false, fmt.Errorf("argument --finish-strength: %v", err)
			}
			opts.FinishStrength = &s
		case "--small-sizes":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.SmallSizes = boolPtr(true)
		case "--no-small-sizes":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.SmallSizes = boolPtr(false)
		case "--symbolic":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Symbolic = boolPtr(true)
		case "--no-symbolic":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Symbolic = boolPtr(false)
		case "--folder-colors":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.FolderColors = boolPtr(true)
		case "--no-folder-colors":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.FolderColors = boolPtr(false)
		case "--inherits":
			v, err := nextVal()
			if err != nil {
				return opts, false, err
			}
			themes := strings.Split(v, ",")
			if _, err := InheritChain(themes); err != nil {
				return opts, false, fmt.Errorf("argument --inherits: expected comma-separated icon theme names, not %q", v)
			}
			opts.Inherits = themes
		case "--auto-cutout", "--no-auto-cutout":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.AutoCutout = name == "--auto-cutout"
		case "--dump-sources":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.DumpSources = true
		case "--fingerprint":
			if err := noVal(); err != nil {
				return opts, false, err
			}
			opts.Fingerprint = true
		default:
			return opts, false, fmt.Errorf("unrecognized arguments: %s", arg)
		}
	}

	if len(extras) > 0 {
		return opts, false, fmt.Errorf("unrecognized arguments: %s", strings.Join(extras, " "))
	}
	return opts, false, nil
}

func envSliceToMap(env []string) map[string]string {
	if env == nil {
		env = os.Environ()
	}
	out := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			out[k] = v
		}
	}
	return out
}

func writeIndentedJSON(w io.Writer, value any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(value); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// RunErr executes a build, --fingerprint, or --dump-sources run and returns any error.
func RunErr(opts Options, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if opts.Fingerprint {
		digest, err := Fingerprint(opts)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, digest)
		return err
	}
	sess, err := OpenSession(opts)
	if err != nil {
		return err
	}
	if opts.DumpSources {
		sources, err := sess.VendorSources()
		if err != nil {
			return err
		}
		listing := struct {
			Apps        map[string]string `json:"apps"`
			Fingerprint string            `json:"fingerprint"`
		}{
			Apps:        sources,
			Fingerprint: sess.Fingerprint(),
		}
		return writeIndentedJSON(stdout, listing)
	}
	_, err = sess.Build(nil, stdout, stderr)
	return err
}

// Run executes the icon theme build with the supplied Options and writes output to stdout and stderr.
func Run(opts Options, stdout, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	if err := RunErr(opts, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "%s: error: %v\n", Product, err)
		return 1
	}
	return 0
}

// Main parses CLI arguments, handles -h/--help, and runs the build pipeline.
func Main(args []string, env []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	opts, help, err := ParseArgs(args)
	if help {
		_, _ = io.WriteString(stdout, HelpText())
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: error: %v\n", Product, err)
		return 2
	}
	opts.Env = env
	return Run(opts, stdout, stderr)
}
