package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/marcrleonard/stickerbed/cutline"
	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/export"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/users"
)

// libraryLimit caps how many starred designs the builder lists.
const libraryLimit = 200

func (s *Server) registerSheetRoutes(mux *Router) {
	mux.HandleFunc("GET /sheets", s.sheetList)
	mux.HandleFunc("POST /sheets", s.createSheet)
	mux.HandleFunc("GET /sheets/{id}", s.sheetPage)
	mux.HandleFunc("PUT /sheets/{id}", s.saveSheet)
	mux.HandleFunc("POST /sheets/{id}/delete", s.deleteSheet)
	mux.HandleFunc("POST /designs/{id}/add-to-sheet", s.addToSheet)
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings", s.saveSettings)
}

// defaultOffset returns the cut line offset a new sheet starts with: the
// user's saved default, or the site's.
func defaultOffset(u *users.User) float64 {
	if u.DefaultCutOffsetMM != nil && sheets.ValidOffset(*u.DefaultCutOffsetMM) {
		return *u.DefaultCutOffsetMM
	}
	return cutline.DefaultOffsetMM
}

// sheetList is the viewer's own sheets, private ones included, most
// recently changed first.
func (s *Server) sheetList(w http.ResponseWriter, r *http.Request) {
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	list, err := s.sheetStore.ListByOwner(r.Context(), u.ID, true)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	data := SheetsPage{}
	if data.Tiles, err = s.SheetTiles(r, list); err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Render(w, r, http.StatusOK, "sheets", "Sheets", data)
}

// SheetsPage is the person's own sheets.
type SheetsPage struct {
	Tiles []SheetTile
}

func (s *Server) createSheet(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/sheets")
	if u == nil {
		return
	}
	id, err := s.sheetStore.Create(r.Context(), u.ID, "Untitled sheet", defaultOffset(u))
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/sheets/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// LoadSheet returns the sheet in the URL if the viewer may see it;
// otherwise it answers not found.
func (s *Server) LoadSheet(w http.ResponseWriter, r *http.Request) (sheets.Sheet, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.NotFound(w, r)
		return sheets.Sheet{}, false
	}
	sh, err := s.sheetStore.Get(r.Context(), id)
	if errors.Is(err, sheets.ErrNotFound) || (err == nil && !sh.VisibleTo(ViewerID(r))) {
		s.NotFound(w, r)
		return sheets.Sheet{}, false
	}
	if err != nil {
		s.ServerError(w, r, err)
		return sheets.Sheet{}, false
	}
	return sh, true
}

// The builder's data, embedded in the page as JSON for builder.js.
type builderJSON struct {
	Sheet      sheetJSON              `json:"sheet"`
	ReadOnly   bool                   `json:"readonly"`
	Sizes      []sizeJSON             `json:"sizes"`
	Fonts      []fontJSON             `json:"fonts"`
	Colors     []colorJSON            `json:"colors"`
	Designs    map[string]DesignJSON  `json:"designs"`
	Tabs       []pickerTabJSON        `json:"tabs"`
	Placements []sheets.ItemPlacement `json:"placements"`
	Limits     limitsJSON             `json:"limits"`
}

// pickerTabJSON is a tab of the Add a sticker dialog: the designs listed
// with the page, or a URL that searches for them.
type pickerTabJSON struct {
	Key     string  `json:"key"`
	Empty   string  `json:"empty"`
	Designs []int64 `json:"designs,omitempty"`
	Search  string  `json:"search,omitempty"`
}

type sheetJSON struct {
	ID          int64         `json:"id"`
	Name        string        `json:"name"`
	Visibility  string        `json:"visibility"`
	CutOffsetMM float64       `json:"cut_offset_mm"`
	WidthMM     float64       `json:"width_mm"`
	HeightMM    float64       `json:"height_mm"`
	Items       []sheets.Item `json:"items"`
}

// sizeJSON is a common sheet size the builder offers, portrait way up.
type sizeJSON struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Short string  `json:"short,omitempty"` // a paper size's name, either way up
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

type fontJSON struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	CSS  string `json:"css"`
}

type colorJSON struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Fill string `json:"fill"`
	Ink  string `json:"ink"`
}

// DesignJSON is what the sheet builder needs to know about a ready design.
type DesignJSON struct {
	ID       int64   `json:"id"`
	Title    string  `json:"title"`
	Thumb    string  `json:"thumb"`
	CutLines string  `json:"cutlines"`
	WidthMM  float64 `json:"width_mm"` // default size
	// CutOffsetMM is the offset the maker saved; stickers added to a sheet
	// start with it.
	CutOffsetMM *float64 `json:"cut_offset_mm,omitempty"`
	Aspect      float64  `json:"aspect"`
	// CutShape is the preset cut shape the maker chose, if any; stickers
	// start with it too. ArtRadius sizes a circle cut (Design.Radius).
	CutShape  string  `json:"cut_shape,omitempty"`
	ArtRadius float64 `json:"art_radius"`
	// A PNG or JPEG prints sharp up to SharpWidthMM wide (its pixels at
	// the export's resolution); wider, the builder says it's enlarged.
	// Empty for SVGs, which are sharp at any size.
	WidthPx      int     `json:"width_px,omitempty"`
	HeightPx     int     `json:"height_px,omitempty"`
	SharpWidthMM float64 `json:"sharp_width_mm,omitempty"`
}

type limitsJSON struct {
	MinItemMM     float64 `json:"min_item_mm"`
	MaxItemMM     float64 `json:"max_item_mm"`
	MaxTextLen    int     `json:"max_text_len"`
	MaxItems      int     `json:"max_items"`
	DefaultTextMM float64 `json:"default_text_mm"`
	MaxOffsetMM   float64 `json:"max_offset_mm"`
	OffsetStepMM  float64 `json:"offset_step_mm"`
	MaxOutlineMM  float64 `json:"max_outline_mm"`
	// A sheet's sides: each at least MinSheetMM, and the short and long
	// sides at most MaxSheetW and MaxSheetH.
	MinSheetMM float64 `json:"min_sheet_mm"`
	MaxSheetW  float64 `json:"max_sheet_w"`
	MaxSheetH  float64 `json:"max_sheet_h"`
	// PrintDPI is the export's resolution, for saying how sharp an
	// enlarged PNG or JPEG prints.
	PrintDPI int `json:"print_dpi"`
}

// BuilderPage is a sheet's page: the builder for its owner, a look at it
// for anyone else who may see it.
type BuilderPage struct {
	Sheet   sheets.Sheet
	IsOwner bool
	// Tabs are the Add a sticker dialog's.
	Tabs     []PickerTab
	InsetIn  string // where Silhouette users put the image: "0.625 in"
	Cutters  []sheets.Cutter
	DataJSON template.JS
	Upload   UploadForm // the upload dialog's form
}

func (s *Server) sheetPage(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.LoadSheet(w, r)
	if !ok {
		return
	}
	viewer := ViewerID(r)
	isOwner := viewer == sh.OwnerID

	ids := sheets.DesignIDs(sh.Layout.Items)
	var tabs []PickerTab
	if isOwner {
		var err error
		if tabs, err = s.pickerTabs(r, CurrentUser(r)); err != nil {
			s.ServerError(w, r, err)
			return
		}
	}
	byID, err := s.designStore.ByIDs(r.Context(), ids)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}

	data := builderJSON{
		Sheet: sheetJSON{
			ID: sh.ID, Name: sh.Name, Visibility: sh.Visibility,
			CutOffsetMM: sh.CutOffsetMM, WidthMM: sh.Area().W, HeightMM: sh.Area().H, Items: sh.Layout.Items,
		},
		ReadOnly: !isOwner,
		Sizes:    sizeChoices(),
		Designs:  map[string]DesignJSON{},
		Limits: limitsJSON{
			MinItemMM: sheets.MinItemMM, MaxItemMM: sheets.MaxItemMM, MaxTextLen: sheets.MaxTextLen,
			MaxItems: sheets.MaxItems, DefaultTextMM: sheets.DefaultTextMM,
			MaxOffsetMM: cutline.MaxOffsetMM, OffsetStepMM: cutline.OffsetStepMM, MaxOutlineMM: sheets.MaxOutlineMM,
			MinSheetMM: sheets.MinSheetMM, MaxSheetW: sheets.MaxSheet.W, MaxSheetH: sheets.MaxSheet.H,
			PrintDPI: export.DPI,
		},
	}
	if data.Sheet.Items == nil {
		data.Sheet.Items = []sheets.Item{}
	}
	for _, f := range sheets.Fonts {
		data.Fonts = append(data.Fonts, fontJSON{Key: f.Key, Name: f.Name, CSS: f.CSS})
	}
	for _, c := range sheets.Colors {
		data.Colors = append(data.Colors, colorJSON{c.Key, c.Name, c.Fill, c.Ink})
	}
	addDesign := func(d designs.Design) {
		if d.Status != designs.StatusReady || d.WidthPx == 0 || !d.VisibleTo(viewer) {
			return
		}
		data.Designs[strconv.FormatInt(d.ID, 10)] = NewDesignJSON(d)
	}
	for _, t := range tabs {
		tj := pickerTabJSON{Key: t.Key, Empty: t.Empty, Search: t.Search, Designs: []int64{}}
		for _, d := range t.Designs {
			if d.Status == designs.StatusReady {
				addDesign(d)
				tj.Designs = append(tj.Designs, d.ID)
			}
		}
		data.Tabs = append(data.Tabs, tj)
	}
	for _, d := range byID {
		addDesign(d)
	}
	// Positions come from what the owner can use, so a viewer sees the same
	// layout even if some of the owner's designs are private.
	data.Placements = sheets.PlaceItems(sh.Area(), sh.CutOffsetMM, sh.Layout.Items, designSizes(byID, sh.OwnerID), sheets.Keep)
	// Items added since the last save (for example with "Add to sheet")
	// get their spot now; the builder saves it with the next change.
	sheets.ApplyPositions(data.Sheet.Items, data.Placements)

	raw, err := json.Marshal(data) // escapes <, > and &, so it is safe inside <script>
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	page := BuilderPage{Sheet: sh, IsOwner: isOwner, Tabs: tabs, DataJSON: template.JS(raw), Cutters: sheets.Cutters}
	for _, c := range sheets.Cutters {
		if c.InsetMM > 0 {
			page.InsetIn = inches(c.InsetMM) + " in"
		}
	}
	if isOwner {
		if page.Upload, err = s.uploadForm(r.Context(), UploadForm{Visibility: designs.VisibilityPublic, Crop: true}); err != nil {
			s.ServerError(w, r, err)
			return
		}
	}
	s.Render(w, r, http.StatusOK, "builder", sh.Name, page)
}

// pickerTabs are the Add a sticker dialog's tabs for the sheet's owner:
// their own stickers, and whatever extensions add.
func (s *Server) pickerTabs(r *http.Request, owner *users.User) ([]PickerTab, error) {
	mine, err := s.designStore.List(r.Context(), designs.ListOptions{OwnerID: owner.ID, IncludeUnlisted: true, Limit: libraryLimit})
	if err != nil {
		return nil, err
	}
	tabs := []PickerTab{{Key: "mine", Label: "Yours", Designs: mine,
		Empty: "You haven't uploaded any stickers yet. Choose Upload a new sticker to add one."}}
	for _, e := range s.exts {
		if e.PickerTabs != nil {
			if tabs, err = e.PickerTabs(r, owner, tabs); err != nil {
				return nil, err
			}
		}
	}
	return tabs, nil
}

// NewDesignJSON is what the builder needs to know about a ready design.
func NewDesignJSON(d designs.Design) DesignJSON {
	aspect := 1.0
	if d.WidthPx > 0 {
		aspect = float64(d.HeightPx) / float64(d.WidthPx)
	}
	out := DesignJSON{
		ID: d.ID, Title: d.Title, Thumb: ThumbURL(d), CutLines: cutlinesURL(d),
		WidthMM: d.DefaultWidthMM, Aspect: aspect, CutOffsetMM: d.CutOffsetMM,
		CutShape: d.CutPreset, ArtRadius: d.Radius(),
	}
	if sharp := d.SharpWidthMM(export.DPI); sharp > 0 {
		out.WidthPx, out.HeightPx, out.SharpWidthMM = d.WidthPx, d.HeightPx, sharp
	}
	return out
}

// designSizes keeps the designs the sheet's owner can use.
func designSizes(byID map[int64]designs.Design, ownerID int64) map[int64]sheets.DesignSize {
	out := map[int64]sheets.DesignSize{}
	for id, d := range byID {
		if d.UsableBy(ownerID) && d.WidthPx > 0 {
			out[id] = sheets.DesignSize{Aspect: float64(d.HeightPx) / float64(d.WidthPx), ArtRadius: d.Radius()}
		}
	}
	return out
}

func sizeChoices() []sizeJSON {
	out := make([]sizeJSON, len(sheets.SizePresets))
	for i, p := range sheets.SizePresets {
		out[i] = sizeJSON{Key: p.Key, Label: p.Label, Short: p.Short, W: p.W, H: p.H}
	}
	return out
}

type saveRequest struct {
	Name        string        `json:"name"`
	Visibility  string        `json:"visibility"`
	CutOffsetMM float64       `json:"cut_offset_mm"`
	WidthMM     float64       `json:"width_mm"`
	HeightMM    float64       `json:"height_mm"`
	Items       []sheets.Item `json:"items"`
	// Arrange re-packs every sticker automatically, replacing positions.
	Arrange bool `json:"arrange"`
	// Align lines each row up when arranging: "left" (the default),
	// "center" or "right".
	Align sheets.Align `json:"align"`
	// Fill, with Arrange, first scales every sticker by one amount so they
	// all fit the sheet as large as they can (sheets.FillScale).
	Fill bool `json:"fill"`
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func JSONError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// saveSheet stores the builder's state and returns the new arrangement.
// The builder calls it after every change.
func (s *Server) saveSheet(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to save this sheet.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		JSONError(w, http.StatusNotFound, "Sheet not found.")
		return
	}
	var req saveRequest
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JSONError(w, http.StatusBadRequest, "The sheet could not be read.")
		return
	}
	upd, msg := cleanSaveRequest(req)
	if msg != "" {
		JSONError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	byID, err := s.designStore.ByIDs(r.Context(), sheets.DesignIDs(upd.Items))
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	// Designs the user can't use (deleted, or someone else's private one)
	// stay in the list so nothing silently disappears, but aren't placed.
	sizes := designSizes(byID, u.ID)
	if req.Arrange && req.Fill {
		s := sheets.FillScale(upd.Size, upd.CutOffsetMM, upd.Items, sizes)
		for i, it := range upd.Items {
			if _, ok := sizes[it.DesignID]; ok || it.Type == sheets.ItemText {
				upd.Items[i].WidthMM = sheets.ScaledWidth(it.WidthMM, s)
			}
		}
	}
	placements := sheets.PlaceItems(upd.Size, upd.CutOffsetMM, upd.Items, sizes, arrangeFor(req))
	sheets.ApplyPositions(upd.Items, placements)
	err = s.sheetStore.Save(r.Context(), id, u.ID, upd)
	if errors.Is(err, sheets.ErrNotFound) {
		JSONError(w, http.StatusNotFound, "Sheet not found.")
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"placements": placements})
}

// arrangeFor is how a save asks for the sheet to be arranged: not at all,
// or with its rows lined up as asked (left if it didn't say).
func arrangeFor(req saveRequest) sheets.Align {
	switch {
	case !req.Arrange:
		return sheets.Keep
	case sheets.ValidAlign(req.Align):
		return req.Align
	}
	return sheets.AlignLeft
}

func cleanSaveRequest(req saveRequest) (sheets.Update, string) {
	name := strings.Join(strings.Fields(req.Name), " ")
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return sheets.Update{}, "Give the sheet a name."
	case n > sheets.MaxNameLen:
		return sheets.Update{}, "Sheet names can be up to 80 characters."
	}
	if req.Visibility != sheets.VisibilityPublic && req.Visibility != sheets.VisibilityPrivate {
		return sheets.Update{}, "Choose public or private."
	}
	size := sheets.Area{W: math.Round(req.WidthMM*100) / 100, H: math.Round(req.HeightMM*100) / 100}
	if !sheets.ValidSize(size.W, size.H) {
		return sheets.Update{}, fmt.Sprintf("Sheets can be from %s mm a side up to %s × %s mm, either way up.",
			mmText(sheets.MinSheetMM), mmText(sheets.MaxSheet.W), mmText(sheets.MaxSheet.H))
	}
	if !sheets.ValidOffset(req.CutOffsetMM) {
		return sheets.Update{}, "The cut line offset must be 0 to 5 mm in 0.5 mm steps."
	}
	items, err := sheets.CleanItems(req.Items)
	if err != nil {
		return sheets.Update{}, Sentence(strings.TrimPrefix(err.Error(), sheets.ErrInvalid.Error()+": "))
	}
	return sheets.Update{Name: name, Visibility: req.Visibility, CutOffsetMM: req.CutOffsetMM, Size: size, Items: items}, ""
}

func (s *Server) deleteSheet(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/sheets/"+r.PathValue("id"))
	if u == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.NotFound(w, r)
		return
	}
	err = s.exports.DeleteSheet(r.Context(), id, u.ID)
	if errors.Is(err, sheets.ErrNotFound) {
		s.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/sheets", http.StatusSeeOther)
}

// addToSheet puts a design on one of the user's sheets, or a new one, at
// its default size, then opens the builder.
func (s *Server) addToSheet(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/designs/"+r.PathValue("id"))
	if u == nil {
		return
	}
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	if !d.UsableBy(u.ID) {
		s.NotFound(w, r)
		return
	}
	var sheetID int64
	if target := r.FormValue("sheet"); target == "new" || target == "" {
		id, err := s.sheetStore.Create(r.Context(), u.ID, "Untitled sheet", defaultOffset(u))
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
		sheetID = id
	} else {
		id, err := strconv.ParseInt(target, 10, 64)
		if err != nil {
			s.NotFound(w, r)
			return
		}
		sheetID = id
	}
	item := sheets.Item{Type: sheets.ItemDesign, DesignID: d.ID, WidthMM: d.DefaultWidthMM, CutOffsetMM: d.CutOffsetMM, CutShape: d.CutPreset}
	// Likewise the cut shape they were previewing, if they changed it.
	switch shape := r.FormValue("cut_shape"); {
	case shape == "follow":
		item.CutShape = ""
	case cutline.ValidPreset(shape):
		item.CutShape = shape
	}
	// The offset the visitor was previewing on the design page, if they
	// moved the slider, becomes this sticker's own.
	if v, err := strconv.ParseFloat(r.FormValue("offset_mm"), 64); err == nil && sheets.ValidOffset(v) {
		item.CutOffsetMM = &v
	}
	err := s.sheetStore.AppendItem(r.Context(), sheetID, u.ID, item)
	switch {
	case errors.Is(err, sheets.ErrNotFound):
		s.NotFound(w, r)
		return
	case errors.Is(err, sheets.ErrInvalid):
		http.Error(w, "That sheet is full. Choose another sheet or start a new one.", http.StatusUnprocessableEntity)
		return
	case err != nil:
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/sheets/"+strconv.FormatInt(sheetID, 10), http.StatusSeeOther)
}

// SettingsPage is the person's settings.
type SettingsPage struct {
	// Offset is the saved default cut line offset for new sheets, "" for
	// the site's.
	Offset  string
	Offsets []float64
	Saved   bool
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	s.RenderSettings(w, r, http.StatusOK, u)
}

// RenderSettings shows the settings page, for an extension that adds to
// it (Extension.Page) and shows it again after a problem with its part.
func (s *Server) RenderSettings(w http.ResponseWriter, r *http.Request, status int, u *users.User) {
	data := SettingsPage{Offsets: cutline.OffsetSteps(), Saved: r.URL.Query().Get("saved") == "1"}
	if u.DefaultCutOffsetMM != nil {
		data.Offset = strconv.FormatFloat(*u.DefaultCutOffsetMM, 'f', 1, 64)
	}
	s.Render(w, r, status, "settings", "Settings", data)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/settings")
	if u == nil {
		return
	}
	var offset *float64
	if v, err := strconv.ParseFloat(r.FormValue("offset"), 64); err == nil && sheets.ValidOffset(v) {
		offset = &v
	}
	if err := s.users.SetSheetDefaults(r.Context(), u.ID, offset); err != nil {
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}
