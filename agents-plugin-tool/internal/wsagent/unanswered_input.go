package wsagent

// unansweredJournal belongs to one logical turn. Treat published snapshots
// as immutable, including when preparing a durable transaction on a Record copy.
// A cut freezes the accepted prefix until the matching continuation commits.
type unansweredJournal struct {
	TurnID    string            `json:"turn_id"`
	StartedAt int64             `json:"started_at,omitempty"`
	StartSeq  uint64            `json:"start_seq,omitempty"`
	Sends     uint64            `json:"sends,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
	Stage     string            `json:"stage,omitempty"`
	Entries   []unansweredInput `json:"entries"`
}

// Accepted is the cross-source acceptance sequence. Zero denotes a candidate
// whose ordinary steer queue still owns recovery. Published is a local receipt,
// never evidence that the model responded to this input.
type unansweredInput struct {
	ID        string        `json:"id"`
	Seq       int           `json:"seq,omitempty"`
	Accepted  uint64        `json:"accepted,omitempty"`
	Published bool          `json:"published,omitempty"`
	Queued    []QueuedInput `json:"queued,omitempty"`
	Mail      string        `json:"mail,omitempty"`
	Text      string        `json:"text,omitempty"`
}
