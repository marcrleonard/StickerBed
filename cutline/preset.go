package cutline

import (
	"math"
	"strconv"
)

// Preset cut shapes: a simple shape around the artwork, used in place of
// a cut line that follows it. All are centered on the artwork's canvas and
// grow with the offset.
const (
	PresetCircle    = "circle"
	PresetSquare    = "square"
	PresetRectangle = "rectangle"
)

// ValidPreset reports whether s names a preset shape.
func ValidPreset(s string) bool {
	return s == PresetCircle || s == PresetSquare || s == PresetRectangle
}

// circleSegments is how many arcs a circle is written as. Several short
// arcs, not two long ones, so code that reads only the ends of path
// commands (the export's edge check) still sees the circle's extent to
// within 1% of its radius.
const circleSegments = 24

// ArtRadius returns how far the artwork reaches from the center of its
// canvas, as a share of the canvas width. A circle of that radius around
// the center just holds the artwork. An empty mask gives 0.
func ArtRadius(m Mask) float64 {
	cx, cy := float64(m.W)/2, float64(m.H)/2
	far := 0.0
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if !m.Pix[y*m.W+x] {
				continue
			}
			// The corner of this pixel farthest from the center.
			dx := math.Max(math.Abs(float64(x)-cx), math.Abs(float64(x+1)-cx))
			dy := math.Max(math.Abs(float64(y)-cy), math.Abs(float64(y+1)-cy))
			far = math.Max(far, dx*dx+dy*dy)
		}
	}
	if m.W == 0 {
		return 0
	}
	return math.Sqrt(far) / float64(m.W)
}

// RectRadius is ArtRadius for artwork that fills its canvas: half the
// diagonal, as a share of the width. aspect is height ÷ width.
func RectRadius(aspect float64) float64 {
	return math.Sqrt(1+aspect*aspect) / 2
}

// PresetBox returns the square that holds a preset cut line around a
// w × h mm canvas, as its side lengths, centered on the canvas: the
// rectangle and square before rotation, the circle at any rotation.
// artRadius is from ArtRadius or RectRadius.
func PresetBox(shape string, w, h, artRadius, offset float64) (bw, bh float64) {
	switch shape {
	case PresetCircle:
		d := 2 * (artRadius*w + offset)
		return d, d
	case PresetSquare:
		s := math.Max(w, h) + 2*offset
		return s, s
	}
	return w + 2*offset, h + 2*offset
}

// PresetPath returns a preset cut line around a w × h mm canvas as an SVG
// path, with the canvas's top-left corner at 0, 0. Rectangles and squares
// have the same rounded corners as RoundedRect. The sheet builder draws
// the same shapes in the browser (CutShapes in app.js).
//
// The offset may be negative, which shrinks the shape inside the canvas:
// that is the inner edge of an outline wider than the cut offset. A shape
// shrunk to nothing gives an empty path.
func PresetPath(shape string, w, h, artRadius, offset float64) string {
	if shape == PresetCircle {
		r := artRadius*w + offset
		if r <= 0 {
			return ""
		}
		return circlePath(w/2, h/2, r)
	}
	bw, bh := PresetBox(shape, w, h, artRadius, offset)
	if bw <= 0 || bh <= 0 {
		return ""
	}
	r := math.Max(0, math.Min(CornerRadiusMM+offset, math.Min(bw, bh)/2))
	return roundedRectPath(w/2-bw/2, h/2-bh/2, bw, bh, r)
}

func circlePath(cx, cy, r float64) string {
	b := []byte{'M'}
	num := func(v float64) { b = strconv.AppendFloat(b, round2(v), 'f', -1, 64) }
	num(cx + r)
	b = append(b, ' ')
	num(cy)
	for i := 1; i <= circleSegments; i++ {
		a := 2 * math.Pi * float64(i) / circleSegments
		b = append(b, 'A')
		for _, v := range []float64{r, r, 0, 0, 1, cx + r*math.Cos(a), cy + r*math.Sin(a)} {
			num(v)
			b = append(b, ' ')
		}
		b = b[:len(b)-1]
	}
	return string(append(b, 'Z'))
}
