package themes

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func TestPresetRegistryProvidesIndependentNamesAndLabels(t *testing.T) {
	want := []string{
		"github-dark", "github-light", "dracula",
		"catppuccin-latte", "catppuccin-frappe", "catppuccin-macchiato", "catppuccin-mocha",
		"nord", "tokyo-night", "tokyo-night-storm", "solarized-dark", "solarized-light", "gruvbox-dark", "gruvbox-light",
	}
	names, presets := Names(), Presets()
	if !slices.Equal(names, want) || len(presets) != len(want) {
		t.Fatalf("unexpected preset names: %v", names)
	}
	labels := make(map[string]bool)
	for index, preset := range presets {
		if preset.Name != names[index] || preset.Label == "" || labels[preset.Label] || strings.ContainsFunc(preset.Label, unicode.IsControl) {
			t.Fatalf("invalid preset metadata at position %d: %+v", index, preset)
		}
		labels[preset.Label] = true
	}
	names[0], presets[0] = "changed", Preset{}
	if Names()[0] != Default || Presets()[0] != (Preset{Name: Default, Label: "GitHub Dark"}) {
		t.Fatal("changing returned metadata modified the registry")
	}
}

func TestBuiltinPalettesUseSafeRGB(t *testing.T) {
	valid := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	for _, name := range Names() {
		palette, err := Builtin(name)
		if err != nil || palette.Name != name {
			t.Fatalf("theme %q: %+v, %v", name, palette, err)
		}
		for _, color := range []string{palette.Foreground, palette.Background, palette.Muted, palette.Accent, palette.Error,
			palette.Warning, palette.Selection, palette.Border} {
			if !valid.MatchString(color) {
				t.Fatalf("theme %q has invalid RGB color %q", name, color)
			}
		}
	}
	if palette, _ := Builtin(""); palette.Name != Default {
		t.Fatalf("default palette = %q", palette.Name)
	}
	if palette, err := Builtin("\x1b]1337;private-preset\a"); palette != (Palette{}) || err == nil ||
		strings.Contains(err.Error(), "private-preset") {
		t.Fatalf("malformed theme name returned a palette or echoed input: %+v, %v", palette, err)
	}
}

func TestLoadITermColorPreset(t *testing.T) {
	want := Palette{
		Name: "iterm", Foreground: "#ffffff", Background: "#000000", Muted: "#808080", Accent: "#893bc6",
		Error: "#800000", Warning: "#ffff00", Selection: "#404040", Border: "#808080",
	}
	name := filepath.Join(t.TempDir(), "Color sample.itermcolors")
	data := samplePreset + strings.Repeat(" ", maxPresetBytes-len(samplePreset))
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(name)
	if err != nil || got != want {
		t.Fatalf("import = %+v, %v; want %+v", got, err, want)
	}
	unchanged, err := os.ReadFile(name)
	if err != nil || string(unchanged) != data {
		t.Fatal("import changed the source preset")
	}
	if err := os.WriteFile(name, append(unchanged, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(name); got != (Palette{}) || err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("oversized import = %+v, %v", got, err)
	}
}

func TestRejectMalformedITermColorPresets(t *testing.T) {
	for _, test := range []struct {
		name, old, replacement string
	}{
		{"foreign doctype", `PUBLIC "-//Apple`, `PUBLIC "-//Other`},
		{"entity definition", `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">`, `<!DOCTYPE plist [<!ENTITY x "file-content">]>`},
		{"entity reference", "<real>0.5</real>", "<real>&#x31;</real>"},
		{"processing directive", "<dict>", "<dict><?private unsafe?>"},
		{"nested scalar", "<real>0.5</real>", "<real><real>0.5</real></real>"},
		{"deep nesting", "<dict>", strings.Repeat("<dict>", 1024)},
		{"no RGB component", "<key>Red Component</key><real>0.5</real>", ""},
		{"missing required color", "<key>Ansi 3 Color</key>", "<key>Ansi 3 Color (Dark)</key>"},
		{"duplicate color", "<key>Ansi 3 Color</key>", "<key>Ansi 1 Color</key>"},
		{"duplicate component", "<key>Red Component</key>", "<key>Green Component</key>"},
		{"too big", "<real>0.5</real>", "<real>1.1</real>"},
		{"negative", "<real>0.5</real>", "<real>-0.001</real>"},
		{"NaN", "<real>0.5</real>", "<real>NaN</real>"},
		{"infinity", "<real>0.5</real>", "<real>Inf</real>"},
		{"not numeric", "<real>0.5</real>", "<real>private-preset</real>"},
		{"wrong integer", "<real>0.5</real>", "<integer>0.5</integer>"},
		{"unsafe numeric text", "<real>0.5</real>", "<real>\x1b[32m0.5</real>"},
		{"unknown color space", "<string>P3</string>", "<string>private-preset</string>"},
		{"missing root end", "</plist>", ""},
		{"trailing data", "</plist>", "</plist><plist/>"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !strings.Contains(samplePreset, test.old) {
				t.Fatal("fixture replacement did not find its target")
			}
			input := strings.Replace(samplePreset, test.old, test.replacement, 1)
			palette, err := parsePreset([]byte(input))
			if palette != (Palette{}) || err == nil || strings.Contains(err.Error(), "private-preset") {
				t.Fatalf("malformed input returned a palette or echoed input: %+v, %v", palette, err)
			}
		})
	}
}

func TestLoadRejectsOtherFormatsAndDirectories(t *testing.T) {
	dir := t.TempDir()
	wrong := filepath.Join(dir, "config.json")
	if err := os.WriteFile(wrong, []byte(samplePreset), 0o600); err != nil {
		t.Fatal(err)
	}
	wrongDir := filepath.Join(dir, "folder.itermcolors")
	if err := os.Mkdir(wrongDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{wrong, wrongDir, filepath.Join(dir, "missing.itermcolors")} {
		if palette, err := Load(name); palette != (Palette{}) || err == nil {
			t.Fatalf("invalid preset path loaded: %+v, %v", palette, err)
		}
	}
}

var samplePreset = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` +
	colorSample("Foreground Color", "1", "1", "1", "sRGB") +
	colorSample("Background Color", "0", "0", "0", "") +
	colorSample("Selection Color", "0.25", "0.25", "0.25", "Calibrated") +
	colorSample("Ansi 1 Color", "0.5", "0", "0", "") +
	colorSample("Ansi 3 Color", "1", "1", "0", "") +
	colorSample("Ansi 4 Color", "0.5", "0.25", "0.75", "P3") +
	colorSample("Ansi 4 Color (Dark)", "0", "1", "1", "sRGB") +
	colorSample("Ansi 8 Color", "0.5", "0.5", "0.5", "") +
	`</dict></plist>`

func colorSample(name, red, green, blue, space string) string {
	colorSpace := ""
	if space != "" {
		colorSpace = "<key>Color Space</key><string>" + space + "</string>"
	}
	return fmt.Sprintf(`<key>%s</key><dict>%s
<key>Alpha Component</key><integer>1</integer>
<key>Red Component</key><real>%s</real>
<key>Green Component</key><real>%s</real>
<key>Blue Component</key><real>%s</real></dict>`, name, colorSpace, red, green, blue)
}
