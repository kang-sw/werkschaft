package wsdashboard

// fragmentRow fences a detail read across waits. Compare entry only by identity.
// A deferred replacement can retain the indexRow handle, while a registration
// notification can update the same entry without advancing Session.Rev.
type fragmentRow struct {
	entry                 *indexEntry
	sequence              uint64
	project, registeredAt string
	agent, hosted         bool
	hidden, unlisted      bool
	pending               bool
}

func (x *Index) fragmentRow(id string) fragmentRow {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.fragmentRowLocked(id)
}

func (x *Index) fragmentRowLocked(id string) fragmentRow {
	// Only this ID's listener sequence matters here. Reclaiming another
	// session advances registrationFloor without changing this row.
	row := fragmentRow{entry: x.sessions[id], sequence: x.registrations[id].sequence}
	if row.entry != nil {
		s := row.entry.session
		row.project, row.registeredAt = s.Project, s.RegisteredAt
		row.agent, row.hosted = s.Agent, s.Hosted
		row.hidden, row.unlisted = s.Hidden, s.Unlisted
		row.pending = row.entry.pendingHydration
	}
	return row
}
