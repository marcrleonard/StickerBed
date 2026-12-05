package users

import (
	"context"
	"os"
	"testing"

	"github.com/marcrleonard/stickerbed/database"
)

// Integration tests run against a real database when TEST_DATABASE_URL is
// set, for example the docker compose one:
//
//	TEST_DATABASE_URL=postgres://stickerbed:stickerbed@localhost:5432/stickerbed_test?sslmode=disable go test ./...
func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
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
	return NewStore(pool)
}

func TestDevSignIn(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a, err := s.DevSignIn(ctx, "Dev Tester")
	if err != nil {
		t.Fatal(err)
	}
	if a.Handle != "dev_tester" {
		t.Errorf("handle = %q", a.Handle)
	}
	b, err := s.DevSignIn(ctx, "dev_tester")
	if err != nil || b.ID != a.ID {
		t.Errorf("second dev sign-in: id %d err %v, want id %d", b.ID, err, a.ID)
	}
	if _, err := s.DevSignIn(ctx, "x"); err == nil {
		t.Error("want error for too-short handle")
	}
}
