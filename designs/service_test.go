package designs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/jobs"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/storage"
	"github.com/marcrleonard/stickerbed/users"
)

func TestDefaultWidthMM(t *testing.T) {
	tests := []struct {
		w, h int
		want float64
	}{
		{100, 100, 50},
		{200, 100, 50},
		{100, 300, 16.7},
		{0, 0, 50},
	}
	for _, tt := range tests {
		if got := DefaultWidthMM(tt.w, tt.h); got != tt.want {
			t.Errorf("DefaultWidthMM(%d, %d) = %v, want %v", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestEnlargement(t *testing.T) {
	tests := []struct {
		name      string
		d         Design
		widthMM   float64
		wantSharp float64
		want      float64
	}{
		// 600 px at 300 DPI is 2 in.
		{"PNG at its own size", Design{Format: FormatPNG, WidthPx: 600}, 50.8, 50.8, 1},
		{"PNG twice its size", Design{Format: FormatPNG, WidthPx: 600}, 101.6, 50.8, 2},
		{"PNG smaller", Design{Format: FormatPNG, WidthPx: 600}, 25.4, 50.8, 0.5},
		{"JPEG", Design{Format: FormatJPEG, WidthPx: 1200}, 152.4, 101.6, 1.5},
		{"SVG is never enlarged", Design{Format: FormatSVG, WidthPx: 1200}, 200, 0, 0},
		{"not processed yet", Design{Format: FormatPNG}, 50, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.SharpWidthMM(300); math.Abs(got-tt.wantSharp) > 1e-9 {
				t.Errorf("SharpWidthMM = %v, want %v", got, tt.wantSharp)
			}
			if got := tt.d.Enlargement(tt.widthMM, 300); math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("Enlargement(%v) = %v, want %v", tt.widthMM, got, tt.want)
			}
		})
	}
}

func TestFileVersion(t *testing.T) {
	created := time.Date(2026, 10, 2, 14, 0, 0, 0, time.UTC)
	base := Design{ID: 19, CreatedAt: created}
	v := base.FileVersion("designs/19/thumb-aaa.png")
	tests := []struct {
		name string
		d    Design
		key  string
		same bool
	}{
		{"same design and file", base, "designs/19/thumb-aaa.png", true},
		{"file reprocessed", base, "designs/19/thumb-bbb.png", false},
		{"ID reused after a reset", Design{ID: 19, CreatedAt: created.Add(time.Second)}, "designs/19/thumb-aaa.png", false},
		{"other design", Design{ID: 20, CreatedAt: created}, "designs/19/thumb-aaa.png", false},
	}
	for _, tt := range tests {
		if got := tt.d.FileVersion(tt.key); (got == v) != tt.same {
			t.Errorf("%s: version %s vs %s, same=%v", tt.name, got, v, tt.same)
		}
	}
	if len(v) != 12 {
		t.Errorf("version %q should be 12 hex characters", v)
	}
}

func TestFileSlug(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Jack-o'-lantern", "jack-o-lantern"},
		{"Done!", "done"},
		{"  Stay   curious ", "stay-curious"},
		{"日本", "sticker"},
	}
	for _, tt := range tests {
		if got := FileSlug(tt.in); got != tt.want {
			t.Errorf("FileSlug(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestVisibleTo(t *testing.T) {
	listed := Design{OwnerID: 1, Visibility: VisibilityPublic, Status: StatusReady}
	tests := []struct {
		name   string
		d      Design
		viewer int64
		want   bool
	}{
		{"public ready, signed out", listed, 0, true},
		{"private, other user", Design{OwnerID: 1, Visibility: VisibilityPrivate, Status: StatusReady}, 2, false},
		{"private, owner", Design{OwnerID: 1, Visibility: VisibilityPrivate, Status: StatusReady}, 1, true},
		{"processing, signed out", Design{OwnerID: 1, Visibility: VisibilityPublic, Status: StatusProcessing}, 0, false},
		{"hidden, other user", Design{OwnerID: 1, Visibility: VisibilityPublic, Status: StatusReady, IsHidden: true}, 2, false},
		{"hidden, owner", Design{OwnerID: 1, Visibility: VisibilityPublic, Status: StatusReady, IsHidden: true}, 1, true},
	}
	for _, tt := range tests {
		if got := tt.d.VisibleTo(tt.viewer); got != tt.want {
			t.Errorf("%s: VisibleTo = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// The integration test needs Postgres, the S3 store and the image tools,
// so it runs inside the dev container:
//
//	docker compose exec -e TEST_DATABASE_URL=... -e TEST_S3_ENDPOINT=http://s3:8333 app go test ./internal/designs
type harness struct {
	svc    *Service
	store  *Store
	runner *jobs.Runner
	owner  users.User
	other  users.User
}

func newHarness(t *testing.T) harness {
	t.Helper()
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	if err := processing.Available(); err != nil {
		t.Skip(err)
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	m, err := database.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewDir(sharedTestFiles)
	if err != nil {
		t.Fatal(err)
	}
	us := users.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano() % 1e9)
	owner, err := us.DevSignIn(ctx, "owner_"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	other, err := us.DevSignIn(ctx, "other_"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []int64{owner.ID, other.ID})
	})
	store := NewStore(pool)
	svc := NewService(pool, store, files)
	runner := jobs.NewRunner(pool, 1)
	svc.RegisterJobs(runner)
	return harness{svc: svc, store: store, runner: runner, owner: owner, other: other}
}

func (h harness) processAll(t *testing.T) {
	t.Helper()
	if err := h.runner.Drain(context.Background(), 60*time.Second); err != nil {
		t.Fatal(err)
	}
}

func transparentPNG(t *testing.T, w, h int, opaque bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if opaque || (x > w/4 && x < 3*w/4) {
				img.Set(x, y, color.NRGBA{18, 165, 148, 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// opaqueRGBA makes a PNG with an alpha channel where every pixel is opaque.
// Go's encoder drops the alpha channel in that case, so use ImageMagick.
func opaqueRGBA(t *testing.T) []byte {
	t.Helper()
	out, err := exec.Command("magick", "-size", "50x50", "xc:teal", "-define", "png:color-type=6", "png:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func details(title, visibility, tags string) Details {
	return Details{Title: title, Visibility: visibility, Categories: []string{"space"}, Tags: ParseTags(tags)}
}

func TestUploadProcessListDelete(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	unique := fmt.Sprintf("zq%d", time.Now().UnixNano()%1e9) // a tag nobody else uses

	pub, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 400, 200, false), details("Public comet", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}
	priv, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 100, 100, false), details("Private comet", VisibilityPrivate, unique))
	if err != nil {
		t.Fatal(err)
	}
	// Images with no transparent pixels are accepted and cut as rectangles,
	// whether or not the PNG has an alpha channel. They use another tag so
	// the search checks below stay focused.
	other := unique + "x"
	flat, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 50, 50, true), details("Flat comet", VisibilityPublic, other))
	if err != nil {
		t.Fatal(err)
	}
	opaque, err := h.svc.Create(ctx, h.owner.ID, opaqueRGBA(t), details("Opaque comet", VisibilityPublic, other))
	if err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10" onload="x()"><script>x()</script><circle cx="5" cy="5" r="5" fill="red"/></svg>`)
	vec, err := h.svc.Create(ctx, h.owner.ID, svg, details("Vector comet", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}

	// Nothing is listed until processing runs.
	if got := search(t, h, unique); len(got) != 0 {
		t.Fatalf("listed before processing: %v", got)
	}
	h.processAll(t)

	d, err := h.store.Get(ctx, pub)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != StatusReady || d.WidthPx != 400 || d.HeightPx != 200 || d.DefaultWidthMM != 50 || d.ThumbnailKey == "" || d.CutShape != CutContour {
		t.Errorf("public design after processing = %+v", d)
	}
	if len(d.Categories) != 1 || d.Categories[0].Slug != "space" || len(d.Tags) != 1 {
		t.Errorf("categories %v tags %v", d.Categories, d.Tags)
	}
	thumb, err := h.svc.OpenThumbnail(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	thumb.Close()
	// Thumbnails are WebP, transparent or not.
	if ThumbnailType(d.ThumbnailKey) != "image/webp" {
		t.Errorf("transparent design's thumbnail is %s", d.ThumbnailKey)
	}

	for _, id := range []int64{flat, opaque} {
		o, _ := h.store.Get(ctx, id)
		if ThumbnailType(o.ThumbnailKey) != "image/webp" {
			t.Errorf("%s: thumbnail %s, want a WebP", o.Title, o.ThumbnailKey)
		}
		if o.Status != StatusReady || o.CutShape != CutRectangle || o.CutlinesKey == "" || o.SilhouetteKey != "" {
			t.Errorf("%s: status %q cut %q keys %q %q, want ready rectangle with cut lines and no mask",
				o.Title, o.Status, o.CutShape, o.CutlinesKey, o.SilhouetteKey)
		}
	}
	// The contour design's cut lines cover every offset and grow with it.
	set := readCutLines(t, h, d)
	if set.Shape != cutline.ShapeContour || len(set.Lines) != 11 || d.SilhouetteKey == "" {
		t.Fatalf("cut lines: shape %q, %d lines, mask %q", set.Shape, len(set.Lines), d.SilhouetteKey)
	}
	for i := 1; i < len(set.Lines); i++ {
		if set.Lines[i].Bounds[2] <= set.Lines[i-1].Bounds[2] {
			t.Errorf("offset %v is not wider than %v", set.Lines[i].OffsetMM, set.Lines[i-1].OffsetMM)
		}
	}
	v, _ := h.store.Get(ctx, vec)
	if v.Status != StatusReady || v.WidthPx != svgRasterSize {
		t.Errorf("svg design: %+v", v)
	}

	// Search by tag and by title; private and failed designs stay out.
	if got := search(t, h, unique); strings.Join(got, ",") != "Vector comet,Public comet" {
		t.Errorf("tag search = %v", got)
	}
	ownerAll, err := h.store.List(ctx, ListOptions{OwnerID: h.owner.ID, IncludeUnlisted: true, Limit: 10})
	if err != nil || len(ownerAll) != 5 {
		t.Errorf("owner listing has %d designs (err %v), want 5", len(ownerAll), err)
	}
	if n, _ := h.store.CountByOwner(ctx, h.owner.ID, false); n != 4 {
		t.Errorf("public count = %d, want 4", n)
	}

	// Only the owner can change visibility. Making the private design public
	// lists it; making it private again hides it.
	if err := h.store.SetVisibility(ctx, priv, h.other.ID, VisibilityPublic); !errors.Is(err, ErrNotFound) {
		t.Errorf("visibility change by other user: err = %v, want ErrNotFound", err)
	}
	if err := h.store.SetVisibility(ctx, priv, h.owner.ID, VisibilityPublic); err != nil {
		t.Fatal(err)
	}
	if got := search(t, h, unique); len(got) != 3 {
		t.Errorf("after making public, search = %v, want 3 results", got)
	}
	if err := h.store.SetVisibility(ctx, priv, h.owner.ID, VisibilityPrivate); err != nil {
		t.Fatal(err)
	}
	if got := search(t, h, unique); len(got) != 2 {
		t.Errorf("after making private again, search = %v, want 2 results", got)
	}

	// Only the owner can delete.
	if err := h.svc.Delete(ctx, priv, h.other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete by other user: err = %v, want ErrNotFound", err)
	}
	for _, id := range []int64{pub, priv, flat, opaque, vec} {
		if err := h.svc.Delete(ctx, id, h.owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.OpenThumbnail(ctx, d); err == nil {
		t.Error("thumbnail still readable after delete")
	}
}

func readCutLines(t *testing.T, h harness, d Design) cutline.Set {
	t.Helper()
	r, err := h.svc.OpenCutLines(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var set cutline.Set
	if err := json.NewDecoder(r).Decode(&set); err != nil {
		t.Fatal(err)
	}
	return set
}

func TestFullyTransparentFails(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	blank := encodeTestPNG(t, image.NewNRGBA(image.Rect(0, 0, 60, 60)))
	id, err := h.svc.Create(ctx, h.owner.ID, blank, details("Nothing here", VisibilityPublic, "blank"))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, _ := h.store.Get(ctx, id)
	if d.Status != StatusFailed || d.StatusMessage != msgFullyTransparent {
		t.Errorf("status %q message %q", d.Status, d.StatusMessage)
	}
	if err := h.svc.Delete(ctx, id, h.owner.ID); err != nil {
		t.Fatal(err)
	}
}

func TestBackfillCutLines(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 80, 40, false), details("Old design", VisibilityPublic, "old"))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	// Make it look like a design processed before cut lines existed.
	if _, err := h.svc.db.Exec(ctx, `UPDATE designs SET cutlines_key = '', silhouette_key = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Enqueue(ctx, h.svc.db, JobCutLines, processPayload{DesignID: id}); err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, _ := h.store.Get(ctx, id)
	if d.Status != StatusReady || d.CutlinesKey == "" || d.SilhouetteKey == "" || d.CutShape != CutContour {
		t.Errorf("after backfill: %+v", d)
	}
	if set := readCutLines(t, h, d); len(set.Lines) != 11 {
		t.Errorf("backfilled %d lines", len(set.Lines))
	}
	if err := h.svc.Delete(ctx, id, h.owner.ID); err != nil {
		t.Fatal(err)
	}
}

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func search(t *testing.T, h harness, q string) []string {
	t.Helper()
	list, err := h.store.List(context.Background(), ListOptions{Query: q, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, d := range list {
		titles = append(titles, d.Title)
	}
	return titles
}

func TestJPEGIsUprightAndStripped(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// A 40×20 photo with a comment standing in for private metadata, then
	// tagged "rotate 90°" the way phones do it.
	photo, err := exec.Command("magick", "-size", "40x20", "xc:orange",
		"-set", "comment", "taken at home", "jpeg:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	photo = withEXIFOrientation(photo, 6)
	id, err := h.svc.Create(ctx, h.owner.ID, photo, details("Photo sticker", VisibilityPublic, "photo"))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != FormatJPEG || d.Status != StatusReady || d.CutShape != CutRectangle || d.WidthPx != 20 || d.HeightPx != 40 {
		t.Errorf("jpeg design = format %s status %s cut %s size %dx%d", d.Format, d.Status, d.CutShape, d.WidthPx, d.HeightPx)
	}
	if got := d.Formats(); len(got) != 1 || got[0] != FormatJPEG {
		t.Errorf("formats = %v", got)
	}
	dl, err := h.svc.OpenDownload(ctx, d, FormatJPEG, h.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	cmd := exec.Command("magick", "jpeg:-", "-format", "%w %h %[orientation] [%c]", "info:")
	cmd.Stdin = bytes.NewReader(stored)
	info, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(info); got != "20 40 Undefined []" {
		t.Errorf("downloaded JPEG = %q, want upright 20x40 with no orientation tag or comment", got)
	}
	if dl.Filename != "photo-sticker.jpg" || dl.ContentType != "image/jpeg" {
		t.Errorf("download = %q %q", dl.Filename, dl.ContentType)
	}
	if err := h.svc.Delete(ctx, id, h.owner.ID); err != nil {
		t.Fatal(err)
	}
}

// withEXIFOrientation inserts a minimal EXIF block holding only the
// orientation tag right after the JPEG's start marker. ImageMagick won't
// write one into an image that has no EXIF data already.
func withEXIFOrientation(jpeg []byte, orientation byte) []byte {
	exif := []byte("Exif\x00\x00" +
		"MM\x00\x2a\x00\x00\x00\x08" + // big-endian TIFF header, first IFD at 8
		"\x00\x01" + // one entry
		"\x01\x12\x00\x03\x00\x00\x00\x01") // Orientation, SHORT, count 1
	exif = append(exif, 0, orientation, 0, 0, 0, 0, 0, 0) // value, then no next IFD
	segment := append([]byte{0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	out := append([]byte{}, jpeg[:2]...)
	out = append(out, segment...)
	return append(out, jpeg[2:]...)
}

func TestOpenDownload(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	unique := fmt.Sprintf("zt%d", time.Now().UnixNano()%1e9)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4" fill="red"/></svg>`)
	a, err := h.svc.Create(ctx, h.owner.ID, svg, details("Alpha", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 40, 40, false), details("Beta", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	type download struct {
		design, user int64
		format       string
	}
	var told []download
	h.svc.OnDownload = func(ctx context.Context, designID, userID int64, format string) error {
		told = append(told, download{designID, userID, format})
		return nil
	}
	t.Cleanup(func() { h.svc.OnDownload = nil })

	// SVG designs offer both formats, PNG designs only PNG.
	da, _ := h.store.Get(ctx, a)
	for _, format := range []string{FormatSVG, FormatPNG} {
		dl, err := h.svc.OpenDownload(ctx, da, format, h.other.ID)
		if err != nil {
			t.Fatalf("download %s: %v", format, err)
		}
		dl.Body.Close()
		if dl.Filename != "alpha."+format {
			t.Errorf("filename = %q", dl.Filename)
		}
		da, _ = h.store.Get(ctx, a) // pick up the cached print PNG key
	}
	if da.PrintPNGKey == "" {
		t.Error("the print PNG wasn't kept")
	}
	if want := []download{{a, h.other.ID, FormatSVG}, {a, h.other.ID, FormatPNG}}; !slices.Equal(told, want) {
		t.Errorf("OnDownload told %v, want %v", told, want)
	}
	db, _ := h.store.Get(ctx, b)
	if _, err := h.svc.OpenDownload(ctx, db, FormatSVG, h.other.ID); !errors.Is(err, ErrFormatUnavailable) {
		t.Errorf("SVG of a PNG design: err = %v", err)
	}
	for _, id := range []int64{a, b} {
		if err := h.svc.Delete(ctx, id, h.owner.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRemoveBackgroundOnUpload(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	photo, err := exec.Command("magick", "-size", "300x200", "gradient:skyblue-seagreen",
		"-fill", "#dd3333", "-draw", "circle 150,100 150,40", "jpeg:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	cut := details("Cut-out ball", VisibilityPublic, "ball")
	cut.RemoveBackground = true
	id, err := h.svc.Create(ctx, h.owner.ID, photo, cut)
	if errors.Is(err, ErrNoRemover) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// The JPEG became a transparent PNG, so the cut line follows the ball
	// instead of the photo's rectangle.
	if d.Format != FormatPNG || d.Status != StatusReady || d.CutShape != CutContour {
		t.Errorf("design = format %s status %s cut %s, want png ready contour", d.Format, d.Status, d.CutShape)
	}
	if d.WidthPx != 300 || d.HeightPx != 200 {
		t.Errorf("uncropped design is %dx%d, want the photo's 300x200", d.WidthPx, d.HeightPx)
	}

	// Cropped to the subject, the canvas shrinks to the 120 px ball.
	cut.Crop = true
	cid, err := h.svc.Create(ctx, h.owner.ID, photo, cut)
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	if c, _ := h.store.Get(ctx, cid); c.WidthPx > 150 || c.HeightPx > 150 || c.WidthPx < 120 {
		t.Errorf("cropped design is %dx%d, want about 130x130", c.WidthPx, c.HeightPx)
	}

	flat, err := exec.Command("magick", "-size", "200x200", "xc:#88aacc", "png:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Create(ctx, h.owner.ID, flat, cut); !errors.Is(err, ErrNoSubject) {
		t.Errorf("flat color: err = %v, want ErrNoSubject", err)
	}
	if _, err := h.svc.PreviewMask(ctx, flat); !errors.Is(err, ErrNoSubject) {
		t.Errorf("flat color preview: err = %v, want ErrNoSubject", err)
	}

	// SVGs ignore the option and can't be previewed.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>`)
	sid, err := h.svc.Create(ctx, h.owner.ID, svg, cut)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := h.store.Get(ctx, sid); s.Format != FormatSVG {
		t.Errorf("svg stored as %s", s.Format)
	}
	if _, err := h.svc.PreviewMask(ctx, svg); !errors.Is(err, ErrBackgroundSVG) {
		t.Errorf("svg preview: err = %v, want ErrBackgroundSVG", err)
	}
	if png, err := h.svc.PreviewMask(ctx, photo); err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Errorf("photo preview: err = %v, PNG = %v", err, bytes.HasPrefix(png, []byte("\x89PNG")))
	}
}

func TestIsHEIC(t *testing.T) {
	box := func(brand string) []byte { return []byte("\x00\x00\x00\x18ftyp" + brand + "\x00\x00\x00\x00") }
	tests := []struct {
		name string
		data []byte
		want bool
	}{
		{"iPhone photo", box("heic"), true},
		{"generic HEIF", box("mif1"), true},
		{"AVIF is a different format", box("avif"), false},
		{"MP4 video", box("isom"), false},
		{"PNG", []byte("\x89PNG\r\n\x1a\n0000"), false},
		{"too short", []byte("ftyp"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsHEIC(tt.data); got != tt.want {
				t.Errorf("IsHEIC = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHEICUpload(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	heic, err := os.ReadFile("../processing/testdata/ball.heic") // 300×200
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.svc.Create(ctx, h.owner.ID, heic, details("Phone photo", VisibilityPublic, "phone"))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// Stored as a JPEG, so it behaves like any photo: a rectangle cut.
	if d.Format != FormatJPEG || d.Status != StatusReady || d.CutShape != CutRectangle || d.WidthPx != 300 || d.HeightPx != 200 {
		t.Errorf("heic design = format %s status %s cut %s size %dx%d", d.Format, d.Status, d.CutShape, d.WidthPx, d.HeightPx)
	}

	// Browsers can't show HEIC, so the form asks for a JPEG copy.
	small, kind, err := h.svc.PreviewPhoto(ctx, heic)
	if err != nil || kind != "image/jpeg" || !bytes.HasPrefix(small, []byte("\xff\xd8\xff")) {
		t.Errorf("HEIC preview: err = %v, type %q", err, kind)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>`)
	if _, _, err := h.svc.PreviewPhoto(ctx, svg); !errors.Is(err, ErrPreviewSVG) {
		t.Errorf("SVG preview: err = %v, want ErrPreviewSVG", err)
	}

	damaged := append([]byte{}, heic[:200]...)
	if _, err := h.svc.Create(ctx, h.owner.ID, damaged, details("Broken", VisibilityPublic, "phone")); !errors.Is(err, ErrBadImage) {
		t.Errorf("damaged HEIC: err = %v, want ErrBadImage", err)
	}

	cut := details("Phone cut-out", VisibilityPublic, "phone")
	cut.RemoveBackground = true
	cid, err := h.svc.Create(ctx, h.owner.ID, heic, cut)
	if errors.Is(err, ErrNoRemover) {
		t.Skip("built without the onnx tag")
	}
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := h.store.Get(ctx, cid); c.Format != FormatPNG {
		t.Errorf("HEIC with background removal stored as %s, want png", c.Format)
	}
}

func TestCropBox(t *testing.T) {
	tests := []struct {
		name  string
		art   image.Rectangle
		w, h  int
		want  image.Rectangle
		worth bool
	}{
		{"artwork in the middle", image.Rect(300, 200, 700, 400), 1000, 600, image.Rect(296, 196, 704, 404), true},
		{"small artwork gets the 2 px margin", image.Rect(40, 40, 60, 60), 100, 100, image.Rect(38, 38, 62, 62), true},
		{"margin stops at the edge", image.Rect(0, 100, 500, 300), 1000, 600, image.Rect(0, 95, 505, 305), true},
		{"wide margin on one side only", image.Rect(0, 0, 1000, 300), 1000, 600, image.Rect(0, 0, 1000, 310), true},
		{"already tight", image.Rect(5, 5, 995, 595), 1000, 600, image.Rectangle{}, false},
		{"nothing visible", image.Rectangle{}, 1000, 600, image.Rectangle{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, worth := cropBox(tt.art, tt.w, tt.h)
			if got != tt.want || worth != tt.worth {
				t.Errorf("cropBox = %v, %v; want %v, %v", got, worth, tt.want, tt.worth)
			}
		})
	}
}

func TestCropOnUpload(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// 400×300, visible only in a 100×100 square.
	img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	for y := 100; y < 200; y++ {
		for x := 200; x < 300; x++ {
			img.Set(x, y, color.NRGBA{30, 120, 200, 255})
		}
	}
	margined := encodeTestPNG(t, img)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="80mm" height="60mm" viewBox="0 0 400 300"><rect x="200" y="100" width="100" height="100" fill="#1e78c8"/></svg>`)

	crop := details("Cropped", VisibilityPublic, "crop")
	crop.Crop = true
	keep := details("Kept whole", VisibilityPublic, "crop")
	ids := map[string]int64{}
	for name, up := range map[string]struct {
		file []byte
		d    Details
	}{"png cropped": {margined, crop}, "png kept": {margined, keep}, "svg cropped": {svg, crop}, "svg kept": {svg, keep}} {
		id, err := h.svc.Create(ctx, h.owner.ID, up.file, up.d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ids[name] = id
	}
	h.processAll(t)
	size := func(name string) (int, int) {
		d, err := h.store.Get(ctx, ids[name])
		if err != nil || d.Status != StatusReady {
			t.Fatalf("%s: status %s, err %v", name, d.Status, err)
		}
		return d.WidthPx, d.HeightPx
	}
	if w, hh := size("png cropped"); w != 104 || hh != 104 {
		t.Errorf("cropped PNG is %dx%d, want 104x104 (the square plus a 2 px margin)", w, hh)
	}
	if w, hh := size("png kept"); w != 400 || hh != 300 {
		t.Errorf("uncropped PNG is %dx%d, want 400x300", w, hh)
	}
	// SVGs are drawn 1200 px on their longer side, so only proportions show.
	if w, hh := size("svg cropped"); w != hh {
		t.Errorf("cropped SVG is %dx%d, want square", w, hh)
	}
	if w, hh := size("svg kept"); w*3 != hh*4 {
		t.Errorf("uncropped SVG is %dx%d, want 4:3", w, hh)
	}
	// The cropped SVG is still an SVG, with a smaller canvas and size.
	d, _ := h.store.Get(ctx, ids["svg cropped"])
	dl, err := h.svc.OpenDownload(ctx, d, FormatSVG, h.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	// The margin is 1% of the artwork as drawn at 1200 px (3 px), which is
	// one unit of this file.
	if !bytes.Contains(stored, []byte(`viewBox="199 99 102 102"`)) || !bytes.Contains(stored, []byte(`width="20.4mm" height="20.4mm"`)) {
		t.Errorf("stored SVG root = %.200s", stored)
	}
}

func TestValidOffset(t *testing.T) {
	tests := []struct {
		mm   float64
		want bool
	}{{0, true}, {0.5, true}, {2, true}, {5, true}, {5.5, false}, {-0.5, false}, {1.2, false}, {math.NaN(), false}}
	for _, tt := range tests {
		if got := validOffset(tt.mm); got != tt.want {
			t.Errorf("validOffset(%v) = %v, want %v", tt.mm, got, tt.want)
		}
	}
}

func TestSetCutOffset(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 80, 40, false), details("Offset me", VisibilityPublic, "offset"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := h.store.Get(ctx, id)
	if d.CutOffsetMM != nil || d.CutOffset() != cutline.DefaultOffsetMM {
		t.Errorf("new design: saved offset %v, CutOffset %v; want none and the default", d.CutOffsetMM, d.CutOffset())
	}
	if err := h.store.SetCutOffset(ctx, id, h.owner.ID, 3.5); err != nil {
		t.Fatal(err)
	}
	if d, _ = h.store.Get(ctx, id); d.CutOffset() != 3.5 {
		t.Errorf("after saving 3.5: CutOffset = %v", d.CutOffset())
	}
	if err := h.store.SetCutOffset(ctx, id, h.owner.ID+999, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's design: err = %v, want ErrNotFound", err)
	}
	if err := h.store.SetCutOffset(ctx, id, h.owner.ID, 1.3); !errors.Is(err, ErrBadOffset) {
		t.Errorf("off-step offset: err = %v, want ErrBadOffset", err)
	}
}

func TestCutPresets(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// A 200×200 canvas with a disc of radius 60 in the middle, and an
	// opaque 200×100 picture.
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			if (x-100)*(x-100)+(y-100)*(y-100) < 60*60 {
				img.Set(x, y, color.NRGBA{200, 30, 30, 255})
			}
		}
	}
	discID, err := h.svc.Create(ctx, h.owner.ID, encodeTestPNG(t, img), details("Disc", VisibilityPublic, "shape"))
	if err != nil {
		t.Fatal(err)
	}
	photoID, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 200, 100, true), details("Photo", VisibilityPublic, "shape"))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	disc, _ := h.store.Get(ctx, discID)
	photo, _ := h.store.Get(ctx, photoID)

	// The disc reaches 60 of 200 px from the center; the photo, its corners.
	if r := disc.Radius(); r < 0.30 || r > 0.31 {
		t.Errorf("disc radius = %.4f, want about 0.30", r)
	}
	if r, want := photo.Radius(), cutline.RectRadius(0.5); math.Abs(r-want) > 1e-6 {
		t.Errorf("photo radius = %.4f, want %.4f", r, want)
	}

	// At 50 mm wide with a 2 mm offset, the disc's circle has a radius of
	// about 0.30 × 50 + 2 = 17 mm around the center, 25, 25.
	circle, err := h.svc.CutPathFor(ctx, disc, cutline.PresetCircle, 50, 2)
	if err != nil {
		t.Fatal(err)
	}
	var x, y, r float64
	if _, err := fmt.Sscanf(circle, "M%f %fA%f", &x, &y, &r); err != nil || math.Abs(r-17.1) > 0.3 || math.Abs(x-(25+r)) > 0.02 || y != 25 {
		t.Errorf("circle = %.40s… (start %v,%v radius %v), want radius about 17.1 around 25,25", circle, x, y, r)
	}
	if got, want := mustCutPath(t, h, disc, cutline.PresetRectangle), cutline.RoundedRect(50, 50, 2); got != want {
		t.Errorf("rectangle = %q, want %q", got, want)
	}
	if follow, _ := h.svc.CutPathFor(ctx, disc, "", 50, 2); follow == circle || !strings.HasPrefix(follow, "M") {
		t.Errorf("following the artwork gave %.40s…", follow)
	}

	// The maker's default.
	if disc.CutPreset != "" {
		t.Errorf("new design has preset %q", disc.CutPreset)
	}
	if err := h.store.SetCutPreset(ctx, discID, h.owner.ID, cutline.PresetCircle); err != nil {
		t.Fatal(err)
	}
	if d, _ := h.store.Get(ctx, discID); d.CutPreset != cutline.PresetCircle {
		t.Errorf("after saving circle: preset = %q", d.CutPreset)
	}
	if err := h.store.SetCutPreset(ctx, discID, h.owner.ID, ""); err != nil {
		t.Fatal(err)
	}
	if d, _ := h.store.Get(ctx, discID); d.CutPreset != "" {
		t.Errorf("after clearing: preset = %q", d.CutPreset)
	}
	if err := h.store.SetCutPreset(ctx, discID, h.owner.ID, "star"); !errors.Is(err, ErrBadPreset) {
		t.Errorf("unknown shape: err = %v, want ErrBadPreset", err)
	}
	if err := h.store.SetCutPreset(ctx, discID, h.owner.ID+999, cutline.PresetCircle); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's design: err = %v, want ErrNotFound", err)
	}
}

func mustCutPath(t *testing.T, h harness, d Design, preset string) string {
	t.Helper()
	p, err := h.svc.CutPathFor(context.Background(), d, preset, 50, 2)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRadiusBeforeMeasuring(t *testing.T) {
	// Until a design is measured, a circle cut assumes the artwork fills
	// the canvas: half the diagonal.
	d := Design{WidthPx: 300, HeightPx: 400}
	if got, want := d.Radius(), cutline.RectRadius(400.0/300.0); got != want {
		t.Errorf("Radius = %v, want %v", got, want)
	}
	d.ArtRadius = 0.42
	if d.Radius() != 0.42 {
		t.Errorf("Radius = %v, want the measured 0.42", d.Radius())
	}
}

func TestUpdateDetails(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	cats, err := h.store.Categories(ctx)
	if err != nil || len(cats) < 2 {
		t.Fatalf("categories: %v, %v", cats, err)
	}
	first := Details{Title: "Old title", Description: "Old words", Visibility: VisibilityPublic,
		Categories: []string{cats[0].Slug}, Tags: []string{"edit-old", "edit-kept"}}
	id, err := h.svc.Create(ctx, h.owner.ID, transparentPNG(t, 80, 40, false), first)
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	before, _ := h.store.Get(ctx, id)

	next := Details{Title: "New title", Description: "", Visibility: VisibilityPrivate,
		Categories: []string{cats[1].Slug}, Tags: []string{"edit-kept", "edit-new"}}
	if err := h.store.UpdateDetails(ctx, id, h.owner.ID, next); err != nil {
		t.Fatal(err)
	}
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "New title" || d.Description != "" || d.Visibility != VisibilityPrivate {
		t.Errorf("details = %q, %q, %s", d.Title, d.Description, d.Visibility)
	}
	if len(d.Categories) != 1 || d.Categories[0].Slug != cats[1].Slug {
		t.Errorf("categories = %v, want only %s", d.Categories, cats[1].Slug)
	}
	if got := strings.Join(d.Tags, ","); got != "edit-kept,edit-new" && got != "edit-new,edit-kept" {
		t.Errorf("tags = %v, want edit-kept and edit-new", d.Tags)
	}
	// The artwork is untouched.
	if d.Status != before.Status || d.ThumbnailKey != before.ThumbnailKey || d.CutlinesKey != before.CutlinesKey || d.WidthPx != before.WidthPx {
		t.Errorf("artwork changed: %+v", d)
	}
	if err := h.store.UpdateDetails(ctx, id, h.owner.ID+999, next); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's design: err = %v, want ErrNotFound", err)
	}
	if d, _ := h.store.Get(ctx, id); d.Title != "New title" {
		t.Errorf("a refused edit changed the title to %q", d.Title)
	}
}

func TestListStarredBy(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	unique := fmt.Sprintf("zs%d", time.Now().UnixNano()%1e9)
	png := transparentPNG(t, 40, 40, false)
	public, err := h.svc.Create(ctx, h.owner.ID, png, details("Public", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}
	private, err := h.svc.Create(ctx, h.owner.ID, png, details("Private", VisibilityPrivate, unique))
	if err != nil {
		t.Fatal(err)
	}
	unstarred, err := h.svc.Create(ctx, h.owner.ID, png, details("Unstarred", VisibilityPublic, unique))
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	for _, u := range []int64{h.owner.ID, h.other.ID} {
		for _, id := range []int64{public, private} {
			if _, err := h.store.db.Exec(ctx, `INSERT INTO stars (user_id, design_id) VALUES ($1, $2)`, u, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	ids := func(user int64) []int64 {
		list, err := h.store.List(ctx, ListOptions{StarredBy: user, Query: unique, Sort: SortNewest, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, d := range list {
			out = append(out, d.ID)
		}
		return out
	}
	// The owner sees both they starred, their private one included; the
	// other user only the public one. Neither sees the unstarred one.
	if got, want := ids(h.owner.ID), []int64{private, public}; !slices.Equal(got, want) {
		t.Errorf("owner's starred = %v, want %v (unstarred %d)", got, want, unstarred)
	}
	if got, want := ids(h.other.ID), []int64{public}; !slices.Equal(got, want) {
		t.Errorf("other's starred = %v, want %v", got, want)
	}
}

func TestUploadWithEditedMask(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	photo, err := exec.Command("magick", "-size", "300x200", "xc:#88aacc", "jpeg:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	// A half-size mask that keeps a square in the middle: no model needed.
	mask, err := exec.Command("magick", "-size", "150x100", "xc:none", "-fill", "black",
		"-draw", "rectangle 50,25 99,74", "png:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	cut := details("Edited cut-out", VisibilityPublic, "square")
	cut.RemoveBackground = true
	cut.Crop = true
	cut.Mask = mask
	id, err := h.svc.Create(ctx, h.owner.ID, photo, cut)
	if err != nil {
		t.Fatal(err)
	}
	h.processAll(t)
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// Cropped to the 100 px square plus its 3% margin.
	if d.Format != FormatPNG || d.Status != StatusReady || d.WidthPx != 106 || d.HeightPx != 106 {
		t.Errorf("design = %s %s %dx%d, want a ready 106x106 png", d.Format, d.Status, d.WidthPx, d.HeightPx)
	}

	erased, err := exec.Command("magick", "-size", "150x100", "xc:none", "png:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	cut.Mask = erased
	if _, err := h.svc.Create(ctx, h.owner.ID, photo, cut); !errors.Is(err, ErrMaskErased) {
		t.Errorf("erased mask: err = %v, want ErrMaskErased", err)
	}
	cut.Mask = mask[:len(mask)/2]
	if _, err := h.svc.Create(ctx, h.owner.ID, photo, cut); !errors.Is(err, ErrBadMask) {
		t.Errorf("broken mask: err = %v, want ErrBadMask", err)
	}
}

func TestOpenPending(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	img, err := exec.Command("magick", "-size", "40x30", "xc:#88aacc", "png:-").Output()
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.svc.Create(ctx, h.owner.ID, img, details("Pending", VisibilityPublic, "wait"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := h.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	body, kind, err := h.svc.OpenPending(ctx, d)
	if err != nil || kind != "image/png" {
		t.Fatalf("while processing: kind %q, err %v", kind, err)
	}
	body.Close()
	h.processAll(t)
	if d, err = h.store.Get(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.svc.OpenPending(ctx, d); !errors.Is(err, ErrNotFound) {
		t.Errorf("once ready: err = %v, want ErrNotFound", err)
	}
}

// sharedTestFiles is where tests keep stored files: one folder for every
// test package, since packages run at once against the same database and
// one package's job runner can pick up another's jobs.
var sharedTestFiles = filepath.Join(os.TempDir(), "stickerbed-test-files")
