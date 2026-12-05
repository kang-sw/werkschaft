// In-memory projection of subagent identity attributes onto conversation rows
// (T0 additive HTML attributes, zero extra snapshot/disk reads).

package wsdashboard

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// agentActivityMeta holds the projected data-agent-* HTML attribute values for
// one eligible conversation row (spawn/mail tool call, subagent wake, or mail).
type agentActivityMeta struct {
	ID      string
	Harness string
	Role    string
	Action  string // "spawn" | "send" | "recv" | "fail"
}

func (m agentActivityMeta) fingerprint() string {
	if m.Action == "" && m.ID == "" && m.Harness == "" && m.Role == "" {
		return ""
	}
	return m.Action + "|" + m.ID + "|" + m.Harness + "|" + m.Role
}

type agentIdentity struct {
	ID      string
	ReplyID string
	Harness string
	Role    string
}

type agentIdentityIndex struct {
	agents    []agentIdentity
	byID      map[string]agentIdentity
	byReplyID map[string]agentIdentity
	byLabel   map[string]agentIdentity
	byAddress map[string]string
	lookup    sessionLookup
}

func newAgentIdentityIndex(agents []wslive.Agent, contacts []Contact, lookup sessionLookup) *agentIdentityIndex {
	idx := &agentIdentityIndex{
		byID:      make(map[string]agentIdentity, len(agents)),
		byReplyID: make(map[string]agentIdentity, len(agents)),
		byLabel:   make(map[string]agentIdentity, len(agents)),
		byAddress: make(map[string]string, len(contacts)),
		lookup:    lookup,
	}
	for _, c := range contacts {
		if c.Address != "" && c.ReplyID != "" {
			idx.byAddress[c.Address] = c.ReplyID
		}
	}
	for _, a := range agents {
		id := strings.TrimSpace(a.ID)
		rid := strings.TrimSpace(a.ReplyID)
		harness := strings.TrimSpace(a.Harness)
		role := strings.TrimSpace(a.Label)
		if rid != "" && (harness == "" || role == "") {
			if s, ok := lookup.get(rid); ok {
				if harness == "" {
					harness = strings.TrimSpace(s.Harness)
				}
				if role == "" {
					role = strings.TrimSpace(s.Label)
				}
			}
		}
		info := agentIdentity{ID: id, ReplyID: rid, Harness: harness, Role: role}
		idx.agents = append(idx.agents, info)
		if id != "" {
			idx.byID[id] = info
		}
		if rid != "" {
			idx.byReplyID[rid] = info
		}
		if role != "" {
			key := strings.ToLower(role)
			if _, exists := idx.byLabel[key]; !exists {
				idx.byLabel[key] = info
			}
		}
	}
	return idx
}

func stripReplyIDPrefix(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "agent:") {
		s = "id:" + strings.TrimPrefix(s, "agent:")
	}
	if hasReplyIDPrefix(s) {
		return s[len(wsmailbox.ReplyIDPrefix):]
	}
	return s
}

func (idx *agentIdentityIndex) resolveReplyOrAddress(raw string) (agentIdentity, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "agent:") {
		raw = "id:" + strings.TrimPrefix(raw, "agent:")
	}
	if raw == "" {
		return agentIdentity{}, false
	}
	if info, ok := idx.byID[raw]; ok {
		return info, true
	}
	rid := idx.byAddress[raw]
	if rid == "" && hasReplyIDPrefix(raw) {
		rid = raw[len(wsmailbox.ReplyIDPrefix):]
	}
	if rid != "" {
		if info, ok := idx.byReplyID[rid]; ok {
			return info, true
		}
		if s, ok := idx.lookup.get(rid); ok {
			role := strings.TrimSpace(s.Label)
			if role == "" && !hasReplyIDPrefix(raw) {
				role = raw
			}
			return agentIdentity{
				ID:      rid,
				ReplyID: rid,
				Harness: strings.TrimSpace(s.Harness),
				Role:    role,
			}, true
		}
		role := raw
		if hasReplyIDPrefix(raw) {
			role = rid
		}
		return agentIdentity{ID: rid, ReplyID: rid, Role: role}, true
	}
	if info, ok := idx.byReplyID[raw]; ok {
		return info, true
	}
	if s, ok := idx.lookup.get(raw); ok {
		return agentIdentity{
			ID:      raw,
			ReplyID: raw,
			Harness: strings.TrimSpace(s.Harness),
			Role:    strings.TrimSpace(s.Label),
		}, true
	}
	if info, ok := idx.byLabel[strings.ToLower(raw)]; ok {
		return info, true
	}
	return agentIdentity{}, false
}

// canonicalAgentToolAction maps spawn and mailbox-send tool names to their
// left-edge action token ("spawn" or "send"); non-matching tools return "".
func canonicalAgentToolAction(name string) string {
	short := strings.ToLower(strings.TrimSpace(toolName(name)))
	short = strings.TrimPrefix(short, "mcp_ws_")
	short = strings.TrimPrefix(short, "ws/")
	short = strings.TrimPrefix(short, "ws.")
	switch short {
	case "agent.spawn", "agent_spawn",
		"agent.spawn_playbook", "agent_spawn_playbook",
		"agent.spawn_batch", "agent_spawn_batch":
		return "spawn"
	case "mailbox.send", "mailbox_send":
		return "send"
	default:
		return ""
	}
}

var (
	edgeReplyIDRe   = regexp.MustCompile(`\b(?:id|agent):([A-Za-z0-9._-]+)`)
	edgeAddrScopeRe = regexp.MustCompile(`\b([A-Za-z0-9._-]+@(?:machine|worktree|clone))\b`)
)

func (idx *agentIdentityIndex) resolveToolCall(name, callID, argsPreview string, failed bool) (agentActivityMeta, bool) {
	action := canonicalAgentToolAction(name)
	if action == "" {
		return agentActivityMeta{}, false
	}
	if failed {
		action = "fail"
	}
	meta := agentActivityMeta{Action: action}

	// 1. Direct call ID match against live snapshot agents.
	if callID != "" {
		if info, ok := idx.byID[callID]; ok {
			meta.ID = info.ID
			meta.Harness = info.Harness
			meta.Role = info.Role
			return meta, true
		}
	}

	preview := strings.TrimSpace(argsPreview)
	if preview != "" {
		// 2. Explicit id:<reply-id> in args preview.
		if m := edgeReplyIDRe.FindStringSubmatch(preview); len(m) == 2 {
			if info, ok := idx.resolveReplyOrAddress(wsmailbox.ReplyIDPrefix + m[1]); ok {
				meta.ID = firstNonEmpty(info.ID, info.ReplyID)
				meta.Harness = info.Harness
				meta.Role = info.Role
				return meta, true
			}
		}
		// 3. Explicit slug@scope address in args preview.
		if m := edgeAddrScopeRe.FindStringSubmatch(preview); len(m) == 2 {
			if info, ok := idx.resolveReplyOrAddress(m[1]); ok {
				meta.ID = firstNonEmpty(info.ID, info.ReplyID)
				meta.Harness = info.Harness
				meta.Role = info.Role
				return meta, true
			}
			meta.ID = m[1]
			meta.Role = m[1]
			return meta, true
		}
		// 4. Exact trimmed argsPreview match against known contact or agent.
		if info, ok := idx.resolveReplyOrAddress(preview); ok {
			meta.ID = firstNonEmpty(info.ID, info.ReplyID)
			meta.Harness = info.Harness
			meta.Role = info.Role
			return meta, true
		}
		// 5. Substring/token match against known snapshot agent IDs, reply IDs,
		// or labels (longest label/id match wins to avoid short accidental hits).
		lowerPrev := strings.ToLower(preview)
		bestLen := 0
		var best agentIdentity
		for _, info := range idx.agents {
			for _, candidate := range []string{info.ID, info.ReplyID, info.Role} {
				cand := strings.TrimSpace(candidate)
				if len(cand) < 2 {
					continue
				}
				if len(cand) > bestLen && strings.Contains(lowerPrev, strings.ToLower(cand)) {
					bestLen = len(cand)
					best = info
				}
			}
		}
		if bestLen > 0 {
			meta.ID = firstNonEmpty(best.ID, best.ReplyID)
			meta.Harness = best.Harness
			meta.Role = best.Role
			return meta, true
		}
		// 6. Unresolved hint: keep a compact role label for pending spawn or
		// ended/reaped mail send fallback without inventing a live agent ID.
		if action == "spawn" || action == "fail" {
			meta.Role = preview
		} else if action == "send" {
			tok := firstToken(preview)
			if tok != "" {
				meta.ID = stripReplyIDPrefix(tok)
				meta.Role = tok
			}
		}
	}
	return meta, true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], `"'(),:;`)
}

func auditCallAgentKey(batchIdx, callIdx int, callID string) string {
	if callID != "" {
		return "id:" + callID
	}
	return "pos:" + strconv.Itoa(batchIdx) + ":" + strconv.Itoa(callIdx)
}

func (idx *agentIdentityIndex) projectToolSummary(s *wslive.ToolSummary) map[string]agentActivityMeta {
	if s == nil {
		return nil
	}
	var out map[string]agentActivityMeta
	for bi, b := range s.Batches {
		allFailed := b.Failed > 0 && b.Failed >= b.Calls
		for ci, c := range b.CallArgs {
			meta, ok := idx.resolveToolCall(c.Name, c.ID, c.ArgsPreview, c.Failed || allFailed)
			if !ok {
				continue
			}
			if out == nil {
				out = make(map[string]agentActivityMeta)
			}
			out[auditCallAgentKey(bi, ci, c.ID)] = meta
		}
	}
	return out
}

func (idx *agentIdentityIndex) projectEntry(e *ConvEntry) {
	if e == nil {
		return
	}
	switch e.Kind {
	case wslive.RingWhiteboardEffects:
		// Explicit exclusion: lead-only whiteboard updates never carry subagent badges.
		return
	case wslive.RingWake:
		if e.ExecNotice != nil || e.MailWake() || e.Cause == "background_exit" {
			return
		}
		if !e.ChildReport() && e.Cause != "subagent_done" && e.Cause != "subagent_failed" && e.Source == "" {
			return
		}
		action := "recv"
		if e.Cause == "subagent_failed" {
			action = "fail"
		}
		e.AgentAction = action
		if info, ok := idx.resolveReplyOrAddress(e.Source); ok {
			e.AgentID = firstNonEmpty(info.ID, info.ReplyID)
			e.AgentHarness = info.Harness
			e.AgentRole = firstNonEmpty(info.Role, e.Source)
		} else if src := strings.TrimSpace(e.Source); src != "" {
			e.AgentID = stripReplyIDPrefix(src)
			e.AgentRole = src
		}
	case wslive.RingMail:
		if e.SystemMail() || strings.TrimSpace(e.Peer) == "" {
			return
		}
		action := "recv"
		if e.Direction == wslive.MailSent {
			action = "send"
		}
		e.AgentAction = action
		lookupKey := e.Peer
		if e.PeerReplyID != "" {
			lookupKey = wsmailbox.ReplyIDPrefix + e.PeerReplyID
		}
		if info, ok := idx.resolveReplyOrAddress(lookupKey); ok {
			e.AgentID = firstNonEmpty(info.ID, info.ReplyID, e.PeerReplyID)
			e.AgentHarness = info.Harness
			e.AgentRole = firstNonEmpty(info.Role, e.PeerLabel, e.Peer)
		} else {
			e.AgentID = firstNonEmpty(e.PeerReplyID, stripReplyIDPrefix(e.Peer))
			e.AgentRole = firstNonEmpty(e.PeerLabel, e.Peer)
		}
	case wslive.RingTools:
		if e.Tools != nil {
			e.ToolAgents = idx.projectToolSummary(e.Tools)
		}
	}
}

func (idx *agentIdentityIndex) projectTurnSummary(v *TurnSummaryView) {
	if v == nil {
		return
	}
	for i := range v.Gaps {
		if v.Gaps[i].Tools != nil {
			v.Gaps[i].ToolAgents = idx.projectToolSummary(v.Gaps[i].Tools)
		}
		if v.Gaps[i].Mail != nil {
			idx.projectEntry(v.Gaps[i].Mail)
		}
	}
}

// projectConversationAgents projects optional data-agent-* attributes onto
// eligible entries and turn-summary gaps using only in-memory snapshot agents,
// contacts, and session index metadata (zero disk/snapshot reads).
func projectConversationAgents(cv *ConversationView, agents []wslive.Agent, contacts []Contact, lookup sessionLookup) {
	if cv == nil {
		return
	}
	idx := newAgentIdentityIndex(agents, contacts, lookup)
	for i := range cv.Entries {
		idx.projectEntry(&cv.Entries[i])
		if cv.Entries[i].TurnSummary != nil {
			idx.projectTurnSummary(cv.Entries[i].TurnSummary)
		}
		if cv.Entries[i].TurnPlain != nil {
			idx.projectTurnSummary(cv.Entries[i].TurnPlain)
		}
	}
	if cv.LiveTurnSummary != nil {
		idx.projectTurnSummary(cv.LiveTurnSummary)
	}
}

func toolAgentsFingerprint(m map[string]agentActivityMeta) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteByte(';')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(m[k].fingerprint())
	}
	return b.String()
}
