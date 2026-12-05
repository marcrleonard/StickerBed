package processing

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/marcrleonard/stickerbed/internal/testpics"

	"github.com/marcrleonard/stickerbed/bgremove"
)

// exifJPEG adds an EXIF block with the given orientation to a JPEG, the
// way phones tag photos they saved sideways.
func exifJPEG(jpeg []byte, orientation byte, littleEndian bool) []byte {
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	exif = append(exif, 0, orientation, 0, 0, 0, 0, 0, 0)
	if littleEndian {
		exif = []byte("Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00")
		exif = append(exif, orientation, 0, 0, 0, 0, 0, 0, 0)
	}
	out := append([]byte{}, jpeg[:2]...)
	out = append(out, 0xff, 0xe1, 0, byte(len(exif)+2))
	out = append(out, exif...)
	return append(out, jpeg[2:]...)
}

func TestEXIFOrientation(t *testing.T) {
	plain := testpics.JPEG(testpics.Solid(8, 4, color.NRGBA{255, 165, 0, 255}))
	tests := []struct {
		name string
		data []byte
		want int
	}{
		{"no EXIF", plain, 1},
		{"big-endian 6", exifJPEG(plain, 6, false), 6},
		{"little-endian 8", exifJPEG(plain, 8, true), 8},
		{"out of range", exifJPEG(plain, 9, false), 1},
		{"not a JPEG", []byte("\x89PNG\r\n\x1a\n"), 1},
		{"cut short", exifJPEG(plain, 6, false)[:14], 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exifOrientation(tt.data); got != tt.want {
				t.Errorf("exifOrientation = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTurned(t *testing.T) {
	// A 2×1 picture: red on the left, blue on the right.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	src.SetNRGBA(0, 0, red)
	src.SetNRGBA(1, 0, blue)
	tests := []struct {
		o           int
		w, h        int
		first, last color.NRGBA // top-left and bottom-right of the result
	}{
		{1, 2, 1, red, blue},
		{2, 2, 1, blue, red}, // mirrored
		{3, 2, 1, blue, red}, // upside down
		{4, 2, 1, red, blue}, // flipped top to bottom
		{6, 1, 2, red, blue}, // a quarter turn clockwise: left becomes top
		{8, 1, 2, blue, red}, // a quarter turn the other way
		{5, 1, 2, red, blue},
		{7, 1, 2, blue, red},
	}
	for _, tt := range tests {
		got := turned(src, tt.o)
		b := got.Bounds()
		if b.Dx() != tt.w || b.Dy() != tt.h || got.NRGBAAt(0, 0) != tt.first || got.NRGBAAt(b.Dx()-1, b.Dy()-1) != tt.last {
			t.Errorf("orientation %d: %dx%d, first %v, last %v", tt.o, b.Dx(), b.Dy(), got.NRGBAAt(0, 0), got.NRGBAAt(b.Dx()-1, b.Dy()-1))
		}
	}
}

func TestShrunk(t *testing.T) {
	// 4×2: left half black, right half transparent (counts as white).
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		img.SetNRGBA(0, y, color.NRGBA{0, 0, 0, 255})
		img.SetNRGBA(1, y, color.NRGBA{0, 0, 0, 255})
	}
	got := shrunk(img, 2)
	want := []byte{0, 0, 0, 255, 255, 255, 0, 0, 0, 255, 255, 255}
	if !bytes.Equal(got, want) {
		t.Errorf("shrunk = %v, want %v", got, want)
	}
	// A picture smaller than the model's square is stretched to fill it.
	tiny := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	tiny.SetNRGBA(0, 0, color.NRGBA{10, 20, 30, 255})
	if got := shrunk(tiny, 2); !bytes.Equal(got, []byte{10, 20, 30, 10, 20, 30, 10, 20, 30, 10, 20, 30}) {
		t.Errorf("shrunk of one pixel = %v", got)
	}
}

func TestApplyMask(t *testing.T) {
	// A 2×2 mask over a 2×2 picture: one value each of solid, clear, just
	// below the low level and halfway.
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	for i := 0; i < 4; i++ {
		img.Pix[i*4+3] = 255
	}
	img.Pix[2*4+3] = 100 // the picture's own transparency is kept
	applyMask(img, []byte{255, 0, 255, 128}, 2, 2, true)
	want := []byte{255, 0, 100, 128}
	for i, w := range want {
		if got := img.Pix[i*4+3]; int(got) < int(w)-2 || int(got) > int(w)+2 {
			t.Errorf("pixel %d alpha = %d, want about %d", i, got, w)
		}
	}
	// The removed pixel's color is gone, so the background can't be
	// recovered; the others keep theirs.
	if rgb := img.Pix[1*4 : 1*4+3]; rgb[0]|rgb[1]|rgb[2] != 0 {
		t.Errorf("removed pixel keeps color %v", rgb)
	}
	if rgb := img.Pix[3*4 : 3*4+3]; rgb[0] != 200 {
		t.Errorf("half-kept pixel lost its color: %v", rgb)
	}
}

func TestRemoveBackgroundTurnsPhotosUpright(t *testing.T) {
	// A 300×200 photo tagged "turn a quarter clockwise": upright it is 200×300.
	photo := testpics.JPEG(testpics.Circle(testpics.Gradient(300, 200, skyBlue, seaGreen), 150, 100, 60, color.NRGBA{0xdd, 0x33, 0x33, 255}))
	out, err := RemoveBackground(context.Background(), exifJPEG(photo, 6, false), nil, false)
	if errors.Is(err, bgremove.ErrUnavailable) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 200 || cfg.Height != 300 {
		t.Errorf("result is %dx%d (%v), want upright 200x300", cfg.Width, cfg.Height, err)
	}
	if _, err := RemoveBackground(context.Background(), []byte("not a picture"), nil, false); !errors.Is(err, ErrUnreadable) && !errors.Is(err, bgremove.ErrUnavailable) {
		t.Errorf("unreadable input: err = %v, want ErrUnreadable", err)
	}
}

func TestApplyMaskScalesAndKeepsSoftEdges(t *testing.T) {
	// A 2×1 mask over a 4×2 picture, not firmed: each mask value covers
	// two columns, and a soft value stays soft.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	applyMask(img, []byte{255, 64}, 2, 1, false)
	for y := 0; y < 2; y++ {
		got := []byte{img.Pix[y*16+3], img.Pix[y*16+15]}
		if got[0] != 255 || got[1] < 62 || got[1] > 66 {
			t.Errorf("row %d edge alphas = %v, want 255 and about 64", y, got)
		}
	}
}
