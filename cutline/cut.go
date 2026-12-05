package cutline

import (
	"errors"
	"math"
	"strconv"
)

// Offsets users can choose, in millimeters (SPEC 5.2).
const (
	MinOffsetMM     = 0.0
	MaxOffsetMM     = 5.0
	OffsetStepMM    = 0.5
	DefaultOffsetMM = 2.0
)

// Shapes.
const (
	ShapeContour   = "contour"   // follows the artwork's edge
	ShapeRectangle = "rectangle" // follows the image border, rounded
)

// CornerRadiusMM is the corner radius of a rectangle cut at offset 0.
// Offsetting a rounded rectangle by r grows its radius by r.
const CornerRadiusMM = 3.0

// MinSpeckMM2 is the smallest piece of artwork, in square millimeters,
// that gets its own cut. Smaller specks are usually stray pixels.
const MinSpeckMM2 = 1.0

// ErrEmpty means there is no artwork left to cut around.
var ErrEmpty = errors.New("cutline: no artwork to cut around")

// Set is a design's cut lines at its default size, one per offset.
// Coordinates are millimeters with the artwork's top-left corner at 0, 0;
// cut lines with an offset extend into negative coordinates.
type Set struct {
	Shape    string  `json:"shape"`
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
	Lines    []Line  `json:"lines"`
}

type Line struct {
	OffsetMM float64    `json:"offset_mm"`
	Path     string     `json:"path"`   // SVG path data
	Bounds   [4]float64 `json:"bounds"` // x, y, width, height
}

// OffsetSteps lists every offset from MinOffsetMM to MaxOffsetMM.
func OffsetSteps() []float64 {
	var out []float64
	for o := MinOffsetMM; o <= MaxOffsetMM+1e-9; o += OffsetStepMM {
		out = append(out, o)
	}
	return out
}

// Contour traces cut lines around the artwork in m, which is drawn at
// pxPerMM pixels per millimeter, at every offset step. Holes are filled and
// specks dropped first.
func Contour(m Mask, pxPerMM float64, v Vectorizer) (Set, error) {
	m, err := prepare(m, pxPerMM)
	if err != nil {
		return Set{}, err
	}
	pad := int(math.Ceil(MaxOffsetMM*pxPerMM)) + 2
	field := DistanceField(m, pad)
	set := Set{
		Shape:    ShapeContour,
		WidthMM:  round2(float64(m.W) / pxPerMM),
		HeightMM: round2(float64(m.H) / pxPerMM),
	}
	for _, off := range OffsetSteps() {
		polys := outline(field, off*pxPerMM, pxPerMM, v)
		x, y, w, h := Bounds(polys)
		set.Lines = append(set.Lines, Line{
			OffsetMM: off,
			Path:     PathData(polys),
			Bounds:   [4]float64{round2(x), round2(y), round2(w), round2(h)},
		})
	}
	return set, nil
}

// OutlineAt traces one cut line offsetMM outside the artwork in m (drawn at
// pxPerMM), in millimeters with the mask's top-left corner at 0, 0. Unlike
// Contour, the offset can be any size, which the sheet export needs when a
// sticker is drawn larger or smaller than its default size.
func OutlineAt(m Mask, pxPerMM, offsetMM float64, v Vectorizer) ([]Polygon, error) {
	m, err := prepare(m, pxPerMM)
	if err != nil {
		return nil, err
	}
	offPx := math.Max(offsetMM, 0) * pxPerMM
	field := DistanceField(m, int(math.Ceil(offPx))+2)
	return outline(field, offPx, pxPerMM, v), nil
}

// prepare drops specks and fills holes, so only the outside edge is cut.
func prepare(m Mask, pxPerMM float64) (Mask, error) {
	m = RemoveSmall(m, int(math.Ceil(MinSpeckMM2*pxPerMM*pxPerMM)))
	m = FillHoles(m)
	if m.Area() == 0 {
		return Mask{}, ErrEmpty
	}
	return m, nil
}

// outline grows the artwork by offPx pixels and traces it, returning
// polygons in millimeters relative to the unpadded mask.
func outline(field Field, offPx, pxPerMM float64, v Vectorizer) []Polygon {
	// Growing can close a gap and enclose a new hole, so fill again.
	polys := v.Outlines(FillHoles(field.Grow(offPx)))
	pad := float64(field.Pad)
	for _, p := range polys {
		for i := range p {
			p[i] = Point{(p[i].X - pad) / pxPerMM, (p[i].Y - pad) / pxPerMM}
		}
	}
	return polys
}

// RoundedRect returns a rounded rectangle around a w × h mm image, offset
// mm outside it, as an SVG path. The corner radius is
// CornerRadiusMM plus the offset.
func RoundedRect(wMM, hMM, offsetMM float64) string {
	x, y := -offsetMM, -offsetMM
	w, h := wMM+2*offsetMM, hMM+2*offsetMM
	r := math.Min(CornerRadiusMM+offsetMM, math.Min(w, h)/2)
	return roundedRectPath(x, y, w, h, r)
}

// Rectangle returns rounded-rectangle cut lines around a w × h mm image.
func Rectangle(wMM, hMM float64) Set {
	set := Set{Shape: ShapeRectangle, WidthMM: round2(wMM), HeightMM: round2(hMM)}
	for _, off := range OffsetSteps() {
		set.Lines = append(set.Lines, Line{
			OffsetMM: off,
			Path:     RoundedRect(wMM, hMM, off),
			Bounds:   [4]float64{round2(-off), round2(-off), round2(wMM + 2*off), round2(hMM + 2*off)},
		})
	}
	return set
}

func roundedRectPath(x, y, w, h, r float64) string {
	b := []byte{}
	cmd := func(c byte, nums ...float64) {
		b = append(b, c)
		for i, n := range nums {
			if i > 0 {
				b = append(b, ' ')
			}
			b = strconv.AppendFloat(b, round2(n), 'f', -1, 64)
		}
	}
	arc := func(ex, ey float64) {
		cmd('A', r, r, 0, 0, 1, ex, ey)
	}
	cmd('M', x+r, y)
	cmd('H', x+w-r)
	arc(x+w, y+r)
	cmd('V', y+h-r)
	arc(x+w-r, y+h)
	cmd('H', x+r)
	arc(x, y+h-r)
	cmd('V', y+r)
	arc(x+r, y)
	b = append(b, 'Z')
	return string(b)
}

// PathData writes polygons as SVG path data with two decimal places.
func PathData(polys []Polygon) string {
	b := []byte{}
	for _, p := range polys {
		for i, q := range p {
			if i == 0 {
				b = append(b, 'M')
			} else {
				b = append(b, 'L')
			}
			b = strconv.AppendFloat(b, round2(q.X), 'f', -1, 64)
			b = append(b, ' ')
			b = strconv.AppendFloat(b, round2(q.Y), 'f', -1, 64)
		}
		b = append(b, 'Z')
	}
	return string(b)
}

func round2(v float64) float64 {
	r := math.Round(v*100) / 100
	if r == 0 {
		return 0 // avoid "-0"
	}
	return r
}
