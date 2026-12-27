// Claude assistant results, tool results, and status events.

package wsagent

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// claudeSeenUUIDs is how many recent assistant line uuids the mapper keeps
// to recognise a compaction's re-emitted message.
const claudeSeenUUIDs = 64

// claudeAgentTask is the task type of a subagent the Agent tool started.
// Claude 2.1.319 runs it in the background: the Agent call's tool_result
// comes at once, and system task lines carry the subagent's start and end.
const claudeAgentTask = "local_agent"

// claudeTaskEnd maps a task status to the subagent's final status: done for
// completed, failed for any other terminal one, "" while it runs.
func claudeTaskEnd(status string) string {
	switch status {
	case "", "pending", "running":
		return ""
	case "completed":
		return wslive.StatusDone
	}
	return wslive.StatusFailed
}

// assistant maps the lead's assistant message: its text (left out when
// alerted, since the alert's line carries it) and its tool calls. A
// message whose usage changes the context figure reports it (a status) at
// once, a lead's and a worker's alike, so the meter and the compaction
// thresholds follow each model call rather than the turn's end; a message
// is often split over several lines carrying the same usage, and those
// report it once.
func (m *claudeMapper) assistant(raw json.RawMessage, now int64, alerted bool) []Event {
	var msg claudeMessage
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	var out []Event
	if msg.Usage != nil && !alerted {
		// An alert's message is the harness's own, with no real usage.
		tokens := msg.Usage.InputTokens + msg.Usage.CacheReadInputTokens + msg.Usage.CacheCreationInputTokens + msg.Usage.OutputTokens
		changed := m.context == nil || m.context.Tokens == nil || *m.context.Tokens != tokens
		m.context = &wslive.UsageContext{Tokens: &tokens}
		if changed {
			out = append(out, m.status())
		}
	}
	var blocks []claudeBlock
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return out
	}
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			out = append(out, Event{ModelContent: true})
		case "text":
			if strings.TrimSpace(b.Text) != "" && !alerted {
				out = append(out, Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: b.Text, Final: true}})
			}
		case "tool_use":
			out = append(out, m.batches.addCall(msg.ID, b.ID, b.Name, argsPreview(b.Input), len(compactJSON(b.Input)), now)...)
			if m.lead() {
				if b.Name == "Agent" || b.Name == "Task" {
					m.spawns[b.ID] = claudeSpawnOf(b.Input)
				}
				if strings.HasSuffix(b.Name, claudeCompactionLever) {
					m.levers[b.ID] = true
				}
			}
			if strings.HasSuffix(b.Name, claudeReconnectLever) {
				// The process asks for an MCP reconnect: a server it needs is
				// gone, whatever the harness last reported.
				out = append(out, Event{MCPCheck: true, MCPRefresh: claudeMCPServer(b.Name)})
			}
		}
	}
	if u := msg.Usage; u != nil && !alerted {
		out = append(out, m.batches.setUsage(msg.ID, &wslive.TokenUsage{
			Input: u.InputTokens, Output: u.OutputTokens,
			CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens,
		})...)
	}
	return out
}

func (m *claudeMapper) toolResults(raw json.RawMessage, now int64) []Event {
	var msg claudeMessage
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	var blocks []claudeBlock
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return nil
	}
	var out []Event
	for _, b := range blocks {
		if b.Type == "tool_result" {
			name := m.batches.callName(b.ToolUseID)
			resText := claudeResultText(b.Content)
			out = append(out, m.batches.endCall(b.ToolUseID, b.IsError, len(resText), now)...)
			if b.IsError && strings.HasPrefix(name, "mcp__") {
				// A failed MCP tool call may be a server that went away.
				server, refresh := claudeMCPServer(name), ""
				if server == ReservedMCPServer && !m.offeredWSTool(name) {
					// The model named a tool this process never had.
					server = ""
				} else if isClaudeMissingToolError(resText, name) {
					refresh = server
				}
				out = append(out, Event{MCPCheck: true, MCPRefresh: refresh, MCPFailedServer: server})
			}
			if !b.IsError && strings.HasPrefix(name, "mcp__") && !strings.HasSuffix(name, claudeReconnectLever) {
				out = append(out, Event{MCPToolsAvailable: claudeMCPServer(name)})
			}
			if m.levers[b.ToolUseID] {
				delete(m.levers, b.ToolUseID)
				m.lever = m.lever || !b.IsError
			}
			if tool := m.resultTool(name); !b.IsError && tool != "" {
				out = append(out, resultEvents(tool, resText)...)
			}
		}
	}
	return out
}

// isClaudeMissingToolError reports the harness's own missing-tool answer for
// the call of name. A tool's own error that quotes the phrase is not one.
// The harness wraps its answer in an error tag and may add a hint after the
// name.
func isClaudeMissingToolError(resText, name string) bool {
	text := strings.TrimSpace(resText)
	if inner, ok := strings.CutPrefix(text, "<tool_use_error>"); ok {
		text = strings.TrimSpace(strings.TrimSuffix(inner, "</tool_use_error>"))
	}
	if inner, ok := strings.CutPrefix(text, "Error:"); ok {
		text = strings.TrimSpace(inner)
	}
	const phrase = "no such tool available"
	if len(text) < len(phrase) || !strings.EqualFold(text[:len(phrase)], phrase) {
		return false
	}
	rest := text[len(phrase):]
	if rest == "" {
		return true
	}
	rest, ok := strings.CutPrefix(rest, ":")
	if !ok || name == "" {
		return false
	}
	rest = strings.TrimSpace(rest)
	return rest == name || strings.HasPrefix(rest, name+". ")
}

// offeredWSTool reports whether this process was given ws tool name, as far
// as its inits and its launch tell. With no evidence either way it was.
func (m *claudeMapper) offeredWSTool(name string) bool {
	if claudeMCPServer(name) != ReservedMCPServer {
		return false
	}
	if m.initWSToolsSeen[name] {
		return true
	}
	if m.lead() {
		return len(m.initWSToolsSeen) == 0 && (m.spec.MCPSession != nil || m.spec.WSMCP != nil)
	}
	known := false
	for _, rule := range claudeAllowedRules(m.spec) {
		if claudeMCPServer(rule) == ReservedMCPServer {
			if rule == name {
				return true
			}
			known = true
		}
	}
	if known {
		return false
	}
	// A rejoined process has no launch rules, only its profile's list.
	return len(m.spec.Profile.WSTools) == 0 || slices.ContainsFunc(m.spec.Profile.WSTools, func(tool string) bool {
		return claudeMCPToolName(ReservedMCPServer, tool) == name
	})
}

// resultTool is resultTool under the name the attached ws-mcp's server has
// in this process: ReservedMCPServer, for a worker and a lead alike. A lead
// an older daemon started, and this one rejoined, runs a hosted bundle
// instead, whose server is plugin:<package>:<package> for either package,
// so a lead accepts those names too.
func (m *claudeMapper) resultTool(name string) string {
	if tool := resultTool(name, claudeMCPToolName); tool != "" || !m.lead() {
		return tool
	}
	for _, pkg := range hostedPluginPackages {
		server := claudePluginServer(pkg, pkg)
		if tool := resultTool(name, func(_, tool string) string { return claudeMCPToolName(server, tool) }); tool != "" {
			return tool
		}
	}
	return ""
}

// claudePluginServer is Claude Code's name for a plugin's MCP server.
func claudePluginServer(plugin, key string) string { return "plugin:" + plugin + ":" + key }

func (m *claudeMapper) status() Event {
	ev := wslive.Event{Kind: wslive.KindStatus, Cost: m.cost, Limits: slices.Clone(m.limits), LimitsAsOf: m.limitsAsOf}
	if m.context != nil {
		c := *m.context
		c.Window = m.window
		if m.compactWindow > 0 && m.compactModel == m.model {
			c.Window = m.compactWindow
		}
		ev.Context = &c
	}
	return Event{Live: &ev}
}

func (m *claudeMapper) recordTurnAssistantUsage(raw json.RawMessage) {
	var msg claudeMessage
	if json.Unmarshal(raw, &msg) != nil || msg.Usage == nil {
		return
	}
	model := strings.TrimSpace(msg.Model)
	if model == "" {
		model = strings.TrimSpace(m.model)
	} else if m.model == "" {
		m.model = model
	}
	td, ok := normalizeTokenUsageDelta(TokenUsageDelta{
		Model:      model,
		Input:      msg.Usage.InputTokens,
		Output:     msg.Usage.OutputTokens,
		CacheRead:  msg.Usage.CacheReadInputTokens,
		CacheWrite: msg.Usage.CacheCreationInputTokens,
	})
	if !ok {
		return
	}
	key := strings.TrimSpace(msg.ID)
	if key == "" {
		m.anonUsageSeq++
		key = "_anon_" + strconv.Itoa(m.anonUsageSeq)
	}
	if m.turnMsgUsage == nil {
		m.turnMsgUsage = map[string]TokenUsageDelta{}
	}
	if _, seen := m.turnMsgUsage[key]; !seen {
		m.turnMsgOrder = append(m.turnMsgOrder, key)
	}
	m.turnMsgUsage[key] = td
}

func (m *claudeMapper) resultTokenUsages(l claudeLine, at time.Time) []TokenUsageDelta {
	defer func() {
		clear(m.turnMsgUsage)
		m.turnMsgOrder = nil
	}()
	if len(l.ModelUsageSinceLastResult) > 0 {
		if len(l.ModelUsage) > 0 {
			if m.lastModelUsage == nil {
				m.lastModelUsage = map[string]claudeModelUsageEntry{}
			}
			for k, v := range l.ModelUsage {
				m.lastModelUsage[k] = v
			}
		}
		models := make([]string, 0, len(l.ModelUsageSinceLastResult))
		for k := range l.ModelUsageSinceLastResult {
			models = append(models, k)
		}
		slices.Sort(models)
		var out []TokenUsageDelta
		for _, k := range models {
			mu := l.ModelUsageSinceLastResult[k]
			model := strings.TrimSpace(mu.CanonicalModel)
			if model == "" {
				model = strings.TrimSpace(k)
			}
			if td, ok := normalizeTokenUsageDelta(TokenUsageDelta{
				At:         at,
				Model:      model,
				Input:      mu.InputTokens,
				Output:     mu.OutputTokens,
				CacheRead:  mu.CacheReadInputTokens,
				CacheWrite: mu.CacheCreationInputTokens,
			}); ok {
				out = append(out, td)
			}
		}
		return out
	}
	if len(l.ModelUsage) > 0 {
		if m.lastModelUsage == nil {
			m.lastModelUsage = map[string]claudeModelUsageEntry{}
		}
		models := make([]string, 0, len(l.ModelUsage))
		for k := range l.ModelUsage {
			models = append(models, k)
		}
		slices.Sort(models)
		var out []TokenUsageDelta
		hasTokenCounters := false
		for _, k := range models {
			cur := l.ModelUsage[k]
			if cur.InputTokens > 0 || cur.OutputTokens > 0 || cur.CacheReadInputTokens > 0 || cur.CacheCreationInputTokens > 0 {
				hasTokenCounters = true
			}
			prev := m.lastModelUsage[k]
			if cur.InputTokens < prev.InputTokens || cur.OutputTokens < prev.OutputTokens || cur.CacheReadInputTokens < prev.CacheReadInputTokens || cur.CacheCreationInputTokens < prev.CacheCreationInputTokens {
				prev = claudeModelUsageEntry{}
			}
			m.lastModelUsage[k] = cur
			model := strings.TrimSpace(cur.CanonicalModel)
			if model == "" {
				model = strings.TrimSpace(k)
			}
			if td, ok := normalizeTokenUsageDelta(TokenUsageDelta{
				At:         at,
				Model:      model,
				Input:      cur.InputTokens - prev.InputTokens,
				Output:     cur.OutputTokens - prev.OutputTokens,
				CacheRead:  cur.CacheReadInputTokens - prev.CacheReadInputTokens,
				CacheWrite: cur.CacheCreationInputTokens - prev.CacheCreationInputTokens,
			}); ok {
				out = append(out, td)
			}
		}
		if hasTokenCounters {
			return out
		}
	}
	if len(m.turnMsgOrder) == 0 {
		return nil
	}
	byModel := map[string]TokenUsageDelta{}
	var modelOrder []string
	for _, id := range m.turnMsgOrder {
		d, ok := m.turnMsgUsage[id]
		if !ok {
			continue
		}
		agg, seen := byModel[d.Model]
		if !seen {
			modelOrder = append(modelOrder, d.Model)
			agg = TokenUsageDelta{At: at, Model: d.Model}
		}
		agg.Input += d.Input
		agg.Output += d.Output
		agg.CacheRead += d.CacheRead
		agg.CacheWrite += d.CacheWrite
		byModel[d.Model] = agg
	}
	var out []TokenUsageDelta
	for _, model := range modelOrder {
		if td, ok := normalizeTokenUsageDelta(byModel[model]); ok {
			out = append(out, td)
		}
	}
	return out
}

// claudeMCPServer retains the server identity from Claude's qualified tool name.
func claudeMCPServer(name string) string {
	if !strings.HasPrefix(name, "mcp__") {
		return ""
	}
	server, _, ok := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
	if !ok {
		return ""
	}
	return server
}
