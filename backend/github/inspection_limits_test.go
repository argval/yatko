package github

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// overlappingFatMachO points 8 universal slices at one 1 MiB Mach-O whose load
// commands are all LC_BUILD_VERSION: 699,040 evidence rows without a cap.
func overlappingFatMachO() []byte {
	b := make([]byte, 1<<20+4096)
	be, le := binary.BigEndian, binary.LittleEndian
	be.PutUint32(b, 0xcafebabe)
	be.PutUint32(b[4:], 8)
	for i := range 8 {
		a := b[8+20*i:]
		be.PutUint32(a, 0x01000007)
		be.PutUint32(a[8:], 4096)
		be.PutUint32(a[12:], 1<<20)
	}
	s := b[4096:]
	n := (1<<20 - 32) / 12
	le.PutUint32(s, 0xfeedfacf)
	le.PutUint32(s[4:], 0x01000007)
	le.PutUint32(s[12:], 2)
	le.PutUint32(s[16:], uint32(n))
	le.PutUint32(s[20:], uint32(n*12))
	for i := range n {
		c := s[32+12*i:]
		le.PutUint32(c, 0x32)
		le.PutUint32(c[4:], 12)
		le.PutUint32(c[8:], 1)
	}
	return b
}

// manyInterpELF holds 256 PT_INTERP headers with different values, so every
// row is distinct and only the row cap can stop it.
func manyInterpELF() []byte {
	b := elfFixture(0, elf.ET_EXEC, "", true)[:64]
	le := binary.LittleEndian
	le.PutUint16(b[56:], 256)
	const data = 64 + 256*56
	for i := range 256 {
		p := make([]byte, 56)
		le.PutUint32(p, uint32(elf.PT_INTERP))
		le.PutUint64(p[8:], uint64(data+i*4))
		le.PutUint64(p[32:], 4)
		b = append(b, p...)
	}
	for i := range 256 {
		b = append(b, fmt.Sprintf("%04d", i)...)
	}
	return b
}

func TestInspectionEvidenceIsBounded(t *testing.T) {
	longName := strings.Repeat("d/", 40<<10) + "tool"
	for _, tc := range []struct {
		name    string
		data    []byte
		targets []ArtifactTarget
		partial bool
	}{
		{"tool", overlappingFatMachO(), []ArtifactTarget{{Platform: "macos", Arch: "amd64"}}, false},
		{"tool-elf", manyInterpELF(), nil, true},
		{"tool.tar.gz", tarGzFixture(t, tarEntry{longName, 0o755, manyInterpELF()}, tarEntry{longName + "2", 0o755, manyInterpELF()}), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newFakeDownloads(t)
			m, err := s.client().InspectArtifact(context.Background(), s.add(tc.name, tc.data))
			if err != nil {
				t.Fatal(err)
			}
			j, _ := json.Marshal(m)
			if len(m.Evidence) > maxEvidence || len(j) > 256<<10 {
				t.Errorf("%d evidence rows, %d bytes of JSON", len(m.Evidence), len(j))
			}
			if tc.targets != nil && !slices.Equal(m.Targets, tc.targets) {
				t.Errorf("targets = %v", m.Targets)
			}
			if m.TargetsPartial != tc.partial {
				t.Errorf("partial = %v, want %v", m.TargetsPartial, tc.partial)
			}
		})
	}
}

// emptyXZBlocks repeats a 16-byte block that holds no data but declares an
// 8 MiB dictionary.
func emptyXZBlocks(total int) []byte {
	b := []byte("\xfd7zXZ\x00\x00\x00")
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(b[6:8]))
	h := []byte{2, 0, 0x21, 1, 22, 0, 0, 0}
	h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h))
	return append(b, bytes.Repeat(append(h, 0, 0, 0, 0), (total-len(b))/16)...)
}

func TestXZEmptyBlocksStopEarly(t *testing.T) {
	for _, name := range []string{"tool.xz", "tool.tar.xz"} {
		t.Run(name, func(t *testing.T) {
			s := newFakeDownloads(t)
			asset := s.add(name, emptyXZBlocks(256<<10))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			m, err := s.client().InspectArtifact(context.Background(), asset)
			runtime.ReadMemStats(&after)
			if err != nil || len(m.Targets) != 0 {
				t.Fatalf("err=%v metadata=%+v", err, m)
			}
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 1<<30 {
				t.Fatalf("allocated %d MiB", alloc>>20)
			}
		})
	}
}

func TestInspectionPanicBecomesMalformed(t *testing.T) {
	c := &Client{httpClient: &http.Client{Transport: archiveTransport(func(*http.Request) (*http.Response, error) { panic("decoder bug") })}}
	asset := newFakeDownloads(t).add("tool", make([]byte, 4096))
	if m, err := c.InspectArtifact(context.Background(), asset); !errors.Is(err, ErrMalformedArtifact) || m.Status != "failed" {
		t.Fatalf("err=%v metadata=%+v", err, m)
	}
}

// 7z has no shallow reader. It must be reported as unsupported, without a
// download and without being taken for a raw binary with a version suffix.
func TestSevenZipIsUnsupported(t *testing.T) {
	s := newFakeDownloads(t)
	m, err := s.client().InspectArtifact(context.Background(), s.add("App-Win.7Z", make([]byte, 4096)))
	if err != nil || m.Status != "unsupported" || m.TargetsPartial || s.requests != 0 || Inspectable("App-Win.7Z") {
		t.Fatalf("err=%v requests=%d metadata=%+v", err, s.requests, m)
	}
}

// Bytes already downloaded must not keep a decoder running past the deadline.
func TestInspectionStopsAtDeadlineOnCachedBytes(t *testing.T) {
	s := newFakeDownloads(t)
	asset := s.add("tool", make([]byte, 4096))
	ctx, cancel := context.WithCancel(context.Background())
	f := s.client().openAsset(ctx, asset.BrowserDownloadURL, asset.Size)
	if _, err := f.ReadAt(make([]byte, 16), 0); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := f.ReadAt(make([]byte, 16), 0); !errors.Is(err, context.Canceled) || !errors.Is(f.err, context.Canceled) {
		t.Fatalf("cached read after cancel: err=%v f.err=%v", err, f.err)
	}
}

// A real multi-block file (xz -T0 with its smallest 1 MiB blocks) whose program
// sits behind 6 MiB of other data must still be identified.
func TestXZToolMultiBlockTar(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz is not installed")
	}
	tarball := plainTar(t, tarEntry{"docs.dat", 0o644, make([]byte, 6<<20)},
		tarEntry{"tool", 0o755, elfFixture(0, elf.ET_DYN, "/lib/ld-musl-x86_64.so.1", false)})
	for _, args := range [][]string{{"-T0", "-0"}, {"-T0", "-6"}, {"-T1", "-6", "--block-size=131072"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			cmd := exec.Command("xz", append(args, "-c")...)
			cmd.Stdin = bytes.NewReader(tarball)
			data, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			s := newFakeDownloads(t)
			m, err := s.client().InspectArtifact(context.Background(), s.add("tool.tar.xz", data))
			if err != nil || !slices.Equal(m.Targets, []ArtifactTarget{{Platform: "linux", Arch: "amd64", Libc: "musl"}}) {
				t.Fatalf("err=%v metadata=%+v", err, m)
			}
		})
	}
}

func TestHostileManifestsAreRejectedOrBounded(t *testing.T) {
	inv := inventory{byName: map[string]bool{"app.zip": true}}
	block := "version: 1\npath: app.zip\n"
	for i := range maxYAMLDepth + 1 {
		block += strings.Repeat(" ", i) + "child:\n"
	}
	for name, data := range map[string]string{
		"deep block":        block,
		"nil pointer panic": "files: !00\n000000000",
		"deep flow":         strings.Repeat("[", 200<<10),
		"deep maps":         strings.Repeat("{a: ", 50<<10),
		"deep sequences":    strings.Repeat("- ", 100<<10),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseElectronUpdate("latest.yml", []byte(data), ArtifactTarget{Platform: "windows"}, inv); !errors.Is(err, ErrMalformedArtifact) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	var many strings.Builder
	many.WriteString(`{"dist_version":"1","artifacts":{`)
	for i := range 20_000 {
		fmt.Fprintf(&many, `"%d":{"name":"app.zip","kind":"k%d","target_triples":["cpu%d-os%d"]},`, i, i, i, i)
	}
	many.WriteString(`"z":{}}}`)
	start := time.Now()
	got, err := parseDistManifest("dist-manifest.json", []byte(many.String()), inv)
	m := got["app.zip"]
	if err != nil || len(m.Evidence) > maxEvidence || len(m.Targets) > maxEvidence || !m.TargetsPartial {
		t.Fatalf("err=%v rows=%d targets=%d partial=%v", err, len(m.Evidence), len(m.Targets), m.TargetsPartial)
	}
	t.Logf("parsed in %v", time.Since(start))
}

func TestLongTauriTargetsAreBounded(t *testing.T) {
	platforms := map[string]map[string]string{}
	for i := range maxEvidence + 1 {
		key := strings.Repeat("x", maxEvidenceText) + fmt.Sprint(i)
		platforms[key] = map[string]string{"url": "app.zip", "signature": "signed"}
	}
	data, err := json.Marshal(map[string]any{"version": "1", "platforms": platforms})
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseTauriUpdate("latest.json", data, inventory{byName: map[string]bool{"app.zip": true}})
	m := got["app.zip"]
	if err != nil || len(m.Targets) > maxEvidence || !m.TargetsPartial {
		t.Fatalf("err=%v targets=%d partial=%v", err, len(m.Targets), m.TargetsPartial)
	}
}

// GitHub redirects every download. Later ranges must go straight to the signed
// URL, and back to the original one when the signature has expired.
func TestRangesReuseRedirectTarget(t *testing.T) {
	const signed = "https://release-assets.githubusercontent.com/signed/"
	data := make([]byte, 5<<20)
	open := func(t *testing.T) (*fakeDownloads, *remoteFile, Asset) {
		s := newFakeDownloads(t)
		asset := s.add("tool.bin", data)
		s.files[signed+"1"] = data
		s.redirects[asset.BrowserDownloadURL] = signed + "1"
		return s, s.client().openAsset(context.Background(), asset.BrowserDownloadURL, asset.Size), asset
	}
	read := func(t *testing.T, f *remoteFile, off int64) {
		t.Helper()
		if _, err := f.ReadAt(make([]byte, 16), off); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("reuse", func(t *testing.T) {
		s, f, _ := open(t)
		for i := range int64(3) {
			read(t, f, i<<20)
		}
		if got := strings.Join(s.hosts, " "); got != "github.com"+strings.Repeat(" release-assets.githubusercontent.com", 3) {
			t.Fatalf("hosts = %s", got)
		}
	})
	t.Run("expired", func(t *testing.T) {
		s, f, asset := open(t)
		read(t, f, 0)
		delete(s.files, signed+"1") // now 404
		s.files[signed+"2"], s.redirects[asset.BrowserDownloadURL] = data, signed+"2"
		read(t, f, 1<<20)
		read(t, f, 2<<20)
		if s.requests != 6 || f.requests != 4 {
			t.Fatalf("round trips = %d, budgeted requests = %d", s.requests, f.requests)
		}
	})
	t.Run("expired without budget", func(t *testing.T) {
		s, f, _ := open(t)
		read(t, f, 0)
		delete(s.files, signed+"1")
		f.requests = inspectMaxRequests - 1
		// A failed download is temporary; it must not be reported as a size limit.
		if _, err := f.ReadAt(make([]byte, 16), 1<<20); err == nil || errors.Is(err, errInspectLimit) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("foreign host", func(t *testing.T) {
		s, f, asset := open(t)
		s.redirects[asset.BrowserDownloadURL] = "https://evil.example/x"
		if _, err := f.ReadAt(make([]byte, 16), 0); err == nil || slices.Contains(s.hosts, "evil.example") {
			t.Fatalf("err=%v hosts=%v", err, s.hosts)
		}
	})
}

func TestSequentialReadsGrowWithinBudget(t *testing.T) {
	s := newFakeDownloads(t)
	asset := s.add("tool.bin", make([]byte, 8<<20))
	f := s.client().openAsset(context.Background(), asset.BrowserDownloadURL, asset.Size)
	n, err := io.CopyBuffer(struct{ io.Writer }{io.Discard}, struct{ io.Reader }{io.NewSectionReader(f, 0, f.size)}, make([]byte, 4096))
	if !errors.Is(err, errInspectLimit) || n != inspectMaxBytes || f.bytes != inspectMaxBytes || f.requests != 5 {
		t.Fatalf("read %d bytes in %d requests (%d budgeted): %v", n, f.requests, f.bytes, err)
	}
	// Scattered reads keep the small minimum span.
	f = s.client().openAsset(context.Background(), asset.BrowserDownloadURL, asset.Size)
	for _, off := range []int64{4 << 20, 2 << 20, 6 << 20} {
		if _, err := f.ReadAt(make([]byte, 16), off); err != nil {
			t.Fatal(err)
		}
	}
	if f.bytes != 3*inspectSpan {
		t.Fatalf("scattered reads used %d bytes", f.bytes)
	}
}
