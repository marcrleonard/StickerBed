// Package export renders a sticker sheet into files a cutter's software can
// print and cut: a 300 DPI PNG whose transparency is the cut line, and a
// layered SVG with separate artwork and cut layers.
package export

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

const (
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
)

var ErrNotFound = errors.New("export not found")

type Export struct {
	ID            int64
	SheetID       int64
	UserID        int64 // who asked for it
	Status        string
	StatusMessage string
	PNGKey        string
	SVGKey        string
	Stickers      int
	CreatedAt     time.Time
}

type store struct {
	q *dbq.Queries
}

func fromRow(r dbq.SheetExport) Export {
	return Export{
		ID: r.ID, SheetID: r.SheetID, UserID: r.UserID, Status: r.Status, StatusMessage: r.StatusMessage,
		PNGKey: r.PngKey, SVGKey: r.SvgKey, Stickers: int(r.Stickers), CreatedAt: r.CreatedAt,
	}
}

func (s store) get(ctx context.Context, id int64) (Export, error) {
	r, err := s.q.GetExport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Export{}, ErrNotFound
	}
	return fromRow(r), err
}

func (s store) markReady(ctx context.Context, id int64, pngKey, svgKey string, stickers int) error {
	return s.q.MarkExportReady(ctx, dbq.MarkExportReadyParams{ID: id, PngKey: pngKey, SvgKey: svgKey, Stickers: int32(stickers)})
}

func (s store) markFailed(ctx context.Context, id int64, msg string) error {
	return s.q.MarkExportFailed(ctx, dbq.MarkExportFailedParams{ID: id, StatusMessage: msg})
}

// latest returns the person's newest export of the sheet.
func (s store) latest(ctx context.Context, sheetID, userID int64) (Export, error) {
	r, err := s.q.LatestExport(ctx, dbq.LatestExportParams{SheetID: sheetID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Export{}, ErrNotFound
	}
	return fromRow(r), err
}

// older lists the exports of the same sheet by the same person made
// before the given one.
func (s store) older(ctx context.Context, e Export) ([]Export, error) {
	rows, err := s.q.OlderExports(ctx, dbq.OlderExportsParams{SheetID: e.SheetID, UserID: e.UserID, BeforeID: e.ID})
	return fromRows(rows), err
}

// forSheet lists every export of a sheet, by anyone.
func (s store) forSheet(ctx context.Context, sheetID int64) ([]Export, error) {
	rows, err := s.q.SheetExports(ctx, sheetID)
	return fromRows(rows), err
}

func fromRows(rows []dbq.SheetExport) []Export {
	out := make([]Export, len(rows))
	for i, r := range rows {
		out[i] = fromRow(r)
	}
	return out
}

func (s store) byUser(ctx context.Context, userID int64) ([]Export, error) {
	rows, err := s.q.ExportsByUser(ctx, userID)
	return fromRows(rows), err
}

func (s store) delete(ctx context.Context, id int64) error {
	return s.q.DeleteExport(ctx, id)
}
