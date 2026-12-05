package processing

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"

	xdraw "golang.org/x/image/draw"
)

// Raster work is plain Go: the standard library's PNG and JPEG codecs,
// golang.org/x/image's resampling, and pure-Go WebP and HEIC codecs. Pixels
// are held 4 bytes each (a 12-megapixel photo is 48 MB), so nothing needs
// installing and the results are the same on every machine.

// Limits on a picture's size, checked from its header before any pixels are
// decoded, so a small file that claims to be huge can't exhaust memory.
const (
	maxSide   = 16384
	maxPixels = 100_000_000
)

// isJPEG and isPNG recognize the two raster formats uploads may be.
func isJPEG(data []byte) bool { return bytes.HasPrefix(data, []byte("\xff\xd8\xff")) }
func isPNG(data []byte) bool  { return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) }

// checkSize refuses a picture too large to decode.
func checkSize(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: no pixels", ErrUnreadable)
	}
	if w > maxSide || h > maxSide || w*h > maxPixels {
		return fmt.Errorf("%w: %d × %d pixels is too large", ErrUnreadable, w, h)
	}
	return nil
}

// decodeUpright decodes a PNG or JPEG (and nothing else, whatever the bytes
// look like) and turns it the way its EXIF orientation says it should be
// seen, as straight (not premultiplied) RGBA.
func decodeUpright(data []byte) (*image.NRGBA, error) {
	var (
		src image.Image
		err error
	)
	switch {
	case isJPEG(data):
		var c image.Config
		if c, err = jpeg.DecodeConfig(bytes.NewReader(data)); err == nil {
			if err = checkSize(c.Width, c.Height); err != nil {
				return nil, err
			}
			src, err = jpeg.Decode(bytes.NewReader(data))
		}
	case isPNG(data):
		var c image.Config
		if c, err = png.DecodeConfig(bytes.NewReader(data)); err == nil {
			if err = checkSize(c.Width, c.Height); err != nil {
				return nil, err
			}
			src, err = png.Decode(bytes.NewReader(data))
		}
	default:
		return nil, fmt.Errorf("%w: not a PNG or JPEG", ErrUnreadable)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return turned(toNRGBA(src), exifOrientation(data)), nil
}

// toNRGBA copies any decoded picture into straight RGBA at the origin.
func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	if n, ok := src.(*image.NRGBA); ok && b.Min == (image.Point{}) {
		return n
	}
	r := image.Rect(0, 0, b.Dx(), b.Dy())
	switch src.(type) {
	case *image.YCbCr, *image.Gray, *image.CMYK:
		// Opaque, so premultiplied and straight RGBA are the same bytes,
		// and draw has a fast path into RGBA.
		rgba := image.NewRGBA(r)
		draw.Draw(rgba, r, src, b.Min, draw.Src)
		return &image.NRGBA{Pix: rgba.Pix, Stride: rgba.Stride, Rect: r}
	}
	dst := image.NewNRGBA(r)
	draw.Draw(dst, r, src, b.Min, draw.Src)
	return dst
}

// opaque reports whether every pixel is fully opaque.
func opaque(img *image.NRGBA) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for i := 3; i < len(row); i += 4 {
			if row[i] != 255 {
				return false
			}
		}
	}
	return true
}

// fitWithin is the size w×h shrinks to so it fits inside maxW×maxH, keeping
// its shape. Pictures already inside keep their size; it never enlarges.
func fitWithin(w, h, maxW, maxH int) (int, int) {
	if w <= maxW && h <= maxH {
		return w, h
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	return max(int(math.Round(float64(w)*scale)), 1), max(int(math.Round(float64(h)*scale)), 1)
}

// resized resamples img to exactly w×h with a Catmull-Rom filter, in
// premultiplied color so transparent pixels don't bleed their hidden color
// into the edges. A reduction of 2× or more is first box-averaged by the
// whole part of the factor, leaving the filter less than 2× to do: an
// area average is the ideal filter for whole-number reductions, and it is
// several times quicker than the filter on the full picture.
func resized(img *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	if sw == w && sh == h {
		return img
	}
	var src image.Image = img
	if k := min(sw/w, sh/h); k >= 2 {
		src = boxShrunk(img, k)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Rect, src, src.Bounds(), xdraw.Src, nil)
	return unpremultiplied(dst)
}

// boxShrunk averages each k×k block of img into one premultiplied pixel.
// Edge blocks that are cut short are averaged over what they have.
func boxShrunk(img *image.NRGBA, k int) *image.RGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	w, h := (sw+k-1)/k, (sh+k-1)/k
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	sums := make([]uint64, w*4)
	counts := make([]uint64, w)
	for by := 0; by < h; by++ {
		clear(sums)
		clear(counts)
		for y := by * k; y < min((by+1)*k, sh); y++ {
			row := img.Pix[y*img.Stride:]
			for x := 0; x < sw; x++ {
				p := row[x*4 : x*4+4]
				a := uint64(p[3])
				i := x / k
				sums[i*4] += uint64(p[0]) * a
				sums[i*4+1] += uint64(p[1]) * a
				sums[i*4+2] += uint64(p[2]) * a
				sums[i*4+3] += a
				counts[i]++
			}
		}
		out := dst.Pix[by*dst.Stride:]
		for i := 0; i < w; i++ {
			n := counts[i]
			// Color sums are scaled by alpha (0-255); divide that out too.
			out[i*4] = byte((sums[i*4] + n*127) / (n * 255))
			out[i*4+1] = byte((sums[i*4+1] + n*127) / (n * 255))
			out[i*4+2] = byte((sums[i*4+2] + n*127) / (n * 255))
			out[i*4+3] = byte((sums[i*4+3] + n/2) / n)
		}
	}
	return dst
}

// unpremultiplied converts premultiplied RGBA to straight RGBA, in place.
func unpremultiplied(img *image.RGBA) *image.NRGBA {
	p := img.Pix
	for i := 0; i+3 < len(p); i += 4 {
		a := uint32(p[i+3])
		switch a {
		case 255:
		case 0:
			p[i], p[i+1], p[i+2] = 0, 0, 0
		default:
			p[i] = byte(min((uint32(p[i])*255+a/2)/a, 255))
			p[i+1] = byte(min((uint32(p[i+1])*255+a/2)/a, 255))
			p[i+2] = byte(min((uint32(p[i+2])*255+a/2)/a, 255))
		}
	}
	return &image.NRGBA{Pix: p, Stride: img.Stride, Rect: img.Rect}
}

// encodeJPEG writes an opaque picture as a JPEG at quality q, with no
// metadata, and with icc (an ICC profile, or nil) embedded.
func encodeJPEG(img *image.NRGBA, q int, icc []byte) ([]byte, error) {
	var buf bytes.Buffer
	// The NRGBA is opaque, so as RGBA it's the same bytes; the encoder has a
	// fast path for RGBA.
	rgba := &image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}
	if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: q}); err != nil {
		return nil, err
	}
	return withICC(buf.Bytes(), icc), nil
}

// flattenedOnWhite makes a picture opaque by laying it on white, as a JPEG
// needs. Opaque pictures are returned as they are.
func flattenedOnWhite(img *image.NRGBA) *image.NRGBA {
	if opaque(img) {
		return img
	}
	out := image.NewNRGBA(img.Rect)
	for i := 0; i+3 < len(img.Pix); i += 4 {
		a := uint32(img.Pix[i+3])
		for c := 0; c < 3; c++ {
			out.Pix[i+c] = byte((uint32(img.Pix[i+c])*a + 255*(255-a) + 127) / 255)
		}
		out.Pix[i+3] = 255
	}
	return out
}

// iccMarker is the APP2 segment name an ICC profile is stored under in a
// JPEG.
const iccMarker = "ICC_PROFILE\x00"

// jpegICC reads the ICC profile from a JPEG's APP2 segments, or nil.
func jpegICC(data []byte) []byte {
	type part struct {
		seq  byte
		data []byte
	}
	var parts []part
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xff {
			break
		}
		marker := data[i+1]
		if marker == 0xda || marker == 0xd9 { // the picture data, or the end
			break
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		end := i + 2 + n
		if n < 2 || end > len(data) {
			break
		}
		seg := data[i+4 : end]
		if marker == 0xe2 && len(seg) > len(iccMarker)+2 && string(seg[:len(iccMarker)]) == iccMarker {
			parts = append(parts, part{seg[len(iccMarker)], seg[len(iccMarker)+2:]})
		}
		i = end
	}
	var icc []byte
	for seq := byte(1); int(seq) <= len(parts); seq++ {
		found := false
		for _, p := range parts {
			if p.seq == seq {
				icc = append(icc, p.data...)
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return icc
}

// withICC puts icc into a JPEG as APP2 segments right after its start
// marker. A nil profile leaves the JPEG as it is.
func withICC(jpg, icc []byte) []byte {
	if len(icc) == 0 || len(jpg) < 2 {
		return jpg
	}
	const room = 65533 - len(iccMarker) - 2
	count := (len(icc) + room - 1) / room
	if count > 255 {
		return jpg
	}
	out := make([]byte, 0, len(jpg)+len(icc)+count*18)
	out = append(out, jpg[:2]...)
	for i := 0; i < count; i++ {
		chunk := icc[i*room : min((i+1)*room, len(icc))]
		out = append(out, 0xff, 0xe2)
		out = binary.BigEndian.AppendUint16(out, uint16(2+len(iccMarker)+2+len(chunk)))
		out = append(out, iccMarker...)
		out = append(out, byte(i+1), byte(count))
		out = append(out, chunk...)
	}
	return append(out, jpg[2:]...)
}
