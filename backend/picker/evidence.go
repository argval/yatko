package picker

import (
	"slices"
	"strings"
	"unicode"

	"github.com/argval/yatko/github"
)

// ConflictFilenameTargets marks inspected targets that disagree with the
// filename. The observed targets replace the filename's, so Jev's guard trusts
// them; the rule picker still treats it as a conflict.
const ConflictFilenameTargets = "filename targets conflict with observed targets"

// assumedUniversal marks a DMG whose two CPUs are only the default for an
// unlabelled DMG. WithSiblingCPUs may still narrow it.
var assumedUniversal = github.ArtifactEvidence{Source: "filename", Field: "arch", Value: "universal assumed"}

// FactsForAsset combines filename clues with observed release metadata.
// Contradictions remain explicit and prevent automatic downloads.
func FactsForAsset(asset github.Asset) ArtifactFacts {
	f := Classify(asset.Name)
	f.Role, f.Inspection = filenameRole(f), "unknown"
	if len(f.Platforms) > 1 && !androidWithLinuxHost(f) && (asset.Artifact == nil || asset.Artifact.Status != "inspected" || len(asset.Artifact.Targets) == 0) {
		f.Conflicts = append(f.Conflicts, "filename names multiple operating systems without corroborating evidence")
	}
	if f.FormatPlatform != "" && f.HasOtherPlatform(f.FormatPlatform) && !androidWithLinuxHost(f) {
		f.Conflicts = append(f.Conflicts, "filename OS conflicts with package format")
	}
	if asset.ArchivePlatform != "" {
		if len(f.Platforms) > 0 && !f.HasPlatform(Platform(asset.ArchivePlatform)) {
			f.Conflicts = append(f.Conflicts, "filename OS conflicts with archive contents")
		} else {
			f.Platforms = []Platform{Platform(asset.ArchivePlatform)}
			f.Inspection = "inspected"
			f.Evidence = appendUnique(f.Evidence, "macOS app bundle in ZIP")
			if !f.Source {
				f.Role = "application"
			}
		}
	}
	f.Targets = filenameTargets(f)
	if m := asset.Artifact; m != nil {
		f.TargetsPartial, f.LauncherArch = m.TargetsPartial, m.LauncherArch
		f.AssumedUniversal = slices.Contains(m.Evidence, assumedUniversal)
		if m.Status != "" {
			f.Inspection = m.Status
		}
		f.Conflicts = append(f.Conflicts, m.Conflicts...)
		if m.Role != "" && m.Role != "unknown" {
			if (f.Role == "source" || f.Role == "debug" || f.Role == "metadata") && m.Role != f.Role {
				f.Conflicts = append(f.Conflicts, "filename role conflicts with observed artifact role")
			}
			f.Role = m.Role
		}
		if len(m.Targets) > 0 {
			var targets []github.ArtifactTarget
			for _, t := range m.Targets {
				if t.Platform == "" && len(f.Targets) == 1 {
					t.Platform = f.Targets[0].Platform
				}
				if t.Arch == "" && len(f.Arches) == 1 && !m.TargetsPartial {
					t.Arch = string(f.Arches[0])
				}
				if t.Libc == "" {
					t.Libc = string(f.Libc)
				}
				targets = append(targets, t)
			}
			if !m.TargetsPartial && !targetsAgree(f.Targets, targets) {
				f.Conflicts = appendUnique(f.Conflicts, ConflictFilenameTargets)
			}
			f.Targets = specificTargets(targets)
		} else if m.TargetsPartial {
			f.Targets = nil
		}
		for _, e := range m.Evidence {
			if e.Source != "filename" {
				f.Evidence = appendUnique(f.Evidence, e.Source+": "+e.Field+"="+e.Value)
			}
		}
	}
	if f.Extension == "appimage" && f.LauncherArch != "" && len(f.Arches) > 0 && !f.HasArch(Arch(f.LauncherArch)) {
		f.Conflicts = appendUnique(f.Conflicts, "AppImage launcher CPU conflicts with filename")
	}
	if f.Extension == "appimage" && f.LauncherArch != "" {
		for i := range f.Targets {
			if f.Targets[i].Arch == "" {
				f.Targets[i].Arch = f.LauncherArch
			}
		}
	}
	if f.Extension == "appimage" && f.LauncherArch != "" && len(f.Targets) > 0 &&
		!slices.ContainsFunc(f.Targets, func(t github.ArtifactTarget) bool { return t.Arch == f.LauncherArch }) {
		f.Conflicts = appendUnique(f.Conflicts, "AppImage launcher CPU conflicts with payload")
	}
	if f.Extension == "appimage" && f.LauncherArch != "" {
		f.Targets = slices.DeleteFunc(f.Targets, func(t github.ArtifactTarget) bool { return t.Arch != f.LauncherArch })
	}
	// Default DMGs to universal only where filename and metadata leave CPU unspecified.
	if f.Extension == "dmg" {
		for i, target := range f.Targets {
			if target.Platform == string(MacOS) && target.Arch == "" {
				f.Targets[i].Arch = string(AMD64)
				target.Arch = string(ARM64)
				f.Targets = append(f.Targets, target)
				f.AssumedUniversal = true
			}
		}
	}
	f.Source = f.Role == "source"
	return f
}

// filenameRole checks sidecar suffixes first: source.tar.gz.sha256 is a
// checksum (metadata), not source code, whatever its base name says.
func filenameRole(f ArtifactFacts) string {
	for _, suffix := range []string{".sha256", ".sha512", ".md5", ".sig", ".asc", ".minisig", ".blockmap", ".yml", ".yaml", ".json"} {
		if strings.HasSuffix(f.Canonical, suffix) {
			return "metadata"
		}
	}
	if f.Source {
		return "source"
	}
	for _, tok := range []string{"symbols", "pdb", "pdbs", "dsym", "dsyms", "dbsym", "debuginfo", "debugsymbols", "debug-symbols"} {
		if hasBoundedKeyword(f.Canonical, tok) {
			return "debug"
		}
	}
	if f.Kind == KindInstaller {
		return "installer"
	}
	if f.Kind == KindPackage || f.Kind == KindExecutable || len(f.Platforms) > 0 {
		return "application"
	}
	return "unknown"
}

func filenameTargets(f ArtifactFacts) []github.ArtifactTarget {
	platforms := slices.Clone(f.Platforms)
	if androidWithLinuxHost(f) {
		platforms = []Platform{Android}
	}
	if len(platforms) == 0 && f.FormatPlatform != "" {
		platforms = []Platform{f.FormatPlatform}
	}
	if len(platforms) == 0 {
		platforms = []Platform{""}
	}
	arches := f.Arches
	if len(arches) == 0 {
		arches = []Arch{UnknownArch}
	}
	var out []github.ArtifactTarget
	for _, p := range platforms {
		for _, a := range arches {
			if p != "" || a != "" {
				out = append(out, github.ArtifactTarget{Platform: string(p), Arch: string(a), Libc: string(f.Libc)})
			}
		}
	}
	return out
}

func targetsAgree(a, b []github.ArtifactTarget) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	covers := func(from, to []github.ArtifactTarget) bool {
		for _, x := range from {
			matched := false
			for _, y := range to {
				if (x.Platform == "" || y.Platform == "" || x.Platform == y.Platform) &&
					(x.Arch == "" || y.Arch == "" || x.Arch == y.Arch) &&
					(x.Libc == "" || y.Libc == "" || x.Libc == y.Libc || x.Libc == "static" || y.Libc == "static") {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		return true
	}
	return covers(a, b) && covers(b, a)
}

// specificTargets removes broad structural facts once a header fills their gaps.
func specificTargets(targets []github.ArtifactTarget) []github.ArtifactTarget {
	var out []github.ArtifactTarget
	for i, t := range targets {
		subsumed := false
		for j, other := range targets {
			if i == j || t == other {
				continue
			}
			if (t.Platform == "" || t.Platform == other.Platform) && (t.Arch == "" || t.Arch == other.Arch) && (t.Libc == "" || t.Libc == other.Libc) {
				subsumed = true
				break
			}
		}
		if !subsumed && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// DescribeAsset is the shared record used by downloads, labels, and filters.
func DescribeAsset(asset github.Asset) github.ArtifactMetadata {
	f := FactsForAsset(asset)
	m := github.ArtifactMetadata{Targets: f.Targets, Role: f.Role, Status: f.Inspection, Conflicts: f.Conflicts, Evidence: []github.ArtifactEvidence{}}
	m.TargetsPartial, m.LauncherArch = f.TargetsPartial, f.LauncherArch
	for _, clue := range Classify(asset.Name).Evidence {
		m.Evidence = append(m.Evidence, github.ArtifactEvidence{Source: "filename", Field: "token", Value: clue})
	}
	if asset.ArchivePlatform != "" {
		m.Evidence = append(m.Evidence, github.ArtifactEvidence{Source: "zip-directory", Field: "platform", Value: asset.ArchivePlatform})
	}
	if asset.Artifact != nil {
		for _, e := range asset.Artifact.Evidence {
			if e.Source != "filename" && !slices.Contains(m.Evidence, e) {
				m.Evidence = append(m.Evidence, e)
			}
		}
	}
	if f.AssumedUniversal {
		m.Evidence = append(m.Evidence, assumedUniversal)
	}
	if m.Targets == nil {
		m.Targets = []github.ArtifactTarget{}
	}
	return m
}

// WithSiblingCPUs treats an assumed-universal DMG as Intel when the same product
// also ships an arm64 DMG and no Intel DMG. CPUs read from the file or its
// manifest are not assumed, so they stay. The input is not changed.
func WithSiblingCPUs(assets []github.Asset) []github.Asset {
	arm, intel := map[string]bool{}, map[string]bool{}
	for _, a := range assets {
		if f := Classify(a.Name); f.Extension == "dmg" && f.HasArch(ARM64) != f.HasArch(AMD64) {
			key := dmgProduct(f.Canonical)
			arm[key] = arm[key] || f.HasArch(ARM64)
			intel[key] = intel[key] || f.HasArch(AMD64)
		}
	}
	if len(arm) == 0 {
		return assets
	}
	out := slices.Clone(assets)
	for i, a := range out {
		f := FactsForAsset(a)
		if key := dmgProduct(f.Canonical); !f.AssumedUniversal || !arm[key] || intel[key] {
			continue
		}
		m := DescribeAsset(a)
		m.Targets = slices.DeleteFunc(m.Targets, func(t github.ArtifactTarget) bool { return t.Arch == string(ARM64) })
		m.Evidence = slices.DeleteFunc(m.Evidence, func(e github.ArtifactEvidence) bool { return e == assumedUniversal })
		m.Evidence = append(m.Evidence, github.ArtifactEvidence{Source: "release", Field: "arch", Value: "amd64, next to an arm64 DMG"})
		out[i].Artifact = &m
	}
	return out
}

// dmgProduct is a DMG name without its OS and CPU words, so builds of one
// product and version compare equal. A bare "64" means x64 (v2rayN-macos-64.dmg).
func dmgProduct(canonical string) string {
	words := strings.FieldsFunc(strings.TrimSuffix(canonical, ".dmg"), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(slices.DeleteFunc(words, func(w string) bool {
		if slices.Contains([]string{"64", "apple", "silicon", "universal"}, w) || slices.Contains(platformAliases(MacOS), w) {
			return true
		}
		for _, arch := range []Arch{AMD64, ARM64, ARM, X86} {
			if slices.Contains(catalog.Architectures[string(arch)], w) {
				return true
			}
		}
		return false
	}), " ")
}

// NeedsVerification blocks unchecked launchers and CPUs absent from a partial
// sample. A matching observed target remains useful without claiming completeness.
func NeedsVerification(f ArtifactFacts, platform Platform, arch Arch, libc Libc) bool {
	if f.Source || f.NonNative || f.Role == "metadata" || f.Role == "debug" || f.Inspection == "failed" {
		return false
	}
	if platform != Unknown && (f.FormatPlatform != "" && f.FormatPlatform != platform ||
		f.TargetsPartial && IncompatiblePlatform(f, platform)) {
		return false
	}
	if f.Extension == "appimage" && f.LauncherArch == "" {
		return true
	}
	if !f.TargetsPartial {
		return false
	}
	for _, t := range f.Targets {
		_, emulated := EmulationRank(platform, arch, Arch(t.Arch))
		if t.Platform == string(platform) && arch != UnknownArch &&
			(t.Arch == string(arch) || emulated) &&
			(libc == LibcAny || t.Libc == string(libc) || t.Libc == "static") {
			return false
		}
	}
	return true
}
