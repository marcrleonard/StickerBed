package web

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"

	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/export"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/users"
)

func (s *Server) registerExportRoutes(mux *Router) {
	mux.HandleFunc("GET /sheets/{id}/cut", s.cutSheetPage)
	mux.HandleFunc("POST /sheets/{id}/exports", s.startExport)
	mux.HandleFunc("GET /sheets/{id}/exports/{eid}", s.exportStatus)
	mux.HandleFunc("GET /sheets/{id}/exports/{eid}/{file}", s.exportFile)
}

// downloadableSheet loads the sheet in the URL if the viewer may download
// it: they are signed in, and it is theirs or public.
func (s *Server) downloadableSheet(w http.ResponseWriter, r *http.Request) (sheets.Sheet, *users.User, bool) {
	u := CurrentUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if u == nil || err != nil {
		JSONError(w, http.StatusNotFound, "Sheet not found.")
		return sheets.Sheet{}, nil, false
	}
	sh, err := s.sheetStore.Get(r.Context(), id)
	if errors.Is(err, sheets.ErrNotFound) || (err == nil && !sh.VisibleTo(u.ID)) {
		JSONError(w, http.StatusNotFound, "Sheet not found.")
		return sheets.Sheet{}, nil, false
	}
	if err != nil {
		s.ServerError(w, r, err)
		return sheets.Sheet{}, nil, false
	}
	return sh, u, true
}

func (s *Server) startExport(w http.ResponseWriter, r *http.Request) {
	sh, u, ok := s.downloadableSheet(w, r)
	if !ok {
		return
	}
	id, err := s.exports.Start(r.Context(), sh, u.ID)
	if errors.Is(err, export.ErrEmpty) {
		JSONError(w, http.StatusUnprocessableEntity, "There's nothing on the sheet to download. It needs at least one sticker that fits.")
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{
		"id":  id,
		"url": fmt.Sprintf("/sheets/%d/exports/%d", sh.ID, id),
	})
}

// exportJSON is what the builder shows while and after an export runs.
type exportJSON struct {
	Status   string `json:"status"`
	Message  string `json:"message,omitempty"`
	Stickers int    `json:"stickers"`
	PNG      string `json:"png,omitempty"`
	SVG      string `json:"svg,omitempty"`
	// Cut is the cut lines as points, for cutting from the browser.
	Cut string `json:"cut,omitempty"`
}

func (s *Server) loadExport(w http.ResponseWriter, r *http.Request) (sheets.Sheet, export.Export, bool) {
	sh, u, ok := s.downloadableSheet(w, r)
	if !ok {
		return sh, export.Export{}, false
	}
	eid, err := strconv.ParseInt(r.PathValue("eid"), 10, 64)
	if err != nil {
		JSONError(w, http.StatusNotFound, "Export not found.")
		return sh, export.Export{}, false
	}
	e, err := s.exports.Get(r.Context(), eid, u.ID)
	if errors.Is(err, export.ErrNotFound) || (err == nil && e.SheetID != sh.ID) {
		JSONError(w, http.StatusNotFound, "Export not found. It may have been replaced by a newer one.")
		return sh, export.Export{}, false
	}
	if err != nil {
		s.ServerError(w, r, err)
		return sh, export.Export{}, false
	}
	return sh, e, true
}

func (s *Server) exportStatus(w http.ResponseWriter, r *http.Request) {
	sh, e, ok := s.loadExport(w, r)
	if !ok {
		return
	}
	out := exportJSON{Status: e.Status, Message: e.StatusMessage, Stickers: e.Stickers}
	if e.Status == export.StatusReady {
		base := fmt.Sprintf("/sheets/%d/exports/%d/", sh.ID, e.ID)
		out.PNG, out.SVG, out.Cut = base+"png", base+"svg", base+"cut"
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) exportFile(w http.ResponseWriter, r *http.Request) {
	sh, e, ok := s.loadExport(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("file")
	body, err := s.exports.Open(r.Context(), e, kind)
	if errors.Is(err, export.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer body.Close()
	// For example garden-friends-171.45x234.95mm.png, so the size to type
	// in is in the name.
	area := sh.Area()
	ext := map[string]string{"png": "png", "svg": "svg", "cut": "json"}[kind]
	name := fmt.Sprintf("%s-%sx%smm.%s", designs.FileSlug(sh.Name), mmText(area.W), mmText(area.H), ext)
	h := w.Header()
	h.Set("Content-Type", map[string]string{"png": "image/png", "svg": "image/svg+xml", "cut": "application/json"}[kind])
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cache-Control", "private, no-store")
	if _, err := io.Copy(w, body); err != nil {
		slog.Warn("send export", "export", e.ID, "err", err)
	}
}

// inches formats mm as inches to three decimals: 6.75, 0.625.
func inches(mm float64) string {
	return strconv.FormatFloat(math.Round(mm/25.4*1000)/1000, 'f', -1, 64)
}

func mmText(mm float64) string {
	return strconv.FormatFloat(math.Round(mm*100)/100, 'f', -1, 64)
}
