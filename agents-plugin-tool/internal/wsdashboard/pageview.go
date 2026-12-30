package wsdashboard

import (
	"html/template"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The session page's view model: everything the page templates read, built
// by pure functions from what the daemon read off disk, so every rule
// (adapter presence, tree retention, peer merging and liveness, mail line
// expansion) is testable without a server. Nothing here carries a session
// key, and nothing depends on the time of rendering except liveness: times
// are carried as epoch milliseconds and the page formats them, so a region's
// HTML changes only when its content does.

const (
	// endedPeerCap is how many ended peers the peer group lists beside every
	// live one.
	endedPeerCap = 5
	// endedSessionWindow is how long / keeps listing an ended session after
	// it was last seen. Older ended sessions stay reachable at /s/<reply-id>
	// while the registry holds them, but leave the index page.
	endedSessionWindow = 24 * time.Hour
)

// Page modes: a fresh host adapter gets the full page; a lead with saved
// entries gets read-only history without one; an empty board stays board-first.
const (
	modeLive    = "live"
	modeBoard   = "board"
	modeHistory = "history"
)

// SessionView is what the session page renders.
// Retained name check: persisted snapshot worker kind and Pi harness (TestRetiredPiAgentRowEndsAndLinks).
type SessionView struct {
	// CanSteer controls held message promotion, independently of adapter liveness.
	CanSteer bool
	ReplyID  string
	// Label is the session's display label (Session.Label), which the head
	// and the tab title show in place of ReplyID; empty when it has none.
	Label string
	// Project is the session root; ProjectName its base name.
	Project, ProjectName string
	TierBundle           string
	TierBundleTier       string
	Badge                *TierBadge
	Harness              string
	// Live is the served-session liveness rule (Registration.Live).
	Live      bool
	Lifecycle SessionLifecycle
	// ProcessRunning is harness process metadata carried by the head region.
	ProcessRunning bool
	// Compacting is RailRow.Compacting for this session: the head shows the
	// compacting phase instead of stopped, and carries data-compacting="1"
	// beside data-process-running so the page does not read the retired
	// harness as a dead holder.
	Compacting bool
	// WorkflowModeApplied/Effective/Active/Override/Stale/Fallback are
	// the hosted lead's launch-pin head fields (AgentSessionMeta's,
	// gated to a hosted session in buildSessionView): the template's
	// mode-change banner reads Applied/Effective/Stale/Fallback, and
	// the header override badge reads Active/Override/Stale/Fallback.
	WorkflowModeApplied   string
	WorkflowModeEffective string
	WorkflowModeActive    string
	WorkflowModeOverride  bool
	WorkflowModeStale     bool
	WorkflowModeFallback  bool
	// Adapter reports a live host adapter (a fresh snapshot naming one):
	// the page shows live activity, the subagent tree, the composer, and
	// the layout control. Saved history does not require an adapter.
	Adapter bool
	// SavedConversation exposes persisted lead history without live controls.
	SavedConversation bool
	// Hosted marks a lead session the daemon spawned and feeds
	// (Registration.Hosted): the page answers its tool approvals and
	// carries its process controls.
	Hosted bool
	// Migration is the bounded in-memory session migration state rendered
	// in place for a preparing/failed/canceled destination or a Move source;
	// nil for an ordinary session page.
	Migration *SessionMigrationNotice
	// HandedOff marks a lead session the daemon hosted and handed to a
	// terminal, while no terminal runs it: the page reads the command that
	// resumes it there from the session's agent state.
	HandedOff bool
	// IsChild marks a spawned worker or card-bound subordinate session whose
	// composer controls render locked read-only.
	IsChild                                   bool
	ChildCloseKnown, ChildClosed, ChildActive bool
	// CanEditSettings reports whether the viewer may edit model/effort from
	// the composer footer (hosted non-child session viewed from the host).
	CanEditSettings bool
	// WhiteboardCapable reports a hosted lead conversation: only it receives
	// the whiteboard-only <ws-ambient> directive, so only it offers the
	// composer's whiteboard-only toggle.
	WhiteboardCapable bool
	// WhiteboardOnly is the hosted lead's current sticky whiteboard-only state.
	WhiteboardOnly bool
	// WhiteboardOnlyRev is the monotonic in-memory revision of WhiteboardOnly.
	WhiteboardOnlyRev int64
	// PreRouterCapable reports a top-level interactive lead eligible for the
	// per-session user-message pre-router mode.
	PreRouterCapable bool
	// UserMessagePreRouter is the lead's current pre-router mode.
	UserMessagePreRouter bool
	// UserMessagePreRouterRev is the monotonic in-memory revision of UserMessagePreRouter.
	UserMessagePreRouterRev int64
	// Model and Effort are the session's resolved display values for the
	// composer footer strip.
	Model, Effort string
	// HarnessInstructions is the live process's harness/model instruction
	// status (current, pending, unknown); nil when no process runs or the
	// session does not compose harness instructions.
	HarnessInstructions *AgentHarnessInstructionsStatus
	// CredentialStale and AuthRefreshQueued project live process credential
	// staleness and queued post-turn refresh from runner RAM only.
	CredentialStale   bool
	AuthRefreshQueued bool
	Version           string
	// Lang is the page language (wsi18n); empty renders the default. LangPref
	// is the language the browser chose in the gear menu, empty when it
	// follows the browser. Both are set per request, never by the builders.
	Lang, LangPref string
	// Theme is the theme the gear menu pinned ("light" or "dark"), empty
	// when the page follows the OS. Set per request, like Lang.
	Theme string
	// ActivityAt is the snapshot time used for stable elapsed fallback text.
	ActivityAt int64
	// LiveHosted marks a runner-owned snapshot, independent of registration.
	LiveHosted bool
	// QuietSince starts at the later of the current block and last pulse.
	QuietSince int64

	HasBoard         bool
	Seq              int
	BoardIncarnation string
	BoardItemStates  map[string]BoardItemState
	// StagedActionFailures is PageContent.StagedActionFailures.
	StagedActionFailures []wsinbox.StagedActionFailure `json:",omitempty"`
	// CountPolicy and CountAcks are the board's open items: policy and
	// check items, then technical and announced ones.
	CountPolicy, CountAcks int
	Board, Panels          template.HTML
	BoardUnits             *BoardUnits
	BoardProjection        *wswhiteboard.BoardProjection
	Mermaid                bool
	Math                   bool

	// Parent is the session that owns this one (the head's parent jump);
	// nil for a session nobody owns.
	Parent *ParentView

	Lead         LeadView
	Tree         TreeView
	Conversation ConversationView
	// ModelHistory is retained response metadata, independent of live activity.
	ModelHistory []ModelHistoryRow
	// Band is the status band around the composer.
	Band BandView
	// Commands are the slash commands the session's adapter runs from a
	// composer command entry (the snapshot's list); none offers no picker.
	Commands []wslive.SlashCommand
	// Host is what the runner of a hosted session reports beyond the
	// adapter's events (background tasks, a typed failure, broken MCP
	// servers, an API retry); nil for an adapter-fed session.
	Host *wslive.Host
	// Background and Monitors are the separately reported badge counts.
	Background, Monitors int
	// BgExecCount, BgExecSelf, and BgExecDesc are the running agent-origin
	// hosted ws/exec job counts across this session and its recursive
	// descendants (from Host, memory-only).
	BgExecCount, BgExecSelf, BgExecDesc int
	// Git is the drawer's git handle for Project; nil shows none. Set per
	// request from the daemon's own read (gitbadge.go), never by the
	// builders.
	Git *GitBadge
	// Worktrees reports that the daemon reads worktree pools, which adds
	// the drawer's pooled-worktree card. Set per request, like Git.
	Worktrees bool
	// Holders reports that the daemon runs a session holder manager, which
	// adds the drawer's holders card. Set per request, like Git.
	Holders bool
}

// MailboxOpen is the copy tag's opening attributes, also used after a rename.
func (v SessionView) MailboxOpen() string {
	var root, branch string
	if v.Git != nil {
		root = v.Git.TopLevel
		if !v.Git.Detached {
			branch = v.Git.Branch
		}
	}
	return mailboxOpen(v.ReplyID, v.Project, root, branch, v.Harness)
}

// MailboxRef is the tag copied by the head's name.
func (v SessionView) MailboxRef() string { return mailboxRef(v.MailboxOpen(), v.Label) }

// mailboxOpen is a session's copy tag up to its closing: the head's name and
// a rail row's copy button both build it here, so the two copy one string.
// root is the worktree's top level, written only when it is not project;
// branch is empty for a detached HEAD or no repository.
func mailboxOpen(replyID, project, root, branch, harness string) string {
	attr := func(s string) string { return mailboxAttrEscaper.Replace(s) }
	open := `<mailbox id="` + attr(wsmailbox.ReplyIDPrefix+replyID) + `" dir="` + attr(project) + `"`
	a, b := filepath.Clean(root), filepath.Clean(project)
	if root != "" && !(a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)) {
		open += ` root="` + attr(root) + `"`
	}
	if branch != "" {
		open += ` branch="` + attr(branch) + `"`
	}
	if harness != "" {
		open += ` harness="` + attr(harness) + `"`
	}
	return open
}

// mailboxRef closes a copy tag around label, or self-closes it without one.
func mailboxRef(open, label string) string {
	if label == "" {
		return open + `/>`
	}
	return open + `>` + mailboxTextEscaper.Replace(label) + `</mailbox>`
}

var mailboxAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
var mailboxTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// LabelMax is the longest label the label route accepts, in characters,
// which the head's rename input takes as its limit.
func (SessionView) LabelMax() int { return maxLabelRunes }

// ThemedBoard is Board with its topic-body frames pinned to Theme.
func (v SessionView) ThemedBoard() template.HTML {
	if v.BoardUnits != nil {
		return v.BoardUnits.HTML(v.Theme)
	}
	return wswhiteboard.ThemeFrames(v.Board, v.Theme)
}

// Mode is the live, saved-history, or board-only page layout.
func (v SessionView) Mode() string {
	if v.Adapter {
		return modeLive
	}
	if v.SavedConversation {
		return modeHistory
	}
	return modeBoard
}

type ModelHistoryRow struct {
	ID, Label string
	Observed  *wslive.ObservedModel
}

// LeadView is the lead's live state from the snapshot.
type LeadView struct {
	wslive.Lead
	// Running, Generating, and Permission are the lead's live row: the
	// running tool call, the message still generating, the permission wait.
	Running    *wslive.RunningView
	Generating *wslive.GeneratingView
	// Finished is the lead's finished batches, oldest first.
	Finished []wslive.BatchView
}

// TreeView is the subagent tree: the lead as its root, the subagents under
// it, and the peer lead group.
type TreeView struct {
	Agents []AgentNode
	// Running, Finished, and Failed count the agents by status.
	Running, Finished, Failed int
	// DirectRunning and SubRunning are the agents panel header's reconciled
	// running counts: the running direct-child cards, and the running cards
	// nested below them (own grandchildren and live linked delegates' agents).
	DirectRunning, SubRunning int
	// LeadArgs is the lead's live call arguments (its permission wait, else
	// its running call) with worktree-relative paths, for the panel's lead bar.
	LeadArgs      string
	Peers         PeerGroup
	CompactAgents []AgentNode
	Subagents     SubagentCount
	HUD           HUDView
}

// RunningAgents and EndedAgents split the top-level subagents into the
// agents popover's groups, each in tree order; a child stays under its
// parent whatever its own status.
func (t TreeView) RunningAgents() []AgentNode { return t.agentsWhere(true) }
func (t TreeView) EndedAgents() []AgentNode   { return t.agentsWhere(false) }

// Tasks is the background tasks and monitors together, the agents popover's
// background group count.
func (v SessionView) Tasks() int { return v.Background + v.Monitors }

func (t TreeView) agentsWhere(running bool) []AgentNode {
	var out []AgentNode
	for _, a := range t.Agents {
		if a.IsActive() == running {
			out = append(out, a)
		}
	}
	return out
}

// AgentNode is one subagent with its children.
type AgentNode struct {
	wslive.Agent
	Badge *TierBadge
	// Linked reports that the delegate's reply-id is a session this daemon
	// serves with a page (a board, or an agent runner's conversation), so
	// its label links to that page.
	Linked bool
	// Native marks a harness's own subagent (hudNative, markNativeAgents):
	// the row shows a native badge and its start, end, and state.
	Native     bool
	Running    *wslive.RunningView
	Generating *wslive.GeneratingView
	// Finished is the agent's finished batches, oldest first; the page shows
	// them when the node is expanded.
	Finished []wslive.BatchView
	Children []AgentNode
	// Panel is the agents panel's card projection (decoratePanelTree); the
	// zero value for a row the panel never decorated, such as a peer's.
	Panel AgentPanel
}

// AgentPanel is one agents-panel card's RAM-only projection: its depth in
// the panel tree, the worktree chip, the context bar, and the activity line
// with worktree-relative paths. Every figure comes from snapshots already in
// hand (the session index and the linked snapshots the HUD reads too).
type AgentPanel struct {
	// Depth is 1 for a direct child, 2 and up for the agents below it.
	Depth int
	// Attached marks a row from a live linked delegate's own snapshot, which
	// this session does not own: it shows no interrupt control.
	Attached bool
	// Wt is the worktree chip text and WtTitle its full-path tooltip; Wt is
	// empty when the row shares the viewed session's worktree and branch.
	Wt, WtTitle string
	// CtxUsed and CtxMax are the context tokens and the bar's scale (0 while
	// unknown); CtxLevel is contextBar's level class.
	CtxUsed, CtxMax int64
	CtxLevel        string
	// ActKind is the activity line's kind: "perm", "run", "gen", "cap", or
	// empty; ActTool and ActDetail its tool name and worktree-relative
	// detail, ActSince when the shown call started (epoch ms, 0 unknown).
	ActKind, ActTool, ActDetail string
	ActSince                    int64
	// Task is the unshortened activity text the strip's own-row meta reads
	// (hudNodeTask).
	Task string
}

// CtxPct is the context bar's fill percentage, 0..100.
func (p AgentPanel) CtxPct() int64 {
	if p.CtxMax <= 0 || p.CtxUsed <= 0 {
		return 0
	}
	return min(p.CtxUsed*100/p.CtxMax, 100)
}

// CtxUsedText and CtxMaxText are the bar's figures in compact form.
func (p AgentPanel) CtxUsedText() string { return compactTokens(p.CtxUsed) }
func (p AgentPanel) CtxMaxText() string  { return compactTokens(p.CtxMax) }

// IsRunning reports a running agent.
func (a AgentNode) IsRunning() bool { return a.Status == wslive.StatusRunning }

// activeChild includes live dependency waits without changing the legacy wire status.
// Holding already excludes closed children in the live snapshot projection.
func activeChild(a wslive.Agent) bool {
	return a.Status == wslive.StatusRunning || a.Holding || a.Compacting
}

func (a AgentNode) IsActive() bool { return activeChild(a.Agent) }

// EndedStatus is the localized status key suffix for an ended row. A row with
// running background work shows "background".
// Retained name check: persisted worker kind shared with old Pi rows (TestRetiredPiAgentRowEndsAndLinks).
func (a AgentNode) EndedStatus() string {
	if a.AgentKind == wslive.AgentKindPi && !retiredPiRow(a.Agent) && a.Status == wslive.StatusDone && a.BackgroundTasks == 0 {
		return "sleep"
	}
	if a.EndUnknown() {
		return "unknown"
	}
	if a.Status == wslive.StatusDone && a.BackgroundTasks > 0 {
		return "background"
	}
	if a.Status == wslive.StatusFailed {
		return "failed"
	}
	return "done"
}

// EndUnknown reports a native row whose observation ended with the outcome
// unknown: the row never shows as completed, nor its EndedAt as an end.
func (a AgentNode) EndUnknown() bool { return hudEndUnknown(a.Agent, a.Native) }

// ModelText is the agent's model and reasoning effort joined by a space
// ("<model> <effort>"), either alone when only one is known; empty when
// neither is. The card renders them as separate stats (its agp-r2 row).
func (a AgentNode) ModelText() string { return strings.TrimSpace(a.DisplayModel() + " " + a.Effort) }

// DisplayModel prefers this agent's response evidence. Legacy adapter telemetry
// remains separately labelled in the hover, and never establishes observation.
func (a AgentNode) DisplayModel() string {
	if a.Observed != nil {
		return a.Observed.Current.Model
	}
	return a.Model
}

// ContextText is the agent's context size in compact form; empty while
// unknown.
func (a AgentNode) ContextText() string {
	if a.ContextTokens <= 0 {
		return ""
	}
	return compactTokens(a.ContextTokens)
}

// Rate is the agent's output rate in whole tokens per second while it runs;
// 0 while unknown and once it ended.
func (a AgentNode) Rate() int64 {
	if !a.IsRunning() || a.OutputTps <= 0 {
		return 0
	}
	return max(int64(math.Round(a.OutputTps)), 1)
}

// tickerEligible reports whether a row may tick its cumulative active-time
// clock. A hosted held-done row needs an authoritative open union segment and
// live evidence; terminal, failed, dead and retired Pi rows never tick from a
// stale projected start.
func tickerEligible(status string, retiredPi, alive, holding bool, backgroundTasks int, activityStartedAt int64) bool {
	if retiredPi || status == wslive.StatusFailed {
		return false
	}
	if status == wslive.StatusRunning {
		return true
	}
	return status == wslive.StatusDone && activityStartedAt > 0 &&
		(alive || holding || backgroundTasks > 0)
}

func agentTickerEligible(a wslive.Agent) bool {
	return tickerEligible(a.Status, retiredPiRow(a), a.Alive, a.Holding, a.BackgroundTasks, a.ActivityStartedAt)
}

// TickerEligible reports whether the agent card's duration cell ticks.
func (a AgentNode) TickerEligible() bool { return agentTickerEligible(a.Agent) }

// ActiveSince is the shifted ticker base for the current working segment.
// Hosted rows use the open union segment; native and legacy rows fall back to
// their own turn start. Rows without a live segment must not tick.
func (a AgentNode) ActiveSince() int64 {
	if !agentTickerEligible(a.Agent) {
		return 0
	}
	start := a.ActivityStartedAt
	if start <= 0 {
		start = a.TurnStartedAt
	}
	if start <= 0 {
		return 0
	}
	return start - max(a.ActiveMs, 0)
}

// HasStats reports whether the row shows telemetry or a finished timestamp.
func (a AgentNode) HasStats() bool {
	return a.ModelText() != "" || a.ContextText() != "" || a.Rate() > 0 || (!a.IsRunning() && a.EndedAt > 0 && !a.EndUnknown())
}

// PeerGroup is the lead's peer leads: every live peer and the most recent
// ended ones, each ordered by last exchange, newest first. Live lists the
// same-worktree peers before the others.
type PeerGroup struct {
	Live  []PeerRow
	Ended []PeerRow
	// HiddenEnded counts the ended peers beyond endedPeerCap.
	HiddenEnded int
}

// Rows is Live followed by Ended.
func (g PeerGroup) Rows() []PeerRow { return append(append([]PeerRow{}, g.Live...), g.Ended...) }

// PeerRow is one peer lead: the sessions this lead exchanged mail with that
// resolve to one reply-id, merged.
// Retained name check: persisted snapshot worker kind and Pi harness (TestRetiredPiAgentRowEndsAndLinks).
type PeerRow struct {
	// Address is the row's label: the most recent named address, else the
	// id: address.
	Address string
	// Path is the folder the peer resides in: a served peer's registration
	// Project, else the newest Contact.Cwd over the merged addresses. Empty
	// when neither is known.
	Path string
	// WorktreeMain is the main repository root when Path is a git linked
	// worktree (worktreeMain), else empty; it names the label prefix.
	WorktreeMain string
	// Branch and Detached are a served peer's branch as its snapshot's repo
	// state holds it (the commit id when Detached); empty for an unserved
	// peer, a peer whose root is no repository, and before its ws-mcp's
	// first read. The daemon never runs git for a peer.
	Branch   string
	Detached bool
	// ReplyID is the peer session; empty for a named address with no owner.
	ReplyID string
	// Label is a served peer's display label (Session.Label), which the row
	// shows in place of an id: Address; empty when it has none or Address is
	// a named address.
	Label string
	// Served reports that this daemon indexes the peer, so the row links to
	// its page and shows its live state.
	Served    bool
	Live      bool
	Lifecycle SessionLifecycle
	// LastExchange is the latest exchange over the merged addresses (epoch ms).
	LastExchange int64
	// Adapter reports that a served peer has a live host adapter; only then
	// do Phase, Lead, and Agents carry its live state.
	Adapter bool
	Harness string
	// SameWorktree reports a served peer whose registration Project is the
	// viewed session's.
	SameWorktree bool
	// Compact marks a live served peer in another worktree: the page draws
	// it as one line (name, harness, phase mark, last mail) with no
	// expansion, so Agents and AgentCount stay empty and Lead carries the
	// phase alone. RunningAgents is still filled: only the count is read,
	// never the tree.
	Compact bool
	Lead    LeadView
	// Agents is the peer's own subagent tree, one level deep: a peer's peer
	// group never appears. AgentCount counts every agent it holds.
	Agents     []AgentNode
	AgentCount int
	// RunningAgents counts the subagents of a live peer with a live adapter
	// that are running (AgentNode.IsRunning's rule), compact rows included;
	// the row shows a spinner while it is above zero. Readers judge a peer
	// busy by whether it has subagents out.
	RunningAgents int
}

// ConversationView is the conversation stream.
type ConversationView struct {
	// Lang is the language the entries render in (SessionView.Lang).
	Lang       string
	MailboxCtx mailboxContext
	Entries    []ConvEntry
	// Reply is the lead's reply text still streaming; nil when none.
	// ReplySegments are its bubbles rendered as markdown with raw HTML escaped.
	Reply         *wslive.Reply
	ReplySegments []template.HTML
	Summary       *SummaryView
	// Phase and Permission drive the trailing activity or approval line.
	Phase      string
	Permission *wslive.Permission
	Running    *wslive.RunningView
	Generating *wslive.GeneratingView
	// ToolGap is the lead's in-flight calls under the historical snapshot name.
	// LiveTools adds running marks and timers for the conversation template.
	ToolGap   *wslive.ToolSummary
	LiveTools *auditToolsCtx
	// Users and Mails count the user messages and mail lines.
	Users, Mails int
	// Subagents counts the running subagents for the composer's badge.
	Subagents SubagentCount
	// Held lists the messages sent from the page that the session has not
	// received yet, oldest first; Sent is each board item's latest sent
	// answer, which the page marks on the item's card.
	Held []HeldView
	Sent []SentMark
	// markdown renders a finished lead reply (replyRender.finished); an
	// entry runs it only when the entry cache misses (renderEntries).
	markdown func(string, string, string, string) template.HTML
}

// SubagentCount is the running subagents of a session: Direct are its own
// running children, Deep every running agent below them, including the
// running agents of a running delegate that holds its own ws session.
type SubagentCount struct {
	Direct, Deep int
}

// Old Pi rows used the agent kind as their only harness marker. Newer hosted
// workers retain that kind for wire compatibility and name their own harness.
// Retained name check: persisted snapshot worker kind and Pi harness (TestRetiredPiAgentRowEndsAndLinks).
// Retained name check: persisted worker kind shared with old Pi rows (TestRetiredPiAgentRowEndsAndLinks).
func retiredPiRow(a wslive.Agent) bool {
	return a.Harness == "pi" || a.Harness == "" && a.AgentKind == wslive.AgentKindPi
}

func endedPiRow(a wslive.Agent) wslive.Agent {
	if retiredPiRow(a) {
		if a.Status == wslive.StatusRunning {
			a.Status = wslive.StatusDone
		}
		a.BackgroundTasks = 0
	}
	return a
}
