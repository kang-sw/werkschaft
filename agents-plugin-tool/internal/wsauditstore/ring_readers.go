package wsauditstore

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	idleSegmentReaders = 8
	segmentReaderTTL   = time.Minute
	staleSegmentTries  = 4
)

// errSegmentStale asks the caller to resnapshot even when publication fences
// are still exact: unlink precedes detach. The joined PathError is retained.
var errSegmentStale = errors.New("audit segment disappeared before lazy read")

// segmentReaders owns only resident RAW handles. Idle entries are ordered by
// final release, with O(1) admission/removal. Active borrows are never evicted.
// mu protects pooled readers, but is never held across open or close.
type segmentReaders struct {
	mu   sync.Mutex
	now  func() time.Time
	idle list.List
}

// segmentReader starts with one ring reference and no file. Snapshots retain
// its identity under view, then ensure it outside view. Retirement removes the
// ring reference, preserving already-open handles until the last borrower ends.
// A nil pool keeps the standalone, already-open selection reader convention.
type segmentReader struct {
	mu       sync.Mutex // standalone readers only
	file     *os.File
	refs     int
	pool     *segmentReaders
	path     string
	retired  bool
	idle     *list.Element
	released time.Time
	opening  chan struct{}
}

func (r *ring) newReader(seq uint64) *segmentReader {
	return &segmentReader{pool: r.readerPool, path: filepath.Join(r.dir, segmentName(seq)), refs: 1}
}

// borrowReaders requires view held. No file is opened until selection finishes.
func (r *ring) borrowReaders(entries []eventIndex) (map[uint64]*segmentReader, error) {
	readers := make(map[uint64]*segmentReader)
	for _, e := range entries {
		if readers[e.segment] != nil {
			continue
		}
		rd := r.readers[e.segment]
		if rd == nil {
			for _, held := range readers {
				held.release()
			}
			return nil, errRingUnloaded
		}
		rd.retain()
		readers[e.segment] = rd
	}
	return readers, nil
}

func (rd *segmentReader) retain() {
	if p := rd.pool; p != nil {
		p.mu.Lock()
		rd.refs++
		p.removeIdle(rd)
		p.mu.Unlock()
		return
	}
	rd.mu.Lock()
	rd.refs++
	rd.mu.Unlock()
}

func (rd *segmentReader) release() {
	if p := rd.pool; p != nil {
		p.mu.Lock()
		rd.refs--
		var close []*os.File
		if rd.refs == 0 {
			p.takeFile(rd, &close)
		} else if rd.refs == 1 && !rd.retired && rd.file != nil {
			rd.released = p.now()
			rd.idle = p.idle.PushFront(rd)
			if p.idle.Len() > idleSegmentReaders {
				p.takeFile(p.idle.Back().Value.(*segmentReader), &close)
			}
		}
		p.mu.Unlock()
		closeSegmentFiles(close)
		return
	}
	rd.mu.Lock()
	rd.refs--
	last := rd.refs == 0
	rd.mu.Unlock()
	if last {
		_ = closeFile(rd.file)
	}
}

// retire is RAM-only under the pool lock. It never waits for a pending open;
// that opener discards its file if retirement overtook it.
func (rd *segmentReader) retire() {
	if p := rd.pool; p != nil {
		p.mu.Lock()
		rd.retired = true
		p.removeIdle(rd)
		rd.refs--
		var close []*os.File
		if rd.refs == 0 {
			p.takeFile(rd, &close)
		}
		p.mu.Unlock()
		closeSegmentFiles(close)
		return
	}
	rd.release()
}

func (p *segmentReaders) removeIdle(rd *segmentReader) {
	if rd.idle != nil {
		p.idle.Remove(rd.idle)
		rd.idle = nil
	}
}

func (p *segmentReaders) takeFile(rd *segmentReader, close *[]*os.File) {
	p.removeIdle(rd)
	if rd.file != nil {
		*close = append(*close, rd.file)
		rd.file = nil
	}
}

func closeSegmentFiles(files []*os.File) {
	for _, f := range files {
		_ = closeFile(f)
	}
}

func (p *segmentReaders) expire() {
	now := p.now()
	var close []*os.File
	p.mu.Lock()
	for tail := p.idle.Back(); tail != nil; tail = p.idle.Back() {
		rd := tail.Value.(*segmentReader)
		if now.Sub(rd.released) < segmentReaderTTL {
			break
		}
		p.takeFile(rd, &close)
	}
	p.mu.Unlock()
	closeSegmentFiles(close)
}

// ensure requires an active borrow. Only one opener runs per reader identity;
// waiters can cancel independently, and unrelated segments never wait on I/O.
func (rd *segmentReader) ensure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := rd.pool
	if p == nil {
		return nil
	}
	for {
		p.mu.Lock()
		if rd.file != nil {
			p.mu.Unlock()
			return nil
		}
		if rd.retired {
			p.mu.Unlock()
			return errRingUnloaded
		}
		if pending := rd.opening; pending != nil {
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-pending:
			}
			continue
		}
		rd.opening = make(chan struct{})
		p.mu.Unlock()

		f, err := openSegmentReader(rd.path)
		p.mu.Lock()
		// No new ring/sequence can inherit an old identity or its open.
		if err == nil && rd.retired {
			err = errRingUnloaded
		}
		if err == nil {
			rd.file = f
		}
		close(rd.opening)
		rd.opening = nil
		p.mu.Unlock()
		if err != nil {
			if f != nil {
				_ = closeFile(f)
			}
			if errors.Is(err, fs.ErrNotExist) {
				return errors.Join(errSegmentStale, err)
			}
			return err
		}
		return ctx.Err()
	}
}

func retrySegmentRead(err error) bool {
	return errors.Is(err, errRingUnloaded) || errors.Is(err, errSegmentStale)
}

// waitReadRetry keeps ENOENT retries short and preserves their original cause.
// Other publication churn retains the existing View retry policy.
func (s *Store) waitReadRetry(ctx context.Context, session string, attempt int, wait time.Duration, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(cause, errSegmentStale) && attempt >= staleSegmentTries {
		return fmt.Errorf("audit ring of session %s: lazy segment still unavailable after %d retries: %w", session, staleSegmentTries, cause)
	}
	return s.waitViewRetry(ctx, session, attempt, wait)
}
