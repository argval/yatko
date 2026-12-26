package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// fakeClient answers every GitHub request with reply.
func fakeClient(reply func(*http.Request) (status int, header map[string]string, body string)) *Client {
	return &Client{remaining: -1, searchRemaining: -1, httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, header, body := reply(r)
		h := make(http.Header)
		for k, v := range header {
			h.Set(k, v)
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}}
}

// GitHub reports rate limits as 403. Only a 403 without rate-limit headers
// means that access is forbidden.
func TestRateLimited403BecomesTooManyRequests(t *testing.T) {
	for name, tc := range map[string]struct {
		header map[string]string
		want   int
	}{
		"primary limit":   {map[string]string{"X-RateLimit-Remaining": "0"}, http.StatusTooManyRequests},
		"secondary limit": {map[string]string{"X-RateLimit-Remaining": "4000", "Retry-After": "60"}, http.StatusTooManyRequests},
		"forbidden":       {map[string]string{"X-RateLimit-Remaining": "4000"}, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			c := fakeClient(func(*http.Request) (int, map[string]string, string) { return http.StatusForbidden, tc.header, `{}` })
			_, _, _, err := c.GetRepo(context.Background(), "acme", "tool", "")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.want {
				t.Fatalf("err = %#v, want status %d", err, tc.want)
			}
		})
	}
}

// Only a 404 means "no README". Other failures must not look like an empty one.
func TestGetREADMEReportsFailures(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		c := fakeClient(func(*http.Request) (int, map[string]string, string) { return status, nil, "" })
		_, _, _, err := c.GetREADME(context.Background(), "acme", "tool", "")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != status {
			t.Errorf("status %d: err = %v", status, err)
		}
	}
	c := fakeClient(func(*http.Request) (int, map[string]string, string) { return http.StatusNotFound, nil, "" })
	if readme, _, _, err := c.GetREADME(context.Background(), "acme", "tool", ""); err != nil || readme != "" {
		t.Errorf("missing README = %q, %v; want empty and no error", readme, err)
	}
}

// The release list tells a repo without releases from a missing repo.
func TestGetLatestReleaseNotFoundReason(t *testing.T) {
	for name, tc := range map[string]struct {
		listStatus int
		noReleases bool
	}{"empty list": {http.StatusOK, true}, "missing repo": {http.StatusNotFound, false}} {
		t.Run(name, func(t *testing.T) {
			c := fakeClient(func(r *http.Request) (int, map[string]string, string) {
				if strings.HasSuffix(r.URL.Path, "/latest") {
					return http.StatusNotFound, nil, `{}`
				}
				return tc.listStatus, nil, `[]`
			})
			_, _, _, err := c.GetLatestRelease(context.Background(), "acme", "tool", "")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || !apiErr.NotFound() || apiErr.NoReleases != tc.noReleases {
				t.Fatalf("err = %#v, want NoReleases=%v", err, tc.noReleases)
			}
		})
	}
}

// Releases with thousands of files overflow the read limit. The complete
// releases before the cut are still good, and one request is enough.
func TestOversizedReleaseListKeepsCompleteReleases(t *testing.T) {
	list := func(bodySize int) string {
		one := `{"tag_name":"v1","body":"` + strings.Repeat("x", bodySize) + `"}`
		return "[" + one + "," + one + "," + one + "]"
	}
	calls, reply := 0, list(maxAPIResponseSize/2-1000) // two releases fit, three do not
	c := fakeClient(func(r *http.Request) (int, map[string]string, string) {
		if strings.HasSuffix(r.URL.Path, "/latest") {
			return http.StatusNotFound, nil, `{}`
		}
		calls++
		return http.StatusOK, nil, reply
	})
	releases, _, _, err := c.GetReleases(context.Background(), "acme", "tool", "")
	if err != nil || len(releases) != 2 || calls != 1 {
		t.Fatalf("got %d releases in %d calls, %v; want 2 in 1", len(releases), calls, err)
	}
	if r, _, _, err := c.GetLatestRelease(context.Background(), "acme", "tool", ""); err != nil || r.TagName != "v1" {
		t.Fatalf("prerelease fallback = %v, %v", r, err)
	}
	for name, bad := range map[string]string{"no complete release": list(maxAPIResponseSize), "malformed": `[{"tag_name":"v1"},{oops}]`, "not a list": `{}`, "null": `null`} {
		reply = bad
		if _, _, _, err := c.GetReleases(context.Background(), "acme", "tool", ""); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	reply = `[]`
	if releases, _, _, err := c.GetReleases(context.Background(), "acme", "tool", ""); err != nil || releases == nil {
		t.Errorf("empty list = %v, %v; want [] so the API does not answer null", releases, err)
	}
}

// A counter outside int32 must be ignored, not wrapped to a wrong number.
func TestRateLimitHeadersRejectOverflow(t *testing.T) {
	c := &Client{remaining: 300, searchRemaining: 20}
	h := http.Header{"X-Ratelimit-Remaining": {"4294967296"}} // wraps to 0
	c.recordRateLimit(h)
	c.recordSearchRateLimit(h)
	if b := c.Budget(); b.Remaining != 300 || b.SearchRemaining != 20 {
		t.Fatalf("budget = %+v, want unchanged", b)
	}
}

// Tags such as kustomize/v5.8.3 are one path segment for GitHub.
func TestGetReleaseByTagEscapesTag(t *testing.T) {
	for _, tag := range []string{"kustomize/v5.8.3", "@biomejs/biome@2.6.12", "v1.0+build", "v1?x#y"} {
		var got *url.URL
		c := fakeClient(func(r *http.Request) (int, map[string]string, string) { got = r.URL; return http.StatusOK, nil, `{}` })
		if _, _, _, err := c.GetReleaseByTag(context.Background(), "acme", "tool", tag, ""); err != nil {
			t.Fatal(err)
		}
		escaped, ok := strings.CutPrefix(got.EscapedPath(), "/repos/acme/tool/releases/tags/")
		back, err := url.PathUnescape(escaped)
		if !ok || strings.Contains(escaped, "/") || err != nil || back != tag || got.RawQuery != "" {
			t.Errorf("tag %q sent as %q", tag, got)
		}
	}
}

// Error bodies stay in memory with a remembered failure, so they are clipped.
func TestErrorBodyIsClipped(t *testing.T) {
	c := fakeClient(func(*http.Request) (int, map[string]string, string) {
		return http.StatusNotFound, nil, strings.Repeat("x", 1<<20)
	})
	_, _, _, err := c.GetRepo(context.Background(), "acme", "tool", "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || len(apiErr.Message) != maxErrorBody {
		t.Fatalf("message = %d bytes, want %d", len(err.Error()), maxErrorBody)
	}
}

// The cut can fall anywhere in a release, so any decode error there is fine.
// A shorter reply was not cut: the same error then means a bad reply.
func TestDecodeReleasesAcceptsAnyCut(t *testing.T) {
	for _, tail := range []string{"", ",", ",{", `,{"tag_name":"v2`, `,{"tag_name":"\u00`, `,{"draft":tr`, `,{"assets":[{"size":1`, `,{"draft":}`, `,{"draft":"no"}`} {
		short := `[{"tag_name":"v1"}` + tail
		if got, err := decodeReleases[Release]([]byte(short)); err == nil {
			t.Errorf("uncut reply %q = %d releases, want an error", short, len(got))
		}
		pad := strings.Repeat(" ", maxAPIResponseSize-len(short))
		got, err := decodeReleases[Release]([]byte(pad + short))
		if err != nil || len(got) != 1 || got[0].TagName != "v1" {
			t.Errorf("cut at %q = %d releases, %v; want v1", tail, len(got), err)
		}
	}
}
