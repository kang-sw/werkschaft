package wsauditstore

// Inventory reports current store counts. PinnedRings counts distinct
// resident rings with capture pins. QueuedAppends excludes control jobs
// and the batch already detached by the writer.
type Inventory struct {
	ResidentRings     int `json:"resident_rings"`
	PinnedRings       int `json:"pinned_rings"`
	OpenAppendHandles int `json:"open_append_handles"`
	TrackedSessions   int `json:"tracked_sessions"`
	QueuedAppends     int `json:"queued_appends"`
}

// Inventory reads current counts without loading rings or doing file I/O.
// Each lock domain is sampled independently; concurrent activity may advance
// between the resident, queue and append-handle observations.
func (s *Store) Inventory() Inventory {
	if s == nil {
		return Inventory{}
	}
	s.mu.Lock()
	inv := Inventory{
		ResidentRings:   len(s.resident),
		PinnedRings:     s.pinnedResident,
		TrackedSessions: len(s.sessions),
	}
	s.mu.Unlock()
	s.qmu.Lock()
	inv.QueuedAppends = s.appends
	s.qmu.Unlock()
	inv.OpenAppendHandles = int(s.appendIdle.count.Load())
	return inv
}

// removeResidentLocked keeps the pinned-resident intersection in sync with
// residency, including explicit deletion of a ring that still has capture pins.
// s.mu must be held.
func (s *Store) removeResidentLocked(info *sessionInfo) {
	if _, loaded := s.resident[info]; loaded {
		if s.pins[info.dir] > 0 {
			s.pinnedResident--
		}
		delete(s.resident, info)
	}
}
