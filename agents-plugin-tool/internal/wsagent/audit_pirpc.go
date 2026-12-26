package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
)

// pirpcAudit maps a Pi RPC process's output lines to audit envelopes through
// the capture tap (audit_capture.go). Each line is one record and yields its
// own events; the adapter carries the model request chain and its own
// independent degeneration detector and latch, never shared with the stream
// mapper.
//
// On the first degeneration trip the adapter emits one system
// degeneration_aborted event whose body is only the shared truncation marker.
// Failed assistant/thinking content, errors and summary diagnostics stay
// suppressed until the run settles and a later agent_start clears the latch;
// usage and tool call/result evidence still record.
//
//	user message_end                 -> user (reminder text: system_reminder)
//	assistant message_end            -> one event per content block, in order:
//	                                    text -> assistant_text,
//	                                    thinking -> thinking (an empty or
//	                                    redacted block: signature_only);
//	                                    then system "usage" (tokens, cost, the
//	                                    response id) and, for a failed turn,
//	                                    system "error"; a daemon-owned abort
//	                                    is system "interrupted" with
//	                                    daemon_owned and abort_attribution.
//	                                    The toolCall blocks are not repeated:
//	                                    tool_execution_start
//	                                    records each call as it ran.
//	tool_execution_start             -> tool_call (subkind the tool name,
//	                                    call_id Pi's call id, in the arguments)
//	tool_execution_end               -> tool_result (out the text the model
//	                                    saw, meta.failed on an error result)
//	compaction_end                   -> compaction (out the summary); a failed
//	                                    or aborted one is system
//	                                    "compaction_failed" instead, since no
//	                                    boundary was cut
//	compaction_start, agent_start,
//	turn_start, turn_end, agent_end,
//	agent_settled, auto_retry_start,
//	auto_retry_end, session_info_changed,
//	thinking_level_changed, summarization
//	retry lines, notify and prompt
//	extension requests               -> system, subkind the line type
//
// The stream's own deltas and bookkeeping (response, message_start,
// message_update, tool_execution_update, queue_update, entry_appended,
// extension requests that only draw UI) are recognized and dropped: the
// message_end and tool_execution_end lines carry the whole body. Assistant
// message_update deltas are still inspected by the independent detector,
// including the text_end content fallback, before being dropped. A line of
// any other type is not recognized and capture keeps it raw.
//
// An assistant message_end names its response (responseId), and its events
// and the tool calls that follow carry meta.request, the chain of the
// session's model requests with the context the response reported. A message
// without a response id takes a per-session ordinal in its place.
//
// Free text a provider or a tool can echo (an error body naming a key, a
// bearer credential, a tool output reading the environment) is masked before
// it becomes an event body, along with the session's own MCP token (the one
// the child was launched with, from the mapper, not the daemon's environment);
// the audit store redacts again at persistence.
type pirpcAudit struct {
	session string
	chain   wsaudit.RequestChain
	// ordinal numbers the assistant messages that named no response id.
	ordinal int
	secrets []string

	// Independent degeneration state: audit capture runs before the mapper
	// and must stay marker-only even when the mapper is absent or message_end
	// never arrives.
	segments            degenerationSegments
	degeneration        *degenerationTrip
	degenerationSettled bool
}

// newPiRPCAudit builds the adapter for one session. sessionToken is the MCP
// token the child itself was launched with (empty when it has none); it is
// masked exactly wherever it appears, which the shape-based scrubbing cannot
// promise for a bare token.
func newPiRPCAudit(session, sessionToken string) *pirpcAudit {
	a := &pirpcAudit{session: session}
	if sessionToken != "" {
		a.secrets = append(a.secrets, sessionToken)
	}
	return a
}

var _ auditSource = (*pirpcMapper)(nil)

func (m *pirpcMapper) newAudit(sessionID string) (string, auditAdapter) {
	a := newPiRPCAudit(sessionID, m.sessionToken)
	if m.fallbackKey != "" {
		a.secrets = append(a.secrets, m.fallbackKey)
	}
	return BackendPiRPC, a
}

func (a *pirpcAudit) env(kind wsaudit.Kind, at time.Time) wsaudit.Envelope {
	ev, _ := wsaudit.NewEnvelope(a.session, BackendPiRPC, at, kind)
	return ev
}

func (a *pirpcAudit) scrub(s string) string {
	if s == "" {
		return ""
	}
	return werk.Scrub(s, a.secrets...)
}

func (a *pirpcAudit) system(at time.Time, subkind string, out any) []auditEvent {
	ev := a.env(wsaudit.KindSystem, at)
	ev.Subkind = subkind
	switch v := out.(type) {
	case nil:
	case string:
		ev.Out = a.scrub(v)
	default:
		if raw, err := json.Marshal(v); err == nil {
			ev.Out = a.scrub(string(raw))
		}
	}
	return slotted([]wsaudit.Envelope{ev})
}

func (a *pirpcAudit) markLoss(uint64, string) bool { return false }

func (a *pirpcAudit) flush(time.Time) []auditEvent { return nil }

func (a *pirpcAudit) mapLine(raw []byte, at time.Time) (bool, []auditEvent, []auditEvent) {
	return a.mapLineWithEvidence(raw, at, piAbortEvidence{})
}

func (a *pirpcAudit) mapLineWithEvidence(raw []byte, at time.Time, evidence piAbortEvidence) (bool, []auditEvent, []auditEvent) {
	raw = bytes.TrimSpace(raw)
	var ev pirpcEnvelope
	if len(raw) == 0 || json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
		// A latched degeneration suppresses raw post-trip frames (including
		// unknown or malformed lines) so failed output cannot leak as KindOther.
		if a.degeneration != nil {
			return true, nil, nil
		}
		return false, nil, nil
	}
	tripped := a.degeneration != nil
	switch ev.Type {
	case "message_start":
		// An assistant message_start begins a new segment; match the mapper's
		// reply-buffer reset so text_end fallback and thresholds stay aligned.
		if a.degeneration == nil {
			var msg pirpcMessage
			if json.Unmarshal(ev.Message, &msg) == nil && msg.Role == "assistant" {
				a.resetDegenerationSegments()
			}
		}
		return true, nil, nil
	case "response", "message_update", "tool_execution_update",
		"queue_update", "entry_appended":
		if ev.Type == "message_update" {
			return a.mapMessageUpdate(ev.AssistantMessageEvent, at)
		}
		return true, nil, nil
	case "message_end":
		a.resetDegenerationSegments()
		return true, nil, a.messageEnd(ev.Message, at, evidence)
	case "tool_execution_start":
		a.resetDegenerationSegments()
		return true, nil, a.toolStart(ev, at)
	case "tool_execution_end":
		return true, nil, a.toolEnd(ev, at)
	case "compaction_start":
		return true, nil, a.system(at, ev.Type, map[string]any{"reason": ev.Reason, "trigger": pirpcCompactionTrigger(ev.Reason)})
	case "compaction_end":
		if tripped {
			return true, nil, nil
		}
		return true, nil, a.compactionEnd(ev, at)
	case "agent_start":
		a.resetDegenerationForAgentStart()
		return true, nil, a.system(at, ev.Type, nil)
	case "turn_start":
		return true, nil, a.system(at, ev.Type, nil)
	case "turn_end":
		a.resetDegenerationSegments()
		return true, nil, a.system(at, ev.Type, nil)
	case "agent_end":
		return true, nil, a.system(at, ev.Type, map[string]any{"messages": len(ev.Messages), "will_retry": ev.WillRetry})
	case "agent_settled":
		if a.degeneration != nil {
			a.degenerationSettled = true
		}
		return true, nil, a.system(at, ev.Type, map[string]any{"aborted": ev.Aborted})
	case "auto_retry_start":
		if tripped {
			return true, nil, nil
		}
		return true, nil, a.system(at, ev.Type, map[string]any{
			"attempt": ev.Attempt, "max_attempts": ev.MaxAttempts, "delay_ms": ev.DelayMs, "error": ev.ErrorMessage,
		})
	case "auto_retry_end":
		if tripped {
			return true, nil, nil
		}
		return true, nil, a.system(at, ev.Type, map[string]any{"attempt": ev.Attempt, "final_error": ev.FinalError})
	case "session_info_changed", "thinking_level_changed", "summarization_retry_scheduled",
		"summarization_retry_attempt_start":
		if tripped {
			return true, nil, nil
		}
		return true, nil, a.system(at, ev.Type, a.lineBody(raw))
	case "extension_ui_request":
		if tripped {
			return true, nil, nil
		}
		return true, nil, a.extensionRequest(ev, at)
	}
	if tripped {
		return true, nil, nil
	}
	return false, nil, nil
}

// lineBody is a bookkeeping line's own fields as recorded: compact, minus the
// envelope's type (it is the subkind).
func (a *pirpcAudit) lineBody(raw []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return compactJSON(raw)
	}
	delete(m, "type")
	out, err := json.Marshal(m)
	if err != nil {
		return compactJSON(raw)
	}
	return string(out)
}

func (a *pirpcAudit) extensionRequest(ev pirpcEnvelope, at time.Time) []auditEvent {
	switch ev.Method {
	case "notify":
		var msg string
		if json.Unmarshal(ev.Message, &msg) != nil {
			msg = strings.TrimSpace(string(ev.Message))
		}
		if msg == "" {
			return nil
		}
		var pr pirpcProviderResponseEvent
		if json.Unmarshal([]byte(msg), &pr) == nil && pr.Event == "provider_response" {
			return a.system(at, "provider_response", map[string]any{
				"status": pr.Status, "provider": pr.Provider, "model": pr.Model, "retry_after": pr.RetryAfter,
			})
		}
		evs := a.system(at, "notify", msg)
		if ev.NotifyType != "" {
			setMeta(&evs[0].ev, "notify_type", ev.NotifyType)
		}
		return evs
	case "select", "confirm", "input", "editor":
		// The daemon answers every prompt with a cancel; the body (options, a
		// default) is the extension's and is not recorded.
		return a.system(at, "extension_ui_request", map[string]any{"method": ev.Method})
	}
	return nil
}

func (a *pirpcAudit) messageEnd(raw json.RawMessage, at time.Time, evidence piAbortEvidence) []auditEvent {
	var msg pirpcMessage
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	switch msg.Role {
	case "user":
		text := extractPiRPCContentText(msg.Content)
		if text == "" {
			return nil
		}
		ev := a.env(wsaudit.KindUser, at)
		ev.Out = a.scrub(text)
		if isReminder(text) {
			ev.Kind = wsaudit.KindSystemReminder
		}
		return slotted([]wsaudit.Envelope{ev})
	case "assistant":
		return a.assistantEnd(raw, msg, at, evidence)
	}
	return nil
}

type pirpcAuditMessage struct {
	ResponseID string `json:"responseId"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Content    []struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		Thinking  string `json:"thinking"`
		Redacted  bool   `json:"redacted"`
		Signature string `json:"thinkingSignature"`
	} `json:"content"`
}

func (a *pirpcAudit) assistantEnd(raw json.RawMessage, msg pirpcMessage, at time.Time, evidence piAbortEvidence) []auditEvent {
	tripped := a.degeneration != nil
	var full pirpcAuditMessage
	contentBlocks := 0
	if tripped {
		// Preserve response identity, usage metadata and content-block count
		// without decoding the failed assistant text/thinking bodies into
		// memory.
		var meta struct {
			ResponseID string `json:"responseId"`
			Provider   string `json:"provider"`
			Model      string `json:"model"`
			Content    []struct {
				Type string `json:"type"`
			} `json:"content"`
		}
		_ = json.Unmarshal(raw, &meta)
		full.ResponseID, full.Provider, full.Model = meta.ResponseID, meta.Provider, meta.Model
		contentBlocks = len(meta.Content)
	} else {
		_ = json.Unmarshal(raw, &full)
		contentBlocks = len(full.Content)
	}
	if msg.Timestamp > 0 {
		at = time.UnixMilli(msg.Timestamp)
	}

	// The chain advances once per response, before its events are built.
	id := full.ResponseID
	if id == "" && (msg.Usage != nil || contentBlocks > 0) {
		a.ordinal++
		id = fmt.Sprintf("pirpc-%s-%d", a.session, a.ordinal)
	}
	var ctx int64
	if u := msg.Usage; u != nil {
		ctx = u.Input + u.CacheRead + u.CacheWrite
	}
	a.chain.See(id, ctx, msg.Usage != nil)
	request := a.chain.Meta()

	var out []auditEvent
	if !tripped {
		for i, b := range full.Content {
			switch b.Type {
			case "text":
				if b.Text == "" {
					continue
				}
				ev := a.env(wsaudit.KindAssistantText, at)
				ev.Out = a.scrub(b.Text)
				withRequest(&ev, request)
				out = append(out, auditEvent{slot: i, ev: ev})
			case "thinking":
				ev := a.env(wsaudit.KindThinking, at)
				ev.Out = a.scrub(b.Thinking)
				if b.Redacted || b.Thinking == "" {
					setMeta(&ev, wsaudit.MetaSignatureOnly, true)
				}
				withRequest(&ev, request)
				out = append(out, auditEvent{slot: i, ev: ev})
			}
		}
	}
	// The slots past the content blocks are the message's own system events.
	next := len(full.Content)
	if u := msg.Usage; u != nil {
		body := piUsageAuditBody(u)
		if full.Provider != "" {
			body["provider"] = full.Provider
		}
		if full.Model != "" {
			body["model"] = full.Model
		}
		if msg.StopReason != "" {
			body["stop_reason"] = msg.StopReason
		}
		if full.ResponseID != "" {
			body["response_id"] = full.ResponseID
		}
		evs := a.system(at, "usage", body)
		withRequest(&evs[0].ev, request)
		out = append(out, auditEvent{slot: next, ev: evs[0].ev})
	}
	next++
	if !tripped && (msg.ErrorMessage != "" || msg.StopReason == "error") {
		text := msg.ErrorMessage
		if text == "" {
			text = "assistant turn ended with error"
		}
		if attribution := piAbortAttribution(text, evidence.observed, evidence.replay); attribution != "" {
			evs := a.system(at, "interrupted", text)
			setMeta(&evs[0].ev, "daemon_owned", true)
			setMeta(&evs[0].ev, "abort_attribution", attribution)
			setMeta(&evs[0].ev, "stop_reason", msg.StopReason)
			withRequest(&evs[0].ev, request)
			out = append(out, auditEvent{slot: next, ev: evs[0].ev})
		} else {
			evs := a.system(at, "error", text)
			setMeta(&evs[0].ev, "stop_reason", msg.StopReason)
			withRequest(&evs[0].ev, request)
			out = append(out, auditEvent{slot: next, ev: evs[0].ev})
		}
	}
	return out
}

func (a *pirpcAudit) toolStart(ev pirpcEnvelope, at time.Time) []auditEvent {
	if ev.ToolCallID == "" {
		return nil
	}
	e := a.env(wsaudit.KindToolCall, at)
	e.Subkind, e.CallID = ev.ToolName, ev.ToolCallID
	if len(ev.Args) > 0 && string(ev.Args) != "null" {
		e.In = a.scrub(compactJSON(ev.Args))
	}
	if ev.ParentToolCallID != "" {
		setMeta(&e, "parent_call_id", ev.ParentToolCallID)
	}
	withRequest(&e, a.chain.Meta())
	return slotted([]wsaudit.Envelope{e})
}

func (a *pirpcAudit) toolEnd(ev pirpcEnvelope, at time.Time) []auditEvent {
	if ev.ToolCallID == "" {
		return nil
	}
	e := a.env(wsaudit.KindToolResult, at)
	e.Subkind, e.CallID = ev.ToolName, ev.ToolCallID
	// Counted on the raw result: the text extraction below drops image blocks.
	attachAuditImageMeta(&e, countAuditImages(ev.Result))
	text := extractPiRPCToolResultText(ev.Result)
	if text == "" && len(ev.Result) > 0 && string(ev.Result) != "null" && string(ev.Result) != "{}" {
		text = compactJSON(ev.Result)
	}
	e.Out = a.scrub(text)
	if ev.IsError {
		setMeta(&e, "failed", true)
	}
	if ev.ParentToolCallID != "" {
		setMeta(&e, "parent_call_id", ev.ParentToolCallID)
	}
	return slotted([]wsaudit.Envelope{e})
}

func (a *pirpcAudit) compactionEnd(ev pirpcEnvelope, at time.Time) []auditEvent {
	trigger := pirpcCompactionTrigger(ev.Reason)
	var res struct {
		Summary      string      `json:"summary"`
		TokensBefore int64       `json:"tokensBefore"`
		Usage        *pirpcUsage `json:"usage"`
	}
	_ = json.Unmarshal(ev.Result, &res)
	if ev.Aborted || strings.TrimSpace(ev.ErrorMessage) != "" {
		evs := a.system(at, "compaction_failed", ev.ErrorMessage)
		setMeta(&evs[0].ev, "aborted", ev.Aborted)
		setMeta(&evs[0].ev, "trigger", trigger)
		if body := piUsageAuditBody(res.Usage); body != nil {
			setMeta(&evs[0].ev, "usage", body)
		}
		return evs
	}
	e := a.env(wsaudit.KindCompaction, at)
	e.Out = a.scrub(res.Summary)
	setMeta(&e, "trigger", trigger)
	setMeta(&e, "reason", ev.Reason)
	setMeta(&e, "will_retry", ev.WillRetry)
	if res.TokensBefore > 0 {
		setMeta(&e, "tokens_before", res.TokensBefore)
	}
	if body := piUsageAuditBody(res.Usage); body != nil {
		setMeta(&e, "usage", body)
	}
	return slotted([]wsaudit.Envelope{e})
}
