package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
	"golang.org/x/sync/errgroup"
)

// Manifest bounds: cargo-dist manifests embed release notes; Electron update
// files are a few KB, so YAML gets a much smaller cap.
const (
	maxDistManifestBytes = 2 << 20
	maxUpdateYAMLBytes   = 256 << 10
	maxManifests         = 8
	manifestDownloads    = 4   // manifests downloaded at the same time
	maxYAMLDepth         = 32  // update files need about 4 levels
	maxTripleBytes       = 128 // longer target triples are not real ones
)

// ErrManifestDownload marks a manifest that could not be downloaded this time.
// Its facts are missing, so the result must not be kept as complete.
var ErrManifestDownload = errors.New("manifest download failed")

// electronUpdateFile matches electron-builder channel files: latest.yml
// (Windows, any arch), latest-mac.yml (macOS, any arch), latest-linux.yml
// (x64), and latest-linux-{arm64,arm,ia32}.yml. armv7l is an older spelling.
var electronUpdateFile = regexp.MustCompile(`^(?:latest|beta|alpha)(-mac|-linux(?:-(arm64|arm|armv7l|ia32))?)?\.yml$`)

// ReleaseMetadata reads publisher manifests uploaded with the release
// (cargo-dist dist-manifest.json, electron-builder latest*.yml) and returns
// facts keyed by exact existing asset Name. Manifest entries only corroborate
// assets already in the inventory: names must match exactly, and absolute
// URLs must equal an asset's BrowserDownloadURL or REST asset URL. No URL is built or followed
// beyond the manifest assets themselves. Errors (ErrManifestDownload, malformed,
// or refused) are joined; facts from other manifests are still returned.
func (c *Client) ReleaseMetadata(ctx context.Context, assets []Asset) (map[string]ArtifactMetadata, error) {
	inv := inventory{byName: map[string]bool{}, byURL: map[string]string{}}
	for _, a := range assets {
		inv.byName[a.Name] = true
		inv.byURL[a.BrowserDownloadURL] = a.Name
		// Tauri's GitHub action writes REST asset URLs (…/releases/assets/<id>).
		if rest, ok := strings.CutPrefix(a.BrowserDownloadURL, "https://github.com/"); ok && a.ID > 0 {
			if parts := strings.SplitN(rest, "/", 3); len(parts) == 3 {
				inv.byURL[fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/assets/%d", parts[0], parts[1], a.ID)] = a.Name
			}
		}
	}
	type manifest struct {
		asset Asset
		limit int64
		parse func([]byte) (map[string]ArtifactMetadata, error)
		data  []byte
		err   error
	}
	var manifests []*manifest
	for _, a := range assets {
		mf := &manifest{asset: a, limit: maxUpdateYAMLBytes}
		if a.Name == "dist-manifest.json" {
			mf.limit, mf.parse = maxDistManifestBytes, func(b []byte) (map[string]ArtifactMetadata, error) { return parseDistManifest(a.Name, b, inv) }
		} else if a.Name == "latest.json" {
			mf.parse = func(b []byte) (map[string]ArtifactMetadata, error) { return parseTauriUpdate(a.Name, b, inv) }
		} else if g := electronUpdateFile.FindStringSubmatch(a.Name); g != nil {
			mf.parse = func(b []byte) (map[string]ArtifactMetadata, error) {
				return parseElectronUpdate(a.Name, b, electronTarget(g[1], g[2]), inv)
			}
		}
		if mf.parse != nil && len(manifests) < maxManifests {
			manifests = append(manifests, mf)
		}
	}
	var downloads errgroup.Group
	downloads.SetLimit(manifestDownloads)
	for _, mf := range manifests {
		downloads.Go(func() error {
			mf.data, mf.err = c.downloadManifest(ctx, mf.asset, mf.limit)
			return nil
		})
	}
	downloads.Wait()
	// Merge in asset order, so the result does not depend on download timing.
	out := map[string]ArtifactMetadata{}
	var errs []error
	for _, mf := range manifests {
		name, err := mf.asset.Name, mf.err
		self := ArtifactMetadata{Role: "metadata", Status: "inspected", Evidence: []ArtifactEvidence{{Source: name, Field: "manifest", Value: name}}}
		if err == nil {
			var facts map[string]ArtifactMetadata
			if facts, err = mf.parse(mf.data); err == nil {
				for name, fact := range facts {
					mergeManifestFact(out, name, fact)
				}
			}
		}
		if err != nil {
			self.Status = "failed"
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
		mergeManifestFact(out, name, self)
	}
	return out, errors.Join(errs...)
}

type inventory struct {
	byName map[string]bool
	byURL  map[string]string
}

// assetName resolves a manifest reference to an existing asset: an exact name,
// a percent-encoded bare name, or an absolute URL equal to an asset's download
// URL. Paths ("../x", "dir/x") and other URLs never match.
func (inv inventory) assetName(ref string) (string, bool) {
	if inv.byName[ref] {
		return ref, true
	}
	if name, ok := inv.byURL[ref]; ok {
		return name, true
	}
	if name, err := url.PathUnescape(ref); err == nil && !strings.ContainsAny(name, "/\\") && inv.byName[name] {
		return name, true
	}
	return "", false
}

func (c *Client) downloadManifest(ctx context.Context, a Asset, limit int64) ([]byte, error) {
	u, ok := releaseDownloadURL(a)
	if !ok {
		return nil, errors.New("not an uploaded GitHub release download")
	}
	if a.Size > limit {
		return nil, fmt.Errorf("manifest is %d bytes, limit %d", a.Size, limit)
	}
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	data, err := c.openAsset(ctx, u, a.Size).fetch(0, a.Size, a.Size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrManifestDownload, err)
	}
	return data, nil
}

// mergeManifestFact records conflicts across manifests. Distinct targets can
// have identical clipped evidence, so each list needs a separate bound.
func mergeManifestFact(out map[string]ArtifactMetadata, name string, fact ArtifactMetadata) {
	for i := range fact.Evidence {
		fact.Evidence[i].Value = clip(fact.Evidence[i].Value)
	}
	have, ok := out[name]
	if !ok {
		out[name] = fact
		return
	}
	if evidenceFull(&have) || len(have.Targets) >= maxEvidence {
		have.TargetsPartial = true
		out[name] = have
		return
	}
	if p, q := manifestPlatforms(have), manifestPlatforms(fact); len(p) > 0 && len(q) > 0 && !slices.Equal(p, q) {
		addConflict(&have, fmt.Sprintf("manifests disagree on platform: %v vs %v", p, q))
	}
	if have.Role != fact.Role && have.Role != "unknown" && fact.Role != "unknown" {
		addConflict(&have, fmt.Sprintf("manifests disagree on role: %s vs %s", have.Role, fact.Role))
	} else if have.Role == "unknown" {
		have.Role = fact.Role
	}
	for _, t := range fact.Targets {
		addTarget(&have, t)
	}
	addEvidence(&have, fact.Evidence...)
	have.TargetsPartial = have.TargetsPartial || fact.TargetsPartial
	for _, c := range fact.Conflicts {
		addConflict(&have, c)
	}
	out[name] = have
}

func addConflict(m *ArtifactMetadata, conflict string) {
	if conflict = clip(conflict); !slices.Contains(m.Conflicts, conflict) {
		m.Conflicts = append(m.Conflicts, conflict)
	}
}

func manifestPlatforms(m ArtifactMetadata) []string {
	var ps []string
	for _, t := range m.Targets {
		if t.Platform != "" && !slices.Contains(ps, t.Platform) {
			ps = append(ps, t.Platform)
		}
	}
	slices.Sort(ps)
	return ps
}

// distManifest is the subset of cargo-dist's DistManifest schema used here.
// Every field is optional upstream; artifacts maps ArtifactId to Artifact, and
// an artifact without name has no file. Unknown kinds and fields are ignored.
type distManifest struct {
	DistVersion string `json:"dist_version"`
	Artifacts   map[string]struct {
		Name          *string  `json:"name"`
		Kind          string   `json:"kind"`
		TargetTriples []string `json:"target_triples"`
	} `json:"artifacts"`
}

// distKindRole maps cargo-dist artifact kinds. "updater" is a self-update
// helper, so it is excluded from application downloads.
var distKindRole = map[string]string{
	"executable-zip":      "application",
	"updater":             "metadata",
	"installer":           "installer",
	"symbols":             "debug",
	"source-tarball":      "source",
	"checksum":            "metadata",
	"unified-checksum":    "metadata",
	"sbom":                "metadata",
	"omnibor-artifact-id": "metadata",
}

func parseDistManifest(source string, data []byte, inv inventory) (map[string]ArtifactMetadata, error) {
	var doc distManifest
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedArtifact, err)
	}
	if doc.Artifacts == nil {
		return nil, fmt.Errorf("%w: dist manifest has no artifacts map", ErrMalformedArtifact)
	}
	out := map[string]ArtifactMetadata{}
	for _, id := range slices.Sorted(maps.Keys(doc.Artifacts)) {
		art := doc.Artifacts[id]
		if art.Name == nil {
			continue
		}
		name, ok := inv.assetName(*art.Name)
		if !ok {
			continue // published elsewhere (Homebrew, npm) or not uploaded
		}
		m := ArtifactMetadata{Role: "metadata", Status: "inspected"}
		if role := distKindRole[art.Kind]; role != "" {
			m.Role = role
		}
		addEvidence(&m, ArtifactEvidence{Source: source, Field: "dist_version", Value: doc.DistVersion},
			ArtifactEvidence{Source: source, Field: "artifacts.kind", Value: art.Kind})
		for _, triple := range art.TargetTriples {
			if evidenceFull(&m) {
				break
			}
			if len(triple) > maxTripleBytes {
				continue
			}
			addEvidence(&m, ArtifactEvidence{Source: source, Field: "artifacts.target_triples", Value: triple})
			for _, t := range tripleTargets(triple) {
				addTarget(&m, t)
			}
		}
		mergeManifestFact(out, name, m)
	}
	return out, nil
}

// tripleTargets parses a Rust target triple (arch-vendor-os[-env]).
// cargo-dist adds -dynamic/-static to musl triples and universal2 for Mac.
func tripleTargets(triple string) []ArtifactTarget {
	arch, rest, ok := strings.Cut(triple, "-")
	if !ok {
		return nil
	}
	var t ArtifactTarget
	switch {
	case strings.Contains(rest, "apple-darwin"):
		t.Platform = "macos"
	case strings.HasPrefix(rest, "apple-ios"):
		t.Platform = "ios"
	case strings.Contains(rest, "windows"):
		t.Platform = "windows"
	case strings.Contains(rest, "linux-android"):
		t.Platform = "android"
	case strings.Contains(rest, "linux"):
		t.Platform = "linux"
		switch {
		case strings.HasSuffix(rest, "musl-static"):
			t.Libc = "static"
		case strings.Contains(rest, "musl"):
			t.Libc = "musl"
		case strings.Contains(rest, "gnu"):
			t.Libc = "gnu"
		}
	case strings.Contains(rest, "freebsd"):
		t.Platform = "freebsd"
	default:
		t.Platform = "target:" + rest
	}
	switch {
	case arch == "universal2" && t.Platform == "macos":
		a, b := t, t
		a.Arch, b.Arch = "amd64", "arm64"
		return []ArtifactTarget{a, b}
	case arch == "x86_64":
		t.Arch = "amd64"
	case arch == "aarch64", arch == "arm64":
		t.Arch = "arm64"
	case arch == "i686", arch == "i586", arch == "i386":
		t.Arch = "386"
	case strings.HasPrefix(arch, "arm"), strings.HasPrefix(arch, "thumbv7"):
		t.Arch = "arm"
	case strings.HasPrefix(arch, "riscv64"):
		t.Arch = "riscv64"
	default:
		t.Arch = arch
	}
	return []ArtifactTarget{t}
}

// electronUpdate is electron-builder's UpdateInfo. files[].url is a bare file
// name by default; path is the legacy single-file field. Windows packages
// (web installer payloads) are keyed by arch.
type electronUpdate struct {
	Version string `yaml:"version"`
	Files   []struct {
		URL string `yaml:"url"`
	} `yaml:"files"`
	Path     string `yaml:"path"`
	Packages map[string]struct {
		Path string `yaml:"path"`
	} `yaml:"packages"`
}

// electronTarget derives the target from the channel file suffix. Only Linux
// files carry an arch (x64 has no suffix); Windows and macOS files may list
// several arches, so arch stays unknown there.
func electronTarget(platform, arch string) ArtifactTarget {
	switch platform {
	case "":
		return ArtifactTarget{Platform: "windows"}
	case "-mac":
		return ArtifactTarget{Platform: "macos"}
	}
	t := ArtifactTarget{Platform: "linux", Arch: "amd64"}
	switch arch {
	case "arm64":
		t.Arch = "arm64"
	case "arm", "armv7l":
		t.Arch = "arm"
	case "ia32":
		t.Arch = "386"
	}
	return t
}

var electronPackageArch = map[string]string{"x64": "amd64", "ia32": "386", "arm64": "arm64"}

func parseElectronUpdate(source string, data []byte, target ArtifactTarget, inv inventory) (facts map[string]ArtifactMetadata, err error) {
	// The YAML package can panic on broken input, such as "files: !00\n000000000".
	defer func() {
		if p := recover(); p != nil {
			facts, err = nil, fmt.Errorf("%w: YAML decoder: %v", ErrMalformedArtifact, p)
		}
	}()
	// Update files need no YAML references and little nesting. Reject both before
	// decoding: expansion and nesting make its work grow faster than the input.
	var indents []int
	flow, entries, line := 0, 0, 0
	for _, tok := range lexer.Tokenize(string(data)) {
		if tok.Position.Line != line {
			line = tok.Position.Line
			indent := tok.Position.IndentNum
			for len(indents) > 0 && indents[len(indents)-1] >= indent {
				indents = indents[:len(indents)-1]
			}
			indents = append(indents, indent)
			entries = 0
		}
		if tok.Type != token.SequenceEntryType {
			entries = 0
		}
		switch tok.Type {
		case token.AnchorType, token.AliasType:
			return nil, fmt.Errorf("%w: YAML references are unsupported", ErrMalformedArtifact)
		case token.SequenceStartType, token.MappingStartType:
			flow++
		case token.SequenceEndType, token.MappingEndType:
			flow--
		case token.SequenceEntryType:
			entries++ // "- - -" nests on one line
		}
		if len(indents) > maxYAMLDepth || flow > maxYAMLDepth || entries > maxYAMLDepth {
			return nil, fmt.Errorf("%w: YAML nesting is too deep", ErrMalformedArtifact)
		}
	}
	var doc electronUpdate
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedArtifact, err)
	}
	if doc.Version == "" || (len(doc.Files) == 0 && doc.Path == "") {
		return nil, fmt.Errorf("%w: update info needs version and files", ErrMalformedArtifact)
	}
	out := map[string]ArtifactMetadata{}
	add := func(field, ref string, t ArtifactTarget) {
		name, ok := inv.assetName(ref)
		if !ok {
			return
		}
		// Some publishers list every platform's files in one channel file
		// (AFFiNE's latest.yml names its .dmg and .deb). The channel's OS
		// only describes files that do not name another OS themselves.
		if os := namedDesktopOS(name); os != "" && os != t.Platform {
			return
		}
		m := ArtifactMetadata{Role: "unknown", Status: "inspected", Targets: []ArtifactTarget{t},
			Evidence: []ArtifactEvidence{{Source: source, Field: field, Value: ref}}}
		mergeManifestFact(out, name, m)
	}
	for _, f := range doc.Files {
		add("files.url", f.URL, target)
	}
	if doc.Path != "" {
		add("path", doc.Path, target)
	}
	for _, arch := range slices.Sorted(maps.Keys(doc.Packages)) {
		p, t := doc.Packages[arch], target
		if a := electronPackageArch[arch]; a != "" && t.Platform == "windows" {
			t.Arch = a
		}
		add("packages."+clip(arch)+".path", p.Path, t)
	}
	return out, nil
}

// namedDesktopOS is the desktop OS a filename states through its format or a
// bounded OS token, or "" when it states none. It only rejects manifest claims.
func namedDesktopOS(name string) string {
	n := strings.ToLower(name)
	for os, suffixes := range map[string][]string{
		"macos":   {".dmg", ".pkg"},
		"linux":   {".deb", ".rpm", ".appimage", ".flatpak", ".snap"},
		"windows": {".exe", ".msi", ".msix", ".appx"},
	} {
		if hasAnySuffix(n, suffixes...) {
			return os
		}
	}
	tokens := strings.FieldsFunc(n, func(r rune) bool { return !('a' <= r && r <= 'z' || '0' <= r && r <= '9') })
	for _, tok := range tokens {
		switch tok {
		case "mac", "macos", "osx", "darwin":
			return "macos"
		case "linux":
			return "linux"
		case "win", "windows", "win32", "win64":
			return "windows"
		}
	}
	return ""
}
