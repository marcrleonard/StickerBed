package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"strconv"
	"time"

	"github.com/gen2brain/h265/heic"

	"github.com/marcrleonard/stickerbed/bgremove"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/svgrender"
)

// toolsCheck runs one of each kind of image work and says which worked.
// All of it is in process, so this checks the build itself: `make mac-app`
// runs it inside the finished app, with a bare environment, so an app that
// leans on a library outside itself fails the build.
func toolsCheck() error {
	processing.SetWorkers(1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pngBytes, jpegBytes := samplePictures()
	failed := 0
	check := func(name string, fn func() error) {
		if err := fn(); err != nil {
			failed++
			fmt.Printf("FAIL  %s: %v\n", name, err)
			return
		}
		fmt.Printf("ok    %s\n", name)
	}
	check("read a PNG with transparency", func() error {
		info, err := processing.Inspect(ctx, pngBytes)
		if err == nil && (info.Width != 64 || info.Opaque) {
			err = fmt.Errorf("got %+v", info)
		}
		return err
	})
	check("WebP thumbnail", func() error {
		out, err := processing.WebThumbnail(ctx, pngBytes, 32)
		if err == nil && !bytes.HasPrefix(out, []byte("RIFF")) {
			err = fmt.Errorf("not a WebP")
		}
		return err
	})
	check("clean a JPEG", func() error {
		out, err := processing.CleanJPEG(ctx, jpegBytes)
		if err == nil && !bytes.HasPrefix(out, []byte("\xff\xd8\xff")) {
			err = fmt.Errorf("not a JPEG")
		}
		return err
	})
	check("HEIC photo to JPEG (iPhone photos)", func() error {
		out, err := processing.HEICToJPEG(ctx, sampleHEIC(), 1000)
		if err == nil && !bytes.HasPrefix(out, []byte("\xff\xd8\xff")) {
			err = fmt.Errorf("not a JPEG")
		}
		return err
	})
	check("background removal (ONNX Runtime)", func() error {
		_, err := bgremove.Mask(make([]byte, bgremove.Size*bgremove.Size*3))
		return err
	})
	check("SVG with text to PNG", func() error {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="40"><text x="4" y="28" font-family="Liberation Sans, Arial, sans-serif" font-size="20">Hi</text></svg>`
		out, err := processing.RasterizeSVG(ctx, []byte(svg), 160)
		if err == nil && !bytes.HasPrefix(out, []byte("\x89PNG")) {
			err = fmt.Errorf("not a PNG")
		}
		return err
	})
	sheet := `<svg xmlns="http://www.w3.org/2000/svg" width="50mm" height="30mm" viewBox="0 0 50 30">` +
		`<image href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBytes) + `" x="2" y="2" width="20" height="20"/>` +
		`<text x="26" y="16" font-family="Liberation Sans, Arial, sans-serif" font-weight="bold" font-size="6">Sticker</text></svg>`
	check("sheet with a picture and text to PNG", func() error {
		out, err := processing.RenderSheet(ctx, []byte(sheet), 590, 354, 300)
		if err != nil {
			return err
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			return err
		}
		// The picture is opaque red in the middle; a missing picture
		// loader would leave it transparent.
		if _, _, _, a := img.At(70, 70).RGBA(); a == 0 {
			return fmt.Errorf("the embedded picture didn't draw")
		}
		return nil
	})
	check("print page to PDF", func() error {
		out, err := processing.SVGToPDF(ctx, []byte(sheet))
		if err == nil && !bytes.HasPrefix(out, []byte("%PDF")) {
			err = fmt.Errorf("not a PDF")
		}
		return err
	})
	if failed > 0 {
		return fmt.Errorf("%d of the image tool checks failed", failed)
	}
	fmt.Println("All image tool checks passed.")
	return nil
}

// samplePictures makes a 64×64 PNG, opaque red in the middle with a
// transparent border, and a small JPEG.
func samplePictures() (pngBytes, jpegBytes []byte) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 8; y < 56; y++ {
		for x := 8; x < 56; x++ {
			img.Set(x, y, color.NRGBA{R: 220, G: 40, B: 40, A: 255})
		}
	}
	var p, j bytes.Buffer
	_ = png.Encode(&p, img)
	_ = jpeg.Encode(&j, img, &jpeg.Options{Quality: 90})
	return p.Bytes(), j.Bytes()
}

// sampleHEIC makes a small HEIC photo with the same codec the uploads are
// read with.
func sampleHEIC() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var b bytes.Buffer
	_ = heic.Encode(&b, img)
	return b.Bytes()
}

// svgPNG draws an SVG file as a size × size PNG (keeping its proportions),
// with the same renderer as the site. The Mac app's icon is drawn with it.
func svgPNG(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: stickerbed svg-png <in.svg> <size> <out.png>")
	}
	svg, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	size, err := strconv.Atoi(args[1])
	if err != nil || size < 1 {
		return fmt.Errorf("size %q is not a number of pixels", args[1])
	}
	out, err := svgrender.Fit(context.Background(), svg, size, size)
	if err != nil {
		return err
	}
	return os.WriteFile(args[2], out, 0o644)
}
