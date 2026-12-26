package wsdashboard

// shareBenchHolder is a session source that reads snapshots through a cache of
// its own, as the daemon's sources do. It is apart from the benchmark so the
// holder's method signature can be swapped without touching it.
type shareBenchHolder struct {
	SessionSource
	cache SnapshotCache
}

// A signature that stopped matching would silently leave the second cache out.
var _ LiveSnapshotHolder = (*shareBenchHolder)(nil)

func (h *shareBenchHolder) SetLiveSnapshot(stateDir, replyID string, live LiveSnapshot) {
	h.cache.SetLiveParsed(stateDir, replyID, live)
}

func (h *shareBenchHolder) ClearLiveSnapshot(stateDir, replyID string) {
	h.cache.ClearLive(stateDir, replyID)
}
