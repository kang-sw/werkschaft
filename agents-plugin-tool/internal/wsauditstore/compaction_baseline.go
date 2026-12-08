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
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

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

func (s *Store) compactionBaseline(ctx context.Context, session, source string) (uint64, uint64, error) {
	source = wsaudit.NormalizeID(source)
	if err := s.Flush(ctx); err != nil {
		return 0, 0, err
	}
	dir := sessionDirName(wsaudit.NormalizeID(session))
	wait := time.Millisecond
	for attempt := 0; ; attempt++ {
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
		{
			// Only the newest recovery segment is needed for current writers. Read
			// its metadata, not its decoded envelopes, and never open for writing.
			entries, _ := s.segments.snapshot(dir)
			raw := rawSegments(entries)
			var p compactionPosition
			complete := false
			var err error
			scan := func(seg retainedSegment) error {
				f, e := openSegmentReader(filepath.Join(s.opts.Root, dir, segmentName(seg.id.seq)))
				if e != nil {
					return e
				}
				defer closeFile(f)
				return scanLines(ctx, io.LimitReader(archiveReader{f}, seg.rawSize), s.readLineBound(), func(b []byte, _ int64) (bool, error) {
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
			if info.busy.Load() == 0 && info.gen.Load() == gen {
				if err != nil {
					return 0, 0, errors.Join(ErrUnavailable, err)
				}
				return p.Boundary, p.Counter, nil
			}
		}
		if err := s.waitViewRetry(ctx, session, attempt, wait); err != nil {
			return 0, 0, err
		}
		wait = min(2*wait, 64*time.Millisecond)
	}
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
