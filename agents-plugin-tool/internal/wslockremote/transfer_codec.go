package wslockremote

import (
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

func isPrecompressed(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".gz", ".tgz", ".zst", ".7z", ".xz", ".bz2", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".whl", ".jar", ".mp4", ".mkv", ".woff2", ".pdf", ".br":
		return true
	}
	return false
}
func classifyContent(entries []entry, skip func(entry) bool) (contentBytes, precompressedBytes int64) {
	for _, e := range entries {
		if e.Type != "file" || (skip != nil && skip(e)) {
			continue
		}
		contentBytes += e.Size
		if isPrecompressed(e.Path) {
			precompressedBytes += e.Size
		}
	}
	return
}
func chooseCodec(tier CompressionTier, contentBytes, precompressedBytes int64) string {
	if tier <= TierOff || contentBytes < CompressionFloorBytes || float64(precompressedBytes) >= PrecompressedDominance*float64(contentBytes) {
		return CodecNone
	}
	return CodecZstd
}

var transferEncoderPools [3]sync.Pool
var transferDecoderPool sync.Pool

// timedWireWriter sits beneath compression so encoder CPU is excluded from wire wait.
type timedWireWriter struct {
	dst       io.Writer
	now       func() time.Time
	bytes, ns int64
}

func (w *timedWireWriter) Write(p []byte) (int, error) {
	start := w.now()
	n, err := w.dst.Write(p)
	w.ns += w.now().Sub(start).Nanoseconds()
	w.bytes += int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

type transferSender struct {
	wire   *timedWireWriter
	enc    *zstd.Encoder
	pool   *sync.Pool
	writer io.Writer
	start  time.Time
	raw    int64
	err    error
	done   bool
	stats  TransferStats
}

func newTransferSender(dst io.Writer, codec string, tier CompressionTier, now func() time.Time) (*transferSender, error) {
	if now == nil {
		now = time.Now
	}
	s := &transferSender{wire: &timedWireWriter{dst: dst, now: now}, start: now()}
	s.writer = s.wire
	switch codec {
	case "", CodecNone:
	case CodecZstd:
		if tier < TierFastest || tier > TierBetter {
			tier = TierFastest
		}
		s.pool = &transferEncoderPools[int(tier)-1]
		if v := s.pool.Get(); v != nil {
			s.enc = v.(*zstd.Encoder)
			s.enc.Reset(s.wire)
		} else {
			levels := [...]zstd.EncoderLevel{zstd.SpeedFastest, zstd.SpeedDefault, zstd.SpeedBetterCompression}
			var err error
			s.enc, err = zstd.NewWriter(s.wire, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(zstdWindowSize), zstd.WithEncoderLevel(levels[int(tier)-1]))
			if err != nil {
				return nil, err
			}
		}
		s.writer = s.enc
	default:
		return nil, fmt.Errorf("unknown transfer codec %q", codec)
	}
	return s, nil
}
func (s *transferSender) Write(p []byte) (int, error) {
	if s.done {
		return 0, io.ErrClosedPipe
	}
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.writer.Write(p)
	s.raw += int64(n)
	s.err = err
	return n, err
}
func (s *transferSender) Finish() (TransferStats, error) {
	if !s.done {
		s.done = true
		if s.enc != nil {
			// Close flushes the frame end; only complete successful streams are pooled.
			if s.err == nil {
				s.err = s.enc.Close()
			}
			if s.err == nil {
				s.enc.Reset(nil)
				s.pool.Put(s.enc)
			}
			s.enc = nil
		}
		s.stats = TransferStats{WireBytes: s.wire.bytes, RawBytes: s.raw, WireIONs: s.wire.ns, StreamNs: s.wire.now().Sub(s.start).Nanoseconds()}
	}
	return s.stats, s.err
}
func (s *transferSender) Abort() {
	if !s.done {
		s.done = true
		s.err = io.ErrClosedPipe
		s.enc = nil
	}
}

type transferReceiver struct {
	reader   io.Reader
	dec      *zstd.Decoder
	err      error
	released bool
}

func newTransferReceiver(src io.Reader, codec string) (*transferReceiver, error) {
	r := &transferReceiver{reader: src}
	switch codec {
	case "", CodecNone:
	case CodecZstd:
		var err error
		if v := transferDecoderPool.Get(); v != nil {
			r.dec = v.(*zstd.Decoder)
			err = r.dec.Reset(src)
		} else {
			r.dec, err = zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(MaxBulkWindow), zstd.WithDecoderLowmem(true))
		}
		if err != nil {
			return nil, err
		}
		r.reader = r.dec
	default:
		return nil, fmt.Errorf("unknown transfer codec %q", codec)
	}
	return r, nil
}
func (r *transferReceiver) Read(p []byte) (int, error) {
	if r.released {
		return 0, io.ErrClosedPipe
	}
	n, err := r.reader.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}
func (r *transferReceiver) Finish() error {
	if !r.released && r.dec != nil && r.err == nil {
		_, r.err = io.Copy(io.Discard, r)
	}
	r.Release()
	return r.err
}
func (r *transferReceiver) Release() {
	if r.released {
		return
	}
	r.released = true
	if r.dec != nil {
		// Close permanently disables a decoder. Reset(nil) detaches the old source.
		if r.err == nil {
			if err := r.dec.Reset(nil); err == nil {
				transferDecoderPool.Put(r.dec)
			}
		}
		r.dec = nil
	}
}
