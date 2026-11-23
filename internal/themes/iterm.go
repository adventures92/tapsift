package themes

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const maxPresetBytes = 64 * 1024

var errPresetXML = errors.New("invalid iTerm2 XML color preset")

// Load reads a regular .itermcolors export. It uses unsuffixed color keys and
// maps ANSI blue, red, yellow, and bright black to TapSift's semantic colors.
// Colors are opaque, as terminal rendering uses three 8-bit RGB channels.
func Load(path string) (Palette, error) {
	if !strings.EqualFold(filepath.Ext(path), ".itermcolors") {
		return Palette{}, errors.New("choose an exported .itermcolors file")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return Palette{}, errors.New("iTerm2 color preset must be a readable regular file")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Palette{}, errors.New("could not open iTerm2 color preset")
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Palette{}, errors.New("iTerm2 color preset must be a readable regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPresetBytes+1))
	if err != nil {
		return Palette{}, errors.New("could not read iTerm2 color preset")
	}
	if len(data) > maxPresetBytes {
		return Palette{}, errors.New("iTerm2 color preset exceeds 64 KiB")
	}
	return parsePreset(data)
}

func parsePreset(data []byte) (Palette, error) {
	if bytes.ContainsRune(data, '&') {
		return Palette{}, errPresetXML
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	d := presetDecoder{xml.NewDecoder(bytes.NewReader(data))}
	const plistDoctype = `DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"`
	var declaration, doctype bool
	var root xml.StartElement
	for root.Name.Local == "" {
		token, err := d.next()
		if err != nil {
			return Palette{}, errPresetXML
		}
		switch token := token.(type) {
		case xml.ProcInst:
			if declaration || doctype || token.Target != "xml" {
				return Palette{}, errPresetXML
			}
			declaration = true
		case xml.Directive:
			// iTerm2 exports the Apple plist declaration. The XML decoder
			// treats it as an inert token and never fetches the referenced DTD.
			if doctype || string(token) != plistDoctype {
				return Palette{}, errPresetXML
			}
			doctype = true
		case xml.StartElement:
			root = token
		default:
			return Palette{}, errPresetXML
		}
	}
	if root.Name != (xml.Name{Local: "plist"}) || len(root.Attr) != 1 ||
		root.Attr[0] != (xml.Attr{Name: xml.Name{Local: "version"}, Value: "1.0"}) {
		return Palette{}, errPresetXML
	}
	colors := make(map[string]string)
	if err := d.dict(func(key string) error {
		color, err := d.color()
		if err == nil {
			colors[key] = color
		}
		return err
	}); err != nil {
		return Palette{}, err
	}
	end, err := d.next()
	if err != nil || end != (xml.EndElement{Name: root.Name}) {
		return Palette{}, errPresetXML
	}
	if _, err := d.next(); err != io.EOF {
		return Palette{}, errPresetXML
	}
	for _, required := range []string{"Foreground Color", "Background Color", "Selection Color", "Ansi 1 Color", "Ansi 3 Color", "Ansi 4 Color", "Ansi 8 Color"} {
		if colors[required] == "" {
			return Palette{}, fmt.Errorf("iTerm2 color preset is missing %s", required)
		}
	}
	return Palette{
		Name: "iterm", Foreground: colors["Foreground Color"], Background: colors["Background Color"],
		Muted: colors["Ansi 8 Color"], Accent: colors["Ansi 4 Color"], Error: colors["Ansi 1 Color"],
		Warning: colors["Ansi 3 Color"], Selection: colors["Selection Color"], Border: colors["Ansi 8 Color"],
	}, nil
}

type presetDecoder struct{ *xml.Decoder }

func (d presetDecoder) next() (xml.Token, error) {
	for {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch token := token.(type) {
		case xml.Comment:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(token)) == 0 {
				continue
			}
		}
		return token, nil
	}
}

func (d presetDecoder) dict(readValue func(string) error) error {
	token, err := d.next()
	start, ok := token.(xml.StartElement)
	name := xml.Name{Local: "dict"}
	if err != nil || !ok || start.Name != name || len(start.Attr) != 0 {
		return errPresetXML
	}
	seen := make(map[string]bool)
	for {
		token, err := d.next()
		if err != nil {
			return errPresetXML
		}
		if token == (xml.EndElement{Name: name}) {
			return nil
		}
		key, err := d.scalar(token, "key")
		if err != nil || key == "" || seen[key] {
			return errPresetXML
		}
		seen[key] = true
		if err := readValue(key); err != nil {
			return err
		}
	}
}

func (d presetDecoder) scalar(token xml.Token, name string) (string, error) {
	start, ok := token.(xml.StartElement)
	if !ok || start.Name != (xml.Name{Local: name}) || len(start.Attr) != 0 {
		return "", errPresetXML
	}
	content, err := d.Token()
	text, ok := content.(xml.CharData)
	if err != nil || !ok {
		return "", errPresetXML
	}
	value := strings.TrimSpace(string(text))
	end, err := d.Token()
	if err != nil || end != (xml.EndElement{Name: start.Name}) {
		return "", errPresetXML
	}
	return value, nil
}

func (d presetDecoder) color() (string, error) {
	components := make(map[string]float64, 4)
	var space string
	if err := d.dict(func(key string) error {
		token, err := d.next()
		if err != nil {
			return errPresetXML
		}
		switch key {
		case "Color Space":
			space, err = d.scalar(token, "string")
			return err
		case "Red Component", "Green Component", "Blue Component", "Alpha Component":
			var text string
			if start, ok := token.(xml.StartElement); ok && start.Name.Local == "integer" {
				text, err = d.scalar(token, "integer")
				if err != nil || (text != "0" && text != "1") {
					return errPresetXML
				}
			} else {
				text, err = d.scalar(token, "real")
				if err != nil {
					return err
				}
			}
			value, err := strconv.ParseFloat(text, 64)
			if err != nil || !(value >= 0 && value <= 1) {
				return errors.New("iTerm2 RGB and alpha components must be numbers from 0 to 1")
			}
			components[key] = value
			return nil
		default:
			return errPresetXML
		}
	}); err != nil {
		return "", err
	}
	red, hasRed := components["Red Component"]
	green, hasGreen := components["Green Component"]
	blue, hasBlue := components["Blue Component"]
	if !hasRed || !hasGreen || !hasBlue {
		return "", errors.New("iTerm2 colors must contain red, green, and blue components")
	}
	switch space {
	case "", "Calibrated", "sRGB":
		// Older presets can omit the color space or use calibrated RGB.
	case "P3":
		red, green, blue = p3ToSRGB(red, green, blue)
	default:
		return "", errors.New("unsupported iTerm2 color space")
	}
	return fmt.Sprintf("#%02x%02x%02x", rgbByte(red), rgbByte(green), rgbByte(blue)), nil
}

func rgbByte(value float64) uint8 { return uint8(math.Round(value * 255)) }

// Display P3 and sRGB share a transfer curve and D65 white point. The matrix
// combines the P3-to-XYZ and XYZ-to-sRGB conversions from CSS Color 4.
// https://www.w3.org/TR/css-color-4/#color-conversion-code
func p3ToSRGB(red, green, blue float64) (float64, float64, float64) {
	linear := func(value float64) float64 {
		if value <= 0.04045 {
			return value / 12.92
		}
		return math.Pow((value+0.055)/1.055, 2.4)
	}
	encoded := func(value float64) float64 {
		value = min(max(value, 0), 1)
		if value <= 0.0031308 {
			return 12.92 * value
		}
		return 1.055*math.Pow(value, 1/2.4) - 0.055
	}
	red, green, blue = linear(red), linear(green), linear(blue)
	return encoded(1.22494018*red - 0.22494018*green),
		encoded(-0.04205695*red + 1.04205695*green),
		encoded(-0.01963755*red - 0.07863605*green + 1.09827360*blue)
}
