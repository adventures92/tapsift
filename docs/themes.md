# Themes

Press `,` to open Settings, then select **Appearance** with `Tab` or a click. Choose a palette and press `Enter`. The palette applies to all session tabs for the current run. The terminal's profiles and saved TapSift preferences stay unchanged.

| Palette | `--theme` value | Colors |
| --- | --- | --- |
| GitHub Dark | `github-dark` | Default. Dark background and blue accent |
| GitHub Light | `github-light` | Light background and blue accent |
| Dracula | `dracula` | Purple-gray background and purple accent |
| Catppuccin Latte | `catppuccin-latte` | Light gray background and blue accent |
| Catppuccin Frappé | `catppuccin-frappe` | Slate background and soft blue accent |
| Catppuccin Macchiato | `catppuccin-macchiato` | Dark slate background and blue accent |
| Catppuccin Mocha | `catppuccin-mocha` | Deep navy background and pastel blue accent |
| Nord | `nord` | Cool gray-blue background and frost blue accent |
| Tokyo Night | `tokyo-night` | Deep navy background and blue accent |
| Tokyo Night Storm | `tokyo-night-storm` | Lighter navy background and blue accent |
| Solarized Dark | `solarized-dark` | Deep teal background and blue accent |
| Solarized Light | `solarized-light` | Cream background and blue accent |
| Gruvbox Dark | `gruvbox-dark` | Warm charcoal background and aqua accent |
| Gruvbox Light | `gruvbox-light` | Warm cream background and teal accent |
| Use terminal ANSI palette | `terminal` | Terminal foreground/background and its ANSI blue, red and yellow |

```sh
./bin/tapsift --demo --theme github-light
./bin/tapsift --demo --theme catppuccin-mocha
./bin/tapsift --theme terminal
./bin/tapsift --theme-file "$HOME/Downloads/My Preset.itermcolors"
```

**Settings** → **Logs** controls which rows or severity markers use the palette's colors. Severity letters remain visible in plain mode. TapSift respects `NO_COLOR` for terminal text colors.

## Import an iTerm2 color preset

1. In iTerm2, export your chosen preset from **Settings** → **Profiles** → **Colors** → **Color Presets**. [iTerm2 color presets](https://iterm2.com/documentation-preferences-profiles-colors.html)
2. In TapSift, open **Appearance** → **Import exported .itermcolors…**, enter the path and press `Enter`. To load the file at startup, pass `--theme-file PATH`. The file takes precedence over `--theme`.

TapSift reads a regular UTF-8 XML plist with the `.itermcolors` extension, up to 64 KiB. The file needs unsuffixed Foreground, Background and Selection colors, along with ANSI 1 (red), 3 (yellow), 4 (blue) and 8 (bright black). Those ANSI colors drive errors, warnings, accents and muted text/borders. The import uses the unsuffixed values in presets that include separate light and dark variants.

RGB components must be numbers from 0 to 1. Display P3 colors convert to terminal sRGB. Unnamed or legacy Calibrated RGB components are interpreted as sRGB. The result uses opaque colors. Imports accept Apple's standard plist declaration as text and reject entity references and custom DTDs. Export a color preset from iTerm2 if you have a binary plist or Dynamic Profiles JSON file. A failed Settings import leaves the current palette intact. A failed startup import reports an error.

## Palette credits

The presets map upstream colors to TapSift's text, selection and log roles. Some text shades are adjusted for their foreground role.

- GitHub Dark and Light use Primer tokens. [Primer theme reference](https://primer.style/product/getting-started/react/theme-reference/) · [Primer license](https://github.com/primer/primitives/blob/main/LICENSE)
- Dracula uses Dracula Classic. [Dracula specification](https://draculatheme.com/spec) · [Dracula license](https://github.com/dracula/dracula-theme/blob/master/LICENSE)
- Catppuccin uses the Latte, Frappé, Macchiato and Mocha flavors. [Catppuccin palette](https://catppuccin.com/palette/) · [Catppuccin palette license](https://github.com/catppuccin/palette/blob/main/LICENSE)
- Nord uses Polar Night, Snow Storm, Frost and Aurora. [Nord colors and palettes](https://www.nordtheme.com/docs/colors-and-palettes/) · [Nord license](https://github.com/nordtheme/nord/blob/develop/license)
- Tokyo Night and Storm use Folke's Night and Storm variants. [Night palette](https://github.com/folke/tokyonight.nvim/blob/main/extras/lua/tokyonight_night.lua) · [Storm palette](https://github.com/folke/tokyonight.nvim/blob/main/extras/lua/tokyonight_storm.lua) · [Tokyo Night license](https://github.com/folke/tokyonight.nvim/blob/main/LICENSE)
- Solarized Dark and Light use Ethan Schoonover's Solarized palette. [Solarized values](https://ethanschoonover.com/solarized/#the-values) · [Solarized license](https://github.com/altercation/solarized/blob/master/LICENSE)
- Gruvbox Dark and Light use Morhetz's default-contrast palettes. [Gruvbox source palette](https://github.com/morhetz/gruvbox/blob/master/colors/gruvbox.vim#L82-L121)
