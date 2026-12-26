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

// Motrix: latest-mac.yml lists every DMG without a CPU, including the one named universal.
func TestNamedUniversalDMGIsNotAssumed(t *testing.T) {
	assets := []github.Asset{{Name: "App-1.0-universal.dmg"}, {Name: "App-1.0-arm64.dmg"}}
	for i := range assets {
		assets[i].Artifact = &github.ArtifactMetadata{Status: "inspected", Targets: []github.ArtifactTarget{{Platform: "macos"}},
			Evidence: []github.ArtifactEvidence{{Source: "latest-mac.yml", Field: "files.url", Value: assets[i].Name}}}
	}
	for _, arch := range []Arch{ARM64, AMD64} {
		d := DecideAsset(assets, MacOS, arch, PickOpts{})
		if !d.ShouldAutoSelect() || d.Asset.Name != "App-1.0-universal.dmg" {
			t.Errorf("%s: %+v", arch, d)
		}
	}
}

func TestWithSiblingCPUsLeavesInputAlone(t *testing.T) {
	assets := []github.Asset{{Name: "App.dmg"}, {Name: "App-arm64.dmg"}}
	got, narrowed := WithSiblingCPUs(assets, ARM64)
	if !narrowed || assets[0].Artifact != nil {
		t.Fatalf("narrowed=%v, input=%+v", narrowed, assets[0].Artifact)
	}
	if targets := FactsForAsset(got[0]).Targets; len(targets) != 1 || targets[0].Arch != string(AMD64) {
		t.Fatalf("targets = %+v, want macOS amd64 only", targets)
	}
}
