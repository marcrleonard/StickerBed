package processing

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os/exec"
	"testing"

	"github.com/marcrleonard/stickerbed/bgremove"
)

func TestHasSubject(t *testing.T) {
	fill := func(kept int) []byte {
		m := make([]byte, 1000)
		for i := range kept {
			m[i] = 255
		}
		return m
	}
	tests := []struct {
		name string
		kept int
		want bool
	}{
		{"nothing kept", 0, false},
		{"a speck", 5, false},
		{"a small subject", 20, true},
		{"most of the picture", 900, true},
		{"everything kept", 1000, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasSubject(fill(tt.kept)); got != tt.want {
				t.Errorf("hasSubject with %d of 1000 kept = %v, want %v", tt.kept, got, tt.want)
			}
		})
	}
}

func TestSubjectBox(t *testing.T) {
	// A 10×10 mask for a 200×100 picture: each cell is 20×10 pixels.
	mask := func(cells ...[2]int) []byte {
		m := make([]byte, 100)
		for _, c := range cells {
			m[c[1]*10+c[0]] = 255
		}
		return m
	}
	faint := mask([2]int{5, 5})
	faint[0] = 20 // haze in the corner, below the 10% floor
	tests := []struct {
		name string
		mask []byte
		want [4]int
	}{
		// Cells 4..5 by 4..5: pixels 80..120 by 40..60, margin 3% of 40 = 1.2.
		{"subject in the middle", mask([2]int{4, 4}, [2]int{5, 5}), [4]int{78, 38, 122, 62}},
		{"margin stops at the edge", mask([2]int{0, 0}, [2]int{9, 9}), [4]int{0, 0, 200, 100}},
		{"faint haze is ignored", faint, [4]int{99, 49, 121, 61}},
		{"empty mask keeps the whole picture", make([]byte, 100), [4]int{0, 0, 200, 100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x0, y0, x1, y1 := subjectBox(tt.mask, 10, 10, 200, 100)
			if got := [4]int{x0, y0, x1, y1}; got != tt.want {
				t.Errorf("subjectBox = %v, want %v", got, tt.want)
			}
		})
	}
}

// magickImage makes a test picture with ImageMagick.
func magickImage(t *testing.T, args ...string) []byte {
	t.Helper()
	out, err := exec.Command("magick", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRemoveBackground(t *testing.T) {
	needTools(t)
	ctx := context.Background()
	// A red disc in the middle of a 300×200 photo-like gradient.
	photo := magickImage(t, "-size", "300x200", "gradient:skyblue-seagreen",
		"-fill", "#dd3333", "-draw", "circle 150,100 150,40", "jpeg:-")
	out, err := RemoveBackground(ctx, photo, nil, false)
	if errors.Is(err, bgremove.ErrUnavailable) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("result is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 200 {
		t.Fatalf("result is %dx%d, want the original 300x200", b.Dx(), b.Dy())
	}
	alpha := func(x, y int) uint32 { _, _, _, a := img.At(x, y).RGBA(); return a >> 8 }
	if a := alpha(150, 100); a < 230 {
		t.Errorf("center of the disc has alpha %d, want opaque", a)
	}
	for _, p := range [][2]int{{3, 3}, {296, 3}, {3, 196}, {296, 196}} {
		if a := alpha(p[0], p[1]); a > 25 {
			t.Errorf("corner %v has alpha %d, want transparent", p, a)
		}
	}

	// Cropped, the picture shrinks to the disc (120 px across) plus a margin.
	cropped, err := RemoveBackground(ctx, photo, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	cimg, err := png.Decode(bytes.NewReader(cropped))
	if err != nil {
		t.Fatal(err)
	}
	if b := cimg.Bounds(); b.Dx() < 120 || b.Dx() > 150 || b.Dy() < 120 || b.Dy() > 150 {
		t.Errorf("cropped result is %dx%d, want about 130x130", b.Dx(), b.Dy())
	}

	flat := magickImage(t, "-size", "200x200", "xc:#88aacc", "png:-")
	if _, err := RemoveBackground(ctx, flat, nil, false); !errors.Is(err, ErrNoSubject) {
		t.Errorf("flat color: err = %v, want ErrNoSubject", err)
	}
}

// maskPNG encodes an edited mask: black, with alpha a(x, y).
func maskPNG(t *testing.T, w, h int, a func(x, y int) uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Pix[y*img.Stride+x*4+3] = a(x, y)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadMask(t *testing.T) {
	solid := func(x, y int) uint8 { return 255 }
	tests := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"same shape, smaller", maskPNG(t, 150, 100, solid), true},
		{"off by a pixel from rounding", maskPNG(t, 150, 101, solid), true},
		{"wrong proportions", maskPNG(t, 100, 100, solid), false},
		{"too big", maskPNG(t, MaxMaskSide+3, (MaxMaskSide+3)*2/3, solid), false},
		{"not a PNG", []byte("GIF89a"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mask, mw, mh, err := readMask(tt.data, 300, 200)
			if (err == nil) != tt.ok {
				t.Fatalf("readMask err = %v, want ok %v", err, tt.ok)
			}
			if err != nil && !errors.Is(err, ErrBadMask) {
				t.Errorf("err = %v, want ErrBadMask", err)
			}
			if err == nil && len(mask) != mw*mh {
				t.Errorf("mask has %d bytes for %dx%d", len(mask), mw, mh)
			}
		})
	}
}

func TestRemoveBackgroundWithEditedMask(t *testing.T) {
	// A 300×200 opaque picture. The mask, half its size, keeps a 50×50
	// square (pixels 100..200 by 50..150 of the picture) and nothing else.
	photo := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for i := range photo.Pix {
		photo.Pix[i] = 200
		if i%4 == 3 {
			photo.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, photo); err != nil {
		t.Fatal(err)
	}
	square := maskPNG(t, 150, 100, func(x, y int) uint8 {
		if x >= 50 && x < 100 && y >= 25 && y < 75 {
			return 255
		}
		return 0
	})
	ctx := context.Background()

	out, err := RemoveBackground(ctx, buf.Bytes(), square, false)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 200 {
		t.Fatalf("result is %dx%d, want 300x200", b.Dx(), b.Dy())
	}
	alpha := func(x, y int) uint32 { _, _, _, a := img.At(x, y).RGBA(); return a >> 8 }
	if a := alpha(150, 100); a != 255 {
		t.Errorf("kept square has alpha %d, want 255", a)
	}
	if a := alpha(20, 20); a != 0 {
		t.Errorf("erased corner has alpha %d, want 0", a)
	}

	// Cropped: the 100 px square plus a 3 px margin a side.
	cropped, err := RemoveBackground(ctx, buf.Bytes(), square, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(cropped))
	if err != nil || cfg.Width != 106 || cfg.Height != 106 {
		t.Errorf("cropped result is %dx%d (%v), want 106x106", cfg.Width, cfg.Height, err)
	}

	erased := maskPNG(t, 150, 100, func(x, y int) uint8 { return 0 })
	if _, err := RemoveBackground(ctx, buf.Bytes(), erased, false); !errors.Is(err, ErrNoSubject) {
		t.Errorf("everything erased: err = %v, want ErrNoSubject", err)
	}
	// Keeping everything is a choice the person may make.
	kept := maskPNG(t, 150, 100, func(x, y int) uint8 { return 255 })
	if _, err := RemoveBackground(ctx, buf.Bytes(), kept, false); err != nil {
		t.Errorf("everything kept: err = %v", err)
	}
	if _, err := RemoveBackground(ctx, buf.Bytes(), maskPNG(t, 100, 100, func(x, y int) uint8 { return 255 }), false); !errors.Is(err, ErrBadMask) {
		t.Errorf("square mask on a 3:2 picture: err = %v, want ErrBadMask", err)
	}
}

func TestSubjectMask(t *testing.T) {
	needTools(t)
	photo := magickImage(t, "-size", "300x200", "gradient:skyblue-seagreen",
		"-fill", "#dd3333", "-draw", "circle 150,100 150,40", "jpeg:-")
	out, err := SubjectMask(context.Background(), photo)
	if errors.Is(err, bgremove.ErrUnavailable) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 200 {
		t.Fatalf("mask is %dx%d, want 300x200", b.Dx(), b.Dy())
	}
	alpha := func(x, y int) uint32 { _, _, _, a := img.At(x, y).RGBA(); return a >> 8 }
	if alpha(150, 100) < 230 || alpha(3, 3) > 25 {
		t.Errorf("mask alpha is %d at the disc and %d in a corner, want kept and clear", alpha(150, 100), alpha(3, 3))
	}
	// The mask goes back in as an edited mask and gives the same cut-out.
	if _, err := RemoveBackground(context.Background(), photo, out, false); err != nil {
		t.Errorf("mask sent back: err = %v", err)
	}
}
