package designs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/bgremove"
	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/database/dbq"
	"github.com/marcrleonard/stickerbed/jobs"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/storage"
)

// Job kinds. JobProcess makes the thumbnail and cut lines after upload;
// JobCutLines adds cut lines to designs processed before they existed.
const (
	JobProcess  = "design.process"
	JobCutLines = "design.cutline"
	// JobArtRadius measures designs processed before circle cuts existed.
	JobArtRadius = "design.artradius"
)

const (
	thumbnailSize = 600
	// PNG downloads of SVG designs are drawn this large on the longest
	// side: about 200 mm at 300 DPI, enough to print large stickers.
	printPNGSize = 2400
	// SVGs are drawn at this size for checks and the thumbnail.
	svgRasterSize = 1200
	// New designs default to this size on their longest side.
	defaultLongSideMM = 50.0
)

// Messages shown to the owner when processing fails.
const (
	msgFullyTransparent = "This image is completely transparent, so there's nothing to cut around. Check the export and upload it again."
	msgUnreadable       = "We couldn't read this file. Check that it opens in other apps, then upload it again."
	msgGaveUp           = "Something went wrong while preparing this sticker. Delete it and upload it again."
)

type Service struct {
	db    *pgxpool.Pool
	store *Store
	files storage.Files

	// OnDownload, if set, is told of every download of a design's file,
	// including each design on a sheet exported by userID, for counting.
	OnDownload func(ctx context.Context, designID, userID int64, format string) error
}

func NewService(db *pgxpool.Pool, store *Store, files storage.Files) *Service {
	return &Service{db: db, store: store, files: files}
}

// RegisterJobs adds the design jobs and periodic tasks to a runner.
func (s *Service) RegisterJobs(r *jobs.Runner) {
	r.Handle(JobProcess, s.process)
	r.Handle(JobCutLines, s.backfillCutLines)
	r.Handle(JobArtRadius, s.backfillArtRadius)
}

// FileError is a problem with the uploaded file that the user can fix.
type FileError struct{ Err error }

func (e FileError) Error() string { return e.Err.Error() }
func (e FileError) Unwrap() error { return e.Err }

// Create checks and stores an upload, then queues processing. The design is
// listed once processing finishes.
func (s *Service) Create(ctx context.Context, ownerID int64, file []byte, d Details) (int64, error) {
	file, err := fromHEIC(ctx, file)
	if err != nil {
		return 0, err
	}
	format, stored, err := CheckFile(file)
	if err != nil {
		return 0, FileError{err}
	}
	if d.RemoveBackground && format != FormatSVG {
		// The cut-out replaces the upload, as a PNG with transparency, so
		// everything after this treats it like any transparent image.
		if stored, err = removeBackground(ctx, stored, d.Mask, d.Crop); err != nil {
			return 0, err
		}
		format = FormatPNG
	}
	var id int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.store.q.WithTx(tx)
		var err error
		id, err = insertDesign(ctx, q, ownerID, format, d)
		if err != nil {
			return err
		}
		key := fmt.Sprintf("designs/%d/original.%s", id, format)
		if err := q.SetOriginalKey(ctx, dbq.SetOriginalKeyParams{ID: id, OriginalFileKey: key}); err != nil {
			return err
		}
		// Store the file before committing, so a committed design always
		// has its original. A failed commit can leave an orphaned object,
		// which is harmless.
		if err := s.files.Put(ctx, key, bytes.NewReader(stored), int64(len(stored)), contentType(format)); err != nil {
			return err
		}
		// A cut-out was already cropped (or deliberately not) above.
		return jobs.Enqueue(ctx, tx, JobProcess, processPayload{DesignID: id, Crop: d.Crop && !d.RemoveBackground})
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// fromHEIC turns a HEIC or HEIF photo into a JPEG, so the rest of the
// upload path only ever sees PNG, JPEG and SVG. Other files pass through.
func fromHEIC(ctx context.Context, file []byte) ([]byte, error) {
	if !IsHEIC(file) {
		return file, nil
	}
	if len(file) > MaxRasterBytes {
		return nil, FileError{ErrTooLarge}
	}
	jpeg, err := processing.HEICToJPEG(ctx, file, MaxDimension)
	switch {
	case errors.Is(err, processing.ErrTooBig):
		return nil, FileError{ErrTooManyPixels}
	case errors.Is(err, processing.ErrUnreadable):
		return nil, FileError{ErrBadImage}
	}
	return jpeg, err
}

// removeBackground cuts the subject out of a checked PNG or JPEG, with the
// uploader's edited mask if there is one. Problems the uploader can act
// on come back as a FileError.
func removeBackground(ctx context.Context, img, mask []byte, crop bool) ([]byte, error) {
	out, err := processing.RemoveBackground(ctx, img, mask, crop)
	if mask != nil && errors.Is(err, processing.ErrNoSubject) {
		return nil, FileError{ErrMaskErased}
	}
	return out, fileProblem(err)
}

// fileProblem turns background-removal errors the uploader can act on
// into a FileError.
func fileProblem(err error) error {
	switch {
	case errors.Is(err, processing.ErrNoSubject):
		return FileError{ErrNoSubject}
	case errors.Is(err, processing.ErrBadMask):
		return FileError{ErrBadMask}
	case errors.Is(err, processing.ErrUnreadable):
		return FileError{ErrBadImage}
	case errors.Is(err, bgremove.ErrUnavailable):
		return FileError{ErrNoRemover}
	}
	return err
}

// previewLongSide is the size of background-removal previews, and so of
// the masks the upload form edits. The subject is found on a much smaller
// copy either way, so the preview shows the same cut as the full-size
// upload.
const previewLongSide = 1600

// PreviewPhoto returns a small copy of a PNG, JPEG or HEIC upload in a
// format every browser can show, with its content type. It exists for
// HEIC photos, which most browsers can't display themselves. Nothing is
// stored.
func (s *Service) PreviewPhoto(ctx context.Context, file []byte) ([]byte, string, error) {
	file, err := fromHEIC(ctx, file)
	if err != nil {
		return nil, "", err
	}
	format, data, err := CheckFile(file)
	if err != nil {
		return nil, "", FileError{err}
	}
	if format == FormatSVG {
		return nil, "", FileError{ErrPreviewSVG}
	}
	small, err := processing.Shrink(ctx, data, previewLongSide, previewLongSide)
	if errors.Is(err, processing.ErrUnreadable) {
		return nil, "", FileError{ErrBadImage}
	}
	return small, contentType(format), err
}

// PreviewMask finds the subject of an upload and returns its mask, a PNG
// up to previewLongSide pixels a side (see processing.SubjectMask). The
// upload form shows the cut-out from it and lets the uploader correct it
// before sending it back with the upload. Nothing is stored.
func (s *Service) PreviewMask(ctx context.Context, file []byte) ([]byte, error) {
	file, err := fromHEIC(ctx, file)
	if err != nil {
		return nil, err
	}
	format, data, err := CheckFile(file)
	if err != nil {
		return nil, FileError{err}
	}
	if format == FormatSVG {
		return nil, FileError{ErrBackgroundSVG}
	}
	small, err := processing.Thumbnail(ctx, data, previewLongSide)
	if errors.Is(err, processing.ErrUnreadable) {
		return nil, FileError{ErrBadImage}
	}
	if err != nil {
		return nil, err
	}
	mask, err := processing.SubjectMask(ctx, small)
	return mask, fileProblem(err)
}

type processPayload struct {
	DesignID int64 `json:"design_id"`
	// Crop trims the empty canvas around the artwork before anything else.
	Crop bool `json:"crop,omitempty"`
}

func (s *Service) process(ctx context.Context, raw json.RawMessage) error {
	d, ok, err := s.loadForJob(ctx, raw)
	if !ok || d.Status != StatusProcessing {
		return err
	}
	var p processPayload
	_ = json.Unmarshal(raw, &p) // loadForJob already checked it parses
	return s.recordFailure(ctx, d, s.prepare(ctx, d, p.Crop))
}

// backfillCutLines makes cut lines for a design that was processed before
// cut lines existed.
func (s *Service) backfillCutLines(ctx context.Context, raw json.RawMessage) error {
	d, ok, err := s.loadForJob(ctx, raw)
	if !ok || d.Status != StatusReady || d.CutlinesKey != "" {
		return err
	}
	err = func() error {
		raster, err := s.raster(ctx, d)
		if err != nil {
			return err
		}
		info, err := processing.Inspect(ctx, raster)
		if err != nil {
			return asFailure(err)
		}
		cut, err := s.makeCutLines(ctx, d, raster, info)
		if err != nil {
			return err
		}
		return s.store.setCutLines(ctx, d.ID, cut)
	}()
	return s.recordFailure(ctx, d, err)
}

// backfillArtRadius measures how far a design's artwork reaches from the
// center of its canvas, for designs processed before that was recorded.
func (s *Service) backfillArtRadius(ctx context.Context, raw json.RawMessage) error {
	d, ok, err := s.loadForJob(ctx, raw)
	if !ok || d.Status != StatusReady || d.ArtRadius > 0 || d.WidthPx <= 0 {
		return err
	}
	radius := cutline.RectRadius(float64(d.HeightPx) / float64(d.WidthPx))
	if d.CutShape == CutContour && d.SilhouetteKey != "" {
		mask, err := s.readMask(ctx, d)
		if err != nil {
			return err
		}
		if r := cutline.ArtRadius(mask); r > 0 {
			radius = r
		}
	}
	return s.store.setArtRadius(ctx, d.ID, radius)
}

func (s *Service) loadForJob(ctx context.Context, raw json.RawMessage) (Design, bool, error) {
	var p processPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Design{}, false, jobs.Permanent(err)
	}
	d, err := s.store.Get(ctx, p.DesignID)
	if errors.Is(err, ErrNotFound) {
		return Design{}, false, nil // deleted before the job ran
	}
	return d, err == nil, err
}

// recordFailure marks the design failed when the file itself is the
// problem, or when the last retry has failed, so it never stays stuck.
func (s *Service) recordFailure(ctx context.Context, d Design, err error) error {
	if err == nil {
		return nil
	}
	var fail failure
	if errors.As(err, &fail) {
		if mErr := s.store.markFailed(ctx, d.ID, fail.message); mErr != nil {
			return mErr
		}
		return jobs.Permanent(err)
	}
	if jobs.IsLastAttempt(ctx) {
		if mErr := s.store.markFailed(ctx, d.ID, msgGaveUp); mErr != nil {
			slog.Error("mark design failed", "design", d.ID, "err", mErr)
		}
	}
	return err
}

// failure is a processing problem with the file itself, shown to the owner.
type failure struct {
	message string
	err     error
}

func (f failure) Error() string { return fmt.Sprintf("%s (%v)", f.message, f.err) }

// prepare is the first processing of an upload: thumbnail, cut lines, and
// for JPEGs a cleaned original.
func (s *Service) prepare(ctx context.Context, d Design, crop bool) error {
	if d.Format == FormatJPEG {
		if err := s.cleanJPEG(ctx, d); err != nil {
			return err
		}
	}
	if crop {
		if err := s.cropToArtwork(ctx, d); err != nil {
			return err
		}
	}
	raster, err := s.raster(ctx, d)
	if err != nil {
		return err
	}
	info, err := processing.Inspect(ctx, raster)
	if err != nil {
		return asFailure(err)
	}
	thumb, err := processing.WebThumbnail(ctx, raster, thumbnailSize)
	if err != nil {
		return asFailure(err)
	}
	thumbKey := derivedKey(d.ID, "thumb", "webp")
	if err := s.files.Put(ctx, thumbKey, bytes.NewReader(thumb), int64(len(thumb)), ThumbnailType(thumbKey)); err != nil {
		return err
	}
	cut, err := s.makeCutLines(ctx, d, raster, info)
	if err == nil {
		err = s.store.markReady(ctx, d.ID, info.Width, info.Height, DefaultWidthMM(info.Width, info.Height), thumbKey, cut)
	}
	if err != nil {
		// A retry writes new files under new names, so these would be
		// left in the bucket with nothing pointing at them.
		s.discard(ctx, thumbKey, cut.silhouetteKey, cut.cutlinesKey)
	}
	return err
}

// ThumbnailType is the content type of a stored thumbnail, from its key.
// Thumbnails are WebP; designs processed before that have PNG ones.
func ThumbnailType(key string) string {
	if strings.HasSuffix(key, ".webp") {
		return "image/webp"
	}
	return "image/png"
}

// discard deletes files written by a processing attempt that then failed.
// It runs even if the attempt was canceled (a shutdown, say).
func (s *Service) discard(ctx context.Context, keys ...string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, key := range keys {
		if key == "" {
			continue
		}
		if err := s.files.Delete(ctx, key); err != nil {
			slog.Warn("delete file from a failed attempt", "key", key, "err", err)
		}
	}
}

// cropToArtwork replaces the original with one whose canvas fits the
// artwork: a PNG loses its transparent margins, and an SVG gets a smaller
// viewBox, staying a vector. JPEGs have no transparency, so nothing to
// crop. Files that can't be cropped, or barely would be, are left alone.
func (s *Service) cropToArtwork(ctx context.Context, d Design) error {
	if d.Format == FormatJPEG {
		return nil
	}
	original, err := s.readFile(ctx, d.OriginalKey)
	if err != nil {
		return err
	}
	raster := original
	if d.Format == FormatSVG {
		if raster, err = processing.RasterizeSVG(ctx, original, svgRasterSize); err != nil {
			return asFailure(err)
		}
	}
	art, w, h, err := processing.ArtworkBox(ctx, raster)
	if err != nil {
		return asFailure(err)
	}
	box, worth := cropBox(art, w, h)
	if !worth {
		return nil
	}
	var cropped []byte
	if d.Format == FormatSVG {
		var ok bool
		if cropped, ok = CropSVG(original, w, h, box); !ok {
			return nil
		}
	} else if cropped, err = processing.Crop(ctx, original, box); err != nil {
		return asFailure(err)
	}
	return s.files.Put(ctx, d.OriginalKey, bytes.NewReader(cropped), int64(len(cropped)), contentType(d.Format))
}

// cropBox grows the artwork's box by a small margin (1% of its longer
// side, at least 2 pixels, for soft edges) inside a w×h picture. It
// reports false when cropping isn't worth it: nothing is visible, or less
// than 2% would come off both the width and the height.
func cropBox(art image.Rectangle, w, h int) (image.Rectangle, bool) {
	if art.Empty() {
		return image.Rectangle{}, false
	}
	margin := max(2, int(math.Ceil(0.01*float64(max(art.Dx(), art.Dy())))))
	box := art.Inset(-margin).Intersect(image.Rect(0, 0, w, h))
	if float64(box.Dx()) > 0.98*float64(w) && float64(box.Dy()) > 0.98*float64(h) {
		return image.Rectangle{}, false
	}
	return box, true
}

// cleanJPEG replaces the original with an upright copy without metadata
// (phone photos carry GPS). Nobody can download it until the design is ready.
func (s *Service) cleanJPEG(ctx context.Context, d Design) error {
	original, err := s.readFile(ctx, d.OriginalKey)
	if err != nil {
		return err
	}
	clean, err := processing.CleanJPEG(ctx, original)
	if err != nil {
		return asFailure(err)
	}
	return s.files.Put(ctx, d.OriginalKey, bytes.NewReader(clean), int64(len(clean)), contentType(FormatJPEG))
}

// raster returns the design as a PNG or JPEG to measure and trace: the
// original, or for SVG a drawing of it.
func (s *Service) raster(ctx context.Context, d Design) ([]byte, error) {
	original, err := s.readFile(ctx, d.OriginalKey)
	if err != nil {
		return nil, err
	}
	if d.Format != FormatSVG {
		return original, nil
	}
	raster, err := processing.RasterizeSVG(ctx, original, svgRasterSize)
	if err != nil {
		return nil, asFailure(err)
	}
	return raster, nil
}

// cutResult is what makeCutLines stored.
type cutResult struct {
	shape         string
	silhouetteKey string
	cutlinesKey   string
	artRadius     float64 // see Design.ArtRadius
}

func (c cutResult) radius() *float32 {
	if c.artRadius <= 0 {
		return nil
	}
	r := float32(c.artRadius)
	return &r
}

// makeCutLines stores the design's cut lines at every offset, and for
// contour cuts the artwork mask they were traced from. Images with no
// transparent pixels have no artwork edge, so they get a rounded rectangle.
func (s *Service) makeCutLines(ctx context.Context, d Design, raster []byte, info processing.Info) (cutResult, error) {
	widthMM := DefaultWidthMM(info.Width, info.Height)
	heightMM := widthMM * float64(info.Height) / float64(info.Width)
	res := cutResult{shape: CutRectangle}
	var set cutline.Set
	if info.Opaque {
		set = cutline.Rectangle(widthMM, heightMM)
		res.artRadius = cutline.RectRadius(heightMM / widthMM)
	} else {
		res.shape = CutContour
		mw, mh := maskSize(info.Width, info.Height)
		gray, err := processing.AlphaMask(ctx, raster, mw, mh)
		if err != nil {
			return res, asFailure(err)
		}
		mask, err := cutline.FromGray(mw, mh, gray, 128)
		if err != nil {
			return res, err
		}
		res.artRadius = cutline.ArtRadius(mask)
		set, err = cutline.Contour(mask, maskPxPerMM, tracer)
		if errors.Is(err, cutline.ErrEmpty) {
			return res, failure{msgFullyTransparent, err}
		}
		if err != nil {
			return res, err
		}
		pngMask, err := encodeMask(mask)
		if err != nil {
			return res, err
		}
		res.silhouetteKey = derivedKey(d.ID, "silhouette", "png")
		if err := s.files.Put(ctx, res.silhouetteKey, bytes.NewReader(pngMask), int64(len(pngMask)), "image/png"); err != nil {
			return res, err
		}
	}
	data, err := json.Marshal(set)
	if err != nil {
		return res, err
	}
	res.cutlinesKey = derivedKey(d.ID, "cutlines", "json")
	if err := s.files.Put(ctx, res.cutlinesKey, bytes.NewReader(data), int64(len(data)), "application/json"); err != nil {
		return res, err
	}
	return res, nil
}

// Masks are drawn at maskPxPerMM pixels per millimeter of the design's
// default size: 1000 px on the longest side, a resolution of 0.05 mm.
const maskPxPerMM = 20.0

// tracer smooths away pixel steps without moving the outline more than
// 0.03 mm (0.6 px at 20 px/mm).
var tracer = cutline.EdgeTracer{Tolerance: 0.6, SmoothPasses: 2}

func maskSize(w, h int) (int, int) {
	long := defaultLongSideMM * maskPxPerMM
	if w >= h {
		return int(long), max(1, int(math.Round(long*float64(h)/float64(w))))
	}
	return max(1, int(math.Round(long*float64(w)/float64(h)))), int(long)
}

// encodeMask stores a mask as a black-and-white PNG (white is artwork).
func encodeMask(m cutline.Mask) ([]byte, error) {
	img := image.NewGray(image.Rect(0, 0, m.W, m.H))
	for i, v := range m.Pix {
		if v {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}

// ErrNoCutLine means a design has no stored mask to trace a cut line from.
var ErrNoCutLine = errors.New("design has no cut line")

// CutPath returns the design's cut line when it is printed widthMM wide
// with an offset of offsetMM, as SVG path data in millimeters with the
// artwork's top-left corner at 0, 0. Unlike the stored cut lines, which are
// for the default size, the offset here is exact at any size.
func (s *Service) CutPath(ctx context.Context, d Design, widthMM, offsetMM float64) (string, error) {
	return s.CutPathFor(ctx, d, "", widthMM, offsetMM)
}

// CutPathFor is CutPath with a choice of shape: a preset ("circle",
// "square", "rectangle"), or empty for the cut line that follows the
// artwork.
func (s *Service) CutPathFor(ctx context.Context, d Design, preset string, widthMM, offsetMM float64) (string, error) {
	return s.Outliner(d).Path(ctx, preset, widthMM, offsetMM)
}

// Outliner traces one design's cut lines at any size and offset, reading
// its mask from storage at most once. A sheet export keeps one per design:
// each sticker needs up to three lines (the cut, an outline's inner edge
// and the bleed), and a sheet often has several copies of a sticker. It is
// not safe for concurrent use.
type Outliner struct {
	s    *Service
	d    Design
	mask *cutline.Mask
}

func (s *Service) Outliner(d Design) *Outliner { return &Outliner{s: s, d: d} }

// Path is CutPathFor for the Outliner's design.
func (o *Outliner) Path(ctx context.Context, preset string, widthMM, offsetMM float64) (string, error) {
	d := o.d
	heightMM := widthMM * float64(d.HeightPx) / float64(d.WidthPx)
	if preset != "" {
		return cutline.PresetPath(preset, widthMM, heightMM, d.Radius(), offsetMM), nil
	}
	if d.CutShape == CutRectangle {
		return cutline.RoundedRect(widthMM, heightMM, offsetMM), nil
	}
	if d.SilhouetteKey == "" {
		return "", ErrNoCutLine
	}
	if o.mask == nil {
		m, err := o.s.readMask(ctx, d)
		if err != nil {
			return "", err
		}
		o.mask = &m
	}
	mask := *o.mask
	// The mask is drawn at maskPxPerMM for the default size. Drawn scale
	// times bigger, an offset of offsetMM is offsetMM/scale at default size.
	scale := widthMM / (float64(mask.W) / maskPxPerMM)
	polys, err := cutline.OutlineAt(mask, maskPxPerMM, offsetMM/scale, tracer)
	if err != nil {
		return "", err
	}
	for _, p := range polys {
		for i := range p {
			p[i] = cutline.Point{X: p[i].X * scale, Y: p[i].Y * scale}
		}
	}
	return cutline.PathData(polys), nil
}

// readMask loads the stored artwork mask of a design that is cut along
// its artwork.
func (s *Service) readMask(ctx context.Context, d Design) (cutline.Mask, error) {
	raw, err := s.readFile(ctx, d.SilhouetteKey)
	if err != nil {
		return cutline.Mask{}, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return cutline.Mask{}, fmt.Errorf("decode mask: %w", err)
	}
	b := img.Bounds()
	mask := cutline.NewMask(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			if gray, _, _, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA(); gray >= 0x8000 {
				mask.Set(x, y, true)
			}
		}
	}
	return mask, nil
}

// PrintImage returns the design's artwork for printing widthMM wide at dpi:
// a PNG (or for JPEG designs a JPEG) no larger than the print needs. SVG
// designs are drawn at exactly that size.
func (s *Service) PrintImage(ctx context.Context, d Design, widthMM float64, dpi int) ([]byte, string, error) {
	heightMM := widthMM * float64(d.HeightPx) / float64(d.WidthPx)
	pxW := int(math.Ceil(widthMM / 25.4 * float64(dpi)))
	pxH := int(math.Ceil(heightMM / 25.4 * float64(dpi)))
	original, err := s.readFile(ctx, d.OriginalKey)
	if err != nil {
		return nil, "", err
	}
	if d.Format == FormatSVG {
		img, err := processing.RasterizeSVG(ctx, original, max(pxW, pxH))
		return img, contentType(FormatPNG), err
	}
	img, err := processing.Shrink(ctx, original, pxW, pxH)
	return img, contentType(d.Format), err
}

// OpenCutLines returns the stored cut-line JSON for a design.
func (s *Service) OpenCutLines(ctx context.Context, d Design) (io.ReadCloser, error) {
	if d.CutlinesKey == "" {
		return nil, ErrNotFound
	}
	r, err := s.files.Get(ctx, d.CutlinesKey)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNotFound
	}
	return r, err
}

// derivedKey names a file made from the original, with a random token so
// every processing run writes new keys and old URLs never show new files.
func derivedKey(id int64, name, ext string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return fmt.Sprintf("designs/%d/%s-%s.%s", id, name, hex.EncodeToString(b), ext)
}

func asFailure(err error) error {
	if errors.Is(err, processing.ErrUnreadable) {
		return failure{msgUnreadable, err}
	}
	return err
}

// DefaultWidthMM sizes new designs so the longest side is 50 mm, rounded to
// 0.1 mm.
func DefaultWidthMM(w, h int) float64 {
	if w <= 0 || h <= 0 {
		return defaultLongSideMM
	}
	mm := defaultLongSideMM * float64(w) / float64(max(w, h))
	return math.Round(mm*10) / 10
}

func (s *Service) readFile(ctx context.Context, key string) ([]byte, error) {
	r, err := s.files.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, MaxUploadSize+1))
}

// Delete removes a design and its files. Only the owner may delete.
func (s *Service) Delete(ctx context.Context, id, ownerID int64) error {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if d.OwnerID != ownerID {
		return ErrNotFound
	}
	if err := s.store.delete(ctx, id); err != nil {
		return err
	}
	for _, key := range []string{d.OriginalKey, d.ThumbnailKey, d.PrintPNGKey, d.SilhouetteKey, d.CutlinesKey} {
		if key == "" {
			continue
		}
		if err := s.files.Delete(ctx, key); err != nil {
			slog.Warn("delete design file", "design", id, "key", key, "err", err)
		}
	}
	return nil
}

// OpenThumbnail returns the thumbnail for a design the viewer may see.
// OpenPending opens the stored original of a design that is still
// processing, with its content type, so its page can show it while the
// thumbnail and cut lines are made. Only processing designs have one,
// and only their owners can see them (see Design.VisibleTo).
func (s *Service) OpenPending(ctx context.Context, d Design) (io.ReadCloser, string, error) {
	if d.Status != StatusProcessing || d.OriginalKey == "" {
		return nil, "", ErrNotFound
	}
	r, err := s.files.Get(ctx, d.OriginalKey)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, "", ErrNotFound
	}
	return r, contentType(d.Format), err
}

func (s *Service) OpenThumbnail(ctx context.Context, d Design) (io.ReadCloser, error) {
	if d.ThumbnailKey == "" {
		return nil, ErrNotFound
	}
	r, err := s.files.Get(ctx, d.ThumbnailKey)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNotFound
	}
	return r, err
}

// ErrFormatUnavailable means the design can't be downloaded in that format.
// Only SVG designs offer a second format (PNG).
var ErrFormatUnavailable = errors.New("format not available for this design")

// Formats lists the download formats a design offers: its own format, plus
// PNG for SVG designs.
func (d Design) Formats() []string {
	if d.Format == FormatSVG {
		return []string{FormatPNG, FormatSVG}
	}
	return []string{d.Format}
}

// Download is an open file ready to send.
type Download struct {
	Body        io.ReadCloser
	ContentType string
	Filename    string
}

// OpenDownload opens a ready design in the requested format for the user
// (OnDownload is told). Downloading needs an account.
func (s *Service) OpenDownload(ctx context.Context, d Design, format string, userID int64) (Download, error) {
	if d.Status != StatusReady {
		return Download{}, ErrNotFound
	}
	var key string
	switch {
	case format == d.Format:
		key = d.OriginalKey
	case format == FormatPNG && d.Format == FormatSVG:
		var err error
		if key, err = s.printPNG(ctx, d); err != nil {
			return Download{}, err
		}
	default:
		return Download{}, ErrFormatUnavailable
	}
	body, err := s.files.Get(ctx, key)
	if err != nil {
		return Download{}, err
	}
	if err := s.Downloaded(ctx, d.ID, userID, format); err != nil {
		body.Close()
		return Download{}, err
	}
	return Download{Body: body, ContentType: contentType(format), Filename: FileSlug(d.Title) + "." + format}, nil
}

// Downloaded tells OnDownload, if set, that the user downloaded the design.
func (s *Service) Downloaded(ctx context.Context, designID, userID int64, format string) error {
	if s.OnDownload == nil {
		return nil
	}
	return s.OnDownload(ctx, designID, userID, format)
}

// printPNG returns the key of the SVG design's print PNG, drawing and
// storing it on first use. Two requests at once may both draw it; the
// result is the same file.
func (s *Service) printPNG(ctx context.Context, d Design) (string, error) {
	if d.PrintPNGKey != "" {
		return d.PrintPNGKey, nil
	}
	svg, err := s.readFile(ctx, d.OriginalKey)
	if err != nil {
		return "", err
	}
	png, err := processing.RasterizeSVG(ctx, svg, printPNGSize)
	if err != nil {
		return "", err
	}
	key := derivedKey(d.ID, "print", "png")
	if err := s.files.Put(ctx, key, bytes.NewReader(png), int64(len(png)), "image/png"); err != nil {
		return "", err
	}
	return key, s.store.setPrintPNGKey(ctx, d.ID, key)
}

// FileSlug turns a title into a safe download file name stem:
// "Jack-o'-lantern!" becomes "jack-o-lantern".
func FileSlug(title string) string {
	slug := NormalizeTag(strings.ReplaceAll(title, "'", ""))
	if slug == "" {
		return "sticker"
	}
	return slug
}

func contentType(format string) string {
	switch format {
	case FormatSVG:
		return "image/svg+xml"
	case FormatJPEG:
		return "image/jpeg"
	}
	return "image/png"
}
