package export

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
	"sync"
	"testing"
	"time"

	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/jobs"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/storage"
	"github.com/marcrleonard/stickerbed/users"
)

// Runs inside the dev container, like the designs integration test.
func TestExportJob(t *testing.T) {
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
	defer pool.Close()
	m, _ := database.NewMigrator(pool)
	if err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewDir(sharedTestFiles)
	if err != nil {
		t.Fatal(err)
	}
	us := users.NewStore(pool)
	owner, _ := us.DevSignIn(ctx, fmt.Sprintf("export_%d", time.Now().UnixNano()%1e9))
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner.ID)

	dstore := designs.NewStore(pool)
	dsvc := designs.NewService(pool, dstore, files)
	// Exports tell the designs service of each design they download.
	var mu sync.Mutex
	told := map[int64]int{}
	dsvc.OnDownload = func(ctx context.Context, designID, userID int64, format string) error {
		mu.Lock()
		defer mu.Unlock()
		told[designID]++
		return nil
	}
	shStore := sheets.NewStore(pool)
	svc := NewService(pool, shStore, dsvc, dstore, files)
	runner := jobs.NewRunner(pool, 1)
	dsvc.RegisterJobs(runner)
	svc.RegisterJobs(runner)
	runAll := func() {
		if err := runner.Drain(ctx, 60*time.Second); err != nil {
			t.Fatal(err)
		}
	}

	// A 40 × 40 px circle on a transparent background.
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 40 {
			if (x-20)*(x-20)+(y-20)*(y-20) < 15*15 {
				img.Set(x, y, color.NRGBA{200, 40, 40, 255})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	did, err := dsvc.Create(ctx, owner.ID, buf.Bytes(), designs.Details{Title: "Dot", Visibility: designs.VisibilityPrivate})
	if err != nil {
		t.Fatal(err)
	}
	runAll()

	sid, _ := shStore.Create(ctx, owner.ID, "Test sheet", 2)
	if _, err := svc.Start(ctx, mustSheet(t, shStore, sid), owner.ID); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty sheet: err = %v, want ErrEmpty", err)
	}
	if err := shStore.Save(ctx, sid, owner.ID, sheets.Update{
		Name: "Test sheet", Visibility: sheets.VisibilityPrivate, CutOffsetMM: 2,
		Items: []sheets.Item{
			{Type: sheets.ItemDesign, DesignID: did, WidthMM: 30},
			{Type: sheets.ItemText, Text: "hello", Font: "sans", Color: "teal", WidthMM: 60, Aspect: 0.3},
			{Type: sheets.ItemDesign, DesignID: did, WidthMM: 300}, // too big: left out
		},
	}); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Start(ctx, mustSheet(t, shStore, sid), owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	runAll()
	// Asking again for the unchanged sheet gives the same export, as when
	// the print and cut page opens after the builder's download dialog.
	if again, err := svc.Start(ctx, mustSheet(t, shStore, sid), owner.ID); err != nil || again != first {
		t.Fatalf("export of the unchanged sheet = %d, %v; want %d again", again, err, first)
	}
	// Changing a sticker on it makes the next export a new one.
	if err := dstore.SetCutOffset(ctx, did, owner.ID, 1.5); err != nil {
		t.Fatal(err)
	}
	changed, err := svc.Start(ctx, mustSheet(t, shStore, sid), owner.ID)
	if err != nil || changed == first {
		t.Fatalf("export after changing a design = %d, %v; want a new one", changed, err)
	}
	runAll()
	// So does saving the sheet, even unchanged.
	sh := mustSheet(t, shStore, sid)
	if err := shStore.Save(ctx, sid, owner.ID, sheets.Update{Name: sh.Name, Visibility: sh.Visibility, CutOffsetMM: 2, Items: sh.Layout.Items}); err != nil {
		t.Fatal(err)
	}
	second, err := svc.Start(ctx, mustSheet(t, shStore, sid), owner.ID)
	if err != nil || second == changed {
		t.Fatalf("export after saving = %d, %v; want a new one", second, err)
	}
	runAll()

	for _, old := range []int64{first, changed} {
		if _, err := svc.Get(ctx, old, owner.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("older export %d still exists: %v", old, err)
		}
	}
	e, err := svc.Get(ctx, second, owner.ID)
	if err != nil || e.Status != StatusReady || e.Stickers != 2 {
		t.Fatalf("export = %+v, %v", e, err)
	}
	if _, err := svc.Get(ctx, second, owner.ID+1); !errors.Is(err, ErrNotFound) {
		t.Error("another user could read the export")
	}

	r, err := svc.Open(ctx, e, "png")
	if err != nil {
		t.Fatal(err)
	}
	sheetPNG, _ := io.ReadAll(r)
	r.Close()
	cmd := exec.Command("magick", "png:-", "-format", "%w %h %x %[units] %[opaque]", "info:")
	cmd.Stdin = bytes.NewReader(sheetPNG)
	info, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	// 171.45 × 234.95 mm at 300 DPI, tagged 300 DPI (118.11 px/cm), transparent around the stickers.
	// ImageMagick versions print the density with different precision.
	var w, h int
	var density float64
	var units, opaque string
	if _, err := fmt.Sscanf(string(info), "%d %d %g %s %s", &w, &h, &density, &units, &opaque); err != nil ||
		w != 2025 || h != 2775 || math.Abs(density-118.11) > 0.01 || units != "PixelsPerCentimeter" || opaque != "False" {
		t.Errorf("sheet PNG = %q", info)
	}
	decoded, err := png.Decode(bytes.NewReader(sheetPNG))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := decoded.At(2000, 2700).RGBA(); a != 0 {
		t.Error("the bottom-right corner should be transparent (nothing to cut there)")
	}

	r, err = svc.Open(ctx, e, "svg")
	if err != nil {
		t.Fatal(err)
	}
	layered, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Contains(layered, []byte(`inkscape:label="Cut"`)) || bytes.Count(layered, []byte("<image")) != 2 {
		t.Error("layered SVG should have a Cut layer and two stickers")
	}

	// The 40 px dot is 3.39 mm wide at 300 DPI, so at 30 mm it is enlarged
	// 8.86 times. The text sticker isn't listed.
	r, err = svc.Open(ctx, e, "cut")
	if err != nil {
		t.Fatal(err)
	}
	var cuts cutterFile
	err = json.NewDecoder(r).Decode(&cuts)
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(cuts.Raster) != 1 || cuts.Raster[0].Title != "Dot" || cuts.Raster[0].Enlarged != 8.858 {
		t.Errorf("raster stickers = %+v, want the Dot enlarged 8.858 times", cuts.Raster)
	}
	// Each of the owner's three exports downloaded the design.
	mu.Lock()
	if told[did] != 3 {
		t.Errorf("the owner's three exports told of %d downloads of the design, want 3", told[did])
	}
	mu.Unlock()

	// A visitor can download a public sheet. They get it without the
	// owner's private design, and the owner's own export is left alone.
	visitor, _ := us.DevSignIn(ctx, fmt.Sprintf("export_v_%d", time.Now().UnixNano()%1e9))
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, visitor.ID)
	sh = mustSheet(t, shStore, sid)
	if err := shStore.Save(ctx, sid, owner.ID, sheets.Update{Name: sh.Name, Visibility: sheets.VisibilityPublic, CutOffsetMM: 2, Items: sh.Layout.Items}); err != nil {
		t.Fatal(err)
	}
	third, err := svc.Start(ctx, mustSheet(t, shStore, sid), visitor.ID)
	if err != nil {
		t.Fatal(err)
	}
	runAll()
	ve, err := svc.Get(ctx, third, visitor.ID)
	if err != nil || ve.Status != StatusReady || ve.Stickers != 1 {
		t.Fatalf("visitor's export = %+v, %v; want ready with 1 sticker", ve, err)
	}
	if _, err := svc.Get(ctx, second, owner.ID); err != nil {
		t.Errorf("the owner's export after a visitor's: %v", err)
	}
	if _, err := svc.Get(ctx, third, owner.ID); !errors.Is(err, ErrNotFound) {
		t.Error("the owner could read the visitor's export")
	}

	// Deleting the sheet removes its export files; someone else can't.
	if err := svc.DeleteSheet(ctx, sid, owner.ID+1); !errors.Is(err, sheets.ErrNotFound) {
		t.Errorf("deleting someone else's sheet: err = %v, want ErrNotFound", err)
	}
	if r, err := files.Get(ctx, e.PNGKey); err != nil {
		t.Errorf("export file after a refused delete: %v", err)
	} else {
		r.Close()
	}
	if err := svc.DeleteSheet(ctx, sid, owner.ID); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{e.PNGKey, e.SVGKey, ve.PNGKey, ve.SVGKey} {
		if _, err := files.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s after deleting the sheet: err = %v, want not found", key, err)
		}
	}
	if err := dsvc.Delete(ctx, did, owner.ID); err != nil {
		t.Fatal(err)
	}
}

func mustSheet(t *testing.T, st *sheets.Store, id int64) sheets.Sheet {
	t.Helper()
	sh, err := st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return sh
}

// sharedTestFiles is where tests keep stored files: one folder for every
// test package, since packages run at once against the same database and
// one package's job runner can pick up another's jobs.
var sharedTestFiles = filepath.Join(os.TempDir(), "stickerbed-test-files")
