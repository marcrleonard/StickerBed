package sheets

import (
	"math"
	"sort"
)

// DesignSize is what laying out needs to know about a design on a sheet.
type DesignSize struct {
	Aspect float64 // height ÷ width
	// ArtRadius is how far the artwork reaches from the center of its
	// canvas, as a share of its width (designs.Design.Radius). It sizes
	// circle cuts.
	ArtRadius float64
}

// ItemPlacement is where one item is, in mm within the usable area.
type ItemPlacement struct {
	// CX and CY are the center of the sticker's artwork (and of its
	// footprint). W and H are the artwork size before rotation.
	CX float64 `json:"cx"`
	CY float64 `json:"cy"`
	W  float64 `json:"w"`
	H  float64 `json:"h"`
	// Placed is false only for an item bigger than the whole print area.
	// Items that find no free spot are put in the center, overlapping.
	Placed bool `json:"placed"`
	// Missing is true for a design that was deleted or that the sheet's
	// owner can no longer see. It is left off the sheet.
	Missing bool `json:"missing,omitempty"`
	// Footprint is the box the sticker's cut line fits in, around CX, CY.
	Footprint Box `json:"-"`
}

// Rect is where a placed sticker's cut line lies, as an upright box.
func (p ItemPlacement) Rect() Rect { return centered(p.CX, p.CY, p.Footprint) }

// PlaceItems positions a sheet's items. offsetMM is the sheet's cut line
// offset, used by items that don't set their own. Items keep the position the user gave
// them (by dragging, or an earlier layout). Items without one, such as a
// design just added, go in the first free spot. A sheet where no item has
// a position yet (made before drag-to-arrange existed) is packed with
// Arrange from the left, and every sheet is packed when arrange isn't
// Keep, its rows lined up as it says.
//
// Callers store the returned positions with ApplyPositions, so a layout
// only changes when the user changes it.
func PlaceItems(area Area, offsetMM float64, items []Item, designs map[int64]DesignSize, arrange Align) []ItemPlacement {
	out := make([]ItemPlacement, len(items))
	boxes := make([]Box, len(items))
	anyPositioned := false
	for i, it := range items {
		aspect, radius := it.Aspect, 0.0
		if it.Type == ItemDesign {
			d, ok := designs[it.DesignID]
			if !ok {
				out[i].Missing = true
				continue
			}
			aspect, radius = d.Aspect, d.ArtRadius
		}
		w, h := it.WidthMM, it.WidthMM*aspect
		out[i].W, out[i].H = w, h
		boxes[i] = ShapeFootprint(it.CutShape, w, h, radius, it.RotationDeg, it.OffsetFor(offsetMM))
		out[i].Footprint = boxes[i]
		if it.XMM != nil && it.YMM != nil {
			anyPositioned = true
		}
	}

	if arrange != Keep || !anyPositioned {
		for i, p := range Arrange(area, boxes, arrange) {
			if p.Fits {
				out[i].Placed = true
				out[i].CX, out[i].CY = p.X+boxes[i].W/2, p.Y+boxes[i].H/2
			}
		}
		dropInCenter(area, out, boxes)
		return out
	}

	var placed []Rect
	for i, it := range items {
		if out[i].Missing || it.XMM == nil || it.YMM == nil {
			continue
		}
		out[i].Placed = true
		out[i].CX, out[i].CY = *it.XMM, *it.YMM
		placed = append(placed, centered(out[i].CX, out[i].CY, boxes[i]))
	}
	for i, it := range items {
		if out[i].Missing || out[i].Placed || (it.XMM != nil && it.YMM != nil) {
			continue
		}
		if x, y, ok := Place(area, placed, boxes[i]); ok {
			out[i].Placed = true
			out[i].CX, out[i].CY = x+boxes[i].W/2, y+boxes[i].H/2
			placed = append(placed, Rect{x, y, boxes[i].W, boxes[i].H})
		}
	}
	dropInCenter(area, out, boxes)
	return out
}

// dropInCenter puts stickers that found no free spot in the middle of the
// sheet, on top of others, so they're visible and the builder flags them
// as overlapping. Leaving them off the sheet hid them, and they would pop
// onto it later whenever any setting changed. Only a sticker bigger than
// the whole print area stays off.
//
// Several are fanned out 4 mm apart, like cascading windows, so a pile
// shows how many there are.
func dropInCenter(area Area, out []ItemPlacement, boxes []Box) {
	const step = 4.0
	n := 0
	for i := range out {
		b := boxes[i]
		if out[i].Missing || out[i].Placed || b.W <= 0 || b.W > area.W+eps || b.H > area.H+eps {
			continue
		}
		shift := float64(n%10) * step
		n++
		out[i].Placed = true
		out[i].CX = clamp(area.W/2+shift, b.W/2, area.W-b.W/2)
		out[i].CY = clamp(area.H/2+shift, b.H/2, area.H-b.H/2)
	}
}

func clamp(v, lo, hi float64) float64 { return max(lo, min(v, hi)) }

// ApplyPositions stores each placed item's position on the item.
func ApplyPositions(items []Item, placements []ItemPlacement) {
	for i := range items {
		if i < len(placements) && placements[i].Placed {
			x, y := round1(placements[i].CX), round1(placements[i].CY)
			items[i].XMM, items[i].YMM = &x, &y
		}
	}
}

// Rect is a box at a position: top-left corner and size, in mm.
type Rect struct{ X, Y, W, H float64 }

func centered(cx, cy float64, b Box) Rect { return Rect{cx - b.W/2, cy - b.H/2, b.W, b.H} }

// Place finds the first free spot for a box among boxes already on the
// sheet, at least GapMM from each of them, inside the area. It tries the area's top-left corner and the spots
// just right of and just below every placed box, top to bottom then left
// to right, the "bottom-left" rule packers use.
func Place(area Area, placed []Rect, b Box) (x, y float64, ok bool) {
	xs := []float64{0}
	ys := []float64{0}
	for _, r := range placed {
		xs = append(xs, r.X+r.W+GapMM)
		ys = append(ys, r.Y+r.H+GapMM)
	}
	sort.Float64s(xs)
	sort.Float64s(ys)
	for _, cy := range ys {
		for _, cx := range xs {
			if fitsAt(area, placed, Rect{cx, cy, b.W, b.H}) {
				return cx, cy, true
			}
		}
	}
	return 0, 0, false
}

func fitsAt(area Area, placed []Rect, r Rect) bool {
	if r.X < -eps || r.Y < -eps || r.X+r.W > area.W+eps || r.Y+r.H > area.H+eps {
		return false
	}
	for _, p := range placed {
		if overlap(r, p, GapMM) {
			return false
		}
	}
	return true
}

// overlap reports whether two rectangles are closer than gap.
func overlap(a, b Rect, gap float64) bool {
	return a.X < b.X+b.W+gap-eps && b.X < a.X+a.W+gap-eps &&
		a.Y < b.Y+b.H+gap-eps && b.Y < a.Y+a.H+gap-eps
}

// FillScale finds the one factor to multiply every sticker's width by so
// that Arrange packs them all onto the sheet, as large as possible: it
// shrinks a sheet that's too full and grows a sparse one. Widths stay
// within MinItemMM and MaxItemMM, and cut line offsets don't change.
// Items whose design is missing don't count. It returns 1 when there is
// nothing to scale, and the smallest factor tried when even that doesn't
// fit everything.
//
// Bigger doesn't always fit worse: rows packed full at one size can leave
// a ragged last row that a slightly bigger size, with one fewer sticker a
// row, avoids (twelve stickers in rows of 5, 5 and 2 against 4, 4 and 4).
// So it walks down from the largest size any one sticker could be, a
// percent at a time, and takes the first that fits, then narrows the step
// it came from.
func FillScale(area Area, offsetMM float64, items []Item, designs map[int64]DesignSize) float64 {
	boxesAt := func(s float64) []Box {
		var boxes []Box
		for _, it := range items {
			aspect, radius := it.Aspect, 0.0
			if it.Type == ItemDesign {
				d, ok := designs[it.DesignID]
				if !ok {
					continue
				}
				aspect, radius = d.Aspect, d.ArtRadius
			}
			w := ScaledWidth(it.WidthMM, s)
			boxes = append(boxes, ShapeFootprint(it.CutShape, w, w*aspect, radius, it.RotationDeg, it.OffsetFor(offsetMM)))
		}
		return boxes
	}
	fits := func(s float64) bool {
		for _, p := range Arrange(area, boxesAt(s), AlignLeft) {
			if !p.Fits {
				return false
			}
		}
		return true
	}
	// each reports whether every sticker fits the sheet on its own; unlike
	// fits, it only ever gets worse as s grows.
	each := func(s float64) bool {
		for _, b := range boxesAt(s) {
			if b.W > area.W+eps || b.H > area.H+eps {
				return false
			}
		}
		return true
	}
	if len(boxesAt(1)) == 0 {
		return 1
	}
	const lo0, hi0, step = 0.02, 50.0, 0.99
	if !fits(lo0) {
		return lo0
	}
	// The largest any one sticker can be.
	lo, hi := lo0, hi0
	if each(hi) {
		lo = hi
	} else {
		for range 40 {
			mid := (lo + hi) / 2
			if each(mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
	}
	top := lo
	for s := top; s > lo0; s *= step {
		if !fits(s) {
			continue
		}
		// Somewhere between s and the step above may fit too.
		lo, hi := s, math.Min(top, s/step)
		for range 20 {
			mid := (lo + hi) / 2
			if fits(mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
		return lo
	}
	return lo0
}

// ScaledWidth is a sticker's width times s, rounded down to 0.1 mm (so a
// scale that fits still fits once rounded) and kept within the limits.
func ScaledWidth(widthMM, s float64) float64 {
	w := math.Floor(widthMM*s*10) / 10
	return math.Max(MinItemMM, math.Min(MaxItemMM, w))
}
