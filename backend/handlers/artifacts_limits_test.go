package handlers

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
)

// sizedAsset describes a file served by downloadFake.
func sizedAsset(id int64, name string, body []byte) github.Asset {
	a := appImageAsset(id, name)
	a.Size = int64(len(body))
	return a
}

func (f *downloadFake) setFail(name, mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[name] = mode
}

func enrichFresh(ctx context.Context, h *RedirectHandler, assets []github.Asset) []github.Asset {
	got := slices.Clone(assets)
	h.enrichArtifacts(ctx, got)
	return got
}

// Four broken files must not use up the probe budget on every request.
func TestUnreadableFilesDoNotStarveGoodOnes(t *testing.T) {
	for _, mode := range []string{"malformed", "error"} {
		t.Run(mode, func(t *testing.T) {
			bodies := map[string][]byte{}
			var assets []github.Asset
			for i := range 5 {
				name, body := fmt.Sprintf("tool-v%d", i), fakeELF(elfX86_64)
				if i < 4 && mode == "malformed" {
					body[5] = 9 // invalid ELF byte order
				}
				bodies[name] = body
				assets = append(assets, sizedAsset(int64(i+1), name, body))
			}
			fake := newDownloadFake(t, assets, bodies)
			if mode == "error" {
				for i := range 4 {
					fake.setFail(assets[i].Name, "error")
				}
			}
			h := NewRedirectHandler(github.NewClient(), cache.New())
			var got []github.Asset
			for range 3 {
				got = enrichFresh(context.Background(), h, assets)
			}
			for i, a := range assets {
				if n := fake.count(a.Name); n != 1 {
					t.Errorf("%s downloaded %d times, want 1", a.Name, n)
				}
				if failed := got[i].Artifact.Status == "failed"; failed != (mode == "malformed" && i < 4) {
					t.Errorf("%s: status %q", a.Name, got[i].Artifact.Status)
				}
			}
			if len(got[4].Artifact.Targets) != 1 {
				t.Errorf("good file was never inspected: %+v", got[4].Artifact)
			}
		})
	}
}

func TestFailedProbeIsRetriedAfterPause(t *testing.T) {
	old := probeRetryPause
	probeRetryPause = 50 * time.Millisecond
	t.Cleanup(func() { probeRetryPause = old })
	body := fakeELF(elfX86_64)
	assets := []github.Asset{sizedAsset(1, "tool", body)}
	fake := newDownloadFake(t, assets, map[string][]byte{"tool": body})
	fake.setFail("tool", "error")
	h := NewRedirectHandler(github.NewClient(), cache.New())
	enrichFresh(context.Background(), h, assets)
	fake.setFail("tool", "")
	time.Sleep(60 * time.Millisecond)
	if got := enrichFresh(context.Background(), h, assets); got[0].Artifact.Status != "inspected" {
		t.Fatalf("file not retried after the pause: %+v", got[0].Artifact)
	}
}

// A manifest that could not be downloaded must be read again once the network
// recovers, while facts from the other manifests serve the current request.
func TestManifestDownloadFailureIsNotCached(t *testing.T) {
	bodies := map[string][]byte{
		"opaque-a.dat":   []byte("x"),
		"opaque-b.dat":   []byte("x"),
		"latest.yml":     []byte("version: 1.0.0\npath: opaque-a.dat\n"),
		"latest-mac.yml": []byte("version: 1.0.0\npath: opaque-b.dat\n"),
	}
	var assets []github.Asset
	for i, name := range []string{"opaque-a.dat", "opaque-b.dat", "latest.yml", "latest-mac.yml"} {
		assets = append(assets, sizedAsset(int64(i+1), name, bodies[name]))
	}
	platform := func(a github.Asset) string {
		if len(a.Artifact.Targets) == 0 {
			return ""
		}
		return a.Artifact.Targets[0].Platform
	}
	fake := newDownloadFake(t, assets, bodies)
	fake.setFail("latest.yml", "error")
	h := NewRedirectHandler(github.NewClient(), cache.New())
	if got := enrichFresh(context.Background(), h, assets); platform(got[0]) != "" || platform(got[1]) != "macos" {
		t.Fatalf("during failure: %q %q", platform(got[0]), platform(got[1]))
	}
	fake.setFail("latest.yml", "")
	if got := enrichFresh(context.Background(), h, assets); platform(got[0]) != "windows" || platform(got[1]) != "macos" {
		t.Fatalf("after recovery: %q %q", platform(got[0]), platform(got[1]))
	}
	n := fake.count("latest.yml")
	enrichFresh(context.Background(), h, assets)
	if fake.count("latest.yml") != n {
		t.Fatal("complete manifest facts were not cached")
	}
}

// A malformed manifest is permanent, so its result is cached.
func TestMalformedManifestIsCached(t *testing.T) {
	bodies := map[string][]byte{"latest.yml": []byte("files: !00\n000000000")}
	assets := []github.Asset{sizedAsset(1, "latest.yml", bodies["latest.yml"])}
	fake := newDownloadFake(t, assets, bodies)
	h := NewRedirectHandler(github.NewClient(), cache.New())
	for range 3 {
		if got := enrichFresh(context.Background(), h, assets); got[0].Artifact.Status != "failed" {
			t.Fatalf("status = %q", got[0].Artifact.Status)
		}
	}
	if fake.count("latest.yml") != 1 {
		t.Fatalf("downloaded %d times", fake.count("latest.yml"))
	}
}

// A manifest host that hangs costs its time budget once, and the facts that did
// arrive are still used, now and during the pause.
func TestHangingManifestIsPaused(t *testing.T) {
	old := manifestTimeout
	manifestTimeout = 100 * time.Millisecond
	t.Cleanup(func() { manifestTimeout = old })
	bodies := map[string][]byte{"opaque.dat": []byte("x"), "latest.yml": []byte("version: 1.0.0\npath: opaque.dat\n"), "latest-mac.yml": []byte("version: 1\npath: x\n")}
	assets := []github.Asset{sizedAsset(1, "opaque.dat", bodies["opaque.dat"]), sizedAsset(2, "latest.yml", bodies["latest.yml"]), sizedAsset(3, "latest-mac.yml", bodies["latest-mac.yml"])}
	fake := newDownloadFake(t, assets, bodies)
	fake.setFail("latest-mac.yml", "hang")
	h := NewRedirectHandler(github.NewClient(), cache.New())
	for range 3 {
		if got := enrichFresh(context.Background(), h, assets); len(got[0].Artifact.Targets) != 1 {
			t.Fatalf("lost the manifest that was read: %+v", got[0].Artifact)
		}
	}
	if fake.count("latest-mac.yml") != 1 {
		t.Fatalf("hanging manifest requested %d times", fake.count("latest-mac.yml"))
	}
}

func TestProbesRunInParallel(t *testing.T) {
	body := fakeELF(elfX86_64)
	bodies := map[string][]byte{}
	var assets []github.Asset
	for i := range 4 {
		name := fmt.Sprintf("tool-v%d", i)
		bodies[name] = body
		assets = append(assets, sizedAsset(int64(i+1), name, body))
	}
	newDownloadFake(t, assets, bodies)
	serve := http.DefaultTransport
	var running, peak atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(50 * time.Millisecond)
		return serve.RoundTrip(r)
	})
	got := enrichFresh(context.Background(), NewRedirectHandler(github.NewClient(), cache.New()), assets)
	if peak.Load() != 4 {
		t.Errorf("at most %d probes ran together, want 4", peak.Load())
	}
	for _, a := range got {
		if len(a.Artifact.Targets) != 1 || a.Artifact.Targets[0].Arch != "amd64" {
			t.Errorf("%s: %+v", a.Name, a.Artifact)
		}
	}
}

func TestInspectionRankSkipsUnreadableFormats(t *testing.T) {
	for _, name := range []string{"notes.txt", "manual.pdf", "tool.jar", "tool.pkg", "tool.msix", "tool.apk.idsig"} {
		if _, ok := inspectionRank(github.Asset{Name: name}); ok {
			t.Errorf("%s would use a probe slot without any inspection", name)
		}
	}
	for _, name := range []string{"tool.zip", "tool", "tool-1.2.3", "tool.tar.xz"} {
		if _, ok := inspectionRank(github.Asset{Name: name}); !ok {
			t.Errorf("%s lost its probe", name)
		}
	}
}

// The shared fetches can outlive the request that started them (background
// refresh, or a caller that left at its deadline). Run with -race: they must not
// read what the request goroutine still changes.
func TestFetchesOutliveRequestWithoutRace(t *testing.T) {
	t.Setenv("CACHE_TTL_SECONDS", "1")
	body := fakeELF(elfX86_64)
	manifest := []byte("version: 1.0.0\npath: tool-linux\n")
	bodies := map[string][]byte{"tool-linux": body, "latest-linux.yml": manifest}
	assets := []github.Asset{sizedAsset(1, "tool-linux", body), sizedAsset(2, "latest-linux.yml", manifest)}
	fake := newDownloadFake(t, assets, bodies)
	h := NewRedirectHandler(github.NewClient(), cache.New())
	enrichFresh(context.Background(), h, assets)
	time.Sleep(1100 * time.Millisecond) // the next call refreshes in the background
	for range 20 {
		enrichFresh(context.Background(), h, assets)
	}
	for deadline := time.Now().Add(2 * time.Second); fake.count("latest-linux.yml") < 2 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if fake.count("latest-linux.yml") < 2 {
		t.Fatal("no background refresh ran")
	}

	// Cold: the caller leaves while its downloads are still running.
	serve := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		time.Sleep(60 * time.Millisecond) // ignores the caller's deadline
		return serve.RoundTrip(r)
	})
	h = NewRedirectHandler(github.NewClient(), cache.New())
	manifests, probes := fake.count("latest-linux.yml"), fake.count("tool-linux")
	for _, part := range [][]github.Asset{assets, assets[:1]} { // leaves during a manifest, then during a probe
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		enrichFresh(ctx, h, part)
		cancel()
	}
	time.Sleep(200 * time.Millisecond)
	if fake.count("latest-linux.yml") == manifests || fake.count("tool-linux") == probes {
		t.Fatal("the abandoned downloads never ran")
	}
}
