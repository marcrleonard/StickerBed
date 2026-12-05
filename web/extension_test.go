package web

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestExtension checks what an extension can do: replace one of the core's
// routes, add a page in the core's layout, replace a partial, add static
// files and template functions, add to pages and change their titles, and
// allow cross-site posts.
func TestExtension(t *testing.T) {
	var srv *Server
	ext := Extension{
		Name: "test",
		Templates: fstest.MapFS{
			"templates/hello.html":          {Data: []byte(`{{define "content"}}<p id="hello">{{shout .Ext.test}}</p>{{end}}`)},
			"templates/partials/brand.html": {Data: []byte(`{{define "brand"}}Brand from the extension{{end}}`)},
		},
		Static: fstest.MapFS{"ext.txt": {Data: []byte("from the extension")}},
		Funcs:  template.FuncMap{"shout": func(s any) string { return strings.ToUpper(s.(string)) }},
		Routes: func(r *Router) {
			r.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
				srv.Render(w, r, http.StatusOK, "hello", "Hello", nil)
			})
			// Replaces the core's not-found page.
			r.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "extension's not found", http.StatusNotFound)
			})
			r.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {})
		},
		Page: func(p *Page) (any, error) {
			if p.Name == "hello" {
				p.Title = "Changed title"
			}
			return "hi there", nil
		},
		CSP:            CSPSources{Img: []string{"https://img.example"}},
		CrossSitePosts: []string{"POST /hook"},
	}
	site := newTestSite(t, func(d *Deps) { d.Extensions = []Extension{ext} })
	srv = site.srv
	h := srv.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	rec := get("/hello")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `<p id="hello">HI THERE</p>`) {
		t.Fatalf("extension page: %d %s", rec.Code, body)
	}
	if !strings.Contains(body, `<title>Changed title</title>`) || !strings.Contains(body, "Brand from the extension") {
		t.Error("the extension's page isn't in the core's layout with the extension's brand and title")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "img-src 'self' data: blob:") ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "https://img.example") {
		t.Errorf("CSP lacks the extension's source: %s", rec.Header().Get("Content-Security-Policy"))
	}
	if rec := get("/no/such/page"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "extension's not found") {
		t.Errorf("replacing a core route: %d %q", rec.Code, rec.Body)
	}
	if rec := get("/static/ext.txt"); rec.Body.String() != "from the extension" {
		t.Errorf("extension static file: %q", rec.Body)
	}
	if rec := get("/static/js/app.js"); rec.Code != http.StatusOK {
		t.Errorf("core static file behind the extension's: %d", rec.Code)
	}

	r := httptest.NewRequest(http.MethodPost, "/hook", nil)
	r.Header.Set("Origin", "https://elsewhere.example")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code == http.StatusForbidden {
		t.Error("a cross-site post the extension allows was refused")
	}
}
