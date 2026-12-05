package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/auth"
	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/cutsettings"
	"github.com/marcrleonard/stickerbed/database"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/users"
)

// testSite is the site on the test database, for handler tests.
type testSite struct {
	h        http.Handler
	srv      *Server
	pool     *pgxpool.Pool
	sessions *auth.Sessions
	users    *users.Store
	sub      string // makes handles unique to this run
}

// newTestSite builds the site with the core's stores; edit, if given,
// changes its Deps first (to add the desktop app or extensions).
func newTestSite(t *testing.T, edit func(*Deps)) *testSite {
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
	site := &testSite{
		pool:     pool,
		sessions: auth.NewSessions(pool, false),
		users:    users.NewStore(pool),
		sub:      strconv.FormatInt(time.Now().UnixNano(), 10),
	}
	d := Deps{
		Config:      config.Config{Env: config.EnvDevelopment, BaseURL: "http://localhost:8080", SiteName: "Stickerbed"},
		DB:          pool,
		Users:       site.users,
		Sessions:    site.sessions,
		DesignStore: designs.NewStore(pool),
		Sheets:      sheets.NewStore(pool),
		CutSettings: cutsettings.NewStore(pool),
	}
	if edit != nil {
		edit(&d)
	}
	if site.srv, err = New(d); err != nil {
		t.Fatal(err)
	}
	site.h = site.srv.Handler()
	return site
}

// signIn makes a user with a fresh handle and a session for them. The
// user is deleted after the test.
func (s *testSite) signIn(t *testing.T, prefix string) (users.User, *http.Cookie) {
	t.Helper()
	ctx := context.Background()
	u, err := s.users.DevSignIn(ctx, prefix+s.sub[len(s.sub)-9:])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID) })
	rec := httptest.NewRecorder()
	if err := s.sessions.Start(ctx, rec, httptest.NewRequest(http.MethodGet, "/", nil), u.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "sb_session" {
			return u, c
		}
	}
	t.Fatal("no session cookie")
	return u, nil
}

// do sends a request, with a JSON or form body if given.
func (s *testSite) do(method, target string, body string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if strings.HasPrefix(body, "{") {
		r.Header.Set("Content-Type", "application/json")
	} else if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c != nil {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, r)
	return rec
}
