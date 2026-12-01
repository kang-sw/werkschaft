// Agents panel (#agpop) projection: card depth, worktree chips, context bars,
// worktree-relative activity text, reconciled running counts, and the peer
// list without the session's own agents. Everything here reads only what the
// page view already holds in RAM: the session index (lookup.get) and the
// linked snapshots the HUD reads for the same rows (lookup.snap).

package wsdashboard

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// decoratePanelTree fills each row's Panel and hangs the live agents of a
// running (or held, or alive) linked delegate under its row, as the strip's
// HUD does (expandHUDLinked), so the panel's grandchildren and its header
// counts agree with the strip. A row id already in the tree is never added
// twice, and a delegate session is expanded once.
func decoratePanelTree(nodes []AgentNode, self, selfProject, selfBranch string, lookup sessionLookup, now time.Time) {
	seen := map[string]bool{}
	var mark func([]AgentNode)
	mark = func(list []AgentNode) {
		for i := range list {
			seen[list[i].ID] = true
			mark(list[i].Children)
		}
	}
	mark(nodes)
	visited := map[string]bool{self: true}
	var walk func(list []AgentNode, depth int, attached bool)
	walk = func(list []AgentNode, depth int, attached bool) {
		for i := range list {
			n := &list[i]
			project, branch := "", ""
			var usage *wslive.UsageContext
			own := len(n.Children)
			if n.ReplyID != "" && !n.Native {
				if s, ok := lookup.get(n.ReplyID); ok {
					project = s.Project
					// A live linked row reads its delegate's snapshot for its
					// branch, usage and live agents; an ended one stays a
					// presence-only lookup (no snapshot read).
					var snap *wslive.Snapshot
					if hudShouldExpandLinked(n.Agent) {
						snap = lookup.snap(n.ReplyID)
					}
					if snap != nil {
						if snap.Usage != nil {
							usage = snap.Usage.Context
						}
						if snap.Repo != nil {
							branch = snap.Repo.Branch
						}
					}
					if snap != nil && depth < hudMaxDepth && !visited[n.ReplyID] {
						visited[n.ReplyID] = true
						if adapterPresent(snap, now) {
							var live []wslive.Agent
							for _, a := range snap.Agents {
								if !seen[a.ID] && panelAttachable(a) {
									live = append(live, a)
								}
							}
							if len(live) > 0 {
								extra := agentTree(live, lookup)
								markNativeAgents(extra, n.Harness, lookup.harnesses)
								mark(extra)
								n.Children = append(n.Children, extra...)
							}
						}
					}
				}
			}
			n.Panel = panelRow(n, depth, attached, project, branch, selfProject, selfBranch, usage)
			walk(n.Children[:own], depth+1, attached)
			walk(n.Children[own:], depth+1, true)
		}
	}
	walk(nodes, 1, false)
}

// panelAttachable reports a linked delegate's agent the panel shows under
// that delegate's row: one still at work, held, alive, or asking.
func panelAttachable(a wslive.Agent) bool {
	return a.Status == wslive.StatusRunning || a.Holding || a.Alive || a.Permission != nil
}

// panelRow is one row's card projection; project and branch are the row's
// own session root and branch (empty when unknown).
func panelRow(n *AgentNode, depth int, attached bool, project, branch, selfProject, selfBranch string, usage *wslive.UsageContext) AgentPanel {
	p := AgentPanel{Depth: depth, Attached: attached, Task: hudNodeTask(n.Agent)}
	p.Wt, p.WtTitle = worktreeChip(project, selfProject, branch, selfBranch)
	var h HUDNode
	h.setContext(n.Agent, usage)
	p.CtxUsed, p.CtxMax, p.CtxLevel = h.ContextTokens, h.ContextWindow, h.ContextLevel
	roots := []string{project, selfProject}
	switch {
	case n.Permission != nil:
		p.ActKind, p.ActTool, p.ActDetail, p.ActSince = "perm", n.Permission.ToolName, shortenPaths(n.Permission.ArgsPreview, roots...), n.Permission.StartedAt
	case n.Running != nil:
		p.ActKind, p.ActTool, p.ActDetail, p.ActSince = "run", n.Running.ToolName, shortenPaths(n.Running.ArgsPreview, roots...), n.Running.StartedAt
	case n.Generating != nil && n.Generating.Kind == wslive.PhaseTool:
		p.ActKind, p.ActTool, p.ActSince = "gen", n.Generating.ToolName, n.Generating.PhaseStartedAt
	case n.Caption != "":
		p.ActKind, p.ActDetail = "cap", shortenPaths(n.Caption, roots...)
	}
	return p
}

// panelRunning counts the running cards of a decorated panel tree: direct
// is the running depth-1 cards, sub every running card below them.
func panelRunning(nodes []AgentNode) (direct, sub int) {
	var walk func([]AgentNode)
	walk = func(list []AgentNode) {
		for _, n := range list {
			if n.IsRunning() {
				if n.Panel.Depth <= 1 {
					direct++
				} else {
					sub++
				}
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	return direct, sub
}

// worktreeChip is a row's short worktree label and its tooltip: the row's
// session folder when it is not the viewed session's own (hudRelDir), and
// its branch's last segment when the branch differs, joined by " · ". The
// tooltip carries the full root and branch. Both are empty for a row in the
// viewed session's own worktree and branch, so no raw path is ever shown.
func worktreeChip(project, selfProject, branch, selfBranch string) (text, title string) {
	folder := hudRelDir(project, selfProject)
	br := ""
	if branch != "" && branch != selfBranch {
		br = branch[strings.LastIndex(branch, "/")+1:]
	}
	var parts, lines []string
	if folder != "" {
		parts = append(parts, folder)
		lines = append(lines, project)
	}
	if br != "" {
		parts = append(parts, br)
		lines = append(lines, branch)
	}
	return strings.Join(parts, " · "), strings.Join(lines, "\n")
}

// shortenPaths rewrites the paths in a tool call's argument preview for the
// panel's one-line detail: a path under one of roots becomes relative to it
// (forward slashes; the root itself "."), matched case-insensitively for a
// Windows root, and any other absolute path keeps only its last three
// segments behind "…/". The text is otherwise unchanged.
func shortenPaths(s string, roots ...string) string {
	if s == "" {
		return s
	}
	clean := make([]string, 0, len(roots))
	for _, r := range roots {
		r = strings.TrimRight(r, `/\`)
		// A bare drive (D:\ trims to D:) would relativize every path on it.
		if len(r) >= 2 && !(len(r) == 2 && r[1] == ':') {
			clean = append(clean, r)
		}
	}
	sort.SliceStable(clean, func(i, j int) bool { return len(clean[i]) > len(clean[j]) })
	for _, r := range clean {
		s = stripRoot(s, r)
	}
	return absPathRe.ReplaceAllStringFunc(s, abbreviatePath)
}

// stripRoot replaces each occurrence of root that ends at a path boundary
// with the path relative to it.
func stripRoot(s, root string) string {
	fold := strings.Contains(root, `\`) || len(root) >= 2 && root[1] == ':'
	norm := func(v string) string {
		b := []byte(v)
		for i, c := range b {
			switch {
			case c == '\\':
				b[i] = '/'
			case fold && c >= 'A' && c <= 'Z':
				b[i] = c + ('a' - 'A')
			}
		}
		return string(b)
	}
	ns, nr := norm(s), norm(root)
	var out strings.Builder
	pos := 0
	for {
		i := strings.Index(ns[pos:], nr)
		if i < 0 {
			break
		}
		start, end := pos+i, pos+i+len(nr)
		if start > 0 && !pathEdge(ns[start-1]) {
			out.WriteString(s[pos:end])
			pos = end
			continue
		}
		switch {
		case end == len(ns) || pathEdge(ns[end]):
			out.WriteString(s[pos:start])
			out.WriteString(".")
			pos = end
		case ns[end] == '/':
			stop := end + 1
			for stop < len(s) && !pathEdge(s[stop]) {
				stop++
			}
			out.WriteString(s[pos:start])
			rel := strings.ReplaceAll(s[end+1:stop], `\`, "/")
			if rel == "" {
				rel = "."
			}
			out.WriteString(rel)
			pos = stop
		default:
			out.WriteString(s[pos:end])
			pos = end
		}
	}
	out.WriteString(s[pos:])
	return out.String()
}

// pathEdge reports a byte that ends a path inside argument text.
func pathEdge(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '|', ',', ';', '(', ')', '[', ']', '{', '}', '=':
		return true
	}
	return false
}

// absPathRe finds the absolute paths shortenPaths abbreviates: a drive path
// anywhere, or a slash path of four or more segments after a boundary.
var absPathRe = regexp.MustCompile(`(?:\b[A-Za-z]:[\\/][^\s"'` + "`" + `<>|,;()\[\]{}=]*)|(?:(?:^|[\s"'(=])/(?:[^\s/"'<>|,;()\[\]{}=]+/){3,}[^\s"'<>|,;()\[\]{}=]*)`)

// abbreviatePath keeps a matched absolute path's last three segments.
func abbreviatePath(m string) string {
	lead := ""
	if m != "" && m[0] != '/' && !(len(m) >= 2 && m[1] == ':') {
		lead, m = m[:1], m[1:]
	}
	segs := strings.FieldsFunc(m, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segs) <= 3 {
		return lead + strings.ReplaceAll(m, `\`, "/")
	}
	return lead + "…/" + strings.Join(segs[len(segs)-3:], "/")
}

// panelReplyIDs collects every reply-id the session's own agents carry: the
// snapshot's rows (ended ones included) and the decorated panel tree's.
func panelReplyIDs(nodes []AgentNode, agents []wslive.Agent) map[string]bool {
	out := map[string]bool{}
	for _, a := range agents {
		if a.ReplyID != "" {
			out[a.ReplyID] = true
		}
	}
	var walk func([]AgentNode)
	walk = func(list []AgentNode) {
		for _, n := range list {
			if n.ReplyID != "" {
				out[n.ReplyID] = true
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	return out
}

// ownedChainCap bounds the parent walk of excludeOwnedPeers.
const ownedChainCap = 8

// excludeOwnedPeers drops the contacts that are the session's own agents,
// which the panel already lists as cards: a reply-id in owned, or a served
// session whose parent chain (Registration.ParentReplyID, read from the
// session index alone) reaches self. Order is kept.
func excludeOwnedPeers(contacts []Contact, self string, owned map[string]bool, lookup sessionLookup) []Contact {
	out := make([]Contact, 0, len(contacts))
	for _, c := range contacts {
		rid := c.ReplyID
		if rid == "" && hasReplyIDPrefix(c.Address) {
			rid = c.Address[len(wsmailbox.ReplyIDPrefix):]
		}
		if rid != "" && (owned[rid] || ownedBy(rid, self, lookup)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// ownedBy reports a served session whose parent chain reaches self.
func ownedBy(rid, self string, lookup sessionLookup) bool {
	if self == "" {
		return false
	}
	cur := rid
	for range ownedChainCap {
		s, ok := lookup.get(cur)
		if !ok || s.ParentReplyID == "" || s.ParentReplyID == cur {
			return false
		}
		if s.ParentReplyID == self {
			return true
		}
		cur = s.ParentReplyID
	}
	return false
}
