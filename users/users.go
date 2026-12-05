// Package users stores user accounts.
package users

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

var ErrNotFound = errors.New("user not found")

type User struct {
	ID          int64
	Handle      string
	DisplayName string
	AvatarURL   string
	Plan        string
	CreatedAt   time.Time
	// Bio and Links are what the maker says about themselves on their
	// profile: a short description and https links to their shop and
	// social accounts.
	Bio   string
	Links []string
	// Sheet builder default. Nil means not set.
	DefaultCutOffsetMM *float64
	// Disabled accounts can't sign in. Set by an admin.
	Disabled bool
}

// Name is the display name, falling back to the handle.
func (u User) Name() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Handle
}

// Initial is the first letter of the name, for avatar placeholders.
func (u User) Initial() string {
	for _, r := range u.Name() {
		return string(r)
	}
	return "?"
}

type Store struct {
	db *pgxpool.Pool
	q  *dbq.Queries
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db, q: dbq.New(db)} }

func fromRow(r dbq.User) User {
	u := User{
		ID: r.ID, Handle: r.Handle, DisplayName: r.DisplayName, AvatarURL: r.AvatarUrl,
		Plan: r.Plan, CreatedAt: r.CreatedAt, DefaultCutOffsetMM: r.DefaultCutOffsetMm,
		Bio: r.Bio, Links: r.Links, Disabled: r.IsDisabled,
	}
	return u
}

// one converts a single-row result, turning "no rows" into ErrNotFound.
func one(r dbq.User, err error) (User, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	return fromRow(r), nil
}

func (s *Store) Get(ctx context.Context, id int64) (User, error) {
	return one(s.q.GetUser(ctx, id))
}

// SetSheetDefaults saves the cut line offset the user's new sheets start
// with. Nil clears it.
func (s *Store) SetSheetDefaults(ctx context.Context, id int64, offsetMM *float64) error {
	return s.q.SetSheetDefaults(ctx, dbq.SetSheetDefaultsParams{ID: id, DefaultCutOffsetMm: offsetMM})
}

// DevSignIn finds or creates a user by handle without any provider. It exists
// only for the development login and must never be reachable in production.
func (s *Store) DevSignIn(ctx context.Context, handle string) (User, error) {
	h := NormalizeHandle(handle)
	if !ValidHandle(h) {
		return User{}, fmt.Errorf("invalid handle %q", handle)
	}
	return one(s.q.UpsertDevUser(ctx, h))
}
