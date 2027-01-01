# Dux Icons (dux-icons)

<p>
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="assets/hero-light.png">
    <img src="assets/hero-dark.png" alt="Dux Icons showing app logos on matching tiles, the Dux apps, folders and file types">
  </picture>
</p>

Icon theme generated from your colors

Change your wallpaper and the folder icons in your file manager change with it. You can keep the original app logos, tint them, or use a single color for everything.

DMS handles the color changes. On any other desktop you can run `dux-icons` yourself. It generates a regular freedesktop icon theme.

## Install

If you use DMS, Dux Icons is already built in. For other desktops, install [the package for your distro](https://duxlabs.dev/docs/dicons/installation) or build the command below.

### Dependencies

With Go 1.23 or newer you can install the generator directly.

```sh
go install github.com/duxlabs-dev/dux-icons/cmd/dux-icons@master
```

## Usage

### CLI

In DMS pick **Settings → Appearance → Icons → Dux Icons**. To pick the colors yourself, run

```sh
dux-icons --tile '#9ecaff' --glyph '#003258'
```

Select `dux-icons` in your desktop's icon theme settings. The files are in `~/.local/share/icons/dux-icons`.

### Go

DMS uses the Go package directly. From a Go module, run `go get github.com/duxlabs-dev/dux-icons` to try the same API.

```go
package main

import (
	"fmt"

	"github.com/duxlabs-dev/dux-icons"
)

func main() {
	fmt.Println(duxicons.Capabilities())
}
```

## Styles

<p>
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="assets/styles-light.png">
    <img src="assets/styles-dark.png" alt="The same six apps in color, tinted, themed, monochrome and glass styles">
  </picture>
</p>

[Tile shapes](assets/shapes-dark.png) · [Finishes](assets/finishes-dark.png) · [Files and folders](assets/files-dark.png)

## Credits

The file type marks come from Material Symbols (Apache-2.0). See [NOTICE](NOTICE). Symbolic icons from your apps and installed themes keep their own licenses.

## Contributing

Questions and bug reports go in [Issues](https://github.com/duxlabs-dev/dux-icons/issues). Icon fixes are welcome as PRs. For an icon that looks wrong, include the app name, your icon settings and a screenshot.

## License

[MIT](LICENSE) · Copyright © 2027 Dux Labs

Original work © 2026 Dux Icons contributors.
