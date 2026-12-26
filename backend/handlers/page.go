package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/gin-gonic/gin"
)

type PageHandler struct {
	redirect *RedirectHandler
	gh       *github.Client
	cache    *cache.Cache
}

func NewPageHandler(r *RedirectHandler, gh *github.Client, c *cache.Cache) *PageHandler {
	return &PageHandler{redirect: r, gh: gh, cache: c}
}

func (h *PageHandler) Handle(c *gin.Context) {
	h.handle(c, c.Param("owner"), c.Param("repo"), "")
}

// HandleVersioned serves /api/release/:owner/:repo/:version — metadata for a specific tag.
func (h *PageHandler) HandleVersioned(c *gin.Context) {
	h.handle(c, c.Param("owner"), c.Param("repo"), versionParam(c))
}

// HandleRepoMeta serves non-critical repo decoration separately from the
// release payload so the download CTA does not wait on GitHub's repo endpoint.
func (h *PageHandler) HandleRepoMeta(c *gin.Context) {
	owner := c.Param("owner")
	repo := c.Param("repo")
	refresh := cacheRefreshRequested(c)
	if refresh {
		_ = h.cache.Invalidate(c.Request.Context(), cache.DescriptionKey(owner, repo))
	}
	meta, err := h.redirect.getRepoMeta(c.Request.Context(), owner, repo)
	if err != nil {
		c.JSON(httpStatusFromError(err), gin.H{"error": publicErrorMessage(err)})
		return
	}
	if refresh {
		c.Header("Cache-Control", "private, no-store")
	} else {
		setPublicDataCacheControl(c)
	}
	c.JSON(http.StatusOK, meta)
}

// HandleREADME serves /api/readme/:owner/:repo — bounded README content for
// install-command extraction and the About section. Kept off the critical
// /api/release path so the download CTA can paint without waiting on it.
func (h *PageHandler) HandleREADME(c *gin.Context) {
	owner := c.Param("owner")
	repo := c.Param("repo")
	if cacheRefreshRequested(c) {
		_ = h.cache.Invalidate(c.Request.Context(), cache.ReadmeKey(owner, repo))
	}
	readme, err := h.getREADME(c, owner, repo)
	if err != nil {
		log.Printf("readme fetch error for %s/%s: %v", owner, repo, err)
		c.JSON(httpStatusFromError(err), gin.H{"error": publicErrorMessage(err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"readme": readme})
}

func (h *PageHandler) handle(c *gin.Context, owner, repo, version string) {
	// Cache bust is gated on CACHE_REFRESH_SECRET so unauthenticated
	// ?refresh=1 can't force GitHub re-fetches. When the secret is unset,
	// refresh is ignored (no public escape hatch).
	refresh := cacheRefreshRequested(c)
	if refresh {
		key := cache.ReleaseKey(owner, repo)
		if version != "" {
			key = cache.ReleaseTagKey(owner, repo, version)
			// A missing tag also uses the repo lookup, to find the reason.
			_ = h.cache.Invalidate(c.Request.Context(), cache.DescriptionKey(owner, repo))
		}
		_ = h.cache.Invalidate(c.Request.Context(), key)
		_ = h.cache.Invalidate(c.Request.Context(), cache.ReleasesKey(owner, repo))
	}

	// Repo metadata, the version list, and README are all separate non-critical
	// responses. Only a missing tag needs repo metadata here.
	release, err := h.redirect.getRelease(c, owner, repo, version)
	if err != nil {
		log.Printf("page: error fetching release %q for %s/%s: %v", version, owner, repo, err)
		status := httpStatusFromError(err)
		body := gin.H{"error": publicErrorMessage(err)}
		if status == http.StatusNotFound && h.repoExists(c.Request.Context(), owner, repo, version, err) {
			body["reason"] = "no_releases"
		}
		c.JSON(status, body)
		return
	}

	if refresh {
		c.Header("Cache-Control", "private, no-store")
	} else {
		setPublicDataCacheControl(c)
	}
	payload := gin.H{
		"owner":        owner,
		"repo":         repo,
		"tag_name":     release.TagName,
		"name":         release.Name,
		"body":         release.Body,
		"published_at": release.PublishedAt,
		"html_url":     release.HTMLURL,
		"prerelease":   release.Prerelease,
		"assets":       release.Assets,
	}
	// Rule-only mode can precompute target picks. Jev uses /api/link with real
	// visitor context, so here it only warms the visitor-independent part.
	h.redirect.warmPick(c.Request.Context(), owner, repo, release.Assets)
	if picks := h.redirect.buildPicks(c.Request.Context(), owner, repo, release.Assets); picks != nil {
		payload["picks"] = picks
	}
	c.JSON(http.StatusOK, payload)
}

// repoExists tells a repo without the wanted release from a missing repo. The
// latest-release lookup already knows the answer; a tag lookup must ask.
func (h *PageHandler) repoExists(ctx context.Context, owner, repo, version string, releaseErr error) bool {
	if version == "" {
		var apiErr *github.APIError
		return errors.As(releaseErr, &apiErr) && apiErr.NoReleases
	}
	_, err := h.redirect.getRepoMeta(ctx, owner, repo)
	return err == nil
}

// cacheRefreshRequested is deliberately private/no-store: an authorized
// refresh must reach the origin and must not place its secret query in edge cache.
func cacheRefreshRequested(c *gin.Context) bool {
	secret := os.Getenv("CACHE_REFRESH_SECRET")
	return secret != "" && c.Query("refresh") == secret
}

// repoMeta is the subset of repo metadata cached for the page/OG-image
// response: description, stars, and owner avatar.
type repoMeta struct {
	Description string `json:"description"`
	AvatarURL   string `json:"avatar_url"`
	Stars       int    `json:"stars"`
}

func (h *PageHandler) getREADME(c *gin.Context, owner, repo string) (string, error) {
	key := cache.ReadmeKey(owner, repo)
	return cache.FetchCached(c.Request.Context(), h.cache, key, func(ctx context.Context, etag string) (string, string, bool, error) {
		return h.gh.GetREADME(ctx, owner, repo, etag)
	})
}
