package processing

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // registers JPEG with image.Decode
	"image/png"
	"math"
)

// The cut-out is made in Go, not ImageMagick. ImageMagick here holds 16
// bytes per pixel, and applying a mask needs the picture, the mask and the
// result at once: about 600 MB for a 12-megapixel phone photo. Go's image
// types hold 4 bytes per pixel, which brings that under 200 MB.

// decodeUpright decodes a PNG or JPEG and turns it the way its EXIF
// orientation says it should be seen, as straight (not premultiplied)
// RGBA.
func decodeUpright(data []byte) (*image.NRGBA, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	b := src.Bounds()
	flat, ok := src.(*image.NRGBA)
	if !ok || b.Min != (image.Point{}) {
		flat = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(flat, flat.Bounds(), src, b.Min, draw.Src)
	}
	return turned(flat, exifOrientation(data)), nil
}

// exifOrientation reads the orientation (1 to 8) a camera stored in a
// JPEG, or 1 if there is none. Phones save photos sideways and rely on it.
func exifOrientation(jpeg []byte) int {
	if len(jpeg) < 4 || jpeg[0] != 0xff || jpeg[1] != 0xd8 {
		return 1
	}
	for i := 2; i+4 <= len(jpeg) && jpeg[i] == 0xff; {
		marker, size := jpeg[i+1], int(binary.BigEndian.Uint16(jpeg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpeg) { // start of the picture data
			break
		}
		seg := jpeg[i+4 : i+2+size]
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 1
}

// tiffOrientation finds the orientation tag in the first directory of an
// EXIF block.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	dir := int(order.Uint32(t[4:]))
	if dir < 0 || dir+2 > len(t) {
		return 1
	}
	n := int(order.Uint16(t[dir:]))
	for k := 0; k < n; k++ {
		e := dir + 2 + 12*k
		if e+12 > len(t) {
			break
		}
		if order.Uint16(t[e:]) == 0x0112 {
			if o := int(order.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			break
		}
	}
	return 1
}

// turned returns the picture as EXIF orientation o says it should be seen:
// mirrored, upside down or on its side. Orientation 1 is returned as is.
func turned(src *image.NRGBA, o int) *image.NRGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			copy(dst.Pix[y*dst.Stride+x*4:][:4], src.Pix[sy*src.Stride+sx*4:][:4])
		}
	}
	return dst
}

// shrunk averages the picture down to size × size RGB bytes for the model,
// stretching it to the square as the model expects. Transparent pixels
// count as white.
func shrunk(img *image.NRGBA, size int) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := make([]byte, size*size*3)
	for cy := 0; cy < size; cy++ {
		y0, y1 := cy*h/size, max((cy+1)*h/size, cy*h/size+1)
		for cx := 0; cx < size; cx++ {
			x0, x1 := cx*w/size, max((cx+1)*w/size, cx*w/size+1)
			var r, g, b, n uint64
			for y := y0; y < y1 && y < h; y++ {
				row := img.Pix[y*img.Stride:]
				for x := x0; x < x1 && x < w; x++ {
					p := row[x*4 : x*4+4]
					a := uint64(p[3])
					r += uint64(p[0])*a + 255*(255-a)
					g += uint64(p[1])*a + 255*(255-a)
					b += uint64(p[2])*a + 255*(255-a)
					n += 255
				}
			}
			if n == 0 {
				continue
			}
			o := (cy*size + cx) * 3
			out[o], out[o+1], out[o+2] = byte(r/n), byte(g/n), byte(b/n)
		}
	}
	return out
}

// Levels for the scaled-up mask: values below maskLow become transparent
// and above maskHigh solid, which firms up the soft edge scaling leaves.
const maskLow, maskHigh = 0.15, 0.85

// applyMask makes the picture transparent where the mw × mh mask says
// background. The mask is scaled up smoothly (bilinear) and multiplied
// into whatever transparency the picture already had, and pixels it
// makes fully transparent lose their color. With firm, the
// maskLow/maskHigh levels are applied after scaling.
func applyMask(img *image.NRGBA, mask []byte, mw, mh int, firm bool) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	// Where each column and row falls in the mask, worked out once.
	type tap struct {
		i0, i1 int
		f      float64
	}
	taps := func(n, size int) []tap {
		t := make([]tap, n)
		for i := range t {
			p := (float64(i)+0.5)*float64(size)/float64(n) - 0.5
			p = math.Max(0, math.Min(p, float64(size-1)))
			i0 := int(p)
			t[i] = tap{i0, min(i0+1, size-1), p - float64(i0)}
		}
		return t
	}
	xs, ys := taps(w, mw), taps(h, mh)
	for y := 0; y < h; y++ {
		ty := ys[y]
		top, bottom := mask[ty.i0*mw:], mask[ty.i1*mw:]
		row := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			tx := xs[x]
			a := (float64(top[tx.i0])*(1-tx.f)+float64(top[tx.i1])*tx.f)*(1-ty.f) +
				(float64(bottom[tx.i0])*(1-tx.f)+float64(bottom[tx.i1])*tx.f)*ty.f
			a /= 255
			if firm {
				a = (a - maskLow) / (maskHigh - maskLow)
			}
			a = math.Max(0, math.Min(a, 1))
			px := row[x*4 : x*4+4]
			px[3] = byte(float64(px[3])*a + 0.5)
			// A fully transparent pixel keeps no color: PNG would store
			// it, and the removed background could be recovered from
			// the file anyone can download.
			if px[3] == 0 {
				px[0], px[1], px[2] = 0, 0, 0
			}
		}
	}
}

// encodePNG writes the picture, or the part of it inside box, as a PNG.
// It favors speed over size: these are large and are read back only by
// our own jobs and downloads.
func encodePNG(img *image.NRGBA, box image.Rectangle) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img.SubImage(box)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
