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

// RateLimit throttles requests per client IP to limit requests per window,
// returning 429 with a Retry-After header once exceeded. Without a working
// Redis the limiter counts in in-process windows (see ratelimit.Limiter.Allow).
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
