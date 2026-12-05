package sheets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"
)

var ErrNotFound = errors.New("sheet not found")

type Sheet struct {
	ID          int64
	OwnerID     int64
	OwnerHandle string
	Name        string
	Visibility  string
	CutOffsetMM float64
	Layout      Layout
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Area is the sheet's size, which its stickers must stay inside. A sheet
// saved before sheets had a size is DefaultSize.
func (s Sheet) Area() Area {
	if l := s.Layout; l.WidthMM > 0 && l.HeightMM > 0 {
		return Area{W: l.WidthMM, H: l.HeightMM}
	}
	return DefaultSize
}

// SizeLabel names the sheet's size: "4 × 6 in" or "120 × 180 mm".
func (s Sheet) SizeLabel() string {
	a := s.Area()
	return SizeLabel(a.W, a.H)
}

// VisibleTo reports whether a viewer (0 when signed out) may see the sheet.
func (s Sheet) VisibleTo(viewerID int64) bool {
	return s.Visibility == VisibilityPublic || (viewerID != 0 && viewerID == s.OwnerID)
}

type Store struct {
	db *pgxpool.Pool
	q  *dbq.Queries
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db, q: dbq.New(db)} }

func fromRow(r dbq.Sheet, ownerHandle string) (Sheet, error) {
	s := Sheet{
		ID: r.ID, OwnerID: r.OwnerID, OwnerHandle: ownerHandle, Name: r.Name, Visibility: r.Visibility,
		CutOffsetMM: r.CutOffsetMm, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if err := json.Unmarshal(r.Layout, &s.Layout); err != nil {
		return Sheet{}, fmt.Errorf("sheet %d layout: %w", r.ID, err)
	}
	return s, nil
}

// Create makes an empty sheet.
func (st *Store) Create(ctx context.Context, ownerID int64, name string, offsetMM float64) (int64, error) {
	return st.q.CreateSheet(ctx, dbq.CreateSheetParams{OwnerID: ownerID, Name: name, CutOffsetMm: offsetMM})
}

func (st *Store) Get(ctx context.Context, id int64) (Sheet, error) {
	r, err := st.q.GetSheet(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Sheet{}, ErrNotFound
	}
	if err != nil {
		return Sheet{}, err
	}
	return fromRow(r.Sheet, r.OwnerHandle)
}

// ListByOwner returns a user's sheets, most recently changed first. Without
// includePrivate only public sheets are listed.
func (st *Store) ListByOwner(ctx context.Context, ownerID int64, includePrivate bool) ([]Sheet, error) {
	rows, err := st.q.ListSheetsByOwner(ctx, dbq.ListSheetsByOwnerParams{OwnerID: ownerID, IncludePrivate: includePrivate})
	if err != nil {
		return nil, err
	}
	out := make([]Sheet, 0, len(rows))
	for _, r := range rows {
		sh, err := fromRow(r.Sheet, r.OwnerHandle)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, nil
}

// PublicOptions choose which public sheets ListPublic returns.
type PublicOptions struct {
	Query  string // part of the sheet's name; empty for all
	BySize bool   // most stickers first, not newest first
	Limit  int
	Offset int
}

// ListPublic returns public sheets that have at least one sticker, for
// browsing.
func (st *Store) ListPublic(ctx context.Context, o PublicOptions) ([]Sheet, error) {
	// % and _ in what was typed match literally.
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(o.Query))
	rows, err := st.q.ListPublicSheets(ctx, dbq.ListPublicSheetsParams{
		NamePattern: "%" + escaped + "%", BySize: o.BySize, MaxRows: int32(o.Limit), SkipRows: int32(o.Offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sheet, 0, len(rows))
	for _, r := range rows {
		sh, err := fromRow(r.Sheet, r.OwnerHandle)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, nil
}

// CopyName is the name a copy of a sheet starts with.
func CopyName(name string) string {
	r := []rune("Copy of " + name)
	if len(r) > MaxNameLen {
		r = r[:MaxNameLen]
	}
	return strings.TrimSpace(string(r))
}

// Copy makes a private sheet for ownerID with a source sheet's offset,
// size and the given items (the source's, less any the new owner can't
// use). It returns the new sheet's ID.
func (st *Store) Copy(ctx context.Context, src Sheet, ownerID int64, items []Item) (int64, error) {
	name := CopyName(src.Name)
	id, err := st.Create(ctx, ownerID, name, src.CutOffsetMM)
	if err != nil {
		return 0, err
	}
	err = st.Save(ctx, id, ownerID, Update{
		Name: name, Visibility: VisibilityPrivate, CutOffsetMM: src.CutOffsetMM, Size: src.Area(), Items: items,
	})
	return id, err
}

// Update is everything the builder saves at once.
type Update struct {
	Name        string
	Visibility  string
	CutOffsetMM float64
	Size        Area
	Items       []Item
}

// Save replaces a sheet's settings and items. Only the owner may save; for
// anyone else it returns ErrNotFound.
func (st *Store) Save(ctx context.Context, id, ownerID int64, u Update) error {
	layout, err := json.Marshal(Layout{Items: u.Items, WidthMM: u.Size.W, HeightMM: u.Size.H})
	if err != nil {
		return err
	}
	n, err := st.q.SaveSheet(ctx, dbq.SaveSheetParams{
		ID: id, OwnerID: ownerID, Name: u.Name, Visibility: u.Visibility,
		CutOffsetMm: u.CutOffsetMM, Layout: layout,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AppendItem adds one item to the end of a sheet the user owns. The row is
// locked so two quick adds can't overwrite each other.
func (st *Store) AppendItem(ctx context.Context, id, ownerID int64, item Item) error {
	return pgx.BeginFunc(ctx, st.db, func(tx pgx.Tx) error {
		q := st.q.WithTx(tx)
		raw, err := q.LockSheetLayout(ctx, dbq.LockSheetLayoutParams{ID: id, OwnerID: ownerID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var l Layout
		if err := json.Unmarshal(raw, &l); err != nil {
			return err
		}
		if len(l.Items) >= MaxItems {
			return fmt.Errorf("%w: a sheet can hold up to %d items", ErrInvalid, MaxItems)
		}
		l.Items = append(l.Items, item)
		raw, err = json.Marshal(l)
		if err != nil {
			return err
		}
		return q.SetSheetLayout(ctx, dbq.SetSheetLayoutParams{ID: id, Layout: raw})
	})
}

// Delete removes a sheet the user owns.
func (st *Store) Delete(ctx context.Context, id, ownerID int64) error {
	n, err := st.q.DeleteSheet(ctx, dbq.DeleteSheetParams{ID: id, OwnerID: ownerID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
