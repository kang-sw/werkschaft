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
