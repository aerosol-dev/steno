package tray

import (
	"bytes"
	_ "embed"
	"image/color"
	"image/png"
)

//go:embed icon.png
var iconPNG []byte

// pixmap is the SNI IconPixmap element: width, height, ARGB32 network-order
// pixels.
type pixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

func loadPixmaps() []pixmap {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	data := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			o := (y*w + x) * 4
			data[o] = c.A
			data[o+1] = c.R
			data[o+2] = c.G
			data[o+3] = c.B
		}
	}
	return []pixmap{{Width: int32(w), Height: int32(h), Data: data}}
}
