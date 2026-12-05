package processing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestParseInfo(t *testing.T) {
	tests := []struct {
		in      string
		want    Info
		wantErr bool
	}{
		{"640 480 False", Info{640, 480, false}, false},
		{"10 20 True\n", Info{10, 20, true}, false},
		{"0 20 True", Info{}, true},
		{"abc", Info{}, true},
		{"", Info{}, true},
	}
	for _, tt := range tests {
		got, err := parseInfo(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseInfo(%q) = %+v, %v", tt.in, got, err)
		}
	}
}

func needTools(t *testing.T) {
	t.Helper()
	if err := Available(); err != nil {
		t.Skip(err)
	}
}

func makePNG(t *testing.T, w, h int, transparent bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{200, 50, 50, 255})
		}
	}
	if transparent {
		img.Set(0, 0, color.NRGBA{})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInspectAndThumbnail(t *testing.T) {
	needTools(t)
	ctx := context.Background()
	tests := []struct {
		name        string
		w, h        int
		transparent bool
		thumbW      int
		thumbH      int
	}{
		{"wide transparent is shrunk", 1200, 600, true, 600, 300},
		{"tall opaque is shrunk", 300, 900, false, 200, 600},
		{"small image keeps its size", 100, 80, true, 100, 80},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := makePNG(t, tt.w, tt.h, tt.transparent)
			info, err := Inspect(ctx, src)
			if err != nil {
				t.Fatal(err)
			}
			if info.Width != tt.w || info.Height != tt.h || info.Opaque == tt.transparent {
				t.Errorf("Inspect = %+v", info)
			}
			thumb, err := Thumbnail(ctx, src, 600)
			if err != nil {
				t.Fatal(err)
			}
			ti, err := Inspect(ctx, thumb)
			if err != nil {
				t.Fatal(err)
			}
			if ti.Width != tt.thumbW || ti.Height != tt.thumbH {
				t.Errorf("thumbnail %dx%d, want %dx%d", ti.Width, ti.Height, tt.thumbW, tt.thumbH)
			}
		})
	}
}

// SVGs are drawn in process (svgrender), so these need no tools.
func TestRasterizeSVG(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"><circle cx="5" cy="5" r="5" fill="red"/></svg>`)
	out, err := RasterizeSVG(context.Background(), svg, 400)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Errorf("rasterized to %v, want 400×200", b)
	}
	if _, _, _, a := img.At(300, 100).RGBA(); a != 0 {
		t.Error("the right half isn't transparent")
	}
	if _, err := RasterizeSVG(context.Background(), []byte("<svg"), 100); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a broken SVG: got %v, want ErrUnreadable", err)
	}
}

func TestRenderSheet(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"><circle cx="5" cy="5" r="5" fill="red"/></svg>`)
	out, err := RenderSheet(context.Background(), svg, 600, 300, 300)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 600 || b.Dy() != 300 {
		t.Errorf("sheet is %v, want 600×300", b)
	}
	// 300 DPI is 11811 pixels per meter, in a pHYs chunk.
	i := bytes.Index(out, []byte("pHYs"))
	if i < 0 || binary.BigEndian.Uint32(out[i+4:]) != 11811 {
		t.Error("the sheet isn't tagged 300 DPI")
	}
}

func TestSVGToPDF(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="210mm" height="297mm" viewBox="0 0 210 297"><rect x="15" y="15" width="5" height="5"/></svg>`)
	out, err := SVGToPDF(context.Background(), svg)
	if err != nil {
		t.Fatal(err)
	}
	var w, h float64
	i := bytes.Index(out, []byte("/MediaBox [0 0 "))
	if !bytes.HasPrefix(out, []byte("%PDF")) || i < 0 {
		t.Fatal("not a PDF with a page size")
	}
	if _, err := fmt.Sscanf(string(out[i+len("/MediaBox [0 0 "):]), "%f %f", &w, &h); err != nil {
		t.Fatal(err)
	}
	// A4 is 595.276 × 841.890 points; within a hundredth of a point.
	if math.Abs(w-595.276) > 0.01 || math.Abs(h-841.890) > 0.01 {
		t.Errorf("page is %v × %v points, want A4", w, h)
	}
}

func TestWithDPI(t *testing.T) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 3, 2)))
	once, err := withDPI(buf.Bytes(), 300)
	if err != nil {
		t.Fatal(err)
	}
	// Tagging again replaces the chunk rather than adding a second one.
	twice, err := withDPI(once, 150)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		png      []byte
		perMeter uint32
	}{{once, 11811}, {twice, 5906}} {
		if n := bytes.Count(tt.png, []byte("pHYs")); n != 1 {
			t.Errorf("%d pHYs chunks, want 1", n)
		}
		i := bytes.Index(tt.png, []byte("pHYs"))
		if x, y := binary.BigEndian.Uint32(tt.png[i+4:]), binary.BigEndian.Uint32(tt.png[i+8:]); x != tt.perMeter || y != tt.perMeter || tt.png[i+12] != 1 {
			t.Errorf("pHYs = %d × %d per unit %d, want %d per meter", x, y, tt.png[i+12], tt.perMeter)
		}
		// Go's decoder checks every chunk's CRC.
		if img, err := png.Decode(bytes.NewReader(tt.png)); err != nil || img.Bounds().Dx() != 3 {
			t.Errorf("decode tagged PNG: %v", err)
		}
	}
	for _, bad := range [][]byte{nil, []byte("GIF89a"), buf.Bytes()[:40]} {
		if _, err := withDPI(bad, 300); err == nil {
			t.Errorf("withDPI(%q) should fail", bad)
		}
	}
}

func TestUnreadableInput(t *testing.T) {
	needTools(t)
	_, err := Inspect(context.Background(), []byte("\x89PNG\r\n\x1a\nthis is not really a png"))
	if !errors.Is(err, ErrUnreadable) {
		t.Errorf("err = %v, want ErrUnreadable", err)
	}
}

func TestAlphaMask(t *testing.T) {
	needTools(t)
	// 100×50: left half opaque, right half transparent.
	img := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	for y := range 50 {
		for x := range 50 {
			img.Set(x, y, color.NRGBA{10, 20, 30, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	mask, err := AlphaMask(context.Background(), buf.Bytes(), 10, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(mask) != 50 {
		t.Fatalf("mask has %d bytes, want 50", len(mask))
	}
	for y := range 5 {
		for x := range 10 {
			want := byte(0)
			if x < 5 {
				want = 255
			}
			if got := mask[y*10+x]; got != want {
				t.Errorf("mask(%d,%d) = %d, want %d", x, y, got, want)
			}
		}
	}
}

func TestHEICToJPEG(t *testing.T) {
	needTools(t)
	ctx := context.Background()
	heic, err := os.ReadFile("testdata/ball.heic") // 300×200, made with macOS sips
	if err != nil {
		t.Fatal(err)
	}
	jpeg, err := HEICToJPEG(ctx, heic, 8000)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(jpeg, []byte("\xff\xd8\xff")) {
		t.Fatal("result is not a JPEG")
	}
	info, err := Inspect(ctx, jpeg)
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 300 || info.Height != 200 {
		t.Errorf("converted photo is %dx%d, want 300x200", info.Width, info.Height)
	}
	if _, err := HEICToJPEG(ctx, heic, 250); !errors.Is(err, ErrTooBig) {
		t.Errorf("over the size limit: err = %v, want ErrTooBig", err)
	}
	damaged := append([]byte{}, heic[:200]...)
	if _, err := HEICToJPEG(ctx, damaged, 8000); !errors.Is(err, ErrUnreadable) {
		t.Errorf("damaged file: err = %v, want ErrUnreadable", err)
	}
}

func TestArtworkBoxAndCrop(t *testing.T) {
	needTools(t)
	ctx := context.Background()
	// 200×100, visible only in the rectangle (50,20)-(150,70).
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := 20; y < 70; y++ {
		for x := 50; x < 150; x++ {
			img.Set(x, y, color.NRGBA{200, 30, 30, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	box, w, h, err := ArtworkBox(ctx, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if want := image.Rect(50, 20, 150, 70); box != want || w != 200 || h != 100 {
		t.Errorf("ArtworkBox = %v in %dx%d, want %v in 200x100", box, w, h, want)
	}
	cropped, err := Crop(ctx, buf.Bytes(), box)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := Inspect(ctx, cropped); info.Width != 100 || info.Height != 50 || !info.Opaque {
		t.Errorf("cropped picture is %dx%d opaque=%v, want 100x50 fully opaque", info.Width, info.Height, info.Opaque)
	}

	// Artwork in the corners, and a picture with nothing in it.
	full := makePNG(t, 40, 30, false)
	if box, _, _, err := ArtworkBox(ctx, full); err != nil || box != image.Rect(0, 0, 40, 30) {
		t.Errorf("opaque picture: box = %v, err = %v; want the whole 40x30", box, err)
	}
	var empty bytes.Buffer
	_ = png.Encode(&empty, image.NewNRGBA(image.Rect(0, 0, 40, 30)))
	if box, _, _, err := ArtworkBox(ctx, empty.Bytes()); err != nil || !box.Empty() {
		t.Errorf("blank picture: box = %v, err = %v; want empty", box, err)
	}
}

func TestWash(t *testing.T) {
	needTools(t)
	// Four pixels: black, white, mid-gray and transparent.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	img.Set(0, 0, color.NRGBA{0, 0, 0, 255})
	img.Set(1, 0, color.NRGBA{255, 255, 255, 255})
	img.Set(2, 0, color.NRGBA{128, 128, 128, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	out, err := Wash(context.Background(), buf.Bytes(), "#b63330")
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	want := []color.NRGBA{{182, 51, 48, 255}, {255, 255, 255, 255}, {219, 153, 152, 255}, {0, 0, 0, 0}}
	for x, w := range want {
		g := color.NRGBAModel.Convert(got.At(x, 0)).(color.NRGBA)
		if g.A != w.A || (w.A > 0 && (absDiff(g.R, w.R) > 2 || absDiff(g.G, w.G) > 2 || absDiff(g.B, w.B) > 2)) {
			t.Errorf("pixel %d = %v, want about %v", x, g, w)
		}
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// WebP needs ImageMagick's WebP support (imagemagick-webp on Alpine). This
// test fails, rather than skips, if it's missing, so CI catches it.
func TestWebThumbnail(t *testing.T) {
	needTools(t)
	ctx := context.Background()
	// A noisy 1200×800 photo, hard to compress like a real one, and a
	// transparent sticker.
	photo := magickImage(t, "-size", "1200x800", "gradient:skyblue-seagreen",
		"-attenuate", "0.4", "+noise", "Gaussian", "png:-")
	sticker := magickImage(t, "-size", "1200x1200", "xc:none", "-fill", "#ffcc33",
		"-draw", "circle 600,600 600,100", "png:-")
	for _, tt := range []struct {
		name   string
		img    []byte
		w, h   int
		opaque bool
		times  int // at least this many times smaller than the PNG
	}{
		{"photo", photo, 600, 400, true, 3},
		// Flat color compresses well as PNG too; it must just not grow.
		{"flat transparent sticker", sticker, 600, 600, false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			webp, err := WebThumbnail(ctx, tt.img, 600)
			if err != nil {
				t.Fatal(err)
			}
			if len(webp) < 12 || string(webp[:4]) != "RIFF" || string(webp[8:12]) != "WEBP" {
				t.Fatalf("not a WebP: %q", webp[:min(12, len(webp))])
			}
			png, err := Thumbnail(ctx, tt.img, 600)
			if err != nil {
				t.Fatal(err)
			}
			if len(webp)*tt.times > len(png) {
				t.Errorf("WebP thumbnail is %d bytes, PNG %d: want at least %d times smaller", len(webp), len(png), tt.times)
			}
			// Its size, and whether transparency survived.
			cmd := exec.Command("magick", "webp:-", "-format", "%w %h %[opaque]", "info:")
			cmd.Stdin = bytes.NewReader(webp)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			info, err := parseInfo(string(out))
			if err != nil || info.Width != tt.w || info.Height != tt.h || info.Opaque != tt.opaque {
				t.Errorf("WebP is %+v (%v), want %dx%d opaque %v", info, err, tt.w, tt.h, tt.opaque)
			}
		})
	}
}

func TestMissingToolIsReported(t *testing.T) {
	_, err := run(context.Background(), nil, "stickerbed-no-such-tool")
	if !errors.Is(err, ErrMissingTool) {
		t.Fatalf("got %v, want ErrMissingTool", err)
	}
}

func TestFirstLineSkipsLoaderTrace(t *testing.T) {
	in := "dyld[46186]: <24D2> /app/Contents/Helpers/magick\ndyld[46186]: <99AA> /app/Contents/Frameworks/libz.dylib\nmagick: no decode delegate for this image format `PNG'\nmore"
	if got := firstLine(in); got != "magick: no decode delegate for this image format `PNG'" {
		t.Errorf("firstLine = %q", got)
	}
}
