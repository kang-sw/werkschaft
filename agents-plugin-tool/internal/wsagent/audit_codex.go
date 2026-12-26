package wsagent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// codexAudit maps the Codex app-server stream to audit envelopes
// (Decision 1's second adapter): tool items (a call when the item starts, a
// result when it completes, both keyed by the item id as call_id),
// reasoning items as thinking, hooks, sub-agent activity, the
// contextCompaction item's completion as the compaction boundary (the
// model-seen cut; recorded for 0.160.0 in codex-0.160.0-hosted-lead.jsonl,
// unverified for 0.170.0, whose probes never start a thread), server requests and
// responses, and every other notification as a system event. Streaming
// deltas (agent message text, command output) are recognized and dropped:
// the completed item carries the whole body.
type codexAudit struct {
	session string
	// started are the tool items whose call was captured, so a completed
	// item never repeats it.
	started map[string]bool
	// reqNonce keeps synthetic request IDs unique across resumes; threads
	// holds one request chain per thread.
	reqNonce string
	threads  map[string]*codexThreadRequest
}

// codexThreadRequest is one thread's request chain. The stream names no
// request: one opens at its first tool call (or at its usage report when it
// made none) and closes at the thread/tokenUsage/updated that reports it.
type codexThreadRequest struct {
	chain wsaudit.RequestChain
	// closedChain is chain as of the last closed request, restored when a
	// turn ends with a request still open.
	closedChain  wsaudit.RequestChain
	ordinal      uint64
	curID        string
	open         bool
	lastTotal    codexAuditTokenTotal
	hasLastTotal bool
}

type codexAuditTokenTotal struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
}

type codexAuditTokenUsage struct {
	Last *struct {
		InputTokens int64 `json:"inputTokens"`
	} `json:"last"`
	Total *codexAuditTokenTotal `json:"total"`
}

func codexThreadKey(threadID string) string {
	return cmp.Or(threadID, "default")
}

func (a *codexAudit) threadReq(threadID string) *codexThreadRequest {
	key := codexThreadKey(threadID)
	tr := a.threads[key]
	if tr == nil {
		tr = &codexThreadRequest{}
		a.threads[key] = tr
	}
	return tr
}

// openRequest starts the thread's next request unless one is already open.
func (a *codexAudit) openRequest(threadID string) *codexThreadRequest {
	tr := a.threadReq(threadID)
	if !tr.open {
		tr.ordinal++
		tr.curID = fmt.Sprintf("codex-%s-%s-%d", a.reqNonce, codexThreadKey(threadID), tr.ordinal)
		tr.chain.See(tr.curID, 0, false)
		tr.open = true
	}
	return tr
}

// closeRequest attaches the thread's request, with its context size, to the
// usage event reporting it. A report with no input (a compaction or resume
// replay) or with an unchanged total (a replayed report) describes no new
// request and leaves the chain alone.
func (a *codexAudit) closeRequest(ev *wsaudit.Envelope, threadID string, usage codexAuditTokenUsage) {
	if usage.Last == nil || usage.Last.InputTokens <= 0 {
		return
	}
	tr := a.threadReq(threadID)
	if usage.Total != nil {
		if tr.hasLastTotal && *usage.Total == tr.lastTotal {
			return
		}
		tr.lastTotal, tr.hasLastTotal = *usage.Total, true
	}
	a.openRequest(threadID)
	tr.chain.See(tr.curID, usage.Last.InputTokens, true)
	tr.closedChain = tr.chain
	withRequest(ev, tr.chain.Meta())
	tr.open = false
}

// abortOpenRequest drops a request the thread's turn ended without reporting
// usage for. The chain returns to the last closed request and the ordinal
// stays, so the abandoned ID is never reused.
func (a *codexAudit) abortOpenRequest(threadID string) {
	if tr := a.threads[codexThreadKey(threadID)]; tr != nil && tr.open {
		tr.chain = tr.closedChain
		tr.open = false
		tr.curID = ""
	}
}

func newCodexAudit(session string) *codexAudit {
	return &codexAudit{session: session, started: map[string]bool{}, reqNonce: newAuditRequestNonce(), threads: map[string]*codexThreadRequest{}}
}

// codexAuditItem is the part of an app-server item the adapter reads.
type codexAuditItem struct {
	ID               string          `json:"id"`
	Type             string          `json:"type"`
	Text             string          `json:"text"`
	Status           string          `json:"status"`
	Command          string          `json:"command"`
	Cwd              string          `json:"cwd"`
	Server           string          `json:"server"`
	Tool             string          `json:"tool"`
	Duration         json.RawMessage `json:"duration"`
	Seconds          json.RawMessage `json:"seconds"`
	DurationMs       json.RawMessage `json:"durationMs"`
	Arguments        json.RawMessage `json:"arguments"`
	Result           json.RawMessage `json:"result"`
	Error            json.RawMessage `json:"error"`
	ExitCode         *int            `json:"exitCode"`
	AggregatedOutput *string         `json:"aggregatedOutput"`
	Changes          json.RawMessage `json:"changes"`
	Query            string          `json:"query"`
	Path             string          `json:"path"`
	Prompt           *string         `json:"prompt"`
	Kind             string          `json:"kind"`
	AgentThreadID    string          `json:"agentThreadId"`
	AgentPath        string          `json:"agentPath"`
	Summary          json.RawMessage `json:"summary"`
	Content          json.RawMessage `json:"content"`
	ContentItems     json.RawMessage `json:"contentItems"`
}

var codexToolItems = map[string]bool{
	"commandExecution": true, "mcpToolCall": true, "fileChange": true, "webSearch": true,
	"sleep": true, "imageView": true, "collabAgentToolCall": true, "dynamicToolCall": true,
}

func (a *codexAudit) env(kind wsaudit.Kind, at time.Time) wsaudit.Envelope {
	ev, _ := wsaudit.NewEnvelope(a.session, BackendCodex, at, kind)
	return ev
}

func (a *codexAudit) mapLine(line []byte, at time.Time) (bool, []auditEvent, []auditEvent) {
	recognized, evs := a.mapOwn(line, at)
	return recognized, nil, evs
}

func (a *codexAudit) mapOwn(line []byte, at time.Time) (bool, []auditEvent) {
	var msg codexWire
	if json.Unmarshal(line, &msg) != nil {
		return false, nil
	}
	hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
	switch {
	case msg.Method != "" && hasID:
		ev := a.env(wsaudit.KindSystem, at)
		ev.Subkind = "request:" + msg.Method
		var p struct {
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(msg.Params, &p) == nil {
			ev.CallID = p.ItemID
		}
		ev.Out = compactJSON(line)
		return true, slotted([]wsaudit.Envelope{ev})
	case msg.Method == "" && hasID:
		ev := a.env(wsaudit.KindSystem, at)
		ev.Subkind = "response"
		if msg.Error != nil {
			ev.Subkind = "response:error"
		}
		ev.Out = compactJSON(line)
		return true, slotted([]wsaudit.Envelope{ev})
	case msg.Method == "":
		return false, nil
	}
	var p struct {
		Item       codexAuditItem       `json:"item"`
		ThreadID   string               `json:"threadId"`
		TokenUsage codexAuditTokenUsage `json:"tokenUsage"`
		Run        struct {
			ID            string          `json:"id"`
			EventName     string          `json:"eventName"`
			Status        string          `json:"status"`
			StatusMessage json.RawMessage `json:"statusMessage"`
			Entries       json.RawMessage `json:"entries"`
		} `json:"run"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	switch msg.Method {
	case "item/started", "item/completed":
		return true, a.item(p.Item, p.ThreadID, msg.Method == "item/completed", at)
	case "item/agentMessage/delta", "item/commandExecution/outputDelta", "item/reasoning/summaryTextDelta",
		"item/reasoning/textDelta", "item/fileChange/outputDelta":
		return true, nil
	case "hook/started", "hook/completed":
		ev := a.env(wsaudit.KindHook, at)
		ev.Subkind = p.Run.EventName
		setMeta(&ev, "phase", strings.TrimPrefix(msg.Method, "hook/"))
		setMeta(&ev, "hook_id", p.Run.ID)
		if p.Run.Status != "" {
			setMeta(&ev, "status", p.Run.Status)
		}
		// Keep free text in Out, where the store redacts it. A missing or
		// ill-typed field is unknown. An explicit null statusMessage is quiet.
		var message string
		if json.Unmarshal(p.Run.StatusMessage, &message) == nil {
			setMeta(&ev, "has_status_message", strings.TrimSpace(message) != "")
		}
		if raw := p.Run.Entries; len(raw) >= 2 && raw[0] == '[' {
			setMeta(&ev, "has_entries", len(bytes.TrimSpace(raw[1:len(raw)-1])) != 0)
		}
		ev.Out = compactJSON(msg.Params)
		return true, slotted([]wsaudit.Envelope{ev})
	}
	ev := a.env(wsaudit.KindSystem, at)
	ev.Subkind = msg.Method
	ev.Out = compactJSON(line)
	switch msg.Method {
	case "thread/tokenUsage/updated":
		a.closeRequest(&ev, p.ThreadID, p.TokenUsage)
	case "turn/completed":
		a.abortOpenRequest(p.ThreadID)
	}
	return true, slotted([]wsaudit.Envelope{ev})
}

func (a *codexAudit) item(it codexAuditItem, threadID string, done bool, at time.Time) []auditEvent {
	switch {
	case codexToolItems[it.Type]:
		var out []auditEvent
		if !a.started[it.ID] {
			a.started[it.ID] = true
			call := a.env(wsaudit.KindToolCall, at)
			call.Subkind, call.CallID, call.In = codexToolName(it), it.ID, codexToolInput(it)
			// Provisional: no context size until the usage report.
			withRequest(&call, a.openRequest(threadID).chain.Meta())
			out = append(out, auditEvent{key: codexCallKey(it.ID), ev: call})
		}
		if done {
			delete(a.started, it.ID)
			res := a.env(wsaudit.KindToolResult, at)
			res.Subkind, res.CallID, res.Out = codexToolName(it), it.ID, codexToolOutput(it)
			if it.Status != "" {
				setMeta(&res, "status", it.Status)
			}
			if it.ExitCode != nil {
				setMeta(&res, "exit_code", *it.ExitCode)
			}
			if codexPresent(it.Error) {
				setMeta(&res, "error", compactJSON(it.Error))
			}
			images := countAuditImages(it.Result)
			if images.Count == 0 && codexPresent(it.ContentItems) {
				images = countAuditImages(it.ContentItems)
			}
			attachAuditImageMeta(&res, images)
			// The record's only slotted event, whether or not it also
			// yields the call; past slot 0, which an unkeyed call (an item
			// without an id) takes in the same record.
			slot := 0
			if codexCallKey(it.ID) == "" {
				slot = 1
			}
			out = append(out, auditEvent{slot: slot, ev: res})
		}
		return out
	case it.Type == "reasoning":
		if !done {
			return nil
		}
		ev := a.env(wsaudit.KindThinking, at)
		ev.Out = codexReasoningText(it)
		if ev.Out == "" {
			// Codex sends an encrypted reasoning item with no readable text.
			setMeta(&ev, wsaudit.MetaSignatureOnly, true)
		}
		return slotted([]wsaudit.Envelope{ev})
	case it.Type == "contextCompaction":
		if !done {
			return nil
		}
		return slotted([]wsaudit.Envelope{a.env(wsaudit.KindCompaction, at)})
	case it.Type == "subAgentActivity":
		ev := a.env(wsaudit.KindSubagent, at)
		ev.Subkind, ev.AgentID, ev.ParentID = it.Kind, it.AgentThreadID, it.ID
		ev.Out = it.AgentPath
		if !done {
			return nil
		}
		return slotted([]wsaudit.Envelope{ev})
	case it.Type == "userMessage":
		if !done {
			return nil
		}
		ev := a.env(wsaudit.KindUser, at)
		ev.Out = codexContentText(it.Content)
		if isReminder(ev.Out) {
			ev.Kind = wsaudit.KindSystemReminder
		}
		return slotted([]wsaudit.Envelope{ev})
	case it.Type == "agentMessage":
		if !done {
			return nil
		}
		ev := a.env(wsaudit.KindAssistantText, at)
		ev.Out = it.Text
		return slotted([]wsaudit.Envelope{ev})
	}
	if !done {
		return nil
	}
	ev := a.env(wsaudit.KindSystem, at)
	ev.Subkind = "item:" + it.Type
	raw, _ := json.Marshal(it)
	ev.Out = string(raw)
	return slotted([]wsaudit.Envelope{ev})
}

// codexCallKey is a tool call's identity: its item, not the record that
// yields it. The started item yields the call; the completed one yields it
// only when the started one never mapped (wrapped out of the ring before a
// replay, or before this capture attached), and then finds the started
// one's call retained instead of shifting the result or recording a loss.
// An item without an id keeps its record's identity (slot 0; its result
// takes slot 1).
func codexCallKey(id string) string {
	if id == "" {
		return ""
	}
	return "call." + wsaudit.NormalizeID(id)
}

func codexToolName(it codexAuditItem) string {
	switch it.Type {
	case "mcpToolCall":
		return it.Server + "/" + it.Tool
	case "collabAgentToolCall", "dynamicToolCall":
		if it.Tool != "" {
			return it.Type + "/" + it.Tool
		}
	}
	return it.Type
}

func codexToolInput(it codexAuditItem) string {
	switch it.Type {
	case "sleep":
		fields := map[string]json.RawMessage{}
		for key, value := range map[string]json.RawMessage{"duration": it.Duration, "seconds": it.Seconds, "durationMs": it.DurationMs, "arguments": it.Arguments} {
			if codexPresent(value) {
				fields[key] = value
			}
		}
		raw, _ := json.Marshal(fields)
		return string(raw)
	case "commandExecution":
		raw, _ := json.Marshal(map[string]string{"command": it.Command, "cwd": it.Cwd})
		return string(raw)
	case "mcpToolCall", "dynamicToolCall":
		return compactJSON(it.Arguments)
	case "fileChange":
		return compactJSON(it.Changes)
	case "webSearch":
		return it.Query
	case "imageView":
		return it.Path
	case "collabAgentToolCall":
		if it.Prompt != nil {
			return *it.Prompt
		}
	}
	return ""
}

func codexToolOutput(it codexAuditItem) string {
	switch {
	case it.AggregatedOutput != nil:
		return *it.AggregatedOutput
	case codexPresent(it.Result):
		var r struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(it.Result, &r) == nil && len(r.Content) > 0 {
			var texts []string
			for _, c := range r.Content {
				if c.Type == "text" {
					texts = append(texts, c.Text)
				}
			}
			if len(texts) > 0 {
				return strings.Join(texts, "\n")
			}
		}
		return compactJSON(it.Result)
	case codexPresent(it.Error):
		return compactJSON(it.Error)
	}
	return ""
}

// codexReasoningText joins a reasoning item's readable summary and content
// parts (strings, or objects with a text field).
func codexReasoningText(it codexAuditItem) string {
	var parts []string
	for _, raw := range []json.RawMessage{it.Summary, it.Content} {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			continue
		}
		for _, item := range list {
			var s string
			if json.Unmarshal(item, &s) == nil {
				parts = append(parts, s)
				continue
			}
			var obj struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(item, &obj) == nil && obj.Text != "" {
				parts = append(parts, obj.Text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func codexContentText(raw json.RawMessage) string {
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var parts []string
	for _, c := range list {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (a *codexAudit) markLoss(uint64, string) bool { return false }

func (a *codexAudit) flush(time.Time) []auditEvent { return nil }
