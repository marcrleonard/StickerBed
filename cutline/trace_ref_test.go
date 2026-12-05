package cutline

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// traceEdgesRef is the tracer as first written, with maps. It is kept as
// the reference the faster traceEdges is checked against.
func traceEdgesRef(m Mask) []Polygon {
	type edge struct{ x, y, dir int }
	out := map[[2]int][]edge{}
	add := func(x, y, dir int) {
		k := [2]int{x, y}
		out[k] = append(out[k], edge{x, y, dir})
	}
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if !m.At(x, y) {
				continue
			}
			if !m.At(x, y-1) {
				add(x, y, right)
			}
			if !m.At(x+1, y) {
				add(x+1, y, down)
			}
			if !m.At(x, y+1) {
				add(x+1, y+1, left)
			}
			if !m.At(x-1, y) {
				add(x, y+1, up)
			}
		}
	}
	next := func(options []edge, dir int) (edge, bool) {
		for _, want := range []int{(dir + 1) % 4, dir, (dir + 3) % 4} {
			for _, o := range options {
				if o.dir == want {
					return o, true
				}
			}
		}
		return edge{}, false
	}
	used := map[edge]bool{}
	var loops []Polygon
	for y := 0; y <= m.H; y++ {
		for x := 0; x <= m.W; x++ {
			for _, start := range out[[2]int{x, y}] {
				if used[start] {
					continue
				}
				var loop Polygon
				e := start
				for {
					used[e] = true
					loop = append(loop, Point{float64(e.x), float64(e.y)})
					n, ok := next(out[[2]int{e.x + step[e.dir][0], e.y + step[e.dir][1]}], e.dir)
					if !ok || used[n] {
						break
					}
					e = n
				}
				loops = append(loops, loop)
			}
		}
	}
	return loops
}

func TestTraceEdgesMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	// Random masks at several densities have every awkward case: specks,
	// holes, pieces touching at corners, artwork on the mask's edge.
	for trial := 0; trial < 300; trial++ {
		w, h := 1+rng.IntN(24), 1+rng.IntN(24)
		m := NewMask(w, h)
		density := []float64{0.15, 0.5, 0.85}[trial%3]
		for i := range m.Pix {
			m.Pix[i] = rng.Float64() < density
		}
		got, want := traceEdges(m), traceEdgesRef(m)
		if !slices.EqualFunc(got, want, func(a, b Polygon) bool { return slices.Equal(a, b) }) {
			t.Fatalf("trial %d (%dx%d): %d loops, reference has %d, or their points differ", trial, w, h, len(got), len(want))
		}
	}
}

// fillHolesRef is FillHoles as first written, one pixel at a time.
func fillHolesRef(m Mask) Mask {
	outside := make([]bool, len(m.Pix))
	var stack []int
	push := func(x, y int) {
		i := y*m.W + x
		if !m.Pix[i] && !outside[i] {
			outside[i] = true
			stack = append(stack, i)
		}
	}
	for x := 0; x < m.W; x++ {
		push(x, 0)
		push(x, m.H-1)
	}
	for y := 0; y < m.H; y++ {
		push(0, y)
		push(m.W-1, y)
	}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x, y := i%m.W, i/m.W
		if x > 0 {
			push(x-1, y)
		}
		if x < m.W-1 {
			push(x+1, y)
		}
		if y > 0 {
			push(x, y-1)
		}
		if y < m.H-1 {
			push(x, y+1)
		}
	}
	out := NewMask(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = !outside[i]
	}
	return out
}

func TestFillHolesMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 5))
	for trial := 0; trial < 300; trial++ {
		w, h := 1+rng.IntN(40), 1+rng.IntN(40)
		m := NewMask(w, h)
		density := []float64{0.2, 0.45, 0.6, 0.8}[trial%4]
		for i := range m.Pix {
			m.Pix[i] = rng.Float64() < density
		}
		if got, want := FillHoles(m), fillHolesRef(m); !slices.Equal(got.Pix, want.Pix) {
			t.Fatalf("trial %d (%dx%d): filled mask differs from the reference", trial, w, h)
		}
	}
}
