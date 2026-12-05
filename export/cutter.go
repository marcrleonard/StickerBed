package export

import (
	"math"
	"strings"

	"github.com/marcrleonard/stickerbed/cutline"
)

// The cut lines of an export as plain points, stored beside the PNG and
// SVG. The builder sends them to a Silhouette cutter straight from the
// browser (static/js/silhouette.js), which needs points, not curves.

const cutterFileName = "cuts.json"

// flattenTolMM is how far a flattened arc may stray from the true curve.
// The cutter's own step is 0.05 mm.
const flattenTolMM = 0.02

// cutterFile is the JSON the browser reads.
type cutterFile struct {
	Version  int     `json:"version"`
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
	// Paths are the cut lines, one closed loop each, as [x, y] points in
	// mm from the top-left corner of the sheet.
	Paths [][][2]float64 `json:"paths"`
	// Raster lists the PNG and JPEG stickers and how much they are
	// enlarged, so the print-and-cut page can warn when one prints past
	// its pixels, there or once the sheet is scaled up. Added later:
	// older files have none.
	Raster []rasterSticker `json:"raster"`
}

type rasterSticker struct {
	Title string `json:"title"`
	// Enlarged is the sticker's printed width over the widest it prints
	// at full resolution: above 1, its pixels are stretched.
	Enlarged float64 `json:"enlarged"`
}

// rasterStickers lists the pieces with a PNG or JPEG design.
func rasterStickers(pieces []piece) []rasterSticker {
	out := []rasterSticker{}
	for _, p := range pieces {
		if p.Enlarged > 0 {
			out = append(out, rasterSticker{Title: p.Title, Enlarged: math.Round(p.Enlarged*1000) / 1000})
		}
	}
	return out
}

// cutterKey is where an export's cut points are stored: beside its PNG.
// It has no column of its own, so adding it needed no schema change.
func (e Export) cutterKey() string {
	if !strings.HasSuffix(e.PNGKey, "sheet.png") {
		return ""
	}
	return strings.TrimSuffix(e.PNGKey, "sheet.png") + cutterFileName
}

// cutterTolMM is how far a point may be from the line between its
// neighbors and still be dropped: the cutter's own step. Traced cut lines
// have a point every few hundredths of a millimeter, far more than the
// cutter can use, and each one is a command it has to be sent.
const cutterTolMM = 0.05

// cutterPaths returns every piece's cut line as closed loops of points on
// the sheet, in the order the pieces are given.
func cutterPaths(pieces []piece) [][][2]float64 {
	paths := [][][2]float64{}
	for _, p := range pieces {
		a := p.RotationDeg * math.Pi / 180
		cos, sin := math.Cos(a), math.Sin(a)
		for _, loop := range flattenPath(p.Cut, flattenTolMM) {
			poly := make(cutline.Polygon, 0, len(loop))
			for _, pt := range loop {
				// The path's origin is the artwork's top-left corner; the
				// piece turns about its center.
				lx, ly := pt[0]-p.W/2, pt[1]-p.H/2
				q := cutline.Point{X: p.CX + lx*cos - ly*sin, Y: p.CY + lx*sin + ly*cos}
				if len(poly) == 0 || q != poly[len(poly)-1] {
					poly = append(poly, q)
				}
			}
			// A polygon joins its last point to its first by itself.
			if len(poly) > 1 && poly[0] == poly[len(poly)-1] {
				poly = poly[:len(poly)-1]
			}
			poly = cutline.Simplify(poly, cutterTolMM)
			if len(poly) < 3 {
				continue
			}
			out := make([][2]float64, 0, len(poly)+1)
			for _, q := range poly {
				out = append(out, [2]float64{round2(q.X), round2(q.Y)})
			}
			paths = append(paths, append(out, out[0]))
		}
	}
	return paths
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// flattenPath turns SVG path data (M, L, H, V, A and Z, absolute, as
// written by cutline and pillPath) into loops of points, with arcs
// replaced by short straight lines no further than tol from the curve.
// A loop ended with Z is closed by repeating its first point.
func flattenPath(d string, tol float64) [][][2]float64 {
	var loops [][][2]float64
	var cur [][2]float64
	var x, y float64
	end := func() {
		if len(cur) > 1 {
			loops = append(loops, cur)
		}
		cur = nil
	}
	add := func(nx, ny float64) {
		x, y = nx, ny
		cur = append(cur, [2]float64{x, y})
	}
	for _, c := range pathCommands(d) {
		switch c.cmd {
		case 'M':
			end()
			for i := 0; i+1 < len(c.nums); i += 2 {
				add(c.nums[i], c.nums[i+1])
			}
		case 'L':
			for i := 0; i+1 < len(c.nums); i += 2 {
				add(c.nums[i], c.nums[i+1])
			}
		case 'H':
			for _, v := range c.nums {
				add(v, y)
			}
		case 'V':
			for _, v := range c.nums {
				add(x, v)
			}
		case 'A':
			for i := 0; i+6 < len(c.nums); i += 7 {
				n := c.nums[i : i+7]
				for _, p := range arcPoints(x, y, n[0], n[1], n[2], n[3] != 0, n[4] != 0, n[5], n[6], tol) {
					add(p[0], p[1])
				}
			}
		case 'Z':
			if len(cur) > 0 {
				add(cur[0][0], cur[0][1])
			}
			end()
		}
	}
	end()
	return loops
}

// arcPoints returns points along an SVG elliptical arc from (x0, y0) to
// (x1, y1), not including the start and ending exactly on the end. The
// math is the endpoint-to-center conversion from the SVG specification
// (implementation notes, "Conversion from endpoint to center
// parameterization").
func arcPoints(x0, y0, rx, ry, rotDeg float64, large, sweep bool, x1, y1, tol float64) [][2]float64 {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || (x0 == x1 && y0 == y1) {
		return [][2]float64{{x1, y1}}
	}
	phi := rotDeg * math.Pi / 180
	cosP, sinP := math.Cos(phi), math.Sin(phi)
	// Step 1: the start point in the ellipse's own axes, about the midpoint.
	dx, dy := (x0-x1)/2, (y0-y1)/2
	xp, yp := cosP*dx+sinP*dy, -sinP*dx+cosP*dy
	// Radii too small to reach are scaled up until they do.
	if l := xp*xp/(rx*rx) + yp*yp/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	// Step 2: the center in those axes.
	num := rx*rx*ry*ry - rx*rx*yp*yp - ry*ry*xp*xp
	den := rx*rx*yp*yp + ry*ry*xp*xp
	k := math.Sqrt(math.Max(0, num/den))
	if large == sweep {
		k = -k
	}
	cxp, cyp := k*rx*yp/ry, -k*ry*xp/rx
	// Step 3: the center on the page.
	cx, cy := cosP*cxp-sinP*cyp+(x0+x1)/2, sinP*cxp+cosP*cyp+(y0+y1)/2
	// Step 4: the start angle and how far the arc turns.
	t0 := math.Atan2((yp-cyp)/ry, (xp-cxp)/rx)
	t1 := math.Atan2((-yp-cyp)/ry, (-xp-cxp)/rx)
	dt := t1 - t0
	if sweep && dt < 0 {
		dt += 2 * math.Pi
	} else if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	}
	// A chord across an angle a of a circle of radius r sags r(1-cos(a/2)).
	r := math.Max(rx, ry)
	step := math.Pi / 2
	if tol < r {
		step = 2 * math.Acos(1-tol/r)
	}
	n := int(math.Ceil(math.Abs(dt) / step))
	pts := make([][2]float64, 0, n)
	for i := 1; i < n; i++ {
		t := t0 + dt*float64(i)/float64(n)
		ex, ey := rx*math.Cos(t), ry*math.Sin(t)
		pts = append(pts, [2]float64{cx + cosP*ex - sinP*ey, cy + sinP*ex + cosP*ey})
	}
	return append(pts, [2]float64{x1, y1})
}
