package wsdashboard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// setDisplay runs only for the selected envelopes. The context projections
// used for attachment lookup have no bodies and cannot establish silence.
func (s *auditSummary) setDisplay(ev *wsaudit.Envelope) {
	if ev.Kind == wsaudit.KindHook {
		h := summarizeAuditHook(ev)
		s.Hook = &h
		s.Subkind = auditHookLabel(ev.Subkind)
		// Never fall back to a clipped params object, even on decode failure.
		s.Title = cmp.Or(h.Message, h.Status, h.Outcome, h.Phase)
		return
	}
	s.Title = auditTitle(ev)
	if ev.Kind == wsaudit.KindThinking {
		s.SignatureOnly, _ = ev.Meta[wsaudit.MetaSignatureOnly].(bool)
		s.ThinkingEmpty = strings.TrimSpace(ev.In) == "" && strings.TrimSpace(ev.Out) == ""
		s.Incomplete = auditIncomplete(ev)
	}
}

func auditIncomplete(ev *wsaudit.Envelope) bool {
	reason, _ := ev.Meta[wsaudit.MetaLossReason].(string)
	lost, _ := metaInt(ev.Meta[wsaudit.MetaLost])
	// Capture writes uint64. Reopened records carry a JSON number.
	count, _ := ev.Meta[wsaudit.MetaLost].(uint64)
	return ev.Meta[wsaudit.MetaIncomplete] == true || reason != "" || lost > 0 || count > 0 || !ev.StoredTrunc.IsEmpty()
}

// Retained name check: decode harness identifiers in retained persisted audit envelopes.
func summarizeAuditHook(ev *wsaudit.Envelope) auditHookSummary {
	var h auditHookSummary
	h.Phase, _ = ev.Meta["phase"].(string)
	h.Status, _ = ev.Meta["status"].(string)
	h.Outcome, _ = ev.Meta["outcome"].(string)
	// Claude omits empty stderr, but the store can also drop it while
	// keeping phase, outcome and exit_code. Overflow makes silence unknown.
	_, dropped := ev.Meta[wsauditstore.MetaTruncated]
	_, lost := ev.Meta[wsaudit.MetaLost]
	_, reason := ev.Meta[wsaudit.MetaLossReason]
	quiet := !dropped && !lost && !reason && ev.StoredTrunc.IsEmpty() &&
		auditMetaMatches(ev.Meta, wsaudit.MetaIncomplete, false) && strings.TrimSpace(ev.In) == ""
	if v, ok := ev.Meta["exit_code"]; ok {
		n, valid := metaInt(v)
		if valid && int64(int(n)) == n {
			code := int(n)
			h.ExitCode = &code
		}
		quiet = quiet && valid && n == 0
	}
	for _, key := range []string{"stderr", "output", "stdout"} {
		if v, ok := ev.Meta[key]; ok {
			text, valid := v.(string)
			quiet = quiet && valid && strings.TrimSpace(text) == ""
			if h.Message == "" {
				h.Message = auditHookMessage(text)
			}
		}
	}

	switch ev.Harness {
	case "codex":
		runQuiet := h.readCodexRun(ev.Out)
		h.SilentSuccess = quiet && h.Phase == "completed" && runQuiet &&
			auditMetaMatches(ev.Meta, "status", "completed") && auditMetaMatches(ev.Meta, "outcome", "success") &&
			auditMetaMatches(ev.Meta, "has_status_message", false) && auditMetaMatches(ev.Meta, "has_entries", false)
	case "claude":
		if h.Message == "" {
			h.Message = auditHookMessage(ev.Out)
		}
		h.SilentSuccess = quiet && h.Phase == "hook_response" && h.Outcome == "success" &&
			h.ExitCode != nil && strings.TrimSpace(ev.Out) == "" && auditMetaMatches(ev.Meta, "status", "completed")
	}
	h.Phase = auditHookLabel(h.Phase)
	h.Status = auditHookLabel(h.Status)
	h.Outcome = auditHookLabel(h.Outcome)
	return h
}

// Optional metadata can contradict a quiet body, but cannot replace one.
func auditMetaMatches(meta map[string]any, key string, want any) bool {
	v, ok := meta[key]
	return !ok || v == want
}

// readCodexRun reads the full stored params on both new and legacy events.
// A null statusMessage is explicit. Missing fields and null entries are not.
func (h *auditHookSummary) readCodexRun(body string) bool {
	var params struct {
		Run struct {
			Status        string          `json:"status"`
			Outcome       string          `json:"outcome"`
			StatusMessage json.RawMessage `json:"statusMessage"`
			Entries       json.RawMessage `json:"entries"`
			ExitCode      *int            `json:"exitCode"`
		} `json:"run"`
	}
	if json.Unmarshal([]byte(body), &params) != nil {
		return false
	}
	run := params.Run
	if h.Status == "" || h.Status == "completed" && run.Status != "" {
		h.Status = run.Status
	}
	if h.Outcome == "" || h.Outcome == "success" && run.Outcome != "" {
		h.Outcome = run.Outcome
	}
	if run.ExitCode != nil && (h.ExitCode == nil || *h.ExitCode == 0) {
		h.ExitCode = run.ExitCode
	}
	var message string
	valid := json.Unmarshal(run.StatusMessage, &message) == nil
	if h.Message == "" {
		h.Message = auditHookMessage(message)
	}
	if len(run.Entries) < 2 || run.Entries[0] != '[' {
		return false
	}
	if len(bytes.TrimSpace(run.Entries[1:len(run.Entries)-1])) == 0 {
		return run.Status == "completed" && valid && strings.TrimSpace(message) == "" &&
			(run.Outcome == "" || run.Outcome == "success") && (run.ExitCode == nil || *run.ExitCode == 0)
	}
	// Any entry prevents silence. Stop at the first readable one without
	// allocating a slice of every entry in a large retained body.
	if h.Message == "" {
		h.Message = auditHookEntry(run.Entries)
	}
	return false
}

func auditHookEntry(raw json.RawMessage) string {
	entries := json.NewDecoder(bytes.NewReader(raw))
	if _, err := entries.Token(); err != nil {
		return ""
	}
	for entries.More() {
		var entry json.RawMessage
		if entries.Decode(&entry) != nil {
			break
		}
		if entry[0] == '{' || entry[0] == '"' {
			if message := auditHookMessage(string(entry)); message != "" {
				return message
			}
		}
	}
	return ""
}

// Bound display work after JSON decoding, leaving enough lookahead to mask
// tokens crossing the final title clip. Evidence checks use the original body.
const auditHookPreviewMax = 1024

var auditHookPartialURL = regexp.MustCompile(`(?i)(https?://)[^/\s]*$`)

func auditHookLabel(text string) string {
	switch text {
	case "", "started", "completed", "running", "success", "failed", "blocked", "denied", "hook_started", "hook_progress", "hook_response":
		return text // Closed list of credential-free literals, never a prefix match.
	}
	preview := clipUTF8(text, auditHookPreviewMax)
	line, _, newline := strings.Cut(preview, "\n")
	if !newline && len(preview) < len(text) {
		// A cut authority can hide its final @ beyond the preview. Mask the
		// entire unfinished authority rather than exposing partial userinfo.
		line = auditHookPartialURL.ReplaceAllString(line, "${1}***")
	}
	text = line
	text = RedactCredentials(wsredact.Secrets(strings.ToValidUTF8(text, "\uFFFD")))
	if len(text) > auditTitleMax {
		return strings.Clone(clipUTF8(text, auditTitleMax))
	}
	return text
}

func auditHookMessage(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	switch text[0] {
	case '{':
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(text), &fields) != nil {
			return ""
		}
		text = ""
		for _, key := range []string{"message", "text", "reason", "systemMessage", "content", "output", "stderr", "stdout", "additionalContext"} {
			if raw := fields[key]; len(raw) > 0 && json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
				break
			}
		}
	case '"':
		var decoded string
		if json.Unmarshal([]byte(text), &decoded) == nil {
			text = decoded
		}
	case '[':
		if json.Valid([]byte(text)) {
			return ""
		}
	}
	line, _, _ := strings.Cut(auditHookLabel(strings.TrimSpace(text)), "\n")
	return strings.TrimSpace(line)
}
