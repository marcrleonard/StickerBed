package cutline

import "math"

type Point struct{ X, Y float64 }

// Polygon is a closed outline; the last point joins back to the first.
type Polygon []Point

// Vectorizer turns a filled mask into closed outlines, in pixel units with
// (0, 0) at the mask's top-left corner. It is an interface so the tracer
// can be swapped (for example for potrace) without touching callers.
type Vectorizer interface {
	Outlines(m Mask) []Polygon
}

// EdgeTracer follows pixel edges around each piece of artwork, then
// simplifies and smooths the staircase into a cuttable curve.
type EdgeTracer struct {
	// Tolerance is how far, in pixels, simplification may move the outline.
	Tolerance float64
	// SmoothPasses is the number of Chaikin corner-cutting passes.
	SmoothPasses int
}

func (t EdgeTracer) Outlines(m Mask) []Polygon {
	var out []Polygon
	for _, loop := range traceEdges(m) {
		p := midpoints(loop)
		p = Simplify(p, t.Tolerance)
		p = Smooth(p, t.SmoothPasses)
		if len(p) >= 3 {
			out = append(out, p)
		}
	}
	return out
}

// Directions in image coordinates (y points down).
const (
	right = iota
	down
	left
	up
)

var step = [4][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}

// traceEdges returns one loop per boundary with a point at every pixel
// corner along it (one-pixel steps, which midpoints relies on), going
// clockwise on screen with the artwork on the right-hand side. With holes
// filled, every loop is an outer outline. Pieces that touch only at a
// corner become separate loops, so outlines never pinch to a point.
func traceEdges(m Mask) []Polygon {
	// Each corner of the pixel grid can have a boundary edge leaving it in
	// each direction; out holds those as one bit per direction, and used
	// marks the ones already walked. Flat slices, not maps: this runs for
	// every offset of every upload and every sticker of an export, and map
	// lookups were most of its time.
	cw := m.W + 1
	out := make([]uint8, cw*(m.H+1))
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if !m.Pix[y*m.W+x] {
				continue
			}
			if y == 0 || !m.Pix[(y-1)*m.W+x] {
				out[y*cw+x] |= 1 << right
			}
			if x == m.W-1 || !m.Pix[y*m.W+x+1] {
				out[y*cw+x+1] |= 1 << down
			}
			if y == m.H-1 || !m.Pix[(y+1)*m.W+x] {
				out[(y+1)*cw+x+1] |= 1 << left
			}
			if x == 0 || !m.Pix[y*m.W+x-1] {
				out[(y+1)*cw+x] |= 1 << up
			}
		}
	}
	used := make([]uint8, len(out))
	var loops []Polygon
	// Walk corners, and the edges leaving each, in a fixed order so results
	// are deterministic.
	for y := 0; y <= m.H; y++ {
		for x := 0; x <= m.W; x++ {
			at := y*cw + x
			if out[at] == 0 {
				continue
			}
			for _, dir := range startOrder {
				if out[at]&(1<<dir) == 0 || used[at]&(1<<dir) != 0 {
					continue
				}
				var loop Polygon
				ex, ey, ed := x, y, dir
				for {
					used[ey*cw+ex] |= 1 << ed
					loop = append(loop, Point{float64(ex), float64(ey)})
					nx, ny := ex+step[ed][0], ey+step[ed][1]
					next, ok := chooseNext(out[ny*cw+nx], ed)
					if !ok || used[ny*cw+nx]&(1<<next) != 0 {
						break // back at the start
					}
					ex, ey, ed = nx, ny, next
				}
				loops = append(loops, loop)
			}
		}
	}
	return loops
}

// startOrder is the order in which the edges leaving one corner are taken
// as the start of a loop. It only matters where two pieces touch at a
// corner; it is fixed so the same mask always gives the same loops.
var startOrder = [4]int{left, up, down, right}

// chooseNext prefers a right turn, then straight on, then a left turn.
// Turning right at a corner where two pieces touch diagonally keeps them
// as separate outlines. The rule pairs every incoming edge with exactly
// one outgoing edge, so following it always comes back to the start.
func chooseNext(options uint8, dir int) (int, bool) {
	for _, want := range [3]int{(dir + 1) % 4, dir, (dir + 3) % 4} {
		if options&(1<<want) != 0 {
			return want, true
		}
	}
	return 0, false
}

func removeCollinear(p Polygon) Polygon {
	n := len(p)
	var out Polygon
	for i := range p {
		a, b, c := p[(i+n-1)%n], p[i], p[(i+1)%n]
		if (b.X-a.X)*(c.Y-b.Y)-(b.Y-a.Y)*(c.X-b.X) != 0 {
			out = append(out, b)
		}
	}
	return out
}

// midpoints replaces each corner with the midpoint of its incoming edge.
// On a pixel staircase this turns every step into a 45° diagonal, which
// is much closer to the real edge.
func midpoints(p Polygon) Polygon {
	n := len(p)
	out := make(Polygon, n)
	for i := range p {
		a, b := p[(i+n-1)%n], p[i]
		out[i] = Point{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
	}
	return out
}

// Simplify removes points that lie within tol of the line between their
// neighbors (Ramer–Douglas–Peucker, on a closed outline).
func Simplify(p Polygon, tol float64) Polygon {
	if len(p) < 4 || tol <= 0 {
		return p
	}
	// Split the loop at its first point and the point farthest from it.
	far, best := 0, -1.0
	for i, q := range p {
		if d := dist2(p[0], q); d > best {
			far, best = i, d
		}
	}
	a := rdp(append(Polygon{}, p[:far+1]...), tol)
	b := rdp(append(append(Polygon{}, p[far:]...), p[0]), tol)
	out := append(a[:len(a)-1], b[:len(b)-1]...)
	return out
}

func rdp(p Polygon, tol float64) Polygon {
	if len(p) < 3 {
		return p
	}
	first, last := p[0], p[len(p)-1]
	idx, maxD := 0, 0.0
	for i := 1; i < len(p)-1; i++ {
		if d := segDist(p[i], first, last); d > maxD {
			idx, maxD = i, d
		}
	}
	if maxD <= tol {
		return Polygon{first, last}
	}
	left := rdp(p[:idx+1], tol)
	right := rdp(p[idx:], tol)
	return append(left[:len(left)-1], right...)
}

// Smooth rounds corners with Chaikin's algorithm. Each pass replaces every
// edge with points at 1/4 and 3/4 along it, doubling the point count.
func Smooth(p Polygon, passes int) Polygon {
	for range passes {
		n := len(p)
		next := make(Polygon, 0, 2*n)
		for i := range p {
			a, b := p[i], p[(i+1)%n]
			next = append(next,
				Point{0.75*a.X + 0.25*b.X, 0.75*a.Y + 0.25*b.Y},
				Point{0.25*a.X + 0.75*b.X, 0.25*a.Y + 0.75*b.Y})
		}
		p = next
	}
	return p
}

func dist2(a, b Point) float64 { return (a.X-b.X)*(a.X-b.X) + (a.Y-b.Y)*(a.Y-b.Y) }

// segDist is the distance from p to the segment ab.
func segDist(p, a, b Point) float64 {
	l2 := dist2(a, b)
	if l2 == 0 {
		return math.Sqrt(dist2(p, a))
	}
	t := ((p.X-a.X)*(b.X-a.X) + (p.Y-a.Y)*(b.Y-a.Y)) / l2
	t = math.Max(0, math.Min(1, t))
	return math.Sqrt(dist2(p, Point{a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)}))
}

// Bounds returns the bounding box of all polygons as x, y, width, height.
func Bounds(polys []Polygon) (x, y, w, h float64) {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range polys {
		for _, q := range p {
			minX, minY = math.Min(minX, q.X), math.Min(minY, q.Y)
			maxX, maxY = math.Max(maxX, q.X), math.Max(maxY, q.Y)
		}
	}
	if math.IsInf(minX, 1) {
		return 0, 0, 0, 0
	}
	return minX, minY, maxX - minX, maxY - minY
}
