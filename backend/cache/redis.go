package cache

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

// DefaultSoftTTL is how long a cached value is served without revalidating
// against GitHub. Override with CACHE_TTL_SECONDS. Kept aligned with the
// frontend's Next.js revalidate window so warm release pages rarely force
// a GitHub round-trip on the request path.
const DefaultSoftTTL = 1 * time.Hour

// SearchSoftTTL is longer than DefaultSoftTTL — search results change slowly
// and GitHub's Search API is both slower and tighter-quota'd than core REST.
const SearchSoftTTL = 2 * time.Hour

// HardTTL is how long an entry (and its ETag) survives in Redis after it
// goes stale. Keeping it well beyond SoftTTL means revalidation can keep
// happening cheaply via conditional requests (which don't count against
// GitHub's rate limit) instead of falling back to a full, rate-limited fetch.
const HardTTL = 24 * time.Hour

// redisPause is how long Redis is skipped after a network failure. A dead or
// deleted Redis then costs one failed call per pause, not every call.
const redisPause = 30 * time.Second

// fetchTimeout bounds a cold fetch, which no longer ends with its caller.
const fetchTimeout = 15 * time.Second

type Cache struct {
	client    *redis.Client
	softTTL   time.Duration
	hardTTL   time.Duration
	sf        singleflight.Group
	l1        *l1Cache
	searchL1  *l1Cache
	downUntil atomic.Int64 // unix nanos; Redis is skipped until then
	failureMemory
}

func New() *Cache {
	softTTL := DefaultSoftTTL
	if v := os.Getenv("CACHE_TTL_SECONDS"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			softTTL = time.Duration(secs) * time.Second
		} else {
			fmt.Fprintf(os.Stderr, "warning: invalid CACHE_TTL_SECONDS=%q, using default %s\n", v, DefaultSoftTTL)
		}
	}

	redisURL := firstEnv("REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL")
	if redisURL == "" {
		// L1 still works without Redis so local /dl repeats stay warm.
		return &Cache{softTTL: softTTL, hardTTL: HardTTL, l1: newL1(l1MaxEntries), searchL1: newL1(searchL1MaxEntries)}
	}

	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: invalid Redis URL, caching disabled: %v\n", err)
		return &Cache{softTTL: softTTL, hardTTL: HardTTL, l1: newL1(l1MaxEntries), searchL1: newL1(searchL1MaxEntries)}
	}
	opt.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	// Bound socket I/O, TLS handshakes and retries by the caller's deadline.
	opt.ContextTimeoutEnabled = true
	opt.Dialer = (&tls.Dialer{Config: opt.TLSConfig}).DialContext
	// One dial per attempt: the default 5 dial retries turned each command
	// against a dead host into seconds of waiting. Command retries remain.
	opt.DialerRetries = 1

	return &Cache{
		client:   redis.NewClient(opt),
		softTTL:  softTTL,
		hardTTL:  HardTTL,
		l1:       newL1(l1MaxEntries),
		searchL1: newL1(searchL1MaxEntries),
	}
}

// RedisConfigured reports whether a Redis client was built from env
// (REDIS_URL / KV_URL / UPSTASH_REDIS_URL). It does not ping Redis.
func (c *Cache) RedisConfigured() bool {
	return c != nil && c.client != nil
}

// redisUp reports whether Redis is configured and not paused by a recent failure.
func (c *Cache) redisUp() bool {
	return c.client != nil && time.Now().UnixNano() >= c.downUntil.Load()
}

// noteRedisErr pauses Redis after a network error, so the cache acts like
// L1-only instead of paying dial retries on every call. A caller's own
// deadline or cancellation does not count as Redis being down.
func (c *Cache) noteRedisErr(ctx context.Context, err error) {
	var opErr *net.OpError
	if ctx.Err() == nil && errors.As(err, &opErr) {
		c.downUntil.Store(time.Now().Add(redisPause).UnixNano())
	}
}

// firstEnv returns the first non-empty environment variable among keys.
// Vercel Marketplace Upstash injects REDIS_URL / KV_URL; UPSTASH_REDIS_URL
// remains supported for older manual setups.
func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// ReleaseKey, ReleaseTagKey, ReleasesKey, ReadmeKey and DescriptionKey build
// the cache keys used by FetchCached for each resource type. GitHub names
// ignore case, so keys use lowercase names; tags keep their case.
func ReleaseKey(owner, repo string) string {
	return "release:" + repoKey(owner, repo)
}

// ReleaseTagKey separates the tag with "/", which a repo name cannot contain.
func ReleaseTagKey(owner, repo, tag string) string {
	return "release:" + repoKey(owner, repo) + "/" + tag
}

func ReleasesKey(owner, repo string) string {
	return "releases:" + repoKey(owner, repo)
}

func ReadmeKey(owner, repo string) string {
	return "readme:" + repoKey(owner, repo)
}

func DescriptionKey(owner, repo string) string {
	// v2: include stars in the cached payload.
	return "description:v2:" + repoKey(owner, repo)
}

func repoKey(owner, repo string) string {
	return LowerName(owner) + "/" + LowerName(repo)
}

// LowerName folds the case of an owner or repo name. Only A-Z change: Unicode
// folding would turn other characters, such as the Kelvin sign, into ASCII ones.
func LowerName(name string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)
}

// SearchKey builds the cache key for a normalized GitHub repo search query.
// Bump the version prefix when search query / ranking semantics change so
// stale entries (e.g. empty hits from a bad query shape) are not reused.
func SearchKey(query string) string {
	return fmt.Sprintf("search:v9:%s", query)
}

// entry is what's actually persisted in Redis: the value, the ETag GitHub
// returned for it (used for conditional revalidation), and when it was last
// confirmed fresh.
type entry[T any] struct {
	Value    T         `json:"value"`
	ETag     string    `json:"etag"`
	CachedAt time.Time `json:"cached_at"`
}

// ConditionalFetch performs a conditional GET against GitHub. It should send
// `etag` as If-None-Match when non-empty. notModified=true means the origin
// returned 304 — the caller's existing cached value is still current.
type ConditionalFetch[T any] func(ctx context.Context, etag string) (value T, newETag string, notModified bool, err error)

// FetchCached is FetchCachedWithTTL using the cache's default soft TTL.
func FetchCached[T any](ctx context.Context, c *Cache, key string, fetch ConditionalFetch[T]) (T, error) {
	return FetchCachedWithTTL(ctx, c, key, c.softTTL, fetch)
}

// FetchCachedWithTTL returns the cached value for key, transparently revalidating
// with `fetch` once softTTL has elapsed.
//
//   - Fresh cache (within softTTL): returned immediately, no network call.
//   - Stale cache: returned immediately (stale-while-revalidate). A background
//     goroutine revalidates via a conditional request; a 304 extends freshness
//     for free (doesn't count against GitHub's rate limit). Concurrent
//     revalidations for the same key are coalesced via singleflight. A failed
//     revalidation pauses the next one.
//   - No cache entry: a normal fetch populates the cache with the returned
//     value and ETag (blocking; coalesced via singleflight). The fetch is
//     detached: a caller whose ctx ends returns at once, the others still get
//     the value. A recent not-found answer is returned without a fetch.
func FetchCachedWithTTL[T any](ctx context.Context, c *Cache, key string, softTTL time.Duration, fetch ConditionalFetch[T]) (T, error) {
	var zero T

	existing, err := getEntry[T](ctx, c, key)
	if err != nil {
		log.Printf("cache read error (%s): %v", key, err)
	}

	if existing != nil && time.Since(existing.CachedAt) < softTTL {
		return existing.Value, nil
	}

	// Soft TTL elapsed but we still have a value: serve it and refresh off the
	// request path so callers never wait on GitHub when the cache is warm.
	if existing != nil {
		if !c.RecentlyFailed(key) {
			go revalidateInBackground(c, key, *existing, fetch)
		}
		return existing.Value, nil
	}
	if err := c.recentNotFound(key); err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err // Nobody waits for this value.
	}

	done := c.sf.DoChan(key, func() (interface{}, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
		defer cancel()
		return loadAndStore(fetchCtx, c, key, "", nil, fetch)
	})
	select {
	case res := <-done:
		if res.Err != nil {
			return zero, res.Err
		}
		return res.Val.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// GetCached returns a value still held in L1/Redis (fresh or stale) without
// hitting the origin. Used for search prefix reuse.
func GetCached[T any](ctx context.Context, c *Cache, key string) (T, bool) {
	var zero T
	existing, err := getEntry[T](ctx, c, key)
	if err != nil || existing == nil {
		return zero, false
	}
	return existing.Value, true
}

// StoreCached replaces a value in L1 and Redis and renews its hard TTL.
func StoreCached[T any](ctx context.Context, c *Cache, key string, value T) error {
	return setEntry(ctx, c, key, entry[T]{Value: value, CachedAt: time.Now()})
}

// revalidateInBackground refreshes a stale entry without blocking the caller.
// Uses a detached timeout context because the request context is canceled when
// the HTTP handler returns. Kept short (5s) so Fluid/container instances aren't
// pinned by slow GitHub revalidations after the response has already gone out.
func revalidateInBackground[T any](c *Cache, key string, existing entry[T], fetch ConditionalFetch[T]) {
	_, _, _ = c.sf.Do(key, func() (interface{}, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		value, err := loadAndStore(ctx, c, key, existing.ETag, &existing, fetch)
		if err != nil {
			// Keep serving the stale value we already returned to callers.
			log.Printf("background revalidation failed for %s: %v", key, err)
			return nil, err
		}
		return value, nil
	})
}

// loadAndStore runs fetch and persists the result. When notModified is true,
// existing must be non-nil — its value/ETag are retained and CachedAt is bumped.
// It runs outside gin's recovery, so a panic in fetch becomes an error here.
func loadAndStore[T any](
	ctx context.Context,
	c *Cache,
	key string,
	etag string,
	existing *entry[T],
	fetch ConditionalFetch[T],
) (result T, err error) {
	var zero T
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic while fetching %s: %v\n%s", key, p, debug.Stack())
			result, err = zero, fmt.Errorf("panic while fetching %s: %v", key, p)
		}
		c.noteFetch(key, err)
	}()
	value, newETag, notModified, ferr := fetch(ctx, etag)
	if ferr != nil {
		return zero, ferr
	}

	next := entry[T]{CachedAt: time.Now()}
	if notModified {
		if existing == nil {
			return zero, fmt.Errorf("origin reported not-modified but no cached value exists for %s", key)
		}
		next.Value = existing.Value
		next.ETag = existing.ETag
	} else {
		next.Value = value
		next.ETag = newETag
	}

	if setErr := setEntry(ctx, c, key, next); setErr != nil {
		log.Printf("cache write error (%s): %v", key, setErr)
	}
	return next.Value, nil
}

// l1For returns the in-process LRU for key, isolating small search entries
// from large release/README payloads.
func (c *Cache) l1For(key string) *l1Cache {
	if strings.HasPrefix(key, "search:") && c.searchL1 != nil {
		return c.searchL1
	}
	return c.l1
}

// Invalidate deletes the cached entry for key and any remembered failure. The
// next FetchCached call for key is a full cache miss (no ETag to revalidate
// against) and re-fetches from origin.
func (c *Cache) Invalidate(ctx context.Context, key string) error {
	c.noteFetch(key, nil)
	if l1 := c.l1For(key); l1 != nil {
		l1.delete(key)
	}
	if !c.redisUp() {
		return nil
	}
	err := c.client.Del(ctx, key).Err()
	c.noteRedisErr(ctx, err)
	return err
}

// getEntry reads L1, then Redis. L1 has no expiry of its own, so entries past
// the hard TTL are dropped here.
func getEntry[T any](ctx context.Context, c *Cache, key string) (*entry[T], error) {
	l1 := c.l1For(key)
	if l1 != nil {
		if data, ok := l1.get(key); ok {
			var e entry[T]
			if err := json.Unmarshal(data, &e); err == nil && time.Since(e.CachedAt) < c.hardTTL {
				return &e, nil
			}
			// Corrupt or expired L1 entry — drop it and fall through to Redis.
			l1.delete(key)
		}
	}

	if !c.redisUp() {
		return nil, nil
	}

	data, err := c.client.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		c.noteRedisErr(ctx, err)
		return nil, err
	}

	var e entry[T]
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	if l1 != nil {
		l1.set(key, data)
	}
	return &e, nil
}

func setEntry[T any](ctx context.Context, c *Cache, key string, e entry[T]) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if l1 := c.l1For(key); l1 != nil {
		l1.set(key, data)
	}
	if !c.redisUp() {
		return nil
	}
	err = c.client.Set(ctx, key, data, c.hardTTL).Err()
	c.noteRedisErr(ctx, err)
	return err
}
