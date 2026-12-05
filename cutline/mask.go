// Package cutline turns artwork into cut paths: a binary mask of the
// artwork, grown by an offset with an exact distance transform, traced
// into outlines, then simplified and smoothed. Everything here is pure
// geometry with no I/O.
package cutline

import "fmt"

// Mask is a binary image: true where the artwork is.
type Mask struct {
	W, H int
	Pix  []bool
}

func NewMask(w, h int) Mask { return Mask{W: w, H: h, Pix: make([]bool, w*h)} }

// FromGray builds a mask from 8-bit grayscale pixels (such as an extracted
// alpha channel): pixels at or above threshold are artwork.
func FromGray(w, h int, gray []byte, threshold byte) (Mask, error) {
	if len(gray) != w*h {
		return Mask{}, fmt.Errorf("mask: got %d bytes for %dx%d", len(gray), w, h)
	}
	m := NewMask(w, h)
	for i, v := range gray {
		m.Pix[i] = v >= threshold
	}
	return m, nil
}

// At reports whether (x, y) is artwork. Outside the mask is never artwork.
func (m Mask) At(x, y int) bool {
	return x >= 0 && y >= 0 && x < m.W && y < m.H && m.Pix[y*m.W+x]
}

func (m Mask) Set(x, y int, v bool) { m.Pix[y*m.W+x] = v }

// Area counts artwork pixels.
func (m Mask) Area() int {
	n := 0
	for _, v := range m.Pix {
		if v {
			n++
		}
	}
	return n
}

func (m Mask) clone() Mask {
	return Mask{W: m.W, H: m.H, Pix: append([]bool(nil), m.Pix...)}
}

// FillHoles makes every background region that doesn't reach the edge of
// the mask into artwork, so only the outside edge is ever cut.
func FillHoles(m Mask) Mask {
	// Flood the background in from the edges, a row segment at a time: fill
	// the whole run of open pixels around a seed, then seed each run of
	// open pixels just above and below it. Filling by segment keeps the
	// stack small; pushing every pixel made it the slowest part of tracing.
	outside := make([]bool, len(m.Pix))
	open := func(i int) bool { return !m.Pix[i] && !outside[i] }
	stack := make([]int32, 0, 2*(m.W+m.H))
	seed := func(i int) {
		if open(i) {
			stack = append(stack, int32(i))
		}
	}
	for x := 0; x < m.W; x++ {
		seed(x)
		seed((m.H-1)*m.W + x)
	}
	for y := 0; y < m.H; y++ {
		seed(y * m.W)
		seed(y*m.W + m.W - 1)
	}
	for len(stack) > 0 {
		i := int(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		if outside[i] {
			continue
		}
		y := i / m.W
		l, r := i, i
		for l > y*m.W && open(l-1) {
			l--
		}
		for r < y*m.W+m.W-1 && open(r+1) {
			r++
		}
		for j := l; j <= r; j++ {
			outside[j] = true
		}
		for _, d := range [2]int{-m.W, m.W} {
			if (d < 0 && y == 0) || (d > 0 && y == m.H-1) {
				continue
			}
			inRun := false
			for j := l + d; j <= r+d; j++ {
				isOpen := open(j)
				if isOpen && !inRun {
					stack = append(stack, int32(j))
				}
				inRun = isOpen
			}
		}
	}
	out := NewMask(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = !outside[i]
	}
	return out
}

// RemoveSmall drops connected pieces of artwork (8-connected) smaller than
// minPixels, such as stray semi-transparent specks that would otherwise
// become tiny stickers of their own.
func RemoveSmall(m Mask, minPixels int) Mask {
	out := m.clone()
	seen := make([]bool, len(m.Pix))
	var component, stack []int
	for start := range m.Pix {
		if !m.Pix[start] || seen[start] {
			continue
		}
		component = component[:0]
		stack = append(stack[:0], start)
		seen[start] = true
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			component = append(component, i)
			x, y := i%m.W, i/m.W
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if (dx != 0 || dy != 0) && m.At(nx, ny) && !seen[ny*m.W+nx] {
						seen[ny*m.W+nx] = true
						stack = append(stack, ny*m.W+nx)
					}
				}
			}
		}
		if len(component) < minPixels {
			for _, i := range component {
				out.Pix[i] = false
			}
		}
	}
	return out
}
