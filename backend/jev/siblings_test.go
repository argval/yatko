package jev

import (
	"context"
	"testing"

	"github.com/argval/yatko/github"
	"github.com/argval/yatko/picker"
)

// An unlabelled DMG beside an arm64 DMG is the Intel build, even when Jev or
// latest-mac.yml would make it look universal.
func TestDecideUnlabelledDMGBesideARM64IsIntel(t *testing.T) {
	for _, manifest := range []bool{false, true} {
		assets := []github.Asset{{Name: "Joplin-3.7.21.dmg"}, {Name: "Joplin-3.7.21-arm64.dmg"}}
		for i := range assets {
			if manifest {
				assets[i].Artifact = &github.ArtifactMetadata{Status: "inspected", Targets: []github.ArtifactTarget{{Platform: "macos"}},
					Evidence: []github.ArtifactEvidence{{Source: "latest-mac.yml", Field: "files.url", Value: assets[i].Name}}}
			}
			m := picker.DescribeAsset(assets[i])
			assets[i].Artifact = &m
		}
		c, fs := fakeJev(t, func(*testing.T, wireRequest) fakeReply {
			return fakeReply{choice: "Joplin-3.7.21.dmg", p: 0.95, attrs: func(file string) (string, string, float64) {
				if file == "Joplin-3.7.21.dmg" {
					return osMac, cpuUniversal, 0.95
				}
				return tokenAttrs(file)
			}}
		})
		for arch, want := range map[picker.Arch]string{picker.ARM64: "Joplin-3.7.21-arm64.dmg", picker.AMD64: "Joplin-3.7.21.dmg"} {
			d, _, err := c.Decide(context.Background(), "laurent22/joplin", assets, picker.MacOS, arch, picker.PickOpts{})
			if err != nil || name(d) != want || !d.ShouldAutoSelect() {
				t.Errorf("manifest=%v %s: got %s %s err=%v %v", manifest, arch, name(d), d.Confidence, err, d.Reasons)
			}
		}
		if fs.choices.Load() != 0 {
			t.Errorf("manifest=%v: %d paid choices, want 0", manifest, fs.choices.Load())
		}
	}
}

// A side product in the same manifest must not win as the only "universal" DMG:
// Jev still chooses between it and the main program. With an unknown CPU the
// unlabelled DMGs keep their universal default, so the arm64 file is out.
func TestDecideSideProductGetsNoUniversalBonus(t *testing.T) {
	assets := []github.Asset{{Name: "App-1.0.dmg"}, {Name: "App-1.0-arm64.dmg"}, {Name: "AppHelper-1.0.dmg"}}
	for i := range assets {
		assets[i].Artifact = &github.ArtifactMetadata{Status: "inspected", Targets: []github.ArtifactTarget{{Platform: "macos"}},
			Evidence: []github.ArtifactEvidence{{Source: "latest-mac.yml", Field: "files.url", Value: assets[i].Name}}}
		m := picker.DescribeAsset(assets[i])
		assets[i].Artifact = &m
	}
	for arch, want := range map[picker.Arch]string{picker.ARM64: "App-1.0-arm64.dmg", picker.AMD64: "App-1.0.dmg", picker.UnknownArch: "App-1.0.dmg"} {
		c, fs := fakeJev(t, containing(want, 0.95))
		d, _, err := c.Decide(context.Background(), "o/app", assets, picker.MacOS, arch, picker.PickOpts{})
		if err != nil || name(d) != want || !d.ShouldAutoSelect() || fs.choices.Load() != 1 {
			t.Errorf("%q: got %s choices=%d err=%v %v", arch, name(d), fs.choices.Load(), err, d.Reasons)
		}
	}
}

// The code guard reads product names and build numbers the same way as the
// rule picker: wasm-pack and src-cli are programs, "-M1" is no CPU.
func TestDecideGuardReadsProductNames(t *testing.T) {
	c, _ := fakeJev(t, picks("", 0.95))
	for _, tc := range []struct {
		name string
		arch picker.Arch
		want bool
	}{
		{"wasm-pack-v0.13.1-x86_64-unknown-linux-musl.tar.gz", picker.AMD64, true},
		{"src-cli_6.0.0_linux_amd64.tar.gz", picker.AMD64, true},
		{"kotlin-native-prebuilt-linux-x86_64-2.4.0-M1.tar.gz", picker.ARM64, false},
	} {
		d, _, err := c.Decide(context.Background(), "o/r", assetsNamed(tc.name), picker.Linux, tc.arch, picker.PickOpts{})
		if err != nil || d.ShouldAutoSelect() != tc.want {
			t.Errorf("%s: selected=%v err=%v, want %v", tc.name, d.ShouldAutoSelect(), err, tc.want)
		}
	}
}
