package bgremove

import (
	"errors"
	"testing"
)

func TestTensor(t *testing.T) {
	rgb := make([]byte, Size*Size*3)
	rgb[0], rgb[1], rgb[2] = 200, 100, 0 // the brightest value, 200, scales to 1
	got := tensor(rgb)
	plane := Size * Size
	want := [3]float32{(1 - mean[0]) / std[0], (0.5 - mean[1]) / std[1], (0 - mean[2]) / std[2]}
	for c := range want {
		if d := got[c*plane] - want[c]; d > 1e-5 || d < -1e-5 {
			t.Errorf("channel %d = %v, want %v", c, got[c*plane], want[c])
		}
	}
}

func TestMaskBytes(t *testing.T) {
	tests := []struct {
		name string
		in   []float32
		want []byte
	}{
		{"stretched to the full range", []float32{1, 2, 3}, []byte{0, 128, 255}},
		{"flat output means no subject", []float32{0.5, 0.5}, []byte{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskBytes(tt.in)
			if string(got) != string(tt.want) {
				t.Errorf("maskBytes(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestMaskWrongSize(t *testing.T) {
	if _, err := Mask(make([]byte, 10)); err == nil {
		t.Error("Mask accepted a picture of the wrong size")
	}
}

// A dark disc on a light background: the model should mark the disc as
// the subject and the corners as background.
func TestMaskFindsSubject(t *testing.T) {
	rgb := make([]byte, Size*Size*3)
	const c, r = Size / 2, Size / 4
	for y := 0; y < Size; y++ {
		for x := 0; x < Size; x++ {
			px := [3]byte{235, 235, 225}
			if (x-c)*(x-c)+(y-c)*(y-c) < r*r {
				px = [3]byte{190, 40, 50}
			}
			copy(rgb[(y*Size+x)*3:], px[:])
		}
	}
	mask, err := Mask(rgb)
	if errors.Is(err, ErrUnavailable) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := mask[c*Size+c]; got < 200 {
		t.Errorf("center of the disc = %d, want subject (at least 200)", got)
	}
	for _, i := range []int{0, Size - 1, Size * (Size - 1), Size*Size - 1} {
		if mask[i] > 50 {
			t.Errorf("corner %d = %d, want background (at most 50)", i, mask[i])
		}
	}
}
