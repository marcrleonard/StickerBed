package cutline

import (
	"errors"
	"math"
	"math/rand"
	"strings"
	"testing"
)

// maskFrom builds a mask from rows of '#' (artwork) and '.' (empty).
func maskFrom(rows ...string) Mask {
	m := NewMask(len(rows[0]), len(rows))
	for y, row := range rows {
		for x, c := range row {
			m.Set(x, y, c == '#')
		}
	}
	return m
}

func (m Mask) String() string {
	var b strings.Builder
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if m.At(x, y) {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestFillHoles(t *testing.T) {
	tests := []struct {
		name     string
		in, want []string
	}{
		{"ring is filled", []string{".....", ".###.", ".#.#.", ".###.", "....."}, []string{".....", ".###.", ".###.", ".###.", "....."}},
		{"open C is not", []string{".....", ".###.", ".#...", ".###.", "....."}, []string{".....", ".###.", ".#...", ".###.", "....."}},
		{"hole reaching the edge stays", []string{"###", "#..", "###"}, []string{"###", "#..", "###"}},
		{"diagonal gap does not leak", []string{"..#..", ".#.#.", "..#.."}, []string{"..#..", ".###.", "..#.."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FillHoles(maskFrom(tt.in...)).String()
			if want := maskFrom(tt.want...).String(); got != want {
				t.Errorf("got\n%swant\n%s", got, want)
			}
		})
	}
}

func TestRemoveSmall(t *testing.T) {
	tests := []struct {
		name     string
		min      int
		in, want []string
	}{
		{"speck removed, shape kept", 3, []string{"##...", "##..#", "....."}, []string{"##...", "##...", "....."}},
		{"diagonal pixels count as one piece", 3, []string{"#....", ".#...", "..#.."}, []string{"#....", ".#...", "..#.."}},
		{"min 1 keeps everything", 1, []string{"#.#"}, []string{"#.#"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RemoveSmall(maskFrom(tt.in...), tt.min).String()
			if want := maskFrom(tt.want...).String(); got != want {
				t.Errorf("got\n%swant\n%s", got, want)
			}
		})
	}
}

func TestDistanceFieldMatchesBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for trial := range 20 {
		m := NewMask(9+trial%5, 7+trial%3)
		for i := range m.Pix {
			m.Pix[i] = rng.Intn(9) == 0
		}
		if m.Area() == 0 {
			m.Pix[0] = true
		}
		const pad = 3
		f := DistanceField(m, pad)
		for y := 0; y < f.H; y++ {
			for x := 0; x < f.W; x++ {
				best := math.Inf(1)
				for my := 0; my < m.H; my++ {
					for mx := 0; mx < m.W; mx++ {
						if m.At(mx, my) {
							dx, dy := float64(x-pad-mx), float64(y-pad-my)
							best = math.Min(best, dx*dx+dy*dy)
						}
					}
				}
				if got := f.D2[y*f.W+x]; got != best {
					t.Fatalf("trial %d: D2 at (%d,%d) = %v, want %v", trial, x, y, got, best)
				}
			}
		}
	}
}

func TestGrow(t *testing.T) {
	// One pixel grown by r covers the lattice points within r: a digital disk.
	tests := []struct {
		r    float64
		want int
	}{
		{0, 1}, {1, 5}, {1.5, 9}, {2, 13}, {3, 29},
	}
	for _, tt := range tests {
		f := DistanceField(maskFrom("#"), 4)
		if got := f.Grow(tt.r).Area(); got != tt.want {
			t.Errorf("Grow(%v) area = %d, want %d", tt.r, got, tt.want)
		}
	}
}

func TestTraceEdges(t *testing.T) {
	tests := []struct {
		name       string
		rows       []string
		wantLoops  int
		wantPoints []int // corners per loop after removing collinear points
	}{
		{"square", []string{"##", "##"}, 1, []int{4}},
		{"L shape", []string{"#.", "##"}, 1, []int{6}},
		{"two apart", []string{"#.#"}, 2, []int{4, 4}},
		{"diagonal touch stays separate", []string{"#.", ".#"}, 2, []int{4, 4}},
		{"empty", []string{".."}, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loops := traceEdges(maskFrom(tt.rows...))
			if len(loops) != tt.wantLoops {
				t.Fatalf("got %d loops, want %d", len(loops), tt.wantLoops)
			}
			for i, l := range loops {
				if got := len(removeCollinear(l)); got != tt.wantPoints[i] {
					t.Errorf("loop %d has %d corners, want %d: %v", i, got, tt.wantPoints[i], l)
				}
				if area := signedArea(l); area <= 0 {
					t.Errorf("loop %d is not clockwise on screen (area %v)", i, area)
				}
			}
		})
	}
}

// signedArea is positive for loops that go clockwise in y-down coordinates.
func signedArea(p Polygon) float64 {
	a := 0.0
	for i := range p {
		q, r := p[i], p[(i+1)%len(p)]
		a += q.X*r.Y - r.X*q.Y
	}
	return a / 2
}

func TestSimplify(t *testing.T) {
	square := Polygon{{0, 0}, {5, 0}, {10, 0}, {10, 5}, {10, 10}, {5, 10.2}, {0, 10}, {0, 5}}
	tests := []struct {
		tol  float64
		want int
	}{
		{0, 8},   // disabled
		{0.1, 5}, // only exactly-straight points go; the bump at (5, 10.2) stays
		{0.5, 4}, // bump smaller than tolerance goes too
		{20, 2},  // everything collapses to the two farthest points
	}
	for _, tt := range tests {
		if got := Simplify(square, tt.tol); len(got) != tt.want {
			t.Errorf("Simplify(tol %v) has %d points, want %d: %v", tt.tol, len(got), tt.want, got)
		}
	}
}

func TestSmooth(t *testing.T) {
	sq := Polygon{{0, 0}, {4, 0}, {4, 4}, {0, 4}}
	got := Smooth(sq, 2)
	if len(got) != 16 {
		t.Fatalf("2 passes on 4 points gave %d, want 16", len(got))
	}
	// Straight edges stay where they were, but no point is left on a corner.
	if x, y, w, h := Bounds([]Polygon{got}); x != 0 || y != 0 || w != 4 || h != 4 {
		t.Errorf("bounds %v %v %v %v, want 0 0 4 4", x, y, w, h)
	}
	for _, q := range got {
		for _, c := range sq {
			if q == c {
				t.Errorf("corner %v survived smoothing", c)
			}
		}
	}
}

func TestContourOffsets(t *testing.T) {
	// A 10 × 10 mm square drawn at 10 px/mm, centered in a 20 × 20 mm image.
	const pxPerMM = 10
	m := NewMask(200, 200)
	for y := 50; y < 150; y++ {
		for x := 50; x < 150; x++ {
			m.Set(x, y, true)
		}
	}
	set, err := Contour(m, pxPerMM, EdgeTracer{Tolerance: 0.6, SmoothPasses: 2})
	if err != nil {
		t.Fatal(err)
	}
	if set.Shape != ShapeContour || set.WidthMM != 20 || set.HeightMM != 20 || len(set.Lines) != 11 {
		t.Fatalf("set = %s %v×%v with %d lines", set.Shape, set.WidthMM, set.HeightMM, len(set.Lines))
	}
	tests := []struct {
		offset float64
	}{{0}, {0.5}, {2}, {5}}
	for _, tt := range tests {
		line := set.Lines[int(tt.offset/OffsetStepMM)]
		if line.OffsetMM != tt.offset {
			t.Fatalf("line offset %v, want %v", line.OffsetMM, tt.offset)
		}
		// The cut sits about offset mm outside the square on every side.
		// Smoothing rounds a little off, so allow 0.2 mm.
		wantX, wantW := 5-tt.offset, 10+2*tt.offset
		b := line.Bounds
		if math.Abs(b[0]-wantX) > 0.2 || math.Abs(b[1]-wantX) > 0.2 || math.Abs(b[2]-wantW) > 0.2 || math.Abs(b[3]-wantW) > 0.2 {
			t.Errorf("offset %v: bounds %v, want about [%v %v %v %v]", tt.offset, b, wantX, wantX, wantW, wantW)
		}
		if !strings.HasPrefix(line.Path, "M") || !strings.HasSuffix(line.Path, "Z") || strings.Count(line.Path, "M") != 1 {
			t.Errorf("offset %v: want one closed path, got %.60s…", tt.offset, line.Path)
		}
	}
}

func TestContourMergesNearbyPieces(t *testing.T) {
	// Two 4 mm squares 2 mm apart: separate at offset 0, one piece once the
	// offset bridges the gap (1 mm from each side).
	const pxPerMM = 10
	m := NewMask(140, 60)
	for y := 10; y < 50; y++ {
		for x := 10; x < 50; x++ {
			m.Set(x, y, true)
			m.Set(x+60, y, true)
		}
	}
	set, err := Contour(m, pxPerMM, EdgeTracer{Tolerance: 0.6, SmoothPasses: 2})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		offset float64
		pieces int
	}{{0, 2}, {0.5, 2}, {1.5, 1}, {5, 1}}
	for _, tt := range tests {
		if got := strings.Count(set.Lines[int(tt.offset/OffsetStepMM)].Path, "M"); got != tt.pieces {
			t.Errorf("offset %v: %d pieces, want %d", tt.offset, got, tt.pieces)
		}
	}
}

func TestContourEmpty(t *testing.T) {
	tests := []struct {
		name string
		m    Mask
	}{
		{"blank", NewMask(50, 50)},
		{"only specks", maskFrom("#....", ".....", "....#")},
	}
	for _, tt := range tests {
		if _, err := Contour(tt.m, 10, EdgeTracer{}); !errors.Is(err, ErrEmpty) {
			t.Errorf("%s: err = %v, want ErrEmpty", tt.name, err)
		}
	}
}

func TestOutlineAtMatchesContour(t *testing.T) {
	// OutlineAt at one of the stored steps must give the same cut as Contour.
	m := NewMask(120, 80)
	for y := 20; y < 60; y++ {
		for x := 30; x < 90; x++ {
			m.Set(x, y, true)
		}
	}
	tr := EdgeTracer{Tolerance: 0.6, SmoothPasses: 2}
	set, err := Contour(m, 10, tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []float64{0, 1.5, 5} {
		polys, err := OutlineAt(m, 10, off, tr)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := PathData(polys), set.Lines[int(off/OffsetStepMM)].Path; got != want {
			t.Errorf("offset %v: OutlineAt differs from Contour", off)
		}
	}
	// And it handles offsets beyond the slider's range, which a shrunk
	// sticker needs (2 mm on a sticker at 25% is 8 mm at default size).
	polys, err := OutlineAt(m, 10, 8, tr)
	if err != nil {
		t.Fatal(err)
	}
	x, y, w, h := Bounds(polys)
	if math.Abs(x-(-5)) > 0.2 || math.Abs(y-(-6)) > 0.2 || math.Abs(w-22) > 0.2 || math.Abs(h-20) > 0.2 {
		t.Errorf("offset 8: bounds %v %v %v %v, want about -5 -6 22 20", x, y, w, h)
	}
}

func TestRectangle(t *testing.T) {
	set := Rectangle(50, 30)
	tests := []struct {
		offset float64
		bounds [4]float64
		radius string
	}{
		{0, [4]float64{0, 0, 50, 30}, "A3 3 "},
		{2, [4]float64{-2, -2, 54, 34}, "A5 5 "},
		{5, [4]float64{-5, -5, 60, 40}, "A8 8 "},
	}
	for _, tt := range tests {
		line := set.Lines[int(tt.offset/OffsetStepMM)]
		if line.Bounds != tt.bounds || !strings.Contains(line.Path, tt.radius) {
			t.Errorf("offset %v: bounds %v path %s", tt.offset, line.Bounds, line.Path)
		}
	}
	// A tiny image's corners can't be rounder than half its side.
	tiny := Rectangle(4, 2)
	if !strings.Contains(tiny.Lines[0].Path, "A1 1 ") {
		t.Errorf("tiny rectangle path %s, want radius 1", tiny.Lines[0].Path)
	}
}

func TestPathData(t *testing.T) {
	got := PathData([]Polygon{{{0, 0}, {1.005, 0}, {1, 2.5}}, {{-0.001, 3}, {4, 3}, {4, 4}}})
	if want := "M0 0L1 0L1 2.5ZM0 3L4 3L4 4Z"; got != want {
		t.Errorf("PathData = %q, want %q", got, want)
	}
}

func TestOffsetSteps(t *testing.T) {
	s := OffsetSteps()
	if len(s) != 11 || s[0] != 0 || s[4] != 2 || s[10] != 5 {
		t.Errorf("OffsetSteps = %v", s)
	}
}

// BenchmarkContour times a realistic job: a 50 mm design at 20 px/mm
// (1000 × 1000 mask) traced at all 11 offsets.
func BenchmarkContour(b *testing.B) {
	m := NewMask(1000, 1000)
	for y := range 1000 {
		for x := range 1000 {
			dx, dy := float64(x-500), float64(y-500)
			if dx*dx/(400*400)+dy*dy/(300*300) <= 1 || (x > 700 && x < 900 && y > 100 && y < 300) {
				m.Set(x, y, true)
			}
		}
	}
	for b.Loop() {
		if _, err := Contour(m, 20, EdgeTracer{Tolerance: 0.6, SmoothPasses: 2}); err != nil {
			b.Fatal(err)
		}
	}
}
