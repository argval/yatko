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
	for name, data := range map[string]string{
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
