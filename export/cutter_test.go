package export

import (
	"fmt"
	"math"
	"testing"
)

func TestFlattenPath(t *testing.T) {
	// Straight commands keep their points, and Z closes the loop.
	got := flattenPath("M1 2L3 -4.5ZM10 0H20V5Z", 0.02)
	want := [][][2]float64{
		{{1, 2}, {3, -4.5}, {1, 2}},
		{{10, 0}, {20, 0}, {20, 5}, {10, 0}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d loops, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if len(got[i]) != len(want[i]) {
			t.Fatalf("loop %d = %v, want %v", i, got[i], want[i])
		}
		for j := range want[i] {
			if got[i][j] != want[i][j] {
				t.Errorf("loop %d point %d = %v, want %v", i, j, got[i][j], want[i][j])
			}
		}
	}
}

// Every point of a flattened arc must lie on the circle, and the points
// must be close enough together that the straight lines between them stay
// within the tolerance.
func TestFlattenArcs(t *testing.T) {
	const tol = 0.02
	tests := []struct {
		name     string
		d        string
		cx, cy   float64
		r        float64
		turnsDeg float64 // total angle the path's arcs cover
	}{
		{"quarter turn clockwise", "M10 0A10 10 0 0 1 0 10", 0, 0, 10, 90},
		{"quarter turn the other way", "M10 0A10 10 0 0 0 0 -10", 0, 0, 10, 90},
		{"three quarters, the long way", "M10 0A10 10 0 1 1 0 -10", 0, 0, 10, 270},
		{"a full circle in two arcs", "M30 20A10 10 0 0 1 10 20A10 10 0 0 1 30 20Z", 20, 20, 10, 360},
		{"a pill's end cap", pillPath(40, 10, 0), 35, 5, 5, 0},
	}
	for _, tt := range tests {
		loops := flattenPath(tt.d, tol)
		if len(loops) != 1 {
			t.Errorf("%s: %d loops, want 1", tt.name, len(loops))
			continue
		}
		pts := loops[0]
		turned := 0.0
		for i, p := range pts {
			onArc := math.Abs(math.Hypot(p[0]-tt.cx, p[1]-tt.cy)-tt.r) < 1e-6
			if tt.turnsDeg > 0 && !onArc {
				t.Errorf("%s: point %d %v is off the circle", tt.name, i, p)
			}
			if i == 0 {
				continue
			}
			q := pts[i-1]
			if chord := math.Hypot(p[0]-q[0], p[1]-q[1]); onArc && chord > 0 {
				// The sag of a chord of length c on a circle of radius r.
				if sag := tt.r - math.Sqrt(tt.r*tt.r-chord*chord/4); sag > tol+1e-9 && tt.turnsDeg > 0 {
					t.Errorf("%s: the line to point %d strays %.4f mm from the arc", tt.name, i, sag)
				}
				turned += 2 * math.Asin(chord/(2*tt.r)) * 180 / math.Pi
			}
		}
		if tt.turnsDeg > 0 && math.Abs(turned-tt.turnsDeg) > 0.01 {
			t.Errorf("%s: turned %.2f degrees, want %v", tt.name, turned, tt.turnsDeg)
		}
	}
	// The pill: both end caps bulge out to the full width.
	minX, maxX := math.Inf(1), math.Inf(-1)
	for _, p := range flattenPath(pillPath(40, 10, 0), tol)[0] {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
	}
	if math.Abs(minX) > 0.01 || math.Abs(maxX-40) > 0.01 {
		t.Errorf("pill spans x %.3f to %.3f, want 0 to 40", minX, maxX)
	}
}

func TestCutterPaths(t *testing.T) {
	// A 10 × 20 sticker centered at (50, 60), cut along its edge.
	p := piece{CX: 50, CY: 60, W: 10, H: 20, Cut: "M0 0H10V20H0Z"}
	got := cutterPaths([]piece{p})
	want := [][2]float64{{45, 50}, {55, 50}, {55, 70}, {45, 70}, {45, 50}}
	if len(got) != 1 || len(got[0]) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[0][i] != want[i] {
			t.Errorf("point %d = %v, want %v", i, got[0][i], want[i])
		}
	}
	// Turned a quarter turn about its center, it is 20 wide and 10 tall.
	p.RotationDeg = 90
	got = cutterPaths([]piece{p})
	want = [][2]float64{{60, 55}, {60, 65}, {40, 65}, {40, 55}, {60, 55}}
	for i := range want {
		if got[0][i] != want[i] {
			t.Errorf("rotated point %d = %v, want %v", i, got[0][i], want[i])
		}
	}
	// A circle drawn with far more points than the cutter can use is
	// thinned, without moving the line by more than the cutter's step.
	dense := "M30 20"
	for i := 1; i <= 2000; i++ {
		a := 2 * math.Pi * float64(i) / 2000
		dense += fmt.Sprintf("L%.4f %.4f", 20+10*math.Cos(a), 20+10*math.Sin(a))
	}
	thin := cutterPaths([]piece{{CX: 20, CY: 20, W: 40, H: 40, Cut: dense + "Z"}})
	if len(thin) != 1 || len(thin[0]) > 120 || len(thin[0]) < 20 {
		t.Fatalf("a 2000-point circle became %d points; want a few dozen", len(thin[0]))
	}
	for i, q := range thin[0] {
		if d := math.Abs(math.Hypot(q[0]-20, q[1]-20) - 10); d > 0.02 {
			t.Errorf("thinned point %d is %.3f mm off the circle", i, d)
		}
	}
	if thin[0][0] != thin[0][len(thin[0])-1] {
		t.Error("the thinned loop should end where it starts")
	}
	if (Export{PNGKey: "sheets/3/exports/9/sheet.png"}).cutterKey() != "sheets/3/exports/9/cuts.json" {
		t.Error("cutter key should sit beside the PNG")
	}
	if (Export{}).cutterKey() != "" {
		t.Error("an export with no PNG has no cutter file")
	}
}
