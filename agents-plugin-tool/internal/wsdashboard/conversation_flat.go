package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
	"regexp"
	"sort"
	"strings"
)

var doInnerID = regexp.MustCompile("^(do-[0-9]+)-[0-9]+$")
var sumiMCP = regexp.MustCompile("^mcp__.+?__")
var sumiSeparators = strings.NewReplacer(".", "_", "/", "_")
var sumiWS = regexp.MustCompile("^ws(flow)?[./]")
var sumiSpawn = regexp.MustCompile("^(agent|task|subagent|spawn_agent|wait_agent|close_agent|resume_agent|(?:sub)?agent_(?:spawn.*|interrupt|resume|stop|close|wait|finish|complete))$")

func doSeq(id string) string {
	m := doInnerID.FindStringSubmatch(id)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

// doAnchors supplies local identities for standalone/live summary rendering.
// Persisted entries use projectDoFragments over the complete retained ring.
func doAnchors(s *wslive.ToolSummary, key string, previous map[string]string) map[string]string {
	if s == nil {
		return nil
	}
	var anchors map[string]string
	for _, b := range s.Batches {
		for _, c := range b.CallArgs {
			seq := doSeq(c.ID)
			if seq == "" {
				continue
			}
			if anchors == nil {
				anchors = map[string]string{}
			}
			id := previous[seq]
			if id == "" {
				id = key + ":" + seq
			}
			anchors[seq] = id
		}
	}
	return anchors
}
func sortedDoSeqs(a map[string]string) []string {
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func callSumi(name string) string {
	trimmed := strings.TrimSpace(name)
	var tool string
	if suffix, ok := agyMCPToolSuffix(trimmed); ok {
		tool = strings.ToLower(suffix)
	} else {
		tool = sumiMCP.ReplaceAllString(strings.ToLower(trimmed), "")
		tool = sumiWS.ReplaceAllString(tool, "")
	}
	tool = sumiSeparators.Replace(tool)
	switch {
	case tool == "whiteboard_update" || strings.HasPrefix(tool, "wb:"):
		return "wb"
	case tool == "mailbox_recv" || tool == "mailbox_receive" || tool == "mailbox_read" || tool == "mail_recv" || tool == "mail_receive" || tool == "mail_read":
		return "recv"
	case tool == "mailbox_send" || tool == "mail_send":
		return "send"
	case sumiSpawn.MatchString(tool):
		return "spawn"
	case tool == "do":
		return "wsdo"
	default:
		return "tool"
	}
}
func (e ConvEntry) TurnTokenText() string {
	if e.TurnTok <= 0 {
		return ""
	}
	prefix := "+"
	if e.TurnTokEst {
		prefix = "~+"
	}
	return prefix + compactTokens(e.TurnTok) + " tok"
}
func (e ConvEntry) TurnTokenTitle() string {
	if e.TurnTokEst {
		return wsi18n.T(e.Lang, "conv.turn.tokens.est", commafy(e.TurnTok))
	}
	return wsi18n.T(e.Lang, "conv.turn.tokens.exact", commafy(e.TurnTok))
}

type doRowGroup struct {
	seq, id, parent string
	first           int
	children        []int
	duration        int64
	in, out         int
}
type doRows struct {
	lang    string
	anchors map[string]string
	groups  map[string]*doRowGroup
	byID    map[string]int
	ordered []*doRowGroup
}

func newDoRows(lang string, anchors []map[string]string) *doRows {
	d := &doRows{lang: lang, groups: map[string]*doRowGroup{}, byID: map[string]int{}}
	if len(anchors) > 0 {
		d.anchors = anchors[0]
	}
	return d
}

// Accumulate group membership and outer identities as each call is built.
// Final emission follows index links, avoiding per-group summary rescans.
func (d *doRows) add(row *auditCallRow, index int) {
	row.Sumi = callSumi(row.Name)
	if row.ID != "" {
		d.byID[row.ID] = index
	}
	seq := doSeq(row.ID)
	if seq == "" {
		return
	}
	g := d.groups[seq]
	if g == nil {
		id := d.anchors[seq]
		if id == "" {
			id = "live:" + seq
		}
		g = &doRowGroup{seq: seq, id: id, parent: row.ParentID, first: index}
		d.groups[seq] = g
		d.ordered = append(d.ordered, g)
	}
	if g.parent == "" {
		g.parent = row.ParentID
	}
	row.DoID, row.DoSeq, row.DoInner = g.id, seq, true
	g.children = append(g.children, index)
	g.duration += row.DurationMs
	g.in += max(row.InBytes, 0)
	g.out += max(row.OutBytes, 0)
}
func (d *doRows) finish(rows []auditCallRow) []auditCallRow {
	heads := map[int]*doRowGroup{}
	for _, g := range d.ordered {
		at := g.first
		if outer, ok := d.byID[g.parent]; g.parent != "" && ok && !rows[outer].DoInner {
			at = outer
			rows[outer].DoID = g.id
		}
		heads[at] = g
	}
	out := make([]auditCallRow, 0, len(rows)+len(d.ordered))
	for i, row := range rows {
		g := heads[i]
		if g == nil {
			if !row.DoInner {
				out = append(out, row)
			}
			continue
		}
		if i == g.first {
			out = append(out, auditCallRow{DoHead: true, DoID: g.id, DoSeq: g.seq, ParentID: g.parent,
				ArgsPreview: wsi18n.Plural(d.lang, "batch.calls", len(g.children)), Duration: batchSpanText(g.duration),
				TokText: estContextText(g.in, g.out)})
		} else {
			out = append(out, row)
		}
		for _, child := range g.children {
			out = append(out, rows[child])
		}
	}
	return out
}

// leadTurnRunning reports whether the lead currently has an active turn with
// observed live turn state. Idle sessions (Phase empty or "idle") never
// render in-flight ToolGap rows. Without an observed turn start or in-flight
// calls, retained RingTools remain in r-entries.
func leadTurnRunning(lead wslive.Lead) bool {
	// Invariant: wslive derives Phase from turnStartedAt>0 (at least
	// PhaseThinking), so a running turn never reads idle in a real snapshot;
	// an idle Phase with a stale TurnStartedAt is treated as not running.
	if lead.Phase == "" || lead.Phase == wslive.PhaseIdle {
		return false
	}
	return lead.TurnStartedAt > 0 || lead.ToolGap != nil
}

// estTurnTokens estimates context tokens added from tool and reply byte sizes:
// (toolBytes + replyBytes) / 4, floored at 1 when total > 0, 0 when total <= 0.
func estTurnTokens(toolBytes, replyBytes int64) int64 {
	total := max(toolBytes, int64(0)) + max(replyBytes, int64(0))
	if total <= 0 {
		return 0
	}
	return max(int64(1), total/4)
}

// toolFamilyCategory maps a tool name to one of the six calm category dot
// families matching the approved v10 mockup: exec, tickets, agent, git, file,
// or think.
func toolFamilyCategory(name string) string {
	short := strings.ToLower(strings.TrimSpace(toolName(name)))
	if short == "" {
		return "think"
	}
	switch {
	case short == "bash" || short == "shell" || short == "command" || short == "terminal" ||
		short == "run_command" || strings.HasPrefix(short, "exec_") || strings.HasPrefix(short, "exec."):
		return "exec"
	case strings.HasPrefix(short, "git_") || strings.HasPrefix(short, "git.") ||
		strings.HasPrefix(short, "worktree_") || strings.HasPrefix(short, "worktree.") ||
		strings.HasPrefix(short, "rationale_") || strings.HasPrefix(short, "rationale."):
		return "git"
	case strings.HasPrefix(short, "tickets_") || strings.HasPrefix(short, "tickets.") ||
		strings.HasPrefix(short, "ticket") ||
		strings.HasPrefix(short, "todo_") || strings.HasPrefix(short, "todo.") ||
		strings.HasPrefix(short, "agenda_") || strings.HasPrefix(short, "agenda.") ||
		strings.HasPrefix(short, "note_") || strings.HasPrefix(short, "note.") ||
		strings.HasPrefix(short, "route_") || strings.HasPrefix(short, "route.") ||
		strings.HasPrefix(short, "whiteboard_") || strings.HasPrefix(short, "whiteboard.") ||
		strings.HasPrefix(short, "review_") || strings.HasPrefix(short, "review.") ||
		strings.HasPrefix(short, "playbook_") || strings.HasPrefix(short, "playbook."):
		return "tickets"
	case short == "agent" || short == "task" || short == "swarm" ||
		strings.HasPrefix(short, "agent_") || strings.HasPrefix(short, "agent.") ||
		strings.HasPrefix(short, "mailbox_") || strings.HasPrefix(short, "mailbox.") ||
		strings.HasPrefix(short, "subagent") || strings.HasPrefix(short, "dispatch"):
		return "agent"
	case short == "read" || short == "edit" || short == "write" || short == "grep" ||
		short == "glob" || short == "multiedit" || short == "notebookedit" ||
		short == "ls" || short == "find" || short == "view_file" ||
		short == "edit_file" || short == "write_file" || short == "grep_search" ||
		short == "find_by_name" || short == "list_dir" ||
		strings.HasPrefix(short, "read_") || strings.HasPrefix(short, "write_") ||
		strings.HasPrefix(short, "list_") || strings.HasPrefix(short, "search_") ||
		strings.HasPrefix(short, "path_") || strings.HasPrefix(short, "path.") ||
		strings.HasPrefix(short, "file"):
		return "file"
	default:
		return "think"
	}
}

func turnBatchCategory(b wslive.ToolBatch) string {
	if len(b.Tools) > 0 {
		return toolFamilyCategory(b.Tools[0].Name)
	}
	if len(b.Names) > 0 {
		return toolFamilyCategory(b.Names[0])
	}
	return "think"
}
