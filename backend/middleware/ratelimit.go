package middleware

import (
	"crypto/subtle"
	"math"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/argval/yatko/ratelimit"
	"github.com/gin-gonic/gin"
)

const (
	// internalSecretHeader proves that a call comes from our frontend service.
	// Vercel documents no header or host that a public client cannot send.
	internalSecretHeader = "X-Yatko-Internal-Secret"
	// clientIPHeader names the visitor behind an internal call. It is ignored
	// on any call without the secret, because public clients can send it too.
	clientIPHeader = "X-Yatko-Client-IP"
	// internalLimit is the shared budget for internal calls without a visitor IP
	// (page renders). They arrive from one address, so they share one counter.
	internalLimit = 600
	// internalKey marks a proven internal call in the gin context, which
	// clients cannot write to.
	internalKey = "yatko.internal"
)

// Rule defines one per-client rate-limit bucket enforced by RateLimitAll.
type Rule struct {
	KeyPrefix string
	Limit     int
	Window    time.Duration
}

// RateLimit throttles requests per client IP to limit requests per window,
// returning 429 with a Retry-After header once exceeded. Without a working
// Redis the limiter counts in in-process windows (see ratelimit.Limiter.Allow).
func RateLimit(l *ratelimit.Limiter, limit int, window time.Duration) gin.HandlerFunc {
	return RateLimitAll(l, Rule{Limit: limit, Window: window})
}

// RateLimitPrefixed is like RateLimit but namespaces the Redis key so a
// tighter per-endpoint budget (e.g. /api/search) can coexist with the global
// per-IP limit without sharing the same counter.
func RateLimitPrefixed(l *ratelimit.Limiter, keyPrefix string, limit int, window time.Duration) gin.HandlerFunc {
	return RateLimitAll(l, Rule{KeyPrefix: keyPrefix, Limit: limit, Window: window})
}

// RateLimitAll checks several rate-limit rules in one Redis round-trip while
// applying the same internal-caller identity rules as RateLimit.
func RateLimitAll(l *ratelimit.Limiter, rules ...Rule) gin.HandlerFunc {
	secret := os.Getenv("INTERNAL_API_SECRET")
	return func(ctx *gin.Context) {
		baseClient := ctx.ClientIP()
		internal := isInternal(ctx, secret)
		var visitor string
		if internal {
			if addr, err := netip.ParseAddr(ctx.GetHeader(clientIPHeader)); err == nil {
				visitor = addr.Unmap().String()
			}
		}

		budgets := make([]ratelimit.Budget, len(rules))
		for i, r := range rules {
			client, limit := baseClient, r.Limit
			if internal {
				if visitor != "" {
					client = visitor
				} else if r.KeyPrefix == "" {
					client, limit = "internal", max(limit, internalLimit)
				}
			}
			budgets[i] = ratelimit.Budget{
				Key:    r.KeyPrefix + client,
				Limit:  limit,
				Window: r.Window,
			}
		}

		allowed, retryAfter, err := l.AllowAll(ctx.Request.Context(), budgets)
		if err != nil {
			ctx.Next()
			return
		}
		if !allowed {
			ctx.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(retryAfter.Seconds())))))
			ctx.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded, try again later"})
			return
		}
		ctx.Next()
	}
}

// isInternal reports whether the caller knows the shared secret. Without a
// configured secret every caller is public. It removes the header, because gin's
// recovery can log request headers, and keeps the result for the next limiter.
func isInternal(ctx *gin.Context, secret string) bool {
	sent := ctx.GetHeader(internalSecretHeader)
	ctx.Request.Header.Del(internalSecretHeader)
	if secret != "" && subtle.ConstantTimeCompare([]byte(sent), []byte(secret)) == 1 {
		ctx.Set(internalKey, true)
	}
	return ctx.GetBool(internalKey)
}
