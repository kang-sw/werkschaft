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
