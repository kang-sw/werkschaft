package wsauditstore

// These writer hooks release obsolete cache ownership while the corresponding
// file mutation is still generation-fenced. Readers already holding an
// immutable snapshot may finish independently of cache eviction.
func (s *Store) clearSessionReads(dir string) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for key := range s.reads.pages {
		if key.info.dir == dir {
			s.reads.dropPage(key)
		}
	}
	for key := range s.reads.segments {
		if key.id.dir == dir {
			s.reads.dropSegment(key)
		}
	}
	s.reads.calls.dropSession(dir)
}

func (s *Store) dropSegmentReads(id segmentIdentity, rawOnly bool) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for key := range s.reads.pages {
		if key.info.dir == id.dir {
			s.reads.dropPage(key)
		}
	}
	for key := range s.reads.segments {
		if key.id == id && (!rawOnly || key.raw) {
			s.reads.dropSegment(key)
		}
	}
	s.reads.calls.dropSegments(id.dir, func(key pageSegmentKey) bool {
		return key.id == id && (!rawOnly || key.raw)
	})
}
