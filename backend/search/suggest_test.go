package search

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// newFakeAutocomplete answers GitHub calls with reply; no network, no Redis.
func newFakeAutocomplete(t *testing.T, reply func(*http.Request) (status int, body string)) *Autocomplete {
	t.Helper()
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL"} {
		t.Setenv(k, "")
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := reply(r)
		return &http.Response{StatusCode: status, Header: http.Header{"Etag": {`"e"`}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return NewAutocomplete(github.NewClient(), cache.New())
}

const (
	ownedJSON = `{"items":[{"name":"dotfiles","stargazers_count":1,"owner":{"login":"bun"}}]}`
	namedJSON = `{"items":[{"name":"bun","stargazers_count":80000,"owner":{"login":"oven-sh"}}]}`
)

// When one of the two searches fails, the visitor still gets the other half,
// but the half result must not stay in the cache.
func TestSuggestDoesNotCachePartialResults(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	a := newFakeAutocomplete(t, func(r *http.Request) (int, string) {
		if !strings.Contains(r.URL.Query().Get("q"), "in:name") {
			return http.StatusOK, ownedJSON
		}
		if down.Load() {
			return http.StatusServiceUnavailable, `{}`
		}
		return http.StatusOK, namedJSON
	})
	if items, err := a.Suggest(context.Background(), "bun"); err != nil || len(items) != 1 || items[0].Owner != "bun" {
		t.Fatalf("partial = %+v, %v; want the owner's repo", items, err)
	}
	down.Store(false)
	if items, err := a.Suggest(context.Background(), "bun"); err != nil || len(items) != 2 || items[0].Owner != "oven-sh" {
		t.Fatalf("after recovery = %+v, %v; want both results", items, err)
	}
}

// A cached slug search needs no GitHub call, also when the exact repo is
// missing. A failed repo lookup is not a "missing" answer and is not cached.
func TestSuggestCachesExactRepoLookup(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		wantItems int
		wantCalls int32
	}{
		"found":   {http.StatusOK, 1, 2},
		"missing": {http.StatusNotFound, 0, 2},
		"outage":  {http.StatusServiceUnavailable, 0, 6},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			a := newFakeAutocomplete(t, func(r *http.Request) (int, string) {
				calls.Add(1)
				if strings.HasPrefix(r.URL.Path, "/repos/") {
					return tc.status, `{"name":"Tool","owner":{"login":"Acme"}}`
				}
				return http.StatusOK, `{"items":[]}`
			})
			for range 3 {
				items, err := a.Suggest(context.Background(), "acme/tool")
				if (err != nil) != (tc.status == http.StatusServiceUnavailable) || len(items) != tc.wantItems {
					t.Fatalf("items = %+v, %v; want %d", items, err, tc.wantItems)
				}
			}
			if n := calls.Load(); n != tc.wantCalls {
				t.Fatalf("GitHub calls = %d, want %d", n, tc.wantCalls)
			}
		})
	}
}

// GitHub answers 422 for user:<unknown login>. That means "no repos", so the
// result is complete and one lookup is enough.
func TestSuggestCachesUnknownOwner(t *testing.T) {
	for q, want := range map[string]struct {
		items int
		calls int32
	}{"bun": {1, 2}, "bun/bun": {0, 2}} {
		t.Run(q, func(t *testing.T) {
			var calls atomic.Int32
			a := newFakeAutocomplete(t, func(r *http.Request) (int, string) {
				calls.Add(1)
				switch {
				case strings.HasPrefix(r.URL.Path, "/repos/"):
					return http.StatusNotFound, `{}`
				case strings.Contains(r.URL.Query().Get("q"), "user:"):
					return http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`
				}
				return http.StatusOK, namedJSON
			})
			for range 10 {
				if items, err := a.Suggest(context.Background(), q); err != nil || items == nil || len(items) != want.items {
					t.Fatalf("items = %+v, %v; want %d", items, err, want.items)
				}
			}
			if n := calls.Load(); n != want.calls {
				t.Fatalf("GitHub calls = %d, want %d", n, want.calls)
			}
		})
	}
}

// An unknown owner plus a failed name search leaves nothing to show. That is a
// failure, not an empty answer.
func TestSuggestReportsFailureWithNothingToShow(t *testing.T) {
	a := newFakeAutocomplete(t, func(r *http.Request) (int, string) {
		if strings.Contains(r.URL.Query().Get("q"), "user:") {
			return http.StatusUnprocessableEntity, `{}`
		}
		return http.StatusServiceUnavailable, `{}`
	})
	if items, err := a.Suggest(context.Background(), "bun"); err == nil {
		t.Fatalf("items = %+v, want an error", items)
	}
}

// Cold slug lookups run GitHub search and GetRepo in parallel rather than
// waiting sequentially, and still return the exact repo if search fails.
func TestSuggestSlugRunsSearchAndGetRepoInParallel(t *testing.T) {
	searchStarted := make(chan struct{}, 1)
	repoStarted := make(chan struct{}, 1)
	a := newFakeAutocomplete(t, func(r *http.Request) (int, string) {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			repoStarted <- struct{}{}
			<-searchStarted
			return http.StatusOK, `{"name":"bun","stargazers_count":80000,"owner":{"login":"oven-sh"}}`
		}
		searchStarted <- struct{}{}
		<-repoStarted
		return http.StatusServiceUnavailable, `{}`
	})
	items, err := a.Suggest(context.Background(), "oven-sh/bun")
	if err != nil {
		t.Fatalf("expected exact repo fallback when search fails, got err=%v", err)
	}
	if len(items) != 1 || items[0].Owner != "oven-sh" || items[0].Repo != "bun" {
		t.Fatalf("items = %+v, want oven-sh/bun", items)
	}
}
