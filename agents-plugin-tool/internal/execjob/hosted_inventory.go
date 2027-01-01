package execjob

// HostedInventory counts resident metadata rows and output retained by the
// hosted runner. RunningJobs includes every nonterminal row. RetiringJobs
// counts distinct execution IDs even when several predecessors hold one ID.
type HostedInventory struct {
	ResidentJobs  int   `json:"resident_jobs"`
	RunningJobs   int   `json:"running_jobs"`
	FinishedJobs  int   `json:"finished_jobs"`
	TombstoneJobs int   `json:"tombstone_jobs"`
	RetiringJobs  int   `json:"retiring_jobs"`
	MetadataBytes int64 `json:"metadata_bytes"` // Retention budget charge.
	RingRAMBytes  int64 `json:"ring_ram_bytes"`
	RingColdBytes int64 `json:"ring_cold_bytes"` // Retained uncompressed ChunkMeta.Size bytes, zero if unavailable.
	RingJobs      int   `json:"ring_jobs"`
}

// coldOutputInventory is optional. Implementations must read a published
// total without locking the cold store or accessing the database.
type coldOutputInventory interface {
	retainedColdBytes() int64
}

// Inventory returns an O(1) read-only snapshot without pruning metadata or
// sweeping output. Nil runners and unavailable cold accounting report zero.
func (h *Hosted) Inventory() HostedInventory {
	if h == nil {
		return HostedInventory{}
	}

	h.mu.Lock()
	inventory := HostedInventory{
		ResidentJobs:  len(h.jobs),
		RunningJobs:   len(h.jobs) - h.retention.finished,
		FinishedJobs:  h.retention.finished,
		TombstoneJobs: len(h.deleting),
		RetiringJobs:  len(h.retiring),
		MetadataBytes: h.retention.bytes,
	}
	cold, _ := h.opts.ColdStore.(coldOutputInventory)
	if h.rings != nil {
		h.rings.mu.Lock()
		inventory.RingRAMBytes = h.rings.used
		inventory.RingJobs = len(h.rings.jobs)
		h.rings.mu.Unlock()
	}
	h.mu.Unlock()

	// Cold-store calls stay outside both locks, including atomic inventory
	// publication reads; cold bytes can advance independently of RAM counts.
	if cold != nil {
		inventory.RingColdBytes = cold.retainedColdBytes()
	}
	return inventory
}
