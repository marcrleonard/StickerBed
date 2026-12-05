// Package bgremove finds the subject of a picture with the U²-Netp
// salient-object model, so its background can be made transparent. The
// model runs on the CPU through ONNX Runtime's C API (see onnx.go, built
// with the "onnx" tag); there is no Python and no separate service.
//
// The model file comes from the rembg project's release of the U²-Net
// authors' weights (Apache-2.0):
// https://github.com/danielgatis/rembg/releases/download/v0.0.0/u2netp.onnx
// SHA-256 309c8469258dda742793dce0ebea8e6dd393174f89934733ecc8b14c76f4ddd8
package bgremove

import (
	"errors"
	"fmt"
)

// Size is the width and height of the picture the model looks at and of
// the mask it returns.
const Size = 320

// ErrUnavailable means the program was built without the "onnx" build tag,
// so the model can't run. The Docker images build with it; a plain
// `go build` or `go test` on a machine without ONNX Runtime does not.
var ErrUnavailable = errors.New("background removal is not available in this build")

// The color statistics the model was trained with (ImageNet), per channel.
var (
	mean = [3]float32{0.485, 0.456, 0.406}
	std  = [3]float32{0.229, 0.224, 0.225}
)

// Mask takes a Size×Size picture as RGB bytes, row by row, and returns a
// Size×Size mask with one byte per pixel: 255 for the subject, 0 for the
// background, in between along soft edges.
func Mask(rgb []byte) ([]byte, error) {
	if len(rgb) != Size*Size*3 {
		return nil, fmt.Errorf("bgremove: got %d bytes, want %d", len(rgb), Size*Size*3)
	}
	out, err := infer(tensor(rgb))
	if err != nil {
		return nil, err
	}
	return maskBytes(out), nil
}

// tensor lays the picture out the way the model expects: three planes
// (red, green, blue), scaled by the brightest value and normalized.
func tensor(rgb []byte) []float32 {
	peak := byte(1)
	for _, v := range rgb {
		peak = max(peak, v)
	}
	plane := Size * Size
	t := make([]float32, 3*plane)
	for i := 0; i < plane; i++ {
		for c := 0; c < 3; c++ {
			t[c*plane+i] = (float32(rgb[i*3+c])/float32(peak) - mean[c]) / std[c]
		}
	}
	return t
}

// maskBytes stretches the model's output to the full 0..255 range.
func maskBytes(pred []float32) []byte {
	lo, hi := pred[0], pred[0]
	for _, v := range pred {
		lo, hi = min(lo, v), max(hi, v)
	}
	out := make([]byte, len(pred))
	if hi-lo < 1e-6 {
		return out
	}
	for i, v := range pred {
		out[i] = byte((v-lo)/(hi-lo)*255 + 0.5)
	}
	return out
}
