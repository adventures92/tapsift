package mirror

import (
	"image"
	"image/color"
	"image/draw"
)

// DemoImage builds a synthetic phone screen without device data or assets.
func DemoImage() *image.NRGBA {
	frame := image.NewNRGBA(image.Rect(0, 0, 160, 320))
	fill := func(rect image.Rectangle, value color.NRGBA) {
		draw.Draw(frame, rect, image.NewUniform(value), image.Point{}, draw.Src)
	}
	fill(frame.Bounds(), color.NRGBA{R: 15, G: 20, B: 39, A: 255})
	fill(image.Rect(15, 18, 40, 23), color.NRGBA{R: 214, G: 224, B: 244, A: 255})
	fill(image.Rect(129, 18, 146, 23), color.NRGBA{R: 130, G: 217, B: 189, A: 255})
	fill(image.Rect(17, 40, 98, 50), color.NRGBA{R: 232, G: 236, B: 255, A: 255})
	for y := 66; y < 169; y++ {
		fill(image.Rect(15, y, 145, y+1), color.NRGBA{R: uint8(23 + y/3), G: uint8(113 + y/4), B: uint8(155 + y/6), A: 255})
	}
	fill(image.Rect(27, 81, 76, 88), color.NRGBA{R: 227, G: 244, B: 249, A: 255})
	fill(image.Rect(27, 94, 49, 100), color.NRGBA{R: 175, G: 218, B: 231, A: 255})
	for i, height := range []int{15, 21, 17, 30, 24, 34, 39, 36} {
		x := 27 + 13*i
		fill(image.Rect(x, 151-height, x+8, 151), color.NRGBA{R: 144, G: 231, B: 204, A: 255})
	}
	for i, icon := range []color.NRGBA{
		{R: 127, G: 104, B: 210, A: 255},
		{R: 207, G: 108, B: 142, A: 255},
		{R: 33, G: 158, B: 151, A: 255},
	} {
		y := 182 + i*37
		fill(image.Rect(15, y, 145, y+30), color.NRGBA{R: 31, G: 39, B: 65, A: 255})
		fill(image.Rect(23, y+6, 43, y+24), icon)
		fill(image.Rect(51, y+8, 103, y+13), color.NRGBA{R: 209, G: 221, B: 242, A: 255})
		fill(image.Rect(51, y+18, 84, y+22), color.NRGBA{R: 110, G: 129, B: 160, A: 255})
	}
	fill(image.Rect(58, 303, 102, 306), color.NRGBA{R: 147, G: 159, B: 191, A: 255})
	return frame
}
