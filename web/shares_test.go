package web

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcrleonard/stickerbed/shares"
	"github.com/marcrleonard/stickerbed/storage"
	"github.com/marcrleonard/stickerbed/users"
)

var sharedPNG = []byte("\x89PNG\r\n\x1a\nrest of a picture")

// newShareSite is the test site with the shares store, keeping its files
// in a temporary folder.
func newShareSite(t *testing.T) (*testSite, *shares.Store) {
	t.Helper()
	files, err := storage.NewDir(sharedTestFiles)
	if err != nil {
		t.Fatal(err)
	}
	var store *shares.Store
	site := newTestSite(t, func(d *Deps) {
		store = shares.NewStore(d.DB, files)
		d.Shares = store
	})
	return site, store
}

// shareUser signs in a user who is deleted, with their shared pictures,
// after the test.
func shareUser(t *testing.T, site *testSite, store *shares.Store, prefix string) (users.User, *http.Cookie) {
	u, c := site.signIn(t, prefix)
	t.Cleanup(func() { _ = store.DeleteUser(context.Background(), u.ID) })
	return u, c
}

// postPicture posts a multipart form with the picture in its "file" field,
// the way a share sheet or the shortcut does.
func postPicture(site *testSite, target string, data []byte, prepare func(*http.Request)) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if data != nil {
		fw, _ := mw.CreateFormFile("file", "IMG_0001.png")
		fw.Write(data)
	}
	mw.Close()
	r := httptest.NewRequest(http.MethodPost, target, &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if prepare != nil {
		prepare(r)
	}
	rec := httptest.NewRecorder()
	site.h.ServeHTTP(rec, r)
	return rec
}

func TestShareTarget(t *testing.T) {
	site, store := newShareSite(t)
	owner, c := shareUser(t, site, store, "share_")
	_, otherCookie := shareUser(t, site, store, "peek_")

	// Signed out, the picture can't be kept for anyone.
	rec := postPicture(site, "/share", sharedPNG, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/share/problem?reason=sign-in" {
		t.Errorf("signed out: %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// A picture dropped into the desktop app's window.
	rec = postPicture(site, "/share", sharedPNG, func(r *http.Request) { r.AddCookie(c) })
	next := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(next, "/upload?shared=") {
		t.Fatalf("share: %d %s", rec.Code, next)
	}
	id := strings.TrimPrefix(next, "/upload?shared=")

	page := site.do(http.MethodGet, next, "", c)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `data-shared-url="/share/`+id+`/file"`) ||
		!strings.Contains(page.Body.String(), `name="shared" value="`+id+`"`) {
		t.Errorf("upload page doesn't load the picture: %d", page.Code)
	}
	file := site.do(http.MethodGet, "/share/"+id+"/file", "", c)
	if file.Code != http.StatusOK || !bytes.Equal(file.Body.Bytes(), sharedPNG) ||
		file.Header().Get("Content-Type") != "image/png" || file.Header().Get("Content-Security-Policy") != MediaCSP {
		t.Errorf("file: %d %q", file.Code, file.Header())
	}

	// Nobody else can see it, and the page says when it's gone.
	if rec := site.do(http.MethodGet, "/share/"+id+"/file", "", otherCookie); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's picture: %d", rec.Code)
	}
	if rec := site.do(http.MethodGet, "/share/"+id+"/file", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("signed out picture: %d", rec.Code)
	}
	gone := site.do(http.MethodGet, next, "", otherCookie)
	if !strings.Contains(gone.Body.String(), "That shared picture is no longer here") || strings.Contains(gone.Body.String(), "data-shared-url") {
		t.Error("someone else's upload page offers the picture")
	}

	rec = postPicture(site, "/share", []byte("not a picture"), func(r *http.Request) { r.AddCookie(c) })
	if rec.Header().Get("Location") != "/share/problem?reason=file" {
		t.Errorf("bad file: %s", rec.Header().Get("Location"))
	}
	rec = postPicture(site, "/share", nil, func(r *http.Request) { r.AddCookie(c) })
	if rec.Header().Get("Location") != "/share/problem?reason=nothing" {
		t.Errorf("nothing shared: %s", rec.Header().Get("Location"))
	}
	if _, err := store.Get(context.Background(), owner.ID, id); err != nil {
		t.Errorf("picture not waiting: %v", err)
	}
}

// sharedTestFiles is where tests keep stored files: one folder for every
// test package, since packages run at once against the same database and
// one package's job runner can pick up another's jobs.
var sharedTestFiles = filepath.Join(os.TempDir(), "stickerbed-test-files")
