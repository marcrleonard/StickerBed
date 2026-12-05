package cutline

import (
	"math"
	"strings"
	"testing"
)

func TestValidPreset(t *testing.T) {
	for s, want := range map[string]bool{"circle": true, "square": true, "rectangle": true, "": false, "contour": false, "Circle": false} {
		if got := ValidPreset(s); got != want {
			t.Errorf("ValidPreset(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestArtRadius(t *testing.T) {
	disc := NewMask(100, 100)
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			if (x-50)*(x-50)+(y-50)*(y-50) < 40*40 {
				disc.Set(x, y, true)
			}
		}
	}
	full := NewMask(200, 100)
	for i := range full.Pix {
		full.Pix[i] = true
	}
	corner := NewMask(100, 100)
	corner.Set(0, 0, true)
	tests := []struct {
		name string
		mask Mask
		want float64
	}{
		{"a disc of radius 40 in a 100 px canvas", disc, 0.40},
		{"artwork filling a 2:1 canvas reaches its corners", full, RectRadius(0.5)},
		{"one pixel in a corner", corner, RectRadius(1)},
		{"nothing visible", NewMask(50, 50), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// It measures to each pixel's far corner, so it runs up to about
			// a pixel and a half over: 0.015 of this 100 px canvas.
			if got := ArtRadius(tt.mask); got < tt.want-0.001 || got > tt.want+0.015 {
				t.Errorf("ArtRadius = %.4f, want about %.4f", got, tt.want)
			}
		})
	}
}

func TestPresetBox(t *testing.T) {
	tests := []struct {
		shape             string
		w, h, radius, off float64
		wantW, wantH      float64
	}{
		{PresetRectangle, 60, 40, 0.5, 2, 64, 44},
		{PresetSquare, 60, 40, 0.5, 2, 64, 64},
		{PresetSquare, 30, 50, 0.5, 0, 50, 50},
		{PresetCircle, 60, 40, 0.5, 2, 64, 64}, // radius 0.5 × 60 + 2
		{PresetCircle, 60, 40, 0.6, 0, 72, 72},
	}
	for _, tt := range tests {
		if w, h := PresetBox(tt.shape, tt.w, tt.h, tt.radius, tt.off); math.Abs(w-tt.wantW) > 1e-9 || math.Abs(h-tt.wantH) > 1e-9 {
			t.Errorf("PresetBox(%s, %v×%v, radius %v, offset %v) = %v×%v, want %v×%v", tt.shape, tt.w, tt.h, tt.radius, tt.off, w, h, tt.wantW, tt.wantH)
		}
	}
}

func TestPresetPath(t *testing.T) {
	if got, want := PresetPath(PresetRectangle, 60, 40, 0.5, 2), RoundedRect(60, 40, 2); got != want {
		t.Errorf("rectangle = %q, want RoundedRect's %q", got, want)
	}
	// A 60×40 canvas: the square is 60 + 2×2 on each side, centered, so it
	// starts 12 above the canvas, with 5 mm corners.
	if got, want := PresetPath(PresetSquare, 60, 40, 0.5, 2), "M3 -12H57A5 5 0 0 1 62 -7V47A5 5 0 0 1 57 52H3A5 5 0 0 1 -2 47V-7A5 5 0 0 1 3 -12Z"; got != want {
		t.Errorf("square = %q, want %q", got, want)
	}
	circle := PresetPath(PresetCircle, 60, 40, 0.5, 2) // center 30,20, radius 32
	if !strings.HasPrefix(circle, "M62 20A32 32 0 0 1 ") || !strings.HasSuffix(circle, " 62 20Z") {
		t.Errorf("circle = %.60s…, want it to start and end at 62,20 with radius 32", circle)
	}
	// A negative offset shrinks the shape inside the canvas, for the inner
	// edge of a wide outline: here 4 mm in, with square corners left.
	if got, want := PresetPath(PresetRectangle, 60, 40, 0.5, -4), "M4 4H56A0 0 0 0 1 56 4V36A0 0 0 0 1 56 36H4A0 0 0 0 1 4 36V4A0 0 0 0 1 4 4Z"; got != want {
		t.Errorf("rectangle shrunk by 4 = %q, want %q", got, want)
	}
	if got := PresetPath(PresetCircle, 60, 40, 0.5, -10); !strings.HasPrefix(got, "M50 20A20 20 ") {
		t.Errorf("circle shrunk by 10 = %.30s…, want radius 20", got)
	}
	for _, shape := range []string{PresetCircle, PresetSquare, PresetRectangle} {
		if got := PresetPath(shape, 60, 40, 0.5, -40); got != "" {
			t.Errorf("%s shrunk to nothing = %q, want an empty path", shape, got)
		}
	}
	if n := strings.Count(circle, "A"); n != circleSegments {
		t.Errorf("circle has %d arcs, want %d", n, circleSegments)
	}
}
