package wsauditstore

import (
	"context"
	"encoding/json"
)

// Archive names include a collision-safe immutable identity. RAW identities
// include their recovered mtime and exact length; the mutable tail additionally
// uses the writer generation. Recovery clears RAW entries before replay.
type pageSegmentKey struct {
	info           *sessionInfo
	id             segmentIdentity
	name           string
	size           int64
	raw            bool
	tailGeneration uint64
}
type pageSegment struct {
	header readMetadata
	events []eventIndex
	bytes  int
}

func segmentPageKey(info *sessionInfo, seg retainedSegment, generation ...uint64) pageSegmentKey {
	k := pageSegmentKey{info: info, id: seg.id, name: seg.archiveName, raw: seg.raw, size: seg.archiveSize}
	if seg.raw {
		k.name, k.size = "", seg.rawSize
		if !seg.sealed {
			k.tailGeneration = info.gen.Load()
			if len(generation) > 0 {
				k.tailGeneration = generation[0]
			}
		}
	}
	return k
}

func (s *Store) cachedSegment(key pageSegmentKey) *pageSegment {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	return s.reads.touchSegment(key, s.opts.Now)
}

// segmentPublishable reports whether metadata scanned at gen may still be
// published. Immutable sealed archive segments (!key.raw) never change when
// live RAW appends or flushes advance info.gen or info.busy; only RAW metadata
// needs the live writer fence. The caller holds reads.mu.
func (s *Store) segmentPublishable(key pageSegmentKey, gen uint64) bool {
	return !s.isClosed() && (!key.raw || (key.info.gen.Load() == gen && key.info.busy.Load() == 0 && key.info.view.Load() == nil))
}

func (s *Store) cacheSegment(key pageSegmentKey, c *pageSegment, gen uint64) {
	total, admission := s.segmentBudgets()
	if c.bytes > admission {
		return
	}
	// Copy to exact capacity; discarded scan scratch never counts as cache RAM.
	c.events = append([]eventIndex(nil), c.events...)
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	if !s.segmentPublishable(key, gen) {
		return
	}
	for k := range s.reads.segments {
		if k.info == key.info && k.raw == key.raw && k.id == key.id && k.name == key.name {
			s.reads.dropSegment(k)
		}
	}
	s.reads.putSegment(key, c, total, s.opts.Now)
}

// inspectPageSegment scans immutable metadata once, then executes later cursor,
// ID, time and context selection entirely in RAM. Bodies and RAW handles are
// acquired only for the selected references, never retained by this cache.
func (s *Store) inspectPageSegment(ctx context.Context, info *sessionInfo, seg retainedSegment, visit func(readMetadata, recordRef) (bool, error), generation ...uint64) error {
	return s.inspectPageSegmentReuse(ctx, info, seg, visit, nil, nil, generation...)
}
func (s *Store) inspectPageSegmentReuse(ctx context.Context, info *sessionInfo, seg retainedSegment, visit func(readMetadata, recordRef) (bool, error), reuse *pageSegmentReuse, stats *ReadStats, generation ...uint64) error {
	gen := info.gen.Load()
	if len(generation) > 0 {
		gen = generation[0]
	}
	key := segmentPageKey(info, seg, gen)
	if c := s.pageSegment(key, reuse); c != nil {
		return visitPageSegment(ctx, seg, c, visit)
	}
	_, budget := s.segmentBudgets()
	// Shared admission and attempt reuse have independent limits. Keep enough
	// metadata for either owner; a full reuse map must not disable caching.
	if reuse != nil {
		budget = max(budget, reuse.limit-reuse.bytes)
	}
	c := &pageSegment{bytes: 1024 + len(key.name) + len(key.id.dir)}
	calls := s.startCallIndex(key)
	stopped, partial := false, false
	overflow, multipleHeaders := false, false
	headers := 0
	var selectedErr error
	collect := func(m readMetadata, ref recordRef) (bool, error) {
		if m.T == lineHeader {
			headers++
			multipleHeaders = headers > 1
			c.header = readMetadata{T: m.T, V: m.V, Session: m.Session}
			if m.State != nil {
				c.header.State = &headerState{History: cloneHistory(m.State.History)}
			}
			encoded, _ := json.Marshal(c.header)
			c.bytes += len(encoded) * 4
		}
		if m.T == lineEvent && m.Event != nil {
			calls.add(ref.entry)
		}
		if !overflow && m.T == lineEvent && m.Event != nil {
			e := ref.entry
			c.events = append(c.events, e)
			c.bytes += 256 + len(e.ID) + len(e.CallID) + len(e.ParentID) + len(e.Kind) + len(e.Subkind) + len(e.RequestID) + len(e.RequestPrev)
		}
		if c.bytes > budget {
			overflow = true
			c.events = nil
		}
		if !stopped {
			keep, err := visit(m, ref)
			stopped, selectedErr = !keep || err != nil, err
		}
		if selectedErr != nil || (stopped && overflow) {
			partial = true
			return false, selectedErr
		}
		return true, nil
	}
	var err error
	if seg.raw {
		err = s.inspectRaw(ctx, info.dir, seg, collect)
	} else if err = reuse.acquireSlot(ctx); err == nil {
		err = s.inspectArchive(ctx, seg, stats, collect)
	}
	if err == nil && !partial && !multipleHeaders {
		s.publishCallIndex(key, calls, c.header, gen)
	}
	if err == nil && !overflow && !multipleHeaders && selectedErr == nil {
		// Publish only complete, validated metadata at exact capacity.
		c.events = append([]eventIndex(nil), c.events...)
		reuse.add(key, c)
		s.cacheSegment(key, c, gen)
	}
	// An early selection never used the suffix. A malformed suffix must not
	// change that page's error contract, and is never published as metadata.
	if stopped {
		return selectedErr
	}
	return err
}

func visitPageSegment(ctx context.Context, seg retainedSegment, c *pageSegment, visit func(readMetadata, recordRef) (bool, error)) error {
	origin := EventOrigin{Archived: !seg.raw}
	if c.header.State != nil && c.header.State.History != nil {
		origin.Generation = c.header.State.History.Generation
	}
	ref := recordRef{origin: origin}
	if seg.raw {
		ref.raw = &seg
	} else {
		ref.archive = &seg
	}
	if keep, err := visit(c.header, ref); err != nil || !keep {
		return err
	}
	for _, e := range c.events {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref.entry = e
		ref.indexed = true
		// A cached entry already proved the event shape during the scan.
		if keep, err := visit(readMetadata{T: lineEvent}, ref); err != nil || !keep {
			return err
		}
	}
	return nil
}
