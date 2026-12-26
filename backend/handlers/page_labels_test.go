package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/gin-gonic/gin"
)

// The file list names one CPU for an unlabelled DMG beside an arm64 DMG.
func TestPageLabelsUnlabelledDMGAsIntel(t *testing.T) {
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL"} {
		t.Setenv(k, "")
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		const release = `{"tag_name":"v1","assets":[{"name":"App-1.0.dmg","state":"uploaded"},{"name":"App-1.0-arm64.dmg","state":"uploaded"}]}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(release)), Request: r}, nil
	})
	gh, c := github.NewClient(), cache.New()
	router := gin.New()
	router.GET("/api/release/:owner/:repo", NewPageHandler(NewRedirectHandler(gh, c), gh, c).Handle)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/release/acme/app", nil))

	var page github.Release
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"App-1.0.dmg": "amd64", "App-1.0-arm64.dmg": "arm64"}
	if len(page.Assets) != len(want) {
		t.Fatalf("got %d assets, want %d", len(page.Assets), len(want))
	}
	for _, a := range page.Assets {
		if a.Artifact == nil || len(a.Artifact.Targets) != 1 || a.Artifact.Targets[0].Arch != want[a.Name] {
			t.Errorf("%s targets = %+v, want only %s", a.Name, a.Artifact, want[a.Name])
		}
	}
}
