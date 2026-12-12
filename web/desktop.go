package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/marcrleonard/stickerbed/auth"
	"github.com/marcrleonard/stickerbed/cutterusb"
	"github.com/marcrleonard/stickerbed/processing"
	"github.com/marcrleonard/stickerbed/update"
)

// DesktopDeps are what only the desktop app gives the server.
type DesktopDeps struct {
	// LocalUserID is the app's one account, which every browser is signed
	// in as.
	LocalUserID int64
	// Quit stops the app.
	Quit func()
	// Cutter talks to a Silhouette over USB for pages that have no WebUSB
	// (the app's window). Nil when this build has no USB.
	Cutter *cutterusb.Bridge
	// SaveFile shows the app window's Save dialog for a download and
	// writes the file. Nil outside the app window: browsers download
	// files themselves.
	SaveFile func(name string, data []byte) error
	// OpenFile opens a file with its default app (a print PDF in Preview).
	OpenFile func(path string) error
	// PrintDir is where print PDFs are written.
	PrintDir string
	// Updates says when a newer release is out. Nil turns the check off.
	Updates *update.Checker
	// InstallUpdate installs the newer release and restarts the app (the
	// Mac app's window only; nil elsewhere, where the page offers the
	// download instead).
	InstallUpdate func(ctx context.Context) error
}

// desktopSection is the sidebar entry a page belongs to.
func desktopSection(path string) string {
	switch {
	case path == "/test-sheet" || strings.HasPrefix(path, "/cut/"):
		return "test"
	case strings.HasPrefix(path, "/sheets"):
		return "sheets"
	case strings.HasPrefix(path, "/settings"):
		return "settings"
	case strings.HasPrefix(path, "/designs") || strings.HasPrefix(path, "/upload"):
		return "stickers"
	}
	return ""
}

// windowCookie marks requests from the app's own window (Safari's engine,
// which can't download files or reach USB itself). The window opens on
// /desktop/window, which sets it.
const windowCookie = "sb_window"

// inWindow reports whether a request comes from the app's window.
func (s *Server) inWindow(r *http.Request) bool {
	if !s.cfg.Desktop {
		return false
	}
	c, err := r.Cookie(windowCookie)
	return err == nil && c.Value == "1"
}

// The desktop app (config.Desktop) serves one person on their own
// computer. There is no sign-in: every browser that reaches the app is
// signed in as its one account. That is safe only because the app listens
// on the loopback address, and because desktopGate refuses any Host but
// the app's own, so a web page can't reach it through DNS rebinding.

// desktopGate checks the Host header and signs a new browser in as the
// app's account.
func (s *Server) desktopGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host, s.desktopPort) {
			http.Error(w, "This address isn't Stickerbed's.", http.StatusMisdirectedRequest)
			return
		}
		if _, ok := auth.UserID(r.Context()); !ok && r.URL.Path != "/healthz" && r.URL.Path != "/quit" {
			if err := s.sessions.Start(r.Context(), w, r, s.desktop.LocalUserID); err != nil {
				s.ServerError(w, r, err)
				return
			}
			// Come back with the new cookie, so the request runs signed in.
			http.Redirect(w, r, r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost reports whether host is 127.0.0.1, localhost or [::1] on
// the app's port.
func loopbackHost(host, port string) bool {
	h, p, err := net.SplitHostPort(host)
	if err != nil || p != port {
		return false
	}
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// quit stops the desktop app. The page says so first, since the tab stays
// open after the server is gone.
func (s *Server) quit(w http.ResponseWriter, r *http.Request) {
	s.Render(w, r, http.StatusOK, "quit", "Stickerbed has quit", nil)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		time.Sleep(200 * time.Millisecond) // let the page reach the browser
		s.desktop.Quit()
	}()
}

func (s *Server) registerDesktopRoutes(mux *Router) {
	if !s.cfg.Desktop {
		return
	}
	mux.HandleFunc("POST /quit", s.quit)
	mux.HandleFunc("GET /desktop/window", s.openWindow)
	mux.HandleFunc("POST /desktop/print", s.printPDF)
	if s.desktop.Updates.Enabled() {
		mux.HandleFunc("GET /desktop/update", s.updateCheck)
		mux.HandleFunc("POST /desktop/update/open", s.updateOpen)
		if s.desktop.InstallUpdate != nil {
			mux.HandleFunc("POST /desktop/update/install", s.updateInstall)
		}
	}
	if s.desktop.Cutter != nil {
		mux.HandleFunc("POST /desktop/cutter/open", s.cutterOpen)
		mux.HandleFunc("POST /desktop/cutter/write", s.cutterWrite)
		mux.HandleFunc("POST /desktop/cutter/read", s.cutterRead)
		mux.HandleFunc("POST /desktop/cutter/close", s.cutterClose)
	}
}

// openWindow is where the app's window starts: it marks the window's
// requests and goes on to the home page.
func (s *Server) openWindow(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: windowCookie, Value: "1", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: 10 * 365 * 24 * 3600,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---- The cutter, over the app's USB ----
//
// silhouette.js builds every command and sends the bytes here when the
// page has no WebUSB. Each call is one USB transfer.

func (s *Server) cutterOpen(w http.ResponseWriter, r *http.Request) {
	info, err := s.desktop.Cutter.Open()
	if err != nil {
		cutterError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, info)
}

func (s *Server) cutterWrite(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		JSONError(w, http.StatusRequestEntityTooLarge, "too much to send at once")
		return
	}
	if err := s.desktop.Cutter.Write(r.Context(), body); err != nil {
		cutterError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]int{"written": len(body)})
}

// cutterRead waits up to ?timeout= milliseconds (at most two minutes) for
// up to ?max= bytes. No answer in time is 204, not an error: the cutter
// answers only some commands.
func (s *Server) cutterRead(w http.ResponseWriter, r *http.Request) {
	max, _ := strconv.Atoi(r.URL.Query().Get("max"))
	if max < 1 || max > cutterusb.MaxRead {
		max = 64
	}
	ms, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
	timeout := min(max0(ms), 120_000)
	// Looking for marks can take a minute, longer than the server's usual
	// write limit.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Duration(timeout)*time.Millisecond + 10*time.Second))
	data, err := s.desktop.Cutter.Read(r.Context(), max, time.Duration(timeout)*time.Millisecond)
	if errors.Is(err, cutterusb.ErrTimeout) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		cutterError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

func (s *Server) cutterClose(w http.ResponseWriter, r *http.Request) {
	if err := s.desktop.Cutter.Close(); err != nil {
		slog.Warn("close the cutter", "err", err)
	}
	WriteJSON(w, http.StatusOK, map[string]bool{"closed": true})
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// cutterError answers with the error and, for an unplugged cutter, a flag
// the page uses to show it as gone.
func cutterError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	body := map[string]any{"error": err.Error()}
	switch {
	case errors.Is(err, cutterusb.ErrNoCutter):
		status = http.StatusNotFound
		body["error"] = "No Silhouette cutter was found. Plug it in with its USB cable, switch it on, and try again."
	case errors.Is(err, cutterusb.ErrDisconnected), errors.Is(err, cutterusb.ErrNotOpen):
		status = http.StatusGone
		body["disconnected"] = true
	}
	WriteJSON(w, status, body)
}

// ---- Printing ----

// maxPrintBytes bounds a print page: an SVG with the page's sheet pictures
// inlined, a few of them at 300 DPI.
const maxPrintBytes = 200 << 20

// printPDF turns the page the person is about to print (an SVG in
// millimeters, sized to the paper) into a PDF and opens it, so it prints
// from Preview at exactly its size. The app's window can't print a page
// with the paper size and margins the registration marks need.
func (s *Server) printPDF(w http.ResponseWriter, r *http.Request) {
	svg, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPrintBytes))
	if err != nil {
		JSONError(w, http.StatusRequestEntityTooLarge, "the page is too big to print")
		return
	}
	if !bytes.Contains(svg[:min(len(svg), 512)], []byte("<svg")) {
		JSONError(w, http.StatusBadRequest, "that isn't a page to print")
		return
	}
	pdf, err := processing.SVGToPDF(r.Context(), svg)
	if err != nil {
		slog.Error("print PDF", "err", err)
		JSONError(w, http.StatusInternalServerError, "the page couldn't be turned into a PDF")
		return
	}
	if err := os.MkdirAll(s.desktop.PrintDir, 0o700); err != nil {
		s.ServerError(w, r, err)
		return
	}
	name := sanitizeFilename(r.URL.Query().Get("name"), "Stickerbed print")
	path := filepath.Join(s.desktop.PrintDir, name+" "+time.Now().Format("2006-01-02 15.04.05")+".pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		s.ServerError(w, r, err)
		return
	}
	removeOldPrints(s.desktop.PrintDir, 20)
	if s.desktop.OpenFile != nil {
		if err := s.desktop.OpenFile(path); err != nil {
			slog.Error("open print PDF", "err", err)
		}
	}
	WriteJSON(w, http.StatusOK, map[string]string{"path": path})
}

// sanitizeFilename keeps letters, digits, spaces and a little punctuation.
func sanitizeFilename(s, fallback string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == ' ', r == '-', r == '_', r == '(', r == ')':
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return fallback
	}
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// removeOldPrints keeps the newest keep print PDFs.
func removeOldPrints(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type pdf struct {
		name string
		mod  time.Time
	}
	var pdfs []pdf
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && !e.IsDir() && strings.HasSuffix(e.Name(), ".pdf") {
			pdfs = append(pdfs, pdf{e.Name(), fi.ModTime()})
		}
	}
	sort.Slice(pdfs, func(i, j int) bool { return pdfs[i].mod.After(pdfs[j].mod) })
	for _, p := range pdfs[min(keep, len(pdfs)):] {
		_ = os.Remove(filepath.Join(dir, p.name))
	}
}

// ---- Downloads in the app's window ----

// saveDownloads hands a download in the app's window to the Save dialog.
// Safari's engine in the window doesn't save files a page downloads, so
// when a page navigation is answered with an attachment, the file goes to
// SaveFile instead, and once the dialog closes (saved or canceled) the
// window goes back to the page it was on. Answering "204 No Content" to
// keep the page, as browsers do, leaves the window's web view blank.
// Requests a page's script makes (fetch) are left alone: they read the
// file themselves.
func (s *Server) saveDownloads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.desktop.SaveFile == nil || !s.inWindow(r) || !isNavigation(r) {
			next.ServeHTTP(w, r)
			return
		}
		cw := &captureWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		if !cw.capturing {
			return
		}
		name := "download"
		if _, params, err := mime.ParseMediaType(cw.Header().Get("Content-Disposition")); err == nil && params["filename"] != "" {
			name = filepath.Base(params["filename"])
		}
		if err := s.desktop.SaveFile(name, cw.buf.Bytes()); err != nil {
			slog.Error("save a download", "file", name, "err", err)
			http.Error(w, fmt.Sprintf("%s couldn't be saved: %v", name, err), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, backTo(r), http.StatusSeeOther)
	})
}

// backTo is the page a request came from, on this site, for going back to
// it; "/" when there's none.
func backTo(r *http.Request) string {
	ref, err := url.Parse(r.Header.Get("Referer"))
	if err != nil || ref.Host != r.Host || !strings.HasPrefix(ref.Path, "/") {
		return "/"
	}
	return ref.RequestURI()
}

// isNavigation reports whether the browser is loading a page (following a
// link or sending a form), not running a page's fetch.
func isNavigation(r *http.Request) bool {
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// captureWriter passes a response through unless it is an attachment, in
// which case it keeps the body for the Save dialog.
type captureWriter struct {
	http.ResponseWriter
	decided   bool
	capturing bool
	buf       bytes.Buffer
}

func (c *captureWriter) WriteHeader(code int) {
	if c.decided {
		return
	}
	c.decided = true
	cd := c.Header().Get("Content-Disposition")
	if code == http.StatusOK && strings.HasPrefix(strings.ToLower(strings.TrimSpace(cd)), "attachment") {
		c.capturing = true
		return
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if !c.decided {
		c.WriteHeader(http.StatusOK)
	}
	if c.capturing {
		return c.buf.Write(p)
	}
	return c.ResponseWriter.Write(p)
}

func (c *captureWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok && !c.capturing {
		f.Flush()
	}
}

func (c *captureWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// portOf returns the port in a base URL such as http://127.0.0.1:47827,
// or "" when it has none.
func portOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Port()
}

// updateCheck answers the sidebar's question: is a newer release out? It
// answers with the release as JSON, or 204 when there's none or GitHub
// couldn't be asked (the sidebar then shows nothing).
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	rel, err := s.desktop.Updates.Newer(r.Context(), false)
	if err != nil {
		slog.Warn("check for updates", "err", err)
	}
	if rel == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		*update.Release
		Install bool `json:"install"`
	}{rel, s.desktop.InstallUpdate != nil})
}

// updateInstall installs the newer release; the app then restarts, so a
// 202 is the last thing this copy says. Failures come back as text for
// the page to show.
func (s *Server) updateInstall(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := s.desktop.InstallUpdate(ctx); err != nil {
		slog.Error("install the update", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// updateOpen opens the newer release's page in the default browser. The
// address comes from the checker, never from the page.
func (s *Server) updateOpen(w http.ResponseWriter, r *http.Request) {
	page := update.ReleasesURL
	if rel, _ := s.desktop.Updates.Newer(r.Context(), false); rel != nil {
		page = rel.URL
	}
	if s.desktop.OpenFile == nil {
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	if err := s.desktop.OpenFile(page); err != nil {
		s.ServerError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
