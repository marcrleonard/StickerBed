// Package processing does the image work, all in process and in Go: PNG
// and JPEG through the standard library, WebP thumbnails and iPhone HEIC
// photos through pure-Go codecs (raster.go), SVGs through svgrender (resvg
// in WebAssembly), and background removal (background.go, cutout.go)
// through the U²-Netp model. Nothing needs installing.
package processing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"time"

	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/webp"

	"github.com/marcrleonard/stickerbed/svgrender"
)

// ErrUnreadable means the image could not be decoded. Retrying won't help.
var ErrUnreadable = errors.New("image could not be read")

// Info describes a raster image.
type Info struct {
	Width, Height int
	// Opaque is true when no pixel has any transparency.
	Opaque bool
}

// toolTimeout bounds drawing one SVG.
const toolTimeout = 60 * time.Second

// slots limits how many pieces of heavy image work (a picture decoded and
// encoded, an SVG drawn, or the background-removal model) happen at once.
// Each can need over a hundred megabytes, so without a limit a burst of
// uploads multiplies that. One at a time suits a single shared CPU.
var slots = make(chan struct{}, 1)

// SetWorkers changes how many pieces of image work may run at once. Call
// it before serving; n below 1 is treated as 1.
func SetWorkers(n int) { slots = make(chan struct{}, max(n, 1)) }

// acquire waits for a slot and returns the function that frees it.
func acquire(ctx context.Context) (release func(), err error) {
	s := slots
	select {
	case s <- struct{}{}:
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// withSlot runs one piece of raster work in a slot.
func withSlot[T any](ctx context.Context, work func() (T, error)) (T, error) {
	release, err := acquire(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	defer release()
	return work()
}

// Inspect reads a PNG or JPEG's upright size and whether it has any
// transparent pixels.
func Inspect(ctx context.Context, img []byte) (Info, error) {
	if isJPEG(img) {
		// JPEGs have no transparency, so the header says it all.
		c, err := jpeg.DecodeConfig(bytes.NewReader(img))
		if err != nil {
			return Info{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		if err := checkSize(c.Width, c.Height); err != nil {
			return Info{}, err
		}
		if exifOrientation(img) >= 5 {
			c.Width, c.Height = c.Height, c.Width
		}
		return Info{Width: c.Width, Height: c.Height, Opaque: true}, nil
	}
	return withSlot(ctx, func() (Info, error) {
		m, err := decodeUpright(img)
		if err != nil {
			return Info{}, err
		}
		return Info{Width: m.Rect.Dx(), Height: m.Rect.Dy(), Opaque: opaque(m)}, nil
	})
}

// fitted decodes a PNG or JPEG upright and shrinks it to fit within w×h.
func fitted(img []byte, w, h int) (*image.NRGBA, error) {
	m, err := decodeUpright(img)
	if err != nil {
		return nil, err
	}
	tw, th := fitWithin(m.Rect.Dx(), m.Rect.Dy(), w, h)
	return resized(m, tw, th), nil
}

// Thumbnail shrinks a PNG or JPEG to fit within size×size as a PNG,
// keeping transparency and turning it upright. Images already smaller are
// left at their size.
func Thumbnail(ctx context.Context, img []byte, size int) ([]byte, error) {
	return withSlot(ctx, func() ([]byte, error) {
		m, err := fitted(img, size, size)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		err = png.Encode(&buf, m)
		return buf.Bytes(), err
	})
}

// WebThumbnail shrinks a PNG or JPEG to fit within size×size as a WebP,
// turned upright: lossy color at quality 82 with lossless transparency.
// It is several times smaller than a PNG thumbnail, for photos and
// transparent stickers alike. Images already smaller keep their size.
func WebThumbnail(ctx context.Context, img []byte, size int) ([]byte, error) {
	return withSlot(ctx, func() ([]byte, error) {
		m, err := fitted(img, size, size)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		err = webp.Encode(&buf, m, webp.Options{Quality: 82, Method: 4})
		return buf.Bytes(), err
	})
}

// AlphaMask returns the image's alpha channel resized to exactly w×h and
// thresholded at 50%, as one byte per pixel (0 or 255), row by row.
func AlphaMask(ctx context.Context, img []byte, w, h int) ([]byte, error) {
	if isJPEG(img) {
		// No transparency: every pixel is in, once the JPEG proves readable.
		if _, err := Inspect(ctx, img); err != nil {
			return nil, err
		}
		return bytes.Repeat([]byte{255}, w*h), nil
	}
	return withSlot(ctx, func() ([]byte, error) {
		m, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		m = resized(m, w, h)
		out := make([]byte, w*h)
		for y := 0; y < h; y++ {
			row := m.Pix[y*m.Stride:]
			for x := 0; x < w; x++ {
				if row[x*4+3] >= 128 {
					out[y*w+x] = 255
				}
			}
		}
		return out, nil
	})
}

// Shrink resizes a PNG or JPEG to fit within w×h pixels, upright, keeping
// its format and transparency: a JPEG at quality 92 with its color profile,
// a PNG with fast compression. Images already that small keep their size.
func Shrink(ctx context.Context, img []byte, w, h int) ([]byte, error) {
	return withSlot(ctx, func() ([]byte, error) {
		m, err := fitted(img, w, h)
		if err != nil {
			return nil, err
		}
		if isJPEG(img) {
			return encodeJPEG(m, 92, jpegICC(img))
		}
		return encodePNG(m, m.Rect)
	})
}

// CleanJPEG rotates a JPEG upright and removes its metadata (camera details,
// GPS location, comments) so it is safe to share. It re-encodes at quality
// 95, which is visually lossless for print. The color profile is kept.
func CleanJPEG(ctx context.Context, jpg []byte) ([]byte, error) {
	if !isJPEG(jpg) {
		return nil, fmt.Errorf("%w: not a JPEG", ErrUnreadable)
	}
	return withSlot(ctx, func() ([]byte, error) {
		m, err := decodeUpright(jpg)
		if err != nil {
			return nil, err
		}
		return encodeJPEG(m, 95, jpegICC(jpg))
	})
}

// ErrTooBig means a picture has more pixels per side than allowed.
var ErrTooBig = errors.New("image is too large")

// HEICToJPEG converts a HEIC or HEIF photo (the iPhone camera's format) to
// an upright JPEG without metadata, at quality 95. Only the main picture
// in the file is used. A Display P3 photo (as iPhones take) is converted to
// sRGB; one with an ICC profile keeps it. Photos with a side over maxSide
// pixels are refused with ErrTooBig before their pixels are decoded.
func HEICToJPEG(ctx context.Context, data []byte, maxSide int) ([]byte, error) {
	c, err := heic.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if c.Width > maxSide || c.Height > maxSide {
		return nil, ErrTooBig
	}
	if err := checkSize(c.Width, c.Height); err != nil {
		return nil, err
	}
	return withSlot(ctx, func() ([]byte, error) {
		src, ci, err := heic.DecodeColor(bytes.NewReader(data), heic.Options{AutoRotate: true})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		m := flattenedOnWhite(toNRGBA(src))
		var icc []byte
		switch {
		case len(ci.ICCP) > 0:
			icc = ci.ICCP
		case ci.Primaries == primariesP3:
			p3ToSRGB(m)
		}
		return encodeJPEG(m, 95, icc)
	})
}

// Wash recolors a PNG or JPEG in one color ("#rrggbb"): black becomes
// the color, white stays white, and everything between is a tint by its
// brightness. Transparency is kept, and so is the format. The sheet
// builder previews the same thing with an SVG filter (washFilter in
// builder.js, and washMatrix in web/sheettiles.go), so all three use the
// same brightness weights (Rec. 709) on the stored sRGB values.
func Wash(ctx context.Context, img []byte, hex string) ([]byte, error) {
	var tint [3]float64
	if len(hex) != 7 || hex[0] != '#' {
		return nil, fmt.Errorf("wash: bad color %q", hex)
	}
	for i := range tint {
		var v uint8
		if _, err := fmt.Sscanf(hex[1+2*i:3+2*i], "%02x", &v); err != nil {
			return nil, fmt.Errorf("wash: bad color %q", hex)
		}
		tint[i] = float64(v) / 255
	}
	return withSlot(ctx, func() ([]byte, error) {
		m, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		for i := 0; i+3 < len(m.Pix); i += 4 {
			p := m.Pix[i : i+3 : i+3]
			luma := (0.2126*float64(p[0]) + 0.7152*float64(p[1]) + 0.0722*float64(p[2])) / 255
			for c := range p {
				p[c] = byte(math.Round(255 * (tint[c] + (1-tint[c])*luma)))
			}
		}
		if isJPEG(img) {
			return encodeJPEG(m, 92, nil)
		}
		return encodePNG(m, m.Rect)
	})
}

// ArtworkBox finds the rectangle that holds everything visible in a PNG or
// JPEG (pixels more than 10% opaque), in upright pixels, along with the
// picture's size. A picture with nothing visible gives an empty rectangle.
func ArtworkBox(ctx context.Context, img []byte) (box image.Rectangle, w, h int, err error) {
	m, err := withSlot(ctx, func() (*image.NRGBA, error) { return decodeUpright(img) })
	if err != nil {
		return image.Rectangle{}, 0, 0, err
	}
	w, h = m.Rect.Dx(), m.Rect.Dy()
	return visibleBox(m), w, h, nil
}

// visibleBox is the smallest rectangle holding every pixel more than 10%
// opaque, or an empty one.
func visibleBox(m *image.NRGBA) image.Rectangle {
	const threshold = 25 // 10% of 255, rounded down: more than this counts
	w, h := m.Rect.Dx(), m.Rect.Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		row := m.Pix[y*m.Stride:]
		for x := 0; x < w; x++ {
			if row[x*4+3] > threshold {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if maxX < 0 {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

// Crop cuts a PNG or JPEG down to box (in upright pixels) and returns a
// PNG, keeping transparency.
func Crop(ctx context.Context, img []byte, box image.Rectangle) ([]byte, error) {
	return withSlot(ctx, func() ([]byte, error) {
		m, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		box = box.Intersect(m.Rect)
		if box.Empty() {
			return nil, fmt.Errorf("%w: crop box outside the picture", ErrUnreadable)
		}
		return encodePNG(m, box)
	})
}

// RenderSheet draws a sheet SVG we generated to an exactly w×h pixel PNG
// on a transparent background, tagged as dpi dots per inch. It allows
// large files, because the sheet embeds every sticker's artwork. Never
// call it with an uploaded SVG.
func RenderSheet(ctx context.Context, svg []byte, w, h, dpi int) ([]byte, error) {
	png, err := drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.Exact(ctx, svg, w, h) })
	if err != nil {
		return nil, err
	}
	return withDPI(png, dpi)
}

// drawSVG runs one svgrender call in a slot, with a time limit; an SVG it
// can't read is ErrUnreadable.
func drawSVG(ctx context.Context, draw func(context.Context) ([]byte, error)) ([]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	out, err := draw(ctx)
	if errors.Is(err, svgrender.ErrInvalid) {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return out, err
}

// withDPI tags a PNG as dpi dots per inch by putting a pHYs chunk right
// after its header, in place of any it had. Cutter apps size an imported
// picture by it. Doing it on the bytes spares decoding and encoding the
// whole sheet again, which takes as long as drawing it.
func withDPI(png []byte, dpi int) ([]byte, error) {
	const sig = "\x89PNG\r\n\x1a\n"
	// The signature, then IHDR: length, type, 13 bytes of data, CRC.
	const headerEnd = len(sig) + 4 + 4 + 13 + 4
	if len(png) < headerEnd || string(png[:len(sig)]) != sig || string(png[12:16]) != "IHDR" {
		return nil, errors.New("not a PNG")
	}
	perMeter := uint32(math.Round(float64(dpi) / 0.0254))
	phys := make([]byte, 0, 21)
	phys = binary.BigEndian.AppendUint32(phys, 9)
	phys = append(phys, "pHYs"...)
	phys = binary.BigEndian.AppendUint32(phys, perMeter)
	phys = binary.BigEndian.AppendUint32(phys, perMeter)
	phys = append(phys, 1) // the unit is the meter
	phys = binary.BigEndian.AppendUint32(phys, crc32.ChecksumIEEE(phys[4:]))

	out := make([]byte, 0, len(png)+len(phys))
	out = append(out, png[:headerEnd]...)
	out = append(out, phys...)
	for i := headerEnd; i < len(png); {
		if i+12 > len(png) {
			return nil, errors.New("PNG chunk cut short")
		}
		end := i + 12 + int(binary.BigEndian.Uint32(png[i:]))
		if end > len(png) || end < i {
			return nil, errors.New("PNG chunk cut short")
		}
		if string(png[i+4:i+8]) != "pHYs" {
			out = append(out, png[i:end]...)
		}
		i = end
	}
	return out, nil
}

// RasterizeSVG renders an SVG to PNG so its longest side is longSide
// pixels, on a transparent background.
func RasterizeSVG(ctx context.Context, svg []byte, longSide int) ([]byte, error) {
	return drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.Fit(ctx, svg, longSide, longSide) })
}

// PrintDPI is how finely a print page is drawn into its PDF: twice the
// sheets' 300 DPI, so marks and text stay crisp.
const PrintDPI = 600

// SVGToPDF turns an SVG page into a one-page PDF at the SVG's own size
// (its width and height, in millimeters for a print page), drawn at
// PrintDPI. Pictures in it must be inlined as data: URLs; nothing else is
// read.
func SVGToPDF(ctx context.Context, svg []byte) ([]byte, error) {
	return drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.PDF(ctx, svg, PrintDPI) })
}
