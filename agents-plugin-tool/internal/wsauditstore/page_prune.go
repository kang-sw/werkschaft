package wsauditstore

// knownPageSource prunes only exact, already validated event metadata. IDs and
// timestamps need not be monotonic, and IDs can recur in archived generations:
// neither a sequence guess nor a resident cursor alone can discard that prefix.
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
		if cursor != "" && e.ID == cursor && (q.CursorPosition == "" || q.CursorPosition == recordPosition(seg, e.offset)) {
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
	if c == nil {
		return true
	}
	o := EventOrigin{Archived: !seg.raw, Position: recordPosition(seg, 0)}
	if c.header.State != nil && c.header.State.History != nil {
		o.Generation = c.header.State.History.Generation
	}
	scope := originScope(o) + "/"
	for _, e := range c.events {
		if calls[scope+e.CallID] || calls[scope+e.ParentID] || requests[scope+e.RequestPrev] {
			return true
		}
	}
	return false
}
