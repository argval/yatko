package ratelimit

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"
)

func newTestLimiter(t *testing.T) *Limiter {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &Limiter{client: client}
}

func newTestLimiterWithMiniredis(t *testing.T) (*Limiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &Limiter{client: client}, mr
}

func TestAllow_PermitsUnderLimit(t *testing.T) {
	l := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		allowed, _, err := l.Allow(ctx, "1.2.3.4", 3, time.Minute)
		if err != nil {
			t.Fatalf("call %d: unexpected error: %v", i, err)
		}
		if !allowed {
			t.Fatalf("call %d: expected allowed, got blocked", i)
		}
	}
}

func TestAllow_BlocksOverLimit(t *testing.T) {
	l := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, _, err := l.Allow(ctx, "1.2.3.4", 3, time.Minute); err != nil {
			t.Fatalf("call %d: unexpected error: %v", i, err)
		}
	}

	allowed, retryAfter, err := l.Allow(ctx, "1.2.3.4", 3, time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if allowed {
		t.Fatal("expected 4th call over a limit of 3 to be blocked")
	}
	if retryAfter <= 0 {
		t.Fatalf("expected a positive retryAfter, got %v", retryAfter)
	}
}

func TestAllow_ResetsAfterWindow(t *testing.T) {
	l, mr := newTestLimiterWithMiniredis(t)
	ctx := context.Background()
	// Redis EXPIRE has a 1s minimum resolution, so the window can't go below that.
	window := time.Second

	for i := 0; i < 2; i++ {
		if _, _, err := l.Allow(ctx, "1.2.3.4", 2, window); err != nil {
			t.Fatalf("call %d: unexpected error: %v", i, err)
		}
	}

	if allowed, _, _ := l.Allow(ctx, "1.2.3.4", 2, window); allowed {
		t.Fatal("expected 3rd call within the window to be blocked")
	}

	mr.FastForward(1100 * time.Millisecond) // let the window lapse

	allowed, _, err := l.Allow(ctx, "1.2.3.4", 2, window)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !allowed {
		t.Fatal("expected a fresh window to allow the request again")
	}
}

func TestAllow_UsesLocalWithoutRedis(t *testing.T) {
	l := &Limiter{local: make(map[string]localWindow)}
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		allowed, _, err := l.Allow(ctx, "1.2.3.4", 2, time.Minute)
		if err != nil {
			t.Fatalf("call %d: unexpected error: %v", i, err)
		}
		if !allowed {
			t.Fatalf("call %d: expected local limiter to allow under limit", i)
		}
	}

	allowed, retryAfter, err := l.Allow(ctx, "1.2.3.4", 2, time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if allowed {
		t.Fatal("expected local limiter to block over limit when Redis is unset")
	}
	if retryAfter <= 0 {
		t.Fatalf("expected positive retryAfter, got %v", retryAfter)
	}
	if got := l.Backend(); got != "local" {
		t.Fatalf("Backend() = %q, want local", got)
	}
}

func TestAllow_FallsBackToLocalOnRedisError(t *testing.T) {
	l, mr := newTestLimiterWithMiniredis(t)
	ctx := context.Background()
	mr.Close() // force subsequent Redis ops to fail

	for i := 0; i < 2; i++ {
		allowed, _, err := l.Allow(ctx, "9.9.9.9", 2, time.Minute)
		if err != nil {
			t.Fatalf("call %d: unexpected error: %v", i, err)
		}
		if !allowed {
			t.Fatalf("call %d: expected local fallback to allow under limit", i)
		}
	}

	allowed, retryAfter, err := l.Allow(ctx, "9.9.9.9", 2, time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if allowed {
		t.Fatal("expected local fallback to block over limit")
	}
	if retryAfter <= 0 {
		t.Fatalf("expected positive retryAfter, got %v", retryAfter)
	}
}

// After one network failure the limiter stays on local windows instead of
// dialing a dead Redis on every request.
func TestAllow_PausesUnreachableRedis(t *testing.T) {
	l, mr := newTestLimiterWithMiniredis(t)
	l.client = redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	mr.Close()

	if allowed, _, err := l.Allow(context.Background(), "1.2.3.4", 1, time.Minute); err != nil || !allowed {
		t.Fatalf("first request should fall back to local and pass, got allowed=%v err=%v", allowed, err)
	}
	if time.Now().UnixNano() >= l.downUntil.Load() {
		t.Fatal("Redis should be paused after a network failure")
	}
	if allowed, _, _ := l.Allow(context.Background(), "1.2.3.4", 1, time.Minute); allowed {
		t.Fatal("local window should still enforce the limit while Redis is paused")
	}
}

// A Redis that stops answering on an open connection must not hold a request
// past its deadline.
func TestAllow_StalledRedisHonorsDeadline(t *testing.T) {
	certServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer certServer.Close()
	mr := miniredis.NewMiniRedis()
	if err := mr.StartTLS(certServer.TLS.Clone()); err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	t.Setenv("REDIS_URL", "rediss://"+mr.Addr()+"?read_timeout=1s&max_retries=2")
	l := New()
	defer l.client.Close()
	roots := x509.NewCertPool()
	roots.AddCert(certServer.Certificate())
	l.client.Options().TLSConfig.RootCAs = roots
	if err := l.client.Ping(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	mr.Server().SetPreHook(func(*server.Peer, string, ...string) bool { <-release; return true })

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if allowed, _, err := l.Allow(ctx, "1.2.3.4", 1, time.Minute); err != nil || !allowed {
		t.Fatalf("want the local window to answer, got allowed=%v err=%v", allowed, err)
	}
	if elapsed := time.Since(begin); elapsed > 500*time.Millisecond {
		t.Fatalf("limiter waited %s for a stalled Redis", elapsed)
	}
}

func TestAllowAll_ChecksMultipleBudgetsInOnePipeline(t *testing.T) {
	l := newTestLimiter(t)
	ctx := context.Background()
	budgets := []Budget{
		{Key: "1.2.3.4", Limit: 5, Window: time.Minute},
		{Key: "search:1.2.3.4", Limit: 2, Window: time.Minute},
	}

	for i := range 2 {
		allowed, _, err := l.AllowAll(ctx, budgets)
		if err != nil || !allowed {
			t.Fatalf("call %d: allowed=%v err=%v, want allowed", i+1, allowed, err)
		}
	}
	allowed, retryAfter, err := l.AllowAll(ctx, budgets)
	if err != nil || allowed || retryAfter <= 0 {
		t.Fatalf("3rd call: allowed=%v retryAfter=%v err=%v, want blocked with retryAfter > 0", allowed, retryAfter, err)
	}
	// Global budget was incremented alongside the search budget (3 of 5 used).
	for i := range 2 {
		if ok, _, err := l.Allow(ctx, "1.2.3.4", 5, time.Minute); err != nil || !ok {
			t.Fatalf("remaining global call %d: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, _, _ := l.Allow(ctx, "1.2.3.4", 5, time.Minute); ok {
		t.Fatal("expected 6th global call to exceed global limit of 5")
	}
}
