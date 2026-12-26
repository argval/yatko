package handlers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/github"
	"github.com/argval/yatko/picker"
	"golang.org/x/sync/errgroup"
)

func artifactIdentity(a github.Asset) string {
	return fmt.Sprintf("%d:%s:%s:%s:%s:%d", a.ID, a.Name, a.UpdatedAt, a.Digest, a.BrowserDownloadURL, a.Size)
}

const (
	enrichBudget  = 3 * time.Second // what one request waits for new facts
	probeTimeout  = 3 * time.Second // one file inspection, which can outlive the request
	probesPerCall = 4
	cacheLookups  = 8 // content cache reads at the same time
)

var (
	// Shorter than enrichBudget, so a slow manifest leaves time for probes.
	manifestTimeout = 2 * time.Second
	// How long a file or manifest that failed to download is left alone. Kept short:
	// GitHub's CDN can need 3-5 s for a file's first byte, then answers fast.
	probeRetryPause = time.Minute
	// One inspection can hold about 20 MiB; this bounds the whole process.
	probeSlots = make(chan struct{}, 16)
)

func contentKey(a github.Asset) string {
	return fmt.Sprintf("artifact-content:v5:%x", sha256.Sum256([]byte(artifactIdentity(a))))
}

// pausedFetch marks a temporary failure under its own key, with the facts that
// were read before it. It expires by its own clock and is never a final result.
type pausedFetch[T any] struct {
	Until time.Time `json:"until"`
	Value T         `json:"value"`
}

func pausedValue[T any](ctx context.Context, c *cache.Cache, key string) (T, bool) {
	p, ok := cache.GetCached[pausedFetch[T]](ctx, c, "paused:"+key)
	return p.Value, ok && time.Now().Before(p.Until)
}

// pauseFetch saves the marker even when the failed fetch used up its deadline.
func pauseFetch[T any](ctx context.Context, c *cache.Cache, key string, value T, cause error) {
	log.Printf("artifact fetch paused for %s (%s): %v", probeRetryPause, key, cause)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
	defer cancel()
	if err := cache.StoreCached(ctx, c, "paused:"+key, pausedFetch[T]{time.Now().Add(probeRetryPause), value}); err != nil {
		log.Printf("artifact pause write error (%s): %v", key, err)
	}
}

type manifestFacts = map[string]github.ArtifactMetadata

// partialManifests carries the facts that were read when a download failed, so
// every waiting request can use them while the cache keeps nothing.
type partialManifests struct {
	facts manifestFacts
	error
}

// readManifests returns publisher facts by asset name. Only a complete read is
// cached; one that timed out is paused, because each retry would be as slow.
func (h *RedirectHandler) readManifests(ctx context.Context, assets []github.Asset) manifestFacts {
	inventory := slices.Clone(assets) // the fetch can outlive this call
	identities := make([]string, len(inventory))
	for i, a := range inventory {
		identities[i] = artifactIdentity(a)
	}
	slices.Sort(identities)
	key := fmt.Sprintf("artifact-manifests:v4:%x", sha256.Sum256([]byte(strings.Join(identities, "\n"))))
	if _, hit := cache.GetCached[manifestFacts](ctx, h.cache, key); !hit {
		if facts, ok := pausedValue[manifestFacts](ctx, h.cache, key); ok {
			return facts
		}
	}
	facts, err := cache.FetchCached(ctx, h.cache, key, func(ctx context.Context, _ string) (manifestFacts, string, bool, error) {
		work, cancel := context.WithTimeout(ctx, manifestTimeout)
		defer cancel()
		m, err := h.gh.ReleaseMetadata(work, inventory)
		if !errors.Is(err, github.ErrManifestDownload) {
			return m, "", false, nil // a malformed manifest is recorded in m and stays malformed
		}
		if work.Err() != nil && ctx.Err() == nil {
			pauseFetch(ctx, h.cache, key, m, err)
		}
		return nil, "", false, partialManifests{m, err}
	})
	var partial partialManifests
	if errors.As(err, &partial) {
		return partial.facts
	}
	return facts
}

// inspectContent runs one live probe through the shared cache. Malformed content
// is a final fact and is cached; a failed download only pauses the file.
func (h *RedirectHandler) inspectContent(ctx context.Context, a github.Asset) (github.ArtifactMetadata, error) {
	key := contentKey(a)
	return cache.FetchCached(ctx, h.cache, key, func(ctx context.Context, _ string) (github.ArtifactMetadata, string, bool, error) {
		select {
		case probeSlots <- struct{}{}:
			defer func() { <-probeSlots }()
		case <-ctx.Done():
			return github.ArtifactMetadata{}, "", false, ctx.Err()
		}
		started := time.Now()
		work, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		m, err := h.gh.InspectArtifact(work, a)
		if errors.Is(err, github.ErrMalformedArtifact) {
			return github.ArtifactMetadata{Status: "failed", Role: "unknown"}, "", false, nil
		}
		// A probe cut short because its caller left did not get a fair try.
		if err != nil && (ctx.Err() == nil || time.Since(started) >= probeTimeout/2) {
			pauseFetch(ctx, h.cache, key, struct{}{}, err)
		}
		return m, "", false, err
	})
}

// probeContents returns content facts by asset index: all cached ones, plus up
// to probesPerCall new inspections in parallel, for the lowest ranks first.
// ponytail: 4 live probes per request; background-fill if cold pages need more.
func (h *RedirectHandler) probeContents(ctx context.Context, assets []github.Asset, queue []int) map[int]github.ArtifactMetadata {
	type result struct {
		facts     github.ArtifactMetadata
		ok, probe bool
	}
	results := make([]result, len(queue)) // each goroutine writes only its own slot
	var lookups errgroup.Group
	lookups.SetLimit(cacheLookups)
	for n, i := range queue {
		a := assets[i]
		lookups.Go(func() error {
			key := contentKey(a)
			if m, hit := cache.GetCached[github.ArtifactMetadata](ctx, h.cache, key); hit {
				results[n] = result{facts: m, ok: true}
			} else if _, paused := pausedValue[struct{}](ctx, h.cache, key); !paused {
				results[n].probe = true
			}
			return nil
		})
	}
	lookups.Wait()
	var probes sync.WaitGroup
	left := probesPerCall
	for n, i := range queue {
		if !results[n].probe || left == 0 || ctx.Err() != nil {
			continue
		}
		left--
		a := assets[i]
		probes.Go(func() {
			// A transport failure says nothing about the file; keep fast facts.
			m, err := h.inspectContent(ctx, a)
			results[n] = result{facts: m, ok: err == nil}
		})
	}
	probes.Wait()
	facts := map[int]github.ArtifactMetadata{}
	for n, i := range queue {
		if results[n].ok {
			facts[i] = results[n].facts
		}
	}
	return facts
}

// enrichArtifacts uses bounded, cached observations before publishing shared facts.
func (h *RedirectHandler) enrichArtifacts(parent context.Context, assets []github.Asset) {
	ctx, cancel := context.WithTimeout(parent, enrichBudget)
	defer cancel()
	metadata := h.readManifests(ctx, assets)
	for i := range assets {
		if m, ok := metadata[assets[i].Name]; ok {
			assets[i].Artifact = &m
		}
	}
	scans := h.scanArtifacts(parent, assets)
	authoritative := make([]bool, len(assets))
	type probe struct{ i, rank int }
	var queue []probe
	for i := range assets {
		if record, ok := scans[assets[i].BrowserDownloadURL]; ok && artifactIdentity(record.Asset) == artifactIdentity(assets[i]) && record.Ready() {
			observed := *record.Metadata
			if authoritativeScanMetadata(observed) {
				if assets[i].Artifact != nil {
					observed = github.MergeObservations(*assets[i].Artifact, observed)
				}
				assets[i].Artifact = &observed
				authoritative[i] = true
				continue
			}
		}
		if rank, ok := inspectionRank(assets[i]); ok {
			queue = append(queue, probe{i, rank})
		}
	}
	// Cached observations are free; only live downloads spend the budget, so
	// repeated requests fill in every uncertain asset a few at a time.
	slices.SortStableFunc(queue, func(a, b probe) int { return a.rank - b.rank })
	order := make([]int, len(queue))
	for n, p := range queue {
		order[n] = p.i
	}
	for i, observed := range h.probeContents(ctx, assets, order) {
		if assets[i].Artifact != nil {
			observed = github.MergeObservations(*assets[i].Artifact, observed)
		}
		assets[i].Artifact = &observed
	}
	for i := range assets {
		if record, ok := scans[assets[i].BrowserDownloadURL]; ok && artifactIdentity(record.Asset) == artifactIdentity(assets[i]) && record.Ready() && !authoritative[i] {
			appendScanEvidence(&assets[i], *record.Metadata)
		}
		m := picker.DescribeAsset(assets[i])
		assets[i].Artifact = &m
	}
}

// inspectionRank orders content probes: unknown OS first (the asset cannot be
// offered at all), then .apk (Android vs Alpine), then a missing CPU. Formats
// without a reader are left out, because they would waste a probe.
func inspectionRank(a github.Asset) (int, bool) {
	if !github.Inspectable(a.Name) {
		return 0, false
	}
	facts := picker.FactsForAsset(a)
	if facts.Role == "source" || facts.Role == "metadata" || facts.Role == "debug" || facts.NonNative {
		return 0, false
	}
	if len(facts.Targets) == 0 || slices.ContainsFunc(facts.Targets, func(t github.ArtifactTarget) bool { return t.Platform == "" }) {
		return 0, true
	}
	if strings.HasSuffix(strings.ToLower(a.Name), ".apk") {
		return 1, true
	}
	if strings.HasSuffix(strings.ToLower(a.Name), ".appimage") {
		return 1, true
	}
	if slices.ContainsFunc(facts.Targets, func(t github.ArtifactTarget) bool { return t.Arch == "" }) {
		return 2, true
	}
	return 0, false
}
