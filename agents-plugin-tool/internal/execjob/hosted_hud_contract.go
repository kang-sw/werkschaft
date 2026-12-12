package execjob

// HUDScope is built from a live authorization check. An owner sees both
// origins. A tree sees only agent jobs in Owners (including Root), and
// Presentation identifies the ordered, labeled projection of those owners.
type HUDScope struct {
	Root         string
	OpenGen      uint64
	AgentTree    bool
	Owners       map[string]bool
	Presentation [32]byte
}

// HUDDelta pairs the journal position with rows and counts from the same
// read. Reset replaces the entire scope. Otherwise only Removed deletes a
// row. Apply Removed before Upserts: an in-window ID reuse can put the same
// ID in both to retire the previous identity before installing its replacement.
// A repeated cursor with no changes permits a conditional 304.
type HUDDelta struct {
	Cursor            string
	Reset             bool
	Upserts           []HostedSummary
	Removed           []string
	SelfRunning       int
	DescendantRunning int
	TotalFinished     int
}

// HUDLockSource is an optional memory-only extension of LockProjector.
// HUDLockChanges atomically snapshots changed domains since after and
// subscribes to the next change. An overflow invalidates earlier cursors.
// The returned slice belongs to the reader, and a nil channel ends watching.
// No method may call back into Hosted. Recheck the revision after enriching
// rows to detect a projection that changed during the read.
type HUDLockSource interface {
	HUDLockChanges(after uint64) (revision uint64, domains []string, overflow bool, changed <-chan struct{})
	HUDLockRevision() uint64
}
