package web

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/marcrleonard/stickerbed/designs"
	"github.com/marcrleonard/stickerbed/shares"
)

// Handing a picture to the app to make a sticker of: dropped or pasted
// into the desktop app (desktop.js), or shared from a phone through an
// extension. The picture waits in the shares store and the upload page
// loads it into the form.
func (s *Server) registerShareRoutes(mux *Router) {
	mux.HandleFunc("POST /share", s.shareTarget)
	mux.HandleFunc("GET /share/problem", s.ShareProblem)
	mux.HandleFunc("GET /share/{id}/file", s.sharedFile)
}

// Reasons a share didn't work, for /share/problem. The page shows a fixed
// message for each, so nothing from the request is echoed back.
const (
	ShareSignIn   = "sign-in"
	ShareBadFile  = "file"
	ShareTooLarge = "too-large"
	ShareTooMany  = "too-many"
	ShareNothing  = "nothing"
	ShareError    = "error"
)

// ShareProblemPath is the page explaining why a share didn't work.
func ShareProblemPath(reason string) string {
	return "/share/problem?reason=" + reason
}

// SharedPicture reads the shared file ("file") from a multipart request
// and saves it for the user. It returns the address of the upload page
// with it, or the reason it couldn't (Share…).
func (s *Server) SharedPicture(w http.ResponseWriter, r *http.Request, userID int64) (string, string) {
	r.Body = http.MaxBytesReader(w, r.Body, designs.MaxUploadSize+1<<20)
	file, hdr, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return "", ShareTooLarge
		}
		return "", ShareNothing
	}
	defer r.MultipartForm.RemoveAll()
	data, err := io.ReadAll(io.LimitReader(file, designs.MaxUploadSize+1))
	file.Close()
	if err != nil {
		return "", ShareNothing
	}
	p, err := s.shares.Save(r.Context(), userID, data, hdr.Filename)
	switch {
	case err == nil:
		return "/upload?shared=" + url.QueryEscape(p.ID), ""
	case errors.Is(err, shares.ErrNoPicture):
		return "", ShareNothing
	case errors.Is(err, shares.ErrTooMany):
		return "", ShareTooMany
	case errors.Is(err, designs.ErrTooLarge):
		return "", ShareTooLarge
	case errors.Is(err, designs.ErrUnsupportedType):
		return "", ShareBadFile
	}
	slog.Error("save shared picture", "user", userID, "err", err)
	return "", ShareError
}

// shareTarget receives a picture dropped or pasted into the desktop app (or
// shared to an installed web app) and opens the upload page with it. All
// it can do is keep a picture for the signed-in person for a day; nothing
// is uploaded until they press the button.
func (s *Server) shareTarget(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		http.Redirect(w, r, ShareProblemPath(ShareSignIn), http.StatusSeeOther)
		return
	}
	next, reason := s.SharedPicture(w, r, u.ID)
	if reason != "" {
		next = ShareProblemPath(reason)
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// ShareProblemPage is the page explaining why a share didn't work.
type ShareProblemPage struct {
	Message string
	SignIn  bool // the fix is to sign in
}

// ShareProblem explains why a share didn't work.
func (s *Server) ShareProblem(w http.ResponseWriter, r *http.Request) {
	s.RenderShareProblem(w, r, shareProblemMessage(r.URL.Query().Get("reason")))
}

// RenderShareProblem shows the share problem page with a message.
func (s *Server) RenderShareProblem(w http.ResponseWriter, r *http.Request, p ShareProblemPage) {
	s.Render(w, r, http.StatusOK, "shareproblem", "The picture wasn't shared", p)
}

func shareProblemMessage(reason string) ShareProblemPage {
	var p ShareProblemPage
	switch reason {
	case ShareSignIn:
		p.Message, p.SignIn = "Sign in first, then share the picture again.", true
	case ShareBadFile:
		p.Message = Sentence(designs.ErrUnsupportedType.Error())
	case ShareTooLarge:
		p.Message = Sentence(designs.ErrTooLarge.Error())
	case ShareTooMany:
		p.Message = Sentence(shares.ErrTooMany.Error())
	case ShareNothing:
		p.Message = Sentence(shares.ErrNoPicture.Error())
	default:
		p.Message = "Something went wrong on our side. Try sharing again in a moment."
	}
	return p
}

// sharedFile serves a waiting shared picture to its owner, for the upload
// form to load. Like any upload, it's sandboxed by MediaCSP.
func (s *Server) sharedFile(w http.ResponseWriter, r *http.Request) {
	u := CurrentUser(r)
	if u == nil {
		http.NotFound(w, r)
		return
	}
	p, body, err := s.shares.Open(r.Context(), u.ID, r.PathValue("id"))
	if errors.Is(err, shares.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", p.ContentType)
	h.Set("Content-Security-Policy", MediaCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	if _, err := io.Copy(w, body); err != nil {
		slog.Warn("send shared picture", "id", p.ID, "err", err)
	}
}
