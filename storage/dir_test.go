package storage

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestDirRoundTrip(t *testing.T) {
	ctx := context.Background()
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const key, body = "designs/1/original.png", "hello sticker"
	if err := d.Put(ctx, key, strings.NewReader(body), int64(len(body)), "image/png"); err != nil {
		t.Fatal(err)
	}
	r, err := d.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if string(got) != body {
		t.Fatalf("got %q, want %q", got, body)
	}
	if n, err := d.DeleteAll(ctx); err != nil || n != 1 {
		t.Fatalf("DeleteAll = %d, %v; want 1, nil", n, err)
	}
	if _, err := d.Get(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after DeleteAll: got %v, want ErrNotFound", err)
	}
	if err := d.Delete(ctx, key); err != nil {
		t.Fatalf("deleting a missing file: %v", err)
	}
}

func TestDirRefusesKeysOutsideTheFolder(t *testing.T) {
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "../x", "a/../../x", "/etc/passwd", "a//b", `a\b`, "a/./b", "a/"} {
		if _, err := d.path(key); err == nil {
			t.Errorf("key %q was accepted", key)
		}
	}
	if _, err := d.path("exports/3/sheet.png"); err != nil {
		t.Errorf("plain key refused: %v", err)
	}
}
