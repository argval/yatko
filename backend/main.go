package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/argval/yatko/artifactscan"
	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/argval/yatko/handlers"
	"github.com/argval/yatko/jev"
	"github.com/argval/yatko/middleware"
	"github.com/argval/yatko/ratelimit"
	"github.com/argval/yatko/search"
	"github.com/gin-gonic/gin"
)

// defaultRateLimitRPM is the per-IP request budget per minute, overridable
// via RATE_LIMIT_RPM. Uses process-local limiting without Redis; prod should
// set a Redis URL so limits are shared across instances.
const defaultRateLimitRPM = 120

// defaultSearchRateLimitRPM caps /api/search below GitHub's ~30/min Search
// quota so one IP cannot drain the shared token. Overridable via
// SEARCH_RATE_LIMIT_RPM. Stacked on top of the global RATE_LIMIT_RPM.
const defaultSearchRateLimitRPM = 20

func main() {
	ghClient := github.NewClient()
	redisCache := cache.New()
	limiter := ratelimit.New()

	redirectHandler := handlers.NewRedirectHandler(ghClient, redisCache)
	scanStore, closeScanStore, err := artifactscan.OpenFromEnv(github.DeepInspectorVersion)
	if err != nil {
		log.Fatalf("artifact scan configuration: %v", err)
	}
	defer closeScanStore()
	redirectHandler.ScanStore = scanStore
	// Jev is the primary asset decider whenever a TypeSafe key is set; the rule
	// picker answers when Jev errors, is slow, or JEV_PRIMARY=0.
	if jc := jev.NewClientFromEnv(); jc != nil && os.Getenv("JEV_PRIMARY") != "0" {
		jc.Cache = redisCache // share Describe results across instances
		redirectHandler.Primary = &jev.Primary{Client: jc, Cache: redisCache}
		log.Printf("jev primary decider enabled model=%s", jc.ModelName())
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("yatko backend starting on :%s", port)
	if err := newServer(":"+port, newRouter(ghClient, redisCache, limiter, redirectHandler)).ListenAndServe(); err != nil {
		log.Fatalf("server failed: %v", err)
	}
}

// newServer bounds slow and idle connections. It sets no WriteTimeout, because
// a cold /dl may need many seconds before it can answer.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: middleware.HeadAsGet(handler), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
}

// newRouter wires every route. Gin runs in release mode unless GIN_MODE is set.
func newRouter(ghClient *github.Client, redisCache *cache.Cache, limiter *ratelimit.Limiter, redirectHandler *handlers.RedirectHandler) *gin.Engine {
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	pageHandler := handlers.NewPageHandler(redirectHandler, ghClient, redisCache)
	linkHandler := handlers.NewLinkHandler(redirectHandler)
	releasesHandler := handlers.NewReleasesHandler(ghClient, redisCache)
	searchHandler := handlers.NewSearchHandler(search.NewAutocomplete(ghClient, redisCache))

	r := gin.Default()

	// X-Forwarded-For is set by Vercel's edge to the real client IP and
	// can't be spoofed by clients - Vercel overwrites any client-supplied
	// value. https://vercel.com/docs/headers/request-headers#x-forwarded-for
	r.TrustedPlatform = "X-Forwarded-For"
	// Belt and suspenders: if that header is ever absent, fall back to the
	// raw socket address instead of Gin's default (trust X-Forwarded-For from
	// anyone), which would let a client spoof its own rate-limit identity.
	_ = r.SetTrustedProxies(nil)
	r.NoRoute(handlers.NotFound)

	// Frontend and backend are Vercel services sharing one origin, so only
	// same-origin requests ever reach this API - no CORS policy needed.

	rateLimitRPM := defaultRateLimitRPM
	if v := os.Getenv("RATE_LIMIT_RPM"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			rateLimitRPM = n
		} else {
			fmt.Fprintf(os.Stderr, "warning: invalid RATE_LIMIT_RPM=%q, using default %d\n", v, defaultRateLimitRPM)
		}
	}

	searchRateLimitRPM := defaultSearchRateLimitRPM
	if v := os.Getenv("SEARCH_RATE_LIMIT_RPM"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			searchRateLimitRPM = n
		} else {
			fmt.Fprintf(os.Stderr, "warning: invalid SEARCH_RATE_LIMIT_RPM=%q, using default %d\n", v, defaultSearchRateLimitRPM)
		}
	}

	// Rate-limited routes only - /health is exempt so hosting-platform
	// probes (which hit it frequently from an internal IP) are never throttled.
	limited := r.Group("/")
	limited.Use(middleware.RateLimit(limiter, rateLimitRPM, time.Minute))
	// *version is a catch-all because tags may contain "/" (kustomize/v5.8.3) and
	// gin matches the decoded path. An empty version means the latest release.
	limited.GET("/dl/:owner/:repo", redirectHandler.Handle)
	limited.GET("/dl/:owner/:repo/*version", redirectHandler.HandleVersioned)
	limited.GET("/code/:owner/:repo", handlers.HandleCode)
	limited.GET("/api/release/:owner/:repo", pageHandler.Handle)
	limited.GET("/api/link/:owner/:repo", linkHandler.Handle)
	limited.GET("/api/link/:owner/:repo/*version", linkHandler.HandleVersioned)
	limited.GET("/api/release/:owner/:repo/*version", pageHandler.HandleVersioned)
	limited.GET("/api/repo/:owner/:repo", pageHandler.HandleRepoMeta)
	limited.GET("/api/readme/:owner/:repo", pageHandler.HandleREADME)
	limited.GET("/api/releases/:owner/:repo", releasesHandler.Handle)

	// Check both the global per-IP budget and the tighter search budget in one
	// Redis pipeline round-trip instead of stacking two rate-limit middlewares.
	r.GET("/api/search",
		middleware.RateLimitAll(limiter,
			middleware.Rule{Limit: rateLimitRPM, Window: time.Minute},
			middleware.Rule{KeyPrefix: "search:", Limit: searchRateLimitRPM, Window: time.Minute},
		),
		searchHandler.Handle,
	)

	r.GET("/health", func(c *gin.Context) {
		redisStatus := "missing"
		if redisCache.RedisConfigured() {
			redisStatus = "configured"
		}
		// Always 200 so platform probes stay healthy; body carries detail.
		c.JSON(200, gin.H{
			"status":       "ok",
			"redis":        redisStatus,
			"rate_limit":   limiter.Backend(),
			"github":       ghClient.Budget(),
			"github_token": ghClient.HasToken(),
		})
	})

	return r
}
