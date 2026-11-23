// Package mirror prepares bounded, in-memory device screen previews.
package mirror

import (
	"fmt"
	"image"
	"image/color"
	"strings"
)

// NewFrame returns an independent, aspect-preserving copy of the image within
// the requested pixel bounds. A small image remains at its original size.
func NewFrame(src image.Image, maxW, maxH int) *image.NRGBA {
	if src == nil {
		return nil
	}
	bounds := src.Bounds()
	w, h := fit(bounds, maxW, maxH)
	if w == 0 || h == 0 {
		return nil
	}
	frame := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		sy := bounds.Min.Y + sourcePixel(y, bounds.Dy(), h)
		for x := range w {
			sx := bounds.Min.X + sourcePixel(x, bounds.Dx(), w)
			frame.Set(x, y, src.At(sx, sy))
		}
	}
	return frame
}

// RenderANSI draws a screen image with two pixels per terminal cell. Width and
// height are in cells. The returned rows can be centered by the caller.
func RenderANSI(src image.Image, width, height int) string {
	if src == nil || width <= 0 || height <= 0 {
		return ""
	}
	const maxRenderCells = 320
	bounds := src.Bounds()
	w, h := fit(bounds, min(width, maxRenderCells), 2*min(height, maxRenderCells))
	if w == 0 || h == 0 {
		return ""
	}
	var output strings.Builder
	for y := 0; y < h; y += 2 {
		if y != 0 {
			output.WriteByte('\n')
		}
		upper := bounds.Min.Y + sourcePixel(y, bounds.Dy(), h)
		lower := bounds.Min.Y + sourcePixel(min(y+1, h-1), bounds.Dy(), h)
		var lastTop, lastBottom [3]uint8
		for x := range w {
			sx := bounds.Min.X + sourcePixel(x, bounds.Dx(), w)
			top := pixelRGB(src.At(sx, upper))
			bottom := pixelRGB(src.At(sx, lower))
			if x == 0 || top != lastTop || bottom != lastBottom {
				fmt.Fprintf(&output, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", top[0], top[1], top[2], bottom[0], bottom[1], bottom[2])
				lastTop, lastBottom = top, bottom
			}
			output.WriteRune('▀')
		}
		output.WriteString("\x1b[0m")
	}
	return output.String()
}

func fit(bounds image.Rectangle, maxW, maxH int) (int, int) {
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0
	}
	scale := min(1, float64(maxW)/float64(w), float64(maxH)/float64(h))
	return min(maxW, max(1, int(float64(w)*scale))), min(maxH, max(1, int(float64(h)*scale)))
}

func sourcePixel(position, sourceSize, targetSize int) int {
	return int((int64(position)*int64(sourceSize) + int64(sourceSize)/2) / int64(targetSize))
}

func pixelRGB(pixel color.Color) [3]uint8 {
	r, g, b, _ := pixel.RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}
