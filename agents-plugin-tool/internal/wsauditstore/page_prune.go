package wsauditstore

// knownPageSource prunes only exact, already validated event metadata. IDs and
// timestamps need not be monotonic, and IDs can recur in archived generations:
// ascending cursors prefer RAW unless an explicit archive position is supplied.
// Other scans cannot discard the archive prefix from a sequence guess.
// A cold unknown source is scanned once; subsequent parameter combinations use
// these immutable indexes before acquiring any file handle.
func (s *Store) knownPageSource(info *sessionInfo, seg retainedSegment, q EventReadQuery, cursor string, generation ...uint64) (empty, hasEvents bool) {
	c := s.cachedSegment(segmentPageKey(info, seg, generation...))
	return pageSourceEmpty(seg, c, q, cursor)
}

func pageSourceEmpty(seg retainedSegment, c *pageSegment, q EventReadQuery, cursor string) (empty, hasEvents bool) {
	if c == nil {
		return false, false
	}
	for _, e := range c.events {
		if e.addressedBy(cursor) && (q.CursorPosition == "" || q.CursorPosition == recordPosition(seg, e.offset)) {
			return false, true
		}
		if q.match(e) {
			return false, true
		}
	}
	return true, len(c.events) > 0
}

func (s *Store) knownContextSource(info *sessionInfo, seg retainedSegment, calls, requests map[string]bool, generation ...uint64) bool {
	c := s.cachedSegment(segmentPageKey(info, seg, generation...))
	return contextSourceMatches(seg, c, calls, requests)
}

// segmentScope is the originScope of the events in one cold segment.
func segmentScope(seg retainedSegment, c *pageSegment) string {
	o := EventOrigin{Archived: !seg.raw, Position: recordPosition(seg, 0)}
	if c.header.State != nil && c.header.State.History != nil {
		o.Generation = c.header.State.History.Generation
	}
	return originScope(o)
}

func contextSourceMatches(seg retainedSegment, c *pageSegment, calls, requests map[string]bool) bool {
	if c == nil {
		return true
	}
	scope := segmentScope(seg, c) + "/"
	for _, e := range c.events {
		if calls[scope+e.CallID] || calls[scope+e.ParentID] || requests[scope+e.RequestID] || requests[scope+e.RequestPrev] {
			return true
		}
	}
	return false
}
