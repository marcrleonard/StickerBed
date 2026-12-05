package shares

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/storage"
	"github.com/marcrleonard/stickerbed/users"
)

var (
	pngData  = []byte("\x89PNG\r\n\x1a\nrest of a picture")
	jpegData = []byte("\xff\xd8\xff\xe0rest of a photo")
	heicData = []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00rest")
	svgData  = []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
)

func TestDetect(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		kind    string
		ext     string
		wantErr error
	}{
		{name: "png", data: pngData, kind: "image/png", ext: "png"},
		{name: "jpeg", data: jpegData, kind: "image/jpeg", ext: "jpg"},
		{name: "heic", data: heicData, kind: "image/heic", ext: "heic"},
		{name: "svg", data: svgData, kind: "image/svg+xml", ext: "svg"},
		{name: "text", data: []byte("hello"), wantErr: designs.ErrUnsupportedType},
		{name: "big svg", data: append([]byte("<svg>"), make([]byte, designs.MaxSVGBytes)...), wantErr: designs.ErrTooLarge},
		{name: "big png", data: append(append([]byte{}, pngData...), make([]byte, designs.MaxRasterBytes)...), wantErr: designs.ErrTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, ext, err := detect(tt.data)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if kind != tt.kind || ext != tt.ext {
				t.Errorf("got %q %q, want %q %q", kind, ext, tt.kind, tt.ext)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	tests := []struct {
		in, ext, want string
	}{
		{"IMG_1234.HEIC", "heic", "IMG_1234.heic"},
		{"photo.jpeg", "jpg", "photo.jpg"},
		{"picture.png", "jpg", "picture.jpg"}, // the content decides
		{"", "png", "Shared picture.png"},
		{"../../etc/passwd", "png", "passwd.png"},
		{`C:\Users\me\cat.png`, "png", "cat.png"},
		{"bad\x00\"name\n.png", "png", "badname.png"},
		{strings.Repeat("é", 100) + ".png", "png", strings.Repeat("é", 60) + ".png"},
	}
	for _, tt := range tests {
		if got := cleanName(tt.in, tt.ext); got != tt.want {
			t.Errorf("cleanName(%q, %q) = %q, want %q", tt.in, tt.ext, got, tt.want)
		}
	}
}

// fixture is the store against the test database and bucket (README,
// "Tests").
type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	files  storage.Files
	store  *Store
	users  *users.Store
	suffix string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set")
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
	return &fixture{
		t: t, pool: pool, files: files, store: NewStore(pool, files), users: users.NewStore(pool),
		suffix: fmt.Sprint(time.Now().UnixNano() % 1e9),
	}
}

// user makes a user who is deleted, with their shared pictures, after the
// test.
func (f *fixture) user(prefix string) users.User {
	u, err := f.users.DevSignIn(context.Background(), prefix+f.suffix)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		ctx := context.Background()
		_ = f.store.DeleteUser(ctx, u.ID)
		f.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID)
	})
	return u
}

func (f *fixture) stored(id string) bool {
	r, err := f.files.Get(context.Background(), "shares/"+id)
	if errors.Is(err, storage.ErrNotFound) {
		return false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	r.Close()
	return true
}

func TestPictures(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, other := f.user("sharer_"), f.user("other_")

	p, err := f.store.Save(ctx, owner.ID, pngData, "IMG_0001.png")
	if err != nil {
		t.Fatal(err)
	}
	if p.ContentType != "image/png" || p.Filename != "IMG_0001.png" || len(p.ID) < 20 {
		t.Errorf("saved %+v", p)
	}

	got, body, err := f.store.Open(ctx, owner.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(body)
	body.Close()
	if got != p || !bytes.Equal(data, pngData) {
		t.Errorf("opened %+v with %q", got, data)
	}
	if _, err := f.store.Get(ctx, other.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's picture: %v", err)
	}
	if _, _, err := f.store.Open(ctx, other.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("opening someone else's picture: %v", err)
	}
	if err := f.store.Delete(ctx, other.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if !f.stored(p.ID) {
		t.Fatal("someone else deleted the picture")
	}

	if err := f.store.Delete(ctx, owner.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(ctx, owner.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted picture: %v", err)
	}
	if f.stored(p.ID) {
		t.Error("deleted picture's file is still stored")
	}
	if err := f.store.Delete(ctx, owner.ID, p.ID); err != nil {
		t.Errorf("deleting twice: %v", err)
	}

	if _, err := f.store.Save(ctx, owner.ID, nil, "empty.png"); !errors.Is(err, ErrNoPicture) {
		t.Errorf("empty share: %v", err)
	}
	if _, err := f.store.Save(ctx, owner.ID, []byte("not a picture"), "a.png"); !errors.Is(err, designs.ErrUnsupportedType) {
		t.Errorf("text share: %v", err)
	}
}

func TestMaxWaiting(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user("many_")
	for i := 0; i < MaxWaiting; i++ {
		if _, err := f.store.Save(ctx, u.ID, pngData, "p.png"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.Save(ctx, u.ID, pngData, "p.png"); !errors.Is(err, ErrTooMany) {
		t.Errorf("one too many: %v", err)
	}
}

func TestDeleteExpired(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user("old_")
	old, err := f.store.Save(ctx, u.ID, pngData, "old.png")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := f.store.Save(ctx, u.ID, jpegData, "new.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE shared_pictures SET created_at = now() - interval '25 hours' WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(ctx, u.ID, old.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired picture: %v", err)
	}
	if f.stored(old.ID) {
		t.Error("expired picture's file is still stored")
	}
	if _, err := f.store.Get(ctx, u.ID, fresh.ID); err != nil {
		t.Errorf("fresh picture: %v", err)
	}
}

// sharedTestFiles is where tests keep stored files: one folder for every
// test package, since packages run at once against the same database and
// one package's job runner can pick up another's jobs.
var sharedTestFiles = filepath.Join(os.TempDir(), "stickerbed-test-files")
