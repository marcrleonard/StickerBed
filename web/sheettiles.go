package web

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/sheets"
)

// SheetTile is a sheet with a small drawing of what's on it.
type SheetTile struct {
	Sheet    sheets.Sheet
	Stickers int
	W, H     float64 // the print area, in mm
	Items    []TileItem
	Filters  []TileFilter
}

// TileItem is one sticker in a sheet's drawing: a design's thumbnail, or a
// text sticker's pill in its color, with whatever sits behind it.
type TileItem struct {
	X, Y, W, H float64
	Rotate     string  // SVG transform turning it about its center
	Deg        float64 // the same turn, clockwise in degrees
	DesignID   int64   // 0 for text
	Href       string  // the thumbnail; empty for text
	Fill       string  // the pill's color, for text
	RX         float64
	// Text, Ink and Font are a text sticker's words, their color and font
	// key, for its link preview picture (cards.go). The tile leaves them
	// out.
	Text, Ink, Font string
	// Backing is the background color and outline, when their shape is
	// known exactly (preset cut shapes and text pills), as paths with the
	// sticker's top-left corner at 0, 0.
	Backing []TileShape
	// Filter is the ID of the SVG filter that gives a design its color
	// wash and, when its cut line follows the artwork, its background and
	// outline. Empty for none.
	Filter string
}

type TileShape struct{ D, Fill string }

// TileFilter draws a design sticker's look from its thumbnail. The cut
// line that follows the artwork isn't loaded for a tile, so its background
// and outline are made by growing the artwork's own shape: close enough at
// this size. Wash is the color matrix of the color wash, as in the builder
// (washFilter in builder.js).
type TileFilter struct {
	ID   string
	Wash string
	// Backed means there is a background or an outline to draw. Outer is
	// how far the cut line is from the artwork. Band is the outline's
	// color. Fill is the color inside it (or, with no outline, the
	// background out to the cut line); with HasInner it starts Inner mm
	// from the artwork, the outline's inner edge.
	Backed   bool
	Outer    float64
	Band     string
	Fill     string
	HasInner bool
	Inner    float64
}

// SheetTiles draws each sheet with the designs the viewer is allowed to
// see.
func (s *Server) SheetTiles(r *http.Request, list []sheets.Sheet) ([]SheetTile, error) {
	var ids []int64
	for _, sh := range list {
		ids = append(ids, sheets.DesignIDs(sh.Layout.Items)...)
	}
	byID, err := s.designStore.ByIDs(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	viewer := ViewerID(r)
	tiles := make([]SheetTile, 0, len(list))
	for _, sh := range list {
		tiles = append(tiles, TileFor(sh, byID, viewer))
	}
	return tiles, nil
}

// TileFor draws one sheet with the designs the viewer is allowed to see
// (0 for what anyone can see).
func TileFor(sh sheets.Sheet, byID map[int64]designs.Design, viewer int64) SheetTile {
	m := sh.Area()
	t := SheetTile{Sheet: sh, Stickers: len(sh.Layout.Items), W: m.W, H: m.H}
	// Stickers nobody has positioned yet (a sheet that hasn't been opened
	// in the builder since they were added) go where the builder would
	// put them, so the drawing matches the sheet's own page.
	items := slices.Clone(sh.Layout.Items)
	sheets.ApplyPositions(items, sheets.PlaceItems(m, sh.CutOffsetMM, items, designSizes(byID, sh.OwnerID), sheets.Keep))
	for i, it := range items {
		item, filter, ok := tileItemFor(it, byID, viewer, sh.CutOffsetMM)
		if !ok {
			continue
		}
		if filter != nil {
			filter.ID = fmt.Sprintf("tile-%d-%d", sh.ID, i)
			item.Filter = filter.ID
			t.Filters = append(t.Filters, *filter)
		}
		t.Items = append(t.Items, item)
	}
	return t
}

// tileItemFor places one sticker in a sheet's drawing, with its background
// color, outline, color wash and cut shape. Stickers without a position,
// and designs the viewer can't see, are left out. The filter, if any, still
// needs an ID.
func tileItemFor(it sheets.Item, byID map[int64]designs.Design, viewer int64, sheetOffsetMM float64) (TileItem, *TileFilter, bool) {
	if it.XMM == nil || it.YMM == nil {
		return TileItem{}, nil, false
	}
	t := TileItem{W: it.WidthMM}
	off := it.OffsetFor(sheetOffsetMM)
	outline := it.OutlineWidth(off)
	bg := it.BackgroundColor
	inside := bg // what fills the sticker inside its outline
	if inside == "" {
		inside = "#ffffff"
	}
	// backing draws the outline band and background from exact shapes.
	backing := func(shape func(offset float64) string) {
		switch {
		case outline > 0:
			t.Backing = append(t.Backing, TileShape{shape(off), it.OutlineColor})
			if inner := shape(off - outline); inner != "" && (off-outline > 0 || it.CutShape != "") {
				t.Backing = append(t.Backing, TileShape{inner, inside})
			}
		case bg != "":
			t.Backing = append(t.Backing, TileShape{shape(off), bg})
		}
	}
	var filter *TileFilter
	switch it.Type {
	case sheets.ItemDesign:
		d, ok := byID[it.DesignID]
		if !ok || !d.UsableBy(viewer) || d.WidthPx <= 0 || d.ThumbnailKey == "" {
			return TileItem{}, nil, false
		}
		t.H = it.WidthMM * float64(d.HeightPx) / float64(d.WidthPx)
		t.Href = ThumbURL(d)
		t.DesignID = d.ID
		f := TileFilter{Wash: washMatrix(it.WashColor)}
		if it.CutShape != "" {
			backing(func(o float64) string { return cutline.PresetPath(it.CutShape, t.W, t.H, d.Radius(), o) })
		} else if outline > 0 || bg != "" {
			f.Backed, f.Outer = true, off
			if outline > 0 {
				f.Band = it.OutlineColor
				if off-outline > 0 {
					f.Fill, f.HasInner, f.Inner = inside, true, off-outline
				}
			} else {
				f.Fill = bg
			}
		}
		if f.Wash != "" || f.Backed {
			filter = &f
		}
	case sheets.ItemText:
		t.H = it.WidthMM * it.Aspect
		t.Fill = sheets.ColorByKey(it.Color).Fill
		t.Text, t.Ink, t.Font = it.Text, sheets.ColorByKey(it.Color).Ink, it.Font
		t.RX = t.H / 2
		backing(func(o float64) string { return pillShape(t.W, t.H, o) })
	default:
		return TileItem{}, nil, false
	}
	t.X, t.Y = *it.XMM-t.W/2, *it.YMM-t.H/2
	t.Deg = it.RotationDeg
	if it.RotationDeg != 0 {
		t.Rotate = fmt.Sprintf("rotate(%g %g %g)", it.RotationDeg, *it.XMM, *it.YMM)
	}
	return t, filter, true
}

// washMatrix is the SVG color matrix for a color wash in the given
// "#rrggbb" color: black becomes the color, white stays white. Empty for
// no wash. The builder and the export do the same (washFilter in
// builder.js, processing.Wash).
func washMatrix(hex string) string {
	if len(hex) != 7 {
		return ""
	}
	var rows []string
	for i := 1; i < 7; i += 2 {
		v, err := strconv.ParseUint(hex[i:i+2], 16, 8)
		if err != nil {
			return ""
		}
		c := float64(v) / 255
		rows = append(rows, fmt.Sprintf("%.4f %.4f %.4f 0 %.4f", (1-c)*0.2126, (1-c)*0.7152, (1-c)*0.0722, c))
	}
	return strings.Join(rows, " ") + " 0 0 0 1 0"
}

// pillShape is a text sticker's cut line: its pill grown by offset mm,
// with the pill's top-left corner at 0, 0. Empty if shrunk to nothing.
func pillShape(w, h, offset float64) string {
	W, H := w+2*offset, h+2*offset
	if W <= 0 || H <= 0 {
		return ""
	}
	r := min(W, H) / 2
	x, y := -offset, -offset
	return fmt.Sprintf("M%g %gH%gA%g %g 0 0 1 %g %gH%gA%g %g 0 0 1 %g %gZ",
		x+r, y, x+W-r, r, r, x+W-r, y+H, x+r, r, r, x+r, y)
}
