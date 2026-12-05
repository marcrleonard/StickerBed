package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/jobs"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/storage"
)

// DPI is the print resolution of exported sheets (SPEC 5.3).
const DPI = 300

// JobExport renders one export.
const JobExport = "sheet.export"

// Messages shown in the builder when an export can't be made.
const (
	msgEmpty    = "There's nothing on the sheet to export. Add stickers that fit, then try again."
	msgFailed   = "Something went wrong while preparing the sheet. Try again in a moment."
	msgNoTools  = "Stickerbed can't prepare sheets until ImageMagick is installed (brew install imagemagick). Install it, quit and reopen Stickerbed, then try again."
	msgNoDesign = "One of the stickers on this sheet couldn't be prepared. Remove it or try again later."
)

// ErrEmpty means a sheet has no stickers that fit, so there is nothing to
// export.
var ErrEmpty = errors.New("nothing to export")

type Service struct {
	db          *pgxpool.Pool
	store       store
	sheets      *sheets.Store
	designs     *designs.Service
	designStore *designs.Store
	files       storage.Files
}

func NewService(db *pgxpool.Pool, sh *sheets.Store, ds *designs.Service, dst *designs.Store, files storage.Files) *Service {
	return &Service{db: db, store: store{dbq.New(db)}, sheets: sh, designs: ds, designStore: dst, files: files}
}

func (s *Service) RegisterJobs(r *jobs.Runner) {
	r.Handle(JobExport, s.run)
}

// arrange lays out a sheet for an export asked for by userID. Positions
// come from the designs the sheet's owner can use, so everyone gets the
// same layout; designs the person exporting can't use (the owner's private
// ones, on a public sheet) are then left off.
func (s *Service) arrange(ctx context.Context, sh sheets.Sheet, userID int64) ([]sheets.ItemPlacement, map[int64]designs.Design, error) {
	byID, err := s.designStore.ByIDs(ctx, designIDs(sh))
	if err != nil {
		return nil, nil, err
	}
	sizes := map[int64]sheets.DesignSize{}
	for id, d := range byID {
		if d.UsableBy(sh.OwnerID) && d.WidthPx > 0 {
			sizes[id] = sheets.DesignSize{Aspect: float64(d.HeightPx) / float64(d.WidthPx), ArtRadius: d.Radius()}
		} else {
			delete(byID, id)
		}
	}
	placements := sheets.PlaceItems(sh.Area(), sh.CutOffsetMM, sh.Layout.Items, sizes, sheets.Keep)
	for i, it := range sh.Layout.Items {
		if d, ok := byID[it.DesignID]; it.Type == sheets.ItemDesign && ok && !d.UsableBy(userID) {
			placements[i].Placed = false
		}
	}
	return placements, byID, nil
}

// Start queues an export of the sheet as it is saved now, for userID: the
// sheet's owner or someone who can see it, and returns its ID. If their
// newest export is ready and shows the sheet as it is now, its ID is
// returned instead. It returns ErrEmpty if no stickers fit.
func (s *Service) Start(ctx context.Context, sh sheets.Sheet, userID int64) (int64, error) {
	if id, ok, err := s.reusable(ctx, sh, userID); err != nil || ok {
		return id, err
	}
	placements, _, err := s.arrange(ctx, sh, userID)
	if err != nil {
		return 0, err
	}
	placed := 0
	for _, p := range placements {
		if p.Placed {
			placed++
		}
	}
	if placed == 0 {
		return 0, ErrEmpty
	}
	var id int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		id, err = s.store.q.WithTx(tx).CreateExport(ctx, dbq.CreateExportParams{
			SheetID: sh.ID, UserID: userID,
		})
		if err != nil {
			return err
		}
		return jobs.Enqueue(ctx, tx, JobExport, payload{ExportID: id})
	})
	return id, err
}

// reusable returns the person's newest export of the sheet if it is ready
// and shows the sheet as it is now: it was asked for after the sheet and
// every design on it last changed. The builder makes an export before
// offering the print and cut page, which then asks for one again; this way
// the second ask doesn't redo the image work, which can take a minute on a
// shared CPU.
func (s *Service) reusable(ctx context.Context, sh sheets.Sheet, userID int64) (int64, bool, error) {
	e, err := s.store.latest(ctx, sh.ID, userID)
	if errors.Is(err, ErrNotFound) || (err == nil && (e.Status != StatusReady || !e.CreatedAt.After(sh.UpdatedAt))) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	ids := designIDs(sh)
	byID, err := s.designStore.ByIDs(ctx, ids)
	if err != nil {
		return 0, false, err
	}
	for _, id := range ids {
		// A design that's gone was on the sheet when the export was made.
		if d, ok := byID[id]; !ok || !e.CreatedAt.After(d.UpdatedAt) {
			return 0, false, nil
		}
	}
	return e.ID, true, nil
}

func designIDs(sh sheets.Sheet) []int64 {
	var ids []int64
	for _, it := range sh.Layout.Items {
		if it.Type == sheets.ItemDesign {
			ids = append(ids, it.DesignID)
		}
	}
	return ids
}

// Get returns an export if the user asked for it.
func (s *Service) Get(ctx context.Context, id, userID int64) (Export, error) {
	e, err := s.store.get(ctx, id)
	if err == nil && e.UserID != userID {
		return Export{}, ErrNotFound
	}
	return e, err
}

// Open returns one of a ready export's files: "png", "svg", or "cut" (the
// cut lines as points, for cutting straight from the browser).
func (s *Service) Open(ctx context.Context, e Export, kind string) (io.ReadCloser, error) {
	key := map[string]string{"png": e.PNGKey, "svg": e.SVGKey, "cut": e.cutterKey()}[kind]
	if e.Status != StatusReady || key == "" {
		return nil, ErrNotFound
	}
	return s.files.Get(ctx, key)
}

type payload struct {
	ExportID int64 `json:"export_id"`
}

func (s *Service) run(ctx context.Context, raw json.RawMessage) error {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return jobs.Permanent(err)
	}
	e, err := s.store.get(ctx, p.ExportID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || e.Status != StatusProcessing {
		return err
	}
	err = s.render(ctx, e)
	if err == nil {
		return nil
	}
	var fail failure
	switch {
	case errors.Is(err, processing.ErrMissingTool):
		// Retrying can't help until the tool is installed, and would keep
		// the person waiting for minutes.
		if mErr := s.store.markFailed(ctx, e.ID, msgNoTools); mErr != nil {
			return mErr
		}
		return jobs.Permanent(err)
	case errors.As(err, &fail):
		if mErr := s.store.markFailed(ctx, e.ID, fail.msg); mErr != nil {
			return mErr
		}
		return jobs.Permanent(err)
	case jobs.IsLastAttempt(ctx):
		if mErr := s.store.markFailed(ctx, e.ID, msgFailed); mErr != nil {
			slog.Error("mark export failed", "export", e.ID, "err", mErr)
		}
	}
	return err
}

type failure struct {
	msg string
	err error
}

func (f failure) Error() string { return fmt.Sprintf("%s (%v)", f.msg, f.err) }
func (f failure) Unwrap() error { return f.err }

func (s *Service) render(ctx context.Context, e Export) error {
	sh, err := s.sheets.Get(ctx, e.SheetID)
	if errors.Is(err, sheets.ErrNotFound) {
		return failure{msgFailed, err}
	}
	if err != nil {
		return err
	}
	area := sh.Area()
	placements, byID, err := s.arrange(ctx, sh, e.UserID)
	if err != nil {
		return err
	}
	var pieces []piece
	used := map[int64]bool{}
	// Copies of a sticker share their work: each design's mask is read
	// once, and its picture is shrunk once per size and color wash.
	// Shrinking a large photo is most of an export's time.
	outliners := map[int64]*designs.Outliner{}
	type printKey struct {
		design  int64
		widthMM float64
		wash    string
	}
	type picture struct {
		image []byte
		typ   string
	}
	pictures := map[printKey]picture{}
	for i, pl := range placements {
		if !pl.Placed {
			continue
		}
		it := sh.Layout.Items[i]
		pc := piece{CX: pl.CX, CY: pl.CY, W: pl.W, H: pl.H, RotationDeg: it.RotationDeg}
		var cutAt func(offsetMM float64) (string, error)
		switch it.Type {
		case sheets.ItemDesign:
			d := byID[it.DesignID]
			o := outliners[d.ID]
			if o == nil {
				o = s.designs.Outliner(d)
				outliners[d.ID] = o
			}
			cutAt = func(off float64) (string, error) {
				p, err := o.Path(ctx, it.CutShape, pl.W, off)
				if err != nil {
					return "", failure{msgNoDesign, fmt.Errorf("design %d cut path: %w", d.ID, err)}
				}
				return p, nil
			}
		case sheets.ItemText:
			cutAt = func(o float64) (string, error) { return pillPath(pl.W, pl.H, o), nil }
		}
		if err := addCut(&pc, it, sh.CutOffsetMM, cutAt); err != nil {
			return err
		}
		// Stickers dragged past the edge would be cut off, so they're left
		// out, before their pictures are made; the builder warns about them
		// first.
		if !insideArea(area, pc) {
			continue
		}
		switch it.Type {
		case sheets.ItemDesign:
			d := byID[it.DesignID]
			key := printKey{d.ID, pl.W, it.WashColor}
			p, ok := pictures[key]
			if !ok {
				if p.image, p.typ, err = s.designs.PrintImage(ctx, d, pl.W, DPI); err != nil {
					return failure{msgNoDesign, fmt.Errorf("design %d image: %w", d.ID, err)}
				}
				if it.WashColor != "" {
					if p.image, err = processing.Wash(ctx, p.image, it.WashColor); err != nil {
						return failure{msgNoDesign, fmt.Errorf("design %d color wash: %w", d.ID, err)}
					}
				}
				pictures[key] = p
			}
			pc.Image, pc.ImageType = p.image, p.typ
			pc.Title, pc.Enlarged = d.Title, d.Enlargement(pl.W, DPI)
			used[d.ID] = true
		case sheets.ItemText:
			f, c := sheets.FontByKey(it.Font), sheets.ColorByKey(it.Color)
			svg := textSVG(it.Text, f.Family, c.Fill, c.Ink, pl.W, pl.H)
			if pc.Image, err = processing.RasterizeSVG(ctx, svg, pxFor(math.Max(pl.W, pl.H))); err != nil {
				return err
			}
			pc.ImageType = "image/png"
		}
		pieces = append(pieces, pc)
	}
	if len(pieces) == 0 {
		return failure{msgEmpty, ErrEmpty}
	}

	png, err := processing.RenderSheet(ctx, printSVG(area.W, area.H, pieces), pxFor(area.W), pxFor(area.H), DPI)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("sheets/%d/exports/%d/", sh.ID, e.ID)
	if err := s.files.Put(ctx, base+"sheet.png", bytes.NewReader(png), int64(len(png)), "image/png"); err != nil {
		return err
	}
	svg := layeredSVG(area.W, area.H, pieces)
	if err := s.files.Put(ctx, base+"sheet.svg", bytes.NewReader(svg), int64(len(svg)), "image/svg+xml"); err != nil {
		return err
	}
	cuts, err := json.Marshal(cutterFile{Version: 1, WidthMM: area.W, HeightMM: area.H, Paths: cutterPaths(pieces), Raster: rasterStickers(pieces)})
	if err != nil {
		return err
	}
	if err := s.files.Put(ctx, base+cutterFileName, bytes.NewReader(cuts), int64(len(cuts)), "application/json"); err != nil {
		return err
	}
	// A sheet export downloads every design on it.
	for id := range used {
		if err := s.designs.Downloaded(ctx, id, e.UserID, designs.FormatPNG); err != nil {
			slog.Warn("record sheet download", "design", id, "err", err)
		}
	}
	if err := s.store.markReady(ctx, e.ID, base+"sheet.png", base+"sheet.svg", len(pieces)); err != nil {
		return err
	}
	s.removeOlder(ctx, e)
	return nil
}

// addCut sets a piece's cut line and, if it has an outline or a background
// color, the paths they are drawn with.
func addCut(pc *piece, it sheets.Item, sheetOffsetMM float64, cutAt func(float64) (string, error)) error {
	off := it.OffsetFor(sheetOffsetMM)
	var err error
	if pc.Cut, err = cutAt(off); err != nil {
		return err
	}
	pc.Background = it.BackgroundColor
	w := it.OutlineWidth(off)
	if w > 0 {
		pc.OutlineColor = it.OutlineColor
		// The outline's inner edge. Following the artwork it can't go
		// inside the artwork; a preset shape can shrink into its canvas
		// (an empty path means the outline fills the shape).
		if off-w > 0 || it.CutShape != "" {
			if pc.OutlineInner, err = cutAt(off - w); err != nil {
				return err
			}
		}
	}
	// Color that reaches the cut line needs to run a little past it.
	if w > 0 || pc.Background != "" {
		pc.Bleed, err = cutAt(off + BleedMM)
	}
	return err
}

// DeleteSheet deletes a sheet its owner asks to remove, along with the
// files of its exports. The export rows go with the sheet.
func (s *Service) DeleteSheet(ctx context.Context, sheetID, ownerID int64) error {
	exports, err := s.store.forSheet(ctx, sheetID)
	if err != nil {
		return err
	}
	if err := s.sheets.Delete(ctx, sheetID, ownerID); err != nil {
		return err
	}
	for _, e := range exports {
		s.deleteFiles(ctx, e)
	}
	return nil
}

// DeleteUserExports deletes every export the user asked for, of any sheet,
// with its files, and reports how many there were.
func (s *Service) DeleteUserExports(ctx context.Context, userID int64) (int, error) {
	exports, err := s.store.byUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	for _, e := range exports {
		if err := s.store.delete(ctx, e.ID); err != nil {
			return 0, err
		}
		s.deleteFiles(ctx, e)
	}
	return len(exports), nil
}

func (s *Service) deleteFiles(ctx context.Context, e Export) {
	for _, key := range []string{e.PNGKey, e.SVGKey, e.cutterKey()} {
		if key == "" {
			continue
		}
		if err := s.files.Delete(ctx, key); err != nil {
			slog.Warn("delete export file", "key", key, "err", err)
		}
	}
}

// removeOlder deletes the same person's earlier exports of the sheet and
// their files. Only their newest is kept; it is cheap to make again.
func (s *Service) removeOlder(ctx context.Context, e Export) {
	old, err := s.store.older(ctx, e)
	if err != nil {
		slog.Warn("list old exports", "sheet", e.SheetID, "err", err)
		return
	}
	for _, o := range old {
		s.deleteFiles(ctx, o)
		if err := s.store.delete(ctx, o.ID); err != nil {
			slog.Warn("delete old export", "export", o.ID, "err", err)
		}
	}
}

// insideArea reports whether a sticker's cut line lies inside the sheet.
// Points come from the cut path's
// vertices and arc ends, which is within a fraction of a millimeter for
// the paths we generate; half a millimeter of slack covers that.
func insideArea(area sheets.Area, p piece) bool {
	const slack = 0.5
	a := p.RotationDeg * math.Pi / 180
	cos, sin := math.Cos(a), math.Sin(a)
	for _, pt := range pathPoints(p.Cut) {
		lx, ly := pt[0]-p.W/2, pt[1]-p.H/2
		x, y := p.CX+lx*cos-ly*sin, p.CY+lx*sin+ly*cos
		if x < -slack || y < -slack || x > area.W+slack || y > area.H+slack {
			return false
		}
	}
	return true
}

// pathPoints returns the end point of every command in SVG path data made
// by cutline and pillPath (M, L, H, V, A and Z, absolute coordinates).
func pathPoints(d string) [][2]float64 {
	var pts [][2]float64
	var x, y float64
	for _, c := range pathCommands(d) {
		switch c.cmd {
		case 'M', 'L':
			for i := 0; i+1 < len(c.nums); i += 2 {
				x, y = c.nums[i], c.nums[i+1]
				pts = append(pts, [2]float64{x, y})
			}
		case 'H':
			for _, v := range c.nums {
				x = v
				pts = append(pts, [2]float64{x, y})
			}
		case 'V':
			for _, v := range c.nums {
				y = v
				pts = append(pts, [2]float64{x, y})
			}
		case 'A':
			for i := 0; i+6 < len(c.nums); i += 7 {
				x, y = c.nums[i+5], c.nums[i+6]
				pts = append(pts, [2]float64{x, y})
			}
		}
	}
	return pts
}

// pathCommand is one command letter of SVG path data with its numbers.
type pathCommand struct {
	cmd  byte
	nums []float64
}

// pathCommands splits path data into commands. It reads what cutline and
// pillPath write: upper-case letters, with numbers separated by spaces or
// commas.
func pathCommands(d string) []pathCommand {
	var out []pathCommand
	for i := 0; i < len(d); {
		c := d[i]
		switch {
		case c >= 'A' && c <= 'Z':
			out = append(out, pathCommand{cmd: c})
			i++
		case c == ' ' || c == ',':
			i++
		default:
			j := i + 1
			for j < len(d) && (d[j] == '.' || (d[j] >= '0' && d[j] <= '9') || ((d[j] == 'e' || d[j] == 'E') && j+1 < len(d))) {
				j++
			}
			if v, err := strconv.ParseFloat(d[i:j], 64); err == nil && len(out) > 0 {
				last := &out[len(out)-1]
				last.nums = append(last.nums, v)
			}
			i = j
		}
	}
	return out
}

// pxFor converts millimeters to pixels at DPI, rounding to the nearest pixel.
func pxFor(mm float64) int { return int(math.Round(mm / 25.4 * DPI)) }
