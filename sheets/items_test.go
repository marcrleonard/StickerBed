package sheets

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestCleanItems(t *testing.T) {
	tests := []struct {
		name    string
		in      Item
		want    Item
		wantErr bool
	}{
		{"design kept", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: 15}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: 15}, false},
		{"text fields dropped from a design", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, Text: "x", Aspect: 2}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"width clamped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 1000}, Item{Type: ItemDesign, DesignID: 3, WidthMM: MaxItemMM}, false},
		{"tiny width clamped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 0}, Item{Type: ItemDesign, DesignID: 3, WidthMM: MinItemMM}, false},
		{"angle normalized", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: 270}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: -90}, false},
		{"minus 180 becomes 180", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: -180}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, RotationDeg: 180}, false},
		{"text defaults", Item{Type: ItemText, Text: "  stay   curious ", WidthMM: 70}, Item{Type: ItemText, Text: "stay curious", Font: "sans", Color: "coral", WidthMM: 70, Aspect: 0.3}, false},
		{"text aspect clamped", Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 50}, Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 3}, false},
		{"unknown font replaced", Item{Type: ItemText, Text: "hi", Font: "Comic Sans", WidthMM: 20, Aspect: 0.5}, Item{Type: ItemText, Text: "hi", Font: "sans", Color: "coral", WidthMM: 20, Aspect: 0.5}, false},
		{"empty text", Item{Type: ItemText, Text: "  ", WidthMM: 20}, Item{}, true},
		{"long text", Item{Type: ItemText, Text: strings.Repeat("a", MaxTextLen+1), WidthMM: 20}, Item{}, true},
		{"design without id", Item{Type: ItemDesign, WidthMM: 20}, Item{}, true},
		{"unknown type", Item{Type: "photo", WidthMM: 20}, Item{}, true},
		{"NaN width", Item{Type: ItemDesign, DesignID: 1, WidthMM: math.NaN()}, Item{}, true},
		{"color wash kept", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, WashColor: "#B63330"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, WashColor: "#b63330"}, false},
		{"color wash with a bad color dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, WashColor: "red"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"color wash dropped from text", Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5, WashColor: "#b63330"}, Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5}, false},
		{"background color kept", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, BackgroundColor: "#FFC83D"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, BackgroundColor: "#ffc83d"}, false},
		{"background color kept on text", Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5, BackgroundColor: "#ffc83d"}, Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5, BackgroundColor: "#ffc83d"}, false},
		{"bad background color dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, BackgroundColor: "yellow"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"cut shape kept", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, CutShape: "circle"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, CutShape: "circle"}, false},
		{"unknown cut shape dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, CutShape: "star"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"cut shape dropped from text", Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5, CutShape: "circle"}, Item{Type: ItemText, Text: "hi", Font: "mono", Color: "sky", WidthMM: 20, Aspect: 0.5}, false},
		{"outline kept", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineMM: 1.5, OutlineColor: "#16233A"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineMM: 1.5, OutlineColor: "#16233a"}, false},
		{"outline off the 0.5 mm steps dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineMM: 1.2, OutlineColor: "#ff0000"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"outline too wide dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineMM: 6, OutlineColor: "#ff0000"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"outline with a bad color dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineMM: 1, OutlineColor: "red"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
		{"outline color without a width dropped", Item{Type: ItemDesign, DesignID: 3, WidthMM: 40, OutlineColor: "#ff0000"}, Item{Type: ItemDesign, DesignID: 3, WidthMM: 40}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CleanItems([]Item{tt.in})
			if tt.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			g := got[0]
			if g.Type != tt.want.Type || g.DesignID != tt.want.DesignID || g.Text != tt.want.Text || g.Font != tt.want.Font ||
				g.Color != tt.want.Color || g.WidthMM != tt.want.WidthMM || g.RotationDeg != tt.want.RotationDeg || g.Aspect != tt.want.Aspect {
				t.Errorf("got %+v, want %+v", g, tt.want)
			}
		})
	}
	if _, err := CleanItems(make([]Item, MaxItems+1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many items: err = %v", err)
	}
}

func TestOutlineWidth(t *testing.T) {
	tests := []struct {
		name   string
		item   Item
		offset float64
		want   float64
	}{
		{"no outline", Item{}, 2, 0},
		{"narrower than the offset", Item{OutlineMM: 1, OutlineColor: "#000000"}, 2, 1},
		{"capped at the offset", Item{OutlineMM: 4, OutlineColor: "#000000"}, 2, 2},
		{"no room at offset 0", Item{OutlineMM: 1, OutlineColor: "#000000"}, 0, 0},
		{"width without color", Item{OutlineMM: 1}, 2, 0},
		{"a preset shape takes the full width", Item{OutlineMM: 4, OutlineColor: "#000000", CutShape: "circle"}, 2, 4},
		{"a preset shape has room even at offset 0", Item{OutlineMM: 1.5, OutlineColor: "#000000", CutShape: "square"}, 0, 1.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.item.OutlineWidth(tt.offset); got != tt.want {
				t.Errorf("OutlineWidth(%v) = %v, want %v", tt.offset, got, tt.want)
			}
		})
	}
}

func TestValidOffset(t *testing.T) {
	for _, tt := range []struct {
		mm   float64
		want bool
	}{{0, true}, {2, true}, {2.5, true}, {5, true}, {5.5, false}, {-0.5, false}, {1.25, false}} {
		if got := ValidOffset(tt.mm); got != tt.want {
			t.Errorf("ValidOffset(%v) = %v", tt.mm, got)
		}
	}
}

func ptr(v float64) *float64 { return &v }

func TestCleanItemsPositionsAndOffsets(t *testing.T) {
	tests := []struct {
		name           string
		x, y, off      *float64
		wantX, wantOff *float64
	}{
		{"position kept and rounded", ptr(12.345), ptr(40), nil, ptr(12.3), nil},
		{"half a position is dropped", ptr(12), nil, nil, nil, nil},
		{"absurd position dropped", ptr(1e9), ptr(1), nil, nil, nil},
		{"valid offset kept", nil, nil, ptr(3.5), nil, ptr(3.5)},
		{"invalid offset dropped", nil, nil, ptr(1.25), nil, nil},
	}
	for _, tt := range tests {
		got, err := CleanItems([]Item{{Type: ItemDesign, DesignID: 1, WidthMM: 30, XMM: tt.x, YMM: tt.y, CutOffsetMM: tt.off}})
		if err != nil {
			t.Fatal(err)
		}
		g := got[0]
		if (g.XMM == nil) != (tt.wantX == nil) || (g.XMM != nil && *g.XMM != *tt.wantX) {
			t.Errorf("%s: x = %v", tt.name, g.XMM)
		}
		if (g.CutOffsetMM == nil) != (tt.wantOff == nil) || (g.CutOffsetMM != nil && *g.CutOffsetMM != *tt.wantOff) {
			t.Errorf("%s: offset = %v", tt.name, g.CutOffsetMM)
		}
	}
}

func TestPlace(t *testing.T) {
	area := Area{W: 100, H: 100}
	tests := []struct {
		name   string
		area   Area
		placed []Rect
		box    Box
		wantX  float64
		wantY  float64
		wantOK bool
	}{
		{"empty sheet: top-left", area, nil, Box{20, 20}, 0, 0, true},
		{"next to a placed box, after the gap", area, []Rect{{0, 0, 30, 30}}, Box{20, 20}, 32, 0, true},
		{"below when the row is full", area, []Rect{{0, 0, 30, 30}, {32, 0, 68, 30}}, Box{20, 20}, 0, 32, true},
		{"fills a gap left by dragging", area, []Rect{{0, 0, 30, 30}, {60, 0, 40, 30}}, Box{20, 20}, 32, 0, true},
		{"no room", area, []Rect{{0, 0, 100, 100}}, Box{10, 10}, 0, 0, false},
		{"too big", area, nil, Box{120, 10}, 0, 0, false},
	}
	for _, tt := range tests {
		x, y, ok := Place(tt.area, tt.placed, tt.box)
		if ok != tt.wantOK || (ok && (!near(x, tt.wantX) || !near(y, tt.wantY))) {
			t.Errorf("%s: got (%v, %v, %v), want (%v, %v, %v)", tt.name, x, y, ok, tt.wantX, tt.wantY, tt.wantOK)
		}
	}
}

func TestPlaceItems(t *testing.T) {
	m := Area{W: 100, H: 100}
	designs := map[int64]DesignSize{1: {Aspect: 0.5}}

	// A sheet from before drag-to-arrange: nothing has a position, so it is
	// packed with Arrange (tallest first).
	legacy := []Item{
		{Type: ItemDesign, DesignID: 1, WidthMM: 40},                            // 40 × 20, footprint 44 × 24
		{Type: ItemText, Text: "hi", WidthMM: 30, Aspect: 0.5, RotationDeg: 90}, // footprint 19 × 34
		{Type: ItemDesign, DesignID: 99, WidthMM: 40},                           // missing
		{Type: ItemDesign, DesignID: 1, WidthMM: 300},                           // too big
	}
	got := PlaceItems(m, 2, legacy, designs, Keep)
	if !got[0].Placed || !near(got[0].CX, 43) || !near(got[0].CY, 12) || !got[1].Placed || !near(got[1].CX, 9.5) {
		t.Errorf("legacy layout: %+v %+v", got[0], got[1])
	}
	if !got[2].Missing || got[2].Placed || got[3].Placed {
		t.Errorf("missing/too big: %+v %+v", got[2], got[3])
	}

	// A full sheet: a new sticker with no free spot goes in the center, on
	// top, rather than being hidden until something changes.
	full := []Item{
		{Type: ItemDesign, DesignID: 1, WidthMM: 96, XMM: ptr(50), YMM: ptr(50)}, // footprint 100 × 52
		{Type: ItemDesign, DesignID: 1, WidthMM: 96, XMM: ptr(50), YMM: ptr(50)},
		{Type: ItemDesign, DesignID: 1, WidthMM: 40},
	}
	full = append(full, Item{Type: ItemDesign, DesignID: 1, WidthMM: 40})
	got = PlaceItems(m, 2, full, designs, Keep)
	if !got[2].Placed || !near(got[2].CX, 50) || !near(got[2].CY, 50) {
		t.Errorf("no free spot: %+v, want placed in the center", got[2])
	}
	if !got[3].Placed || !near(got[3].CX, 54) || !near(got[3].CY, 54) {
		t.Errorf("second with no free spot: %+v, want fanned out to (54, 54)", got[3])
	}
	// Arrange automatically does the same for what it can't pack.
	got = PlaceItems(m, 2, full, designs, AlignLeft)
	for i, p := range got {
		if !p.Placed {
			t.Errorf("arrange left item %d off the sheet", i)
		}
	}

	// Positioned items stay put; a new item goes in the first free spot.
	items := []Item{
		{Type: ItemDesign, DesignID: 1, WidthMM: 40, XMM: ptr(70), YMM: ptr(50)},
		{Type: ItemDesign, DesignID: 1, WidthMM: 40},
	}
	got = PlaceItems(m, 2, items, designs, Keep)
	if !near(got[0].CX, 70) || !near(got[0].CY, 50) {
		t.Errorf("dragged item moved: %+v", got[0])
	}
	if !got[1].Placed || !near(got[1].CX, 22) || !near(got[1].CY, 12) {
		t.Errorf("new item: %+v, want center (22, 12)", got[1])
	}

	// Rearrange ignores stored positions.
	got = PlaceItems(m, 2, items, designs, AlignLeft)
	if near(got[0].CX, 70) {
		t.Error("rearrange kept the old position")
	}

	// A sticker's own offset makes its footprint bigger than the sheet's.
	own := []Item{{Type: ItemDesign, DesignID: 1, WidthMM: 40, CutOffsetMM: ptr(5)}}
	got = PlaceItems(m, 0, own, designs, Keep)
	if !near(got[0].CX, 25) || !near(got[0].CY, 15) {
		t.Errorf("own offset: %+v, want center (25, 15) for a 50 × 30 footprint", got[0])
	}
}

func TestApplyPositions(t *testing.T) {
	items := []Item{{Type: ItemDesign}, {Type: ItemDesign}}
	ApplyPositions(items, []ItemPlacement{{CX: 10.04, CY: 20, Placed: true}, {}})
	if items[0].XMM == nil || *items[0].XMM != 10 || items[1].XMM != nil {
		t.Errorf("got %v %v", items[0].XMM, items[1].XMM)
	}
}

func TestFillScale(t *testing.T) {
	area := Area{W: 100, H: 100}
	designs := map[int64]DesignSize{1: {Aspect: 1, ArtRadius: 0.5}}
	sq := func(w float64) Item { return Item{Type: ItemDesign, DesignID: 1, WidthMM: w} }
	tests := []struct {
		name  string
		items []Item
		want  float64 // the width the first sticker ends up
	}{
		// Two rows of two, 2 mm apart: 2w + 2 = 100.
		{"four small ones grow to fill", []Item{sq(10), sq(10), sq(10), sq(10)}, 49},
		{"four big ones shrink to fit", []Item{sq(80), sq(80), sq(80), sq(80)}, 49},
		{"one alone fills the sheet", []Item{sq(20)}, 100},
		{"a missing design doesn't count", []Item{sq(10), {Type: ItemDesign, DesignID: 9, WidthMM: 10}}, 100},
	}
	for _, tt := range tests {
		s := FillScale(area, 0, tt.items, designs)
		if got := ScaledWidth(tt.items[0].WidthMM, s); math.Abs(got-tt.want) > 0.11 {
			t.Errorf("%s: scale %v makes the first %v mm, want %v", tt.name, s, got, tt.want)
		}
		// Whatever it chose, everything fits once rounded.
		scaled := slices.Clone(tt.items)
		for i := range scaled {
			scaled[i].WidthMM = ScaledWidth(scaled[i].WidthMM, s)
		}
		for i, p := range PlaceItems(area, 0, scaled, designs, AlignLeft) {
			if !p.Missing && !p.Placed {
				t.Errorf("%s: sticker %d doesn't fit after scaling", tt.name, i)
			}
		}
	}
	// Twelve on a landscape sheet: rows of 4, 4 and 4 (about 55.8 mm, the
	// height deciding) beat rows of 5, 5 and 2 (about 45 mm), though the
	// sizes in between don't fit at all.
	twelve := make([]Item, 12)
	for i := range twelve {
		twelve[i] = sq(30)
	}
	if w := ScaledWidth(30, FillScale(Area{W: 234.95, H: 171.45}, 0, twelve, designs)); w < 55.5 || w > 55.9 {
		t.Errorf("twelve on a landscape sheet: %v mm, want about 55.8 (rows of four)", w)
	}
	if s := FillScale(area, 0, nil, designs); s != 1 {
		t.Errorf("an empty sheet: scale %v, want 1", s)
	}
	// The cut line offset stays the same: with 5 mm all round, four
	// squares fill at (100 - 2 - 4*5) / 2 = 39 mm.
	if w := ScaledWidth(10, FillScale(area, 5, []Item{sq(10), sq(10), sq(10), sq(10)}, designs)); math.Abs(w-39) > 0.11 {
		t.Errorf("with a 5 mm offset: %v mm, want 39", w)
	}
	// Limits hold: never past MaxItemMM.
	if w := ScaledWidth(10, FillScale(Area{W: 171.45, H: 234.95}, 0, []Item{sq(10)}, designs)); w > MaxItemMM {
		t.Errorf("width %v past the limit", w)
	}
}
