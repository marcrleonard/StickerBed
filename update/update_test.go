package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIsNewer(t *testing.T) {
	tests := []struct {
		tag, current string
		want         bool
	}{
		{"v0.3.0", "v0.2.1", true},
		{"v0.2.2", "v0.2.1", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.10.0", "v0.9.0", true},
		{"v0.2.1", "v0.2.1", false},
		{"v0.2.0", "v0.2.1", false},
		{"0.3.0", "v0.2.1", true},
		{"v0.2.2", "v0.2.1-3-gabc123", true},
		{"v0.2.1", "v0.2.1-3-gabc123-dirty", false},
		{"v0.3.0", "dev", false},
		{"v0.3.0", "abc1234", false},
		{"nightly", "v0.2.1", false},
		{"v0.3", "v0.2.1", false},
	}
	for _, tt := range tests {
		if got := IsNewer(tt.tag, tt.current); got != tt.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tt.tag, tt.current, got, tt.want)
		}
	}
}

func TestCheckerAsksOnceUntilForced(t *testing.T) {
	asked := 0
	tag := "v0.3.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://github.com/marcrleonard/StickerBed/releases/tag/` + tag + `"}`))
	}))
	defer srv.Close()

	c := New("v0.2.1")
	c.URL = srv.URL
	ctx := context.Background()

	r, err := c.Newer(ctx, false)
	if err != nil || r == nil || r.Version != "0.3.0" || r.URL != "https://github.com/marcrleonard/StickerBed/releases/tag/v0.3.0" {
		t.Fatalf("first check = %+v, %v", r, err)
	}
	if _, _ = c.Newer(ctx, false); asked != 1 {
		t.Fatalf("asked %d times, want 1 (remembered)", asked)
	}
	tag = "v0.2.1"
	if r, _ = c.Newer(ctx, true); r != nil || asked != 2 {
		t.Fatalf("forced check = %+v after %d asks, want nil after 2", r, asked)
	}
	c.Every = time.Nanosecond
	tag = "v0.4.0"
	if r, _ = c.Newer(ctx, false); r == nil || r.Version != "0.4.0" {
		t.Fatalf("after Every = %+v, want 0.4.0", r)
	}
}

func TestCheckerOnlyOpensGitHubPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://evil.example/x"}`))
	}))
	defer srv.Close()
	c := New("v0.2.1")
	c.URL = srv.URL
	r, err := c.Newer(context.Background(), false)
	if err != nil || r == nil || r.URL != ReleasesURL {
		t.Fatalf("got %+v, %v; want the releases page", r, err)
	}
}

func TestDevBuildsNeverAsk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a dev build asked GitHub")
	}))
	defer srv.Close()
	c := New("dev")
	c.URL = srv.URL
	if r, err := c.Newer(context.Background(), true); r != nil || err != nil {
		t.Fatalf("got %+v, %v", r, err)
	}
}

func TestErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()
	c := New("v0.2.1")
	c.URL = srv.URL
	if _, err := c.Newer(context.Background(), false); err == nil {
		t.Fatal("want an error")
	}
}
