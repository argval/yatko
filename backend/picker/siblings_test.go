package picker

import (
	"testing"

	"github.com/argval/yatko/github"
)

// The Intel guess applies after enrichment too, and never replaces CPUs read
// from the file or its manifest.
func TestSiblingDMGGuessYieldsToEvidence(t *testing.T) {
	arm := github.Asset{Name: "App-1.0-arm64.dmg"}
	channel := &github.ArtifactMetadata{Status: "inspected", Targets: []github.ArtifactTarget{{Platform: "macos"}},
		Evidence: []github.ArtifactEvidence{{Source: "latest-mac.yml", Field: "files.url", Value: "App-1.0.dmg"}}}
	content := &github.ArtifactMetadata{Status: "inspected", Targets: []github.ArtifactTarget{{Platform: "macos", Arch: "amd64"}, {Platform: "macos", Arch: "arm64"}},
		Evidence: []github.ArtifactEvidence{{Source: "deep-inspection", Field: "arch", Value: "universal"}}}
	for _, tc := range []struct {
		name     string
		metadata *github.ArtifactMetadata
		want     string
	}{
		{"filename only", nil, arm.Name},
		{"manifest without CPU", channel, arm.Name},
		{"proven universal contents", content, "App-1.0.dmg"},
	} {
		for _, enriched := range []bool{false, true} {
			assets := []github.Asset{{Name: "App-1.0.dmg", Artifact: tc.metadata}, arm}
			if enriched {
				for i := range assets {
					m := DescribeAsset(assets[i])
					assets[i].Artifact = &m
				}
			}
			d := DecideAsset(assets, MacOS, ARM64, PickOpts{})
			if !d.ShouldAutoSelect() || d.Asset.Name != tc.want {
				t.Errorf("%s enriched=%v: %+v, want %s", tc.name, enriched, d, tc.want)
			}
		}
	}
}

func TestWithSiblingCPUsLeavesInputAlone(t *testing.T) {
	assets := []github.Asset{{Name: "App.dmg"}, {Name: "App-arm64.dmg"}}
	got := WithSiblingCPUs(assets)
	if assets[0].Artifact != nil {
		t.Fatal("caller's assets were changed")
	}
	if targets := FactsForAsset(got[0]).Targets; len(targets) != 1 || targets[0].Arch != string(AMD64) {
		t.Fatalf("targets = %+v, want macOS amd64 only", targets)
	}
	if again := FactsForAsset(WithSiblingCPUs(got)[0]).Targets; len(again) != 1 {
		t.Fatalf("second pass changed targets: %+v", again)
	}
}
