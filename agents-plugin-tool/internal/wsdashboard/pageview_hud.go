package wsdashboard

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

const hudMaxDepth = 4

// HUDView is the serialized hierarchical org-chart projection embedded in
// #r-tree .ag-source for the floating compact HUD.
type HUDView struct {
	Lead      string `json:"lead,omitempty"`
	Completed int    `json:"completed"`
	Folded    int    `json:"folded,omitempty"`
	// ObservationEnded counts the folded native rows whose observation ended
	// with their outcome unknown (hudEndUnknown): they are never counted as
	// completed, so the page and the companion relay never read them as a
	// finish.
	ObservationEnded int       `json:"observationEnded,omitempty"`
	Peers            int       `json:"peers"`
	Roots            []HUDNode `json:"roots"`
}

// HUDNode is one node in the compact horizontal org-chart HUD.
type HUDNode struct {
	Usage          *agentUsageSummary `json:"usage,omitempty"`
	TierBundle     string             `json:"tier_bundle,omitempty"`
	TierBundleTier string             `json:"tier_bundle_tier,omitempty"`
	Badge          *TierBadge         `json:"badge,omitempty"`

	TierRank    string    `json:"tierRank,omitempty"`
	TierSource  string    `json:"tierSource,omitempty"`
	ID          string    `json:"id"`
	ReplyID     string    `json:"replyId,omitempty"`
	Linked      bool      `json:"linked,omitempty"`
	Label       string    `json:"label"`
	Harness     string    `json:"harness"`
	State       string    `json:"state"`
	CloseActive bool      `json:"closeActive,omitempty"`
	Model       string    `json:"model,omitempty"`
	Effort      string    `json:"effort,omitempty"`
	ElapsedMs   int64     `json:"elapsedMs,omitempty"`
	ActiveSince int64     `json:"activeSince,omitempty"`
	Chain       []string  `json:"chain,omitempty"`
	Task        string    `json:"task,omitempty"`
	Overflow    int       `json:"overflow,omitempty"`
	Children    []HUDNode `json:"children,omitempty"`

	// TurnStartedAtMs identifies the own turn for report attribution. The display clock can span multiple turns.
	TurnStartedAtMs int64 `json:"turnStartedAtMs,omitempty"`
	// LastTurnStartedAtMs is the epoch-ms start of the hosted row's latest
	// genuine wakeup (falling back only to positive TurnStartedAt for pre-upgrade
	// active rows; omitted for native rows and settled legacy records).
	LastTurnStartedAtMs int64 `json:"lastTurnStartedAtMs,omitempty"`
	// Native marks a harness's own subagent (hudNative): it shows a native
	// badge and its lifecycle, and never links to a transcript. StartedAt,
	// EndedAt (epoch ms), and EndUnknown are a native row's alone, so every
	// other row's JSON stays as before. EndUnknown marks a row whose
	// observation ended with the outcome unknown (hudEndUnknown): it reads as
	// such, never as a completion, and carries no EndedAt, since its end is
	// not a known one.
	Native     bool  `json:"native,omitempty"`
	StartedAt  int64 `json:"startedAt,omitempty"`
	EndedAt    int64 `json:"endedAt,omitempty"`
	EndUnknown bool  `json:"endUnknown,omitempty"`
	// Context* is the agent's context occupancy for the hover card's bar.
	// ContextTokens is the current size and ContextWindow the bar's scale (the
	// ws hard point when resolved, else the native window), absent while
	// unknown: a node with tokens but no window shows the figure without a
	// bar. ContextSoft is the ws soft threshold, ContextLevel the status
	// band's colour class, ContextText the compact "used / window" text.
	ContextTokens int64  `json:"contextTokens,omitempty"`
	ContextWindow int64  `json:"contextWindow,omitempty"`
	ContextSoft   int64  `json:"contextSoft,omitempty"`
	ContextLevel  string `json:"contextLevel,omitempty"`
	ContextText   string `json:"contextText,omitempty"`
	// Compacting is set while the agent's compaction is queued or running;
	// Compactions counts those it completed and CompactOrigin names the
	// latest's origin (wslive.CompactOriginAuto, Manual or Native, absent
	// while unknown), for the hover card's compaction line. They come from the
	// row its runner publishes, with no read on the render path.
	Compacting         bool   `json:"compacting,omitempty"`
	Compactions        int    `json:"compactions,omitempty"`
	CompactionWarnings int    `json:"compactionWarnings,omitempty"`
	CompactOrigin      string `json:"compactOrigin,omitempty"`
	// OwnRow marks nodes rendered in #r-tree's .agent list so hudJSON can omit
	// their Task, Done, Failed, and OutputTps from .ag-source (keeping tree-rows
	// shell invariant on caption, tool-count, and rate edits).
	OwnRow bool `json:"-"`
	// HoldingShell distinguishes shell-only waits while retaining the holding state.
	HoldingShell bool `json:"holdingShell,omitempty"`
	// Done, Failed, and OutputTps are zero-I/O live telemetry from wslive.Agent.
	// OwnRow nodes omit them in hudJSON and read them from #r-tree's DOM instead.
	Done      int     `json:"done,omitempty"`
	Failed    int     `json:"failed,omitempty"`
	OutputTps float64 `json:"outputTps,omitempty"`
	// Branch and Dir are zero-I/O session context from lookup.get(rid) and its
	// already-read snapshot, populated only when different from the viewed session.
	Branch string `json:"branch,omitempty"`
	Dir    string `json:"dir,omitempty"`
	// Playbook (bare stem), Role, and Authority are the hover card's
	// identity chips, projected from RAM only (the in-memory agent record
	// and permission state, else the row's own wslive.Agent fields); each is
	// absent when unknown and its chip is then omitted.
	Playbook  string `json:"playbook,omitempty"`
	Role      string `json:"role,omitempty"`
	Authority string `json:"authority,omitempty"`
}

type hudRawNode struct {
	agent  wslive.Agent
	linked bool
	ownRow bool
	native bool
	// usage is the linked session's own context figure (its status band's).
	// It comes only from the snapshot expandHUDLinked already read, never a
	// read of its own: a linked row that is not expanded, or whose snapshot
	// carries none, leaves it nil.
	usage    *wslive.UsageContext
	project  string
	branch   string
	children []*hudRawNode
}

// hudFold is the tally of folded rows: completed ones, native rows whose
// observation ended with the outcome unknown, and the folded top-level rows.
type hudFold struct{ completed, observationEnded, roots int }

func (f *hudFold) add(n *hudRawNode) {
	if hudEndUnknown(n.agent, n.native) {
		f.observationEnded++
	} else {
		f.completed++
	}
}

// hudProjection builds the compact HUD forest from the session's own agents and
// any live linked delegate subtrees, keeping own-snapshot ParentID placement
// authoritative on duplicate agent IDs and capping depth at hudMaxDepth.
func hudProjection(self, leadLabel, leadHarness, selfProject, selfBranch string, agents []wslive.Agent, peers int, lookup sessionLookup, now time.Time) HUDView {
	out := HUDView{
		Lead:  leadLabel,
		Peers: peers,
		Roots: []HUDNode{},
	}
	seenIDs := map[string]bool{}
	roots := buildHUDRawForest(agents, true, leadHarness, seenIDs, lookup)
	visitedSessions := map[string]bool{self: true}
	expandHUDLinked(roots, seenIDs, visitedSessions, lookup, now)

	visible := map[*hudRawNode]bool{}
	var mark func(*hudRawNode, int) bool
	mark = func(n *hudRawNode, depth int) bool {
		st := hudNodeState(n.agent)
		vis := st != "idle" || (depth > 1 && n.agent.Alive)
		for _, c := range n.children {
			if mark(c, depth+1) {
				vis = true
			}
		}
		visible[n] = vis
		return vis
	}
	for _, r := range roots {
		mark(r, 1)
	}
	var fold hudFold
	out.Roots = projectHUDNodes(lookup.harnesses, roots, 1, lookup.harnesses.normalize(leadHarness), selfProject, selfBranch, nil, visible, &fold, now)
	out.Completed, out.Folded, out.ObservationEnded = fold.completed, fold.roots, fold.observationEnded
	return out
}

// buildHUDRawForest builds the raw forest of one snapshot's agents;
// ownerHarness is the harness of the session whose snapshot it is, which
// decides a Claude lead's native rows (hudNative).
func buildHUDRawForest(agents []wslive.Agent, ownRow bool, ownerHarness string, seenIDs map[string]bool, lookup sessionLookup) []*hudRawNode {
	present := map[string]bool{}
	for _, a := range agents {
		if !seenIDs[a.ID] {
			present[a.ID] = true
		}
	}
	children := map[string][]wslive.Agent{}
	var roots []wslive.Agent
	for _, a := range agents {
		if seenIDs[a.ID] {
			continue
		}
		if a.ParentID != "" && a.ParentID != a.ID && present[a.ParentID] {
			children[a.ParentID] = append(children[a.ParentID], a)
		} else {
			roots = append(roots, a)
		}
	}
	var build func([]wslive.Agent) []*hudRawNode
	build = func(list []wslive.Agent) []*hudRawNode {
		var out []*hudRawNode
		for _, a := range list {
			if seenIDs[a.ID] {
				continue
			}
			seenIDs[a.ID] = true
			node := &hudRawNode{agent: a, ownRow: ownRow, native: hudNative(a, ownerHarness, lookup.harnesses)}
			if a.ReplyID != "" && !node.native {
				if s, ok := lookup.get(a.ReplyID); ok {
					if s.HasBoard || s.Agent {
						node.linked = true
					}
					node.project = s.Project
				}
			}
			node.children = build(children[a.ID])
			out = append(out, node)
		}
		return out
	}
	return build(roots)
}

func expandHUDLinked(nodes []*hudRawNode, seenIDs, visited map[string]bool, lookup sessionLookup, now time.Time) {
	for _, n := range nodes {
		expandHUDLinked(n.children, seenIDs, visited, lookup, now)
		rid := n.agent.ReplyID
		if rid == "" || visited[rid] || !hudShouldExpandLinked(n.agent) {
			continue
		}
		visited[rid] = true
		if _, ok := lookup.get(rid); !ok {
			continue
		}
		snap := lookup.snap(rid)
		if snap != nil {
			if snap.Usage != nil {
				n.usage = snap.Usage.Context
			}
			if snap.Repo != nil && snap.Repo.Branch != "" {
				n.branch = snap.Repo.Branch
			}
		}
		if adapterPresent(snap, now) {
			attached := buildHUDRawForest(snap.Agents, false, n.agent.Harness, seenIDs, lookup)
			expandHUDLinked(attached, seenIDs, visited, lookup, now)
			n.children = append(n.children, attached...)
		}
	}
}

func hudShouldExpandLinked(a wslive.Agent) bool {
	return a.Status == wslive.StatusRunning || a.Holding || a.Alive
}

func projectHUDNodes(set HarnessTraitSet, nodes []*hudRawNode, depth int, parentHarness, selfProject, selfBranch string, chain []string, visible map[*hudRawNode]bool, fold *hudFold, now time.Time) []HUDNode {
	out := []HUDNode{}
	for _, n := range nodes {
		if !visible[n] {
			foldHUDRawSubtree(n, fold)
			// The folded chip reads as finished agents: an end-unknown
			// native row is never one.
			if depth == 1 && !hudEndUnknown(n.agent, n.native) {
				fold.roots++
			}
			continue
		}
		a := n.agent
		a = endedPiRow(a)
		harness := resolveHUDHarness(set, a, parentHarness)
		label := a.Label
		if label == "" {
			label = shortID(a.ID)
		}
		an := AgentNode{Agent: a}
		state := hudNodeState(a)
		var lastTurnStartedAtMs int64
		if !n.native {
			if a.LastTurnStartedAt > 0 {
				lastTurnStartedAtMs = a.LastTurnStartedAt
			} else if a.TurnStartedAt > 0 {
				lastTurnStartedAtMs = a.TurnStartedAt
			}
		}
		node := HUDNode{
			ID:                  a.ID,
			ReplyID:             a.ReplyID,
			Linked:              n.linked,
			Label:               label,
			Harness:             harness,
			TierBundle:          a.TierBundle,
			TierBundleTier:      a.TierBundleTier,
			State:               state,
			CloseActive:         a.Status == wslive.StatusRunning || a.Holding || a.Permission != nil,
			Model:               an.DisplayModel(),
			Effort:              a.Effort,
			Playbook:            a.Playbook,
			Role:                a.Role,
			Authority:           a.Authority,
			ElapsedMs:           max(a.ActiveMs, 0),
			ActiveSince:         an.ActiveSince(),
			TurnStartedAtMs:     max(a.TurnStartedAt, 0),
			LastTurnStartedAtMs: lastTurnStartedAtMs,
			Chain:               slices.Clone(chain),
			Task:                hudNodeTask(a),
			OwnRow:              n.ownRow,
			Done:                max(a.Done, 0),
			Failed:              max(a.Failed, 0),
			OutputTps:           float64(an.Rate()),
			Dir:                 hudRelDir(n.project, selfProject),
		}
		if n.branch != "" && n.branch != selfBranch {
			node.Branch = n.branch
		}
		node.HoldingShell = a.HoldingShell && state == "holding"
		node.setContext(a, n.usage)
		node.Compacting, node.Compactions, node.CompactOrigin = a.Compacting, max(a.Compactions, 0), a.CompactOrigin
		node.CompactionWarnings = max(a.CompactionWarnings, 0)
		if n.native {
			node.Native, node.StartedAt = true, max(a.StartedAt, 0)
			if hudEndUnknown(a, true) {
				node.EndUnknown = true
			} else {
				node.EndedAt = max(a.EndedAt, 0)
			}
		}
		if depth < hudMaxDepth {
			nextChain := append(slices.Clone(chain), label)
			kids := projectHUDNodes(set, n.children, depth+1, harness, selfProject, selfBranch, nextChain, visible, fold, now)
			if len(kids) > 0 {
				node.Children = kids
			}
		} else {
			node.Overflow = foldHUDDepthOverflow(n.children, visible, fold)
		}
		out = append(out, node)
	}
	return out
}

func hudRelDir(project, selfProject string) string {
	if project == "" {
		return ""
	}
	clean := filepath.Clean(project)
	if selfProject != "" {
		selfClean := filepath.Clean(selfProject)
		if clean == selfClean || runtime.GOOS == "windows" && strings.EqualFold(clean, selfClean) {
			return ""
		}
	}
	base := filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}

// setContext fills the Context* fields through the status band's own rule
// (contextBar), so the card and the band of the same session agree. A linked
// row whose session's usage was read takes that figure. Any other row builds
// it from its own row: the tokens, and the scale its runner carried onto the
// row (Agent.ContextWindow, Agent.ContextCompaction: the ws compaction
// thresholds, else the native window). A row with tokens and no scale, such as
// a harness's own native subagent, carries the tokens alone.
func (n *HUDNode) setContext(a wslive.Agent, usage *wslive.UsageContext) {
	if usage == nil {
		if a.ContextTokens <= 0 {
			return
		}
		tokens := a.ContextTokens
		usage = &wslive.UsageContext{Tokens: &tokens, Window: a.ContextWindow, Compaction: a.ContextCompaction}
	}
	if usage.Tokens == nil || *usage.Tokens <= 0 {
		return
	}
	n.ContextTokens = *usage.Tokens
	n.ContextText = compactTokens(n.ContextTokens)
	bar := contextBar(*usage)
	if !bar.Known || bar.Denom <= 0 {
		return
	}
	n.ContextWindow, n.ContextLevel = bar.Denom, bar.Level
	if bar.SoftPct != "" {
		n.ContextSoft = usage.Compaction.Soft
	}
	n.ContextText += " / " + compactTokens(bar.Denom)
}

func foldHUDRawSubtree(n *hudRawNode, fold *hudFold) {
	fold.add(n)
	for _, c := range n.children {
		foldHUDRawSubtree(c, fold)
	}
}

func foldHUDDepthOverflow(nodes []*hudRawNode, visible map[*hudRawNode]bool, fold *hudFold) int {
	overflow := 0
	for _, n := range nodes {
		if visible[n] {
			overflow++
		} else {
			fold.add(n)
		}
		overflow += foldHUDDepthOverflow(n.children, visible, fold)
	}
	return overflow
}

// hudNative reports a harness's own subagent: a row whose id carries a
// native prefix (wslive.NativeAgentID), or a row without a daemon identity
// (daemon-spawned rows always carry a harness, a reply-id, or an agent kind)
// in the snapshot of a harness that declares those rows native
// (HarnessTraits.UntaggedRowsNative). ownerHarness is the harness of the
// session whose snapshot holds the row.
func hudNative(a wslive.Agent, ownerHarness string, set HarnessTraitSet) bool {
	if wslive.NativeAgentID(a.ID) {
		return true
	}
	return set.untaggedRowsNative(ownerHarness) && a.Harness == "" && a.ReplyID == "" && a.AgentKind == ""
}

// hudEndUnknown reports a native row whose observation ended with the
// outcome unknown (wslive.Agent.EndUnknown; an agy native subagent at its
// parent's turn end): it never reads as a completion. Its EndedAt is when
// observation ended, which only ranks it for retention.
func hudEndUnknown(a wslive.Agent, native bool) bool {
	return native && a.EndUnknown && (a.Status == wslive.StatusDone || a.Status == wslive.StatusFailed)
}

func hudNodeState(a wslive.Agent) string {
	switch {
	case a.Permission != nil:
		return "permission"
	case a.Status == wslive.StatusFailed:
		return "failed"
	case a.Compacting:
		return "compacting"
	case a.Status == wslive.StatusRunning:
		if a.Phase == wslive.PhaseTool || a.Phase == wslive.PhaseReplying {
			return "tool"
		}
		return "thinking"
	case a.Holding:
		return "holding"
	default:
		return "idle"
	}
}

// resolveHUDHarness is the harness a HUD row shows: its own registered name,
// or its parent's. Retired Pi rows carry no harness badge.
func resolveHUDHarness(set HarnessTraitSet, a wslive.Agent, parentHarness string) string {
	if retiredPiRow(a) {
		return ""
	}
	if h := set.normalize(a.Harness); h != "" {
		return h
	}
	if parentHarness != "" {
		return parentHarness
	}
	return ""
}

func hudNodeTask(a wslive.Agent) string {
	if a.Permission != nil {
		return formatHUDToolTask(a.Permission.ToolName, a.Permission.ArgsPreview)
	}
	_, running, generating := splitBatches(a.Batches)
	if running != nil {
		return formatHUDToolTask(running.ToolName, running.ArgsPreview)
	}
	if generating != nil && generating.ToolName != "" {
		return toolName(generating.ToolName)
	}
	return a.Caption
}

func formatHUDToolTask(name, args string) string {
	short := toolName(name)
	args = strings.TrimSpace(args)
	if args == "" {
		return short
	}
	if short == "" {
		return args
	}
	return short + " " + args
}

// hudOwn is an own row's live telemetry, which hudJSON leaves out of
// .ag-source so a caption, tool-count or rate edit stays a row delta.
type hudOwn struct {
	Task   string  `json:"task,omitempty"`
	Done   int     `json:"done,omitempty"`
	Failed int     `json:"failed,omitempty"`
	TPS    float64 `json:"tps,omitempty"`
}

// hudOwnJSON is {"own":{"<node id>":{task,done,failed,tps}}} for v's own rows
// that carry any telemetry, or "" with none. Only a first-paint stub carries
// it (lazyTree): the canonical region and its hash never do, so the stream's
// row deltas are unchanged, and the HUD (dashboard-hud.js hudCollectOwnMeta)
// draws the own rows without the agents list the stub leaves out.
func hudOwnJSON(v HUDView) string {
	own := map[string]hudOwn{}
	var walk func([]HUDNode)
	walk = func(nodes []HUDNode) {
		for _, n := range nodes {
			if o := (hudOwn{Task: n.Task, Done: n.Done, Failed: n.Failed, TPS: n.OutputTps}); n.OwnRow && n.ID != "" && o != (hudOwn{}) {
				own[n.ID] = o
			}
			walk(n.Children)
		}
	}
	walk(v.Roots)
	if len(own) == 0 {
		return ""
	}
	b, err := json.Marshal(struct {
		Own map[string]hudOwn `json:"own"`
	}{own})
	if err != nil {
		return ""
	}
	return string(b)
}
