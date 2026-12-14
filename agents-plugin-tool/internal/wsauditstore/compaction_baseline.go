package wsauditstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

const maxCompactionBaselineCacheEntries = 128

type compactionBaselineFence struct {
	gen        uint64
	sessionRev uint64
}

type compactionBaselineFlight struct {
	fence    compactionBaselineFence
	done     chan struct{}
	position compactionPosition
	ok       bool
	err      error
}

type compactionBaselineCache struct {
	mu      sync.Mutex
	fence   compactionBaselineFence
	entries map[string]compactionPosition
	flights map[string]*compactionBaselineFlight
}

func (c *compactionBaselineCache) joinOrStart(source string, fence compactionBaselineFence) (compactionPosition, bool, *compactionBaselineFlight, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) > 0 && c.fence == fence {
		if p, ok := c.entries[source]; ok {
			return p, true, nil, false
		}
	}
	if f := c.flights[source]; f != nil && f.fence == fence {
		return compactionPosition{}, false, f, false
	}
	if c.flights == nil {
		c.flights = map[string]*compactionBaselineFlight{}
	}
	f := &compactionBaselineFlight{fence: fence, done: make(chan struct{})}
	c.flights[source] = f
	return compactionPosition{}, false, f, true
}

func (f compactionBaselineFence) atLeast(other compactionBaselineFence) bool {
	return f.gen > other.gen || (f.gen == other.gen && f.sessionRev >= other.sessionRev)
}

func (c *compactionBaselineCache) finishFlight(source string, f *compactionBaselineFlight, pos compactionPosition, ok bool, err error, fenceValid, canCache func() bool) (bool, error) {
	c.mu.Lock()
	if c.flights[source] == f {
		delete(c.flights, source)
	}
	valid := fenceValid == nil || fenceValid()
	published := false
	if ok && err == nil && valid && (canCache == nil || canCache()) {
		if f.fence.atLeast(c.fence) {
			if c.fence != f.fence {
				clear(c.entries)
				c.fence = f.fence
			}
			if c.entries == nil {
				c.entries = map[string]compactionPosition{}
			}
			if _, exists := c.entries[source]; !exists && len(c.entries) >= maxCompactionBaselineCacheEntries {
				for k := range c.entries {
					delete(c.entries, k)
					break
				}
			}
			c.entries[source] = pos
			published = true
		}
	}
	c.mu.Unlock()
	if !valid {
		ok = false
		err = nil
	} else if err != nil {
		ok = false
	} else if !published {
		ok = false
	}
	f.position, f.ok, f.err = pos, ok, err
	close(f.done)
	return ok, err
}

func (i *segmentInventory) sessionFence(dir string) (sessionRev, globalRev uint64) {
	i.mu.RLock()
	sessionRev = i.sessionRevisions[dir]
	globalRev = i.revision
	i.mu.RUnlock()
	return sessionRev, globalRev
}

func (i *segmentInventory) rawSnapshot(dir string) ([]retainedSegment, uint64) {
	i.mu.RLock()
	bySeq := i.raw[dir]
	raw := make([]retainedSegment, 0, len(bySeq))
	for _, id := range bySeq {
		seg := i.entries[id]
		if !seg.raw {
			continue
		}
		raw = append(raw, retainedSegment{
			id:      seg.id,
			session: seg.session,
			rawSize: seg.rawSize,
			raw:     true,
			sealed:  seg.sealed,
		})
	}
	sessionRev := i.sessionRevisions[dir]
	i.mu.RUnlock()
	sort.Slice(raw, func(a, b int) bool { return raw[a].id.seq < raw[b].id.seq })
	return raw, sessionRev
}

type compactionPosition struct {
	Boundary uint64 `json:"boundary"`
	Counter  uint64 `json:"counter"`
}

// Complete distinguishes old headers (no snapshot) and bounded snapshots
// which omitted a source. Absence then requires RAW fallback, never gzip.
type compactionBaselines struct {
	Sources  map[string]compactionPosition `json:"sources"`
	Complete bool                          `json:"complete"`
}

func manualPosition(id *wsaudit.SourceID) (compactionPosition, bool) {
	if id == nil {
		return compactionPosition{}, false
	}
	pos, ok := strings.CutPrefix(id.Key, "inferred.compaction.")
	if !ok {
		return compactionPosition{}, false
	}
	b, n, ok := strings.Cut(pos, ".")
	if !ok {
		return compactionPosition{}, false
	}
	boundary, e1 := strconv.ParseUint(b, 10, 64)
	counter, e2 := strconv.ParseUint(n, 10, 64)
	return compactionPosition{boundary, counter}, e1 == nil && e2 == nil && counter > 0
}

// indexBaseline runs under view, just like the event index it accompanies.
func (r *ring) indexBaseline(e eventIndex, id *wsaudit.SourceID) {
	if !e.manualCut {
		return
	}
	p, ok := manualPosition(id)
	if !ok {
		return
	}
	if r.baselines.Sources == nil {
		r.baselines.Sources = map[string]compactionPosition{}
	}
	r.baselines.Sources[id.Source] = p
	r.boundBaselines()
}

// Bound auxiliary RAM by the existing per-source recovery budget. A missing
// source in an incomplete projection is resolved from retained RAW metadata.
func (r *ring) boundBaselines() {
	total := 0
	keys := make([]string, 0, len(r.baselines.Sources))
	for src := range r.baselines.Sources {
		total += sourceCost(src)
		keys = append(keys, src)
	}
	if total <= sourceBudget {
		return
	}
	sort.Strings(keys)
	for _, src := range keys {
		if total <= sourceBudget*3/4 {
			break
		}
		delete(r.baselines.Sources, src)
		total -= sourceCost(src)
		r.baselines.Complete = false
	}
}

func (r *ring) seedBaselines(b *compactionBaselines) {
	r.view.Lock()
	defer r.view.Unlock()
	if b == nil {
		r.baselines.Complete = false
		return
	}
	if b.Complete || r.baselines.Sources == nil {
		r.baselines = compactionBaselines{Sources: map[string]compactionPosition{}, Complete: b.Complete}
	}
	for src, p := range b.Sources {
		r.baselines.Sources[src] = p
	}
	r.boundBaselines()
}

func (r *ring) baselineSnapshot() *compactionBaselines {
	r.view.RLock()
	defer r.view.RUnlock()
	b := &compactionBaselines{Sources: map[string]compactionPosition{}, Complete: r.baselines.Complete}
	for src, p := range r.baselines.Sources {
		b.Sources[src] = p
	}
	// Leave the existing recovery/source budgets intact. This small additive
	// projection uses part of the scalar reserve; overflow falls back to RAW.
	keys := make([]string, 0, len(b.Sources))
	for src := range b.Sources {
		keys = append(keys, src)
	}
	sort.Strings(keys)
	for len(keys) > 0 {
		raw, _ := json.Marshal(b)
		if len(raw) <= 1024 {
			break
		}
		delete(b.Sources, keys[0])
		keys = keys[1:]
		b.Complete = false
	}
	return b
}

func (s *Store) baselineFenceValid(info *sessionInfo, dir string, fence compactionBaselineFence) bool {
	if s.isClosed() || info.busy.Load() != 0 || info.gen.Load() != fence.gen {
		return false
	}
	curRev, _ := s.segments.sessionFence(dir)
	return curRev == fence.sessionRev
}

func (s *Store) compactionBaseline(ctx context.Context, session, source string) (uint64, uint64, error) {
	source = wsaudit.NormalizeID(source)
	if err := s.Flush(ctx); err != nil {
		return 0, 0, err
	}
	dir := sessionDirName(wsaudit.NormalizeID(session))
	wait := time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if s.isClosed() {
			return 0, 0, ErrClosed
		}
		now := s.opts.Now()
		s.mu.Lock()
		info := s.sessions[dir]
		if info != nil {
			info.lastActive = maxTime(info.lastActive, now)
		}
		s.mu.Unlock()
		if info == nil {
			return 0, 0, nil
		}
		scanned := info.scannedAtomic.Load()
		gen := info.gen.Load()
		if r := info.view.Load(); r != nil {
			r.view.RLock()
			p, ok := r.baselines.Sources[source]
			unloaded, complete := r.unloaded, r.baselines.Complete
			r.view.RUnlock()
			if !unloaded {
				if ok {
					return p.Boundary, p.Counter, nil
				}
				if complete {
					return 0, 0, nil
				}
			}
		}
		sessionRev, _ := s.segments.sessionFence(dir)
		fence := compactionBaselineFence{gen: gen, sessionRev: sessionRev}
		if info.busy.Load() == 0 && info.gen.Load() == gen {
			if !scanned {
				p, stable, err := s.scanCompactionBaseline(ctx, info, dir, source, fence)
				if stable && s.baselineFenceValid(info, dir, fence) {
					if err != nil {
						return 0, 0, errors.Join(ErrUnavailable, err)
					}
					return p.Boundary, p.Counter, nil
				}
			} else {
				cached, hit, flight, leader := info.baselineCache.joinOrStart(source, fence)
				if hit {
					if s.baselineFenceValid(info, dir, fence) {
						return cached.Boundary, cached.Counter, nil
					}
				} else if !leader {
					compactionBaselineWaitGap()
					select {
					case <-flight.done:
					case <-ctx.Done():
						return 0, 0, ctx.Err()
					}
					compactionBaselineWaitDoneGap()
					if errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded) {
						continue
					}
					if flight.err != nil {
						if s.baselineFenceValid(info, dir, fence) {
							return 0, 0, flight.err
						}
					} else if flight.ok && s.baselineFenceValid(info, dir, fence) {
						return flight.position.Boundary, flight.position.Counter, nil
					}
				} else {
					p, stable, err := s.scanCompactionBaseline(ctx, info, dir, source, fence)
					compactionBaselinePublishGap()
					var retErr error
					if stable && err != nil {
						retErr = errors.Join(ErrUnavailable, err)
					}
					var published bool
					published, retErr = info.baselineCache.finishFlight(
						source,
						flight,
						p,
						stable && err == nil,
						retErr,
						func() bool { return s.baselineFenceValid(info, dir, fence) },
						func() bool { return info.scannedAtomic.Load() },
					)
					if published {
						return p.Boundary, p.Counter, nil
					}
					if retErr != nil && s.baselineFenceValid(info, dir, fence) {
						return 0, 0, retErr
					}
				}
			}
		}
		if s.isClosed() {
			return 0, 0, ErrClosed
		}
		if err := s.waitViewRetry(ctx, session, attempt, wait); err != nil {
			return 0, 0, err
		}
		wait = min(2*wait, 64*time.Millisecond)
	}
}

var (
	compactionBaselineScanGap     = func() {}
	compactionBaselinePublishGap  = func() {}
	compactionBaselineWaitGap     = func() {}
	compactionBaselineWaitDoneGap = func() {}
)

func (s *Store) scanCompactionBaseline(ctx context.Context, info *sessionInfo, dir, source string, fence compactionBaselineFence) (compactionPosition, bool, error) {
	compactionBaselineScanGap()
	// Only the newest recovery segment is needed for current writers. Read
	// its metadata, not its decoded envelopes, and never open for writing.
	raw, snapSessionRev := s.segments.rawSnapshot(dir)
	if snapSessionRev != fence.sessionRev {
		return compactionPosition{}, false, nil
	}
	var p compactionPosition
	complete := false
	var err error
	scan := func(seg retainedSegment) error {
		f, e := openSegmentReader(filepath.Join(s.opts.Root, dir, segmentName(seg.id.seq)))
		if e != nil {
			return e
		}
		defer closeFile(f)
		return scanLines(ctx, io.LimitReader(recoveryReader{f}, seg.rawSize), s.readLineBound(), func(b []byte, _ int64) (bool, error) {
			m, e := metadata(b)
			if e != nil {
				return false, e
			}
			if m.State != nil && m.State.Baselines != nil {
				complete = m.State.Baselines.Complete
				if pos, ok := m.State.Baselines.Sources[source]; ok {
					p = pos
				}
			}
			if m.T == lineEvent && m.Event != nil && m.Event.Kind == wsaudit.KindCompaction && m.Event.Meta.InferredBy == "command_end" && m.ID != nil && m.ID.Source == source {
				if pos, ok := manualPosition(m.ID); ok {
					p = pos
				}
			}
			return true, nil
		})
	}
	if len(raw) > 0 {
		err = scan(raw[len(raw)-1])
	}
	if err == nil && !complete && p.Counter == 0 {
		for _, seg := range raw[:max(0, len(raw)-1)] {
			if err = scan(seg); err != nil {
				break
			}
		}
		// The newest tail takes precedence over old fallback records.
		if err == nil && len(raw) > 0 {
			err = scan(raw[len(raw)-1])
		}
	}
	stable := s.baselineFenceValid(info, dir, fence)
	return p, stable, err
}

// An additive projection may use only spare header room. If the existing
// ledger fills that room, omit the acceleration metadata and retain the
// schema-1 RAW fallback instead of making an otherwise valid append fail.
func encodeRecoveryHeader(ln line) ([]byte, error) {
	raw, err := encodeLine(ln)
	if err == nil && int64(len(raw)) > HeaderBound && ln.State.Baselines != nil {
		ln.State.Baselines = nil
		return encodeLine(ln)
	}
	return raw, err
}
