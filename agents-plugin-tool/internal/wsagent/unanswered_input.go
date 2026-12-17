package wsagent

import (
	"slices"
	"sort"
)

// unansweredJournal belongs to one logical turn. Treat published snapshots
// as immutable, including when preparing a durable transaction on a Record copy.
// A cut freezes the accepted prefix until the matching continuation commits.
type unansweredJournal struct {
	Progress     *unansweredProgress `json:"progress,omitempty"`
	TurnID       string              `json:"turn_id"`
	StartedAt    int64               `json:"started_at,omitempty"`
	StartSeq     uint64              `json:"start_seq,omitempty"`
	Sends        uint64              `json:"sends,omitempty"`
	RequestID    string              `json:"request_id,omitempty"`
	Stage        string              `json:"stage,omitempty"`
	Fence        string              `json:"fence,omitempty"`
	QueueRetired bool                `json:"queue_retired,omitempty"`
	IssuedFor    string              `json:"issued_for,omitempty"`
	Entries      []unansweredInput   `json:"entries"`
}

// Accepted is the cross-source acceptance sequence. Zero denotes a candidate
// whose ordinary steer queue still owns recovery. Published is a local receipt,
// never evidence that the model responded to this input.
type unansweredInput struct {
	ID        string `json:"id"`
	Seq       int    `json:"seq,omitempty"`
	Accepted  uint64 `json:"accepted,omitempty"`
	FreshMail bool   `json:"fresh_mail,omitempty"` // No ordinary queue owns a pre-write claim.
	Published bool   `json:"published,omitempty"`
	Sends     uint64 `json:"sends,omitempty"`
	// BodyKey is set only on the wire. Older nested entries omit it.
	BodyKey string `json:"body_key,omitempty"`
	// QueuedInput.inboxIDs is process-local. Preserve the original ID for
	// each nonempty input even if empty claims were folded into its batch.
	InboxIDs []string      `json:"inbox_ids,omitempty"`
	Queued   []QueuedInput `json:"queued,omitempty"`
	Mail     string        `json:"mail,omitempty"`
	Text     string        `json:"text,omitempty"`
}

// Accepted entries form an ordered prefix. The remaining candidates stay in
// submission order, so native receipts can look up a sequence without walking
// the accepted history. Durable receipts use the existing durable queue walk.
func (j *unansweredJournal) pendingStart() int {
	return sort.Search(len(j.Entries), func(i int) bool { return j.Entries[i].Accepted == 0 })
}

func (rec *Record) stageUnanswered(batch []unansweredInput) {
	if len(batch) == 0 {
		return
	}
	var next unansweredJournal
	if j := rec.UnansweredInputs; j != nil {
		next = *j
	} else {
		next.TurnID = newReportID()
		if rec.DurableTurn != nil {
			next.TurnID = rec.DurableTurn.ID
		}
		next.StartedAt, next.StartSeq = rec.TurnStartedAt, rec.TurnStartSeq
	}
	next.Sends = rec.Sends
	next.Progress = rec.unansweredProgress()
	first := len(next.Entries)
	next.Entries = slices.Concat(next.Entries, batch)
	for i := range batch {
		next.Entries[first+i].Sends = rec.Sends
	}
	rec.UnansweredInputs = &next
}

// Native confirmed steers have positive, increasing Seq. A write-only
// transport uses the batch tail directly and never awaits a later echo.
func (j *unansweredJournal) nativeCandidate(seq int) int {
	if j == nil || seq <= 0 {
		return -1
	}
	start := j.pendingStart()
	i := start + sort.Search(len(j.Entries)-start, func(i int) bool {
		return j.Entries[start+i].Seq >= seq
	})
	if i == len(j.Entries) || j.Entries[i].Seq != seq {
		return -1
	}
	return i
}

// Transfer the accepted part of a batch and discard any refused suffix in
// one private copy. The caller commits the ordinary queue in the same write.
func (rec *Record) settleUnanswered(pos, count, accepted int) {
	if pos < 0 || count == 0 {
		return
	}
	next := *rec.UnansweredInputs
	start := next.pendingStart()
	old := next.Entries
	next.Entries = slices.Concat(old[:start], old[pos:pos+accepted], old[start:pos], old[pos+count:])
	if len(next.Entries) == 0 {
		rec.UnansweredInputs = nil
		return
	}
	var last uint64
	if start > 0 {
		last = old[start-1].Accepted
	}
	for i := range accepted {
		entry := &next.Entries[start+i]
		entry.FreshMail = false
		entry.Accepted, entry.Published = last+uint64(i)+1, true
	}
	next.Progress = rec.unansweredProgress()
	if next.StartedAt == 0 || next.StartSeq == 0 && next.StartedAt == rec.TurnStartedAt {
		// A genuine steer can promote an internal turn after staging.
		next.StartedAt, next.StartSeq = rec.TurnStartedAt, rec.TurnStartSeq
	}
	rec.UnansweredInputs = &next
}

func (rec *Record) acceptNativeInput(seq int) {
	rec.settleUnanswered(rec.UnansweredInputs.nativeCandidate(seq), 1, 1)
}

func (rec *Record) discardCandidates() {
	if j := rec.UnansweredInputs; j != nil {
		first := j.pendingStart()
		rec.settleUnanswered(first, len(j.Entries)-first, 0)
	}
}
