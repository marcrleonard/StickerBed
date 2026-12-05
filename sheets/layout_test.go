package sheets

import (
	"encoding/json"
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestFootprint(t *testing.T) {
	tests := []struct {
		name              string
		w, h, rot, offset float64
		wantW, wantH      float64
	}{
		{"upright", 40, 20, 0, 0, 40, 20},
		{"with offset", 40, 20, 0, 2, 44, 24},
		{"quarter turn swaps sides", 40, 20, 90, 0, 20, 40},
		{"negative angle same as positive", 40, 20, -90, 0, 20, 40},
		{"half turn", 40, 20, 180, 0, 40, 20},
		{"45 degrees", 10, 10, 45, 0, 10 * math.Sqrt2, 10 * math.Sqrt2},
		{"45 degrees with offset", 10, 10, 45, 1, 10*math.Sqrt2 + 2, 10*math.Sqrt2 + 2},
	}
	for _, tt := range tests {
		b := Footprint(tt.w, tt.h, tt.rot, tt.offset)
		if !near(b.W, tt.wantW) || !near(b.H, tt.wantH) {
			t.Errorf("%s: got %.3f × %.3f, want %.3f × %.3f", tt.name, b.W, b.H, tt.wantW, tt.wantH)
		}
	}
}

func TestArrange(t *testing.T) {
	tests := []struct {
		name  string
		area  Area
		boxes []Box
		want  []Placement
	}{
		{
			name:  "one row, tallest first, gaps between",
			area:  Area{W: 100, H: 100},
			boxes: []Box{{20, 10}, {30, 30}, {20, 20}},
			want:  []Placement{{X: 54, Y: 0, Fits: true}, {X: 0, Y: 0, Fits: true}, {X: 32, Y: 0, Fits: true}},
		},
		{
			name:  "wraps to a new shelf below the tallest",
			area:  Area{W: 50, H: 100},
			boxes: []Box{{30, 30}, {30, 20}},
			want:  []Placement{{X: 0, Y: 0, Fits: true}, {X: 0, Y: 32, Fits: true}},
		},
		{
			name:  "short box fills space left on an earlier shelf",
			area:  Area{W: 60, H: 100},
			boxes: []Box{{40, 30}, {50, 25}, {15, 10}},
			want:  []Placement{{X: 0, Y: 0, Fits: true}, {X: 0, Y: 32, Fits: true}, {X: 42, Y: 0, Fits: true}},
		},
		{
			name:  "too wide never fits",
			area:  Area{W: 50, H: 50},
			boxes: []Box{{60, 10}, {10, 10}},
			want:  []Placement{{}, {X: 0, Y: 0, Fits: true}},
		},
		{
			name:  "runs out of height, smaller ones still fit beside",
			area:  Area{W: 50, H: 50},
			boxes: []Box{{30, 30}, {40, 25}, {15, 15}},
			want:  []Placement{{X: 0, Y: 0, Fits: true}, {}, {X: 32, Y: 0, Fits: true}},
		},
		{
			name:  "exact fit counts as fitting",
			area:  Area{W: 42, H: 20},
			boxes: []Box{{20, 20}, {20, 20}},
			want:  []Placement{{X: 0, Y: 0, Fits: true}, {X: 22, Y: 0, Fits: true}},
		},
		{
			name:  "empty boxes are skipped",
			area:  Area{W: 50, H: 50},
			boxes: []Box{{0, 0}, {10, 10}},
			want:  []Placement{{}, {X: 0, Y: 0, Fits: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Arrange(tt.area, tt.boxes, AlignLeft)
			for i := range tt.want {
				g, w := got[i], tt.want[i]
				if g.Fits != w.Fits || !near(g.X, w.X) || !near(g.Y, w.Y) {
					t.Errorf("box %d: got %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

// TestArrangeNeverOverlaps checks the core promises on many random inputs:
// placed boxes stay inside the area and at least GapMM apart.
func TestArrangeNeverOverlaps(t *testing.T) {
	area := Area{W: 184.15, H: 247.65}
	seed := uint32(7)
	rnd := func(lo, hi float64) float64 {
		seed = seed*1664525 + 1013904223
		return lo + (hi-lo)*float64(seed>>8)/float64(1<<24)
	}
	for trial := range 200 {
		boxes := make([]Box, 3+trial%25)
		for i := range boxes {
			boxes[i] = Box{rnd(5, 120), rnd(5, 120)}
		}
		got := Arrange(area, boxes, AlignLeft)
		for i, p := range got {
			if !p.Fits {
				continue
			}
			b := boxes[i]
			if p.X < -eps || p.Y < -eps || p.X+b.W > area.W+1e-6 || p.Y+b.H > area.H+1e-6 {
				t.Fatalf("trial %d: box %d outside the area: %+v %+v", trial, i, p, b)
			}
			for j := i + 1; j < len(got); j++ {
				q := got[j]
				if q.Fits && overlapsWithGap(p, b, q, boxes[j]) {
					t.Fatalf("trial %d: boxes %d and %d closer than %v mm", trial, i, j, GapMM)
				}
			}
		}
	}
}

func overlapsWithGap(p Placement, b Box, q Placement, c Box) bool {
	const tol = 1e-6
	return p.X < q.X+c.W+GapMM-tol && q.X < p.X+b.W+GapMM-tol &&
		p.Y < q.Y+c.H+GapMM-tol && q.Y < p.Y+b.H+GapMM-tol
}

// The largest sheet has to fit what every cutter can print and cut on
// every paper size, either way up for Cricut, and with Silhouette's
// registration marks on its own corners when those are empty.
func TestMaxSheetFitsCutters(t *testing.T) {
	for _, c := range Cutters {
		if len(c.Papers) == 0 {
			t.Fatalf("%s: no paper sizes", c.Brand)
		}
		for _, p := range c.Papers {
			if MaxSheet.W > p.UsableW+eps || MaxSheet.H > p.UsableH+eps {
				t.Errorf("%s %s: %v × %v doesn't fit in %v × %v", c.Brand, p.Paper, MaxSheet.W, MaxSheet.H, p.UsableW, p.UsableH)
			}
		}
	}
	for _, p := range SizePresets {
		if !ValidSize(p.W, p.H) || !ValidSize(p.H, p.W) || p.W > p.H {
			t.Errorf("preset %s is %v × %v: not a valid portrait size", p.Key, p.W, p.H)
		}
	}
	if DefaultSize != MaxSheet {
		t.Errorf("a new sheet is %+v, want the largest, %+v", DefaultSize, MaxSheet)
	}
}

func TestValidSize(t *testing.T) {
	tests := []struct {
		w, h float64
		want bool
	}{
		{101.6, 152.4, true},
		{152.4, 101.6, true},   // sideways
		{171.45, 234.95, true}, // the largest
		{234.95, 171.45, true}, // the largest, sideways
		{50, 50, true},         // the smallest
		{49.9, 100, false},     // too narrow
		{171.5, 200, false},    // short side too long
		{100, 235, false},      // long side too long
		{180, 180, false},      // square, too big
		{0, 0, false},
	}
	for _, tt := range tests {
		if got := ValidSize(tt.w, tt.h); got != tt.want {
			t.Errorf("ValidSize(%v, %v) = %v, want %v", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestSizeLabel(t *testing.T) {
	tests := []struct {
		w, h float64
		want string
	}{
		{76.2, 101.6, "3 × 4 in"},
		{101.6, 152.4, "4 × 6 in"},
		{152.4, 101.6, "6 × 4 in"},
		{139.7, 215.9, "5.5 × 8.5 in"},
		{105, 148, "A6"},
		{148, 105, "A6"},
		{148, 210, "A5"},
		{171.45, 234.95, "6.75 × 9.25 in"},
		{120, 180.5, "120 × 180.5 mm"},
	}
	for _, tt := range tests {
		if got := SizeLabel(tt.w, tt.h); got != tt.want {
			t.Errorf("SizeLabel(%v, %v) = %q, want %q", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestShapeFootprint(t *testing.T) {
	// A 60×40 sticker whose artwork reaches 0.5 of its width from the
	// center, with a 2 mm offset.
	tests := []struct {
		name         string
		shape        string
		rot          float64
		wantW, wantH float64
	}{
		{"following the artwork", "", 0, 64, 44},
		{"rectangle", "rectangle", 0, 64, 44},
		{"rectangle turned a quarter", "rectangle", 90, 44, 64},
		{"square is as wide as the longer side", "square", 0, 64, 64},
		{"square turned 45 degrees", "square", 45, 60*math.Sqrt2 + 4, 60*math.Sqrt2 + 4},
		{"circle", "circle", 0, 64, 64},
		{"circle is the same at any angle", "circle", 37, 64, 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ShapeFootprint(tt.shape, 60, 40, 0.5, tt.rot, 2)
			if math.Abs(got.W-tt.wantW) > 1e-6 || math.Abs(got.H-tt.wantH) > 1e-6 {
				t.Errorf("ShapeFootprint = %.3f×%.3f, want %.3f×%.3f", got.W, got.H, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestSheetArea(t *testing.T) {
	tests := []struct {
		name   string
		layout string
		want   Area
	}{
		{"saved size", `{"items":[],"width_mm":101.6,"height_mm":152.4}`, Area{101.6, 152.4}},
		{"before sheets had a size", `{"items":[]}`, DefaultSize},
		{"before, made for Silhouette only", `{"items":[],"fit":"silhouette"}`, DefaultSize},
		{"only one side saved", `{"items":[],"width_mm":127}`, DefaultSize},
	}
	for _, tt := range tests {
		var sh Sheet
		if err := json.Unmarshal([]byte(tt.layout), &sh.Layout); err != nil {
			t.Fatal(err)
		}
		if got := sh.Area(); got != tt.want {
			t.Errorf("%s: Area() = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// The cutting page's marks start MarkInsetMM in and span the Silhouette
// area, so they must leave a margin on the paper's far sides too.
func TestMarksFitPaper(t *testing.T) {
	for _, c := range Cutters {
		for _, p := range c.Papers {
			if p.UsableW > p.PaperW || p.UsableH > p.PaperH {
				t.Errorf("%s %s: area %v × %v is bigger than the paper", c.Brand, p.Paper, p.UsableW, p.UsableH)
			}
			if c.Brand != "silhouette" {
				continue
			}
			if right, bottom := p.PaperW-MarkInsetMM-p.UsableW, p.PaperH-MarkInsetMM-p.UsableH; right < 10 || bottom < 10 {
				t.Errorf("%s: marks leave %v mm on the right and %v mm at the bottom", p.Paper, right, bottom)
			}
		}
	}
}

func TestArrangeAlign(t *testing.T) {
	area := Area{W: 100, H: 100}
	one := []Box{{30, 20}, {30, 20}} // one row, 62 mm wide with the gap
	two := []Box{{80, 30}, {40, 20}} // two rows: 80 mm, then 40 mm
	tests := []struct {
		name  string
		boxes []Box
		align Align
		wantX []float64
	}{
		{"left", one, AlignLeft, []float64{0, 32}},
		{"keep counts as left", one, Keep, []float64{0, 32}},
		{"center", one, AlignCenter, []float64{19, 51}},
		{"right", one, AlignRight, []float64{38, 70}},
		{"each row centered on its own", two, AlignCenter, []float64{10, 30}},
		{"each row against the right", two, AlignRight, []float64{20, 60}},
	}
	for _, tt := range tests {
		got := Arrange(area, tt.boxes, tt.align)
		for i, x := range tt.wantX {
			if !got[i].Fits || !near(got[i].X, x) {
				t.Errorf("%s: box %d at %+v, want x %v", tt.name, i, got[i], x)
			}
		}
	}
	// Rows keep their heights; only x moves.
	if l, c := Arrange(area, two, AlignLeft), Arrange(area, two, AlignCenter); l[1].Y != c[1].Y {
		t.Errorf("centering moved a row: %v vs %v", l[1].Y, c[1].Y)
	}
	for _, a := range []Align{AlignLeft, AlignCenter, AlignRight} {
		if !ValidAlign(a) {
			t.Errorf("%q should be valid", a)
		}
	}
	if ValidAlign(Keep) || ValidAlign("middle") {
		t.Error("only left, center and right are alignments")
	}
}
