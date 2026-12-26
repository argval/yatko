package github

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz/lzma"
)

// errUnsupportedCodec marks content the bounded decoders refuse: a filter or
// coder they do not implement, encryption, or a window above the memory cap.
// It wraps errInspectLimit, so callers report missing evidence, not malformed input.
var errUnsupportedCodec = fmt.Errorf("%w: unsupported codec", errInspectLimit)

// decoderDictMax caps any LZMA/LZMA2 dictionary or zstd window we allocate.
// Inspection never reads more than inspectMaxInflated output, so a larger
// dictionary could only be needed for bytes we would not read anyway.
const decoderDictMax = inspectMaxInflated

// xzMaxBlocks bounds dictionary allocations, one per block. xz -T0 writes blocks
// of at least 1 MiB, so inspectMaxInflated output needs only 8 of them.
const xzMaxBlocks = 64

var (
	inspectXZTar   = boundedTar("xz", newXZReader)
	inspectZstdTar = boundedTar("zstd", newZstdReader)
	inspectXZ      = boundedBinary("xz", newXZReader)
	inspectZstd    = boundedBinary("zstd", newZstdReader)
)

// boundedTar opens the decoder first so a refused codec becomes a note, then
// lists the tar like tarInspector. Mid-stream refusals mark the listing partial.
func boundedTar(kind string, open func(io.Reader) (io.Reader, error)) func(*remoteFile, *ArtifactMetadata) error {
	return func(f *remoteFile, m *ArtifactMetadata) error {
		r, err := open(io.NewSectionReader(f, 0, f.size))
		if err != nil {
			if decoderRefused(f, m, kind, err) {
				return nil
			}
			return err
		}
		return tarInspector(func(io.Reader) (io.Reader, error) { return r, nil })(f, m)
	}
}

// boundedBinary sniffs the decompressed head of a single compressed file.
func boundedBinary(kind string, open func(io.Reader) (io.Reader, error)) func(*remoteFile, *ArtifactMetadata) error {
	return func(f *remoteFile, m *ArtifactMetadata) error {
		r, err := open(io.NewSectionReader(f, 0, f.size))
		var head []byte
		if err == nil {
			if closer, ok := r.(io.Closer); ok {
				defer closer.Close()
			}
			head, err = io.ReadAll(io.LimitReader(r, inspectHeadBytes))
		}
		if err != nil && len(head) == 0 {
			if decoderRefused(f, m, kind, err) {
				return nil
			}
			return err
		}
		return sniffOrNote(bytes.NewReader(head), m, kind)
	}
}

// decoderRefused notes a decoder's own limit as missing evidence. Fetch budget
// and transport failures (f.err) stay errors so InspectArtifact reports them.
func decoderRefused(f *remoteFile, m *ArtifactMetadata, kind string, err error) bool {
	if f.err != nil || !errors.Is(err, errInspectLimit) {
		return false
	}
	note(m, "", kind+".decoder", err.Error())
	return true
}

// newZstdReader decodes zstd synchronously (no goroutines) and refuses frames
// whose window exceeds decoderDictMax before allocating history for them.
func newZstdReader(r io.Reader) (io.Reader, error) {
	d, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true),
		zstd.WithDecoderMaxWindow(decoderDictMax), zstd.WithDecoderMaxMemory(decoderDictMax))
	if err != nil {
		return nil, zstdErr(err)
	}
	return zstdReader{d}, nil
}

type zstdReader struct{ d *zstd.Decoder }

func (z zstdReader) Read(p []byte) (int, error) {
	n, err := z.d.Read(p)
	return n, zstdErr(err)
}

func (z zstdReader) Close() error {
	z.d.Close()
	return nil
}

func zstdErr(err error) error {
	if errors.Is(err, zstd.ErrWindowSizeExceeded) || errors.Is(err, zstd.ErrDecoderSizeExceeded) {
		return fmt.Errorf("%w: zstd window over %d bytes", errUnsupportedCodec, decoderDictMax)
	}
	return err
}

// newXZReader decodes an .xz stream's LZMA2-only blocks. It parses the
// container itself because the xz package allocates whatever dictionary the
// header declares; here the dictionary is clamped to decoderDictMax.
func newXZReader(r io.Reader) (io.Reader, error) { return newXZReaderDict(r, decoderDictMax) }

func newXZReaderDict(r io.Reader, maxDict int64) (io.Reader, error) {
	x := &xzReader{r: &countingReader{r: bufio.NewReader(r)}, maxDict: maxDict}
	var h [12]byte
	if _, err := io.ReadFull(x.r, h[:]); err != nil {
		return nil, fmt.Errorf("%w: xz stream header: %v", ErrMalformedArtifact, err)
	}
	if string(h[:6]) != "\xfd7zXZ\x00" || h[6] != 0 || h[7] > 0x0f || crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) {
		return nil, fmt.Errorf("%w: bad xz stream header", ErrMalformedArtifact)
	}
	if h[7] != 0 {
		x.check = 4 << ((h[7] - 1) / 3)
	}
	if err := x.nextBlock(); err != nil {
		if err != io.EOF { // a stream with no blocks is empty, not broken
			return nil, err
		}
		x.err = err
	}
	return x, nil
}

// xzReader reads blocks of one xz stream; the index and any concatenated
// stream after it are not read.
// ponytail: single stream only; multi-stream .xz files end at the first index.
type xzReader struct {
	r        *countingReader
	maxDict  int64
	blocks   int
	check    int
	block    io.Reader
	start    int64 // offset of the current block's compressed data
	compSize int64 // -1 when the block header omits it
	clamped  bool
	err      error
}

func (x *xzReader) Read(p []byte) (int, error) {
	for x.err == nil {
		n, err := x.block.Read(p)
		switch {
		case err == io.EOF:
			x.err = x.endBlock()
		case err != nil && x.clamped:
			// A clamped dictionary cannot tell corrupt data from a match
			// distance we chose not to support.
			x.err = fmt.Errorf("%w: xz dictionary over %d bytes: %v", errUnsupportedCodec, x.maxDict, err)
		case err != nil:
			x.err = err
		}
		if n > 0 || len(p) == 0 {
			return n, nil
		}
	}
	return 0, x.err
}

// nextBlock parses a block header and starts its LZMA2 decoder. It returns
// io.EOF at the index indicator.
func (x *xzReader) nextBlock() error {
	size, err := x.r.ReadByte()
	if err != nil {
		return fmt.Errorf("%w: xz block header: %v", ErrMalformedArtifact, err)
	}
	if size == 0 {
		return io.EOF
	}
	if x.blocks++; x.blocks > xzMaxBlocks {
		return fmt.Errorf("%w: more than %d xz blocks", errInspectLimit, xzMaxBlocks)
	}
	h := make([]byte, (int(size)+1)*4)
	h[0] = size
	if _, err := io.ReadFull(x.r, h[1:]); err != nil {
		return fmt.Errorf("%w: xz block header: %v", ErrMalformedArtifact, err)
	}
	body := h[:len(h)-4]
	if crc32.ChecksumIEEE(body) != binary.LittleEndian.Uint32(h[len(h)-4:]) || body[1]&0x3c != 0 {
		return fmt.Errorf("%w: bad xz block header", ErrMalformedArtifact)
	}
	flags, rest := body[1], body[2:]
	x.compSize, x.clamped = -1, false
	uncompressed := int64(-1)
	for _, bit := range []byte{0x40, 0x80} {
		if flags&bit == 0 {
			continue
		}
		v, n := binary.Uvarint(rest)
		if n <= 0 || v > 1<<62 {
			return fmt.Errorf("%w: bad xz block size", ErrMalformedArtifact)
		}
		rest = rest[n:]
		if bit == 0x40 {
			x.compSize = int64(v)
		} else {
			uncompressed = int64(v)
		}
	}
	// Only a lone LZMA2 filter (ID 0x21, one property byte). BCJ, delta and
	// other filter chains are refused rather than decoded wrongly.
	if flags&3 != 0 || len(rest) < 3 || rest[0] != 0x21 || rest[1] != 1 {
		return fmt.Errorf("%w: xz filter chain", errUnsupportedCodec)
	}
	dict, err := lzma.DecodeDictCap(rest[2])
	if err != nil {
		return fmt.Errorf("%w: xz: %v", ErrMalformedArtifact, err)
	}
	limit := clampDict(int64(dict), uncompressed, x.maxDict)
	x.clamped = int64(dict) > limit && (uncompressed < 0 || uncompressed > limit)
	x.start = x.r.n
	x.block, err = lzma.Reader2Config{DictCap: int(limit)}.NewReader2(x.r)
	return err
}

// endBlock skips block padding and the integrity check, then opens the next block.
func (x *xzReader) endBlock() error {
	n := x.r.n - x.start
	if x.compSize >= 0 && n != x.compSize {
		return fmt.Errorf("%w: xz block size mismatch", ErrMalformedArtifact)
	}
	tail := make([]byte, (4-n%4)%4+int64(x.check))
	if _, err := io.ReadFull(x.r, tail); err != nil {
		return fmt.Errorf("%w: xz block: %v", ErrMalformedArtifact, err)
	}
	if pad := tail[:(4-n%4)%4]; !bytes.Equal(pad, make([]byte, len(pad))) {
		return fmt.Errorf("%w: xz block padding", ErrMalformedArtifact)
	}
	return x.nextBlock()
}

// clampDict bounds a declared dictionary by maxDict and, when known,
// the output size (no match can reach further back than the output start).
func clampDict(dict, size, maxDict int64) int64 {
	limit := min(dict, maxDict)
	if size >= 0 {
		limit = min(limit, size)
	}
	return max(limit, lzma.MinDictCap)
}

// countingReader tracks the compressed offset; the LZMA2 decoder reads chunk
// payloads through it byte by byte, so the count is exact.
type countingReader struct {
	r *bufio.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (c *countingReader) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.n++
	}
	return b, err
}
