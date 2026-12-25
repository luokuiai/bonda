package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutes(t *testing.T) {
	handler := routes()
	for path, want := range map[string]int{
		"/healthz":        http.StatusNoContent,
		"/embed/grafana/": http.StatusNotFound,
		"/embed/dbx/":     http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s returned %d, want %d", path, rec.Code, want)
		}
	}
}
