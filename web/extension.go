package web

import (
	"errors"

	"html/template"
	"io/fs"
	"net/http"
	"sort"

	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/users"
)

// Extension adds to the site what the core doesn't have. The core is one
// person's sticker library; an extension can make it a site for many
// people (sign-in, other people's stickers, admin pages) without the core
// knowing about any of it. Every field is optional.
type Extension struct {
	// Name identifies the extension in errors and names its page data
	// (.Ext.<Name>).
	Name string

	// Init is given the server once it is made, before it serves, for
	// handlers that render pages with it.
	Init func(s *Server) error

	// Templates is laid over the core's: a file with the same path
	// (templates/layout.html, templates/partials/header.html,
	// templates/design.html) replaces the core's, a new one adds a page or
	// partial, and a {{define}} in an extension partial replaces the
	// core's template of that name. The core's pages leave empty
	// {{block}}s for extensions to fill.
	Templates fs.FS
	// Static is laid over the core's static files, served under /static/.
	Static fs.FS
	// Funcs are added to the templates' functions.
	Funcs template.FuncMap

	// Routes registers the extension's handlers. A pattern the core also
	// registers replaces the core's handler; the core's stays reachable
	// through the Server's exported handlers where an extension wants to
	// fall back to it.
	Routes func(r *Router)

	// Middleware wraps the routes inside the session middleware, so it
	// sees the signed-in account and can change it (auth.WithUserID). Extensions'
	// middleware runs in the order given, the first outermost.
	Middleware func(next http.Handler) http.Handler
	// Outer wraps the whole site outside the session and cross-origin
	// checks, for things like redirecting to a canonical host.
	Outer func(next http.Handler) http.Handler

	// Page adds to the core's pages before they render: what it returns is
	// the page's .Ext.<Name>, and it may change the page's title and what
	// it tells search engines. It is called for every page, with the
	// page's template name and the data the core made for it (DesignPage,
	// BuilderPage, SettingsPage, …; nil for some pages).
	Page func(p *Page) (any, error)

	// PickerTabs changes the tabs of the sheet builder's Add a sticker
	// dialog. The core's one tab is the owner's own stickers ("mine").
	PickerTabs func(r *http.Request, owner *users.User, tabs []PickerTab) ([]PickerTab, error)

	// CSP adds sources to the Content-Security-Policy.
	CSP CSPSources
	// CrossSitePosts are route patterns that accept posts from other sites
	// (sign-in providers' form callbacks, a phone's share sheet).
	CrossSitePosts []string
}

// A Page is one of the site's pages about to render, for Extension.Page.
type Page struct {
	Request *http.Request
	// Name is the page's template: "design", "builder", "settings", …
	Name string
	// Data is what the core made for the page.
	Data any
	// Title and Meta are the page's; an extension may change them.
	Title string
	Meta  PageMeta
}

// PickerTab is a tab of the sheet builder's Add a sticker dialog. Its
// stickers are either listed with the page (Designs, searched in the
// page) or found by the server: Search is a URL the dialog asks with
// ?q=, which answers {"designs": [...]} (DesignJSON).
type PickerTab struct {
	Key, Label string
	// Empty is what the tab says when it has no stickers.
	Empty   string
	Designs []designs.Design
	Search  string
}

// CSPSources are hosts an extension needs in the Content-Security-Policy.
type CSPSources struct {
	Script, Style, Font, Img, Connect, FormAction []string
}

// Router collects the site's routes. Registering a pattern again replaces
// the handler, so an extension can take over one of the core's pages.
type Router struct {
	routes map[string]http.Handler
}

func newRouter() *Router { return &Router{routes: map[string]http.Handler{}} }

// Handle registers h for pattern (net/http.ServeMux syntax), replacing any
// handler already registered for exactly that pattern.
func (r *Router) Handle(pattern string, h http.Handler) { r.routes[pattern] = h }

// HandleFunc is Handle for a function.
func (r *Router) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.routes[pattern] = http.HandlerFunc(h)
}

// mux builds the ServeMux, in a stable order.
func (r *Router) mux() *http.ServeMux {
	patterns := make([]string, 0, len(r.routes))
	for p := range r.routes {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)
	mux := http.NewServeMux()
	for _, p := range patterns {
		mux.Handle(p, r.routes[p])
	}
	return mux
}

// overlayFS reads a file from the first layer that has it: the extensions'
// in reverse order (the last one given wins), then the core's.
type overlayFS []fs.FS

func (o overlayFS) Open(name string) (fs.File, error) {
	for i := len(o) - 1; i >= 0; i-- {
		f, err := o[i].Open(name)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}
