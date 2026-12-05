package web

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// contentSecurityPolicy allows only the site's own scripts, styles,
// fonts and connections, plus what extensions add. Alpine uses its CSP
// build, so no 'unsafe-eval' is needed; blob: lets the upload form
// preview the chosen file. Forms may post only to this site.
func contentSecurityPolicy(extra CSPSources) string {
	list := func(directive string, base string, more []string) string {
		return strings.Join(append([]string{directive, base}, more...), " ")
	}
	return strings.Join([]string{
		"default-src 'self'",
		list("script-src", "'self'", extra.Script),
		list("style-src", "'self'", extra.Style),
		list("font-src", "'self'", extra.Font),
		list("img-src", "'self' data: blob:", extra.Img),
		list("connect-src", "'self'", extra.Connect),
		list("form-action", "'self'", extra.FormAction),
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"object-src 'none'",
	}, "; ")
}

// Add appends another set of sources.
func (c *CSPSources) Add(o CSPSources) {
	c.Script = append(c.Script, o.Script...)
	c.Style = append(c.Style, o.Style...)
	c.Font = append(c.Font, o.Font...)
	c.Img = append(c.Img, o.Img...)
	c.Connect = append(c.Connect, o.Connect...)
	c.FormAction = append(c.FormAction, o.FormAction...)
}

func securityHeaders(production bool, csp string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		if production {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") {
			return
		}
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start))
	})
}

func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
				http.Error(w, "Something went wrong on our side. Try again in a moment.", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
