package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/argval/yatko/ratelimit"
	"github.com/gin-gonic/gin"
)

const testSecret = "s3cret"

// limitedRouter allows 2 requests per IP on / and 1 on /search.
func limitedRouter(t *testing.T, secret string, window time.Duration) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("INTERNAL_API_SECRET", secret)
	l := ratelimit.New()
	r := gin.New()
	r.TrustedPlatform = "X-Forwarded-For"
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	r.GET("/", RateLimit(l, 2, window), ok)
	r.GET("/search", RateLimitPrefixed(l, "search:", 1, window), ok)
	return r
}

func send(r http.Handler, path, ip, secret, visitor string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range map[string]string{"X-Forwarded-For": ip, "X-Yatko-Internal-Secret": secret, "X-Yatko-Client-IP": visitor} {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// Each visitor behind the frontend service gets a budget of their own, and it
// is the same budget as when the visitor calls the backend directly.
func TestInternalCallsCountPerVisitor(t *testing.T) {
	r := limitedRouter(t, testSecret, time.Minute)
	for _, visitor := range []string{"203.0.113.1", "203.0.113.2", "2001:db8::1"} {
		if w := send(r, "/search", "10.0.0.1", testSecret, visitor); w.Code != http.StatusOK {
			t.Fatalf("visitor %s = %d, want own budget", visitor, w.Code)
		}
	}
	if w := send(r, "/search", "10.0.0.1", testSecret, "203.0.113.1"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second search of one visitor = %d", w.Code)
	}
	if w := send(r, "/search", "203.0.113.2", "", ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("direct search did not share the visitor's budget: %d", w.Code)
	}
}

// Without the right secret, the visitor header is ignored. This is also the
// behaviour when the server has no secret, whatever the caller sends.
func TestPublicCallersCannotChooseTheirIdentity(t *testing.T) {
	for name, tc := range map[string]struct{ configured, sent string }{
		"no secret sent": {testSecret, ""}, "wrong secret": {testSecret, "guess"},
		"not configured": {"", ""}, "not configured, secret sent": {"", testSecret},
	} {
		t.Run(name, func(t *testing.T) {
			r := limitedRouter(t, tc.configured, time.Minute)
			send(r, "/search", "198.51.100.7", tc.sent, "203.0.113.1")
			if w := send(r, "/search", "198.51.100.7", tc.sent, "203.0.113.2"); w.Code != http.StatusTooManyRequests {
				t.Fatalf("spoofed visitor got a new budget: %d", w.Code)
			}
			for range 2 {
				send(r, "/", "198.51.100.7", tc.sent, "")
			}
			if w := send(r, "/", "198.51.100.7", tc.sent, ""); w.Code != http.StatusTooManyRequests {
				t.Fatalf("public caller got the internal budget: %d", w.Code)
			}
		})
	}
}

// Page renders have no visitor IP and share one larger budget. Search has no
// such budget, and a malformed visitor IP counts as missing.
func TestInternalCallsWithoutVisitorShareLargerBudget(t *testing.T) {
	r := limitedRouter(t, testSecret, time.Minute)
	for i := range internalLimit {
		if w := send(r, "/", "10.0.0."+strconv.Itoa(i%250), testSecret, ""); w.Code != http.StatusOK {
			t.Fatalf("page render %d = %d", i+1, w.Code)
		}
	}
	if w := send(r, "/", "10.0.0.1", testSecret, "not-an-ip"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("render over the shared budget = %d", w.Code)
	}
	send(r, "/search", "10.0.0.1", testSecret, "")
	if w := send(r, "/search", "10.0.0.1", testSecret, ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("search without a visitor got a larger budget: %d", w.Code)
	}
}

// A client told to retry after 0 seconds retries at once and is blocked again.
func TestRetryAfterIsNeverZero(t *testing.T) {
	r := limitedRouter(t, "", 900*time.Millisecond)
	send(r, "/search", "198.51.100.7", "", "")
	w := send(r, "/search", "198.51.100.7", "", "")
	if got := w.Header().Get("Retry-After"); w.Code != http.StatusTooManyRequests || got != "1" {
		t.Fatalf("status %d, Retry-After %q; want 429 and 1", w.Code, got)
	}
}

// Gin prints request headers when a handler panics, so the secret must be gone
// by then. The second limiter on a route must still know the call is internal.
func TestSecretIsRemovedAfterTheCheck(t *testing.T) {
	r := limitedRouter(t, testSecret, time.Minute)
	l := ratelimit.New()
	var leaked string
	r.GET("/both", RateLimit(l, 100, time.Minute), RateLimitPrefixed(l, "search:", 1, time.Minute), func(c *gin.Context) {
		leaked = c.GetHeader("X-Yatko-Internal-Secret")
	})
	for _, visitor := range []string{"203.0.113.1", "203.0.113.2"} {
		if w := send(r, "/both", "10.0.0.1", testSecret, visitor); w.Code != http.StatusOK || leaked != "" {
			t.Fatalf("visitor %s = %d, header after the check = %q", visitor, w.Code, leaked)
		}
	}
	if send(r, "/both", "10.0.0.2", "guess", "203.0.113.3"); leaked != "" {
		t.Fatalf("wrong secret stayed in the request: %q", leaked)
	}
}

func TestRateLimitAll_CombinesGlobalAndSearchBudgets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, k := range []string{"REDIS_URL", "KV_URL", "UPSTASH_REDIS_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("INTERNAL_API_SECRET", testSecret)
	l := ratelimit.New()
	r := gin.New()
	r.TrustedPlatform = "X-Forwarded-For"
	var leaked string
	r.GET("/search", RateLimitAll(l,
		Rule{Limit: 3, Window: time.Minute},
		Rule{KeyPrefix: "search:", Limit: 2, Window: time.Minute},
	), func(c *gin.Context) {
		leaked = c.GetHeader("X-Yatko-Internal-Secret")
		c.Status(http.StatusOK)
	})

	for i := range 2 {
		w := send(r, "/search", "10.0.0.1", testSecret, "203.0.113.9")
		if w.Code != http.StatusOK || leaked != "" {
			t.Fatalf("call %d = %d, leaked=%q", i+1, w.Code, leaked)
		}
	}
	if w := send(r, "/search", "10.0.0.1", testSecret, "203.0.113.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd search for same visitor = %d, want 429", w.Code)
	}
	if w := send(r, "/search", "10.0.0.1", testSecret, "203.0.113.10"); w.Code != http.StatusOK {
		t.Fatalf("different visitor = %d, want 200", w.Code)
	}
}
