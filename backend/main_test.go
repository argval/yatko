package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/argval/yatko/handlers"
	"github.com/argval/yatko/ratelimit"
	"github.com/gin-gonic/gin"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Tags may contain "/", "@" and "+". Each versioned route must send the exact
// tag to GitHub; an empty version is the latest release.
func TestVersionedRoutesPassTheExactTag(t *testing.T) {
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL", "INTERNAL_API_SECRET"} {
		t.Setenv(k, "")
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	var asked string
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = r.URL.EscapedPath()
		body := `{"tag_name":"v1","assets":[{"name":"tool-linux-amd64.tar.gz","browser_download_url":"https://example.com/t.tar.gz"}]}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	const releases = "/repos/acme/tool/releases/"
	for path, want := range map[string]string{
		"":                             "latest",
		"/":                            "latest",
		"/v1.0":                        "tags/v1.0",
		"/v1.0/":                       "tags/v1.0",
		"/kustomize/v5.8.3":            "tags/kustomize%2Fv5.8.3",
		"/kustomize%2Fv5.8.3":          "tags/kustomize%2Fv5.8.3",
		"/@biomejs/biome@2.6.12":       "tags/@biomejs%2Fbiome@2.6.12",
		"/%40biomejs%2Fbiome%402.6.12": "tags/@biomejs%2Fbiome@2.6.12",
		"/v1.0+build":                  "tags/v1.0+build",
		"/v1.0%2Bbuild":                "tags/v1.0+build",
	} {
		for route, status := range map[string]int{"/dl": http.StatusFound, "/api/link": http.StatusOK, "/api/release": http.StatusOK} {
			gh, store := github.NewClient(), cache.New()
			router := newRouter(gh, store, ratelimit.New(), handlers.NewRedirectHandler(gh, store))
			asked = ""
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route+"/acme/tool"+path+"?platform=linux&arch=amd64", nil))
			if w.Code != status || asked != releases+want {
				t.Errorf("%s%s = %d, asked GitHub for %q; want %d and %q", route, path, w.Code, asked, status, releases+want)
			}
		}
	}
}

func TestServerDefaults(t *testing.T) {
	t.Setenv(gin.EnvGinMode, "")
	gh, store := github.NewClient(), cache.New()
	router := newRouter(gh, store, ratelimit.New(), handlers.NewRedirectHandler(gh, store))
	if gin.Mode() != gin.ReleaseMode {
		t.Errorf("gin mode = %q, want release by default", gin.Mode())
	}
	s := newServer(":0", router)
	if s.ReadHeaderTimeout <= 0 || s.IdleTimeout <= 0 || s.WriteTimeout != 0 {
		t.Errorf("timeouts: header=%s idle=%s write=%s", s.ReadHeaderTimeout, s.IdleTimeout, s.WriteTimeout)
	}
}

func TestServerRoutesHeadAsGet(t *testing.T) {
	server := newServer(":0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Seen-Method", r.Method)
	}))
	w := httptest.NewRecorder()
	server.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/health", nil))
	if got := w.Header().Get("Seen-Method"); got != http.MethodGet {
		t.Fatalf("router saw %s, want GET", got)
	}
}
