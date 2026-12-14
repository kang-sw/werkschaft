package wsagent

import "time"

// compactCapAbort is a worker's cap-abort fence, recorded when a turn ends
// with "compaction rotation cap reached" (compactTurnRotationCap). While it
// is set (conv.compactCapAborted != nil, workers only), kickInput starts no
// turn for stale or system input: system notices (Entry.SystemNotice,
// Entry.EventID, Entry.Cron) and anything that arrived before the abort are
// drained through the normal drain bookkeeping and dropped, so neither the
// worker restarts on an uncompacted session nor its parent stays pinned
// awake (keepsAwakeLocked). Genuine post-abort owner/parent input, or an
// explicit parent ws/compact, clears the fence. Loop-owned, in-memory only.
type compactCapAbort struct {
	// at is the abort instant (Runner opts.Now); inbox entries whose SentAt
	// is not after it are pre-abort.
	at time.Time
	// sends is the conversation's send count at the abort: when no send
	// came after it, every held inbox entry is pre-abort.
	sends uint64
	// mail snapshots Record.Mail at the abort. Mail has no send counter, so
	// its pre-abort set is these identities (matched as a multiset).
	mail []string
}
