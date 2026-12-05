// Package designs handles sticker designs: upload checks, SVG
// sanitizing, storage, the processing job, and browse queries.
package designs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/database/dbq"
)

const (
	FormatPNG  = "png"
	FormatSVG  = "svg"
	FormatJPEG = "jpg"

	// CutContour follows the artwork's transparent edge. CutRectangle
	// follows the image border, for images with no transparency.
	CutContour   = cutline.ShapeContour
	CutRectangle = cutline.ShapeRectangle

	VisibilityPublic  = "public"
	VisibilityPrivate = "private"

	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
)

var ErrNotFound = errors.New("design not found")

type Category struct {
	ID   int64
	Slug string
	Name string
}

type Design struct {
	ID             int64
	OwnerID        int64
	OwnerHandle    string
	OwnerName      string
	OwnerAvatarURL string
	OwnerLinks     []string // the maker's profile links
	Title          string
	Description    string
	Visibility     string
	IsHidden       bool
	PriceCents     int // always 0 in v1
	Status         string
	StatusMessage  string
	Format         string
	CutShape       string
	OriginalKey    string
	ThumbnailKey   string
	PrintPNGKey    string
	SilhouetteKey  string
	CutlinesKey    string
	WidthPx        int
	HeightPx       int
	DefaultWidthMM float64
	// CutPreset is the cut shape the maker chose in place of a cut line
	// that follows the artwork: "circle", "square", "rectangle", or empty
	// to follow it. ArtRadius is how far the artwork reaches from the
	// center of its canvas, as a share of the canvas width; 0 until it
	// has been measured. See Radius.
	CutPreset string
	ArtRadius float64
	// CutOffsetMM is the cut line offset the maker saved for this design,
	// or nil if they haven't chosen one. See CutOffset.
	CutOffsetMM   *float64
	StarCount     int
	DownloadCount int
	CreatedAt     time.Time
	// UpdatedAt is when the maker or processing last changed the design.
	// Stars and downloads don't count.
	UpdatedAt  time.Time
	Categories []Category
	Tags       []string
}

// Listed reports whether the design appears in public browse and search.
func (d Design) Listed() bool {
	return d.Visibility == VisibilityPublic && !d.IsHidden && d.Status == StatusReady
}

// VisibleTo reports whether a viewer (0 when signed out) may see the design.
// Owners always see their own designs, including hidden and failed ones.
func (d Design) VisibleTo(viewerID int64) bool {
	return d.Listed() || (viewerID != 0 && viewerID == d.OwnerID)
}

// FileVersion identifies one stored file of this design, for cache-busting
// URLs. It changes when the file's key changes (each processing run uses
// new keys) and differs between designs that ever share an ID, such as
// after a local database reset.
func (d Design) FileVersion(key string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%d|%s", d.ID, d.CreatedAt.UnixNano(), key)))
	return hex.EncodeToString(sum[:6])
}

// DefaultHeightMM keeps the artwork's aspect ratio.
func (d Design) DefaultHeightMM() float64 {
	if d.WidthPx == 0 {
		return 0
	}
	return d.DefaultWidthMM * float64(d.HeightPx) / float64(d.WidthPx)
}

// SharpWidthMM is the widest a PNG or JPEG design prints at dpi without
// being enlarged: its width in pixels at that resolution. Printed wider,
// its pixels are stretched and it looks softer. SVG designs are drawn
// fresh at any size, so for them (and before processing) it is 0.
func (d Design) SharpWidthMM(dpi int) float64 {
	if d.Format == FormatSVG || d.WidthPx <= 0 || dpi <= 0 {
		return 0
	}
	return float64(d.WidthPx) / float64(dpi) * 25.4
}

// Enlargement is how many times larger than SharpWidthMM the design prints
// at widthMM wide: above 1 it is enlarged past its pixels. It is 0 for
// designs that are never enlarged (SVG).
func (d Design) Enlargement(widthMM float64, dpi int) float64 {
	sharp := d.SharpWidthMM(dpi)
	if sharp <= 0 {
		return 0
	}
	return widthMM / sharp
}

type Store struct {
	db *pgxpool.Pool
	q  *dbq.Queries
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db, q: dbq.New(db)} }

func (s *Store) Categories(ctx context.Context) ([]Category, error) {
	rows, err := s.q.ListCategories(ctx)
	return categoriesFrom(rows), err
}

func categoriesFrom(rows []dbq.Category) []Category {
	out := make([]Category, len(rows))
	for i, c := range rows {
		out[i] = Category{ID: c.ID, Slug: c.Slug, Name: c.Name}
	}
	return out
}

// fromRows builds a Design from its row and its owner's.
func fromRows(d dbq.Design, u dbq.User) Design {
	return Design{
		ID: d.ID, OwnerID: d.OwnerID,
		OwnerHandle: u.Handle, OwnerName: u.DisplayName, OwnerAvatarURL: u.AvatarUrl,
		OwnerLinks: u.Links,
		Title:      d.Title, Description: d.Description, Visibility: d.Visibility, IsHidden: d.IsHidden,
		PriceCents: int(d.PriceCents), Status: d.Status, StatusMessage: d.StatusMessage,
		Format: d.Format, CutShape: d.CutShape, OriginalKey: d.OriginalFileKey, ThumbnailKey: d.ThumbnailKey,
		PrintPNGKey: d.PrintPngKey, SilhouetteKey: d.SilhouetteKey, CutlinesKey: d.CutlinesKey,
		WidthPx: int(d.WidthPx), HeightPx: int(d.HeightPx), DefaultWidthMM: d.DefaultWidthMm,
		CutOffsetMM: d.CutOffsetMm, CutPreset: deref(d.CutPreset), ArtRadius: float64(deref(d.ArtRadius)),
		StarCount: int(d.StarCount), DownloadCount: int(d.DownloadCount), CreatedAt: d.CreatedAt,
		UpdatedAt: d.UpdatedAt,
	}
}

// Get loads a design with its categories and tags. It does not check who
// may see it; callers use VisibleTo.
func (s *Store) Get(ctx context.Context, id int64) (Design, error) {
	row, err := s.q.GetDesign(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Design{}, ErrNotFound
	}
	if err != nil {
		return Design{}, err
	}
	d := fromRows(row.Design, row.User)
	cats, err := s.q.DesignCategories(ctx, id)
	if err != nil {
		return Design{}, err
	}
	d.Categories = categoriesFrom(cats)
	d.Tags, err = s.q.DesignTags(ctx, id)
	return d, err
}

// Sort orders for listings.
const (
	SortTrending  = "trending"
	SortDownloads = "downloads"
	SortNewest    = "newest"
)

// ValidSort returns s if it is a known sort order, or the default.
func ValidSort(s string) string {
	switch s {
	case SortTrending, SortDownloads, SortNewest:
		return s
	}
	return SortTrending
}

var sortClauses = map[string]string{
	SortTrending:  "d.trending_score DESC, d.star_count DESC, d.created_at DESC, d.id DESC",
	SortDownloads: "d.download_count DESC, d.created_at DESC, d.id DESC",
	SortNewest:    "d.created_at DESC, d.id DESC",
}

// ListOptions filters a design listing. With OwnerID set it lists that
// maker's designs; IncludeUnlisted adds their private, processing, failed
// and hidden ones (for the owner's own profile).
type ListOptions struct {
	Query           string
	Category        string
	OwnerID         int64
	IncludeUnlisted bool
	// StarredBy keeps the designs this user has starred, listed or their
	// own (as Starred does).
	StarredBy int64
	ExcludeID int64
	Sort      string // empty means newest
	Limit     int
	Offset    int
}

// List returns designs in the requested order (newest by default). Its
// filters and sort order vary per call, which sqlc can't express, so it
// finds the matching IDs with hand-built SQL and then loads them with the
// generated DesignsByIDs.
func (s *Store) List(ctx context.Context, o ListOptions) ([]Design, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	switch {
	case o.StarredBy != 0:
		u := arg(o.StarredBy)
		where = append(where, `EXISTS (SELECT 1 FROM stars st WHERE st.design_id = d.id AND st.user_id = `+u+`)`,
			`d.status = 'ready' AND ((d.visibility = 'public' AND NOT d.is_hidden) OR d.owner_id = `+u+`)`)
	case !o.IncludeUnlisted:
		where = append(where, `d.visibility = 'public' AND NOT d.is_hidden AND d.status = 'ready'`)
	}
	if o.OwnerID != 0 {
		where = append(where, "d.owner_id = "+arg(o.OwnerID))
	}
	if o.ExcludeID != 0 {
		where = append(where, "d.id <> "+arg(o.ExcludeID))
	}
	if o.Category != "" {
		where = append(where, `EXISTS (SELECT 1 FROM design_categories dc JOIN categories c ON c.id = dc.category_id
			WHERE dc.design_id = d.id AND c.slug = `+arg(o.Category)+`)`)
	}
	if q := strings.TrimSpace(o.Query); q != "" {
		// Search is title and tag only (SPEC section 2).
		titleMatch := "d.title ILIKE " + arg("%"+escapeLike(q)+"%")
		if tag := NormalizeTag(q); tag != "" {
			where = append(where, `(`+titleMatch+` OR EXISTS (SELECT 1 FROM design_tags dt JOIN tags t ON t.id = dt.tag_id
				WHERE dt.design_id = d.id AND t.name = `+arg(tag)+`))`)
		} else {
			where = append(where, titleMatch)
		}
	}
	sql := `SELECT d.id FROM designs d`
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	order, ok := sortClauses[o.Sort]
	if !ok {
		order = sortClauses[SortNewest]
	}
	sql += " ORDER BY " + order + " LIMIT " + arg(o.Limit) + " OFFSET " + arg(o.Offset)

	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	byID, err := s.ByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Design, 0, len(ids))
	for _, id := range ids {
		if d, ok := byID[id]; ok { // gone if deleted between the two queries
			out = append(out, d)
		}
	}
	return out, nil
}

// ByIDs loads the given designs without categories or tags. Missing IDs
// are left out. Callers check visibility.
func (s *Store) ByIDs(ctx context.Context, ids []int64) (map[int64]Design, error) {
	out := map[int64]Design{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.DesignsByIDs(ctx, ids)
	for _, r := range rows {
		out[r.Design.ID] = fromRows(r.Design, r.User)
	}
	return out, err
}

// UsableBy reports whether a user can put the design on a sheet: it is
// ready, and either theirs or publicly listed.
func (d Design) UsableBy(userID int64) bool {
	return d.Status == StatusReady && d.VisibleTo(userID)
}

// escapeLike makes % and _ in user input match literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// CountByOwner counts the designs a viewer would see on a maker's profile.
func (s *Store) CountByOwner(ctx context.Context, ownerID int64, includeUnlisted bool) (int, error) {
	var n int64
	var err error
	if includeUnlisted {
		n, err = s.q.CountDesignsByOwner(ctx, ownerID)
	} else {
		n, err = s.q.CountListedDesignsByOwner(ctx, ownerID)
	}
	return int(n), err
}

func insertDesign(ctx context.Context, q *dbq.Queries, ownerID int64, format string, d Details) (int64, error) {
	id, err := q.CreateDesign(ctx, dbq.CreateDesignParams{
		OwnerID: ownerID, Title: d.Title, Description: d.Description, Visibility: d.Visibility, Format: format,
	})
	if err != nil {
		return 0, fmt.Errorf("insert design: %w", err)
	}
	return id, addLabels(ctx, q, id, d)
}

// addLabels gives a design its categories and tags.
func addLabels(ctx context.Context, q *dbq.Queries, id int64, d Details) error {
	if len(d.Categories) > 0 {
		if err := q.AddDesignCategories(ctx, dbq.AddDesignCategoriesParams{DesignID: id, Slugs: d.Categories}); err != nil {
			return fmt.Errorf("set categories: %w", err)
		}
	}
	if len(d.Tags) > 0 {
		if err := q.CreateTags(ctx, d.Tags); err != nil {
			return fmt.Errorf("create tags: %w", err)
		}
		if err := q.AddDesignTags(ctx, dbq.AddDesignTagsParams{DesignID: id, Names: d.Tags}); err != nil {
			return fmt.Errorf("set tags: %w", err)
		}
	}
	return nil
}

// UpdateDetails replaces a design's title, description, visibility,
// categories and tags with details that ParseDetails has accepted. Only
// the owner may change them; for anyone else, or an unknown design, it
// returns ErrNotFound. The artwork and its cut line are untouched.
func (s *Store) UpdateDetails(ctx context.Context, id, ownerID int64, d Details) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.UpdateDesignDetails(ctx, dbq.UpdateDesignDetailsParams{
			ID: id, OwnerID: ownerID, Title: d.Title, Description: d.Description, Visibility: d.Visibility,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := q.ClearDesignCategories(ctx, id); err != nil {
			return err
		}
		if err := q.ClearDesignTags(ctx, id); err != nil {
			return err
		}
		return addLabels(ctx, q, id, d)
	})
}

func (s *Store) markReady(ctx context.Context, id int64, w, h int, widthMM float64, thumbKey string, cut cutResult) error {
	return s.q.MarkDesignReady(ctx, dbq.MarkDesignReadyParams{
		ID: id, WidthPx: int32(w), HeightPx: int32(h), DefaultWidthMm: widthMM, ThumbnailKey: thumbKey,
		CutShape: cut.shape, SilhouetteKey: cut.silhouetteKey, CutlinesKey: cut.cutlinesKey, ArtRadius: cut.radius(),
	})
}

func (s *Store) setCutLines(ctx context.Context, id int64, cut cutResult) error {
	return s.q.SetDesignCutLines(ctx, dbq.SetDesignCutLinesParams{
		ID: id, CutShape: cut.shape, SilhouetteKey: cut.silhouetteKey, CutlinesKey: cut.cutlinesKey, ArtRadius: cut.radius(),
	})
}

func (s *Store) markFailed(ctx context.Context, id int64, message string) error {
	return s.q.MarkDesignFailed(ctx, dbq.MarkDesignFailedParams{ID: id, StatusMessage: message})
}

// SetVisibility makes a design public or private. Only the owner may change
// it; for anyone else, or an unknown design, it returns ErrNotFound.
func (s *Store) SetVisibility(ctx context.Context, id, ownerID int64, visibility string) error {
	if visibility != VisibilityPublic && visibility != VisibilityPrivate {
		return fmt.Errorf("unknown visibility %q", visibility)
	}
	n, err := s.q.SetDesignVisibility(ctx, dbq.SetDesignVisibilityParams{ID: id, OwnerID: ownerID, Visibility: visibility})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// Radius is the radius of a circle cut at offset 0, as a share of the
// design's width. Until the artwork has been measured it assumes the
// artwork fills the canvas, which is never too small.
func (d Design) Radius() float64 {
	if d.ArtRadius > 0 {
		return d.ArtRadius
	}
	if d.WidthPx <= 0 {
		return cutline.RectRadius(1)
	}
	return cutline.RectRadius(float64(d.HeightPx) / float64(d.WidthPx))
}

// ErrBadPreset means a cut shape isn't one of the presets.
var ErrBadPreset = errors.New("choose follow the artwork, circle, square or rectangle")

// SetCutPreset saves the cut shape the maker wants for a design: a preset,
// or empty to follow the artwork. Like the offset, it is what the design
// page shows and what the design starts with when added to a sheet. Only
// the owner may change it; for anyone else, or an unknown design, it
// returns ErrNotFound.
func (s *Store) SetCutPreset(ctx context.Context, id, ownerID int64, preset string) error {
	var value *string
	if preset != "" {
		if !cutline.ValidPreset(preset) {
			return ErrBadPreset
		}
		value = &preset
	}
	n, err := s.q.SetDesignCutPreset(ctx, dbq.SetDesignCutPresetParams{ID: id, OwnerID: ownerID, CutPreset: value})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) setArtRadius(ctx context.Context, id int64, radius float64) error {
	r := float32(radius)
	return s.q.SetDesignArtRadius(ctx, dbq.SetDesignArtRadiusParams{ID: id, ArtRadius: &r})
}

// CutOffset is the design's cut line offset: the one its maker saved, or
// the site default.
func (d Design) CutOffset() float64 {
	if d.CutOffsetMM != nil {
		return *d.CutOffsetMM
	}
	return cutline.DefaultOffsetMM
}

// ErrBadOffset means an offset isn't one of the allowed steps.
var ErrBadOffset = fmt.Errorf("the cut line offset must be 0 to %g mm in steps of %g mm", cutline.MaxOffsetMM, cutline.OffsetStepMM)

// SetCutOffset saves the cut line offset the maker wants for a design. It
// is what the design page shows and what the design starts with when
// added to a sheet. Only the owner may change it; for anyone else, or an
// unknown design, it returns ErrNotFound.
func (s *Store) SetCutOffset(ctx context.Context, id, ownerID int64, offsetMM float64) error {
	if !validOffset(offsetMM) {
		return ErrBadOffset
	}
	n, err := s.q.SetDesignCutOffset(ctx, dbq.SetDesignCutOffsetParams{ID: id, OwnerID: ownerID, CutOffsetMm: &offsetMM})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func validOffset(mm float64) bool {
	return mm >= 0 && mm <= cutline.MaxOffsetMM && math.Mod(mm/cutline.OffsetStepMM, 1) == 0
}

func (s *Store) delete(ctx context.Context, id int64) error {
	return s.q.DeleteDesign(ctx, id)
}

// OwnerDesignIDs lists every design the user owns, whatever its state.
func (s *Store) OwnerDesignIDs(ctx context.Context, ownerID int64) ([]int64, error) {
	return s.q.DesignIDsByOwner(ctx, ownerID)
}

func (s *Store) setPrintPNGKey(ctx context.Context, id int64, key string) error {
	return s.q.SetPrintPNGKey(ctx, dbq.SetPrintPNGKeyParams{ID: id, PrintPngKey: key})
}
