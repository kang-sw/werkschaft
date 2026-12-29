package wsauditstore

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// EventReadQuery selects metadata before decoding. Before/After and EventID
// name stored event IDs verbatim, or an ID-less event by its EventAddress.
// Pages are oldest first; absent cursors select the newest
// suffix. After prefers a RAW occurrence unless CursorPosition names an archive,
// then selects the first matching prefix after its cursor.
type EventReadQuery struct {
	IncludeArchived bool
	WithContext     bool
	Before, After   string
	EventID, CallID string
	// Positions disambiguate reused IDs across generations. They must be
	// used with the same inventory revision that issued the page.
	CursorPosition, EventPosition string
	Kinds                         []wsaudit.Kind
	Since, Until                  *time.Time
	MaxRecords                    int
	MaxBytes                      int64
	// Scan bounds the archives read, where MaxRecords only bounds the matches.
	Scan ScanBound
}

type EventPage struct {
	View
	Context        []wsaudit.Envelope
	ContextOrigins []EventOrigin
	End            bool
	CursorFound    bool
	// Incomplete reports that the scan budget ran out: a match missing from
	// this page may still be retained.
	Incomplete bool
	// Resume is the cursor that continues an incomplete page in the same
	// direction: the EventAddress of the oldest scanned event, or the newest one
	// for an After page. It is "" when no scanned segment held an event.
	Resume string
	// ResumePosition is the CursorPosition of that event. Its address alone may
	// also name an event of another generation, where the walk would go on.
	ResumePosition string
	// Truncated reports that a call lookup dropped its oldest matches, other
	// than the call event, for size. Unlike Incomplete, reading again cannot
	// bring them back. Both may be set.
	Truncated bool
}

type scannedEvent struct {
	eventIndex
	seg *retainedSegment // nil when no event was scanned
}

func (e scannedEvent) cursor() (id, position string) {
	if e.seg == nil {
		return "", ""
	}
	return EventAddress(e.ID, e.Seq), recordPosition(*e.seg, e.offset)
}

var pageSnapshotGap = func() {} // test seam between generation and inventory

// normalized detaches q from the caller's memory and gives every order of the
// same Kinds one page key. The key encodes the whole query, Scan included.
func (q EventReadQuery) normalized() EventReadQuery {
	q.Kinds = append([]wsaudit.Kind(nil), q.Kinds...)
	slices.Sort(q.Kinds)
	if q.Since != nil {
		since := *q.Since
		q.Since = &since
	}
	if q.Until != nil {
		until := *q.Until
		q.Until = &until
	}
	return q
}

func (q EventReadQuery) match(e eventIndex) bool {
	if q.EventID != "" && !e.addressedBy(q.EventID) {
		return false
	}
	if q.CallID != "" && q.CallID != e.CallID && q.CallID != e.ParentID {
		return false
	}
	if !((WindowReadLimits{Kinds: q.Kinds}).matches(e.Kind)) {
		return false
	}
	if q.Since != nil && e.At.Before(*q.Since) {
		return false
	}
	if q.Until != nil && !e.At.Before(*q.Until) {
		return false
	}
	return true
}

// ReadPage selects compact segment metadata before decoding bodies. Small
// pages and immutable metadata are cached independently, without temp files.
func (s *Store) ReadPage(ctx context.Context, session string, q EventReadQuery) (EventPage, error) {
	if q.Before != "" && q.After != "" {
		return EventPage{}, errors.New("audit cursors are mutually exclusive")
	}
	// Looked up once: the scan below counts into the stats it is handed, never
	// into whatever its context carries.
	var stats *ReadStats
	if collector := readCollector(ctx); collector != nil {
		stats = new(ReadStats)
		defer func() { collector.merge(*stats) }()
	}
	waitStart := stats.waitStart()
	err := s.flushForRead(ctx)
	stats.waited(waitStart)
	if err != nil {
		return EventPage{}, err
	}
	q = q.normalized()
	encoded, keyErr := json.Marshal(q)
	dir := sessionDirName(wsaudit.NormalizeID(session))
	wait := time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return EventPage{}, err
		}
		s.mu.Lock()
		info := s.sessions[dir]
		s.mu.Unlock()
		if info == nil {
			return EventPage{End: true, CursorFound: true}, nil
		}
		fence := s.pageFence(info, 0)
		pageSnapshotGap()
		entries, globalRev, sessionRev := s.segments.snapshotWithSessionRev(dir)
		fence.inventory = sessionRev
		key := pageKey{pageFence: fence, query: string(encoded)}
		var page EventPage
		hit := false
		if keyErr == nil {
			page, hit = s.cachedPage(key)
		}
		var err error
		if !hit {
			page, err = s.scanPage(ctx, key, keyErr == nil, &fence, stats, func(ctx context.Context, fence *pageFence, stats *ReadStats) (EventPage, error) {
				return s.pageAttempt(ctx, session, info, entries, fence, q, stats)
			})
			if errors.Is(err, ErrClosed) || errors.Is(err, errPageScanPanic) {
				return EventPage{}, unavailable(err)
			}
		}
		// Unlink can precede detach while these fences are still exact. Flights
		// propagate the signal unchanged and never cache failed attempts.
		if retrySegmentRead(err) {
			if err := s.waitReadRetry(ctx, session, attempt, wait, err); err != nil {
				return EventPage{}, unavailable(err)
			}
			wait = min(2*wait, 64*time.Millisecond)
			continue
		}
		exact, consistent := s.pageConsistency(fence)
		if exact || (consistent && err == nil) {
			page.InventoryRevision = globalRev
			return page, unavailable(err)
		}
		if err := s.waitViewRetry(ctx, session, attempt, wait); err != nil {
			return EventPage{}, err
		}
		wait = min(2*wait, 64*time.Millisecond)
	}
}

// pageAttempt scans once under fence, which it moves only past a coverage
// change it published itself.
func (s *Store) pageAttempt(ctx context.Context, session string, info *sessionInfo, entries []retainedSegment, fence *pageFence, q EventReadQuery, stats *ReadStats) (EventPage, error) {
	stats.attempt()
	reuseLimit, _ := s.segmentBudgets()
	reuse := &pageSegmentReuse{limit: reuseLimit, slot: s.newArchiveSlot()}
	defer reuse.slot.release() // last, once the selection is cleared
	if s.opts.pageReuseObserved != nil {
		defer func() { s.opts.pageReuseObserved(reuse.bytes) }()
	}
	page := EventPage{End: true, CursorFound: q.Before == "" && q.After == ""}
	page.Cut = s.historyState(session).Cut
	var history *historyEvidence
	var proofs []archiveProof
	var sources []retainedSegment
	for _, seg := range entries {
		if seg.archiveName != "" && !q.IncludeArchived {
			page.ArchivedOmitted++
		}
		if seg.raw || (q.IncludeArchived && seg.archiveName != "") {
			sources = append(sources, seg)
		}
	}
	// All current RAW follows the frozen prefix. Sealed archive generations
	// use their collision-safe seal order; RAW sequence order is unchanged.
	sort.Slice(sources, func(i, j int) bool {
		a, b := sources[i], sources[j]
		if a.raw != b.raw {
			return !a.raw
		}
		if a.raw {
			return a.id.seq < b.id.seq
		}
		if a.id.seal != b.id.seal {
			return a.id.seal < b.id.seal
		}
		return a.id.seq < b.id.seq
	})
	ascending := q.After != ""
	if !ascending {
		for i, j := 0, len(sources)-1; i < j; i, j = i+1, j-1 {
			sources[i], sources[j] = sources[j], sources[i]
		}
	}
	passes := [][]retainedSegment{sources}
	skippedArchives := false
	if ascending && !ArchivedPosition(q.CursorPosition) {
		var raw []retainedSegment
		for _, seg := range sources {
			if seg.raw {
				raw = append(raw, seg)
			} else {
				skippedArchives = true
			}
		}
		passes = [][]retainedSegment{raw}
		if skippedArchives && !strings.HasPrefix(q.CursorPosition, "r:") {
			passes = append(passes, sources)
		}
	}
	maxRecords := q.MaxRecords
	// One metadata-only lookahead proves End, without decoding another body.
	lim := WindowReadLimits{MaxRecords: maxRecords, MaxBytes: q.MaxBytes}
	callLimit := s.callSelectionLimit(q)
	selection := func() recordSelection {
		return recordSelection{limits: lim, callID: q.CallID, callBytes: callLimit}
	}
	all := selection()
	defer all.clear()
	cursor := q.Before
	if ascending {
		cursor = q.After
	}
	anyEvent := false
	olderMatches := false
	budget := s.newScanBudget(q)
	lineBudget := s.lineCaptureBudget(q)
	var oldest, newest scannedEvent // in source order
	var visited []retainedSegment
	for pass, passSources := range passes {
		if pass > 0 {
			// Retry from fresh selection state: an archive cursor keeps the
			// historical oldest-first semantics.
			all.clear()
			all.truncated, all.cut = false, false
			anyEvent, olderMatches = false, false
			oldest, newest = scannedEvent{}, scannedEvent{}
			visited, proofs, history = nil, nil, nil
			skippedArchives = false
		}
		for i, seg := range passSources {
			var cached *pageSegment
			if !seg.raw || info.view.Load() == nil {
				key := segmentPageKey(info, seg, fence.gen)
				cached = s.pageSegment(key, reuse)
				// The bounds the call index gives hold no match, so the scan
				// takes only the header and event addresses from them.
				if cached == nil && page.CursorFound && q.CallID != "" {
					cached = s.callRuledOut(key, q.CallID, reuse)
				}
			}
			// Only work past the cursor is bounded: the seek, including the
			// segment that holds the cursor, always runs whole.
			charged := false
			if page.CursorFound && !seg.raw {
				if sealedBeforeSince(seg, q) {
					continue
				}
				charged = cached == nil
				if charged && !budget.allows() {
					// A page that is already full is an ordinary one: its own
					// first or last match continues it.
					page.Incomplete = maxRecords <= 0 || len(all.refs) < maxRecords
					page.End = false
					break
				}
			}
			visited = append(visited, seg)
			stats.segmentVisited()
			if err := ctx.Err(); err != nil {
				return EventPage{}, err
			}
			local := selection()
			seenCursor := page.CursorFound
			more := false
			callSelected := false
			skip, hasEvents := pageSourceEmpty(seg, cached, q, cursor)
			inspect := func(visit func(readMetadata, recordRef) (bool, error)) error {
				if cached != nil {
					return visitPageSegment(ctx, seg, cached, visit)
				}
				if !charged {
					return s.inspectPageSegmentReuse(ctx, info, seg, visit, reuse, stats, fence.gen)
				}
				var opened ReadStats
				err := s.inspectPageSegmentReuse(ctx, info, seg, visit, reuse, &opened, fence.gen)
				budget.spend(opened)
				if stats != nil {
					stats.add(opened)
				}
				return err
			}
			anyEvent = anyEvent || hasEvents
			firstEvent := true
			scanned := func(e eventIndex) {
				if firstEvent {
					firstEvent, oldest = false, scannedEvent{e, &passSources[i]}
				}
				newest = scannedEvent{e, &passSources[i]}
			}
			if skip && hasEvents {
				scanned(cached.events[0])
				scanned(cached.events[len(cached.events)-1])
			}
			visit := func(e eventIndex, ref recordRef) (bool, error) {
				anyEvent = true
				scanned(e)
				ref.origin.Position = recordPosition(seg, e.offset)
				if e.addressedBy(cursor) && (q.CursorPosition == "" || q.CursorPosition == ref.origin.Position) {
					page.CursorFound = true
					if ascending {
						olderMatches = olderMatches || q.match(e)
						local.clear()
						local.truncated = false
					}
					seenCursor = true
					return true, nil
				}
				if ascending && !seenCursor {
					olderMatches = olderMatches || q.match(e)
					return true, nil
				}
				// Before's source is scanned forwards. Save its older suffix until
				// finding the cursor, then ignore the rest of that source.
				if !ascending && cursor != "" && seenCursor {
					return true, nil
				}
				if !q.match(e) || (q.EventPosition != "" && q.EventPosition != ref.origin.Position) {
					return true, nil
				}
				if ascending {
					if (maxRecords > 0 && len(all.refs)+len(local.refs) >= maxRecords) || (q.MaxBytes > 0 && all.bytes+local.bytes+int64(e.size) > q.MaxBytes) {
						more = true
						return false, nil
					}
				}
				call := q.CallID != "" && e.CallID == q.CallID && IsCallEvent(e.CallID, e.Kind, e.Subkind)
				// A newer segment already lost matches for size, so older ones would
				// leave a gap. Only the first call event of this segment is spared.
				if all.cut && (callSelected || !call) {
					return true, nil
				}
				callSelected = callSelected || call
				local.add(ref)
				local.keepLine(ref.scan, lineBudget-all.kept)
				return true, nil
			}
			var err error
			if seg.raw {
				if r := info.view.Load(); r != nil {
					r.view.RLock()
					if r.unloaded {
						err = errRingUnloaded
					} else {
						generation := ""
						if r.history != nil {
							generation = r.history.Generation
							history = cloneHistory(r.history)
						}
						for _, e := range r.events {
							if e.segment != seg.id.seq {
								continue
							}
							rd := r.readers[e.segment]
							if rd == nil {
								err = errRingUnloaded
								break
							}
							var keep bool
							keep, err = visit(e, recordRef{entry: e, reader: rd, origin: EventOrigin{Generation: generation}})
							if err != nil || !keep {
								break
							}
						}
						page.Cut = r.cut
					}
					r.view.RUnlock()
				} else {
					generation := ""
					err = inspect(func(m readMetadata, ref recordRef) (bool, error) {
						if m.State != nil && m.State.History != nil {
							generation = m.State.History.Generation
							history = cloneHistory(m.State.History)
							indexed := info.history.Load()
							if indexed != nil && indexed.Generation == history.Generation && indexed.Revision >= history.Revision {
								history = cloneHistory(indexed)
							}
							page.Cut = page.Cut || m.State.History.Cut
						}
						ref.origin.Generation = generation
						if skip && m.T == lineHeader {
							return false, nil
						}
						if m.T == lineEvent && (m.Event != nil || ref.indexed) && !skip {
							return visit(ref.entry, ref)
						}
						return true, nil
					})
				}
			} else {
				err = inspect(func(m readMetadata, ref recordRef) (bool, error) {
					if m.T == lineHeader && ref.origin.Generation != "" {
						proofs = append(proofs, archiveProof{seg.id.seq, ref.origin.Generation})
					}
					if skip && m.T == lineHeader {
						return false, nil
					}
					if m.T == lineEvent && (m.Event != nil || ref.indexed) && !skip {
						return visit(ref.entry, ref)
					}
					return true, nil
				})
			}
			if err != nil {
				local.clear()
				return EventPage{}, err
			}
			if !page.CursorFound {
				local.clear()
				continue
			}
			if cursor != "" {
				cursor = ""
			}
			if ascending {
				for _, ref := range local.refs {
					all.add(ref)
				}
				page.End = page.End && !local.truncated
			} else {
				// Merge the older source before the already-selected newer suffix.
				merged := selection()
				merged.truncated, merged.cut = all.truncated || local.truncated, all.cut || local.cut
				for _, ref := range local.list() {
					merged.add(ref)
				}
				for _, ref := range all.list() {
					merged.add(ref)
				}
				all.clear()
				all = merged
				page.End = !all.truncated && !all.cut
			}
			local.clear()
			if more {
				page.End = false

				break
			}
			if !ascending && (all.truncated || (q.EventID != "" && len(all.refs) > 0)) {

				break
			}
			// Results follow their call, so nothing older belongs to it. A result
			// alone never stops the scan: its call may be in an older segment.
			if !ascending && callSelected {
				page.End = page.End && i == len(passSources)-1
				break
			}
		}
		if page.CursorFound {
			break
		}
	}
	page.HistoryUnknown = historyCoverageUnknown(entries, history)
	cut := page.Cut
	if page.HistoryUnknown {
		page.Cut = false
	}
	if ascending {
		page.End = !olderMatches && !skippedArchives
	}
	if page.Incomplete {
		last := oldest
		if ascending {
			last = newest
		}
		page.Resume, page.ResumePosition = last.cursor()
	}
	if !page.CursorFound && !anyEvent && !skippedArchives {
		page.CursorFound = true
	}
	if !page.CursorFound {
		return page, nil
	}
	page.Truncated = all.cut
	// One owner per line, or decoding could not release the call's.
	all.refs, all.call = all.list(), nil
	evs, err := s.decodeRefs(ctx, all.refs, reuse.slot, stats)
	if err != nil {
		return EventPage{}, err
	}
	page.Events = evs
	if q.WithContext {
		page.Context, page.ContextOrigins, err = s.pageContext(ctx, info, visited, evs, all.refs, reuse, stats, fence.gen)
	}
	if err != nil {
		return EventPage{}, err
	}
	for _, ref := range all.refs {
		page.Origins = append(page.Origins, ref.origin)
	}
	if err := s.memoReadCoverage(ctx, info, entries, fence, history, proofs, &page, cut, stats); err != nil {
		return EventPage{}, err
	}
	return page, nil
}
