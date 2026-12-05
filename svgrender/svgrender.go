// Package svgrender draws SVGs in pure Go: resvg (a Rust SVG renderer),
// compiled to WebAssembly and run with wazero, with its fonts embedded. It
// replaced rsvg-convert (librsvg), so drawing stickers, sheets and print
// pages needs no installed tools and works the same on every system.
//
// The WebAssembly module (resvg.wasm) is built from resvg-wasm/ by its
// build.sh and committed. It has no access to files, the network or system
// fonts: SVGs come in as bytes, pictures inside them must be data: URLs,
// and text uses the fonts in fonts/ (Liberation, metric-compatible with
// Arial, Times New Roman and Courier New, and DejaVu Sans for wider
// coverage).
package svgrender

import (
	"bytes"
	"context"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed resvg.wasm
var wasm []byte

//go:embed fonts/*.ttf
var fontFiles embed.FS

// The fonts generic families and unknown families fall back to.
const (
	sansFamily  = "Liberation Sans"
	serifFamily = "Liberation Serif"
	monoFamily  = "Liberation Mono"
)

// ErrInvalid means the SVG couldn't be read.
var ErrInvalid = errors.New("svg could not be read")

// maxMemoryPages bounds one render's memory: 1.5 GB in 64 KiB pages,
// enough for a Letter page at 600 DPI several times over.
const maxMemoryPages = 24576

var (
	setupOnce sync.Once
	runtime   wazero.Runtime
	compiled  wazero.CompiledModule
	fonts     [][]byte
	setupErr  error
)

// setup compiles the module once per process. With a writable cache
// folder, the compiled code is kept there, so later starts skip compiling.
func setup() {
	ctx := context.Background()
	cfg := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(maxMemoryPages)
	if dir, err := os.UserCacheDir(); err == nil {
		if cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(dir, "stickerbed", "wazero")); err == nil {
			cfg = cfg.WithCompilationCache(cache)
		}
	}
	runtime = wazero.NewRuntimeWithConfig(ctx, cfg)
	if compiled, setupErr = runtime.CompileModule(ctx, wasm); setupErr != nil {
		setupErr = fmt.Errorf("compile resvg: %w", setupErr)
		return
	}
	setupErr = fs.WalkDir(fontFiles, "fonts", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fontFiles.ReadFile(path)
		fonts = append(fonts, b)
		return err
	})
}

// instance is one run of the module, used for one render and closed.
// Each gets fresh memory, so a large render's memory goes when it ends.
type instance struct {
	mod api.Module
}

func newInstance(ctx context.Context) (*instance, error) {
	setupOnce.Do(setup)
	if setupErr != nil {
		return nil, setupErr
	}
	mod, err := runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, fmt.Errorf("start resvg: %w", err)
	}
	in := &instance{mod: mod}
	for _, f := range fonts {
		p, err := in.write(ctx, f)
		if err != nil {
			in.close(ctx)
			return nil, err
		}
		if _, err := mod.ExportedFunction("add_font").Call(ctx, p, uint64(len(f))); err != nil {
			in.close(ctx)
			return nil, err
		}
	}
	args := make([]uint64, 0, 6)
	for _, family := range []string{sansFamily, serifFamily, monoFamily} {
		p, err := in.write(ctx, []byte(family))
		if err != nil {
			in.close(ctx)
			return nil, err
		}
		args = append(args, p, uint64(len(family)))
	}
	if _, err := mod.ExportedFunction("set_families").Call(ctx, args...); err != nil {
		in.close(ctx)
		return nil, err
	}
	return in, nil
}

func (in *instance) close(ctx context.Context) { _ = in.mod.Close(ctx) }

// write copies b into the module's memory and returns where it is. The
// module takes ownership of it.
func (in *instance) write(ctx context.Context, b []byte) (uint64, error) {
	res, err := in.mod.ExportedFunction("alloc").Call(ctx, uint64(len(b)))
	if err != nil {
		return 0, err
	}
	if len(b) > 0 && !in.mod.Memory().Write(uint32(res[0]), b) {
		return 0, errors.New("resvg: out of memory")
	}
	return res[0], nil
}

// result is what render returns: the SVG's own size in CSS pixels, and
// the picture (none when only the size was asked for).
type result struct {
	Width, Height float64
	Pixels        *image.RGBA
}

// render draws an SVG at w × h pixels, fitted (keeping its proportions)
// or exact. The pixels come back raw and are encoded here: Go's PNG
// encoder is several times faster than the module's.
func (in *instance) render(ctx context.Context, svg []byte, w, h int, exact bool) (result, error) {
	p, err := in.write(ctx, svg)
	if err != nil {
		return result{}, err
	}
	ex := uint64(0)
	if exact {
		ex = 1
	}
	res, err := in.mod.ExportedFunction("render").Call(ctx, p, uint64(len(svg)), uint64(w), uint64(h), ex, 1)
	if err != nil {
		if ctx.Err() != nil {
			return result{}, fmt.Errorf("drawing the SVG took too long: %w", ctx.Err())
		}
		return result{}, fmt.Errorf("resvg: %w", err)
	}
	at := uint32(res[0])
	head, ok := in.mod.Memory().Read(at, 16)
	if !ok {
		return result{}, errors.New("resvg: bad result")
	}
	status := binary.LittleEndian.Uint32(head[0:])
	sw := math.Float32frombits(binary.LittleEndian.Uint32(head[4:]))
	sh := math.Float32frombits(binary.LittleEndian.Uint32(head[8:]))
	n := binary.LittleEndian.Uint32(head[12:])
	body, ok := in.mod.Memory().Read(at+16, n)
	if !ok {
		return result{}, errors.New("resvg: bad result")
	}
	if status != 0 {
		return result{}, fmt.Errorf("%w: %s", ErrInvalid, body)
	}
	r := result{Width: float64(sw), Height: float64(sh)}
	if len(body) >= 8 {
		pw := int(binary.LittleEndian.Uint32(body[0:]))
		ph := int(binary.LittleEndian.Uint32(body[4:]))
		if len(body) != 8+4*pw*ph {
			return result{}, errors.New("resvg: bad picture size")
		}
		// Copied out, since the module's memory goes with it. tiny-skia's
		// premultiplied RGBA is exactly Go's image.RGBA.
		r.Pixels = &image.RGBA{Pix: append([]byte(nil), body[8:]...), Stride: 4 * pw, Rect: image.Rect(0, 0, pw, ph)}
	}
	return r, nil
}

// encodePNG writes a picture as a PNG. Fast compression: these are
// working files, and on a page-sized sheet the best compression costs
// seconds for a few percent.
func encodePNG(img *image.RGBA) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err := enc.Encode(&b, img)
	return b.Bytes(), err
}

func run(ctx context.Context, svg []byte, w, h int, exact bool) (result, error) {
	in, err := newInstance(ctx)
	if err != nil {
		return result{}, err
	}
	defer in.close(ctx)
	return in.render(ctx, svg, w, h, exact)
}

// Fit draws an SVG as a PNG on a transparent background, keeping its
// proportions and fitting within w × h pixels.
func Fit(ctx context.Context, svg []byte, w, h int) ([]byte, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("size %d×%d", w, h)
	}
	r, err := run(ctx, svg, w, h, false)
	if err != nil {
		return nil, err
	}
	return encodePNG(r.Pixels)
}

// Exact draws an SVG as a PNG of exactly w × h pixels on a transparent
// background, stretching it if its proportions differ.
func Exact(ctx context.Context, svg []byte, w, h int) ([]byte, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("size %d×%d", w, h)
	}
	r, err := run(ctx, svg, w, h, true)
	if err != nil {
		return nil, err
	}
	return encodePNG(r.Pixels)
}

// Size is an SVG's own size in CSS pixels (96 per inch), from its width,
// height and viewBox.
func Size(ctx context.Context, svg []byte) (w, h float64, err error) {
	r, err := run(ctx, svg, 0, 0, false)
	return r.Width, r.Height, err
}

// Warm compiles the module ahead of the first render, which otherwise
// pays for it (about a second).
func Warm() error {
	setupOnce.Do(setup)
	return setupErr
}
