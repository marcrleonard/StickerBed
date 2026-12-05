package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/users"
)

// renderer parses each page together with the shared layout and partials.
// In development it re-parses on every request so template edits show up
// on refresh.
type renderer struct {
	// layers are where templates come from: the core's first, then each
	// extension's, so later definitions replace earlier ones.
	layers  []fs.FS
	extra   template.FuncMap
	reload  bool
	version string
	mu      sync.Mutex
	cache   map[string]*template.Template
}

func newRenderer(fsys fs.FS, reload bool, version string) *renderer {
	return &renderer{layers: []fs.FS{fsys}, reload: reload, version: version, cache: map[string]*template.Template{}}
}

// ThumbURL is a design's thumbnail, with its version.
func ThumbURL(d designs.Design) string {
	return "/media/designs/" + strconv.FormatInt(d.ID, 10) + "/thumb?v=" + d.FileVersion(d.ThumbnailKey)
}

func cutlinesURL(d designs.Design) string {
	return "/media/designs/" + strconv.FormatInt(d.ID, 10) + "/cutlines.json?v=" + d.FileVersion(d.CutlinesKey)
}

// chipNav is the data for the category chips partial.
type chipNav struct {
	Categories []designs.Category
	Current    string
	Link       CategoryLink // the page the chips change the category of
}

// CategoryLink is a page the category chips lead to, in each category.
type CategoryLink interface {
	CurrentCategory() string
	WithCategory(slug string) string
}

// pageData is what every template receives.
type pageData struct {
	SiteName string
	Title    string
	User     *users.User
	Path     string // current path, for sign-in return links
	// Desktop is true in the desktop app.
	Desktop bool
	// ToolsMissing names the image tools the desktop app can't find.
	ToolsMissing string
	// InWindow is true in the desktop app's own window; NativeCutter when
	// the app can reach a Silhouette over USB for the page.
	InWindow     bool
	NativeCutter bool
	// Section is the desktop app's sidebar entry for this page: stickers,
	// sheets, test or settings.
	Section string
	// BaseURL is the site's public address, for absolute links.
	BaseURL string
	// Meta is what the page tells search engines and link previews.
	Meta PageMeta
	// Ext holds each extension's page data by its name (Extension.PageData).
	Ext  map[string]any
	Data any
}

// staticURL is a file under static/ with the version of this start, so
// browsers fetch it again after a deploy.
func (rd *renderer) staticURL(path string) string { return "/static/" + path + "?v=" + rd.version }

// StaticURL is a static file's address, as templates' static func gives it.
func (s *Server) StaticURL(path string) string { return s.renderer.staticURL(path) }

func (rd *renderer) funcs() template.FuncMap {
	return template.FuncMap{
		// static returns a cache-busted URL for a file under static/.
		"static":    rd.staticURL,
		"designURL": func(id int64) string { return "/designs/" + strconv.FormatInt(id, 10) },
		// Media URLs carry a version, so a browser's cached copy can never
		// be shown for a different file.
		"thumbURL":    ThumbURL,
		"cutlinesURL": cutlinesURL,
		// cutViewBox frames a w × h mm design with room for the largest
		// cut-line offset on every side.
		"cutViewBox": func(w, h float64) string {
			m := cutline.MaxOffsetMM + 1
			return fmt.Sprintf("%g %g %g %g", -m, -m, w+2*m, h+2*m)
		},
		"defaultOffset": func() float64 { return cutline.DefaultOffsetMM },
		"monthYear":     func(t time.Time) string { return t.Format("January 2006") },
		"shortDate":     func(t time.Time) string { return t.Format("Jan 2, 2006") },
		// mm formats millimeters to at most one decimal place: 50, 33.3.
		"mm": func(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) },
		"chipNav": func(cats []designs.Category, link CategoryLink) chipNav {
			return chipNav{Categories: cats, Current: link.CurrentCategory(), Link: link}
		},
		"compact":    compactCount,
		"inc":        func(i int) int { return i + 1 },
		"formatName": FormatLabel,
		"commas":     withCommas,
		"count":      func(n int64) string { return withCommas(int(n)) },
		"ago":        func(t any) string { return timeAgo(timeOf(t), time.Now()) },
		"isoTime":    func(t any) string { return timeOf(t).UTC().Format(time.RFC3339) },
		"fullTime":   func(t any) string { return timeOf(t).UTC().Format("Jan 2, 2006, 15:04 UTC") },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		},
	}
}

func (rd *renderer) template(page string) (*template.Template, error) {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	if t, ok := rd.cache[page]; ok && !rd.reload {
		return t, nil
	}
	funcs := rd.funcs()
	for name, fn := range rd.extra {
		funcs[name] = fn
	}
	t := template.New("layout.html").Funcs(funcs)
	found := false
	for _, layer := range rd.layers {
		var patterns []string
		for _, p := range []string{"templates/layout.html", "templates/partials/*.html", "templates/" + page + ".html"} {
			if m, _ := fs.Glob(layer, p); len(m) > 0 {
				patterns = append(patterns, p)
				if p == "templates/"+page+".html" {
					found = true
				}
			}
		}
		if len(patterns) == 0 {
			continue
		}
		var err error
		if t, err = t.ParseFS(layer, patterns...); err != nil {
			return nil, fmt.Errorf("parse %s: %w", page, err)
		}
	}
	if !found {
		return nil, fmt.Errorf("no template for page %q", page)
	}
	rd.cache[page] = t
	return t, nil
}

// render writes a full page that search engines leave out (PageMeta's
// zero value). It renders into a buffer first so a template error never
// leaves a half-written page.
func (s *Server) Render(w http.ResponseWriter, r *http.Request, status int, page, title string, data any) {
	s.RenderPage(w, r, status, page, title, PageMeta{}, data)
}

// renderPage is render with what the page tells search engines and link
// previews about itself.
func (s *Server) RenderPage(w http.ResponseWriter, r *http.Request, status int, page, title string, meta PageMeta, data any) {
	t, err := s.renderer.template(page)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	pd := pageData{
		SiteName:     s.cfg.SiteName,
		User:         CurrentUser(r),
		Path:         r.URL.RequestURI(),
		Data:         data,
		BaseURL:      s.cfg.BaseURL,
		Desktop:      s.cfg.Desktop,
		InWindow:     s.inWindow(r),
		NativeCutter: s.cfg.Desktop && s.desktop.Cutter != nil,
	}
	if s.cfg.Desktop {
		pd.ToolsMissing = s.desktop.ToolsMissing
		pd.Section = desktopSection(r.URL.Path)
	}
	p := &Page{Request: r, Name: page, Data: data, Title: title, Meta: meta}
	for _, e := range s.exts {
		if e.Page == nil {
			continue
		}
		v, err := e.Page(p)
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
		if pd.Ext == nil {
			pd.Ext = map[string]any{}
		}
		pd.Ext[e.Name] = v
	}
	pd.Title, pd.Meta = p.Title, p.Meta
	var buf bytes.Buffer
	if err := t.Execute(&buf, pd); err != nil {
		s.ServerError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) ServerError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	http.Error(w, "Something went wrong on our side. Try again in a moment.", http.StatusInternalServerError)
}
