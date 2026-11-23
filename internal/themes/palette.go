// Package themes defines TapSift palettes and reads exported iTerm2 color presets.
package themes

import "errors"

// Palette contains the terminal colors used by TapSift. Builtin and Load return
// each color as a lowercase #rrggbb string.
type Palette struct {
	Name, Foreground, Background, Muted, Accent, Error, Warning, Selection, Border string
}

const Default = "github-dark"

// Preset identifies a built-in RGB palette and its display label.
type Preset struct{ Name, Label string }

var builtins = []struct {
	label string
	Palette
}{
	// GitHub Primer
	{"GitHub Dark", Palette{
		Name: Default, Foreground: "#e6edf3", Background: "#0d1117", Muted: "#8b949e",
		Accent: "#58a6ff", Error: "#f85149", Warning: "#d29922", Selection: "#21262d", Border: "#30363d",
	}},
	{"GitHub Light", Palette{
		Name: "github-light", Foreground: "#1f2328", Background: "#ffffff", Muted: "#59636e",
		Accent: "#0969da", Error: "#d1242f", Warning: "#9a6700", Selection: "#ddf4ff", Border: "#d1d9e0",
	}},
	{"Dracula", Palette{
		Name: "dracula", Foreground: "#f8f8f2", Background: "#282a36", Muted: "#6272a4",
		Accent: "#bd93f9", Error: "#ff5555", Warning: "#f1fa8c", Selection: "#44475a", Border: "#6272a4",
	}},
	// Catppuccin maps Base, Text, Subtext 1 and Surface 0 to the main UI roles.
	{"Catppuccin Latte", Palette{
		Name: "catppuccin-latte", Foreground: "#4c4f69", Background: "#eff1f5", Muted: "#5c5f77",
		Accent: "#1e66f5", Error: "#d20f39", Warning: "#8a5609", Selection: "#ccd0da", Border: "#9ca0b0",
	}},
	{"Catppuccin Frappé", Palette{
		Name: "catppuccin-frappe", Foreground: "#c6d0f5", Background: "#303446", Muted: "#b5bfe2",
		Accent: "#8caaee", Error: "#e78284", Warning: "#e5c890", Selection: "#414559", Border: "#626880",
	}},
	{"Catppuccin Macchiato", Palette{
		Name: "catppuccin-macchiato", Foreground: "#cad3f5", Background: "#24273a", Muted: "#b8c0e0",
		Accent: "#8aadf4", Error: "#ed8796", Warning: "#eed49f", Selection: "#363a4f", Border: "#5b6078",
	}},
	{"Catppuccin Mocha", Palette{
		Name: "catppuccin-mocha", Foreground: "#cdd6f4", Background: "#1e1e2e", Muted: "#bac2de",
		Accent: "#89b4fa", Error: "#f38ba8", Warning: "#f9e2af", Selection: "#313244", Border: "#585b70",
	}},
	{"Nord", Palette{
		Name: "nord", Foreground: "#eceff4", Background: "#2e3440", Muted: "#a9b9cd",
		Accent: "#88c0d0", Error: "#e68f97", Warning: "#ebcb8b", Selection: "#434c5e", Border: "#4c566a",
	}},
	{"Tokyo Night", Palette{
		Name: "tokyo-night", Foreground: "#c0caf5", Background: "#1a1b26", Muted: "#a9b1d6",
		Accent: "#7aa2f7", Error: "#f7768e", Warning: "#e0af68", Selection: "#283457", Border: "#414868",
	}},
	{"Tokyo Night Storm", Palette{
		Name: "tokyo-night-storm", Foreground: "#c0caf5", Background: "#24283b", Muted: "#a9b1d6",
		Accent: "#7aa2f7", Error: "#f7768e", Warning: "#e0af68", Selection: "#2e3c64", Border: "#414868",
	}},
	{"Solarized Dark", Palette{
		Name: "solarized-dark", Foreground: "#93a1a1", Background: "#002b36", Muted: "#839496",
		Accent: "#61a9da", Error: "#f16c62", Warning: "#d8a71a", Selection: "#073642", Border: "#586e75",
	}},
	{"Solarized Light", Palette{
		Name: "solarized-light", Foreground: "#586e75", Background: "#fdf6e3", Muted: "#657b83",
		Accent: "#1c6599", Error: "#b92826", Warning: "#775c00", Selection: "#eee8d5", Border: "#93a1a1",
	}},
	{"Gruvbox Dark", Palette{
		Name: "gruvbox-dark", Foreground: "#ebdbb2", Background: "#282828", Muted: "#a89984",
		Accent: "#83a598", Error: "#fb6e59", Warning: "#fabd2f", Selection: "#3c3836", Border: "#665c54",
	}},
	{"Gruvbox Light", Palette{
		Name: "gruvbox-light", Foreground: "#3c3836", Background: "#fbf1c7", Muted: "#665c54",
		Accent: "#076678", Error: "#9d0006", Warning: "#865710", Selection: "#ebdbb2", Border: "#a89984",
	}},
}

// Presets returns independent metadata for the built-in RGB palettes in display order.
func Presets() []Preset {
	presets := make([]Preset, 0, len(builtins))
	for _, builtin := range builtins {
		presets = append(presets, Preset{Name: builtin.Name, Label: builtin.label})
	}
	return presets
}

// Names returns the built-in palette names in display order.
func Names() []string {
	names := make([]string, 0, len(builtins))
	for _, builtin := range builtins {
		names = append(names, builtin.Name)
	}
	return names
}

// Builtin returns a built-in palette. An empty name selects the default.
func Builtin(name string) (Palette, error) {
	if name == "" {
		name = Default
	}
	for _, builtin := range builtins {
		if builtin.Name == name {
			return builtin.Palette, nil
		}
	}
	return Palette{}, errors.New("unknown theme, see --help for available names")
}
