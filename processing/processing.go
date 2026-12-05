// Package processing does the image work: ImageMagick for raster work
// (with its HEIC module for iPhone photos), through stdin and stdout so no
// temporary files are written, and svgrender (resvg in WebAssembly, in
// process) to draw SVGs. Background removal (background.go, cutout.go)
// runs the U²-Netp model and applies its mask in process too.
package processing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/marcrleonard/stickerbed/svgrender"
)

// ErrUnreadable means the tool could not decode the image. Retrying won't help.
var ErrUnreadable = errors.New("image could not be read")

// ErrMissingTool means ImageMagick isn't installed, so
// the work can't be done until it is. The desktop app's pages say what to
// install.
var ErrMissingTool = errors.New("an image tool is not installed")

// Info describes a raster image.
type Info struct {
	Width, Height int
	// Opaque is true when no pixel has any transparency.
	Opaque bool
}

const toolTimeout = 60 * time.Second

// magickLimits keep a hostile or huge image from exhausting the machine.
// ImageMagick here uses 16 bytes per pixel, so a 12-megapixel phone photo
// is about 190 MB; past the memory limit it works from temporary files
// instead, which is slower but can't run the machine out of memory.
var magickLimits = []string{
	"-limit", "memory", "256MiB",
	"-limit", "map", "512MiB",
	"-limit", "disk", "1GiB",
	"-limit", "area", "100MP",
	"-limit", "width", "16KP",
	"-limit", "height", "16KP",
	"-limit", "time", "60",
}

// slots limits how many pieces of heavy image work (an ImageMagick or
// SVG drawn, or the background-removal model) happen at once. Each
// can need over a hundred megabytes, so without a limit a burst of uploads
// multiplies that. One at a time suits a single shared CPU.
var slots = make(chan struct{}, 1)

// SetWorkers changes how many pieces of image work may run at once. Call
// it before serving; n below 1 is treated as 1.
func SetWorkers(n int) { slots = make(chan struct{}, max(n, 1)) }

// acquire waits for a slot and returns the function that frees it.
func acquire(ctx context.Context) (release func(), err error) {
	s := slots
	select {
	case s <- struct{}{}:
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// jpegHint tells the JPEG decoder how big a result is wanted, so it can
// decode a large photo at a half, quarter or eighth of its size. That cuts
// time and memory several times over when only a small copy is needed. It
// asks for twice the target so the final resize still has detail to work
// with, and has no effect on other formats.
func jpegHint(w, h int) []string {
	return []string{"-define", fmt.Sprintf("jpeg:size=%dx%d", 2*w, 2*h)}
}

// Inspect reads a raster image's upright size and whether it has any
// transparent pixels. The input format is detected by ImageMagick but
// limited to PNG and JPEG.
func Inspect(ctx context.Context, img []byte) (Info, error) {
	out, err := magick(ctx, img, rasterInput(img), "-auto-orient", "-format", "%w %h %[opaque]", "info:")
	if err != nil {
		return Info{}, err
	}
	return parseInfo(string(out))
}

func parseInfo(s string) (Info, error) {
	f := strings.Fields(s)
	if len(f) != 3 {
		return Info{}, fmt.Errorf("unexpected identify output %q", s)
	}
	w, err1 := strconv.Atoi(f[0])
	h, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return Info{}, fmt.Errorf("unexpected identify output %q", s)
	}
	return Info{Width: w, Height: h, Opaque: strings.EqualFold(f[2], "true")}, nil
}

// Thumbnail shrinks a PNG or JPEG to fit within size×size as a PNG,
// keeping transparency and turning it upright. Images already smaller are
// left at their size.
func Thumbnail(ctx context.Context, img []byte, size int) ([]byte, error) {
	geom := fmt.Sprintf("%dx%d>", size, size)
	args := append(jpegHint(size, size), rasterInput(img), "-auto-orient", "-resize", geom, "-strip", "png:-")
	return magick(ctx, img, args...)
}

// WebThumbnail shrinks a PNG or JPEG to fit within size×size as a WebP,
// turned upright: lossy color at quality 82 with exact transparency.
// It is several times smaller than a PNG thumbnail, for photos and
// transparent stickers alike. Images already smaller keep their size.
func WebThumbnail(ctx context.Context, img []byte, size int) ([]byte, error) {
	geom := fmt.Sprintf("%dx%d>", size, size)
	args := append(jpegHint(size, size), rasterInput(img), "-auto-orient", "-resize", geom, "-strip",
		"-quality", "82", "-define", "webp:alpha-quality=100", "-define", "webp:method=4", "webp:-")
	return magick(ctx, img, args...)
}

// AlphaMask returns the image's alpha channel resized to exactly w×h and
// thresholded at 50%, as one byte per pixel (0 or 255), row by row.
func AlphaMask(ctx context.Context, img []byte, w, h int) ([]byte, error) {
	size := fmt.Sprintf("%dx%d!", w, h)
	out, err := magick(ctx, img, rasterInput(img), "-auto-orient", "-alpha", "extract",
		"-resize", size, "-threshold", "50%", "-depth", "8", "gray:-")
	if err != nil {
		return nil, err
	}
	if len(out) != w*h {
		return nil, fmt.Errorf("alpha mask: got %d bytes, want %d", len(out), w*h)
	}
	return out, nil
}

// RenderSheet draws a sheet SVG we generated to an exactly w×h pixel PNG
// on a transparent background, tagged as dpi dots per inch. It allows
// large files, because the sheet embeds every sticker's artwork. Never
// call it with an uploaded SVG.
func RenderSheet(ctx context.Context, svg []byte, w, h, dpi int) ([]byte, error) {
	png, err := drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.Exact(ctx, svg, w, h) })
	if err != nil {
		return nil, err
	}
	return withDPI(png, dpi)
}

// drawSVG runs one svgrender call like the external tools: in a slot, with
// the same time limit, and an SVG it can't read is ErrUnreadable.
func drawSVG(ctx context.Context, draw func(context.Context) ([]byte, error)) ([]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	out, err := draw(ctx)
	if errors.Is(err, svgrender.ErrInvalid) {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return out, err
}

// withDPI tags a PNG as dpi dots per inch by putting a pHYs chunk right
// after its header, in place of any it had. Cutter apps size an imported
// picture by it. Doing this in Go spares decoding and encoding the whole
// sheet again in ImageMagick, which took as long as drawing it.
func withDPI(png []byte, dpi int) ([]byte, error) {
	const sig = "\x89PNG\r\n\x1a\n"
	// The signature, then IHDR: length, type, 13 bytes of data, CRC.
	const headerEnd = len(sig) + 4 + 4 + 13 + 4
	if len(png) < headerEnd || string(png[:len(sig)]) != sig || string(png[12:16]) != "IHDR" {
		return nil, errors.New("not a PNG")
	}
	perMeter := uint32(math.Round(float64(dpi) / 0.0254))
	phys := make([]byte, 0, 21)
	phys = binary.BigEndian.AppendUint32(phys, 9)
	phys = append(phys, "pHYs"...)
	phys = binary.BigEndian.AppendUint32(phys, perMeter)
	phys = binary.BigEndian.AppendUint32(phys, perMeter)
	phys = append(phys, 1) // the unit is the meter
	phys = binary.BigEndian.AppendUint32(phys, crc32.ChecksumIEEE(phys[4:]))

	out := make([]byte, 0, len(png)+len(phys))
	out = append(out, png[:headerEnd]...)
	out = append(out, phys...)
	for i := headerEnd; i < len(png); {
		if i+12 > len(png) {
			return nil, errors.New("PNG chunk cut short")
		}
		end := i + 12 + int(binary.BigEndian.Uint32(png[i:]))
		if end > len(png) || end < i {
			return nil, errors.New("PNG chunk cut short")
		}
		if string(png[i+4:i+8]) != "pHYs" {
			out = append(out, png[i:end]...)
		}
		i = end
	}
	return out, nil
}

// Shrink resizes a PNG or JPEG to fit within w×h pixels, keeping its format
// and transparency. Images already that small are returned unchanged.
func Shrink(ctx context.Context, img []byte, w, h int) ([]byte, error) {
	in := rasterInput(img)
	out := "png:-"
	if in == "jpeg:-" {
		out = "jpeg:-"
	}
	geom := fmt.Sprintf("%dx%d>", w, h)
	args := append(jpegHint(w, h), in, "-auto-orient", "-resize", geom, "-quality", "92", out)
	return magick(ctx, img, args...)
}

// CleanJPEG rotates a JPEG upright and removes its metadata (camera details,
// GPS location, comments) so it is safe to share. It re-encodes at quality
// 95, which is visually lossless for print. The color profile is kept.
func CleanJPEG(ctx context.Context, jpeg []byte) ([]byte, error) {
	return magick(ctx, jpeg, "jpeg:-", "-auto-orient", "-strip", "-quality", "95", "jpeg:-")
}

// ErrTooBig means a picture has more pixels per side than allowed.
var ErrTooBig = errors.New("image is too large")

// HEICToJPEG converts a HEIC or HEIF photo (the iPhone camera's format) to
// an upright JPEG without metadata, at quality 95. Only the first picture
// in the file is used. Photos with a side over maxSide pixels are refused
// with ErrTooBig before their pixels are decoded.
func HEICToJPEG(ctx context.Context, heic []byte, maxSide int) ([]byte, error) {
	size, err := magick(ctx, heic, "-ping", "heic:-[0]", "-format", "%w %h", "info:")
	if err != nil {
		return nil, err
	}
	var w, h int
	if _, err := fmt.Sscanf(string(size), "%d %d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: unexpected HEIC size %q", ErrUnreadable, size)
	}
	if w > maxSide || h > maxSide {
		return nil, ErrTooBig
	}
	return magick(ctx, heic, "heic:-[0]", "-auto-orient", "-strip", "-quality", "95", "jpeg:-")
}

// rasterInput tells ImageMagick to read stdin as PNG or JPEG only, never
// any other format it could guess from the bytes.
func rasterInput(img []byte) string {
	if bytes.HasPrefix(img, []byte("\xff\xd8\xff")) {
		return "jpeg:-"
	}
	return "png:-"
}

// RasterizeSVG renders an SVG to PNG so its longest side is longSide
// pixels, on a transparent background.
func RasterizeSVG(ctx context.Context, svg []byte, longSide int) ([]byte, error) {
	return drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.Fit(ctx, svg, longSide, longSide) })
}

// PrintDPI is how finely a print page is drawn into its PDF: twice the
// sheets' 300 DPI, so marks and text stay crisp.
const PrintDPI = 600

// SVGToPDF turns an SVG page into a one-page PDF at the SVG's own size
// (its width and height, in millimeters for a print page), drawn at
// PrintDPI. Pictures in it must be inlined as data: URLs; nothing else is
// read.
func SVGToPDF(ctx context.Context, svg []byte) ([]byte, error) {
	return drawSVG(ctx, func(ctx context.Context) ([]byte, error) { return svgrender.PDF(ctx, svg, PrintDPI) })
}

func magick(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	return run(ctx, input, "magick", append(append([]string{}, magickLimits...), args...)...)
}

func run(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	// The time limit starts once the tool has its slot, not while queueing.
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return stdout.Bytes(), nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s timed out: %w", name, ctx.Err())
	case errors.As(err, &exitErr):
		// The tool ran and rejected the input.
		return nil, fmt.Errorf("%w: %s: %s", ErrUnreadable, name, firstLine(stderr.String()))
	case errors.Is(err, exec.ErrNotFound):
		return nil, fmt.Errorf("%w: %s", ErrMissingTool, name)
	default:
		return nil, fmt.Errorf("run %s: %w", name, err)
	}
}

// firstLine is a tool's first line of complaint, skipping the dynamic
// loader's trace lines ("dyld[123]: …"), which macOS writes when asked to
// (the Mac app's build check does).
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "dyld[") {
			continue
		}
		if len(line) > 200 {
			line = line[:200]
		}
		return line
	}
	return ""
}

// Available reports whether the external tools are installed.
func Available() error {
	for _, tool := range []string{"magick"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s is not installed: %w", tool, err)
		}
	}
	return nil
}

// Wash recolors a PNG or JPEG in one color ("#rrggbb"): black becomes
// the color, white stays white, and everything between is a tint by its
// brightness. Transparency is kept, and so is the format. The sheet
// builder previews the same thing with an SVG filter (washFilter in
// builder.js), so the two must use the same brightness weights (Rec. 709).
func Wash(ctx context.Context, img []byte, hex string) ([]byte, error) {
	in := rasterInput(img)
	out := "png:-"
	if in == "jpeg:-" {
		out = "jpeg:-"
	}
	return magick(ctx, img, in, "-channel", "RGB", "-grayscale", "Rec709Luma",
		"+level-colors", hex+",white", "+channel", "-quality", "92", out)
}

// ArtworkBox finds the rectangle that holds everything visible in a PNG or
// JPEG (pixels at least 10% opaque), in upright pixels, along with the
// picture's size. A picture with nothing visible gives an empty rectangle.
func ArtworkBox(ctx context.Context, img []byte) (box image.Rectangle, w, h int, err error) {
	// The one-pixel black border makes the corners transparent as far as
	// the bounding box is concerned, even when artwork touches them.
	out, err := magick(ctx, img, rasterInput(img), "-auto-orient", "-alpha", "extract", "-threshold", "10%",
		"-bordercolor", "black", "-border", "1", "-format", "%@ %w %h", "info:")
	if err != nil {
		return image.Rectangle{}, 0, 0, err
	}
	var bw, bh, bx, by int
	if _, err := fmt.Sscanf(string(out), "%dx%d+%d+%d %d %d", &bw, &bh, &bx, &by, &w, &h); err != nil {
		return image.Rectangle{}, 0, 0, fmt.Errorf("unexpected bounding box %q", out)
	}
	w, h = w-2, h-2
	if bw <= 0 || bh <= 0 {
		return image.Rectangle{}, w, h, nil
	}
	return image.Rect(bx-1, by-1, bx-1+bw, by-1+bh), w, h, nil
}

// Crop cuts a PNG or JPEG down to box (in upright pixels) and returns a
// PNG, keeping transparency.
func Crop(ctx context.Context, img []byte, box image.Rectangle) ([]byte, error) {
	geom := fmt.Sprintf("%dx%d+%d+%d", box.Dx(), box.Dy(), box.Min.X, box.Min.Y)
	return magick(ctx, img, rasterInput(img), "-auto-orient", "-crop", geom, "+repage", "-strip", "png:-")
}
