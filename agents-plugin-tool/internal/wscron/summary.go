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

// Summary reports one owner's active schedule counts from memory (s.byOwner
// under s.mu), never the store, returning the zero value when none remain.
func (s *Scheduler) Summary(owner string) OwnerSummary {
	if s == nil || owner == "" {
		return OwnerSummary{}
	}
	s.mu.Lock()
	var sum OwnerSummary
	for _, sch := range s.byOwner[owner] {
		if sch.once {
			sum.Once++
		} else {
			sum.Recurring++
		}
	}
	s.mu.Unlock()
	return sum
}
