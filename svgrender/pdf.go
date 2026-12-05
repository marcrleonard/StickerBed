package svgrender

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"math"
	"strconv"
)

// PDF draws an SVG page at dpi dots per inch and wraps it in a one-page
// PDF exactly the SVG's size (its width and height, in millimeters for a
// print page), the picture filling the page on white. Printed at 100%,
// everything lands where the SVG put it, which is what registration marks
// need. The page is a picture, not vectors: resvg draws pixels only.
func PDF(ctx context.Context, svg []byte, dpi int) ([]byte, error) {
	in, err := newInstance(ctx)
	if err != nil {
		return nil, err
	}
	defer in.close(ctx)
	size, err := in.render(ctx, svg, 0, 0, false)
	if err != nil {
		return nil, err
	}
	// CSS pixels are 96 per inch; PDF points are 72.
	wIn, hIn := size.Width/96, size.Height/96
	pw, ph := int(math.Round(wIn*float64(dpi))), int(math.Round(hIn*float64(dpi)))
	if pw <= 0 || ph <= 0 {
		return nil, fmt.Errorf("%w: it has no size", ErrInvalid)
	}
	r, err := in.render(ctx, svg, pw, ph, true)
	if err != nil {
		return nil, err
	}
	pixels, err := onWhite(r.Pixels)
	if err != nil {
		return nil, err
	}
	return onePagePDF(wIn*72, hIn*72, pw, ph, pixels), nil
}

// onWhite flattens a picture onto white paper and returns its pixels as
// RGB, zlib-compressed for the PDF. The pixels are premultiplied, so
// white behind them is adding what the alpha leaves uncovered.
func onWhite(img *image.RGBA) ([]byte, error) {
	var out bytes.Buffer
	zw, err := zlib.NewWriterLevel(&out, zlib.BestSpeed)
	if err != nil {
		return nil, err
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	row := make([]byte, 3*w)
	for y := 0; y < h; y++ {
		src := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			gap := 255 - src[4*x+3]
			row[3*x] = src[4*x] + gap
			row[3*x+1] = src[4*x+1] + gap
			row[3*x+2] = src[4*x+2] + gap
		}
		if _, err := zw.Write(row); err != nil {
			return nil, err
		}
	}
	err = zw.Close()
	return out.Bytes(), err
}

// onePagePDF writes a PDF of one wPt × hPt page holding one RGB picture
// (pw × ph pixels, zlib-compressed) stretched over it.
func onePagePDF(wPt, hPt float64, pw, ph int, pixels []byte) []byte {
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	var b bytes.Buffer
	var offsets []int
	obj := func(body string, stream []byte) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s", len(offsets), body)
		if stream != nil {
			b.WriteString("\nstream\n")
			b.Write(stream)
			b.WriteString("\nendstream")
		}
		b.WriteString("\nendobj\n")
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>", nil)
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>", nil)
	obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /XObject << /Im0 5 0 R >> >> /Contents 4 0 R >>",
		num(wPt), num(hPt)), nil)
	content := []byte(fmt.Sprintf("q %s 0 0 %s 0 0 cm /Im0 Do Q", num(wPt), num(hPt)))
	obj(fmt.Sprintf("<< /Length %d >>", len(content)), content)
	obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>",
		pw, ph, len(pixels)), pixels)
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}
