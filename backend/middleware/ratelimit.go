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
)

// RateLimit throttles requests per client IP to limit requests per window,
// returning 429 with a Retry-After header once exceeded. No-ops when the
// limiter has no Redis configured; Redis errors fall back to an in-process
// window inside ratelimit.Limiter.Allow.
func RateLimit(l *ratelimit.Limiter, limit int, window time.Duration) gin.HandlerFunc {
	return rateLimit(l, "", limit, window)
}

// RateLimitPrefixed is like RateLimit but namespaces the Redis key so a
// tighter per-endpoint budget (e.g. /api/search) can coexist with the global
// per-IP limit without sharing the same counter.
func RateLimitPrefixed(l *ratelimit.Limiter, keyPrefix string, limit int, window time.Duration) gin.HandlerFunc {
	return rateLimit(l, keyPrefix, limit, window)
}

func rateLimit(l *ratelimit.Limiter, keyPrefix string, limit int, window time.Duration) gin.HandlerFunc {
	secret := os.Getenv("INTERNAL_API_SECRET")
	return func(ctx *gin.Context) {
		client, limit := ctx.ClientIP(), limit
		if isInternal(ctx, secret) {
			if visitor, err := netip.ParseAddr(ctx.GetHeader(clientIPHeader)); err == nil {
				client = visitor.Unmap().String()
			} else if keyPrefix == "" {
				client, limit = "internal", max(limit, internalLimit)
			}
		}
		allowed, retryAfter, err := l.Allow(ctx.Request.Context(), keyPrefix+client, limit, window)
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
// configured secret every caller is public.
func isInternal(ctx *gin.Context, secret string) bool {
	return secret != "" && subtle.ConstantTimeCompare([]byte(ctx.GetHeader(internalSecretHeader)), []byte(secret)) == 1
}
