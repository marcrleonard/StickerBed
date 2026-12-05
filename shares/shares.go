// Package shares keeps pictures handed to the app to make stickers from (a
// picture dropped or pasted into the desktop app, or shared from a phone)
// until the person uploads them on the upload page.
package shares

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/storage"
)

const (
	// KeepFor is how long a shared picture waits to be uploaded.
	KeepFor = 24 * time.Hour
	// MaxWaiting caps the pictures waiting per person, so a lost key can't
	// fill the bucket. Far more than anyone shares in a day.
	MaxWaiting = 30
)

var (
	ErrNotFound  = errors.New("shared picture not found")
	ErrTooMany   = fmt.Errorf("you have %d shared pictures waiting. Add some or wait for them to expire, then share again", MaxWaiting)
	ErrNoPicture = errors.New("nothing was shared. Share a photo or an image file")
)

// Picture is a shared picture waiting to be uploaded.
type Picture struct {
	ID          string
	ContentType string
	Filename    string
}

type Store struct {
	q     *dbq.Queries
	files storage.Files
}

func NewStore(db *pgxpool.Pool, files storage.Files) *Store {
	return &Store{q: dbq.New(db), files: files}
}

// Save checks and stores a shared picture for the person and returns it.
// The file is checked the way an upload is (type by content, size); the
// upload checks it fully again.
func (s *Store) Save(ctx context.Context, userID int64, data []byte, filename string) (Picture, error) {
	if len(data) == 0 {
		return Picture{}, ErrNoPicture
	}
	kind, ext, err := detect(data)
	if err != nil {
		return Picture{}, err
	}
	n, err := s.q.CountSharedPictures(ctx, userID)
	if err != nil {
		return Picture{}, err
	}
	if n >= MaxWaiting {
		return Picture{}, ErrTooMany
	}
	p := Picture{ID: randomID(16), ContentType: kind, Filename: cleanName(filename, ext)}
	key := "shares/" + p.ID
	if err := s.files.Put(ctx, key, bytes.NewReader(data), int64(len(data)), kind); err != nil {
		return Picture{}, err
	}
	err = s.q.CreateSharedPicture(ctx, dbq.CreateSharedPictureParams{
		ID: p.ID, UserID: userID, FileKey: key, ContentType: p.ContentType, Filename: p.Filename,
	})
	if err != nil {
		_ = s.files.Delete(ctx, key)
		return Picture{}, err
	}
	return p, nil
}

// detect returns the shared file's content type and extension, from its
// content, and checks its size against the upload limits.
func detect(data []byte) (kind, ext string, err error) {
	if designs.IsHEIC(data) {
		kind, ext = "image/heic", "heic"
	} else {
		format, err := designs.DetectFormat(data)
		if err != nil {
			return "", "", err
		}
		switch format {
		case designs.FormatPNG:
			kind, ext = "image/png", "png"
		case designs.FormatJPEG:
			kind, ext = "image/jpeg", "jpg"
		default:
			kind, ext = "image/svg+xml", "svg"
		}
	}
	limit := designs.MaxRasterBytes
	if ext == "svg" {
		limit = designs.MaxSVGBytes
	}
	if len(data) > limit {
		return "", "", designs.ErrTooLarge
	}
	return kind, ext, nil
}

// cleanName keeps the base of the shared file's name, for the upload form
// to show, with the extension its content calls for.
func cleanName(name, ext string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.TrimSuffix(name, path.Ext(name))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '/' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." {
		name = "Shared picture"
	}
	for utf8.RuneCountInString(name) > 60 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name + "." + ext
}

// Get returns the person's shared picture, if it's still waiting.
func (s *Store) Get(ctx context.Context, userID int64, id string) (Picture, error) {
	row, err := s.q.GetSharedPicture(ctx, dbq.GetSharedPictureParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Picture{}, ErrNotFound
	}
	if err != nil {
		return Picture{}, err
	}
	return Picture{ID: row.ID, ContentType: row.ContentType, Filename: row.Filename}, nil
}

// Open returns the person's shared picture with its file. The caller must
// close the file.
func (s *Store) Open(ctx context.Context, userID int64, id string) (Picture, io.ReadCloser, error) {
	row, err := s.q.GetSharedPicture(ctx, dbq.GetSharedPictureParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Picture{}, nil, ErrNotFound
	}
	if err != nil {
		return Picture{}, nil, err
	}
	body, err := s.files.Get(ctx, row.FileKey)
	if errors.Is(err, storage.ErrNotFound) {
		return Picture{}, nil, ErrNotFound
	}
	if err != nil {
		return Picture{}, nil, err
	}
	return Picture{ID: row.ID, ContentType: row.ContentType, Filename: row.Filename}, body, nil
}

// Delete removes the person's shared picture, once it's uploaded. A
// picture already gone is not an error.
func (s *Store) Delete(ctx context.Context, userID int64, id string) error {
	key, err := s.q.DeleteSharedPicture(ctx, dbq.DeleteSharedPictureParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.files.Delete(ctx, key)
}

// DeleteUser removes every picture the person has waiting, for deleting
// the account. The rows would go with the account anyway; this removes
// their files.
func (s *Store) DeleteUser(ctx context.Context, userID int64) error {
	rows, err := s.q.UserSharedPictures(ctx, userID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := s.Delete(ctx, userID, row.ID); err != nil {
			return err
		}
	}
	return nil
}

// DeleteExpired removes pictures that waited longer than KeepFor. It runs
// periodically.
func (s *Store) DeleteExpired(ctx context.Context) error {
	for {
		rows, err := s.q.OldSharedPictures(ctx, time.Now().Add(-KeepFor))
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := s.files.Delete(ctx, row.FileKey); err != nil {
				return err
			}
			if err := s.q.DeleteSharedPictureByID(ctx, row.ID); err != nil {
				return err
			}
		}
		if len(rows) > 0 {
			slog.Info("deleted expired shared pictures", "count", len(rows))
		}
		if len(rows) < 100 {
			return nil
		}
	}
}

func randomID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
