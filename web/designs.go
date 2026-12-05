package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/shares"
	"github.com/marcrleonard/stickerbed/sheets"
	"github.com/marcrleonard/stickerbed/users"
)

const pageSize = 24

func (s *Server) registerDesignRoutes(mux *Router) {
	mux.HandleFunc("GET /designs", s.library)
	mux.HandleFunc("GET /designs/{id}", s.designPage)
	mux.HandleFunc("GET /designs/{id}/status", s.designStatus)
	mux.HandleFunc("POST /designs/{id}/delete", s.deleteDesign)
	mux.HandleFunc("GET /designs/{id}/edit", s.editDesignPage)
	mux.HandleFunc("POST /designs/{id}/edit", s.editDesign)
	mux.HandleFunc("POST /designs/{id}/cut-offset", s.setCutOffset)
	mux.HandleFunc("POST /designs/{id}/cut-shape", s.setCutShape)
	mux.HandleFunc("POST /designs/{id}/download", s.download)
	mux.HandleFunc("GET /upload", s.showUploadPage)
	mux.HandleFunc("POST /upload", s.uploadSubmit)
	mux.HandleFunc("POST /upload/preview", s.uploadPreview)
	mux.HandleFunc("GET /media/designs/{id}/thumb", s.thumbnail)
	// The old address, from before thumbnails could be JPEGs, for pages
	// still cached somewhere.
	mux.HandleFunc("GET /media/designs/{id}/thumb.png", s.thumbnail)
	mux.HandleFunc("GET /media/designs/{id}/pending", s.pendingPicture)
	mux.HandleFunc("GET /media/designs/{id}/cutlines.json", s.cutLines)
}

func ViewerID(r *http.Request) int64 {
	if u := CurrentUser(r); u != nil {
		return u.ID
	}
	return 0
}

// requireUser sends signed-out visitors to sign in and back again.
func RequireUser(w http.ResponseWriter, r *http.Request) *users.User {
	return RequireUserThen(w, r, r.URL.RequestURI())
}

// requireUserThen is requireUser for form posts, which can't be returned
// to after sign-in: it sends the visitor back to the page next instead.
func RequireUserThen(w http.ResponseWriter, r *http.Request, next string) *users.User {
	u := CurrentUser(r)
	if u == nil {
		http.Redirect(w, r, "/signin?next="+url.QueryEscape(next), http.StatusSeeOther)
	}
	return u
}

// LoadVisibleDesign returns the design in the URL if the viewer may see it.
// Designs they may not see are reported as not found, so private designs
// don't reveal that they exist.
func (s *Server) LoadVisibleDesign(w http.ResponseWriter, r *http.Request) (designs.Design, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.NotFound(w, r)
		return designs.Design{}, false
	}
	d, err := s.designStore.Get(r.Context(), id)
	if errors.Is(err, designs.ErrNotFound) || (err == nil && !d.VisibleTo(ViewerID(r))) {
		s.NotFound(w, r)
		return designs.Design{}, false
	}
	if err != nil {
		s.ServerError(w, r, err)
		return designs.Design{}, false
	}
	return d, true
}

// libraryPage is the person's own stickers, newest first, with a search
// and the category chips.
type libraryPage struct {
	Heading    string
	Link       libraryLink // this page
	Categories []designs.Category
	Designs    []designs.Design
	PrevURL    string
	NextURL    string
}

func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	link := libraryLink{Query: strings.TrimSpace(q.Get("q")), Category: q.Get("category"), Page: max(page, 1)}
	u := RequireUserThen(w, r, link.URL())
	if u == nil {
		return
	}
	cats, err := s.designStore.Categories(r.Context())
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	data := libraryPage{Heading: "Stickers", Link: link, Categories: cats}
	for _, c := range cats {
		if c.Slug == link.Category {
			data.Heading = c.Name
		}
	}
	if link.Query != "" {
		data.Heading = "Stickers matching “" + link.Query + "”"
	}
	list, err := s.designStore.List(r.Context(), designs.ListOptions{
		OwnerID:         u.ID,
		IncludeUnlisted: true,
		Query:           link.Query,
		Category:        link.Category,
		Sort:            designs.SortNewest,
		Limit:           pageSize + 1, // one extra tells us there is a next page
		Offset:          (link.Page - 1) * pageSize,
	})
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if len(list) > pageSize {
		list = list[:pageSize]
		data.NextURL = link.withPage(link.Page + 1)
	}
	if link.Page > 1 {
		data.PrevURL = link.withPage(link.Page - 1)
	}
	data.Designs = list
	s.Render(w, r, http.StatusOK, "browse", data.Heading, data)
}

// libraryLink is a page of the library: a search, a category and a page.
// Its URL leaves out the defaults to keep links short.
type libraryLink struct {
	Query, Category string
	Page            int
}

func (l libraryLink) URL() string {
	v := url.Values{}
	if l.Query != "" {
		v.Set("q", l.Query)
	}
	if l.Category != "" {
		v.Set("category", l.Category)
	}
	if l.Page > 1 {
		v.Set("page", strconv.Itoa(l.Page))
	}
	if len(v) == 0 {
		return "/designs"
	}
	return "/designs?" + v.Encode()
}

func (l libraryLink) withPage(page int) string { l.Page = page; return l.URL() }

// CurrentCategory and WithCategory are for the category chips; "" is all
// categories.
func (l libraryLink) CurrentCategory() string { return l.Category }

func (l libraryLink) WithCategory(slug string) string { l.Category, l.Page = slug, 1; return l.URL() }

// DesignPage is a design's own page.
type DesignPage struct {
	Design  designs.Design
	IsOwner bool
	// Sheets are the viewer's, for "Add to sheet".
	Sheets []sheets.Sheet
}

func (s *Server) designPage(w http.ResponseWriter, r *http.Request) {
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	data := DesignPage{Design: d, IsOwner: ViewerID(r) == d.OwnerID}
	if u := CurrentUser(r); u != nil {
		var err error
		if data.Sheets, err = s.sheetStore.ListByOwner(r.Context(), u.ID, true); err != nil {
			s.ServerError(w, r, err)
			return
		}
	}
	var meta PageMeta
	if d.ThumbnailKey != "" {
		meta.Preload = ThumbURL(d)
	}
	s.RenderPage(w, r, http.StatusOK, "design", d.Title, meta, data)
}

// designStatus lets the design page wait for processing to finish.
func (s *Server) designStatus(w http.ResponseWriter, r *http.Request) {
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	out := map[string]any{"status": d.Status}
	switch d.Status {
	case designs.StatusReady:
		// What the sheet builder needs to add a just-uploaded design.
		out["design"] = NewDesignJSON(d)
	case designs.StatusFailed:
		out["message"] = d.StatusMessage
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteDesign(w http.ResponseWriter, r *http.Request) {
	u := RequireUserThen(w, r, "/designs/"+r.PathValue("id"))
	if u == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.NotFound(w, r)
		return
	}
	err = s.designs.Delete(r.Context(), id, u.ID)
	if errors.Is(err, designs.ErrNotFound) {
		s.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/designs", http.StatusSeeOther)
}

// setCutOffset saves the owner's cut line offset for a design. The design
// page calls it as the slider moves; it answers in JSON.
func (s *Server) setCutOffset(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to change this sticker.")
		return
	}
	id, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	offset, err2 := strconv.ParseFloat(r.FormValue("offset_mm"), 64)
	if err1 != nil || err2 != nil {
		JSONError(w, http.StatusBadRequest, Sentence(designs.ErrBadOffset.Error()))
		return
	}
	err := s.designStore.SetCutOffset(r.Context(), id, u.ID, offset)
	switch {
	case errors.Is(err, designs.ErrBadOffset):
		JSONError(w, http.StatusBadRequest, Sentence(err.Error()))
	case errors.Is(err, designs.ErrNotFound):
		JSONError(w, http.StatusNotFound, "This sticker wasn't found.")
	case err != nil:
		s.ServerError(w, r, err)
	default:
		WriteJSON(w, http.StatusOK, map[string]float64{"offset_mm": offset})
	}
}

// setCutShape saves the owner's cut shape for a design: a preset, or
// "follow" for the cut line that follows the artwork. It answers in JSON.
func (s *Server) setCutShape(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to change this sticker.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		JSONError(w, http.StatusNotFound, "This sticker wasn't found.")
		return
	}
	shape := r.FormValue("shape")
	if shape == "follow" {
		shape = ""
	}
	err = s.designStore.SetCutPreset(r.Context(), id, u.ID, shape)
	switch {
	case errors.Is(err, designs.ErrBadPreset):
		JSONError(w, http.StatusBadRequest, Sentence(err.Error()))
	case errors.Is(err, designs.ErrNotFound):
		JSONError(w, http.StatusNotFound, "This sticker wasn't found.")
	case err != nil:
		s.ServerError(w, r, err)
	default:
		WriteJSON(w, http.StatusOK, map[string]string{"shape": shape})
	}
}

// editPage is the form for changing a design's details. Form holds the
// same fields as the upload form, so the two share a template.
type editPage struct {
	Design designs.Design
	Form   UploadForm
}

// ownDesign loads the design in the URL if the signed-in user owns it;
// otherwise it answers (sign-in, or not found) and returns false.
func (s *Server) ownDesign(w http.ResponseWriter, r *http.Request) (*users.User, designs.Design, bool) {
	u := RequireUserThen(w, r, "/designs/"+r.PathValue("id"))
	if u == nil {
		return nil, designs.Design{}, false
	}
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return nil, designs.Design{}, false
	}
	if d.OwnerID != u.ID {
		s.NotFound(w, r)
		return nil, designs.Design{}, false
	}
	return u, d, true
}

func (s *Server) editDesignPage(w http.ResponseWriter, r *http.Request) {
	_, d, ok := s.ownDesign(w, r)
	if !ok {
		return
	}
	form := UploadForm{Title: d.Title, Desc: d.Description, Visibility: d.Visibility, Tags: strings.Join(d.Tags, ", "), Selected: map[string]bool{}}
	for _, c := range d.Categories {
		form.Selected[c.Slug] = true
	}
	s.renderEdit(w, r, http.StatusOK, d, form)
}

func (s *Server) renderEdit(w http.ResponseWriter, r *http.Request, status int, d designs.Design, form UploadForm) {
	form, err := s.uploadForm(r.Context(), form)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Render(w, r, status, "editdesign", "Edit "+d.Title, editPage{Design: d, Form: form})
}

// editDesign saves changes to a design's details.
func (s *Server) editDesign(w http.ResponseWriter, r *http.Request) {
	u, d, ok := s.ownDesign(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form could not be read. Try again.", http.StatusBadRequest)
		return
	}
	form := UploadForm{
		Title: r.FormValue("title"), Desc: r.FormValue("description"), Visibility: r.FormValue("visibility"),
		Tags: r.FormValue("tags"), Selected: map[string]bool{},
	}
	for _, c := range r.Form["categories"] {
		form.Selected[c] = true
	}
	cats, err := s.designStore.Categories(r.Context())
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	known := map[string]bool{}
	for _, c := range cats {
		known[c.Slug] = true
	}
	details, errs := designs.ParseDetails(form.Title, form.Desc, form.Visibility, r.Form["categories"], form.Tags,
		func(slug string) bool { return known[slug] })
	if errs != nil {
		form.Errors = errs
		s.renderEdit(w, r, http.StatusUnprocessableEntity, d, form)
		return
	}
	err = s.designStore.UpdateDetails(r.Context(), d.ID, u.ID, details)
	if errors.Is(err, designs.ErrNotFound) {
		s.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	http.Redirect(w, r, "/designs/"+strconv.FormatInt(d.ID, 10), http.StatusSeeOther)
}

type UploadForm struct {
	Categories []designs.Category
	Title      string
	Desc       string
	Visibility string
	Selected   map[string]bool
	Tags       string
	// RemoveBackground keeps the option checked when the form is shown again.
	RemoveBackground bool
	Crop             bool
	Errors           designs.FieldErrors
	MaxRasterMB      int
	MaxSVGMB         int
	// Shared is a picture shared from a phone, which the form loads in
	// place of a chosen file (shares.go). SharedGone means the page was
	// opened for one that has expired or was already uploaded.
	Shared     *shares.Picture
	SharedGone bool
}

func (s *Server) showUploadPage(w http.ResponseWriter, r *http.Request) {
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	data := UploadForm{Visibility: designs.VisibilityPublic, Crop: true}
	if id := r.URL.Query().Get("shared"); id != "" {
		var err error
		if data.Shared, err = s.sharedForUpload(r, u.ID, id); err != nil {
			s.ServerError(w, r, err)
			return
		}
		data.SharedGone = data.Shared == nil
	}
	s.renderUpload(w, r, http.StatusOK, data)
}

// sharedForUpload returns the person's waiting shared picture, or nil if
// it's gone.
func (s *Server) sharedForUpload(r *http.Request, userID int64, id string) (*shares.Picture, error) {
	p, err := s.shares.Get(r.Context(), userID, id)
	if errors.Is(err, shares.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// uploadForm fills in the parts of the upload form that come from the
// server: categories and size limits.
func (s *Server) uploadForm(ctx context.Context, data UploadForm) (UploadForm, error) {
	cats, err := s.designStore.Categories(ctx)
	if err != nil {
		return data, err
	}
	data.Categories = cats
	data.MaxRasterMB = designs.MaxRasterBytes >> 20
	data.MaxSVGMB = designs.MaxSVGBytes >> 20
	if data.Selected == nil {
		data.Selected = map[string]bool{}
	}
	return data, nil
}

// renderUpload shows the upload form again with its errors, or, for the
// sheet builder's upload dialog, returns the errors as JSON.
func (s *Server) renderUpload(w http.ResponseWriter, r *http.Request, status int, data UploadForm) {
	if WantsJSON(r) {
		WriteJSON(w, status, map[string]any{"errors": data.Errors})
		return
	}
	data, err := s.uploadForm(r.Context(), data)
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Render(w, r, status, "upload", "Upload a sticker", data)
}

func (s *Server) uploadSubmit(w http.ResponseWriter, r *http.Request) {
	if WantsJSON(r) && CurrentUser(r) == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to upload stickers.")
		return
	}
	u := RequireUser(w, r)
	if u == nil {
		return
	}
	// Room for the largest file plus the form fields.
	r.Body = http.MaxBytesReader(w, r.Body, designs.MaxUploadSize+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.renderUpload(w, r, http.StatusRequestEntityTooLarge, UploadForm{
				Visibility: designs.VisibilityPublic,
				Errors:     designs.FieldErrors{"file": Sentence(designs.ErrTooLarge.Error())},
			})
			return
		}
		http.Error(w, "The upload could not be read. Try again.", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()

	form := UploadForm{
		Title:      r.FormValue("title"),
		Desc:       r.FormValue("description"),
		Visibility: r.FormValue("visibility"),
		Tags:       r.FormValue("tags"),
		Selected:   map[string]bool{},

		RemoveBackground: r.FormValue("remove_background") != "",
		Crop:             r.FormValue("crop") != "",
	}
	for _, c := range r.Form["categories"] {
		form.Selected[c] = true
	}
	// Shown again after a problem, the form reloads the shared picture.
	sharedID := r.FormValue("shared")
	if sharedID != "" {
		var err error
		if form.Shared, err = s.sharedForUpload(r, u.ID, sharedID); err != nil {
			s.ServerError(w, r, err)
			return
		}
	}

	cats, err := s.designStore.Categories(r.Context())
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	known := map[string]bool{}
	for _, c := range cats {
		known[c.Slug] = true
	}
	details, errs := designs.ParseDetails(form.Title, form.Desc, form.Visibility, r.Form["categories"], form.Tags,
		func(slug string) bool { return known[slug] })
	if errs == nil {
		errs = designs.FieldErrors{}
	}
	details.RemoveBackground = form.RemoveBackground
	details.Crop = form.Crop

	var data []byte
	file, _, err := r.FormFile("file")
	if err != nil {
		errs["file"] = "Choose a PNG, JPEG, HEIC or SVG file."
	} else {
		data, err = io.ReadAll(io.LimitReader(file, designs.MaxUploadSize+1))
		file.Close()
		if err != nil {
			s.ServerError(w, r, err)
			return
		}
	}
	if details.RemoveBackground {
		if details.Mask, err = formMask(r); err != nil {
			errs["file"] = Sentence(designs.ErrBadMask.Error())
		}
	}
	if len(errs) > 0 {
		form.Errors = errs
		s.renderUpload(w, r, http.StatusUnprocessableEntity, form)
		return
	}

	id, err := s.designs.Create(r.Context(), u.ID, data, details)
	var fileErr designs.FileError
	if errors.As(err, &fileErr) {
		form.Errors = designs.FieldErrors{"file": Sentence(fileErr.Error())}
		s.renderUpload(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if sharedID != "" {
		if err := s.shares.Delete(r.Context(), u.ID, sharedID); err != nil {
			slog.Warn("delete uploaded shared picture", "err", err)
		}
	}
	designURL := "/designs/" + strconv.FormatInt(id, 10)
	if WantsJSON(r) {
		WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "status_url": designURL + "/status"})
		return
	}
	http.Redirect(w, r, designURL, http.StatusSeeOther)
}

// maxMaskBytes is the most an edited mask may weigh. A 1600 px mask is a
// few hundred kilobytes.
const maxMaskBytes = 4 << 20

// formMask reads the upload form's edited background-removal mask, if it
// sent one (nil if not).
func formMask(r *http.Request) ([]byte, error) {
	file, hdr, err := r.FormFile("mask")
	if errors.Is(err, http.ErrMissingFile) || (err == nil && hdr.Size == 0) {
		if file != nil {
			file.Close()
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if hdr.Size > maxMaskBytes {
		return nil, designs.ErrBadMask
	}
	return io.ReadAll(io.LimitReader(file, maxMaskBytes))
}

// uploadPreview returns a small copy of the posted picture for the upload
// form to show before anything is saved: the mask of its subject if
// remove_background is set (the form makes and edits the cut-out from
// it), otherwise the picture as it is (for HEIC photos, which most
// browsers can't display). Errors are JSON.
func (s *Server) uploadPreview(w http.ResponseWriter, r *http.Request) {
	if CurrentUser(r) == nil {
		JSONError(w, http.StatusUnauthorized, "Sign in to upload stickers.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, designs.MaxUploadSize+1<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			JSONError(w, http.StatusRequestEntityTooLarge, Sentence(designs.ErrTooLarge.Error()))
			return
		}
		JSONError(w, http.StatusBadRequest, "Choose a PNG, JPEG or HEIC file.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	data, err := io.ReadAll(io.LimitReader(file, designs.MaxUploadSize+1))
	file.Close()
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	var img []byte
	kind := "image/png"
	if r.FormValue("remove_background") != "" {
		img, err = s.designs.PreviewMask(r.Context(), data)
	} else {
		img, kind, err = s.designs.PreviewPhoto(r.Context(), data)
	}
	var fileErr designs.FileError
	if errors.As(err, &fileErr) {
		JSONError(w, http.StatusUnprocessableEntity, Sentence(fileErr.Error()))
		return
	}
	if err != nil {
		slog.Error("upload preview", "err", err)
		JSONError(w, http.StatusInternalServerError, "Something went wrong while preparing the preview. Try again.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cache-Control", "private, no-store")
	_, _ = w.Write(img)
}

// Sentence capitalizes an error message and ends it with a full stop.
func Sentence(msg string) string {
	if msg == "" {
		return msg
	}
	rs := []rune(msg)
	rs[0] = unicode.ToUpper(rs[0])
	out := string(rs)
	if !strings.HasSuffix(out, ".") {
		out += "."
	}
	return out
}

// MediaCSP applies to every uploaded file we serve: nothing in it may run
// or load anything.
const MediaCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// pendingPicture serves a processing design's original to its owner, to
// show (blurred) on its page until the thumbnail is ready. An SVG is safe
// here: it's sanitized, shown through <img>, and sandboxed by MediaCSP.
func (s *Server) pendingPicture(w http.ResponseWriter, r *http.Request) {
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	body, kind, err := s.designs.OpenPending(r.Context(), d)
	if errors.Is(err, designs.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	if _, err := io.Copy(w, body); err != nil {
		slog.Warn("send pending picture", "design", d.ID, "err", err)
	}
}

func (s *Server) thumbnail(w http.ResponseWriter, r *http.Request) {
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	body, err := s.designs.OpenThumbnail(r.Context(), d)
	if errors.Is(err, designs.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", designs.ThumbnailType(d.ThumbnailKey))
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if d.Listed() {
		h.Set("Cache-Control", "public, max-age=3600")
	} else {
		h.Set("Cache-Control", "private, no-store")
	}
	if _, err := io.Copy(w, body); err != nil {
		slog.Warn("send thumbnail", "design", d.ID, "err", err)
	}
}

// cutLines serves a design's cut lines at every offset, for the preview.
func (s *Server) cutLines(w http.ResponseWriter, r *http.Request) {
	d, ok := s.LoadVisibleDesign(w, r)
	if !ok {
		return
	}
	body, err := s.designs.OpenCutLines(r.Context(), d)
	if errors.Is(err, designs.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if d.Listed() {
		h.Set("Cache-Control", "public, max-age=3600")
	} else {
		h.Set("Cache-Control", "private, no-store")
	}
	if _, err := io.Copy(w, body); err != nil {
		slog.Warn("send cut lines", "design", d.ID, "err", err)
	}
}
