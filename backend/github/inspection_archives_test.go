package github

import (
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// runInspector runs one inspector over a fake release download, as
// InspectArtifact would after dispatch.
func runInspector(t *testing.T, inspect func(*remoteFile, *ArtifactMetadata) error, data []byte) (ArtifactMetadata, error, *remoteFile) {
	t.Helper()
	s := newFakeDownloads(t)
	asset := s.add("asset", data)
	f := s.client().openAsset(context.Background(), asset.BrowserDownloadURL, asset.Size)
	m := ArtifactMetadata{Role: "unknown"}
	err := inspect(f, &m)
	if s.requests > inspectMaxRequests {
		t.Fatalf("requests = %d", s.requests)
	}
	return m, err, f
}

func hasEvidence(m ArtifactMetadata, prefix string) bool {
	return slices.ContainsFunc(m.Evidence, func(e ArtifactEvidence) bool { return strings.HasPrefix(e.Field, prefix) })
}

func plainTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(tarGzFixture(t, entries...)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func xzFixture(t *testing.T, data []byte, blockSize int64) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := xz.WriterConfig{DictCap: 1 << 16, BlockSize: blockSize}.NewWriter(&b)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// patchXZFilter rewrites the first block's LZMA2 filter ID and property byte
// and fixes the header CRC, so only the patched field is wrong.
func patchXZFilter(t *testing.T, data []byte, id, prop byte) []byte {
	t.Helper()
	data = slices.Clone(data)
	h := data[12 : 12+(int(data[12])+1)*4]
	i := bytes.Index(h, []byte{0x21, 0x01})
	if i < 0 {
		t.Fatal("no LZMA2 filter in block header")
	}
	h[i], h[i+2] = id, prop
	binary.LittleEndian.PutUint32(h[len(h)-4:], crc32.ChecksumIEEE(h[:len(h)-4]))
	return data
}

func zstdFixture(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := zstd.NewWriter(&b)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBoundedArchiveInspectors(t *testing.T) {
	musl := elfFixture(0, elf.ET_DYN, "/lib/ld-musl-x86_64.so.1", false)
	linux := []ArtifactTarget{{Platform: "linux", Arch: "amd64", Libc: "musl"}}
	tarball := plainTar(t, tarEntry{"tool/README.md", 0o644, bytes.Repeat([]byte("docs "), 400)}, tarEntry{"tool/tool", 0o755, musl})
	for _, tt := range []struct {
		name     string
		inspect  func(*remoteFile, *ArtifactMetadata) error
		data     []byte
		targets  []ArtifactTarget
		evidence string
	}{
		{"xz tar, multi-block", inspectXZTar, xzFixture(t, tarball, 1024), linux, "tar:tool/tool:elf.interp"},
		{"zstd tar", inspectZstdTar, zstdFixture(t, tarball), linux, "tar:tool/tool:elf.interp"},
		{"xz binary", inspectXZ, xzFixture(t, musl, 0), linux, "xz:elf.interp"},
		{"zstd binary", inspectZstd, zstdFixture(t, musl), linux, "zstd:elf.interp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, err, _ := runInspector(t, tt.inspect, tt.data)
			if err != nil || !slices.Equal(m.Targets, tt.targets) || m.Role != "application" {
				t.Fatalf("err=%v targets=%v role=%s evidence=%v", err, m.Targets, m.Role, m.Evidence)
			}
			if !hasEvidence(m, tt.evidence) {
				t.Fatalf("missing %s evidence in %v", tt.evidence, m.Evidence)
			}
		})
	}
}

// A declared 4 GiB xz dictionary is clamped, not allocated: the decode still
// works because the stream never reaches back further than its own output.
func TestXZHugeDictionaryIsClamped(t *testing.T) {
	musl := elfFixture(0, elf.ET_DYN, "/lib/ld-musl-x86_64.so.1", false)
	data := patchXZFilter(t, xzFixture(t, musl, 0), 0x21, 40)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	m, err, _ := runInspector(t, inspectXZ, data)
	runtime.ReadMemStats(&after)
	if err != nil || len(m.Targets) != 1 {
		t.Fatalf("err=%v targets=%v evidence=%v", err, m.Targets, m.Evidence)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 2*decoderDictMax {
		t.Fatalf("allocated %d bytes", alloc)
	}
}

func TestBoundedDecodersRefuseOrFail(t *testing.T) {
	musl := elfFixture(0, elf.ET_DYN, "/lib/ld-musl-x86_64.so.1", false)
	xzData := xzFixture(t, musl, 0)
	z := zstdFixture(t, musl)
	// Frame header declaring a 32 MiB window (descriptor 0x78), then an empty last raw block.
	bigWindow := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x78, 0x01, 0x00, 0x00}
	bomb := plainTar(t, tarEntry{"zeros", 0o644, make([]byte, 16<<20)}, tarEntry{"tool", 0o755, musl})

	for _, tt := range []struct {
		name     string
		inspect  func(*remoteFile, *ArtifactMetadata) error
		data     []byte
		failed   bool   // a malformed-content error is expected
		evidence string // otherwise: no targets and this note
	}{
		{"xz BCJ-like filter", inspectXZ, patchXZFilter(t, xzData, 0x04, 0), false, "xz.decoder"},
		{"zstd window over cap", inspectZstd, bigWindow, false, "zstd.decoder"},
		{"xz tar inflate cap", inspectXZTar, xzFixture(t, bomb, 0), false, "tar.listing"},
		{"zstd tar inflate cap", inspectZstdTar, zstdFixture(t, bomb), false, "tar.listing"},
		{"truncated xz", inspectXZ, xzData[:len(xzData)/2], true, ""},
		{"truncated zstd", inspectZstd, z[:len(z)/2], true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, err, _ := runInspector(t, tt.inspect, tt.data)
			if tt.failed {
				if err == nil || errors.Is(err, errInspectLimit) {
					t.Fatalf("err = %v, want decode failure (evidence %v)", err, m.Evidence)
				}
				return
			}
			if err != nil || len(m.Targets) != 0 || !hasEvidence(m, tt.evidence) {
				t.Fatalf("err=%v targets=%v evidence=%v", err, m.Targets, m.Evidence)
			}
		})
	}
}

func TestBoundedInspectorsReportTransportErrors(t *testing.T) {
	s := newFakeDownloads(t)
	asset := s.add("a.xz", xzFixture(t, make([]byte, 600), 0))
	s.status = 500
	f := s.client().openAsset(context.Background(), asset.BrowserDownloadURL, asset.Size)
	var m ArtifactMetadata
	if err := inspectXZ(f, &m); err == nil || f.err == nil || len(m.Evidence) != 0 {
		t.Fatalf("err=%v f.err=%v evidence=%v", err, f.err, m.Evidence)
	}
}
