package wsdashboard

import (
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// The rail row: RailRow, how an ended row revives, its tool-approval and host-exit
// readings, and railRow, which derives one row from a listed session.

// RailRow is one session.
type RailRow struct {
	HireOn      bool
	HireLock    string
	HirePending []RailHirePending
	// Hover is presentation-only reuse of this session's existing snapshot.
	Hover            railHover
	TierBundle       string
	TierBundleTier   string
	Badge            *TierBadge
	ReplyID, Harness string
	Live             bool
	Lifecycle        SessionLifecycle
	// Label is the session's display label, shown in place of ReplyID;
	// empty when it has none.
	Label string
	// Project is the registration's project folder. MailboxOpen is the
	// row's copy tag up to its closing (mailboxOpen), from the worktree the
	// row sits under, never a per-row git read: set by buildRailView once
	// that worktree's branch is known.
	Project, MailboxOpen string
	// Branch is the branch of the worktree the row sits under (railMailbox),
	// empty for a plain folder or a detached head; the hover card's footer
	// shows it.
	Branch string
	// Working reports a lead at work: a live adapter and a phase other than
	// idle and permission (a permission wait is the lead waiting on the
	// user). The index's working total counts permission waits; the rail
	// does not.
	Working bool
	// BackgroundTasks counts background commands or monitors the harness is
	// still running (taskBadgeCounts); shown on idle rows as "background".
	BackgroundTasks int
	// Subagents counts the running agents the lead itself spawned (level 1),
	// zero without a live adapter.
	Subagents int
	// runningAgents counts every running agent in the lead's snapshot, at
	// any depth (a grandchild a settled direct child started included),
	// zero without a live adapter: the full-idle gate (railSetBusy) reads
	// it, while Subagents keeps the level-1 badge count.
	runningAgents int
	// ExecJobs counts the live exec jobs this daemon runs whose worktree
	// root is the row's Project or holds it (railExecJobs). A job counts on
	// every row of its worktree, not only the session that launched it.
	ExecJobs int
	// OwnExecJobs counts the hosted exec jobs (combined agent + user) this
	// session owns that still run. Unlike ExecJobs they are known by their
	// owning conversation, so they count on this row alone.
	OwnExecJobs int
	// OwnAgentExecJobs counts the agent-origin hosted exec jobs this session
	// owns that still run (feeding SubtreeExecJobs and Hover.OwnExecJobs).
	OwnAgentExecJobs int
	// OwnUserExecJobs counts the user-origin hosted exec jobs this session
	// owns that still run (no descendant rollup).
	OwnUserExecJobs int
	// OwnCronJobs counts this session's active scheduled prompts
	// (OwnCronRecurring + OwnCronOnce, own-session scoped; does not mark the
	// session busy or active).
	OwnCronJobs      int
	OwnCronRecurring int
	OwnCronOnce      int
	// DescendantExecJobs counts recursively owned agent-origin hosted jobs (excluding user jobs).
	DescendantExecJobs int
	// SubtreeExecJobs is the amber rail badge total for agent-origin jobs,
	// excluding worktree-wide and user-origin jobs.
	SubtreeExecJobs int
	// ExecDescendantIDs lets a folded worktree deduplicate listed runner descendants.
	ExecDescendantIDs string
	// Busy reports a live session not yet fully idle, rendered as
	// data-busy="1": the lead works or waits on a permission (an approval
	// or a terminal's prompt), or a ws-known activity remains: a running
	// subagent, a background task, an exec job (ExecJobs, OwnExecJobs), or
	// a busy live child row at any depth. The rail layout sets it once the
	// children are nested (orderTree, railSetBusy). A harness that reports
	// no background task count (taskBadgeCounts clamps its unknown count to
	// zero) is fully idle once its turn ended and none of the rest remains,
	// so such a session may read idle while unseen background work still
	// runs.
	Busy bool
	// Active is Busy by the session's own activity, rendered as
	// data-active="1": everything Busy counts except ExecJobs, which are
	// known only by worktree and so also keep other sessions there busy;
	// the session's own hosted jobs (OwnExecJobs) count. A page notifies a
	// finish only for a busy span that was active at some point, so a
	// session busy only through another one's job never reads as finished.
	Active bool
	// permission is the lead's permission wait, from a present adapter,
	// for any session: a hosted one also has Approval, a terminal one waits
	// on its own prompt. Busy reads it.
	permission bool
	// CountPolicy is the board's open policy and check items.
	CountPolicy int
	// OpenAskIDs is the index's already-read set, exposed as data-asks.
	OpenAskIDs string
	// OpenUnheldAskIDs is OpenAskIDs without daemon-held asks, exposed as
	// data-unheld-asks for rail attention and the companion only when it
	// differs (clients fall back to data-asks when the attribute is absent).
	OpenUnheldAskIDs string
	CountUnheldAcks  int
	OpenAckIDs       string
	// LastTool is the time of the lead's last tool call (epoch ms; 0 when
	// unknown). An ended session's stale snapshot still supplies it.
	LastTool int64
	// LastActive is an archived session's last activity time (epoch ms; 0 when
	// unknown), derived without heartbeat-polluted LastSeen().
	LastActive int64
	// Message is the session's last user message or lead reply, one line;
	// User marks a user message.
	Message string
	User    bool
	// Hosted marks a lead session the daemon spawned and feeds
	// (Registration.Hosted). HasProcess reports a live backend process on a
	// hosted row. SafeStop is self-only and includes native subagents.
	Hosted     bool
	HasProcess bool
	SafeStop   bool
	// TreeStop requires a hold even on a self-safe process.
	TreeStop     bool
	RailSafeStop bool
	Exit         *HostExit
	// Approval is the tool approval a live hosted session waits on, which
	// the dashboard answers; nil when it waits on none.
	Approval *ApprovalWait
	// settingsWorktree is the settings ID of the worktree or plain folder
	// the rail placed the session under (buildRailView), which the settings
	// routes index (settingsTargets); SettingsWorktree reads it.
	settingsWorktree string
	// Failure is the typed failure (a login needed, a model unavailable, a
	// usage limit) that keeps a hosted session from working until a turn
	// succeeds, as its runner reports it (wslive.Host); nil when none.
	Failure *wslive.Notice
	// Starred marks a starred session whose star counts (the rail layout's
	// stars; a child's is inert while it is a child).
	Starred bool
	// SquadLeader marks the elected Squad Leader of its worktree (squad.go);
	// SquadEligible marks a session that could lead it (an active,
	// top-level, ordinary lead in a resolved worktree), so the row menu
	// offers promotion when it does not lead. Both come from the daemon's
	// squad projection snapshot only.
	SquadLeader   bool
	SquadEligible bool
	// WorkflowModeActive, WorkflowModeOverride, and WorkflowModeFallback
	// are copied from the runner's in-memory AgentSessionMeta so the rail
	// row renders a compact override badge only when the session's active
	// mode differs from its workspace default without duplicating fallback.
	WorkflowModeActive   string
	WorkflowModeOverride bool
	WorkflowModeFallback bool
	// The tree, as the rail layout sets it (orderRailView). Group is the
	// path of the worktree group the session belongs to (its worktree, or
	// a plain-folder workspace). Children are a live top-level row's live
	// children in their order, rendered under it; Child marks such a row,
	// and BranchTag names its worktree (its branch, else its folder) when
	// that differs from its parent's. StarHidden marks a stored child of a
	// live parent (an ended one too, in the ended fold): its star is inert,
	// so the row shows none. HasChildren marks a stored parent of a live or
	// an ended child, which can never become a child. KidApprovals and
	// KidWorking roll the children's approval waits and work up onto the
	// parent, shown while the page collapses it. KidBusy counts the
	// descendants at work (railKidBusy). KidRunning and KidIdle partition
	// direct attached sessions. KidSubagents totals descendant sessions and
	// their running snapshot agents; these tokens stay visible when collapsed.
	Group        string
	Children     []RailRow
	Child        bool
	BranchTag    string
	StarHidden   bool
	HasChildren  bool
	KidApprovals int
	KidWorking   bool
	KidBusy      int
	KidRunning   int
	KidIdle      int
	KidSubagents int
	// Revive is how the dashboard brings an ended session back, on a daemon
	// that hosts lead sessions: ReviveReopen for a closed hosted session,
	// ReviveTakeover for a session a terminal harness ran, empty when it
	// offers neither (a live session, a plain-folder session, a harness the
	// daemon does not host, or a session retired by Move). ReviveBlocked names
	// why the entry is shown disabled (ReviveNoSession), empty when it is not.
	Revive, ReviveBlocked string
	// Retired marks a hosted lead a session Move permanently retired (from the
	// authoritative AgentSessionMeta overlay or Registration.RetiredNonRecoverable).
	Retired bool
	// Archived marks an open hosted lead the user archived (the dashboard's
	// visibility sidecar, SessionArchived): it is drawn asleep in the
	// worktree's archived fold, never live, and offers unarchive instead of
	// archive. DeleteAt is the registry prune time displayed for a deleted
	// session (epoch ms), using its last sighting and RegistryRetention.
	Archived bool
	DeleteAt int64
	// ActStage is the working row's short fixed stage caption key, shown in
	// the first line's middle slot (.ract): one of the RailAct* values, or
	// empty when the lead does not work or waits on an approval. It never
	// carries a duration or a tool argument (railActStage).
	ActStage string
	// Compacting marks a live, hosted, non-archived session whose runner is
	// compacting it (AgentSessionMeta.Compacting, RAM only). A retire-first
	// rotation stops the harness for the summarizer window, so the
	// registration then reads stopped; while Compacting the row is drawn
	// working and compacting, never stopped (no Exit, Stopped false).
	Compacting bool
	// MigrationStatus and its companions project one bounded RAM-only
	// session migration job onto this row: the pre-registration destination
	// sibling row or an existing destination/Move source. Empty when the
	// row has no migration state. The template exposes them as keyed
	// data-migration-* attributes for the page script.
	MigrationStatus      string
	MigrationJobID       string
	MigrationSource      string
	MigrationDestination string
	MigrationMode        SessionMigrationMode
	MigrationKey         string
	MigrationFallback    bool
	MigrationActive      bool
	MigrationForSource   bool
	// MigrationReserved marks the presentation-only pre-registration
	// destination sibling row for a reserved reply ID that is not indexed yet.
	// The row stays visible on the physical rail but is not a live session:
	// layout, hiring, roster, virtual-group eligibility, and virtual-group
	// projection must not treat it as one.
	MigrationReserved bool
	// Virtual projection fields: origin folder/path/branch for the 2-line
	// virtual origin row, whether the live admitted top-level root is
	// assignable, and its stored virtual group ID when assigned.
	VirtualGroup    string
	VirtualEligible bool
	OriginFolder    string
	OriginPath      string
	OriginBranch    string
	OriginTooltip   string
}

// The rail row's stage captions (RailRow.ActStage), in precedence order.
const (
	RailActCompacting = "compacting"
	RailActTool       = "tool"
	RailActSubagent   = "subagent"
	RailActReply      = "reply"
	RailActWorking    = "working"
)

const (
	// ReviveReopen and ReviveTakeover are RailRow.Revive's values; each is
	// the agent route the entry posts to (/agents/<id>/<value>).
	ReviveReopen   = "reopen"
	ReviveTakeover = "takeover"
	// ReviveNoSession blocks a takeover of a session whose record names no
	// harness conversation: its harness never reported one.
	ReviveNoSession = "nosession"
)

// HostExit is the recorded outcome of a stopped hosted harness.
type HostExit struct {
	HasCode, HasSignal bool
	Code, Signal       int
	Reason, StoppedAt  string
}

func hostExit(reg Registration) *HostExit {
	if !reg.Hosted || !reg.HostStopped {
		return nil
	}
	exit := &HostExit{Reason: reg.HostExitReason, StoppedAt: reg.HostStoppedAt}
	if reg.HostExitCode != nil {
		exit.HasCode = true
		exit.Code = *reg.HostExitCode
	}
	if reg.HostExitSignal != nil {
		exit.HasSignal = true
		exit.Signal = *reg.HostExitSignal
	}
	return exit
}

// railRevive is how an ended session comes back (RailRow.Revive). Whether
// a terminal session's harness has exited is asked when the entry is used:
// the route refuses a takeover while it may run. A Move-retired session never
// revives.
func railRevive(in railInput) (revive, blocked string) {
	return railReviveWith(in, railInputRetired(in))
}

func railInputRetired(in railInput) bool {
	if in.Retired || in.Session.Registration.RetiredNonRecoverable {
		return true
	}
	if in.AgentMeta != nil {
		if meta, found := in.AgentMeta.SessionMeta(in.Session.Registration.ReplyID); found && meta.RetiredNonRecoverable {
			return true
		}
	}
	return false
}

func railReviveWith(in railInput, retired bool) (revive, blocked string) {
	reg := in.Session.Registration
	switch {
	case !in.CanRevive || reg.Agent || retired:
		return "", ""
	case reg.Hosted:
		if reg.EndedAt == "" {
			return "", ""
		}
		return ReviveReopen, ""
	case in.Repo == "" || !in.Harnesses.terminalTakeover(reg.Harness):
		// A lead key lives at a git root, and the daemon takes over only the
		// harnesses that declare it (HarnessTraits.TerminalTakeover).
		return "", ""
	case !in.Session.Resumable:
		return ReviveTakeover, ReviveNoSession
	}
	return ReviveTakeover, ""
}

// ApprovalWait is the tool approval a hosted session waits on, as a row
// shows it: the tool and its arguments, one line.
type ApprovalWait struct {
	Tool, Args string
}

// approvalWait is the approval a hosted session waits on: its lead's
// permission wait, as a present adapter reports it. Any other session's
// permission wait is answered in its terminal, and is none here.
func approvalWait(reg Registration, snap *wslive.Snapshot) *ApprovalWait {
	if !reg.Hosted || snap.Lead.Phase != wslive.PhasePermission {
		return nil
	}
	wait := &ApprovalWait{}
	if p := snap.Lead.Permission; p != nil {
		wait.Tool, wait.Args = p.ToolName, p.ArgsPreview
	}
	return wait
}

func railRetainsHistory(in railInput) bool {
	reg := in.Session.Registration
	if !retainsPiHistory(reg.Harness) {
		return false
	}
	if reg.Hosted || reg.Agent {
		return true
	}
	// A terminal handoff clears Hosted but keeps the runner's history record.
	if in.AgentMeta == nil {
		return false
	}
	meta, found := in.AgentMeta.SessionMeta(reg.ReplyID)
	return found && retainsPiHistory(meta.Backend)
}

// railRow is one session's row.
func railRow(in railInput, live bool, now time.Time) RailRow {
	reg := in.Session.Registration
	lifecycle := DeriveSessionLifecycle(reg, in.Session.Hidden, now)
	archived := lifecycle == SessionArchived
	live = live && !archived && lifecycle != SessionPendingDeletion
	// One in-memory runner lookup serves the compacting state, the safe-stop
	// state, the archived last-active time, and the hover's configured model.
	var meta AgentSessionMeta
	var metaFound bool
	if in.AgentMeta != nil {
		meta, metaFound = in.AgentMeta.SessionMeta(reg.ReplyID)
	}
	retired := in.Retired || reg.RetiredNonRecoverable || (metaFound && meta.RetiredNonRecoverable)
	in.Retired = retired
	compacting := sessionCompacting(reg, lifecycle, live, metaFound && meta.Compacting)
	var exit *HostExit
	if !compacting {
		exit = hostExit(reg)
	}
	row := RailRow{
		ReplyID:            reg.ReplyID,
		Label:              in.Session.Label,
		Project:            reg.Project,
		Harness:            reg.Harness,
		Live:               live,
		Lifecycle:          lifecycle,
		Archived:           archived,
		Retired:            retired,
		CountPolicy:        in.Session.CountPolicy,
		OpenAskIDs:         strings.TrimSpace(in.Session.OpenAskIDs + " " + in.Session.OpenAckIDs),
		OpenUnheldAskIDs:   strings.TrimSpace(in.Session.OpenUnheldAskIDs + " " + in.Session.OpenAckIDs),
		CountUnheldAcks:    in.Session.CountUnheldAcks,
		Message:            in.Message.Text,
		User:               in.Message.User,
		Hosted:             reg.Hosted,
		Exit:               exit,
		Compacting:         compacting,
		Hover:              sessionHover(reg, in.Snapshot, live, compacting, now),
		ExecJobs:           in.ExecJobs,
		OwnExecJobs:        in.OwnExecJobs,
		OwnAgentExecJobs:   in.OwnAgentExecJobs,
		OwnUserExecJobs:    in.OwnUserExecJobs,
		OwnCronJobs:        in.OwnCronRecurring + in.OwnCronOnce,
		OwnCronRecurring:   in.OwnCronRecurring,
		OwnCronOnce:        in.OwnCronOnce,
		DescendantExecJobs: in.DescendantExecJobs,
		SubtreeExecJobs:    in.OwnAgentExecJobs + in.DescendantExecJobs,
		ExecDescendantIDs:  in.ExecDescendantIDs,
	}
	row.Hover.OpenAsks = row.CountRailOpen()
	if !live {
		row.Revive, row.ReviveBlocked = railReviveWith(in, retired)
	}
	if lifecycle == SessionPendingDeletion && !railRetainsHistory(in) {
		if in.ExpiryBasisAt > 0 {
			row.DeleteAt = railRowDeleteAt(in.ExpiryBasisAt, in.Retention)
		} else if seen := reg.LastSeen(); !seen.IsZero() {
			row.DeleteAt = railRowDeleteAt(seen.UnixMilli(), in.Retention)
		}
	}
	runningNativeAgents := 0
	snap := in.Snapshot
	if snap != nil {
		row.LastTool = lastToolAt(snap.Lead)
		leadActive := row.Exit == nil && (compacting || lifecycle != SessionStopped)
		if leadActive && adapterPresent(snap, now) {
			row.Working = leadWorking(snap.Lead.Phase)
			row.permission = snap.Lead.Phase == wslive.PhasePermission
			if live {
				row.Approval = approvalWait(reg, snap)
			}
			if snap.Host != nil {
				row.Failure = snap.Host.Failure
			}
		}
		if (leadActive || (lifecycle == SessionStopped && !compacting)) && adapterPresent(snap, now) {
			row.Subagents = levelOneRunning(snap.Agents)
			for _, a := range snap.Agents {
				if activeChild(a) {
					row.runningAgents++
					if wslive.NativeAgentID(a.ID) {
						runningNativeAgents++
					}
				}
			}
			bg, mon := taskBadgeCounts(snap)
			row.BackgroundTasks = bg + mon
		}
	}
	if compacting {
		// The runner's RAM state is authoritative while the snapshot lags.
		row.Working = true
	}
	if metaFound {
		row.TierBundle, row.TierBundleTier = meta.TierBundle, meta.TierBundleTier
		row.Badge = resolveTierBadge(row.TierBundle, row.TierBundleTier, row.Harness, in.Badges)
		if reg.Hosted && !meta.Closed {
			row.WorkflowModeActive = meta.WorkflowModeActive
			row.WorkflowModeOverride = meta.WorkflowModeOverride
			row.WorkflowModeFallback = meta.WorkflowModeFallback
		}
	}
	if reg.Hosted && live {
		if in.AgentMeta != nil {
			if metaFound {
				row.HasProcess = meta.HasProcess
				row.SafeStop = meta.SafeStop
			}
		} else if !reg.HostStopped {
			// Conservative fallback when no AgentSessionMetaHost is wired (e.g.
			// lightweight dashboard fixtures): treat an active hosted row as
			// having a process, never assuming safe-stop without holder proof.
			row.HasProcess = true
		}
		if row.SafeStop && (!row.HasProcess || runningNativeAgents > 0 || row.Working || row.permission || row.Approval != nil || row.BackgroundTasks > 0) {
			row.SafeStop = false
		}
	}
	// TreeStop projects the in-memory live subtree (descendant processes,
	// pending spawns, agent-origin exec jobs); the runner's HasLiveTree covers
	// the first two, and SubtreeExecJobs keeps lightweight fixtures honest.
	// RailSafeStop narrows the rail's 1-click moon to self-safe rows with no
	// live tree without changing self-only SafeStop.
	row.TreeStop = (metaFound && meta.HasLiveTree) || row.SubtreeExecJobs > 0
	row.RailSafeStop = row.SafeStop && !row.TreeStop
	if archived {
		var metaAt int64
		if metaFound {
			metaAt = parseRailTimeMs(meta.LastActiveAt)
		}
		row.LastActive = railArchivedLastActive(reg, row.LastTool, in.Message.LastAt, metaAt)
	}
	if !metaFound {
		meta = AgentSessionMeta{}
	}
	railRowHover(&row, in, snap, meta.Model, meta.Effort, now)
	row.ActStage = railActStage(row, snap)
	return row
}

// railActStage is the working row's stage caption (RailRow.ActStage), from
// the snapshot and hover activity already derived: compaction first (it
// overrides the lead's phase, as wslive does), then a running or prepared
// tool, a running level-one child, a reply being written, else plain work.
// Empty for a row that does not work or waits on an approval, so it never
// sits beside the approval or background chip.
func railActStage(row RailRow, snap *wslive.Snapshot) string {
	if !row.Working || row.Approval != nil {
		return ""
	}
	if row.Compacting {
		return RailActCompacting
	}
	var phase, kind string
	if snap != nil {
		phase = snap.Lead.Phase
	}
	if act := row.Hover.Act; act != nil {
		kind = act.Kind
	}
	switch {
	case phase == wslive.PhaseCompacting || kind == ActCompacting:
		return RailActCompacting
	case kind == ActTool || kind == ActToolPrep || phase == wslive.PhaseTool:
		return RailActTool
	case kind == ActChild:
		return RailActSubagent
	case kind == ActReply || phase == wslive.PhaseReplying:
		return RailActReply
	}
	return RailActWorking
}

// railRowHover completes the row's hover card from memory only: the display
// model by precedence (hoverModel), the live activity and counts, and the
// last exchange. The configured model is the runner's in-memory record
// (AgentSessionMeta), a display fallback only.
func railRowHover(row *RailRow, in railInput, snap *wslive.Snapshot, cfgModel, cfgEffort string, now time.Time) {
	h := &row.Hover
	h.Execs = row.SubtreeExecJobs
	h.OwnExecJobs, h.DescendantExecJobs = row.OwnAgentExecJobs, row.DescendantExecJobs
	h.OwnUserExecJobs = row.OwnUserExecJobs
	h.OwnCronJobs, h.OwnCronRecurring, h.OwnCronOnce = row.OwnCronJobs, row.OwnCronRecurring, row.OwnCronOnce
	h.Model, h.ModelSource, h.Effort, h.EffortConfigured = hoverModel(snap, cfgModel, cfgEffort)
	if !h.Stale && snap != nil && row.Exit == nil && (row.Compacting || row.Lifecycle != SessionStopped) && adapterPresent(snap, now) {
		h.Children = row.Subagents
		h.Act = hoverActivity(snap, row.OwnExecJobs)
	}
	if row.Compacting && h.Act == nil {
		// The snapshot may not show the phase yet; the runner's state does.
		h.Act = &railActivity{Kind: ActCompacting}
	}
	h.hoverExchange(in.Message, snap)
	h.LastAt = max(row.LastTool, in.Message.LastAt)
}

// railArchivedLastActive computes an archived row's last-active timestamp
// (epoch ms) without using heartbeat-polluted Registration.LastSeen():
//  1. max(LastTool, ring LastAt, AgentSessionMeta.LastActiveAt as metaAt)
//  2. Registration.HostStoppedAt
//  3. Registration.RegisteredAt
func railArchivedLastActive(reg Registration, lastTool, ringLastAt, metaAt int64) int64 {
	if activity := max(lastTool, ringLastAt, metaAt); activity > 0 {
		return activity
	}
	if stopped := parseRailTimeMs(reg.HostStoppedAt); stopped > 0 {
		return stopped
	}
	return parseRailTimeMs(reg.RegisteredAt)
}

func parseRailTimeMs(s string) int64 {
	if s == "" {
		return 0
	}
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

// MailboxRef is the tag the row's copy button copies: for a session in a
// listed worktree, the very tag the head's name copies.
func (r RailRow) MailboxRef() string { return mailboxRef(r.MailboxOpen, r.Label) }

// railMailbox sets each row's copy tag from the worktree it sits under:
// root is that worktree's top level, branch its branch unless detached. A
// plain folder passes neither, as the head's name copies no root or branch
// outside a repository.
func railMailbox(rows []RailRow, root, branch string) {
	for i := range rows {
		r := &rows[i]
		r.MailboxOpen = mailboxOpen(r.ReplyID, r.Project, root, branch, r.Harness)
		r.Branch = branch
	}
}

// InSessionList reports a row that keeps its normal order and nesting.
// Heartbeat liveness is tracked separately for the live counters and controls.
func (r RailRow) InSessionList() bool {
	return r.Live || r.Lifecycle == SessionActiveOn || r.Lifecycle == SessionAsleep || r.Lifecycle == SessionStopped
}

// Stopped reports a row drawn with a muted title and harness icon; never
// while the session compacts (RailRow.Compacting).
func (r RailRow) Stopped() bool {
	if r.Compacting {
		return false
	}
	return r.Archived || r.Lifecycle == SessionAsleep || r.Lifecycle == SessionStopped
}

// LiveWork reports whether a rail row carries genuinely live work that must
// not be masked by a SessionStopped label. It is evaluated at render time,
// after orderTree and railSetBusy have populated Active and child rollups:
// Active on a stopped row already covers Subagents, runningAgents,
// BackgroundTasks, OwnExecJobs, and any active attached child.
func (r RailRow) LiveWork() bool {
	return r.Active || r.SubtreeExecJobs > 0 || r.KidBusy > 0 || r.KidRunning > 0
}

// StoppedLabel reports whether a rail row should render the "stopped" status
// label. Compaction and live work both take precedence over SessionStopped.
func (r RailRow) StoppedLabel() bool {
	return r.Lifecycle == SessionStopped && !r.Compacting && !r.LiveWork()
}

// railLiveForBusy reports whether railSetBusy propagates activity onto r: a
// live row, or a SessionStopped row whose live subagents, background tasks,
// own exec jobs, or live children must keep it active or busy.
func (r RailRow) railLiveForBusy() bool {
	return r.Live || r.Lifecycle == SessionStopped
}

// leadWorking reports a phase in which the lead works: anything but idle
// (or none) and a permission wait.
func leadWorking(phase string) bool {
	return phase != "" && phase != wslive.PhaseIdle && phase != wslive.PhasePermission
}

// lastToolAt is the time of the lead's last tool call: over its batches
// that called a tool, the running call's start, else a finished batch's end
// (its start when no end is known). A message still generating is no call.
func lastToolAt(lead wslive.Lead) int64 {
	var last int64
	for _, b := range lead.Batches {
		var t int64
		switch {
		case b.Running != nil:
			t = b.Running.StartedAt
			if t == 0 {
				t = b.StartedAt
			}
		case b.Generating != nil || b.CallCount == 0:
			continue
		default:
			t = b.EndedAt
			if t == 0 {
				t = b.StartedAt
			}
		}
		last = max(last, t)
	}
	return last
}

// levelOneRunning counts the running agents the lead spawned itself. Both
// adapters (Claude and Pi) send a lead-spawned agent without a parent id, so
// that is level 1; an agent whose parent left the list (retention keeps
// every running agent, so only a malformed snapshot does this) counts as
// level 1 too, as subagentCounts counts it.
func levelOneRunning(agents []wslive.Agent) int {
	return subagentCounts("", agents, sessionLookup{}, time.Time{}).Direct
}

// CountRailOpen includes pending acknowledgements only on the session rail.
func (r RailRow) CountRailOpen() int { return r.CountPolicy + r.CountUnheldAcks }

// railRowDisplayLabel applies the hot rail row label precedence: explicit
// display label when present, otherwise replyID.
func railRowDisplayLabel(label, replyID string) string {
	if label != "" {
		return label
	}
	return replyID
}

// railRowDeleteAt computes the Unix ms deletion countdown deadline from an
// expiry basis timestamp and retention duration.
func railRowDeleteAt(expiryBasisAt int64, retention time.Duration) int64 {
	if expiryBasisAt <= 0 {
		return 0
	}
	if retention <= 0 {
		retention = RegistryRetention
	}
	return time.UnixMilli(expiryBasisAt).Add(retention).UnixMilli()
}
