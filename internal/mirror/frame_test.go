package mirror

import (
	"bytes"
	"image"
	"image/color"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNewFramePreservesAspectRatioAndCopiesPixels(t *testing.T) {
	src := image.NewNRGBA(image.Rect(7, 11, 247, 491))
	red := color.NRGBA{R: 230, A: 255}
	src.SetNRGBA(8, 12, red)
	frame := NewFrame(src, 160, 240)
	if frame == nil || frame.Bounds() != image.Rect(0, 0, 120, 240) || frame.NRGBAAt(0, 0) != red {
		t.Fatal("normalized preview has wrong dimensions or failed to sample a nonzero input origin")
	}
	src.SetNRGBA(8, 12, color.NRGBA{})
	if frame.NRGBAAt(0, 0) != red {
		t.Fatal("normalized frame retained the source backing store")
	}
	if frame := NewFrame(image.NewNRGBA(image.Rect(0, 0, 3, 4)), 8, 8); frame.Bounds().Size() != (image.Point{X: 3, Y: 4}) {
		t.Fatalf("small image was upscaled: %v", frame.Bounds())
	}
	if NewFrame(nil, 20, 20) != nil || NewFrame(src, 0, 2) != nil {
		t.Fatal("invalid frame inputs produced an image")
	}
}

func TestRenderANSIEncodedHalvesAndAspectFit(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	src.SetNRGBA(0, 1, color.NRGBA{B: 255, A: 255})
	if out := RenderANSI(src, 5, 5); out != "\x1b[38;2;255;0;0;48;2;0;0;255m▀\x1b[0m" {
		t.Fatalf("incorrect ANSI cell: %q", out)
	}
	ansi := regexp.MustCompile("\x1b\\[[0-9;]+m")
	portrait := image.NewNRGBA(image.Rect(0, 0, 160, 320))
	painted := RenderANSI(portrait, 50, 12)
	rows := strings.Split(ansi.ReplaceAllString(painted, ""), "\n")
	if len(rows) != 12 {
		t.Fatalf("aspect-fitted preview has %d rows", len(rows))
	}
	for _, row := range rows {
		if utf8.RuneCountInString(row) != 12 {
			t.Fatalf("aspect-fitted preview has wrong column count: %q", row)
		}
	}
	if RenderANSI(src, 0, 5) != "" || RenderANSI(nil, 4, 4) != "" {
		t.Fatal("invalid rendering inputs produced terminal data")
	}
}

func TestDemoImageIsDeterministicAndSynthetic(t *testing.T) {
	a, b := DemoImage(), DemoImage()
	if a.Bounds() != image.Rect(0, 0, 160, 320) || !bytes.Equal(a.Pix, b.Pix) {
		t.Fatal("demo image changed across captures")
	}
	if a.NRGBAAt(0, 0) == a.NRGBAAt(25, 190) {
		t.Fatal("demo image contains no screen illustration")
	}
	a.Pix[0] = 0
	if bytes.Equal(a.Pix, b.Pix) {
		t.Fatal("demo images share mutable storage")
	}
}
