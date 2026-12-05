package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthzFailsWhileWorkIsStuck(t *testing.T) {
	stuck := ""
	s := &Server{Stuck: func() string { return stuck }}
	get := func() int {
		rec := httptest.NewRecorder()
		s.healthz(rec, httptest.NewRequest("GET", "/healthz", nil))
		return rec.Code
	}
	if code := get(); code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", code)
	}
	stuck = "Gitへの保存が、03:00に始めてから終わっていません。"
	if code := get(); code != http.StatusServiceUnavailable {
		t.Fatalf("healthz while stuck = %d, want 503", code)
	}
}
