package wsauditstore

import (
	"context"
	"io"
	"sync"
	"time"
)

// ReadStats counts the work ReadPage did for one request.
type ReadStats struct {
	// QueueWait is time spent waiting on the writer queue: the read barrier and
	// the learned-coverage publication.
	QueueWait time.Duration
	// Attempts counts page scans, one per pageAttempt call: a decoded page
	// cache hit is none, and a retry after a rejected fence adds one only when
	// it scans again.
	Attempts int
	// SegmentsVisited counts segments the selection scan considered, metadata
	// cache hits and call index skips included, once for each attempt and pass
	// that considers them. An archive left out by its seal time or the scan
	// budget is not counted.
	SegmentsVisited int
	// ArchivesOpened counts archive opens of the metadata, context and decode
	// passes.
	ArchivesOpened int
	// BytesInflated is the decompressed bytes those passes read from gzip.
	BytesInflated int64
}

func (s *ReadStats) add(o ReadStats) {
	s.QueueWait += o.QueueWait
	s.Attempts += o.Attempts
	s.SegmentsVisited += o.SegmentsVisited
	s.ArchivesOpened += o.ArchivesOpened
	s.BytesInflated += o.BytesInflated
}

// The recording methods take a nil receiver, which counts nothing and reads no
// clock. A ReadStats is owned by the one goroutine running the scan.

func (s *ReadStats) attempt() {
	if s != nil {
		s.Attempts++
	}
}

func (s *ReadStats) segmentVisited() {
	if s != nil {
		s.SegmentsVisited++
	}
}

func (s *ReadStats) archiveOpened() {
	if s != nil {
		s.ArchivesOpened++
	}
}

func (s *ReadStats) waitStart() time.Time {
	if s == nil {
		return time.Time{}
	}
	return time.Now()
}

func (s *ReadStats) waited(start time.Time) {
	if s != nil {
		s.QueueWait += time.Since(start)
	}
}

// inflated wraps a gzip stream to count what is read from it, so an early stop
// or a failed stream still counts what was inflated.
func (s *ReadStats) inflated(src io.Reader) io.Reader {
	if s == nil {
		return src
	}
	return &inflateCounter{src: src, stats: s}
}

type inflateCounter struct {
	src   io.Reader
	stats *ReadStats
}

func (r *inflateCounter) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	r.stats.BytesInflated += int64(n)
	return n, err
}

// ReadCollector totals the ReadStats of every ReadPage call made with its
// context. It is safe for concurrent use; the zero value is ready.
type ReadCollector struct {
	mu    sync.Mutex
	stats ReadStats
}

// Snapshot returns the totals so far.
func (c *ReadCollector) Snapshot() ReadStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *ReadCollector) merge(s ReadStats) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.add(s)
}

type readCollectorKey struct{}

// WithReadCollector returns a context whose ReadPage calls count into c. The
// collector stays out of EventReadQuery, whose encoding keys the page cache.
func WithReadCollector(ctx context.Context, c *ReadCollector) context.Context {
	return context.WithValue(ctx, readCollectorKey{}, c)
}

func readCollector(ctx context.Context) *ReadCollector {
	c, _ := ctx.Value(readCollectorKey{}).(*ReadCollector)
	return c
}
