package wsauditstore

// These writer hooks release obsolete cache ownership while the corresponding
// file mutation is still generation-fenced. Readers already holding an
// immutable snapshot may finish independently of cache eviction.
func (s *Store) clearSessionReads(dir string) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for key, value := range s.reads.pages {
		if key.info.dir == dir {
			delete(s.reads.pages, key)
			s.reads.pageBytes -= value.bytes
		}
	}
	for key, value := range s.reads.segments {
		if key.id.dir == dir {
			delete(s.reads.segments, key)
			s.reads.segmentBytes -= value.bytes
		}
	}
}

func (s *Store) dropSegmentReads(id segmentIdentity, rawOnly bool) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for key, value := range s.reads.pages {
		if key.info.dir == id.dir {
			delete(s.reads.pages, key)
			s.reads.pageBytes -= value.bytes
		}
	}
	for key, value := range s.reads.segments {
		if key.id == id && (!rawOnly || key.raw) {
			delete(s.reads.segments, key)
			s.reads.segmentBytes -= value.bytes
		}
	}
}
