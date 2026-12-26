package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutes(t *testing.T) {
	handler := routes()
	for path, want := range map[string]int{
		"/healthz":               http.StatusNoContent,
		"/healthz?next=%2F..%2F": http.StatusNoContent,
		"/embed/grafana/":        http.StatusNotFound,
		"/embed/dbx/":            http.StatusNotFound,
		"/embed/grafana/app.js":  http.StatusNotFound,
		"/embed/../healthz":      http.StatusBadRequest,
		"/embed/%2e%2E/healthz":  http.StatusBadRequest,
		"/./healthz":             http.StatusBadRequest,
		"//healthz":              http.StatusBadRequest,
		"/embed//grafana/":       http.StatusBadRequest,
		"/embed%2fgrafana/":      http.StatusBadRequest,
		"/embed%2Fgrafana/":      http.StatusBadRequest,
		"/embed%5Cgrafana/":      http.StatusBadRequest,
		`/embed\grafana/`:        http.StatusBadRequest,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s returned %d, want %d", path, rec.Code, want)
		}
	}
}
