package web

import "net/http"

// BrowserScreenPath is where the screen of the browser is passed on.
const BrowserScreenPath = "/browser/screen/"

// browserPage shows the screen of the browser on this machine, through
// which the owner signs in to sites for Lacia.
func (s *Server) browserPage(w http.ResponseWriter, r *http.Request) {
	start := s.BrowserScreenStart
	if start == "" {
		start = BrowserScreenPath
	}
	s.render(w, http.StatusOK, "browser", "ブラウザー", start)
}
