package svgrender

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"sync"
	"testing"
)

func decode(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	return img
}

func alphaAt(img image.Image, x, y int) uint32 {
	_, _, _, a := img.At(x, y).RGBA()
	return a >> 8
}

func TestFitAndExact(t *testing.T) {
	ctx := context.Background()
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50"><rect x="0" y="0" width="50" height="50" fill="#f00"/></svg>`)
	out, err := Fit(ctx, svg, 400, 400)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out)
	if b := img.Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Fatalf("Fit: %v, want 400×200", b)
	}
	if alphaAt(img, 100, 100) != 255 || alphaAt(img, 300, 100) != 0 {
		t.Error("Fit: the red half isn't where it should be, or the rest isn't transparent")
	}
	out, err = Exact(ctx, svg, 300, 300)
	if err != nil {
		t.Fatal(err)
	}
	if b := decode(t, out).Bounds(); b.Dx() != 300 || b.Dy() != 300 {
		t.Fatalf("Exact: %v, want 300×300", b)
	}
	if w, h, err := Size(ctx, svg); err != nil || w != 100 || h != 50 {
		t.Fatalf("Size = %v × %v, %v", w, h, err)
	}
}

func TestMillimeters(t *testing.T) {
	// A 5 mm black square 15 mm in from the corner of a Letter page, as the
	// print pages' registration mark is, lands 15 mm in at 300 DPI.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="215.9mm" height="279.4mm" viewBox="0 0 215.9 279.4"><rect x="15" y="15" width="5" height="5" fill="#000"/></svg>`)
	out, err := Exact(context.Background(), svg, 2550, 3300)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out)
	// 15 mm = 177.17 px; 20 mm = 236.2 px.
	for _, tt := range []struct {
		x, y int
		want uint32
	}{{176, 200, 0}, {178, 200, 255}, {235, 200, 255}, {237, 200, 0}, {200, 176, 0}, {200, 178, 255}} {
		if got := alphaAt(img, tt.x, tt.y); got != tt.want {
			t.Errorf("alpha at %d,%d = %d, want %d", tt.x, tt.y, got, tt.want)
		}
	}
}

func TestEmbeddedPictureAndText(t *testing.T) {
	pic := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for i := range pic.Pix {
		pic.Pix[i] = 0xff
	}
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			pic.Set(x, y, color.NRGBA{0, 0, 255, 255})
		}
	}
	var pb bytes.Buffer
	_ = png.Encode(&pb, pic)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100">` +
		`<image x="0" y="0" width="100" height="100" href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pb.Bytes()) + `"/>` +
		`<text x="110" y="70" font-family="&quot;Liberation Sans&quot;, Arial, sans-serif" font-weight="bold" font-size="60">Hi</text></svg>`)
	out, err := Fit(context.Background(), svg, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out)
	if r, g, b, a := img.At(50, 50).RGBA(); a>>8 != 255 || b>>8 != 255 || r != 0 || g != 0 {
		t.Errorf("the embedded picture didn't draw: %v %v %v %v", r>>8, g>>8, b>>8, a>>8)
	}
	ink := 0
	for y := 20; y < 80; y++ {
		for x := 110; x < 200; x++ {
			if alphaAt(img, x, y) > 128 {
				ink++
			}
		}
	}
	if ink < 300 {
		t.Errorf("the text drew %d pixels, want a word's worth", ink)
	}
}

func TestUnknownFontFallsBack(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><text x="10" y="70" font-family="No Such Font" font-size="60">Hi</text></svg>`)
	out, err := Fit(context.Background(), svg, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out)
	ink := 0
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			if alphaAt(img, x, y) > 128 {
				ink++
			}
		}
	}
	if ink < 300 {
		t.Errorf("text in an unknown font drew %d pixels, want a fallback font", ink)
	}
}

func TestInvalid(t *testing.T) {
	for _, svg := range []string{"", "not an svg", "<svg"} {
		if _, err := Fit(context.Background(), []byte(svg), 10, 10); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: got %v, want ErrInvalid", svg, err)
		}
	}
}

func TestPDF(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="215.9mm" height="279.4mm" viewBox="0 0 215.9 279.4"><rect x="15" y="15" width="5" height="5" fill="#000"/></svg>`)
	out, err := PDF(context.Background(), svg, 300)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF-1.4")) || !bytes.HasSuffix(out, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	if !regexp.MustCompile(`/MediaBox \[0 0 612.0000 792.0000\]`).Match(out) {
		t.Error("the page isn't Letter size (612 × 792 points)")
	}
	if !bytes.Contains(out, []byte("/Width 2550 /Height 3300")) {
		t.Error("the picture isn't 300 DPI")
	}
}

func TestConcurrent(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><circle cx="5" cy="5" r="4"/></svg>`)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Fit(context.Background(), svg, 64, 64)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}
