package cache

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type notFoundErr struct{}

func (notFoundErr) Error() string  { return "missing" }
func (notFoundErr) NotFound() bool { return true }

// waitFor polls until ok is true, for work that finishes in the background.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// The first caller of a shared fetch may leave; the others still get the value.
func TestFetchCached_LeaderDisconnectDoesNotFailFollower(t *testing.T) {
	c := newTestCache(t, time.Hour)
	started, release := make(chan struct{}), make(chan struct{})
	fetch := func(ctx context.Context, _ string) (string, string, bool, error) {
		close(started)
		select {
		case <-ctx.Done():
			return "", "", false, ctx.Err()
		case <-release:
			return "ok", "", false, nil
		}
	}
	leaderCtx, leave := context.WithCancel(context.Background())
	leader := make(chan error, 1)
	go func() { _, err := FetchCached(leaderCtx, c, "k", fetch); leader <- err }()
	<-started
	type result struct {
		value string
		err   error
	}
	follower := make(chan result, 1)
	go func() {
		v, err := FetchCached(context.Background(), c, "k", fetch)
		follower <- result{v, err}
	}()
	time.Sleep(20 * time.Millisecond) // let the follower join the flight
	leave()
	select {
	case err := <-leader:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("leader did not return when its own request ended")
	}
	close(release)
	if got := <-follower; got.err != nil || got.value != "ok" {
		t.Fatalf("follower = %q, %v; want ok", got.value, got.err)
	}
}

// A panic in a fetch must become an error, on cold and background fetches.
func TestFetchCached_PanicBecomesError(t *testing.T) {
	c := newTestCache(t, time.Hour)
	boom := func(context.Context, string) (string, string, bool, error) { panic("boom") }
	if _, err := FetchCached(context.Background(), c, "cold", boom); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("cold panic error = %v", err)
	}
	stale := entry[string]{Value: "old", CachedAt: time.Now().Add(-2 * time.Hour)}
	if err := setEntry(context.Background(), c, "stale", stale); err != nil {
		t.Fatal(err)
	}
	if v, err := FetchCached(context.Background(), c, "stale", boom); err != nil || v != "old" {
		t.Fatalf("stale = %q, %v", v, err)
	}
	waitFor(t, "the background panic to be recorded", func() bool { return c.RecentlyFailed("stale") })
}

// L1 has no expiry of its own, so it must enforce the hard TTL on read.
func TestFetchCached_L1DropsEntriesPastHardTTL(t *testing.T) {
	c := newTestCache(t, time.Hour)
	ctx := context.Background()
	if err := setEntry(ctx, c, "k", entry[string]{Value: "deleted repo", CachedAt: time.Now().Add(-HardTTL)}); err != nil {
		t.Fatal(err)
	}
	c.client.Del(ctx, "k") // Redis has expired the key by now
	if v, ok := GetCached[string](ctx, c, "k"); ok {
		t.Fatalf("served %q past the hard TTL", v)
	}
}

// A failing origin gets one refresh attempt per pause, not one per request.
func TestFetchCached_FailedRefreshPauses(t *testing.T) {
	c := newTestCache(t, time.Hour)
	ctx := context.Background()
	if err := setEntry(ctx, c, "k", entry[string]{Value: "old", CachedAt: time.Now().Add(-2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	down := func(context.Context, string) (string, string, bool, error) {
		calls.Add(1)
		return "", "", false, errors.New("github is down")
	}
	for range 5 {
		if v, err := FetchCached(ctx, c, "k", down); err != nil || v != "old" {
			t.Fatalf("stale = %q, %v", v, err)
		}
		waitFor(t, "the refresh to fail", func() bool { return c.RecentlyFailed("k") })
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("origin calls = %d, want 1", n)
	}
}

// A 404 is remembered briefly, then asked again. Other cold errors are not
// remembered, and Invalidate clears the memory.
func TestFetchCached_RemembersNotFoundBriefly(t *testing.T) {
	c := newTestCache(t, time.Hour)
	ctx := context.Background()
	var calls atomic.Int32
	var origin error = notFoundErr{}
	fetch := func(context.Context, string) (string, string, bool, error) {
		calls.Add(1)
		return "v1", "", false, origin
	}
	for range 3 {
		if _, err := FetchCached(ctx, c, "k", fetch); !errors.Is(err, notFoundErr{}) {
			t.Fatalf("err = %v, want the original not-found error", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("origin calls = %d, want 1", n)
	}
	if err := c.Invalidate(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	_, _ = FetchCached(ctx, c, "k", fetch)
	if n := calls.Load(); n != 2 {
		t.Fatalf("origin calls after Invalidate = %d, want 2", n)
	}
	// Let the memory run out: a new release must then appear.
	c.failures["k"] = failure{err: origin, until: time.Now().Add(-time.Second)}
	origin = nil
	if v, err := FetchCached(ctx, c, "k", fetch); err != nil || v != "v1" {
		t.Fatalf("after expiry = %q, %v", v, err)
	}

	origin = errors.New("503")
	calls.Store(0)
	for range 2 {
		_, _ = FetchCached(ctx, c, "other", fetch)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("transient errors were remembered on a cold key: %d calls, want 2", n)
	}
}

// GitHub names ignore case, but tags do not. "@" is legal in tags, so the
// repo and the tag must not run together.
func TestKeysFoldNamesAndKeepTags(t *testing.T) {
	for name, key := range map[string]func(string, string) string{
		"release": ReleaseKey, "releases": ReleasesKey, "readme": ReadmeKey, "description": DescriptionKey,
	} {
		if key("CLI", "Cli") != key("cli", "cli") {
			t.Errorf("%s key depends on name case", name)
		}
	}
	if ReleaseTagKey("CLI", "Cli", "V1") != ReleaseTagKey("cli", "cli", "V1") {
		t.Error("tag key depends on name case")
	}
	if ReleaseTagKey("a", "b", "V1") == ReleaseTagKey("a", "b", "v1") {
		t.Error("tag key lost the tag's case")
	}
	if ReleaseTagKey("a", "b", "x@y") == ReleaseTagKey("a", "b@x", "y") || ReleaseTagKey("a", "b", "v1") == ReleaseKey("a", "b@v1") {
		t.Error("two different releases share a key")
	}
}

// Unicode lowercasing maps the Kelvin sign to "k". Such a name is a different
// repo, so its 404 must not be stored under the real repo's key.
func TestKeysKeepLookalikeNamesApart(t *testing.T) {
	for _, name := range []string{"\u212aubernetes", "k\u0130nd"} {
		if ReleaseKey(name, "x") == ReleaseKey(strings.ToLower(name), "x") {
			t.Errorf("%q shares a key with another repo", name)
		}
	}
	if got := LowerName("AZaz-09_.\u212a"); got != "azaz-09_.\u212a" {
		t.Errorf("LowerName = %q", got)
	}
}

// Visitors choose the key, so very long ones must not fill the failure memory.
func TestLongKeysAreNotRemembered(t *testing.T) {
	c := newTestCache(t, time.Hour)
	c.noteFetch(strings.Repeat("x", 513), notFoundErr{})
	c.noteFetch(strings.Repeat("x", 512), notFoundErr{})
	if n := len(c.failures); n != 1 {
		t.Fatalf("remembered %d keys, want only the 512-byte one", n)
	}
}

func TestFailurePauseDoesNotRetainTransientError(t *testing.T) {
	c := newTestCache(t, time.Hour)
	err := errors.New("large partial response")
	c.noteFetch("k", err)
	if !c.RecentlyFailed("k") || errors.Is(c.recent("k"), err) {
		t.Error("a pause should keep only a marker")
	}
}
