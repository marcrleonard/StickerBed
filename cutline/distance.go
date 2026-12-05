package cutline

import "math"

// Field holds, for every pixel of a padded grid around a mask, the squared
// Euclidean distance to the nearest artwork pixel. Growing the artwork by r
// pixels is then just "distance <= r", exactly and for any r up to Pad.
type Field struct {
	W, H int // padded size
	Pad  int // pixels added on each side of the mask
	D2   []float64
}

const inf = 1e20

// DistanceField computes the exact Euclidean distance transform of m
// (Felzenszwalb and Huttenlocher), padded by pad pixels on every side.
func DistanceField(m Mask, pad int) Field {
	w, h := m.W+2*pad, m.H+2*pad
	f := Field{W: w, H: h, Pad: pad, D2: make([]float64, w*h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if m.At(x-pad, y-pad) {
				f.D2[y*w+x] = 0
			} else {
				f.D2[y*w+x] = inf
			}
		}
	}
	n := max(w, h)
	in := make([]float64, n)
	out := make([]float64, n)
	v := make([]int, n)
	z := make([]float64, n+1)
	for x := 0; x < w; x++ { // columns
		for y := 0; y < h; y++ {
			in[y] = f.D2[y*w+x]
		}
		edt1D(in[:h], out[:h], v, z)
		for y := 0; y < h; y++ {
			f.D2[y*w+x] = out[y]
		}
	}
	for y := 0; y < h; y++ { // rows
		row := f.D2[y*w : (y+1)*w]
		copy(in, row)
		edt1D(in[:w], out[:w], v, z)
		copy(row, out[:w])
	}
	return f
}

// edt1D is the one-dimensional squared distance transform: the lower
// envelope of parabolas rooted at each sample.
func edt1D(f, d []float64, v []int, z []float64) {
	n := len(f)
	k := 0
	v[0] = 0
	z[0] = math.Inf(-1)
	z[1] = math.Inf(1)
	for q := 1; q < n; q++ {
		s := intersect(f, q, v[k])
		for s <= z[k] {
			k--
			s = intersect(f, q, v[k])
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = math.Inf(1)
	}
	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		dq := float64(q - v[k])
		d[q] = dq*dq + f[v[k]]
	}
}

func intersect(f []float64, q, p int) float64 {
	fq, fp := float64(q), float64(p)
	return ((f[q] + fq*fq) - (f[p] + fp*fp)) / (2*fq - 2*fp)
}

// Grow returns the padded mask of pixels within r pixels of the artwork.
func (f Field) Grow(r float64) Mask {
	m := NewMask(f.W, f.H)
	r2 := r * r
	for i, d := range f.D2 {
		m.Pix[i] = d <= r2
	}
	return m
}
