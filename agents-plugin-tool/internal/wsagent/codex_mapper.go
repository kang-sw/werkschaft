package wsagent

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Codex app-server omits the JSON-RPC version member. Request ids may be
// strings or integers; server request ids are echoed without conversion.
type codexWire struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *codexError     `json:"error"`
}

type codexError struct {
	Code    *int            `json:"code,omitempty"`
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
}

// CodexRPCError preserves a Codex app-server JSON-RPC error's numeric code and
// codexErrorInfo alongside its message so callers (such as 2a -> 2b fallback
// triggers) can match exact error signatures rather than message substrings.
type CodexRPCError struct {
	Code    int
	HasCode bool
	Message string
	Info    string
	RawInfo json.RawMessage
}

func (e *CodexRPCError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Info != "" {
		return e.Info
	}
	if e.HasCode {
		return fmt.Sprintf("codex rpc error %d", e.Code)
	}
	return "codex rpc error"
}

func codexErrorToRPC(err *codexError) *CodexRPCError {
	if err == nil {
		return nil
	}
	out := &CodexRPCError{
		Message: err.Message,
		Info:    rawString(err.Info),
		RawInfo: slices.Clone(err.Info),
	}
	if err.Code != nil {
		out.Code = *err.Code
		out.HasCode = true
	}
	return out
}

type codexTurn struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Items  []codexItem `json:"items"`
	Error  *codexError `json:"error"`
	// ItemsView is "full" when Items is the turn's whole history.
	ItemsView string `json:"itemsView"`
}

type codexItem struct {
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
	// Kind, AgentThreadID, and AgentPath are a subAgentActivity item's: the
	// transition (started or completed), the child's thread, and its path.
	Kind          string                       `json:"kind"`
	AgentThreadID string                       `json:"agentThreadId"`
	AgentPath     string                       `json:"agentPath"`
	Content       []codexshard.UserMessagePart `json:"content"`
	preMaskID     string
}

func (item codexItem) auditItem() codexAuditItem {
	return codexAuditItem{
		ID:               item.ID,
		Type:             item.Type,
		Text:             item.Text,
		Status:           item.Status,
		Command:          item.Command,
		Cwd:              item.Cwd,
		Server:           item.Server,
		Tool:             item.Tool,
		Arguments:        item.Arguments,
		Duration:         item.Duration,
		Seconds:          item.Seconds,
		DurationMs:       item.DurationMs,
		Result:           item.Result,
		Error:            item.Error,
		ExitCode:         item.ExitCode,
		AggregatedOutput: item.AggregatedOutput,
		Changes:          item.Changes,
		Query:            item.Query,
		Path:             item.Path,
		Prompt:           item.Prompt,
	}
}

type codexStatus struct {
	Type        string   `json:"type"`
	ActiveFlags []string `json:"activeFlags"`
}

type codexThread struct {
	ID      string      `json:"id"`
	Version string      `json:"cliVersion"`
	Model   *string     `json:"model"`
	Status  codexStatus `json:"status"`
	Turns   []codexTurn `json:"turns"`
}

type codexPendingApproval struct {
	raw         json.RawMessage
	method      string
	turn        string
	permissions json.RawMessage
	answered    bool
}

// Notification state is scoped by thread AND turn. An interrupted command
// can complete during a later turn, still naming the old turn. Such a line
// must not finish the new turn's tools, reply, or approvals.
type codexMapper struct {
	mu sync.Mutex

	sessionID string
	turnID    string
	endedTurn string
	// A recovery read issued for a replay gap becomes stale only if a
	// live turn boundary wins after the holder's ReplayDone marker.
	replayComplete          bool
	liveBoundarySinceReplay bool
	batches                 batchTracker
	texts                   map[string]string
	started                 map[string]bool
	finished                map[string]bool
	// persisted contains native reply identities read once from the durable
	// conversation ring before reattach, not merely from the holder replay.
	persisted   map[string]bool
	approvals   map[string]*codexPendingApproval
	studioFiles map[string]rigStudioCodexFile
	compact     bool
	retry       int
	// readOnlyWorker is set at start for a worker opened with approval policy
	// never: it has no approval path, so a server request that would reach the
	// runner is declined here instead of resting on Codex never sending one.
	readOnlyWorker bool
	worker         bool
	// track follows a worker's open turn for its recovery.
	track     codexTurnTracker
	rigStudio bool // approval path correlation is private to Studio
	// nativeSeen holds the subAgentActivity item ids already mapped (its
	// item/started and item/completed envelopes are one transition), oldest
	// first in nativeOrder and bounded by codexNativeSeenCap; nativeOpen maps
	// a running native child's thread to its row id. Neither is turn-scoped.
	nativeSeen        map[string]bool
	nativeOrder       []string
	nativeOpen        map[string]string
	nativeSeenThreads map[string]bool
	model             string
	lastTotals        map[string]codexTokenTotals
	// context and limits are the latest figures of each half of the
	// session's usage. A status event replaces the snapshot's whole usage,
	// and Codex pushes the halves as separate notifications, so every status
	// event carries both.
	context *wslive.UsageContext
	limits  []wslive.UsageLimit
	// now overrides wall time (epoch ms) for deterministic tests; nil uses time.Now.
	now func() int64
	// codexHome scopes model/list reports to the process's resolved CODEX_HOME.
	codexHome string
}

var _ replayStateMapper = (*codexMapper)(nil)

// replayState advances the mapper past a terminal boundary that was observed
// before the holder's gap. A recovery read after that gap must be allowed to
// settle the new hold once; the persisted native identity still suppresses
// duplicate final text.
func (m *codexMapper) replayState(ev Event) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ev.ReplayGap {
		m.turnID = ""
		m.endedTurn = ""
		m.track.otherStarted = false
	}
	if ev.ReplayDone {
		m.resumeWorkerTurn()
		m.replayComplete = true
		m.liveBoundarySinceReplay = false
	}
	return nil
}

// codexNativeSeenCap bounds the remembered subAgentActivity ids; an id
// forgotten past it is harmless, since the reducer keeps a settled native
// row from changing again.
const codexNativeSeenCap = 256

type codexTokenTotals struct {
	Input      int64
	Cached     int64
	CacheWrite int64
	Output     int64
}

func newCodexMapper(session string) *codexMapper {
	return &codexMapper{
		sessionID:         session,
		batches:           batchTracker{epoch: newBatchTracker("codex").epoch, callIDs: true},
		texts:             map[string]string{},
		started:           map[string]bool{},
		finished:          map[string]bool{},
		persisted:         map[string]bool{},
		approvals:         map[string]*codexPendingApproval{},
		nativeSeen:        map[string]bool{},
		nativeOpen:        map[string]string{},
		nativeSeenThreads: map[string]bool{},
		lastTotals:        map[string]codexTokenTotals{},
	}
}

func (m *codexMapper) setModel(model string) {
	m.mu.Lock()
	m.model = strings.TrimSpace(model)
	m.mu.Unlock()
}

func (m *codexMapper) session() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionID
}

func (m *codexMapper) active() (string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionID, m.turnID
}

func codexRequestKind(id json.RawMessage) string {
	var text string
	if json.Unmarshal(id, &text) != nil {
		return ""
	}
	parts := strings.Split(text, "/")
	if len(parts) != 4 || parts[0] != "wsc" {
		return ""
	}
	return parts[1]
}

func (m *codexMapper) mapLine(line []byte, replies lineReplies) []Event {
	var msg codexWire
	if json.Unmarshal(line, &msg) != nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UnixMilli()
	if m.now != nil {
		now = m.now()
	}
	hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
	switch {
	case msg.Method != "" && hasID:
		return m.request(msg, replies, now)
	case msg.Method == "" && hasID:
		return m.response(msg, replies, now)
	case msg.Method == "account/rateLimits/updated":
		return m.limitsStatus(codexLimits(msg.Params))
	}

	var p struct {
		ThreadID       string          `json:"threadId"`
		TurnID         string          `json:"turnId"`
		Turn           codexTurn       `json:"turn"`
		Item           codexItem       `json:"item"`
		WSPreMaskID    string          `json:"wsPreMaskID"`
		ItemID         string          `json:"itemId"`
		Delta          string          `json:"delta"`
		Status         codexStatus     `json:"status"`
		RequestID      json.RawMessage `json:"requestId"`
		StartedAtMs    int64           `json:"startedAtMs"`
		CompletedAtMs  int64           `json:"completedAtMs"`
		Error          codexError      `json:"error"`
		WillRetry      bool            `json:"willRetry"`
		ThreadSettings struct {
			ApprovalPolicy json.RawMessage `json:"approvalPolicy"`
			SandboxPolicy  json.RawMessage `json:"sandboxPolicy"`
		} `json:"threadSettings"`
	}
	if json.Unmarshal(msg.Params, &p) != nil || m.sessionID == "" {
		return nil
	}
	if p.ThreadID != m.sessionID {
		if msg.Method == "thread/tokenUsage/updated" && p.ThreadID != "" && m.nativeSeenThreads[p.ThreadID] {
			if td, ok := m.codexTokenDelta(p.ThreadID, msg.Params, now); ok {
				return []Event{{TokenUsages: []TokenUsageDelta{td}}}
			}
		}
		return nil
	}
	if p.TurnID != "" && p.TurnID == m.track.turn {
		m.resumeWorkerTurn()
	}
	switch msg.Method {
	case "turn/started":
		if p.Turn.ID == "" || p.Turn.ID == m.turnID || p.Turn.ID == m.endedTurn || m.track.settled[p.Turn.ID] {
			return nil
		}
		m.track.otherStarted = p.Turn.ID != m.track.turn
		m.liveBoundarySinceReplay = true
		m.turnID = p.Turn.ID
		clear(m.texts)
		clear(m.started)
		clear(m.finished)
		return []Event{{TurnStart: true, codexTurnID: p.Turn.ID}}
	case "turn/completed":
		if p.Turn.ID == "" || p.Turn.ID == m.endedTurn || m.track.settled[p.Turn.ID] || (m.turnID != "" && p.Turn.ID != m.turnID) {
			return nil
		}
		m.liveBoundarySinceReplay = true
		return m.endTurn(p.Turn, now)
	case "thread/status/changed":
		return []Event{{HarnessState: codexHarnessState(p.Status)}}
	case "thread/settings/updated":
		if mode := codexPermissionObservation(p.ThreadSettings.SandboxPolicy, p.ThreadSettings.ApprovalPolicy, m.worker); mode != "" {
			return []Event{{PermissionMode: mode}}
		}
	case "serverRequest/resolved":
		id := string(compactRaw(p.RequestID))
		if _, ok := m.approvals[id]; !ok {
			return nil
		}
		delete(m.approvals, id)
		return []Event{{ApprovalDone: id}}
	case "thread/compacted":
		m.compact = false
		return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}}}
	case "error":
		if p.TurnID != "" && p.TurnID != m.turnID {
			return nil
		}
		if p.WillRetry {
			m.retry++
			return []Event{{Retry: &wslive.Retry{Attempt: m.retry, Error: p.Error.Message}}}
		}
		return append(m.codexAlert(&p.Error, now), Event{Notice: "codex: " + p.Error.Message})
	}

	// A native subagent's lifecycle is the parent thread's, not its turn's:
	// its completion can arrive after the parent turn settled, or after a
	// replay gap. Foreign-thread traffic stays dropped above.
	if (msg.Method == "item/started" || msg.Method == "item/completed") && p.Item.Type == "subAgentActivity" {
		at := p.StartedAtMs
		if msg.Method == "item/completed" {
			at = p.CompletedAtMs
		}
		return m.subAgentActivity(p.Item, at)
	}

	// Items and token usage are turn-local, unlike the thread-wide status
	// and approval-resolution notifications handled above.
	if p.TurnID == "" || p.TurnID != m.turnID {
		return nil
	}
	switch msg.Method {
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		return []Event{{ModelContent: true}}
	case "item/agentMessage/delta":
		if p.ItemID == "" || m.finished[p.ItemID] {
			return nil
		}
		m.texts[p.ItemID] += p.Delta
		return []Event{
			{RetryEnd: true},
			{
				Live:            &wslive.Event{Kind: wslive.KindReply, Text: m.texts[p.ItemID]},
				GenuineActivity: strings.TrimSpace(m.texts[p.ItemID]) != "",
			},
		}
	case "item/started":
		p.Item.preMaskID = p.WSPreMaskID
		return m.item(p.TurnID, p.Item, false, now)
	case "item/completed":
		return m.item(p.TurnID, p.Item, true, now)
	case "thread/tokenUsage/updated":
		evs := m.contextStatus(codexUsage(msg.Params))
		if td, ok := m.codexTokenDelta(p.ThreadID, msg.Params, now); ok {
			if len(evs) > 0 {
				evs[0].TokenUsages = append(evs[0].TokenUsages, td)
			} else {
				evs = []Event{{TokenUsages: []TokenUsageDelta{td}}}
			}
		}
		return evs
	}
	return nil
}

func codexHarnessState(status codexStatus) string {
	switch status.Type {
	case "idle":
		return HarnessIdle
	case "active":
		if slices.Contains(status.ActiveFlags, "waitingOnApproval") {
			return HarnessWaiting
		}
		return HarnessRunning
	}
	return ""
}

// codexTurnRunning is the shared status interpretation for thread/read. An
// omitted thread id is allowed. Reject a non-empty foreign id and any
// unknown or contradictory idle history to keep the runner's hold intact.
func codexTurnRunning(thread codexThread, sessionID string) (bool, error) {
	if thread.ID != "" && thread.ID != sessionID {
		return true, fmt.Errorf("Codex thread/read returned thread %q, want %q", thread.ID, sessionID)
	}
	switch thread.Status.Type {
	case "active":
		return true, nil
	case "idle":
		if len(thread.Turns) == 0 {
			return false, nil
		}
		switch thread.Turns[len(thread.Turns)-1].Status {
		case "completed", "interrupted", "failed":
			return false, nil
		default:
			return true, fmt.Errorf("Codex thread/read has contradictory idle turn status %q", thread.Turns[len(thread.Turns)-1].Status)
		}
	default:
		return true, fmt.Errorf("Codex thread/read has unknown status %q", thread.Status.Type)
	}
}

func (m *codexMapper) response(msg codexWire, replies lineReplies, now int64) []Event {
	kind := codexRequestKind(msg.ID)
	if kind == "" {
		return nil
	}
	answer := controlAnswer{ok: msg.Error == nil, body: msg.Result}
	if msg.Error != nil {
		answer.err = msg.Error.Message
		answer.errVal = codexErrorToRPC(msg.Error)
	}
	var out []Event
	if answer.ok {
		switch kind {
		case "open":
			var r struct {
				Thread         codexThread     `json:"thread"`
				Model          string          `json:"model"`
				ApprovalPolicy json.RawMessage `json:"approvalPolicy"`
				Sandbox        json.RawMessage `json:"sandbox"`
			}
			if json.Unmarshal(msg.Result, &r) != nil || r.Thread.ID == "" {
				answer.ok, answer.err = false, "Codex thread response has no thread id"
				break
			}
			if m.sessionID != "" && m.sessionID != r.Thread.ID {
				// Warm thread/start reset: clear per-thread turn/item state so
				// the new thread starts clean even if it reuses turn or item ids.
				m.turnID, m.endedTurn, m.compact, m.retry, m.context = "", "", false, 0, nil
				clear(m.texts)
				clear(m.started)
				clear(m.finished)
				clear(m.approvals)
				clear(m.lastTotals)
				clear(m.nativeSeenThreads)
			}
			if r.Thread.Model != nil && strings.TrimSpace(*r.Thread.Model) != "" {
				m.model = strings.TrimSpace(*r.Thread.Model)
			} else if strings.TrimSpace(r.Model) != "" {
				m.model = strings.TrimSpace(r.Model)
			}
			m.sessionID = r.Thread.ID
			var demoted []CapabilityItem
			if r.Thread.Model == nil {
				demoted = append(demoted, ItemModelEffort)
			}
			if !codexPresent(r.ApprovalPolicy) || !codexPresent(r.Sandbox) {
				demoted = append(demoted, ItemApproval)
			}
			// No app-server report gives an aggregate running-background
			// count. Tool removal is not evidence of known zero work.
			unknown := -1
			out = []Event{
				{SessionID: m.sessionID},
				{Harness: &HarnessReport{Version: r.Thread.Version, Demoted: demoted}},
				{BackgroundTasks: &unknown},
				{Live: &wslive.Event{Kind: wslive.KindCommands, Commands: []wslive.SlashCommand{
					{Name: "compact", Description: "Compact the conversation"},
				}}},
			}
			if mode := codexPermissionObservation(r.Sandbox, r.ApprovalPolicy, m.worker); mode != "" {
				out = append(out, Event{PermissionMode: mode})
			}
		case "models":
			codexModelsForHome(m.codexHome, msg.Result)
		case "recover":
			switch id := rawString(msg.ID); {
			case !m.worker || id == m.track.idleRead:
				out = m.recover(msg.Result, now)
			case id == m.track.read:
				m.track.read = ""
				out = m.recoverWorkerTurn(id, msg.Result, now)
			}
		case "control":
			if m.worker {
				out = append(out, Event{SteerAnswer: &SteerAnswer{request: rawString(msg.ID)}})
			}
		case "compactSteer":
			out = append(out, Event{compactSteerReply: &compactSteerReply{id: rawString(msg.ID)}})
		}
	} else if kind == "control" && m.worker {
		out = append(out, Event{SteerAnswer: &SteerAnswer{Refusal: answer.err, request: rawString(msg.ID)}})
	} else if kind == "compactSteer" {
		out = append(out, Event{compactSteerReply: &compactSteerReply{id: rawString(msg.ID), refusal: answer.err}})
	}
	// Notifications, not control acknowledgements, own turn boundaries.
	// In particular, a late turn/start response cannot reopen an ended turn.
	replies.answer(rawString(msg.ID), answer)
	return out
}

// codexSteerID correlates an accepted userMessage echo with the journaled
// steer text through the pre-mask digest carried by an opt-in shard holder.
type codexSteerID string

func (id codexSteerID) matches(text string) bool {
	return id != "" && codexshard.PreMaskID(text) == string(id)
}

func codexPresent(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

// codexPermissionObservation turns the app-server's reported per-run settings
// into the native mode State already exposes. A mismatched approval policy is
// retained in the observation string so it cannot earn partial quality by
// looking like the requested sandbox. Empty or unknown reports stay pending.
func codexPermissionObservation(sandbox, approval json.RawMessage, worker bool) string {
	var box struct {
		Type string `json:"type"`
	}
	var policy string
	if json.Unmarshal(sandbox, &box) != nil || json.Unmarshal(approval, &policy) != nil || policy == "" {
		return ""
	}
	mode := map[string]string{
		"readOnly":         "read-only",
		"workspaceWrite":   "workspace-write",
		"dangerFullAccess": "danger-full-access",
	}[box.Type]
	if mode == "" {
		return ""
	}
	want := "on-request"
	if worker {
		if mode == "read-only" {
			want = "never"
		}
	} else if mode == "danger-full-access" {
		want = "never"
	}
	if policy != want {
		return fmt.Sprintf("%s (approval %s)", mode, policy)
	}
	return mode
}

func (m *codexMapper) item(turn string, item codexItem, done bool, now int64) []Event {
	m.rememberStudioFile(turn, item, done)
	if item.ID == "" || m.finished[item.ID] || (!done && m.started[item.ID]) {
		return nil
	}
	if done {
		m.finished[item.ID] = true
	} else {
		m.started[item.ID] = true
	}
	switch item.Type {
	case "userMessage":
		if done || !m.worker {
			return nil
		}
		text := codexshard.UserMessageText(item.Content)
		if text == "" {
			return nil
		}
		ev := Event{UserTaken: text, userItemID: item.ID, codexTurnID: turn}
		if item.preMaskID != "" {
			ev.userTakenID = codexSteerID(item.preMaskID)
		}
		return []Event{ev}
	case "agentMessage":
		if !done {
			return nil
		}
		delete(m.texts, item.ID)
		source := "codex/" + m.sessionID + "/" + turn + "/" + item.ID
		if strings.TrimSpace(item.Text) == "" || m.persisted[source] {
			return nil
		}
		if m.track.turn == turn {
			// Its history can repeat the item after another turn has started.
			m.persisted[source] = true
		}
		return []Event{
			{
				Live:            &wslive.Event{Kind: wslive.KindReply, Text: item.Text, Final: true, Source: source},
				GenuineActivity: true,
			},
			{RetryEnd: true},
		}
	case "commandExecution", "mcpToolCall", "fileChange", "webSearch", "imageView", "sleep":
		if !done {
			name, args := item.Type, item.Command
			switch item.Type {
			case "sleep":
				args = codexToolInput(item.auditItem())
			case "mcpToolCall":
				name, args = item.Server+"/"+item.Tool, argsPreview(item.Arguments)
			case "fileChange":
				args = codexFileChangePreview(item.Changes, item.Path, item.Command)
			}
			return m.batches.addCall(m.turnID, item.ID, name, args, len(codexToolInput(item.auditItem())), now)
		}
		if item.Type == "fileChange" {
			if args := codexFileChangePreview(item.Changes, item.Path, item.Command); args != "" {
				m.batches.fillArgs(item.ID, args)
			}
		}
		failed := item.Status == "failed" || item.Status == "declined" ||
			(item.ExitCode != nil && *item.ExitCode != 0) || codexPresent(item.Error)
		out := m.batches.endCall(item.ID, failed, len(codexToolOutput(item.auditItem())), now)
		if len(out) > 0 && out[0].Live != nil && out[0].Live.Kind == wslive.KindAgent {
			out[0].GenuineActivity = true
		}
		if !failed && (item.Server == "ws" || item.Server == "wsflow") && slices.Contains(resultTools, item.Tool) {
			var result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			_ = json.Unmarshal(item.Result, &result)
			var texts []string
			for _, content := range result.Content {
				texts = append(texts, content.Text)
			}
			out = append(out, resultEvents(item.Tool, strings.Join(texts, "\n"))...)
		}
		return out
	case "contextCompaction":
		m.compact = !done
		phase := wslive.CompactStart
		if done {
			phase = wslive.CompactEnd
		}
		return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: phase}}}
	}
	return nil
}

// subAgentActivity maps one parent-thread subAgentActivity envelope to a
// native subagent row transition at the envelope's time (0 leaves it to
// intake). An activity's item/started and item/completed envelopes are one
// transition, mapped once by item id. kind started opens row
// codex-native:<item id>, labelled by agentPath's last segment, unless that
// child thread already has an open row; kind completed ends the open row of
// that child thread done, and is dropped when none is open.
func (m *codexMapper) subAgentActivity(item codexItem, at int64) []Event {
	if item.ID == "" || m.nativeSeen[item.ID] {
		return nil
	}
	m.nativeSeen[item.ID] = true
	m.nativeOrder = append(m.nativeOrder, item.ID)
	if over := len(m.nativeOrder) - codexNativeSeenCap; over > 0 {
		for _, id := range m.nativeOrder[:over] {
			delete(m.nativeSeen, id)
		}
		m.nativeOrder = slices.Delete(m.nativeOrder, 0, over)
	}
	at = max(at, 0)
	switch item.Kind {
	case "started":
		if item.AgentThreadID == "" {
			return nil
		}
		if _, open := m.nativeOpen[item.AgentThreadID]; open {
			// A second start for a child thread whose row is still open
			// keeps that row: replacing it would orphan it running.
			return nil
		}
		row := wslive.NativeCodexPrefix + item.ID
		label := path.Base(strings.TrimRight(item.AgentPath, "/"))
		if label == "." || label == "/" || label == "" {
			label = "subagent"
		}
		if m.nativeSeenThreads == nil {
			m.nativeSeenThreads = map[string]bool{}
		}
		m.nativeSeenThreads[item.AgentThreadID] = true
		m.nativeOpen[item.AgentThreadID] = row
		return []Event{{Live: &wslive.Event{Kind: wslive.KindAgent, AgentID: row, Label: label, Status: wslive.StatusRunning, At: at}}}
	case "completed":
		row, ok := m.nativeOpen[item.AgentThreadID]
		if !ok || item.AgentThreadID == "" {
			return nil
		}
		delete(m.nativeOpen, item.AgentThreadID)
		return []Event{{Live: &wslive.Event{Kind: wslive.KindAgent, AgentID: row, Status: wslive.StatusDone, At: at}}}
	}
	return nil
}

func (m *codexMapper) endTurn(turn codexTurn, now int64) []Event {
	var out []Event
	// The summary contains the final answer even when item/completed left
	// the holder ring. Already completed messages are not emitted twice.
	for _, item := range turn.Items {
		if item.Type == "agentMessage" {
			evs := m.item(turn.ID, item, true, now)
			if turn.Status == "failed" || turn.Error != nil {
				for i := range evs {
					evs[i].GenuineActivity = false
				}
			}
			out = append(out, evs...)
		}
	}
	if event := m.batches.finish(now, true); event != nil {
		out = append(out, *event)
	}
	for id, approval := range m.approvals {
		if approval.turn == turn.ID || approval.turn == "" {
			delete(m.approvals, id)
			out = append(out, Event{ApprovalDone: id})
		}
	}
	end := Event{TurnEnd: true}
	switch turn.Status {
	case "interrupted":
		end.TurnReason = wslive.TurnAborted
	case "failed":
		end.TurnError = "Codex turn failed"
		if turn.Error != nil {
			end.TurnErrorVal = codexErrorToRPC(turn.Error)
			if turn.Error.Message != "" {
				end.TurnError = turn.Error.Message
			}
		}
	}
	if m.compact {
		// A turn can finish without confirming that its compact item
		// completed. Only an item completion or thread/compacted confirms it.
		out = append(out, Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: end.TurnError}})
		m.compact = false
	}
	out = append(out, m.codexAlert(turn.Error, now)...)
	m.turnID, m.endedTurn, m.retry = "", turn.ID, 0
	if turn.ID == m.track.turn {
		m.track.ended = true
	}
	return append(out, Event{RetryEnd: true}, end)
}

// recover runs on the reader, in order with notifications. Its final reply
// precedes TurnEnd on the same stream, so queued input cannot overtake it.
func (m *codexMapper) recover(raw json.RawMessage, now int64) []Event {
	if m.replayComplete && m.liveBoundarySinceReplay {
		return nil
	}
	var r struct {
		Thread codexThread `json:"thread"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return []Event{{Notice: "Codex recovery returned a different or malformed thread; input remains held"}}
	}
	running, err := codexTurnRunning(r.Thread, m.sessionID)
	if err != nil {
		return []Event{{Notice: err.Error() + "; input remains held"}}
	}
	if r.Thread.Model != nil && strings.TrimSpace(*r.Thread.Model) != "" {
		m.model = strings.TrimSpace(*r.Thread.Model)
	}
	out := []Event{{HarnessState: codexHarnessState(r.Thread.Status)}}
	if running {
		activeTurn := ""
		for _, turn := range r.Thread.Turns {
			if turn.Status == "inProgress" {
				activeTurn = turn.ID
			}
		}
		if activeTurn != "" {
			m.turnID = activeTurn
		}
		return out
	}
	if len(r.Thread.Turns) == 0 {
		// An empty history proves only an idle, never-used thread.
		return append(out, Event{TurnEnd: true})
	}
	turn := r.Thread.Turns[len(r.Thread.Turns)-1]
	return append(out, m.endTurn(turn, now)...)
}

func (m *codexMapper) request(msg codexWire, replies lineReplies, now int64) []Event {
	var p struct {
		ThreadID    string          `json:"threadId"`
		TurnID      string          `json:"turnId"`
		ItemID      string          `json:"itemId"`
		Reason      string          `json:"reason"`
		Message     string          `json:"message"`
		Command     string          `json:"command"`
		Permissions json.RawMessage `json:"permissions"`
		Meta        struct {
			ApprovalKind string `json:"codex_approval_kind"`
		} `json:"_meta"`
	}
	refuse := func(text string) []Event {
		replies.send(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32601, "message": text}})
		return []Event{{Notice: text}}
	}
	if json.Unmarshal(msg.Params, &p) != nil || m.sessionID == "" || p.ThreadID != m.sessionID {
		return refuse("ws does not serve requests from another or malformed Codex thread")
	}
	if p.TurnID != "" && (p.TurnID == m.endedTurn || (m.turnID != "" && p.TurnID != m.turnID)) {
		return refuse("ws does not serve requests from a stale Codex turn")
	}
	switch msg.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
	case "mcpServer/elicitation/request":
		if p.Meta.ApprovalKind != "mcp_tool_call" {
			return refuse(claudeChatOnlyDenial)
		}
	case "item/tool/requestUserInput":
		return refuse(claudeChatOnlyDenial)
	default:
		return refuse("ws does not support the Codex server request " + msg.Method)
	}
	if m.readOnlyWorker {
		return refuse("ws declines the Codex request " + msg.Method + ": a read-only worker has no approval path")
	}

	raw := compactRaw(msg.ID)
	id := string(raw)
	if _, exists := m.approvals[id]; exists {
		return nil
	}
	m.approvals[id] = &codexPendingApproval{
		raw: raw, method: msg.Method, turn: p.TurnID, permissions: p.Permissions,
	}
	description := p.Reason
	if description == "" {
		description = p.Message
	}
	if description == "" {
		description = p.Command
	}
	description += " (ws supports allow/deny only; session grants, policy amendments, cancel and elicitation persist are unsupported.)"
	input := slices.Clone(msg.Params)
	if m.rigStudio && msg.Method == "item/fileChange/requestApproval" {
		input = m.studioFileApproval(p.TurnID, p.ItemID, input)
	}
	return []Event{{Approval: &ApprovalRequest{
		ID: id, Tool: msg.Method, Input: input,
		Description: description, ToolUseID: p.ItemID, StartedAt: now,
	}}}
}

func (m *codexMapper) approvalAnswer(id string, allow bool) (json.RawMessage, any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	approval := m.approvals[id]
	if approval == nil || approval.answered {
		return nil, nil, fmt.Errorf("Codex has no unanswered approval %q", id)
	}
	decision := "decline"
	if allow {
		decision = "accept"
	}
	var result any = map[string]any{"decision": decision}
	switch approval.method {
	case "item/permissions/requestApproval":
		permissions := json.RawMessage(`{}`)
		if allow {
			if !codexPresent(approval.permissions) {
				return nil, nil, fmt.Errorf("Codex permission request has no permissions to grant")
			}
			permissions = approval.permissions
		}
		result = map[string]any{"permissions": permissions, "scope": "turn"}
	case "mcpServer/elicitation/request":
		result = map[string]any{"action": decision}
	}
	approval.answered = true
	return approval.raw, result, nil
}

func (m *codexMapper) codexAlert(err *codexError, now int64) []Event {
	if err == nil {
		return nil
	}
	kind := ""
	switch rawString(err.Info) {
	case "unauthorized":
		kind = wslive.NoticeLogin
	case "usageLimitExceeded", "rateLimitExceeded":
		kind = wslive.NoticeUsageLimit
	}
	if kind == "" {
		return nil
	}
	var resetsAt int64
	if kind == wslive.NoticeUsageLimit {
		for _, limit := range m.limits {
			if limit.Percent >= 100 && limit.ResetsAt > now && limit.ResetsAt > resetsAt {
				resetsAt = limit.ResetsAt
			}
		}
	}
	return []Event{{Alert: &wslive.Notice{Kind: kind, Text: err.Message, ResetsAt: resetsAt}}}
}

// codexModels keeps only the harness's advertised choices for the default
// resolved CODEX_HOME, including the union of visible models' effort values.
// Opening a dashboard never probes an account or creates a thread just to
// populate these lists.
func codexModels(raw json.RawMessage) {
	codexModelsForHome("", raw)
}

func codexModelsForHome(home string, raw json.RawMessage) {
	var r struct {
		Data []struct {
			Model   string `json:"model"`
			Hidden  bool   `json:"hidden"`
			Efforts []struct {
				Effort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Data == nil {
		return
	}
	var models []ModelChoice
	var efforts []string
	for _, model := range r.Data {
		if model.Hidden || model.Model == "" {
			continue
		}
		thinking := len(model.Efforts) > 0
		models = append(models, ModelChoice{ID: model.Model, Thinking: &thinking})
		for _, effort := range model.Efforts {
			if effort.Effort != "" && !slices.Contains(efforts, effort.Effort) {
				efforts = append(efforts, effort.Effort)
			}
		}
	}
	key := normalizeCodexHomeKey(home)
	codexChoices.Lock()
	defer codexChoices.Unlock()
	if codexChoices.byHome == nil {
		codexChoices.byHome = map[string]codexChoiceEntry{}
	}
	codexChoices.byHome[key] = codexChoiceEntry{models: models, efforts: efforts, at: time.Now()}
}

func (m *codexMapper) codexTokenDelta(threadID string, raw json.RawMessage, now int64) (TokenUsageDelta, bool) {
	var p struct {
		TokenUsage struct {
			Total *struct {
				InputTokens           int64 `json:"inputTokens"`
				CachedInputTokens     int64 `json:"cachedInputTokens"`
				CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
				OutputTokens          int64 `json:"outputTokens"`
			} `json:"total"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(raw, &p) != nil || p.TokenUsage.Total == nil {
		return TokenUsageDelta{}, false
	}
	tot := p.TokenUsage.Total
	cur := codexTokenTotals{
		Input:      max(tot.InputTokens, 0),
		Cached:     max(tot.CachedInputTokens, 0),
		CacheWrite: max(tot.CacheWriteInputTokens, 0),
		Output:     max(tot.OutputTokens, 0),
	}
	if m.lastTotals == nil {
		m.lastTotals = map[string]codexTokenTotals{}
	}
	prev := m.lastTotals[threadID]
	if cur.Input < prev.Input || cur.Cached < prev.Cached || cur.CacheWrite < prev.CacheWrite || cur.Output < prev.Output {
		prev = codexTokenTotals{}
	}
	m.lastTotals[threadID] = cur
	dInput := cur.Input - prev.Input
	dCached := cur.Cached - prev.Cached
	dCacheWrite := cur.CacheWrite - prev.CacheWrite
	dOutput := cur.Output - prev.Output
	rawInput := dInput - dCached
	if rawInput < 0 {
		rawInput = 0
	}
	return normalizeTokenUsageDelta(TokenUsageDelta{
		At:         time.UnixMilli(now),
		Model:      m.model,
		Input:      rawInput,
		Output:     dOutput,
		CacheRead:  dCached,
		CacheWrite: dCacheWrite,
	})
}

func codexUsage(raw json.RawMessage) *wslive.UsageContext {
	var p struct {
		TokenUsage struct {
			Last *struct {
				Total  int64 `json:"totalTokens"`
				Input  int64 `json:"inputTokens"`
				Cached int64 `json:"cachedInputTokens"`
			} `json:"last"`
			Window int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(raw, &p) != nil || p.TokenUsage.Last == nil {
		return nil
	}
	last := p.TokenUsage.Last
	context := &wslive.UsageContext{Tokens: &last.Total, Window: p.TokenUsage.Window}
	if context.Window > 0 {
		percent := float64(last.Total) * 100 / float64(context.Window)
		context.Percent = &percent
	}
	if last.Input > 0 {
		hit := float64(last.Cached) * 100 / float64(last.Input)
		context.CacheHit = &hit
	}
	return context
}

type codexLimit struct {
	Window  int     `json:"windowDurationMins"`
	Percent float64 `json:"usedPercent"`
	Reset   int64   `json:"resetsAt"`
}

func codexLimits(raw json.RawMessage) []wslive.UsageLimit {
	var p struct {
		RateLimits struct {
			Primary   *codexLimit `json:"primary"`
			Secondary *codexLimit `json:"secondary"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	var limits []wslive.UsageLimit
	for _, limit := range []*codexLimit{p.RateLimits.Primary, p.RateLimits.Secondary} {
		if limit == nil {
			continue
		}
		kind := ""
		switch limit.Window {
		case 300:
			kind = wslive.LimitFiveHour
		case 10080:
			kind = wslive.LimitSevenDay
		}
		if kind != "" {
			limits = append(limits, wslive.UsageLimit{Kind: kind, Percent: limit.Percent, ResetsAt: limit.Reset * 1000})
		}
	}
	return limits
}

// contextStatus remembers a context figure and publishes it with the
// retained limits; nil when the notification carried no figure.
func (m *codexMapper) contextStatus(context *wslive.UsageContext) []Event {
	if context == nil {
		return nil
	}
	m.context = context
	return m.status()
}

// limitsStatus remembers the limits of a rate-limit notification and
// publishes them with the retained context; nil when it named no known limit.
func (m *codexMapper) limitsStatus(limits []wslive.UsageLimit) []Event {
	if len(limits) == 0 {
		return nil
	}
	m.limits = limits
	return m.status()
}

func (m *codexMapper) status() []Event {
	ev := wslive.Event{Kind: wslive.KindStatus, Limits: slices.Clone(m.limits), Context: cloneUsageContext(m.context)}
	return []Event{{Live: &ev}}
}

// codexFileChangePreview formats edited file paths from a Codex fileChange
// item's changes payload into a bounded comma-separated preview so the live
// ring carries recoverable paths instead of an empty command field. Complete
// paths are packed within wslive.ArgsPreviewCap runes so downstream capping
// does not slice trailing filenames mid-path.
func codexFileChangePreview(changes json.RawMessage, fallbackPath, fallbackCmd string) string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	extractMove := func(raw json.RawMessage) string {
		if len(raw) == 0 {
			return ""
		}
		var kindObj struct {
			MovePath      string `json:"move_path"`
			MovePathCamel string `json:"movePath"`
		}
		if json.Unmarshal(raw, &kindObj) == nil {
			if p := strings.TrimSpace(kindObj.MovePath); p != "" {
				return p
			}
			if p := strings.TrimSpace(kindObj.MovePathCamel); p != "" {
				return p
			}
		}
		return ""
	}

	var entries []struct {
		Path     string          `json:"path"`
		FilePath string          `json:"file_path"`
		Kind     json.RawMessage `json:"kind"`
	}
	if len(changes) > 0 && json.Unmarshal(changes, &entries) == nil {
		for _, entry := range entries {
			if moved := extractMove(entry.Kind); moved != "" {
				add(moved)
				continue
			}
			if strings.TrimSpace(entry.Path) != "" {
				add(entry.Path)
			} else {
				add(entry.FilePath)
			}
		}
	} else if len(changes) > 0 {
		var byPath map[string]json.RawMessage
		if json.Unmarshal(changes, &byPath) == nil && len(byPath) > 0 {
			keys := make([]string, 0, len(byPath))
			for k := range byPath {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				if moved := extractMove(byPath[k]); moved != "" {
					add(moved)
					continue
				}
				add(k)
			}
		}
	}

	if len(paths) == 0 {
		if p := strings.TrimSpace(fallbackPath); p != "" {
			return p
		}
		return strings.TrimSpace(fallbackCmd)
	}

	var b strings.Builder
	runes := 0
	for i, p := range paths {
		pRunes := utf8.RuneCountInString(p)
		if i > 0 {
			if runes+2+pRunes > wslive.ArgsPreviewCap {
				break
			}
			b.WriteString(", ")
			runes += 2
		}
		b.WriteString(p)
		runes += pRunes
	}
	return b.String()
}
