package processing

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
	"runtime/debug"

	"github.com/marcrleonard/stickerbed/bgremove"
)

// ErrNoSubject means background removal found nothing to keep, or nothing
// to remove: the picture has no clear subject.
var ErrNoSubject = errors.New("no clear subject found")

// ErrBadMask means an edited mask isn't a PNG of the picture's shape.
var ErrBadMask = errors.New("the edited mask doesn't fit the picture")

// MaxMaskSide is the most pixels an edited mask may have on either side.
// The upload form edits the 1600 px preview's mask.
const MaxMaskSide = 2048

// RemoveBackground makes the background of a PNG or JPEG transparent and
// returns an upright PNG. Without an edited mask, the subject is found by
// the U²-Netp model on a small copy. With one (a PNG the shape of the
// upright picture, whose alpha says what to keep: the upload form's
// brush), the model isn't run. Either way the mask is scaled up and
// becomes the picture's transparency. With crop, the empty canvas around
// the subject is trimmed off, leaving a small margin; otherwise the
// picture keeps its size.
//
// It holds an image-work slot throughout: a phone photo takes over a
// hundred megabytes here.
func RemoveBackground(ctx context.Context, data, edited []byte, crop bool) ([]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	// The decoded picture is tens of megabytes that Go would otherwise
	// keep until its next collection; hand it back before the next piece
	// of image work starts.
	defer debug.FreeOSMemory()
	img, err := decodeUpright(data)
	if err != nil {
		return nil, err
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var mask []byte
	mw, mh := bgremove.Size, bgremove.Size
	if edited == nil {
		if mask, err = modelMask(img); err != nil {
			return nil, err
		}
		applyMask(img, mask, mw, mh, true)
	} else {
		if mask, mw, mh, err = readMask(edited, w, h); err != nil {
			return nil, err
		}
		// The person chose what to keep; only a mask with nothing left
		// is refused.
		if keptShare(mask) < minSubject {
			return nil, ErrNoSubject
		}
		// Its edges were already firmed when the preview's mask was made.
		applyMask(img, mask, mw, mh, false)
	}
	box := img.Rect
	if crop {
		x0, y0, x1, y1 := subjectBox(mask, mw, mh, w, h)
		box = image.Rect(x0, y0, x1, y1)
	}
	return encodePNG(img, box)
}

// SubjectMask finds the subject of a PNG or JPEG and returns a PNG the
// size of the upright picture, black, opaque over the subject and
// transparent over the background. The upload form shows the cut-out from
// it, lets the person correct it with a brush, and sends it back to
// RemoveBackground.
func SubjectMask(ctx context.Context, data []byte) ([]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	defer debug.FreeOSMemory()
	img, err := decodeUpright(data)
	if err != nil {
		return nil, err
	}
	mask, err := modelMask(img)
	if err != nil {
		return nil, err
	}
	out := image.NewNRGBA(img.Rect)
	for i := 3; i < len(out.Pix); i += 4 {
		out.Pix[i] = 255
	}
	applyMask(out, mask, bgremove.Size, bgremove.Size, true)
	return encodePNG(out, out.Rect)
}

// modelMask runs the model on a small copy of the picture and checks it
// found a subject.
func modelMask(img *image.NRGBA) ([]byte, error) {
	mask, err := bgremove.Mask(shrunk(img, bgremove.Size))
	if err != nil {
		return nil, err
	}
	if !hasSubject(mask) {
		return nil, ErrNoSubject
	}
	return mask, nil
}

// readMask reads an edited mask's alpha, one byte per pixel. It must be a
// PNG of at most MaxMaskSide pixels a side, with the same proportions as
// the w×h picture (within 2 pixels, for rounding when it was scaled).
func readMask(data []byte, w, h int) (mask []byte, mw, mh int, err error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, ErrBadMask
	}
	mw, mh = cfg.Width, cfg.Height
	if mw < 1 || mh < 1 || mw > MaxMaskSide || mh > MaxMaskSide || abs(mh*w-mw*h) > 2*w {
		return nil, 0, 0, ErrBadMask
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, ErrBadMask
	}
	alpha := image.NewAlpha(image.Rect(0, 0, mw, mh))
	draw.Draw(alpha, alpha.Rect, src, src.Bounds().Min, draw.Src)
	return alpha.Pix, mw, mh, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// cropMargin is the share of the subject's longer side left empty around
// it when cropping, so the cut line's offset has artwork-free room.
const cropMargin = 0.03

// subjectBox finds the part of a w×h picture that its mw×mh mask keeps,
// grown by cropMargin and kept inside the picture. Faint mask values
// (under 10%) don't count, so a stray haze doesn't widen the box.
func subjectBox(mask []byte, mw, mh, w, h int) (x0, y0, x1, y1 int) {
	minX, minY, maxX, maxY := mw, mh, -1, -1
	for i, v := range mask {
		if v < 26 {
			continue
		}
		x, y := i%mw, i/mw
		minX, minY = min(minX, x), min(minY, y)
		maxX, maxY = max(maxX, x), max(maxY, y)
	}
	if maxX < 0 {
		return 0, 0, w, h
	}
	// Mask cells to picture pixels, covering each cell fully.
	sx, sy := float64(w)/float64(mw), float64(h)/float64(mh)
	fx0, fy0 := float64(minX)*sx, float64(minY)*sy
	fx1, fy1 := float64(maxX+1)*sx, float64(maxY+1)*sy
	pad := cropMargin * max(fx1-fx0, fy1-fy0)
	x0 = max(int(math.Floor(fx0-pad)), 0)
	y0 = max(int(math.Floor(fy0-pad)), 0)
	x1 = min(int(math.Ceil(fx1+pad)), w)
	y1 = min(int(math.Ceil(fy1+pad)), h)
	return x0, y0, x1, y1
}

// minSubject is the least share of the picture a cut-out must keep.
const minSubject = 0.01

// hasSubject reports whether the model's mask keeps a sensible share of
// the picture: more than a speck, and not all of it.
func hasSubject(mask []byte) bool {
	share := keptShare(mask)
	return share >= minSubject && share <= 0.98
}

// keptShare is the share of the mask at least half kept.
func keptShare(mask []byte) float64 {
	kept := 0
	for _, v := range mask {
		if v >= 128 {
			kept++
		}
	}
	return float64(kept) / float64(len(mask))
}
