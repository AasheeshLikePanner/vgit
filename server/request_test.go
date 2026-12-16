package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeSingleJSONValue(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"branch":"main"}`, true},
		{"{\"branch\":\"main\"}\n ", true},
		{`{"branch":"main"} {"branch":"other"}`, false},
		{`{"branch":"main"} trailing`, false},
		{`{"branch":"main","unknown":true}`, false},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/branch", strings.NewReader(tc.body))
		var req struct {
			Branch string `json:"branch"`
		}
		if got := decode(w, r, &req); got != tc.ok {
			t.Errorf("decode(%q) = %v, want %v", tc.body, got, tc.ok)
		}
		if !tc.ok && w.Code != http.StatusBadRequest {
			t.Errorf("decode(%q) status = %d, want 400", tc.body, w.Code)
		}
	}
}

func TestGuardJSONContentType(t *testing.T) {
	s := &Server{}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		contentType string
		status      int
	}{
		{"application/json", http.StatusNoContent},
		{"application/json; charset=utf-8", http.StatusNoContent},
		{"application/jsonp", http.StatusUnsupportedMediaType},
		{"text/plain", http.StatusUnsupportedMediaType},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/branch", strings.NewReader("{}"))
		r.Header.Set("Content-Type", tc.contentType)
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("Content-Type %q: status %d, want %d", tc.contentType, w.Code, tc.status)
		}
	}
}
