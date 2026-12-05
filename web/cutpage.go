package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/marcrleonard/stickerbed/cutsettings"
	"github.com/marcrleonard/stickerbed/sheets"
)

// The cutting pages: lay out sheets (or a test grid) on a page with
// registration marks, print it, and run a Silhouette cutter from the
// browser, without Silhouette Studio. The work is in static/js/cut.js,
// testcut.js and silhouette.js; the server supplies the sheets that can go
// on the page, the papers, the person's saved cut settings and, through
// the export endpoints, each sheet's picture and cut lines.

func (s *Server) registerCutRoutes(mux *Router) {
	mux.HandleFunc("GET /test-sheet", s.testSheetPage)
	mux.HandleFunc("GET /cut/test", s.testCutPage)
	mux.HandleFunc("POST /cut/settings", s.saveCutSetting)
	mux.HandleFunc("DELETE /cut/settings/{id}", s.deleteCutSetting)
}

type cutPage struct {
	Sheet    sheets.Sheet
	DataJSON template.JS
}

type cutPageJSON struct {
	// Sheet is the one the page was opened for; Sheets are the person's
	// own sheets with stickers, any of which can join it on the page.
	Sheet  layoutSheetJSON   `json:"sheet"`
	Sheets []layoutSheetJSON `json:"sheets"`
	// Papers, by key ("letter", "a4"), portrait way up.
	Papers   map[string]paperJSON `json:"papers"`
	InsetMM  float64              `json:"inset_mm"`
	CornerMM float64              `json:"corner_mm"`
	// The person's saved settings, offered beside the starting guesses.
	Settings []cutsettings.Setting `json:"settings"`
}

func (s *Server) cutSheetPage(w http.ResponseWriter, r *http.Request) {
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	sh, ok := s.LoadSheet(w, r)
	if !ok {
		return
	}
	settings, err := s.cutSettings.List(r.Context(), u.ID)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	own, err := s.sheetStore.ListByOwner(r.Context(), u.ID, true)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	data := cutPageJSON{
		Sheet:  layoutSheet(sh),
		Sheets: []layoutSheetJSON{},
		Papers: map[string]paperJSON{}, InsetMM: sheets.MarkInsetMM, CornerMM: sheets.MarkCornerMM,
		Settings: settings,
	}
	for _, o := range own {
		if len(o.Layout.Items) > 0 {
			data.Sheets = append(data.Sheets, layoutSheet(o))
		}
	}
	for _, c := range sheets.Cutters {
		if c.Brand != "silhouette" {
			continue
		}
		for _, p := range c.Papers {
			data.Papers[strings.ToLower(p.Paper)] = paperJSON{Label: p.Paper, W: p.PaperW, H: p.PaperH, MarksW: p.UsableW, MarksH: p.UsableH}
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Render(w, r, http.StatusOK, "cut", "Print and cut "+sh.Name, cutPage{
		Sheet: sh, DataJSON: template.JS(raw),
	})
}

type layoutSheetJSON struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
	Exports string  `json:"exports"` // where to ask for its picture and cut lines
}

func layoutSheet(sh sheets.Sheet) layoutSheetJSON {
	a := sh.Area()
	return layoutSheetJSON{ID: sh.ID, Name: sh.Name, W: a.W, H: a.H, Exports: fmt.Sprintf("/sheets/%d/exports", sh.ID)}
}

// paperJSON is a paper's size and how far apart the registration marks
// on it are, portrait way up.
type paperJSON struct {
	Label  string  `json:"label"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	MarksW float64 `json:"marks_w"`
	MarksH float64 `json:"marks_h"`
}

type testSheetPage struct {
	SignedIn  bool
	Materials []material
}

// material is one paper's saved kiss and through cuts; either may be
// missing.
type material struct {
	Name    string
	Kiss    *cutsettings.Setting
	Through *cutsettings.Setting
}

// groupMaterials pairs each material's kiss and through cuts, keeping
// the order they come in. Names match whatever their case, as they do
// when saved.
func groupMaterials(list []cutsettings.Setting) []material {
	var out []material
	at := map[string]int{}
	for i := range list {
		set := &list[i]
		key := strings.ToLower(set.Material)
		n, ok := at[key]
		if !ok {
			n = len(out)
			at[key] = n
			out = append(out, material{Name: set.Material})
		}
		if set.Cut == "through" {
			out[n].Through = set
		} else {
			out[n].Kiss = set
		}
	}
	return out
}

// testSheetPage explains test sheets to anyone and, to a signed-in
// person, lists the materials they have saved. The test itself is on
// /cut/test.
func (s *Server) testSheetPage(w http.ResponseWriter, r *http.Request) {
	page := testSheetPage{}
	if u := CurrentUser(r); u != nil {
		settings, err := s.cutSettings.List(r.Context(), u.ID)
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
		page.SignedIn = true
		page.Materials = groupMaterials(settings)
	}
	s.Render(w, r, http.StatusOK, "testsheet", "Test sheets", page)
}

type testCutPage struct {
	DataJSON template.JS
}

// testCutPage prints and cuts a grid of small squares, each with a
// different force and depth, so a person can find what kiss-cuts or cuts
// through their sticker paper, and save it.
func (s *Server) testCutPage(w http.ResponseWriter, r *http.Request) {
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	settings, err := s.cutSettings.List(r.Context(), u.ID)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	raw, err := json.Marshal(map[string]any{"settings": settings})
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Render(w, r, http.StatusOK, "testcut", "Test sheet", testCutPage{DataJSON: template.JS(raw)})
}

// saveCutSetting stores a material's kiss or through cut and returns all
// of the person's settings.
func (s *Server) saveCutSetting(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to save cut settings.")
		return
	}
	var in cutsettings.Setting
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		JSONError(w, http.StatusBadRequest, "The setting could not be read.")
		return
	}
	if err := in.Clean(); err != nil {
		JSONError(w, http.StatusUnprocessableEntity, Sentence(err.Error()))
		return
	}
	saved, err := s.cutSettings.Save(r.Context(), u.ID, in)
	if errors.Is(err, cutsettings.ErrTooMany) {
		JSONError(w, http.StatusUnprocessableEntity, Sentence(err.Error()))
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.writeCutSettings(w, r, u.ID, saved.ID)
}

func (s *Server) deleteCutSetting(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to change cut settings.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		JSONError(w, http.StatusNotFound, "That setting is already gone.")
		return
	}
	err = s.cutSettings.Delete(r.Context(), u.ID, id)
	if errors.Is(err, cutsettings.ErrNotFound) {
		JSONError(w, http.StatusNotFound, "That setting is already gone.")
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.writeCutSettings(w, r, u.ID, 0)
}

// writeCutSettings answers with the person's settings and, after a save,
// which one was saved.
func (s *Server) writeCutSettings(w http.ResponseWriter, r *http.Request, userID, savedID int64) {
	list, err := s.cutSettings.List(r.Context(), userID)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"settings": list, "saved": savedID})
}
