package wscompact

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// TranscriptInput combines independent dialog and current-window tool budgets.
// SharedOrder is true only when dialog Order and tool Seq use one source index.
type TranscriptInput struct {
	Dialog      []DialogItem
	Pointer     string
	Tools       ToolEvidenceSet
	Secrets     []string
	SharedOrder bool
}

// Transcript owns its bounded, scrubbed records. Once built it is immutable and
// can be reused concurrently across ephemeral inference attempts.
type Transcript struct {
	records   []transcriptRecord
	bodyBytes int
	status    EvidenceStatus
	reason    string
	pointer   string
}

type transcriptRecord struct {
	Type          string `json:"type"`
	ID            string `json:"id,omitempty"`
	Seq           uint64 `json:"seq,omitempty"`
	At            string `json:"at,omitempty"`
	Text          string `json:"text,omitempty"`
	CallID        string `json:"call_id,omitempty"`
	ParentID      string `json:"parent_id,omitempty"`
	ParentTool    string `json:"parent_tool,omitempty"`
	Tool          string `json:"tool,omitempty"`
	Args          string `json:"args,omitempty"`
	ArgsTruncated bool   `json:"args_truncated,omitempty"`
	Status        string `json:"status,omitempty"`
	Body          string `json:"body,omitempty"`
	BodyBytes     int    `json:"body_bytes,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	Redacted      bool   `json:"redacted,omitempty"`
	Omitted       string `json:"omitted,omitempty"`
	Orphan        bool   `json:"orphan,omitempty"`
	when          time.Time
	order         uint64
	source        int
	callSource    int
	parentSource  int // Original outer result source; suppression waits until after shedding.
	callIdentity  [sha256.Size]byte
	toolFamily    bool
}

// BuildTranscript performs selection once, before any overflow shedding. It
// never reads files or retains the caller's mutable slices or unbounded bodies.
func BuildTranscript(in TranscriptInput) *Transcript {
	t := &Transcript{status: in.Tools.Status}
	if t.status != EvidenceAvailable && t.status != EvidencePartial && t.status != EvidenceUnavailable {
		t.status = EvidenceAvailable
	}
	t.reason = transcriptField(in.Tools.Reason, in.Secrets)
	t.pointer = strings.Clone(EscapeFramingCloseTags(Scrub(strings.TrimSpace(in.Pointer), in.Secrets...)))
	tools, calls := selectTranscriptTools(in.Tools.Records, in.Secrets, ToolMetaBudgetBytes-len(t.evidenceMarker()))
	items := make([]DialogItem, 0, len(in.Dialog))
	for _, item := range in.Dialog {
		if item.Kind == DialogTool && item.ToolCallID != "" {
			if _, ok := calls[sha256.Sum256([]byte(item.ToolCallID))]; ok {
				continue
			}
		}
		items = append(items, item)
	}
	compactConsumedExecWakes(items)
	dialog := transcriptDialog(selectDialog(items, DialogBytes, in.Secrets))
	t.records = orderTranscript(dialog, tools, in.SharedOrder)
	for _, r := range t.records {
		t.bodyBytes += encodedTextBytes(r.Body)
	}
	return t
}

// Stream emits raw XML dialog and one-line JSON tool/evidence records in their
// causal order, removing the oldest selected body bytes
// against the original total. Skeletons, call arguments and dialog never shed.
func (t *Transcript) Stream(retainPercent int) string {
	in := t.foldInput(retainPercent)
	var out strings.Builder
	out.WriteString(in.marker)
	var group foldGroup
	for _, record := range in.records {
		group.transition(&out, record.group)
		out.WriteString(record.text)
		out.WriteByte('\n')
		group = record.group
	}
	group.transition(&out, foldJSON)
	return out.String()
}

// FoldInput captures the selected journal delta with the same parent-result
// suppression and causal order as Stream(100), before any prompt previews.
func (t *Transcript) FoldInput() *FoldInput {
	return t.foldInput(100)
}

func (t *Transcript) foldInput(retainPercent int) *FoldInput {
	if t == nil {
		return &FoldInput{}
	}
	retainPercent = max(0, min(100, retainPercent))
	shed := t.bodyBytes - t.bodyBytes*retainPercent/100
	// Retain both candidates through budgeting and shedding. Suppress an inner
	// only when its exact outer still carries a failed diagnostic in this render.
	records := append([]transcriptRecord(nil), t.records...)
	for i := range records {
		r := &records[i]
		if shed == 0 {
			break
		}
		if n := encodedTextBytes(r.Body); n > 0 {
			if shed >= n {
				r.Body, r.Omitted = "", "shed"
				shed -= n
			} else {
				r.Body = encodedTail(r.Body, n-shed)
				r.Truncated = true
				if r.Body == "" {
					r.Omitted = "shed"
				}
				shed = 0
			}
		}
	}
	bySource := make(map[int]int)
	for i, r := range records {
		if r.Type == "tool_result" {
			bySource[r.source] = i
		}
	}
	resolved, visiting := make(map[int]bool), make(map[int]bool)
	var retainsBody func(int) bool
	retainsBody = func(i int) bool {
		if visiting[i] {
			return false
		} // Malformed cyclic parent identities prove no redundancy.
		r := &records[i]
		if !resolved[i] {
			visiting[i] = true
			if parent, ok := bySource[r.parentSource]; r.parentSource >= 0 && ok && retainsBody(parent) &&
				(!records[parent].Truncated || (r.Body != "" && strings.Contains(records[parent].Body, r.Body))) {
				r.Body, r.Omitted = "", "parent"
			}
			visiting[i], resolved[i] = false, true
		}
		return r.Status == "failed" && r.Body != ""
	}
	for i, r := range records {
		if r.Type == "tool_result" {
			retainsBody(i)
		}
	}
	in := &FoldInput{marker: t.evidenceMarker(), records: make([]foldRecord, len(records))}
	for i, r := range records {
		if r.Type != "dialog" {
			in.records[i] = newFoldRecord(mustEncodeJSONLine(r), foldJSON)
			continue
		}
		group := foldDialog
		if r.toolFamily {
			group = foldTools
		}
		in.records[i] = newFoldRecord(r.Text, group)
	}
	return in
}

func (t *Transcript) evidenceMarker() string {
	if t.status == EvidenceAvailable {
		return ""
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	_ = e.Encode(struct {
		Type   string         `json:"type"`
		Status EvidenceStatus `json:"status"`
		Reason string         `json:"reason,omitempty"`
	}{"evidence", t.status, t.reason})
	return out.String()
}

// ToolBodyBytes reports the original selected encoded body bytes, including
// per-output truncation markers and excluding JSON quotes (metadata).
func (t *Transcript) ToolBodyBytes() int {
	if t == nil {
		return 0
	}
	return t.bodyBytes
}

func (t *Transcript) HasTools() bool {
	if t == nil {
		return false
	}
	for _, r := range t.records {
		if r.Type != "dialog" {
			return true
		}
	}
	return false
}

func (t *Transcript) Status() EvidenceStatus {
	if t == nil {
		return EvidenceUnavailable
	}
	return t.status
}

func transcriptStamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// Projection must see all dialog entries in one payload. A collision-free
// separator lets it preserve cross-entry mail identity before stream rendering.
func transcriptDialog(entries []renderedDialogEntry) []transcriptRecord {
	if len(entries) == 0 {
		return nil
	}
	texts := make([]string, len(entries))
	for i, entry := range entries {
		texts[i] = entry.text
	}
	joined := strings.Join(texts, "\n")
	separator := "\n\x00entry\x00\n"
	for strings.Contains(joined, separator) {
		separator += "\x00"
	}
	payload := dialogOpenTag + "\n" + strings.Join(texts, separator) + "\n" + dialogCloseTag
	projected := new(MailProjection).Project(payload)
	projected = strings.TrimSuffix(strings.TrimPrefix(projected, dialogOpenTag+"\n"), "\n"+dialogCloseTag)
	texts = strings.Split(projected, separator)
	out := make([]transcriptRecord, len(entries))
	for i, entry := range entries {
		out[i] = transcriptRecord{Type: "dialog", At: transcriptStamp(entry.timestamp), Text: strings.ToValidUTF8(texts[i], "�"), when: entry.timestamp, order: entry.order, source: i, callSource: -1, toolFamily: entry.toolFamily}
	}
	return out
}

// A stable topological merge preserves dialog order and call-before-result,
// even when wall clocks skew. Only SharedOrder compares source indexes across
// dialog and tools; otherwise timestamps are hints, not a global sequence.
func orderTranscript(dialog, tools []transcriptRecord, shared bool) []transcriptRecord {
	all := append(dialog, tools...)
	slices.SortStableFunc(all, func(a, b transcriptRecord) int {
		if shared && a.order != b.order {
			if a.order < b.order {
				return -1
			}
			return 1
		}
		if c := a.when.Compare(b.when); c != 0 {
			return c
		}
		if a.Type == "dialog" && b.Type != "dialog" {
			return -1
		}
		if b.Type == "dialog" && a.Type != "dialog" {
			return 1
		}
		if a.Seq < b.Seq {
			return -1
		}
		if a.Seq > b.Seq {
			return 1
		}
		if a.source < b.source {
			return -1
		}
		if a.source > b.source {
			return 1
		}
		return 0
	})
	out := make([]transcriptRecord, 0, len(all))
	done := make([]bool, len(all))
	callsDone := make(map[int]bool, len(tools))
	nextDialog := 0
	for len(out) < len(all) {
		for i, r := range all {
			if done[i] || r.Type == "dialog" && r.source != nextDialog || r.Type == "tool_result" && r.callSource >= 0 && !callsDone[r.callSource] {
				continue
			}
			done[i] = true
			out = append(out, r)
			if r.Type == "dialog" {
				nextDialog++
			}
			if r.Type == "tool_call" {
				callsDone[r.source] = true
			}
			break
		}
	}
	return out
}
