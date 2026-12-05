// Package cutsettings stores the cutter settings people find for their
// materials, usually with the test cut page: how hard and how deep a
// Silhouette has to cut a given sticker paper.
package cutsettings

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

// The kinds of cut. A kiss cut goes through the sticker but leaves the
// backing whole; a through cut goes through everything.
const (
	CutKiss    = "kiss"
	CutThrough = "through"
)

const (
	MaxMaterialLen = 60
	// MaxSettings caps how many a person can keep; far more than anyone
	// has sticker papers.
	MaxSettings = 100
)

var (
	ErrNotFound = errors.New("cut setting not found")
	ErrTooMany  = fmt.Errorf("you can keep up to %d cut settings; delete some you no longer use", MaxSettings)
)

// Setting is one kind of cut on one material, in Silhouette's own units.
type Setting struct {
	ID       int64  `json:"id"`
	Material string `json:"material"`
	Cut      string `json:"cut"`
	Force    int    `json:"force"`  // 1-33
	Speed    int    `json:"speed"`  // 1-30
	Depth    int    `json:"depth"`  // 0-10, AutoBlade
	Passes   int    `json:"passes"` // 1-3
}

// Clean tidies the material's name and checks every value, returning a
// message fit to show the person.
func (s *Setting) Clean() error {
	s.Material = strings.Join(strings.Fields(s.Material), " ")
	switch {
	case s.Material == "":
		return errors.New("give the material a name")
	case utf8.RuneCountInString(s.Material) > MaxMaterialLen:
		return fmt.Errorf("keep the material's name under %d characters", MaxMaterialLen+1)
	case s.Cut != CutKiss && s.Cut != CutThrough:
		return errors.New("choose a kiss cut or a through cut")
	case s.Force < 1 || s.Force > 33:
		return errors.New("force must be 1 to 33")
	case s.Speed < 1 || s.Speed > 30:
		return errors.New("speed must be 1 to 30")
	case s.Depth < 0 || s.Depth > 10:
		return errors.New("depth must be 0 to 10")
	case s.Passes < 1 || s.Passes > 3:
		return errors.New("passes must be 1 to 3")
	}
	return nil
}

type Store struct {
	q *dbq.Queries
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{q: dbq.New(db)} }

func fromRow(r dbq.CutSetting) Setting {
	return Setting{
		ID: r.ID, Material: r.Material, Cut: r.Cut,
		Force: int(r.Force), Speed: int(r.Speed), Depth: int(r.Depth), Passes: int(r.Passes),
	}
}

// List returns a person's settings, by material.
func (st *Store) List(ctx context.Context, userID int64) ([]Setting, error) {
	rows, err := st.q.ListCutSettings(ctx, userID)
	out := make([]Setting, len(rows))
	for i, r := range rows {
		out[i] = fromRow(r)
	}
	return out, err
}

// Save cleans s and stores it. A material's kiss or through cut saved
// again replaces the old one, whatever the case of its name, and the
// material takes the name as typed this time.
func (st *Store) Save(ctx context.Context, userID int64, s Setting) (Setting, error) {
	if err := s.Clean(); err != nil {
		return Setting{}, err
	}
	n, err := st.q.CountCutSettings(ctx, userID)
	if err != nil {
		return Setting{}, err
	}
	if n >= MaxSettings {
		// Replacing one that exists is still allowed.
		existing, err := st.List(ctx, userID)
		if err != nil {
			return Setting{}, err
		}
		if !replaces(existing, s) {
			return Setting{}, ErrTooMany
		}
	}
	row, err := st.q.SaveCutSetting(ctx, dbq.SaveCutSettingParams{
		UserID: userID, Material: s.Material, Cut: s.Cut,
		Force: int32(s.Force), Speed: int32(s.Speed), Depth: int32(s.Depth), Passes: int32(s.Passes),
	})
	if err != nil {
		return Setting{}, err
	}
	// "matte paper" saved after "Matte paper" renames both of its cuts.
	err = st.q.RenameMaterial(ctx, dbq.RenameMaterialParams{UserID: userID, Material: s.Material})
	return fromRow(row), err
}

func replaces(existing []Setting, s Setting) bool {
	for _, e := range existing {
		if e.Cut == s.Cut && strings.EqualFold(e.Material, s.Material) {
			return true
		}
	}
	return false
}

// Delete removes one of a person's settings.
func (st *Store) Delete(ctx context.Context, userID, id int64) error {
	n, err := st.q.DeleteCutSetting(ctx, dbq.DeleteCutSettingParams{ID: id, UserID: userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
