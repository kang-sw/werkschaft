package wscompact

import (
	"crypto/sha256"
	"slices"
)

const (
	// Streaming sources retain a fixed frontier before transcript admission.
	EvidenceRecentCap  = 2 * ToolRecordCap
	EvidenceCallCap    = 2 * ToolRecordCap
	EvidenceFailureCap = ToolRecordCap
)

type evidenceCandidate struct {
	event ToolEvidence
	order uint64
	call  *evidenceCandidate
}

// EvidenceCollector bounds retained bodies during a single forward replay.
// Set supplies recent records plus reserved failures and their known calls.
// Beyond these frontiers, BuildTranscript(Set()) defines admission; it does not
// promise the same packing as an unbounded stream of differently sized metadata.
// Call context evicted from the index is explicitly missing, never synthesized.
// Add copies bounded raw fragments; Set scrubs only retained candidates.
// The owner supplies all session secrets before Add and serializes Add/Reset/Set.
type EvidenceCollector struct {
	secrets  []string
	recent   []evidenceCandidate
	failures []evidenceCandidate
	calls    []evidenceCandidate
	order    uint64
}

func NewEvidenceCollector(secrets ...string) *EvidenceCollector {
	return &EvidenceCollector{secrets: slices.Clone(secrets)}
}

func (c *EvidenceCollector) Reset() {
	c.recent, c.failures, c.calls = nil, nil, nil
	c.order = 0
}

// Len reports the recent frontier length, useful for detecting any window delta.
func (c *EvidenceCollector) Len() int {
	if c == nil {
		return 0
	}
	return len(c.recent)
}

func (c *EvidenceCollector) Add(ev ToolEvidence) {
	if ev.Kind != ToolEvidenceCall && ev.Kind != ToolEvidenceResult {
		return
	}
	ev = rawEvidence(ev)
	c.order++
	candidate := evidenceCandidate{event: ev, order: c.order}
	if ev.Kind == ToolEvidenceCall && ev.CallID != "" {
		c.calls = appendCandidate(c.calls, candidate, EvidenceCallCap)
	} else if ev.Kind == ToolEvidenceResult && ev.CallID != "" {
		for i := len(c.calls) - 1; i >= 0; i-- {
			if c.calls[i].event.callKey() == ev.callKey() {
				call := c.calls[i]
				candidate.call = &call
				break
			}
		}
	}
	c.recent = appendCandidate(c.recent, candidate, EvidenceRecentCap)
	if ev.Kind == ToolEvidenceResult && ev.Failed {
		c.failures = appendCandidate(c.failures, candidate, EvidenceFailureCap)
	}
}

func appendCandidate(items []evidenceCandidate, item evidenceCandidate, cap int) []evidenceCandidate {
	if len(items) == cap {
		copy(items, items[1:])
		items[len(items)-1] = item
		return items
	}
	return append(items, item)
}

func (c *EvidenceCollector) Set() ToolEvidenceSet {
	set := ToolEvidenceSet{Status: EvidenceAvailable}
	if c == nil {
		return set
	}
	candidates := make(map[uint64]evidenceCandidate, 2*(len(c.recent)+len(c.failures)))
	for _, group := range [][]evidenceCandidate{c.recent, c.failures} {
		for _, candidate := range group {
			candidates[candidate.order] = candidate
			if candidate.call != nil {
				candidates[candidate.call.order] = *candidate.call
			}
		}
	}
	ordered := make([]evidenceCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		ordered = append(ordered, candidate)
	}
	slices.SortFunc(ordered, func(a, b evidenceCandidate) int {
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
	set.Records = make([]ToolEvidence, 0, len(ordered))
	for _, candidate := range ordered {
		set.Records = append(set.Records, prepareEvidence(candidate.event, c.secrets))
	}
	return set
}

func (ev ToolEvidence) callKey() [sha256.Size]byte {
	if ev.prepared || ev.rawBounded {
		return ev.callIdentity
	}
	return sha256.Sum256([]byte(ev.CallID))
}

func (ev ToolEvidence) eventKey() [sha256.Size]byte {
	if ev.prepared || ev.rawBounded {
		return ev.eventIdentity
	}
	return sha256.Sum256([]byte(ev.ID))
}

func (ev ToolEvidence) parentKey() [sha256.Size]byte {
	if ev.prepared || ev.rawBounded {
		return ev.parentIdentity
	}
	return sha256.Sum256([]byte(ev.ParentID))
}

func prepareEvidence(ev ToolEvidence, secrets []string) ToolEvidence {
	if ev.prepared {
		return ev
	}
	ev.callIdentity, ev.eventIdentity = ev.callKey(), ev.eventKey()
	ev.parentIdentity = ev.parentKey()
	ev.Failed = ev.Failed || ev.Status == "failed"
	if !ev.rawBounded {
		ev.bodyBytes = len(ev.Body)
	}
	var edgeRedacted bool
	ev.Body, edgeRedacted = evidenceCutEdges(ev.Body, ev.bodyCut, secrets)
	ev.bodyCut = 0
	ev.Redacted = ev.Redacted || edgeRedacted
	fields := []*string{&ev.ID, &ev.CallID, &ev.Tool, &ev.ParentID, &ev.ParentTool}
	for i, field := range fields {
		*field, _ = evidenceCutEdges(*field, ev.fieldCuts[i], secrets)
	}
	if ev.Kind == ToolEvidenceResult {
		r := transcriptResultBody(ev, transcriptRecord{Truncated: ev.Truncated, Redacted: ev.Redacted}, secrets)
		ev.Body, ev.Truncated, ev.Redacted = r.Body, r.Truncated, r.Redacted
		ev.Binary = r.Omitted == "binary"
	} else {
		// Match call metadata preparation exactly, including media detection after
		// scrubbing, and keep the same 512-byte encoded argument allowance.
		args := prepareTool(DialogItem{ToolName: ev.Tool, ToolArgs: ev.Body}).ToolArgs
		clean, _ := transcriptClean(args, secrets)
		if ev.Binary || transcriptBinary(clean) {
			clean, ev.Truncated = "[binary/media omitted]", true
		}
		var truncated bool
		ev.Body, truncated = boundEncodedText(clean, 512)
		ev.Truncated = ev.Truncated || truncated
		ev.Binary = false
	}
	// Hash original identities before display bounding; truncated identities
	// must not merge unrelated calls or events. Clone all retained strings.
	ev.ID, ev.CallID = transcriptField(ev.ID, secrets), transcriptField(ev.CallID, secrets)
	ev.Tool, ev.ParentID = transcriptField(ev.Tool, secrets), transcriptField(ev.ParentID, secrets)
	ev.ParentTool = transcriptField(ev.ParentTool, secrets)
	ev.Status = transcriptField(ev.Status, secrets)
	ev.prepared = true
	return ev
}

// Prepared display fields must not be scrubbed again after truncation: a cut
// credential prefix can itself look like a different recognized credential.
func (ev ToolEvidence) displayField(value string, secrets []string) string {
	if ev.prepared {
		return value
	}
	return transcriptField(value, secrets)
}
