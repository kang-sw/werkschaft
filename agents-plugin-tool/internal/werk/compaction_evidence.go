package werk

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// Journal ordinals are shared by dialog and tools, including separate content
// parts of one message. They do not depend on provider timestamps or IDs.
func (a *compactArchive) nextOrder() uint64 {
	a.order++
	return a.order
}

func (a *compactArchive) observeTool(kind wscompact.ToolEvidenceKind, callID, name, body string, binary bool) {
	order := a.nextOrder()
	a.tools = append(a.tools, wscompact.ToolEvidence{
		Kind: kind, ID: fmt.Sprintf("journal-%d", order), Seq: order,
		CallID: callID, Tool: name, Body: body, Binary: binary,
	})
}

func (a *compactArchive) transcript(path string) *wscompact.Transcript {
	return wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog: a.items[a.postCutStart:], Pointer: "Raw conversation log (relative to the session directory): " + path,
		Tools:   wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: a.tools},
		Secrets: a.secrets, SharedOrder: true,
	})
}

// function_call_output normally contains a string. Accept content-part arrays
// as well, but exclude media regardless of whether it is wrapped in that string.
// The journal does not persist LineToolEnd.Failed; never guess it from prose.
func compactOutput(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		text = string(raw)
	}
	var value any
	binary := json.Unmarshal([]byte(text), &value) == nil && compactMedia(value)
	return text, binary
}

func compactMedia(value any) bool {
	switch v := value.(type) {
	case []any:
		for _, part := range v {
			if compactMedia(part) {
				return true
			}
		}
	case map[string]any:
		kind, _ := v["type"].(string)
		kind = strings.ToLower(kind)
		if strings.Contains(kind, "image") || strings.Contains(kind, "audio") || strings.Contains(kind, "video") {
			return true
		}
		for _, part := range v {
			if compactMedia(part) {
				return true
			}
		}
	}
	return false
}

// summaryInput keeps prior prose and task separate from the single JSONL
// string. Both pooled and primary routes use the immutable captured transcript.
func (req CompactionSummaryRequest) summaryInput(retainPercent int) string {
	encoded, _ := json.Marshal(struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
		Task         compactionSummaryTask      `json:"task"`
		Transcript   string                     `json:"transcript"`
	}{wscompact.SnapshotFromSummary(wscompact.ProseOnlyDraft(req.PriorSummary).Summary()),
		compactionSummaryTask{req.Ticket, req.Phase, req.Playbook}, req.Transcript.JSONL(retainPercent)})
	return string(encoded)
}

type compactionSummaryTask struct {
	Ticket   string `json:"ticket,omitempty"`
	Phase    string `json:"phase,omitempty"`
	Playbook string `json:"playbook,omitempty"`
}

// Session-scoped host secrets are captured before replay. A standalone MCP
// client may also hold a credential outside Config.SummarySecrets. Provider
// Token callbacks stay lazy and are never invoked just to assemble evidence.
func (a *Agent) compactionSecrets() []string {
	secrets := append([]string(nil), a.cfg.SummarySecrets...)
	if mcp, ok := a.cfg.WS.(*MCP); ok && mcp != nil {
		secrets = append(secrets, mcp.Token)
	}
	return secrets
}
