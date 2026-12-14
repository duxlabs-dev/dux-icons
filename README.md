# Dux Icons

<div align="center">
  <a href="https://duxlabs.dev">
    <picture>
      <source media="(prefers-color-scheme: light)" srcset="assets/dux-logo-light.svg">
      <img src="assets/dux-logo-dark.svg" alt="Dux logo" width="140">
    </picture>
  </a>

### An icon theme that follows your colors

Built for [DMS](https://github.com/duxlabs-dev/dux-shell), works on any freedesktop desktop

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/hero-light.png">
  <img src="assets/hero-dark.png" alt="Dux Icons banner: the Dux logo and title beside three grouped rows on squircle tiles — Edge Match app icons, the four Dux apps (Files, Calendar, Edit, Connect), and theme-colored folders and file types" width="1080">
</picture>

</div>

Dux Icons is a generated icon theme. It frames each app's artwork on a Material tile, draws folders and file types itself, and paints all of it from your current Material colors. Change the wallpaper and the icons change with it.

It is a generator, not a full hand-drawn app set. Apps keep their shipped artwork by default; Dux Icons supplies the frame and color, plus original vector replacements for Slack, Ghostty and GNOME Software.

## Features

**Your apps, one shape**
Every installed app with a `.desktop` entry gets its own icon framed on the same tile. New apps work without waiting for custom artwork; Slack, Ghostty and GNOME Software use Dux-drawn vectors for cleaner tiling.

**Follows your theme**
Tiles, folders and file types take Material `primary` and `on_primary`. With DMS they repaint on every wallpaper or theme change. Without DMS you pass the colors yourself.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/shapes-light.png">
  <img src="assets/shapes-dark.png" alt="Dux Icons folder, settings and file type icons in the seven tile shapes, each row in a different wallpaper color, the last three rows shaded" width="1000">
</picture>

**Tile finishes**
Use flat tiles, a soft gradient, a lit rim, a soft 3D shadow, or a combination of them. Finish strength adjusts the effect and how frosted Glass appears.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/finishes-light.png">
  <img src="assets/finishes-dark.png" alt="The same six apps with four tile finishes: Flat, Shaded, Highlight and 3D" width="1000">
</picture>

**Folders and file types**
Folders, the home and XDG user folders, trash, network places and the common file types are drawn for the theme and use the same colors: on the tile like your apps (Standard), or as full-color folders and documents with each file type in its own hue (Color). Named folder-color variants are included for file managers that support them.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/files-light.png">
  <img src="assets/files-dark.png" alt="Dux Icons color folders, file types, Standard tiled files and folders, and eight named folder-color variants" width="1000">
</picture>

**Tiles in each app's color**
Keep every tile on the theme color, choose a tonal Best Match from each logo, match the logo's own background with Edge Match, or draw a colored ring around a neutral tile.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/tiles-light.png">
  <img src="assets/tiles-dark.png" alt="The same six apps with Theme, Best Match, Edge Match and Ring tile colors" width="1000">
</picture>

**App icon styles**
Keep each app's artwork in its own colors (Color), repaint it in two tones of its tile (Tinted), or draw every app as a one-color glyph on a tile in your theme hue (Themed) or in near-neutral gray (Monochrome), or on a see-through glass tile (Glass). Glyphs come from the app's own symbolic icon where it ships one, from a symbolic icon of an icon theme you have installed, or from the app's icon with its backing plate removed.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="assets/styles-light.png">
  <img src="assets/styles-dark.png" alt="The same six apps in all five app styles: Color (Edge Match), Tinted, Themed, Monochrome and Glass, then in Color on ring tiles" width="1000">
</picture>

**A normal icon theme**
The output is a standard freedesktop theme of scalable SVGs. GTK, Qt and KDE apps can all use it. Any name it does not provide, such as menu and toolbar actions, falls back to Adwaita, then `hicolor`; `--inherits` picks other themes, and ones that are not installed are skipped.

## Installation

Dux Icons is packaged as `dux-icons` for Arch (AUR), Fedora and CentOS (Copr), Debian and openSUSE (OBS), Ubuntu (PPA) and Void. Add the [Dux Labs repository](https://duxlabs.dev/docs/repo/) for your distribution and install it:

```bash
paru -S dux-icons                # Arch
sudo dnf install dux-icons       # Fedora, after enabling the duxlabs/dux-repo Copr
sudo apt install dux-icons       # Debian and Ubuntu
sudo zypper install dux-icons    # openSUSE
sudo xbps-install -S dux-icons   # Void
```

From source, you need Go 1.23 or newer and nothing else:

```bash
git clone https://github.com/duxlabs-dev/dux-icons.git
cd dux-icons
make install
```

## Usage

With DMS, once `dux-icons` is installed, pick **Dux Icons** under Settings → Appearance → Icons. DMS runs the generator directly in-process via the `github.com/duxlabs-dev/dux-icons` Go package and rebuilds the theme on every wallpaper or theme change.

Without DMS, run the standalone `dux-icons` CLI with your two colors. The theme is built into `~/.local/share/icons/dux-icons`:

```bash
dux-icons --tile '#9ecaff' --glyph '#003258'
```

Options, tile shapes, the build recipe and drawing your own icons are covered in the [Dux Icons documentation](https://duxlabs.dev/docs/dicons/).

## Development

```bash
go test . ./internal/... ./cmd/...
```

## Credits

Type marks on folders and file types are adapted from [Material Symbols](https://github.com/google/material-design-icons), Apache-2.0. See [NOTICE](NOTICE).

In the Themed and Monochrome styles, many app glyphs come from icon themes already on your system, such as [Papirus](https://github.com/PapirusDevelopmentTeam/papirus-icon-theme), [Adwaita](https://gitlab.gnome.org/GNOME/adwaita-icon-theme) and [Breeze](https://invent.kde.org/frameworks/breeze-icons), and from the symbolic icons apps ship themselves. Thank you to their authors. Dux Icons reads them at build time on your machine and never bundles them; they keep their own licenses.

## License

[MIT](LICENSE)
