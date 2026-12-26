package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNotFoundReturnsProblemJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.NoRoute(NotFound)

	for _, tc := range []struct{ vercelID, wantID string }{
		{"bom1::abc-123", "bom1::abc-123"},
		{"", ""}, // generated
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/nope", nil)
		if tc.vercelID != "" {
			req.Header.Set("X-Vercel-Id", tc.vercelID)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Fatalf("Content-Type = %q", ct)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		if body["code"] != "route_not_found" || body["docs"] != APIDocsURL || body["status"] != float64(404) {
			t.Fatalf("unexpected body %v", body)
		}
		id, _ := body["request_id"].(string)
		if id == "" || (tc.wantID != "" && id != tc.wantID) || w.Header().Get("X-Request-Id") != id {
			t.Fatalf("request_id = %q, header = %q", id, w.Header().Get("X-Request-Id"))
		}
	}
}
