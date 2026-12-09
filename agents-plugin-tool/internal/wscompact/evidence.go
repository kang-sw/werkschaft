package wscompact

import (
	"crypto/sha256"
	"time"
)

// ToolEvidenceKind distinguishes a source call from its result.
type ToolEvidenceKind string

const (
	ToolEvidenceCall   ToolEvidenceKind = "tool_call"
	ToolEvidenceResult ToolEvidenceKind = "tool_result"
)

// ToolEvidence is one current-window source event, before assembly scrubs and
// bounds it. ID is the stable event identity; CallID correlates calls/results.
// ParentTool is informational and never proves identity or nesting by itself.
type ToolEvidence struct {
	Kind       ToolEvidenceKind
	ID         string
	Seq        uint64
	At         time.Time
	CallID     string
	ParentID   string
	ParentTool string
	Tool       string
	Failed     bool
	Status     string
	Body       string
	Truncated  bool
	Redacted   bool
	Binary     bool

	// Prepared candidates preserve source lengths and identities after bounding.
	prepared       bool
	rawBounded     bool
	bodyCut        int
	fieldCuts      [5]int
	bodyBytes      int
	callIdentity   [sha256.Size]byte
	eventIdentity  [sha256.Size]byte
	parentIdentity [sha256.Size]byte
}

// EvidenceStatus describes source availability independently of record count.
type EvidenceStatus string

const (
	EvidenceAvailable   EvidenceStatus = "available"
	EvidencePartial     EvidenceStatus = "partial"
	EvidenceUnavailable EvidenceStatus = "unavailable"
)

// ToolEvidenceSet is already restricted to the current window, oldest first.
// Reason is a short downstream-neutral token, never an unsanitized error.
type ToolEvidenceSet struct {
	Status  EvidenceStatus
	Reason  string
	Records []ToolEvidence
}

// Assembly budgets count JSON string content after escaping. Quotes, member
// names, call arguments, omission markers and JSONL framing count as metadata.
const (
	ToolBodyBudgetBytes     = 64 << 10
	ToolBodyPerOutputBytes  = 8 << 10
	ToolFailureReserveBytes = 16 << 10
	ToolMetaBudgetBytes     = 16 << 10
	ToolRecordCap           = 128
)

// ShedPercents is the bounded overflow ladder, relative to the original body
// selection rather than to the preceding attempt.
var ShedPercents = []int{80, 60, 40, 20, 0}
