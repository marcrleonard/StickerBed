package processing

import (
	"image"
	"math"
)

// primariesP3 is the color primaries code (ITU-T H.273) for Display P3,
// which iPhones record their HEIC photos in.
const primariesP3 = 12

// p3ToSRGB converts a Display P3 picture's colors to sRGB in place. Both
// use the sRGB transfer curve, so the work is decoding it, mixing the
// linear values with the matrix between the two sets of primaries, and
// encoding it again. Colors outside sRGB are clipped.
func p3ToSRGB(m *image.NRGBA) {
	// Linear Display P3 to linear sRGB, both with a D65 white.
	mat := [3][3]float64{
		{1.2249401, -0.2249404, 0},
		{-0.0420569, 1.0420571, 0},
		{-0.0196376, -0.0786361, 1.0982735},
	}
	var toLinear [256]float64
	for i := range toLinear {
		toLinear[i] = srgbToLinear(float64(i) / 255)
	}
	const steps = 4096
	var fromLinear [steps + 1]byte
	for i := range fromLinear {
		fromLinear[i] = byte(math.Round(255 * linearToSRGB(float64(i)/steps)))
	}
	enc := func(v float64) byte { return fromLinear[int(math.Round(min(max(v, 0), 1)*steps))] }
	for i := 0; i+3 < len(m.Pix); i += 4 {
		r, g, b := toLinear[m.Pix[i]], toLinear[m.Pix[i+1]], toLinear[m.Pix[i+2]]
		m.Pix[i] = enc(mat[0][0]*r + mat[0][1]*g + mat[0][2]*b)
		m.Pix[i+1] = enc(mat[1][0]*r + mat[1][1]*g + mat[1][2]*b)
		m.Pix[i+2] = enc(mat[2][0]*r + mat[2][1]*g + mat[2][2]*b)
	}
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}
