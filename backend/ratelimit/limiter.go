// Package ratelimit provides a per-key fixed-window HTTP throttle.
// It is intentionally separate from cache.Cache — FetchCached and Allow are
// different seams that only share Redis as a transport.
package ratelimit

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// localMaxKeys caps the in-process fallback map so a Redis outage under a
// flood of distinct keys cannot unbounded-grow backend memory.
const localMaxKeys = 10_000

// redisPause is how long Redis is skipped after a network failure, so a dead
// Redis does not add dial retries to every request.
const redisPause = 30 * time.Second

// Limiter enforces a fixed-window request budget keyed by an opaque string
// (typically a client IP). Without a Redis URL env it uses a process-local
// fixed window (fine for single-instance local/dev; prod should set Redis so
// limits are shared across instances). When Redis is configured but
// unreachable, it falls back to the same process-local window instead of
// failing open.
type Limiter struct {
	client    *redis.Client
	downUntil atomic.Int64 // unix nanos; local windows are used until then

	localMu sync.Mutex
	local   map[string]localWindow
}

type localWindow struct {
	count     int64
	windowEnd time.Time
}

// New builds a Limiter from REDIS_URL / KV_URL / UPSTASH_REDIS_URL.
// Without a usable URL the returned Limiter uses process-local limiting.
func New() *Limiter {
	redisURL := firstEnv("REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL")
	if redisURL == "" {
		return &Limiter{local: make(map[string]localWindow)}
	}
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: invalid Redis URL, using local rate limiting: %v\n", err)
		return &Limiter{local: make(map[string]localWindow)}
	}
	opt.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	// Same limits as cache.New: obey the caller's deadline, fail fast on a dead host.
	opt.ContextTimeoutEnabled = true
	opt.Dialer = (&tls.Dialer{Config: opt.TLSConfig}).DialContext
	opt.DialerRetries = 1
	return &Limiter{
		client: redis.NewClient(opt),
		local:  make(map[string]localWindow),
	}
}

// Backend reports how limits are enforced: "redis" when a client is configured,
// otherwise "local" (process-local fixed window).
func (l *Limiter) Backend() string {
	if l != nil && l.client != nil {
		return "redis"
	}
	return "local"
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// Budget is one fixed-window limit checked by AllowAll.
type Budget struct {
	Key    string
	Limit  int
	Window time.Duration
}

// Allow reports whether a request identified by key is within limit for the
// given fixed window, incrementing key's counter as a side effect.
func (l *Limiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error) {
	return l.AllowAll(ctx, []Budget{{Key: key, Limit: limit, Window: window}})
}

// AllowAll checks and increments every budget in one Redis pipeline round-trip.
// It returns allowed=false and the longest Retry-After when any budget is over
// its limit, falling back to process-local windows when Redis is unset or down.
func (l *Limiter) AllowAll(ctx context.Context, budgets []Budget) (allowed bool, retryAfter time.Duration, err error) {
	if l == nil || len(budgets) == 0 {
		return true, 0, nil
	}
	if l.client == nil || time.Now().UnixNano() < l.downUntil.Load() {
		allowed, retryAfter := l.allowAllLocal(budgets)
		return allowed, retryAfter, nil
	}

	pipe := l.client.Pipeline()
	incrs := make([]*redis.IntCmd, len(budgets))
	rlKeys := make([]string, len(budgets))
	for i, b := range budgets {
		rlKey := "ratelimit:" + b.Key
		rlKeys[i] = rlKey
		incrs[i] = pipe.Incr(ctx, rlKey)
		pipe.ExpireNX(ctx, rlKey, b.Window) // only takes effect on the first request in a window
	}
	if _, err := pipe.Exec(ctx); err != nil {
		if opErr := (*net.OpError)(nil); ctx.Err() == nil && errors.As(err, &opErr) {
			l.downUntil.Store(time.Now().Add(redisPause).UnixNano())
		}
		fmt.Fprintf(os.Stderr, "warning: rate limit redis error, using local fallback: %v\n", err)
		allowed, retryAfter := l.allowAllLocal(budgets)
		return allowed, retryAfter, nil
	}

	var exceeded []int
	for i, b := range budgets {
		if incrs[i].Val() > int64(b.Limit) {
			exceeded = append(exceeded, i)
		}
	}
	if len(exceeded) == 0 {
		return true, 0, nil
	}

	ttlPipe := l.client.Pipeline()
	ttls := make([]*redis.DurationCmd, len(exceeded))
	for i, idx := range exceeded {
		ttls[i] = ttlPipe.TTL(ctx, rlKeys[idx])
	}
	_, _ = ttlPipe.Exec(ctx)

	var maxRetry time.Duration
	for i, idx := range exceeded {
		ttl, err := ttls[i].Result()
		if err != nil || ttl < 0 {
			ttl = budgets[idx].Window
		}
		if ttl > maxRetry {
			maxRetry = ttl
		}
	}
	return false, maxRetry, nil
}

func (l *Limiter) allowAllLocal(budgets []Budget) (allowed bool, retryAfter time.Duration) {
	allowed = true
	for _, b := range budgets {
		ok, retry := l.allowLocal(b.Key, b.Limit, b.Window)
		if !ok {
			allowed = false
			if retry > retryAfter {
				retryAfter = retry
			}
		}
	}
	return allowed, retryAfter
}

func (l *Limiter) allowLocal(key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration) {
	l.localMu.Lock()
	defer l.localMu.Unlock()

	if l.local == nil {
		l.local = make(map[string]localWindow)
	}

	now := time.Now()
	e, ok := l.local[key]
	if !ok || !now.Before(e.windowEnd) {
		if len(l.local) >= localMaxKeys {
			// Drop expired entries first; if still full, clear to bound memory.
			for k, w := range l.local {
				if !now.Before(w.windowEnd) {
					delete(l.local, k)
				}
			}
			if len(l.local) >= localMaxKeys {
				l.local = make(map[string]localWindow, localMaxKeys/4)
			}
		}
		l.local[key] = localWindow{count: 1, windowEnd: now.Add(window)}
		return true, 0
	}

	e.count++
	l.local[key] = e
	if e.count > int64(limit) {
		return false, e.windowEnd.Sub(now)
	}
	return true, 0
}
