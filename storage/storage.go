// Package storage reads and writes the files behind designs, sheets and
// exports. The core keeps them in a folder on disk (Dir); anything that
// implements Files can stand in, such as a bucket.
package storage

import (
	"context"
	"errors"
	"io"

	"github.com/marcrleonard/stickerbed/config"
)

var ErrNotFound = errors.New("object not found")

// Files is where stored files live. Keys are slash-separated paths such as
// "designs/12/original.png".
type Files interface {
	// Ping checks that the store is reachable.
	Ping(ctx context.Context) error
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
	// Get opens a file, or returns ErrNotFound. The caller must close it.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes a file. Deleting a missing file is not an error.
	Delete(ctx context.Context, key string) error
	// DeleteAll removes every file and reports how many there were.
	DeleteAll(ctx context.Context) (int, error)
}

// Open opens the folder the configuration names.
func Open(cfg config.Config) (Files, error) {
	if cfg.StorageDir == "" {
		return nil, errors.New("STORAGE_DIR is required: the folder to keep files in")
	}
	return NewDir(cfg.StorageDir)
}
