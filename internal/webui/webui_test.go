package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesEmbeddedConsole(t *testing.T) {
	h := Handler()

	for _, tc := range []struct {
		path        string
		wantCT      string
		wantSnippet string
	}{
		{"/", "text/html", "TagIt Console"},
		{"/style.css", "text/css", "--accent:"},
		{"/app.js", "javascript", "apiFetch"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT) {
			t.Fatalf("GET %s Content-Type = %q, want %q", tc.path, rec.Header().Get("Content-Type"), tc.wantCT)
		}
		if !strings.Contains(rec.Body.String(), tc.wantSnippet) {
			t.Fatalf("GET %s missing %q", tc.path, tc.wantSnippet)
		}
	}
}
