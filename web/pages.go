package web

import "net/http"

func (s *Server) NotFound(w http.ResponseWriter, r *http.Request) {
	s.Render(w, r, http.StatusNotFound, "notfound", "Page not found", nil)
}
