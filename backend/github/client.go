package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// APIError is returned when the GitHub API responds with a non-200 status.
// Handlers inspect it to forward the appropriate HTTP status to the client.
type APIError struct {
	StatusCode int
	Message    string
	NoReleases bool // a 404 for a repo that exists but has published nothing
}

func (e *APIError) Error() string { return e.Message }

// NotFound tells the cache that it may briefly remember this answer.
func (e *APIError) NotFound() bool { return e.StatusCode == http.StatusNotFound }

type Asset struct {
	ID                 int64             `json:"id,omitempty"`
	Name               string            `json:"name"`
	Label              string            `json:"label,omitempty"`
	State              string            `json:"state,omitempty"`
	Digest             string            `json:"digest,omitempty"`
	UpdatedAt          string            `json:"updated_at,omitempty"`
	BrowserDownloadURL string            `json:"browser_download_url"`
	Size               int64             `json:"size"`
	ContentType        string            `json:"content_type"`
	DownloadCount      int64             `json:"download_count"`
	Artifact           *ArtifactMetadata `json:"artifact,omitempty"`
}

type Release struct {
	TagName     string  `json:"tag_name"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	PublishedAt string  `json:"published_at"`
	HTMLURL     string  `json:"html_url"`
	Draft       bool    `json:"draft"`
	Prerelease  bool    `json:"prerelease"`
	Assets      []Asset `json:"assets"`
}

// ReleaseSummary is a lightweight release for list endpoints (no assets, no body).
type ReleaseSummary struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// Repo holds the subset of GitHub repo metadata Yatko needs.
type Repo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Stars       int    `json:"stargazers_count"`
	Archived    bool   `json:"archived"`
	Owner       struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"owner"`
}

type authMode uint32

const (
	authPrimary authMode = iota
	authBackup
	authAnonymous
)

type Client struct {
	httpClient  *http.Client
	token       string
	backupToken string
	// Only a GitHub rejection can advance the mode for the life of the client.
	authMode atomic.Uint32
	// remaining is the last-seen X-RateLimit-Remaining value, -1 until the
	// first response tells us. Read/written atomically since handlers hit
	// this concurrently.
	remaining int32
	// resetAt is the Unix timestamp from X-RateLimit-Reset for the current
	// GitHub rate-limit window. 0 until first recorded. Used so checkBudget
	// can recover after a window ends instead of refusing until process restart.
	resetAt int64
	// searchRemaining / searchResetAt track GitHub's separate Search API
	// budget (~30 req/min). Kept distinct from remaining so a low Search
	// remaining cannot trip the core REST reserve of 200.
	searchRemaining int32
	searchResetAt   int64
}

// Budget is a point-in-time snapshot of observed GitHub rate-limit headers.
// Remaining values of -1 mean no response has been recorded yet.
type Budget struct {
	Remaining       int32 `json:"remaining"`
	SearchRemaining int32 `json:"search_remaining"`
	Reset           int64 `json:"reset"`
	SearchReset     int64 `json:"search_reset"`
}

// Budget returns the last-seen core and Search API rate-limit counters.
func (c *Client) Budget() Budget {
	if c == nil {
		return Budget{Remaining: -1, SearchRemaining: -1}
	}
	return Budget{
		Remaining:       atomic.LoadInt32(&c.remaining),
		SearchRemaining: atomic.LoadInt32(&c.searchRemaining),
		Reset:           atomic.LoadInt64(&c.resetAt),
		SearchReset:     atomic.LoadInt64(&c.searchResetAt),
	}
}

// HasToken reports whether either GitHub token was configured.
func (c *Client) HasToken() bool {
	return c != nil && (c.token != "" || c.backupToken != "")
}

const (
	// maxMarkdownBytes bounds release notes and READMEs before they reach the
	// frontend/RSC payload.
	maxMarkdownBytes = 100_000
	// maxAPIResponseSize caps JSON API responses (releases, repo metadata) at 5 MB,
	// generous enough for releases with hundreds of assets.
	maxAPIResponseSize = 5 << 20
	// maxErrorBody caps the error text kept in an APIError, which the cache may
	// remember.
	maxErrorBody = 4 << 10
	// rateLimitReserve is the headroom kept below GitHub's rate limit. Once
	// remaining requests drop below this, new fetches are refused so that
	// repos already in cache.Cache keep serving their last known-good value
	// (via FetchCached's stale-while-error fallback) instead of every repo,
	// hot or cold, racing to fail against an exhausted quota.
	rateLimitReserve = 200
	// GitHub gives unauthenticated callers only 60 core requests per hour.
	anonymousRateLimitReserve = 5
	// searchRateLimitReserve is the headroom kept below GitHub's Search API
	// quota (~30/min authenticated). Once search remaining drops below this,
	// new search fetches are refused so autocomplete fails fast instead of
	// burning the shared token for every visitor.
	searchRateLimitReserve = 5
)

func NewClient() *Client {
	transport := http.DefaultTransport
	// Keep more idle keep-alive connections to api.github.com than Go's
	// default of 2 per host so concurrent searches and release lookups reuse TLS.
	if t, ok := transport.(*http.Transport); ok {
		cloned := t.Clone()
		cloned.MaxIdleConnsPerHost = 32
		transport = cloned
	}
	c := &Client{
		httpClient:      &http.Client{Timeout: 10 * time.Second, Transport: transport},
		token:           os.Getenv("GITHUB_TOKEN"),
		backupToken:     os.Getenv("GITHUB_BACKUP_TOKEN"),
		remaining:       -1,
		searchRemaining: -1,
	}
	if c.backupToken == c.token {
		c.backupToken = ""
	}
	if c.token == "" {
		mode := authAnonymous
		if c.backupToken != "" {
			mode = authBackup
		}
		c.authMode.Store(uint32(mode))
	}
	return c
}

// checkBudget refuses a new request once observed rate-limit headroom is
// below the reserve. Unknown budget (before the first response) is
// treated as fine. Once the X-RateLimit-Reset timestamp has passed, the
// observed budget is cleared so a probe request can refresh it — otherwise
// the guard would stick until process restart (no further responses update
// remaining while every call is refused).
func (c *Client) checkBudget() error {
	reserve := int32(rateLimitReserve)
	if c.tokenFor(authMode(c.authMode.Load())) == "" {
		reserve = anonymousRateLimitReserve
	}
	remaining := atomic.LoadInt32(&c.remaining)
	if remaining < 0 || remaining >= reserve {
		return nil
	}
	if resetAt := atomic.LoadInt64(&c.resetAt); resetAt > 0 && time.Now().Unix() >= resetAt {
		atomic.StoreInt32(&c.remaining, -1)
		atomic.StoreInt64(&c.resetAt, 0)
		return nil
	}
	return &APIError{StatusCode: http.StatusTooManyRequests, Message: "GitHub rate limit nearly exhausted, refusing new request"}
}

func (c *Client) recordRateLimit(h http.Header) {
	if v := h.Get("X-RateLimit-Remaining"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil {
			atomic.StoreInt32(&c.remaining, int32(n))
		}
	}
	if v := h.Get("X-RateLimit-Reset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			atomic.StoreInt64(&c.resetAt, n)
		}
	}
}

// checkSearchBudget mirrors checkBudget for the Search API's separate quota.
func (c *Client) checkSearchBudget() error {
	remaining := atomic.LoadInt32(&c.searchRemaining)
	if remaining < 0 || remaining >= searchRateLimitReserve {
		return nil
	}
	if resetAt := atomic.LoadInt64(&c.searchResetAt); resetAt > 0 && time.Now().Unix() >= resetAt {
		atomic.StoreInt32(&c.searchRemaining, -1)
		atomic.StoreInt64(&c.searchResetAt, 0)
		return nil
	}
	return &APIError{StatusCode: http.StatusTooManyRequests, Message: "GitHub search rate limit nearly exhausted, refusing new request"}
}

func (c *Client) recordSearchRateLimit(h http.Header) {
	if v := h.Get("X-RateLimit-Remaining"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil {
			atomic.StoreInt32(&c.searchRemaining, int32(n))
		}
	}
	if v := h.Get("X-RateLimit-Reset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			atomic.StoreInt64(&c.searchResetAt, n)
		}
	}
}

// tokenFor returns the credential for the selected mode.
func (c *Client) tokenFor(mode authMode) string {
	switch mode {
	case authPrimary:
		return c.token
	case authBackup:
		return c.backupToken
	default:
		return ""
	}
}

// get switches credentials on a 401. Later requests start with the new mode.
func (c *Client) get(ctx context.Context, url, accept, etag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "Yatko/1.0")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	for {
		mode := authMode(c.authMode.Load())
		token := c.tokenFor(mode)
		if token == "" {
			req.Header.Del("Authorization")
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("performing request: %w", err)
		}
		if resp.StatusCode != http.StatusUnauthorized || token == "" {
			return resp, nil
		}
		resp.Body.Close()

		next := authAnonymous
		if mode == authPrimary && c.backupToken != "" {
			next = authBackup
		}
		if c.authMode.CompareAndSwap(uint32(mode), uint32(next)) {
			if next == authBackup {
				log.Print("github: primary token rejected, switching to backup")
			} else {
				log.Print("github: no valid token remains, switching to unauthenticated requests")
			}
		}
		req = req.Clone(ctx)
	}
}

// checkStatus turns a non-200 reply into an APIError. GitHub also sends rate
// limits as 403, so a 403 with rate-limit headers is reported as 429.
func (c *Client) checkStatus(resp *http.Response) error {
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	status := resp.StatusCode
	if status == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "") {
		status = http.StatusTooManyRequests
	}
	return &APIError{StatusCode: status, Message: string(body)}
}

// conditionalGet performs a GET with an optional If-None-Match header.
//
// GitHub does not count conditional requests that return 304 Not Modified
// against the caller's rate limit, so callers should always pass the last
// known ETag when revalidating a previously-cached value. When the origin
// reports 304, notModified is true and body is nil.
func (c *Client) conditionalGet(ctx context.Context, url, accept, etag string, maxSize int64) (body []byte, newETag string, notModified bool, err error) {
	if err := c.checkBudget(); err != nil {
		return nil, "", false, err
	}

	resp, err := c.get(ctx, url, accept, etag)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	c.recordRateLimit(resp.Header)

	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	if err := c.checkStatus(resp); err != nil {
		return nil, "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize))
	if err != nil {
		return nil, "", false, fmt.Errorf("reading response: %w", err)
	}
	return data, resp.Header.Get("ETag"), false, nil
}

// repoAPIPath builds a path under /repos/{owner}/{repo} with PathEscape so
// attacker-controlled segments cannot inject ?/# into the outbound URL.
func repoAPIPath(owner, repo, suffix string) string {
	return fmt.Sprintf(
		"https://api.github.com/repos/%s/%s%s",
		url.PathEscape(owner),
		url.PathEscape(repo),
		suffix,
	)
}

// GetLatestRelease fetches the latest non-prerelease release via GitHub's
// /releases/latest. When that endpoint 404s — common for repos that have only
// published prereleases — it falls back to the newest non-draft release from
// the releases list (which includes prereleases). Pass the previously-seen
// etag (empty string if none) to revalidate cheaply; when notModified is true,
// the returned Release is nil and the caller should keep using its cached value.
func (c *Client) GetLatestRelease(ctx context.Context, owner, repo, etag string) (*Release, string, bool, error) {
	u := repoAPIPath(owner, repo, "/releases/latest")
	body, newETag, notModified, err := c.conditionalGet(ctx, u, "application/vnd.github.v3+json", etag, maxAPIResponseSize)
	if err != nil {
		if isNotFound(err) {
			return c.newestPublishedRelease(ctx, owner, repo, etag)
		}
		return nil, "", false, err
	}
	if notModified {
		return nil, newETag, true, nil
	}
	var release Release
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, "", false, fmt.Errorf("decoding release: %w", err)
	}
	release.Body = clipMarkdown(release.Body)
	return &release, newETag, false, nil
}

// decodeReleases reads a release list that maxAPIResponseSize may have cut: one
// release with thousands of files can take over 2 MB. A cut list keeps its
// complete releases (newest first) and fails only when there are none.
func decodeReleases[T any](body []byte) ([]T, error) {
	var releases []T
	err := json.Unmarshal(body, &releases)
	if err == nil && releases == nil {
		return nil, errors.New("decoding releases: expected a list, got null")
	}
	if err == nil {
		return releases, nil
	}
	err = fmt.Errorf("decoding releases: %w", err)
	if len(body) < maxAPIResponseSize {
		return nil, err
	}
	releases = nil
	dec := json.NewDecoder(bytes.NewReader(body))
	if start, tokenErr := dec.Token(); tokenErr != nil || start != json.Delim('[') {
		return nil, err
	}
	for dec.More() {
		var release T
		if dec.Decode(&release) != nil {
			break
		}
		releases = append(releases, release)
	}
	if len(releases) == 0 {
		return nil, err
	}
	return releases, nil
}

// newestPublishedRelease returns the first non-draft release from GitHub's
// list endpoint (newest-first). Used when /releases/latest 404s because the
// repo has only prereleases (or no releases at all — then this also 404s).
func (c *Client) newestPublishedRelease(ctx context.Context, owner, repo, etag string) (*Release, string, bool, error) {
	u := repoAPIPath(owner, repo, "/releases?per_page=15")
	body, newETag, notModified, err := c.conditionalGet(ctx, u, "application/vnd.github.v3+json", etag, maxAPIResponseSize)
	if err != nil {
		return nil, "", false, err
	}
	if notModified {
		return nil, newETag, true, nil
	}
	releases, err := decodeReleases[Release](body)
	if err != nil {
		return nil, "", false, err
	}
	for i := range releases {
		if releases[i].Draft {
			continue
		}
		releases[i].Body = clipMarkdown(releases[i].Body)
		return &releases[i], newETag, false, nil
	}
	return nil, "", false, &APIError{StatusCode: http.StatusNotFound, Message: "Not Found", NoReleases: true}
}

func isNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

func (c *Client) GetReleaseByTag(ctx context.Context, owner, repo, tag, etag string) (*Release, string, bool, error) {
	u := repoAPIPath(owner, repo, "/releases/tags/"+url.PathEscape(tag))
	body, newETag, notModified, err := c.conditionalGet(ctx, u, "application/vnd.github.v3+json", etag, maxAPIResponseSize)
	if err != nil {
		return nil, "", false, err
	}
	if notModified {
		return nil, newETag, true, nil
	}
	var release Release
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, "", false, fmt.Errorf("decoding release: %w", err)
	}
	release.Body = clipMarkdown(release.Body)
	return &release, newETag, false, nil
}

// GetReleases fetches recent releases (summary only, no assets/body).
// per_page is kept small — the version selector only needs a short list, and
// GitHub's REST payload still includes full release objects on the wire.
func (c *Client) GetReleases(ctx context.Context, owner, repo, etag string) ([]ReleaseSummary, string, bool, error) {
	u := repoAPIPath(owner, repo, "/releases?per_page=15")
	body, newETag, notModified, err := c.conditionalGet(ctx, u, "application/vnd.github.v3+json", etag, maxAPIResponseSize)
	if err != nil {
		return nil, "", false, err
	}
	if notModified {
		return nil, newETag, true, nil
	}
	releases, err := decodeReleases[ReleaseSummary](body)
	if err != nil {
		return nil, "", false, err
	}
	return releases, newETag, false, nil
}

// GetRepo fetches basic repo metadata (description and owner avatar).
func (c *Client) GetRepo(ctx context.Context, owner, repo, etag string) (*Repo, string, bool, error) {
	u := repoAPIPath(owner, repo, "")
	body, newETag, notModified, err := c.conditionalGet(ctx, u, "application/vnd.github.v3+json", etag, maxAPIResponseSize)
	if err != nil {
		return nil, "", false, err
	}
	if notModified {
		return nil, newETag, true, nil
	}
	var r Repo
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, "", false, fmt.Errorf("decoding repo: %w", err)
	}
	return &r, newETag, false, nil
}

// SearchRepo is a trimmed GitHub search hit for homepage autocomplete.
type SearchRepo struct {
	Owner       string `json:"owner"`
	Repo        string `json:"repo"`
	Description string `json:"description"`
	Stars       int    `json:"stars"`
	AvatarURL   string `json:"avatar_url"`
}

// githubSearchResponse is the subset of GitHub's /search/repositories payload we need.
type githubSearchResponse struct {
	Items []struct {
		Name        string `json:"name"`
		FullName    string `json:"full_name"`
		Description string `json:"description"`
		Stars       int    `json:"stargazers_count"`
		Archived    bool   `json:"archived"`
		Owner       struct {
			Login     string `json:"login"`
			AvatarURL string `json:"avatar_url"`
		} `json:"owner"`
	} `json:"items"`
}

const searchPerPage = 20

// SearchRepositories searches public repos by name/keyword. Results are sorted
// by stars (desc) for autocomplete. GitHub's Search API has its own (much
// smaller) rate-limit bucket, so this path uses checkSearchBudget/
// recordSearchRateLimit instead of the core REST guards — recording a search
// remaining of ~30 into the core budget would falsely trip the core reserve of
// 200 and starve release fetches.
func (c *Client) SearchRepositories(ctx context.Context, query, etag string) ([]SearchRepo, string, bool, error) {
	if err := c.checkSearchBudget(); err != nil {
		return nil, "", false, err
	}

	u := fmt.Sprintf(
		"https://api.github.com/search/repositories?q=%s&per_page=%d&sort=stars&order=desc",
		url.QueryEscape(query),
		searchPerPage,
	)

	resp, err := c.get(ctx, u, "application/vnd.github.v3+json", etag)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	c.recordSearchRateLimit(resp.Header)

	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	if err := c.checkStatus(resp); err != nil {
		return nil, "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseSize))
	if err != nil {
		return nil, "", false, fmt.Errorf("reading response: %w", err)
	}

	var raw githubSearchResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, "", false, fmt.Errorf("decoding search: %w", err)
	}

	items := make([]SearchRepo, 0, len(raw.Items))
	for _, it := range raw.Items {
		if it.Archived {
			continue
		}
		owner := it.Owner.Login
		name := it.Name
		if owner == "" || name == "" {
			continue
		}
		items = append(items, SearchRepo{
			Owner:       owner,
			Repo:        name,
			Description: it.Description,
			Stars:       it.Stars,
			AvatarURL:   it.Owner.AvatarURL,
		})
	}
	return items, resp.Header.Get("ETag"), false, nil
}

// GetREADME fetches the raw README content for a repo, clipped to maxMarkdownBytes.
// A missing README (404) is not an error — it returns ("", "", false, nil).
func (c *Client) GetREADME(ctx context.Context, owner, repo, etag string) (string, string, bool, error) {
	if err := c.checkBudget(); err != nil {
		return "", "", false, err
	}

	u := repoAPIPath(owner, repo, "/readme")
	resp, err := c.get(ctx, u, "application/vnd.github.v3.raw", etag)
	if err != nil {
		return "", "", false, fmt.Errorf("fetching readme: %w", err)
	}
	defer resp.Body.Close()
	c.recordRateLimit(resp.Header)

	if resp.StatusCode == http.StatusNotModified {
		return "", etag, true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", "", false, nil // no README is fine
	}
	if err := c.checkStatus(resp); err != nil {
		return "", "", false, err // the cache must not store this as an empty README
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMarkdownBytes+utf8.UTFMax))
	if err != nil {
		return "", "", false, fmt.Errorf("reading readme: %w", err)
	}
	return clipMarkdown(string(body)), resp.Header.Get("ETag"), false, nil
}

func clipMarkdown(source string) string {
	if len(source) <= maxMarkdownBytes {
		return source
	}
	clipped := source[:maxMarkdownBytes]
	for !utf8.ValidString(clipped) {
		clipped = clipped[:len(clipped)-1]
	}
	return clipped + "\n\n…\n"
}
