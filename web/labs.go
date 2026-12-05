package web

import "net/http"

// registerLabRoutes adds experiments that aren't part of the product. They
// exist only in development, not on the website or in the desktop app.
func (s *Server) registerLabRoutes(mux *Router) {
	if s.cfg.IsProduction() || s.cfg.Desktop {
		return
	}
	mux.HandleFunc("GET /labs/cutter", s.cutterLab)
}

// cutterLab is a test page for talking to a Silhouette cutter straight
// from the browser over USB, without Silhouette Studio. All the work is in
// static/js/cutter.js; the server only serves the page.
func (s *Server) cutterLab(w http.ResponseWriter, r *http.Request) {
	s.Render(w, r, http.StatusOK, "cutter", "Cutter test", nil)
}
