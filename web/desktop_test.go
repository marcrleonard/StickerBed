package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/cutterusb"
)

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"localhost:47827", true},
		{"127.0.0.1:47827", true},
		{"[::1]:47827", true},
		{"localhost:8080", false},
		{"localhost", false},
		{"evil.example:47827", false},
		{"127.0.0.1.evil.example:47827", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := loopbackHost(tt.host, "47827"); got != tt.want {
			t.Errorf("loopbackHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
}

func TestPortOf(t *testing.T) {
	for url, want := range map[string]string{
		"http://localhost:47827":  "47827",
		"http://localhost":        "",
		"https://stickerbed.com":  "",
		"http://127.0.0.1:1/path": "1",
	} {
		if got := portOf(url); got != want {
			t.Errorf("portOf(%q) = %q, want %q", url, got, want)
		}
	}
}

// desktopSite is the desktop app's server with its one account, for tests.
type desktopSite struct {
	*testSite
	h      http.Handler
	cookie *http.Cookie
	quit   chan struct{}
	user   int64
	handle string
}

func newDesktopSite(t *testing.T, extra DesktopDeps) *desktopSite {
	t.Helper()
	cfg, err := config.ForDesktop("http://localhost:47827", "postgres://unused", t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// The account comes first, so the site is built in two steps: one to
	// sign in with, then the desktop app's with that account.
	site := newTestSite(t, nil)
	u, cookie := site.signIn(t, "desk")
	d := &desktopSite{testSite: site, cookie: cookie, quit: make(chan struct{}, 1), user: u.ID, handle: u.Handle}
	extra.LocalUserID = u.ID
	extra.Quit = func() { d.quit <- struct{}{} }
	desk := newTestSite(t, func(deps *Deps) {
		deps.Config = cfg
		deps.Desktop = extra
	})
	d.h = desk.h
	return d
}

// send makes a request to the desktop site as its browser.
func (d *desktopSite) send(method, target string, body []byte, prepare func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	r.Host = "localhost:47827"
	r.AddCookie(d.cookie)
	if prepare != nil {
		prepare(r)
	}
	rec := httptest.NewRecorder()
	d.h.ServeHTTP(rec, r)
	return rec
}

// TestDesktopApp checks that the desktop app signs a new browser in as its
// one account, refuses other host names, and quits from the menu.
func TestDesktopApp(t *testing.T) {
	site := newDesktopSite(t, DesktopDeps{})
	quit := site.quit
	h := site.h
	do := func(method, target, host string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		if c != nil {
			r.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	rec := do(http.MethodGet, "/settings", "localhost:47827", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings" {
		t.Fatalf("first visit: %d to %q, want 303 back to /settings", rec.Code, rec.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "sb_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("first visit set no session cookie")
	}

	rec = do(http.MethodGet, "/settings", "127.0.0.1:47827", cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("settings: %d", rec.Code)
	}
	for _, want := range []string{"Quit Stickerbed", "app-side", "js/desktop.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("settings is missing %q", want)
		}
	}
	for _, unwanted := range []string{"Sign out", "Sign-in methods", "Share from your phone", "Your profile", "Account menu"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("settings shows %q", unwanted)
		}
	}

	if rec := do(http.MethodGet, "/", "attacker.example:47827", cookie); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("another host name: got %d, want 421", rec.Code)
	}
	if rec := do(http.MethodGet, "/labs/cutter", "localhost:47827", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("labs: got %d, want 404", rec.Code)
	}

	if rec := do(http.MethodPost, "/quit", "localhost:47827", cookie); rec.Code != http.StatusOK {
		t.Fatalf("quit: got %d", rec.Code)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("quitting didn't stop the app")
	}
}

func TestDesktopCutterBridge(t *testing.T) {
	fake := cutterusb.NewFake()
	site := newDesktopSite(t, DesktopDeps{Cutter: cutterusb.NewBridge(fake.Opener())})

	// The pages say the app can reach a cutter.
	if body := site.send(http.MethodGet, "/designs", nil, nil).Body.String(); !strings.Contains(body, `data-cutter="usb"`) {
		t.Error("the page doesn't say the app has a cutter")
	}
	if rec := site.send(http.MethodPost, "/desktop/cutter/write", []byte("FG\x03"), nil); rec.Code != http.StatusGone {
		t.Fatalf("write before open: %d %s", rec.Code, rec.Body)
	}
	rec := site.send(http.MethodPost, "/desktop/cutter/open", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"productId":4409`) {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	if rec := site.send(http.MethodPost, "/desktop/cutter/write", []byte("FG\x03M1,2\x03D3,4\x03"), nil); rec.Code != http.StatusOK {
		t.Fatalf("write: %d %s", rec.Code, rec.Body)
	}
	rec = site.send(http.MethodPost, "/desktop/cutter/read?max=64&timeout=1000", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "CAMEO 4 PRO V1.30\x03" {
		t.Fatalf("read: %d %q", rec.Code, rec.Body)
	}
	if rec := site.send(http.MethodPost, "/desktop/cutter/read?timeout=10", nil, nil); rec.Code != http.StatusNoContent {
		t.Errorf("read with no answer: got %d, want 204", rec.Code)
	}
	if m, c := fake.Counts(); m != 1 || c != 1 {
		t.Errorf("moves, cuts = %d, %d; want 1, 1", m, c)
	}
	// Another site's page can't drive the cutter.
	rec = site.send(http.MethodPost, "/desktop/cutter/open", nil, func(r *http.Request) {
		r.Header.Set("Origin", "https://attacker.example")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site open: got %d, want 403", rec.Code)
	}
	if rec := site.send(http.MethodPost, "/desktop/cutter/close", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("close: %d", rec.Code)
	}
}

func TestDesktopWithoutCutter(t *testing.T) {
	site := newDesktopSite(t, DesktopDeps{})
	if body := site.send(http.MethodGet, "/designs", nil, nil).Body.String(); strings.Contains(body, `data-cutter="usb"`) {
		t.Error("the page says the app has a cutter")
	}
	if rec := site.send(http.MethodPost, "/desktop/cutter/open", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("open without a cutter: got %d, want 404", rec.Code)
	}
}

func TestDesktopWindowDownloads(t *testing.T) {
	var savedName string
	var savedData []byte
	site := newDesktopSite(t, DesktopDeps{SaveFile: func(name string, data []byte) error {
		savedName, savedData = name, data
		return nil
	}})

	// The window starts at /desktop/window, which marks it.
	rec := site.send(http.MethodGet, "/desktop/window", nil, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("window start: %d", rec.Code)
	}
	var window *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == windowCookie {
			window = c
		}
	}
	if window == nil {
		t.Fatal("no window cookie")
	}
	inWindow := func(r *http.Request) { r.AddCookie(window) }
	if body := site.send(http.MethodGet, "/designs", nil, inWindow).Body.String(); !strings.Contains(body, `content="window"`) {
		t.Error("the page doesn't know it's in the window")
	}

	// A download the window navigates to goes to the Save dialog.
	attachment := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="My sheet.png"`)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png bytes"))
	})
	srv := &Server{cfg: config.Config{Desktop: true}, desktop: DesktopDeps{SaveFile: func(name string, data []byte) error {
		savedName, savedData = name, data
		return nil
	}}}
	wrapped := srv.saveDownloads(attachment)
	call := func(mode string, cookie bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/exports/1/png", nil)
		r.Header.Set("Referer", "http://"+r.Host+"/designs/7?from=x")
		if mode != "" {
			r.Header.Set("Sec-Fetch-Mode", mode)
		}
		if cookie {
			r.AddCookie(window)
		}
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, r)
		return rec
	}
	// Saved or canceled, the window goes back to the page it was on.
	rec = call("navigate", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/designs/7?from=x" ||
		savedName != "My sheet.png" || string(savedData) != "png bytes" {
		t.Fatalf("navigation in the window: %d to %q, saved %q %q", rec.Code, rec.Header().Get("Location"), savedName, savedData)
	}
	savedName = ""
	if rec := call("cors", true); rec.Code != http.StatusOK || rec.Body.String() != "png bytes" || savedName != "" {
		t.Errorf("a page's fetch was captured: %d %q", rec.Code, savedName)
	}
	if rec := call("navigate", false); rec.Code != http.StatusOK || savedName != "" {
		t.Errorf("a browser's download was captured: %d %q", rec.Code, savedName)
	}
}

// TestDesktopIsOnePersons checks that the desktop app has only one
// person's library: no home page, makers' profiles, everyone's stickers
// and sheets, or sorting by popularity.
func TestDesktopIsOnePersons(t *testing.T) {
	site := newDesktopSite(t, DesktopDeps{})
	if rec := site.send(http.MethodGet, "/", nil, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/designs" {
		t.Errorf("/: %d to %q, want 303 to /designs", rec.Code, rec.Header().Get("Location"))
	}
	for _, target := range []string{"/@" + site.handle, "/sheets/browse", "/signin", "/admin", "/settings/share"} {
		if rec := site.send(http.MethodGet, target, nil, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, rec.Code)
		}
	}
	for _, target := range []string{"/designs", "/designs?scope=starred&sort=trending", "/sheets"} {
		rec := site.send(http.MethodGet, target, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", target, rec.Code)
		}
		body := rec.Body.String()
		for _, unwanted := range []string{"Everyone", "Starred", "Trending", "Most downloaded", "Whose"} {
			if strings.Contains(body, unwanted) {
				t.Errorf("%s shows %q", target, unwanted)
			}
		}
	}
	// With no stickers yet, the person's own list is a welcome.
	if body := site.send(http.MethodGet, "/designs?scope=starred", nil, nil).Body.String(); !strings.Contains(body, "Welcome to Stickerbed") {
		t.Error("/designs in the desktop app isn't the person's own stickers")
	}
	if body := site.send(http.MethodGet, "/designs?q=zebra", nil, nil).Body.String(); strings.Contains(body, "Welcome to Stickerbed") || !strings.Contains(body, "No stickers match") {
		t.Error("a search with no results shows the welcome")
	}
	if body := site.send(http.MethodGet, "/upload", nil, nil).Body.String(); strings.Contains(body, "Who can see it") || !strings.Contains(body, `name="visibility"`) {
		t.Error("the upload form still asks who can see the sticker, or lost its visibility value")
	}
}

func TestBackTo(t *testing.T) {
	tests := []struct{ referer, want string }{
		{"http://localhost:47827/designs/3", "/designs/3"},
		{"http://localhost:47827/sheets/2?x=1", "/sheets/2?x=1"},
		{"https://elsewhere.example/designs/3", "/"},
		{"", "/"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:47827/designs/3/download", nil)
		r.Header.Set("Referer", tt.referer)
		if got := backTo(r); got != tt.want {
			t.Errorf("backTo(%q) = %q, want %q", tt.referer, got, tt.want)
		}
	}
}
