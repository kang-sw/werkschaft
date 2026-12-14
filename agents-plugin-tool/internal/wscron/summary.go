package wscron

// OwnerSummary counts one conversation's active schedules: recurring crons
// and one-shot timers not yet settled (including one whose delivery is
// under way or waiting to retry).
type OwnerSummary struct{ Recurring, Once int }

// Total is Recurring + Once.
func (o OwnerSummary) Total() int { return o.Recurring + o.Once }

// Summaries reports every owner holding at least one schedule. It reads
// memory only (s.byOwner under s.mu), never the store, and returns a fresh
// map the caller owns. Owners with none are absent.
func (s *Scheduler) Summaries() map[string]OwnerSummary {
	if s == nil {
		return map[string]OwnerSummary{}
	}
	s.mu.Lock()
	out := make(map[string]OwnerSummary, len(s.byOwner))
	for owner, mine := range s.byOwner {
		if len(mine) == 0 {
			continue
		}
		var sum OwnerSummary
		for _, sch := range mine {
			if sch.once {
				sum.Once++
			} else {
				sum.Recurring++
			}
		}
		out[owner] = sum
	}
	s.mu.Unlock()
	return out
}

// SummaryGen is a structural generation of the per-owner counts Summaries
// reports: it grows whenever a schedule is added to or removed from memory
// (add, delete, a one-shot's settle or drop, a conversation's end, start-up
// load) and never on a fire, retry or inbox drain that keeps every schedule.
// It is strictly monotonic, so a reader that saw generation g and later sees
// g again knows no count changed in between, even if counts went A -> B -> A.
// Memory only, under s.mu.
func (s *Scheduler) SummaryGen() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	gen := s.summaryGen
	s.mu.Unlock()
	return gen
}
