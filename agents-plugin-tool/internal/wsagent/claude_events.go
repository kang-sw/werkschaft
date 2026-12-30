// Claude stream event mapping and turn boundaries.

package wsagent

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func (m *claudeMapper) mapLine(line []byte, replies lineReplies) []Event {
	return m.mapClaudeLine(line, replies, true, false)
}

func (m *claudeMapper) mapClaudeLine(line []byte, replies lineReplies, observeLimits, replayInit bool) []Event {
	evs := m.mapEvents(line, replies, observeLimits, replayInit)
	if m.lead() && m.generating != nil {
		var l claudeLine
		if json.Unmarshal(line, &l) == nil {
			clear := l.Type == "result" || m.generatingFinished(l) ||
				(l.Type == "system" && (l.Subtype == "init" || l.Subtype == "api_retry" || l.Subtype == "compact_boundary" || l.Status == "compacting" || l.CompactResult == "failed"))
			clear = clear || slices.ContainsFunc(evs, func(ev Event) bool {
				return ev.TurnEnd || ev.turnEnding || ev.Fatal != nil || (ev.Live != nil && (ev.Live.Kind == wslive.KindCompact || ev.Live.Kind == wslive.KindReset || ev.Live.Kind == wslive.KindReply))
			})
			if clear {
				evs = append(m.clearGenerating(), evs...)
			}
		}
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnStart }) {
		m.ended = false
	}
	return evs
}

func (m *claudeMapper) mapEvents(line []byte, replies lineReplies, observeLimits, replayInit bool) []Event {
	var l claudeLine
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	now := m.now().UnixMilli()
	switch l.Type {
	case "control_response":
		replies.answer(l.Response.RequestID, controlAnswer{ok: l.Response.Subtype == "success", err: l.Response.Error, body: l.Response.Response})
		if l.Response.RequestID == claudeRecoveryContextAsk {
			return m.recoveryContextUsage(l)
		}
		if strings.HasPrefix(l.Response.RequestID, claudeContextAsk) {
			return m.contextUsage(l)
		}
		if l.Response.RequestID == claudeCommandsAsk && m.lead() {
			// The harness has answered, so it has read its --mcp-config.
			if !replayInit && l.Response.Subtype == "success" {
				m.mcpConfig.Cleanup("initialize")
			}
			return m.initialized(l)
		}
	case "control_request":
		if m.lead() || m.spec.ApprovalStrategy == ApprovalStrategyNativeAuto || m.observedAutoWorker || m.spec.HeldNativeAuto {
			return m.approval(l, now, replies)
		}
	case "control_cancel_request":
		// The harness withdrew a prompt: it is settled with no answer.
		if (m.lead() || m.spec.ApprovalStrategy == ApprovalStrategyNativeAuto || m.observedAutoWorker || m.spec.HeldNativeAuto) && l.RequestID != "" {
			for toolUse, id := range m.approvals {
				if id == l.RequestID {
					delete(m.approvals, toolUse)
				}
			}
			return []Event{{ApprovalDone: l.RequestID}}
		}
	case "system":
		if l.CompactResult == "failed" {
			// A compaction that failed: it settles as a failed compaction
			// line carrying the harness's own error text.
			m.compacted = false
			return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: l.CompactError}}}
		}
		switch l.Subtype {
		case "thinking_tokens":
			return m.thinkingTokens(l.EstimatedTokens, now)
		case "ws_activity":
			if m.lead() {
				return []Event{{Live: &wslive.Event{Kind: wslive.KindAgent, LeadLiveAt: now}}}
			}
			return nil
		case "permission_denied":
			return m.permissionDenied(claudePermissionDenial{ToolName: l.ToolName, ToolUseID: l.ToolUseID, ToolInput: l.ToolInput, DecisionReasonType: l.DecisionReasonType, DecisionReason: l.DecisionReason, Message: rawString(l.Message)})
		case "api_retry":
			if !m.lead() {
				return nil
			}
			m.retrying = true
			r := wslive.Retry{Attempt: rawInt(l.Attempt), MaxRetries: rawInt(l.MaxRetries), Error: rawString(l.Error), Status: rawInt(l.ErrorStatus)}
			if r.MaxRetries < r.Attempt {
				r.MaxRetries = 0
			}
			return []Event{{Retry: &r}}
		case "init":
			if !replayInit {
				m.mcpConfig.Cleanup("system_init")
			}
			var init claudeInit
			if json.Unmarshal(line, &init) != nil {
				return []Event{{Fatal: errors.New("launch refused: unreadable claude init message")}}
			}
			if m.lead() {
				return m.leadInit(init, replies, replayInit)
			}
			if init.PermissionMode == "auto" {
				m.observedAutoWorker = true
			}
			checkedSpec := m.spec
			// Validate the original process's mode; the runner observes it
			// separately while denying pre-restart pending approvals. A held
			// native-auto holder (record binding, or an earlier replayed auto
			// init) keeps auto on its live inits too. replayObservedAuto is
			// read before this init can set it.
			if (replayInit && m.observedAutoWorker) || m.spec.HeldNativeAuto || m.replayObservedAuto {
				checkedSpec.ApprovalStrategy = ApprovalStrategyNativeAuto
			}
			checked := init
			if replayInit && m.spec.WSMCP != nil {
				// A re-adopted holder replays the init validated by the old
				// daemon, including ws tools retired since launch. The current
				// MCP route enforces availability; all authority checks stay strict.
				checked.Tools = slices.DeleteFunc(slices.Clone(init.Tools), func(tool string) bool {
					return strings.HasPrefix(tool, "mcp__ws__")
				})
			}
			if err := checkClaudeInit(checked, checkedSpec); err != nil {
				return []Event{{Fatal: err}}
			}
			if replayInit && init.PermissionMode == "auto" {
				m.replayObservedAuto = true
			}
			// A worker runs the same control channel as a lead: its window
			// is known from its first turn on, so the meter and the
			// compaction thresholds never see a zero window mid-turn.
			m.model = init.Model
			if !m.spec.Ephemeral {
				m.askContextUsage(replies)
			}
			out := []Event{m.harnessReport(init)}
			out = append(out, m.initMCPEvents(init, replayInit)...)
			if init.PermissionMode != "" {
				out = append(out, Event{PermissionMode: init.PermissionMode})
			}
			if init.SessionID != "" {
				out = append(out, Event{SessionID: init.SessionID})
			}
			return out
		case "session_state_changed":
			// running opens a turn whether or not a send began it (a
			// background task's result, a pushed message), and again after
			// a prompt (requires_action) inside one, which the runner takes
			// as the turn it already runs; idle ends the turn.
			if !m.sessionState() {
				return nil
			}
			switch l.State {
			case HarnessRunning:
				m.states = true
				return []Event{{HarnessState: l.State}, {TurnStart: true}}
			case HarnessWaiting:
				m.states = true
				return []Event{{HarnessState: l.State}}
			case HarnessIdle:
				m.states = true
				if m.ended {
					// The result before it ended the turn (states).
					m.ended = false
					return []Event{{HarnessState: l.State}}
				}
				out := append([]Event{{HarnessState: l.State}}, m.closeTurn(now)...)
				status := m.status()
				status.FinalUsage = true
				out = append(out, status, Event{TurnEnd: true, TurnError: m.turnErr, TurnErrorVal: m.turnErrVal, TurnReason: m.turnReason, CompactRequested: m.leverEnd})
				m.turnErr, m.turnReason, m.leverEnd = "", "", false
				m.turnErrVal = nil
				return out
			}
		case "status":
			var out []Event
			if l.PermissionMode != "" {
				out = append(out, Event{PermissionMode: l.PermissionMode})
			}
			// A compaction is a turn of its own when no send started it.
			if l.Status == "compacting" {
				out = append(out, Event{TurnStart: true, TurnStartCompact: true}, Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}})
			}
			return out
		case "background_tasks_changed":
			if m.sessionState() && l.Tasks != nil {
				return []Event{m.backgroundCounts(*l.Tasks)}
			}
		case "compact_boundary":
			m.compacted = true
			trigger := ""
			if l.CompactMetadata != nil && (l.CompactMetadata.Trigger == wslive.TriggerAuto || l.CompactMetadata.Trigger == wslive.TriggerManual) {
				trigger = l.CompactMetadata.Trigger
			}
			return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger}}}
		case "task_started":
			if m.lead() && l.TaskID != "" {
				m.rememberWakeTask(l, false)
			}
			if l.TaskType == claudeAgentTask && l.TaskID != "" {
				m.tasks[l.TaskID] = true
				ev := wslive.Event{Kind: wslive.KindAgent, AgentID: l.TaskID, Status: wslive.StatusRunning, Label: l.Description}
				if m.lead() && l.ToolUseID != "" {
					spawn, ok := m.spawns[l.ToolUseID]
					if !ok {
						typ, _ := json.Marshal(map[string]string{"subagent_type": l.SubagentType})
						spawn = claudeSpawnOf(typ)
					}
					delete(m.spawns, l.ToolUseID)
					m.subs[l.ToolUseID] = &claudeSub{task: l.TaskID}
					ev.Model, ev.Effort = spawn.model, spawn.effort
				}
				return []Event{{Live: &ev}}
			}
		case "task_updated", "task_notification":
			var out []Event
			if m.lead() && l.Subtype == "task_notification" {
				out = m.taskWake(l)
			}
			status := l.Status
			if l.Subtype == "task_updated" {
				status = l.Patch.Status
			}
			if end := claudeTaskEnd(status); end != "" && m.tasks[l.TaskID] {
				delete(m.tasks, l.TaskID)
				for toolUse, sub := range m.subs {
					if sub.task == l.TaskID {
						delete(m.subs, toolUse)
					}
				}
				out = append(out, Event{Live: &wslive.Event{Kind: wslive.KindAgent, AgentID: l.TaskID, Status: end}})
			}
			return out
		}
	case "stream_event":
		if l.ParentToolUseID != "" {
			return nil
		}
		if !m.lead() {
			return []Event{{ModelContent: true}}
		}
		return m.streamEvent(l.Event, now)
	case "assistant":
		if l.ParentToolUseID != "" {
			if m.alert(l) == nil {
				m.recordTurnAssistantUsage(l.Message)
			}
			return m.subagentReply(l, now)
		}
		if l.UUID != "" {
			if slices.Contains(m.uuids, l.UUID) {
				if m.compacted {
					return nil
				}
			} else {
				m.uuids = append(m.uuids, l.UUID)
				if len(m.uuids) > claudeSeenUUIDs {
					m.uuids = m.uuids[len(m.uuids)-claudeSeenUUIDs:]
				}
			}
		}
		alert := m.alert(l)
		if alert == nil {
			m.recordTurnAssistantUsage(l.Message)
		}
		out := m.assistant(l.Message, now, alert != nil)
		var msg claudeMessage
		if json.Unmarshal(l.Message, &msg) == nil {
			m.cacheToolInputs(msg)
			if alert == nil && claudeAssistantAuthentic(l, msg) {
				for i := range out {
					if out[i].Live != nil && out[i].Live.Kind == wslive.KindReply {
						out[i].GenuineActivity = true
					}
				}
			}
			if observed := m.observation(l, msg); observed != nil {
				status := m.status()
				status.Live.Observed = observed
				out = append(out, status)
			}
		}
		if alert != nil {
			out = append(out, Event{Alert: alert})
		}
		if m.lead() {
			if m.retrying {
				m.retrying = false
				out = append([]Event{{RetryEnd: true}}, out...)
			}
			// The harness works: a turn runs, whether or not a send began it.
			out = append([]Event{{TurnStart: true}}, out...)
		}
		return out
	case "user":
		settled := m.settled(l.Message)
		if l.ParentToolUseID != "" {
			return settled
		}
		results := m.toolResults(l.Message, now)
		for i := range results {
			if results[i].ToolBoundary || (results[i].Live != nil && results[i].Live.Kind == wslive.KindAgent && len(results[i].Live.Batches) > 0) {
				results[i].GenuineActivity = true
			}
		}
		return append(settled, results...)
	case "rate_limit_event":
		if l.RateLimit != nil {
			m.rateLimit(*l.RateLimit)
			if observeLimits {
				var limits []wslive.UsageLimit
				for _, kind := range []string{wslive.LimitFiveHour, wslive.LimitSevenDay} {
					if w := l.RateLimit.UnifiedWindows[kind]; w.Utilization != nil {
						limits = append(limits, wslive.UsageLimit{Kind: kind, Percent: *w.Utilization * 100, ResetsAt: w.ResetsAt * 1000})
					}
				}
				if len(limits) > 0 {
					m.limits, m.limitsAsOf = limits, now
				}
			}
			return []Event{m.status()}
		}
	case "result":
		if l.LocalCommand == "clear" {
			m.context = nil
			m.uuids = nil
			m.evidence = nil
			m.compacted = false
			clear(m.lastModelUsage)
			clear(m.turnMsgUsage)
			m.turnMsgOrder = nil
		}
		var out []Event
		for _, d := range l.PermissionDenials {
			out = append(out, m.permissionDenied(d)...)
		}
		out = append(out, m.closeTurn(now)...)
		if m.retrying {
			m.retrying = false
			out = append(out, Event{RetryEnd: true})
		}
		for _, mu := range l.ModelUsage {
			if mu.ContextWindow > m.window {
				m.window = mu.ContextWindow
			}
		}
		if l.TotalCostUSD != nil {
			m.cost = &wslive.UsageCost{USD: *l.TotalCostUSD, Estimate: true}
		}
		status := m.status()
		status.FinalUsage = true
		if tds := m.resultTokenUsages(l, time.UnixMilli(now)); len(tds) > 0 {
			status.TokenUsages = tds
		}
		out = append(out, status)
		// An interrupted turn's lever call does not hold: the person is
		// taking over, and the mod parks the request without compacting.
		var reason string
		if strings.HasPrefix(l.TerminalState, "aborted") {
			reason = wslive.TurnAborted
		}
		lever := m.lever && reason == ""
		m.lever = false
		clear(m.levers)
		if m.states && m.background == 0 {
			// The idle state that follows ends the turn.
			m.turnErr, m.turnReason, m.leverEnd = claudeResultError(l), reason, lever
			m.turnErrVal = claudeResultCause(l)
			return append(out, Event{turnEnding: true})
		}
		m.ended, m.turnErr, m.turnReason, m.leverEnd = true, "", "", false
		m.turnErrVal = nil
		return append(out, Event{TurnEnd: true, TurnError: claudeResultError(l), TurnErrorVal: claudeResultCause(l), TurnReason: reason, CompactRequested: lever})
	}
	return nil
}

// claudeResultError is the error a result line ends its turn with, or
// empty. An interrupted turn ends as error_during_execution with an
// aborted_* terminal reason (aborted_streaming, aborted_tools); that is the
// interrupt asked for, not a failure.
func claudeResultError(l claudeLine) string {
	if (!l.IsError && l.Subtype == "success") || strings.HasPrefix(l.TerminalState, "aborted") {
		return ""
	}
	if msg := strings.TrimSpace(l.Result); msg != "" {
		return msg
	}
	if msg := strings.Join(l.Errors, "; "); msg != "" {
		return msg
	}
	return "turn failed: " + l.Subtype
}

// closeTurn is what a result and any end of a turn settle: a prompt still
// open will never be answered, the open tool batch is done, and a
// compaction's re-emitted message has passed.
func (m *claudeMapper) closeTurn(now int64) []Event {
	m.toolInputs = nil
	m.deniedToolUses = nil
	m.deniedTuples = nil
	var out []Event
	m.compacted = false
	for toolUse, id := range m.approvals {
		delete(m.approvals, toolUse)
		out = append(out, Event{ApprovalDone: id})
	}
	if b := m.batches.finish(now, true); b != nil {
		out = append(out, *b)
	}
	return out
}

// leadInit maps a lead's init message, which every user turn brings: the
// session id, the turn's start, the permission mode the harness reports
// (it may differ from the one asked for), its MCP servers' status, and its
// slash commands (names only; the state keeps the list unchanged when a
// later init repeats it). It
// also asks for the compaction window when none is known for the init's
// model (askContextUsage).
func (m *claudeMapper) leadInit(init claudeInit, replies lineReplies, replayInit bool) []Event {
	m.model = init.Model
	m.askContextUsage(replies)
	// The report goes first: the command list below is offered by it.
	out := []Event{m.harnessReport(init)}
	if init.SessionID != "" {
		out = append(out, Event{SessionID: init.SessionID})
	}
	out = append(out, Event{TurnStart: true})
	if init.PermissionMode != "" {
		out = append(out, Event{PermissionMode: init.PermissionMode})
	}
	out = append(out, m.initMCPEvents(init, replayInit)...)
	if init.SlashCommands != nil {
		list := make([]wslive.SlashCommand, 0, len(*init.SlashCommands))
		for _, name := range *init.SlashCommands {
			list = append(list, wslive.SlashCommand{Name: name, Description: m.described[name]})
		}
		out = append(out, Event{Live: &wslive.Event{Kind: wslive.KindCommands, Commands: list}})
	}
	return out
}

// initMCPEvents maps an init's MCP server report together with what its
// tool list says about the attached ws-mcp's tools (initWSTools). A live
// init whose ws server reports connected while its expected tools are
// absent keeps that connected status back: it would clear the broken
// server before the forced check could see the evicted table.
func (m *claudeMapper) initMCPEvents(init claudeInit, replayInit bool) []Event {
	for _, tool := range init.Tools {
		if claudeMCPServer(tool) == ReservedMCPServer {
			if m.initWSToolsSeen == nil {
				m.initWSToolsSeen = map[string]bool{}
			}
			m.initWSToolsSeen[tool] = true
		}
	}
	state := m.initWSTools(init, replayInit)
	out := claudeMCPEvents(init)
	if state == initWSToolsMissing && len(out) > 0 {
		servers := slices.DeleteFunc(out[0].MCPServers, func(s MCPServer) bool { return s.Name == ReservedMCPServer })
		out = nil
		if len(servers) > 0 {
			out = []Event{{MCPServers: servers}}
		}
	}
	switch state {
	case initWSToolsMissing:
		out = append(out, Event{MCPCheck: true, MCPRefresh: ReservedMCPServer, MCPToolsMissing: ReservedMCPServer})
	case initWSToolsPresent:
		// Clear missing before the connected report can restore server health.
		out = append([]Event{{MCPInitToolsPresent: ReservedMCPServer}}, out...)
	}
	return out
}

// initWSToolsState is what a live init's tool list says about ws tools.
type initWSToolsState int

const (
	// initWSToolsUnknown: no expectation, a replayed init, an omitted
	// tool list, or ws not reported connected; also legacy-only lead
	// tools, which count as present but signal nothing.
	initWSToolsUnknown initWSToolsState = iota
	// initWSToolsPresent: the init lists mcp__ws__* tools.
	initWSToolsPresent
	// initWSToolsMissing: ws reports connected without its expected tools.
	initWSToolsMissing
)

// initWSTools reads a live init's tool list against the ws tools this
// process expects. A replayed init (replayInit) was checked by the daemon
// that launched the process and its list may predate retired tools; an
// omitted list (nil) proves nothing. A lead an older daemon started runs
// the hosted bundle's servers instead, whose tools count as present but
// name no ws server the status report knows. Missing tools count only when
// the same init reports ws connected: a failed or still-connecting server
// is left to the server status rules (mcpReported).
func (m *claudeMapper) initWSTools(init claudeInit, replayInit bool) initWSToolsState {
	if replayInit || init.Tools == nil {
		return initWSToolsUnknown
	}
	var prefixes []string
	if m.lead() {
		if m.spec.MCPSession == nil && m.spec.WSMCP == nil {
			return initWSToolsUnknown
		}
		for _, pkg := range hostedPluginPackages {
			prefixes = append(prefixes, claudeMCPToolName(claudePluginServer(pkg, pkg), ""))
		}
	} else if m.spec.WSMCP == nil || len(m.spec.Profile.WSTools) == 0 || m.spec.workerDirectTools != nil && len(m.spec.workerDirectTools) == 0 {
		return initWSToolsUnknown
	}
	wsPrefix := claudeMCPToolName(ReservedMCPServer, "")
	legacy := false
	for _, tool := range init.Tools {
		if strings.HasPrefix(tool, wsPrefix) {
			return initWSToolsPresent
		}
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(tool, p) }) {
			legacy = true
		}
	}
	if legacy {
		return initWSToolsUnknown
	}
	for _, s := range init.MCPServers {
		if s.Name == ReservedMCPServer && s.Status == MCPConnected {
			return initWSToolsMissing
		}
	}
	return initWSToolsUnknown
}

func claudeMCPEvents(init claudeInit) []Event {
	if len(init.MCPServers) > 0 {
		servers := make([]MCPServer, 0, len(init.MCPServers))
		for _, s := range init.MCPServers {
			servers = append(servers, MCPServer{Name: s.Name, Status: s.Status})
		}
		return []Event{{MCPServers: servers}}
	}
	return nil
}
