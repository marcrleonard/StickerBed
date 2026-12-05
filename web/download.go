package web

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/marcrleonard/stickerbed/designs"
)

func WantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// download sends the original (or the print PNG of an SVG design) as an
// attachment and counts it. It is a POST so crawlers following links don't
// inflate counts.
// download sends a design's file. Browsing is open to everyone, but
// downloading needs an account.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/designs/"+r.PathValue("id"))
	if u == nil {
		return
	}
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	dl, err := s.designs.OpenDownload(r.Context(), d, r.FormValue("format"), u.ID)
	if errors.Is(err, designs.ErrNotFound) || errors.Is(err, designs.ErrFormatUnavailable) {
		s.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer dl.Body.Close()
	h := w.Header()
	h.Set("Content-Type", dl.ContentType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": dl.Filename}))
	// Uploaded files never render as part of the site, even if opened directly.
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cache-Control", "private, no-store")
	if _, err := io.Copy(w, dl.Body); err != nil {
		slog.Warn("send download", "design", d.ID, "err", err)
	}
}
