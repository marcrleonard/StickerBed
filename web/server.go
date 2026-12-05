// Package web is the HTTP layer: routing, middleware, pages and static files.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/auth"
	"github.com/marcrleonard/stickerbed/config"
	"github.com/marcrleonard/stickerbed/cutsettings"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/export"
	"github.com/marcrleonard/stickerbed/shares"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/users"
)

//go:embed templates static
var embedded embed.FS

// sourceDir is where templates and static files live in the repo. In
// development they are read from here so edits apply without a rebuild.
const sourceDir = "web"

type Server struct {
	cfg         config.Config
	db          *pgxpool.Pool
	users       *users.Store
	sessions    *auth.Sessions
	designs     *designs.Service
	designStore *designs.Store
	sheetStore  *sheets.Store
	exports     *export.Service
	cutSettings *cutsettings.Store
	shares      *shares.Store
	renderer    *renderer
	static      fs.FS
	// desktop is what only the desktop app has; desktopPort is its port.
	desktop     DesktopDeps
	desktopPort string
	// exts add what the core doesn't have (extension.go).
	exts []Extension
}

type Deps struct {
	Config      config.Config
	DB          *pgxpool.Pool
	Users       *users.Store
	Sessions    *auth.Sessions
	Designs     *designs.Service
	DesignStore *designs.Store
	Sheets      *sheets.Store
	Exports     *export.Service
	CutSettings *cutsettings.Store
	Shares      *shares.Store
	// Desktop is used only when Config.Desktop is set.
	Desktop DesktopDeps
	// Extensions add to the site, in order (extension.go).
	Extensions []Extension
}

func New(d Deps) (*Server, error) {
	var fsys fs.FS = embedded
	reload := false
	if !d.Config.IsProduction() {
		if _, err := os.Stat(sourceDir + "/templates"); err == nil {
			fsys = os.DirFS(sourceDir)
			reload = true
		}
	}
	static, err := fs.Sub(fsys, "static")
	if err != nil {
		return nil, err
	}
	var desktopPort string
	if d.Config.Desktop {
		if desktopPort = portOf(d.Config.BaseURL); desktopPort == "" || d.Desktop.LocalUserID == 0 || d.Desktop.Quit == nil {
			return nil, errors.New("the desktop app needs a base URL with a port, its account and a way to quit")
		}
	}
	rd := newRenderer(fsys, reload, strconv.FormatInt(time.Now().Unix(), 36))
	rd.extra = template.FuncMap{}
	statics := overlayFS{static}
	for _, e := range d.Extensions {
		if e.Templates != nil {
			rd.layers = append(rd.layers, e.Templates)
		}
		if e.Static != nil {
			statics = append(statics, e.Static)
		}
		for name, fn := range e.Funcs {
			rd.extra[name] = fn
		}
	}
	s := &Server{
		cfg:         d.Config,
		db:          d.DB,
		users:       d.Users,
		sessions:    d.Sessions,
		designs:     d.Designs,
		designStore: d.DesignStore,
		sheetStore:  d.Sheets,
		exports:     d.Exports,
		cutSettings: d.CutSettings,
		shares:      d.Shares,
		static:      statics,
		renderer:    rd,
		desktop:     d.Desktop,
		desktopPort: desktopPort,
		exts:        d.Extensions,
	}
	for _, e := range d.Extensions {
		if e.Init != nil {
			if err := e.Init(s); err != nil {
				return nil, fmt.Errorf("extension %s: %w", e.Name, err)
			}
		}
	}
	return s, nil
}

// Handler returns the full middleware chain and routes.
func (s *Server) Handler() http.Handler {
	mux := newRouter()
	// The library is the front page; an extension can put its own there.
	mux.Handle("GET /{$}", http.RedirectHandler("/designs", http.StatusSeeOther))
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler(s.static, s.renderer.reload)))
	// Browsers and feed readers ask for this path without being told to.
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFileFS(w, r, s.static, "img/favicon-32.png")
	})
	s.registerDesignRoutes(mux)
	s.registerSheetRoutes(mux)
	s.registerExportRoutes(mux)
	s.registerCutRoutes(mux)
	s.registerLabRoutes(mux)
	s.registerShareRoutes(mux)
	s.registerDesktopRoutes(mux)
	mux.HandleFunc("/", s.NotFound)
	for _, e := range s.exts {
		if e.Routes != nil {
			e.Routes(mux)
		}
	}

	csrf := http.NewCrossOriginProtection()
	for _, e := range s.exts {
		for _, p := range e.CrossSitePosts {
			csrf.AddInsecureBypassPattern(p)
		}
	}

	var h http.Handler = mux.mux()
	h = s.loadUser(h)
	if s.cfg.Desktop {
		h = s.saveDownloads(h)
	}
	// Extensions' middleware sees the session and can change the viewer
	// before the user is loaded; the first extension is outermost.
	for i := len(s.exts) - 1; i >= 0; i-- {
		if m := s.exts[i].Middleware; m != nil {
			h = m(h)
		}
	}
	if s.cfg.Desktop {
		h = s.desktopGate(h)
	}
	h = s.sessions.Middleware(h)
	h = csrf.Handler(h)
	var csp CSPSources
	for _, e := range s.exts {
		csp.Add(e.CSP)
	}
	h = securityHeaders(s.cfg.IsProduction(), contentSecurityPolicy(csp), h)
	for i := len(s.exts) - 1; i >= 0; i-- {
		if o := s.exts[i].Outer; o != nil {
			h = o(h)
		}
	}
	h = logRequests(h)
	h = recoverPanics(h)
	return h
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}

type userKey struct{}

// loadUser turns the session's user ID into a full user for templates.
func (s *Server) loadUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, err := s.WithUser(r)
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// WithUser loads the account the request acts as (auth.UserID) for
// CurrentUser. The site does it for every request just before its
// routes; an extension's middleware that answers a request itself can do
// it sooner.
func (s *Server) WithUser(r *http.Request) (*http.Request, error) {
	id, ok := auth.UserID(r.Context())
	if !ok {
		return r, nil
	}
	u, err := s.users.Get(r.Context(), id)
	if errors.Is(err, users.ErrNotFound) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	return r.WithContext(context.WithValue(r.Context(), userKey{}, &u)), nil
}

func CurrentUser(r *http.Request) *users.User {
	u, _ := r.Context().Value(userKey{}).(*users.User)
	return u
}

func staticHandler(fsys fs.FS, dev bool) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dev {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			// URLs carry a ?v= version that changes on each deploy.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
