package sheets

import (
	"math"
	"sort"

	"github.com/marcrleonard/stickerbed/cutline"
)

// GapMM is the space left between neighboring stickers' cut lines, so the
// blade never cuts the same paper twice and small pieces don't tear.
const GapMM = 2.0

// Area is the space stickers are arranged in: a sheet, in mm.
type Area struct{ W, H float64 }

// Box is the footprint of one sticker in mm: the axis-aligned box that
// contains its cut line.
type Box struct{ W, H float64 }

// Footprint returns the box a w × h mm sticker needs when rotated by
// rotDeg degrees with a cut line offset mm outside it. Any cut line lies
// inside the artwork's rectangle grown by the offset, so this box always
// contains it. It wastes some space around round shapes, which is the
// price of never overlapping.
func Footprint(w, h, rotDeg, offset float64) Box {
	a := rotDeg * math.Pi / 180
	c, s := math.Abs(math.Cos(a)), math.Abs(math.Sin(a))
	return Box{W: w*c + h*s + 2*offset, H: w*s + h*c + 2*offset}
}

// ShapeFootprint is Footprint for a sticker with a preset cut shape, which
// can reach past the artwork's rectangle: a square is as wide as the
// longer side, and a circle is the same size however it is turned. An
// empty shape is the cut line that follows the artwork.
func ShapeFootprint(shape string, w, h, artRadius, rotDeg, offset float64) Box {
	switch shape {
	case cutline.PresetCircle:
		d, _ := cutline.PresetBox(shape, w, h, artRadius, offset)
		return Box{W: d, H: d}
	case cutline.PresetSquare:
		s := math.Max(w, h)
		return Footprint(s, s, rotDeg, offset)
	}
	return Footprint(w, h, rotDeg, offset)
}

// Placement is where Arrange put a box: its top-left corner in the area.
// Boxes that don't fit have Fits false and no position.
type Placement struct {
	X, Y float64
	Fits bool
}

type shelf struct {
	y, h       float64
	next, maxX float64 // next free x, and the shelf's right edge
}

// Align is how Arrange lines up each row of stickers across the sheet:
// against the left edge, centered, or against the right edge. Keep, the
// empty value, means don't arrange at all (see PlaceItems).
type Align string

const (
	Keep        Align = ""
	AlignLeft   Align = "left"
	AlignCenter Align = "center"
	AlignRight  Align = "right"
)

// ValidAlign reports whether a is one of the alignments Arrange takes.
func ValidAlign(a Align) bool { return a == AlignLeft || a == AlignCenter || a == AlignRight }

// Arrange packs boxes into the area in shelves (first fit, tallest first)
// with GapMM between them, then moves each shelf across the sheet as align
// says (Keep counts as left). The result is in the same order as boxes. It
// is deterministic: the same input always gives the same layout.
func Arrange(area Area, boxes []Box, align Align) []Placement {
	out := make([]Placement, len(boxes))
	order := make([]int, len(boxes))
	for i := range order {
		order[i] = i
	}
	// Tallest first packs shelves tightly; ties keep the user's order.
	sort.SliceStable(order, func(a, b int) bool { return boxes[order[a]].H > boxes[order[b]].H })

	var shelves []shelf
	shelfOf := make([]int, len(boxes))
	bottom := 0.0 // where the next shelf starts
	for _, i := range order {
		b := boxes[i]
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		placed := false
		for s := range shelves {
			sh := &shelves[s]
			if b.H <= sh.h && sh.next+b.W <= sh.maxX+eps {
				out[i] = Placement{X: sh.next, Y: sh.y, Fits: true}
				shelfOf[i] = s
				sh.next += b.W + GapMM
				placed = true
				break
			}
		}
		if placed {
			continue
		}
		y := bottom
		if y+b.H > area.H+eps {
			continue // doesn't fit; smaller boxes may still fit in earlier shelves
		}
		if b.W > area.W+eps {
			continue
		}
		out[i] = Placement{X: 0, Y: y, Fits: true}
		shelfOf[i] = len(shelves)
		shelves = append(shelves, shelf{y: y, h: b.H, next: b.W + GapMM, maxX: area.W})
		bottom = y + b.H + GapMM
	}
	share := map[Align]float64{AlignCenter: 0.5, AlignRight: 1}[align]
	if share == 0 {
		return out
	}
	// A shelf's stickers end GapMM before its next free spot; the room
	// left after them is shared out as align says.
	for i, p := range out {
		if p.Fits {
			sh := shelves[shelfOf[i]]
			out[i].X += (sh.maxX - (sh.next - GapMM)) * share
		}
	}
	return out
}

const eps = 1e-9
