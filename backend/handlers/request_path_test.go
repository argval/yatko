package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/argval/yatko/jev"
	"github.com/gin-gonic/gin"
)

// githubFake answers GitHub API paths and counts the calls for each path.
type githubFake struct {
	mu     sync.Mutex
	calls  map[string]int
	reply  func(path string) (status int, header http.Header, body string)
	router *gin.Engine
}

func newGitHubFake(t *testing.T, reply func(path string) (int, http.Header, string)) *githubFake {
	t.Helper()
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL", "GITHUB_TOKEN", "GITHUB_BACKUP_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("CACHE_REFRESH_SECRET", "secret")
	f := &githubFake{calls: map[string]int{}, reply: reply}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls[r.URL.Path]++
		status, header, body := f.reply(r.URL.Path)
		if header == nil {
			header = http.Header{}
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	gh, store := github.NewClient(), cache.New()
	redirect := NewRedirectHandler(gh, store)
	page := NewPageHandler(redirect, gh, store)
	f.router = gin.New()
	f.router.GET("/dl/:owner/:repo", redirect.Handle)
	f.router.GET("/api/release/:owner/:repo", page.Handle)
	f.router.GET("/api/release/:owner/:repo/*version", page.HandleVersioned)
	f.router.GET("/api/repo/:owner/:repo", page.HandleRepoMeta)
	f.router.GET("/api/readme/:owner/:repo", page.HandleREADME)
	return f
}

func (f *githubFake) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// total returns the number of GitHub calls since the last total call.
func (f *githubFake) total() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		n += c
	}
	clear(f.calls)
	return n
}

// A repo without a release costs two GitHub calls once, not on every request,
// and the answer keeps its reason. An authorized refresh asks GitHub again.
func TestMissingReleaseIsRememberedWithItsReason(t *testing.T) {
	for name, tc := range map[string]struct {
		listStatus int
		reason     string
	}{"missing repo": {http.StatusNotFound, ""}, "no releases": {http.StatusOK, "no_releases"}} {
		t.Run(name, func(t *testing.T) {
			published := false
			f := newGitHubFake(t, func(path string) (int, http.Header, string) {
				switch {
				case published:
					return http.StatusOK, nil, `{"tag_name":"v1","assets":[]}`
				case strings.HasSuffix(path, "/releases"):
					return tc.listStatus, nil, `[]`
				}
				return http.StatusNotFound, nil, `{}`
			})
			for range 3 {
				if w := f.get("/dl/acme/tool"); w.Code != http.StatusNotFound {
					t.Fatalf("/dl = %d", w.Code)
				}
				w := f.get("/api/release/acme/tool")
				var body struct{ Reason string }
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusNotFound || body.Reason != tc.reason {
					t.Fatalf("/api/release = %d %s, want reason %q", w.Code, w.Body, tc.reason)
				}
			}
			if n := f.total(); n != 2 {
				t.Fatalf("GitHub calls = %d, want 2", n)
			}
			published = true
			if w := f.get("/api/release/acme/tool?refresh=secret"); w.Code != http.StatusOK {
				t.Fatalf("refresh = %d %s", w.Code, w.Body)
			}
		})
	}
}

// A missing tag asks for the repo once to find the reason, then remembers both.
// A refresh must clear both.
func TestMissingTagIsRemembered(t *testing.T) {
	f := newGitHubFake(t, func(string) (int, http.Header, string) { return http.StatusNotFound, nil, `{}` })
	for range 3 {
		if w := f.get("/api/release/acme/tool/v9"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "reason") {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
	if n := f.total(); n != 2 {
		t.Fatalf("GitHub calls = %d, want 2", n)
	}
	f.get("/api/release/acme/tool/v9?refresh=secret")
	if n := f.total(); n != 2 {
		t.Fatalf("GitHub calls after refresh = %d, want 2", n)
	}
}

// When GitHub cannot say whether the repo exists, a missing tag must not be
// reported as a missing repo.
func TestMissingTagReportsFailedRepoLookup(t *testing.T) {
	for repoStatus, want := range map[int]int{
		http.StatusServiceUnavailable: http.StatusBadGateway,
		http.StatusTooManyRequests:    http.StatusTooManyRequests,
		http.StatusNotFound:           http.StatusNotFound,
		http.StatusOK:                 http.StatusNotFound,
	} {
		f := newGitHubFake(t, func(path string) (int, http.Header, string) {
			if path == "/repos/acme/tool" {
				return repoStatus, nil, `{}`
			}
			return http.StatusNotFound, nil, `{}`
		})
		w := f.get("/api/release/acme/tool/v9")
		if w.Code != want || strings.Contains(w.Body.String(), "no_releases") != (repoStatus == http.StatusOK) {
			t.Errorf("repo lookup %d: got %d %s, want %d", repoStatus, w.Code, w.Body, want)
		}
	}
}

// Every endpoint must report GitHub's real failure, not "not found" or "private".
func TestUpstreamFailuresKeepTheirStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		header http.Header
		want   int
	}{
		"rate limit as 403": {http.StatusForbidden, http.Header{"Retry-After": {"60"}}, http.StatusTooManyRequests},
		"outage":            {http.StatusServiceUnavailable, nil, http.StatusBadGateway},
		"missing":           {http.StatusNotFound, nil, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGitHubFake(t, func(string) (int, http.Header, string) { return tc.status, tc.header, `{}` })
			for _, path := range []string{"/dl/acme/tool", "/api/release/acme/tool", "/api/repo/acme/tool"} {
				if w := f.get(path); w.Code != tc.want {
					t.Errorf("%s = %d, want %d", path, w.Code, tc.want)
				}
			}
		})
	}
}

// A README outage must not be cached as "this repo has no README".
func TestREADMEOutageIsNotCached(t *testing.T) {
	status := http.StatusServiceUnavailable
	f := newGitHubFake(t, func(string) (int, http.Header, string) { return status, nil, "# Tool" })
	if w := f.get("/api/readme/acme/tool"); w.Code != http.StatusBadGateway {
		t.Fatalf("outage = %d %s", w.Code, w.Body)
	}
	status = http.StatusOK
	if w := f.get("/api/readme/acme/tool"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "# Tool") {
		t.Fatalf("after the outage = %d %s", w.Code, w.Body)
	}
}

// slowMetaHandler returns a Jev handler whose repo lookup takes delay, and the
// number of lookups that GitHub saw.
func slowMetaHandler(t *testing.T, delay time.Duration, fail bool) (*RedirectHandler, *atomic.Int32) {
	t.Helper()
	primaryRouter(t, http.StatusOK)
	calls := new(atomic.Int32)
	inner := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/repos/acme/tool" {
			calls.Add(1)
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			if fail {
				return nil, fmt.Errorf("connection reset")
			}
		}
		return inner.RoundTrip(r)
	})
	store := cache.New()
	h := NewRedirectHandler(github.NewClient(), store)
	h.Primary = &jev.Primary{Client: jev.NewClientFromEnv(), Cache: store}
	return h, calls
}

// A lookup slower than the budget finishes in the background and is cached.
func TestSlowProductDescriptionIsCachedForTheNextRequest(t *testing.T) {
	h, calls := slowMetaHandler(t, 200*time.Millisecond, false)
	begin := time.Now()
	if got := h.optionalProductDescription(t.Context(), "acme", "tool"); got != "" {
		t.Fatalf("first request = %q, want no wait for the slow lookup", got)
	}
	if elapsed := time.Since(begin); elapsed > 190*time.Millisecond {
		t.Fatalf("first request waited %s", elapsed)
	}
	time.Sleep(200 * time.Millisecond)
	if got := h.optionalProductDescription(t.Context(), "acme", "tool"); got != "A tool for testing" {
		t.Fatalf("second request = %q", got)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("GitHub lookups = %d, want 1", n)
	}
}

// A failing optional lookup pauses, but the page's required lookup still asks.
func TestFailedProductDescriptionPauses(t *testing.T) {
	h, calls := slowMetaHandler(t, 0, true)
	for range 5 {
		if got := h.optionalProductDescription(t.Context(), "acme", "tool"); got != "" {
			t.Fatalf("got %q", got)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("GitHub lookups = %d, want 1", n)
	}
	if _, err := h.getRepoMeta(t.Context(), "acme", "tool"); err == nil {
		t.Fatal("want the lookup error")
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("required lookup did not ask GitHub: %d calls", n)
	}
}

// Two spellings of one repo must give Jev the same name, or it pays twice.
func TestJevSeesOneRepoSpelling(t *testing.T) {
	primaryRouter(t, http.StatusOK)
	var mu sync.Mutex
	var seen []string
	inner := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.typesafe.ai" {
			raw, _ := io.ReadAll(r.Body)
			var body struct{ State struct{ Repository string } }
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			seen = append(seen, body.State.Repository)
			mu.Unlock()
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
		}
		r.URL.Path = strings.ToLower(r.URL.Path)
		return inner.RoundTrip(r)
	})
	store := cache.New()
	h := NewRedirectHandler(github.NewClient(), store)
	h.Primary = &jev.Primary{Client: jev.NewClientFromEnv(), Cache: store}
	router := gin.New()
	router.GET("/dl/:owner/:repo", h.Handle)
	for _, path := range []string{"/dl/ACME/Tool", "/dl/acme/tool"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("User-Agent", "curl/8")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, repo := range seen {
		if repo != "acme/tool" {
			t.Fatalf("Jev saw %q, want only acme/tool", seen)
		}
	}
	if len(seen) == 0 || len(seen) > 2 {
		t.Fatalf("Jev calls = %d, want one describe and at most one choice", len(seen))
	}
}
