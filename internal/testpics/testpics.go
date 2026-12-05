// Package testpics draws small pictures for tests, so they need no image
// tools installed.
package testpics

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
)

// Solid is a w×h picture in one color (transparent for color.NRGBA{}).
func Solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

// Gradient is a w×h picture blending from top at the top to bottom at the
// bottom.
func Gradient(w, h int, top, bottom color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	mix := func(a, b uint8, y int) uint8 { return uint8((int(a)*(h-1-y) + int(b)*y) / max(h-1, 1)) }
	for y := 0; y < h; y++ {
		c := color.NRGBA{mix(top.R, bottom.R, y), mix(top.G, bottom.G, y), mix(top.B, bottom.B, y), mix(top.A, bottom.A, y)}
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Circle fills a circle centered at cx, cy.
func Circle(img *image.NRGBA, cx, cy, r int, c color.NRGBA) *image.NRGBA {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r && image.Pt(x, y).In(img.Rect) {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

// Rect fills r.
func Rect(img *image.NRGBA, r image.Rectangle, c color.NRGBA) *image.NRGBA {
	r = r.Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Noise adds up to ±amount to each color channel, the same every run.
func Noise(img *image.NRGBA, amount int) *image.NRGBA {
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		if i%4 == 3 {
			continue
		}
		v := int(img.Pix[i]) + rnd.IntN(2*amount+1) - amount
		img.Pix[i] = uint8(min(max(v, 0), 255))
	}
	return img
}

// PNG encodes img as a PNG.
func PNG(img image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// JPEG encodes img as a JPEG at quality 90.
func JPEG(img image.Image) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// WithComment puts a comment segment into a JPEG, as cameras and editors
// add metadata.
func WithComment(jpg []byte, text string) []byte {
	n := len(text) + 2
	seg := append([]byte{0xff, 0xfe, byte(n >> 8), byte(n)}, text...)
	return append(append(append([]byte{}, jpg[:2]...), seg...), jpg[2:]...)
}

// RGBAPNG encodes img as a PNG that always has an alpha channel (color
// type 6), even when every pixel is opaque. Go's encoder leaves the alpha
// channel out then, and some code paths depend on which one a file has.
func RGBAPNG(img *image.NRGBA) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var raw bytes.Buffer
	for y := 0; y < h; y++ {
		raw.WriteByte(0) // no filter
		raw.Write(img.Pix[y*img.Stride : y*img.Stride+w*4])
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(raw.Bytes())
	zw.Close()
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
		start := len(out)
		out = append(out, kind...)
		out = append(out, data...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
	}
	ihdr := binary.BigEndian.AppendUint32(nil, uint32(w))
	ihdr = binary.BigEndian.AppendUint32(ihdr, uint32(h))
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	chunk("IHDR", ihdr)
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return out
}
