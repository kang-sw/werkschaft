// Session view projection builds live agent and page state.

package wsdashboard

import (
	"html/template"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// subagentCounts counts the running agents of self's snapshot agents by
// depth: one whose parent is in the list is Deep, any other Direct (so the
// running child of an evicted parent counts as Direct; the sum stays right,
// since retention keeps every running agent). A running agent whose
// ReplyID lookup resolves to a session with a live adapter adds that
// session's running agents, at every depth and through its own delegates,
// to Deep; a session already counted (self included) is not counted again.
func subagentCounts(self string, agents []wslive.Agent, lookup sessionLookup, now time.Time) SubagentCount {
	c, _ := subagentProjection(self, agents, lookup, now)
	return c
}

// subagentProjection keeps the compact roster and its badge counts in lockstep.
func subagentProjection(self string, agents []wslive.Agent, lookup sessionLookup, now time.Time) (SubagentCount, []AgentNode) {
	var c SubagentCount
	var rows []AgentNode
	visited := map[string]bool{self: true}
	var linked func(agents []wslive.Agent)
	linked = func(agents []wslive.Agent) {
		for _, a := range agents {
			if !activeChild(a) || a.ReplyID == "" || visited[a.ReplyID] {
				continue
			}
			visited[a.ReplyID] = true
			if _, ok := lookup.get(a.ReplyID); !ok {
				continue
			}
			if snap := lookup.snap(a.ReplyID); adapterPresent(snap, now) {
				for _, b := range snap.Agents {
					if activeChild(b) {
						c.Deep++
						rows = append(rows, AgentNode{Agent: b})
					}
				}
				linked(snap.Agents)
			}
		}
	}
	known := map[string]bool{}
	for _, a := range agents {
		known[a.ID] = true
	}
	for _, a := range agents {
		if !activeChild(a) {
			continue
		}
		rows = append(rows, AgentNode{Agent: a})
		if a.ParentID != "" && a.ParentID != a.ID && known[a.ParentID] {
			c.Deep++
		} else {
			c.Direct++
		}
	}
	linked(agents)
	return c, rows
}

type messageActions struct {
	Kind      string
	Truncated bool
}

// ConvEntry is one conversation ring entry as the page shows it.
type ConvEntry struct {
	wslive.RingEntry
	// BoardTargets is render-only attribution from the current in-memory board.
	BoardTargets      BoardTargetResolver
	ResolveReferences func(string) wswhiteboard.ReferenceLookup
	References        wswhiteboard.ReferenceLookup
	SystemEntries     SystemEntryResolver
	PanelPriors       PanelPriorResolver
	// Key is the ring entry's file name, the element key the page keeps an
	// expanded mail line open by.
	Key string
	// At is the entry's time (epoch ms), and AtRFC its UTC RFC3339Nano form.
	At    int64
	AtRFC string
	// TurnStartRFC estimates the turn start from the reserved ring stamp and duration.
	TurnStartRFC string
	// UserBlocks keeps per-envelope bubbles under one stable ring/stream key.
	// EnvelopeAt is the original offset-bearing timestamp of one such bubble.
	UserBlocks []ConvEntry
	EnvelopeAt string
	// DeliveredStamps and StampsOnly are display-only projections of retained text.
	DeliveredStamps []deliveredStamp
	StampsOnly      bool
	// DeliveredSystems is derived from complete producer text, with no runtime authority.
	DeliveredSystems []deliveredSystem
	SystemOnly       bool
	// VoiceInput marks a user message that carried a leading <ws:voice-input .../> tag.
	VoiceInput bool
	// ReplySegments are the lead reply bubbles rendered on an entry-cache
	// miss, with inline HTML sanitized.
	ReplySegments []template.HTML
	// Images are a user message's attached images, taken out of its text.
	Images []AttachmentView
	// TextRefs are a user message's inline <textref> blocks, taken out of its text.
	TextRefs []TextRefView
	// TextFiles are a user message's file-backed <textfile> blocks, taken out of its text.
	TextFiles []TextFileView
	BinFiles  []BinFileView
	// Content keeps grouped source/memo/image display in message order;
	// nil retains the legacy Text rendering path.
	Content []SelectionContentPart
	// Answers are the lines of the answer block a user message starts with,
	// taken out of its text; the bubble shows them as capsules.
	Answers []wsinbox.AnswerLine
	// Mentions are the mention elements after that block (or opening the
	// message), taken out of its text and shown as capsules after the
	// answer capsules.
	Mentions      []wsinbox.Mention
	CloseRequests []wsinbox.CloseRequest
	// Picks and Consoles are the web card's pick and console elements after
	// the mentions, taken out of its text and shown as capsules after them.
	Picks    []wsinbox.Pick
	Consoles []wsinbox.Console
	// Rendered is the entry's whole element, from the entry cache.
	Rendered template.HTML
	// Body is a mail line's full message from the mailbox history; HasBody
	// is false once the message has left that ring, and the line then shows
	// only its first line.
	Body    string
	HasBody bool
	// MailWakeSuppressed leaves only a hidden keyed marker when this mail is
	// shown at its associated wake or nudge run. Keeping the key preserves cursors.
	MailWakeSuppressed bool
	// WhiteboardContinuation and WhiteboardContinues are provisional visual seams.
	// The viewer reconciles local dates and mounted residency boundaries.
	WhiteboardContinuation bool
	WhiteboardContinues    bool
	// BoardNudgeMails holds each raw envelope once on the first row of a
	// collapsed run. Ring text and all absorbed entry keys remain unchanged.
	BoardNudgeMails []string
	// BoardNudgeBytes is the summed payload byte count across a collapsed
	// board-nudge run, preserving pre-truncation BodyBytes of each absorbed row.
	BoardNudgeBytes int
	MailboxCtx      mailboxContext
	// PeerReplyID links a mail line's peer to its page when PeerLinked.
	PeerReplyID string
	PeerLinked  bool
	// PeerLabel is the display label of a served peer the line names by its
	// id: address, shown in place of Peer (which stays the tooltip); empty
	// when the peer has none, is not served, or is a named address.
	PeerLabel             string
	suppressPeerLeadBadge bool
	// Lang is the language the entry renders in; the entry cache keys on it.
	Lang string
	// ExecNotice is set when a background_exit wake or a legacy user entry
	// parses strictly as a hosted ws/exec completion or user-stop notice.
	ExecNotice *ExecNoticeView
	TurnTok    int64
	TurnTokEst bool
	DoAnchors  map[string]string
	// Fragment facts are page-only and computed before applying render windows.
	DoFrags map[string]*doFragment
	DoOuter map[string]string
}

func (e ConvEntry) ReplyActions(last bool) messageActions {
	return messageActions{Kind: e.Kind, Truncated: last && e.Truncated}
}

// WhiteboardChanges decodes only the supported carrier; values remain plain
// strings for html/template to escape, never markdown or panel HTML.
func (e ConvEntry) WhiteboardChanges() []wswhiteboard.Effect {
	effects, _ := wslive.DecodeWhiteboardEffects(e.RingEntry)
	return effects
}

func (e ConvEntry) WhiteboardFallback() string {
	return wslive.WhiteboardEffectsFallback(e.RingEntry)
}

// pageInputs is what buildSessionView reads.
type pageInputs struct {
	streamingReplies streamingReplyContext
	CanSteer         *bool
	TierBundle       string
	TierBundleTier   string
	Badges           tierBadgeMap
	Session          Session
	Page             PageContent
	// Snapshot is the session's live snapshot; nil when it has none.
	Snapshot *wslive.Snapshot
	Ring     []wslive.RingRecord
	// Held, Claimed, and Drained are the session's board-answer inbox: the
	// messages sent from the page and not yet received, staged runner claims
	// awaiting confirmed delivery, and the newest received ones.
	Held, Claimed, Drained []wsinbox.Record
	// AttachDir is the session's absolute inbox attachments directory: an
	// image path inside it shows as a thumbnail.
	AttachDir string
	Now       time.Time
	Version   string
	// HandedOff reports that the session's agent record is a lead's that
	// was handed to a terminal.
	HandedOff bool
	// IsChild marks a spawned worker or card-bound subordinate session.
	IsChild                                   bool
	ChildCloseKnown, ChildClosed, ChildActive bool
	// WhiteboardCapable reports a lead conversation, the only session with an
	// <ws-ambient> path (wsagent resolveAmbient).
	WhiteboardCapable bool
	// WhiteboardOnly is the lead's sticky whiteboard-only state from agent metadata.
	WhiteboardOnly bool
	// WhiteboardOnlyRev is the monotonic in-memory revision of WhiteboardOnly.
	WhiteboardOnlyRev int64
	// PreRouterCapable reports a top-level interactive lead eligible for the
	// per-session user-message pre-router mode.
	PreRouterCapable bool
	// UserMessagePreRouter is the lead's pre-router mode from agent metadata.
	UserMessagePreRouter bool
	// UserMessagePreRouterRev is the monotonic in-memory revision of UserMessagePreRouter.
	UserMessagePreRouterRev int64
	// Model and Effort are the session's configured spawn/selected values.
	Model, Effort string
	// HarnessInstructions is the live process's harness/model instruction status.
	HarnessInstructions *AgentHarnessInstructionsStatus
	// CredentialStale and AuthRefreshQueued project live process credential
	// staleness and queued post-turn refresh from runner RAM only.
	CredentialStale   bool
	AuthRefreshQueued bool
	// Compacting is the runner's in-memory compaction state
	// (AgentSessionMeta.Compacting); SessionView.Compacting gates it.
	Compacting bool
	// WorkflowModeApplied/Effective/Active/Override/Stale/Fallback carry the
	// runner's launch-pin projection (AgentSessionMeta's workflow fields);
	// SessionView copies them for hosted sessions only.
	WorkflowModeApplied   string
	WorkflowModeEffective string
	WorkflowModeActive    string
	WorkflowModeOverride  bool
	WorkflowModeStale     bool
	WorkflowModeFallback  bool
	// Lookup resolves the other sessions this daemon serves that the view
	// names.
	Lookup sessionLookup
	// Parents resolves the session's owners for the head's parent jump; the
	// zero value finds none beyond the registration's own ParentReplyID.
	Parents parentSource
}

// sessionLookup resolves the sessions a page view names: session reads the
// index alone, and snapshot reads a session's live snapshot (nil when it has
// none), so a caller that uses only whether a session is served, or whether
// it has a board, reads no snapshot. The zero value serves none.
type sessionLookup struct {
	session  func(replyID string) (Session, bool)
	snapshot func(replyID string) *wslive.Snapshot
	// observed is needed only by non-compact peer child hovers. Counts and
	// compact peer rows use snapshot, which need not sweep retained history.
	observed func(replyID string) *wslive.Snapshot
	// harnesses declares the registered harnesses' traits (DaemonOptions.Harnesses).
	harnesses HarnessTraitSet
}

// get returns a session this daemon serves.
func (l sessionLookup) get(replyID string) (Session, bool) {
	if l.session == nil {
		return Session{}, false
	}
	return l.session(replyID)
}

// snap returns a served session's live snapshot; nil when it has none.
func (l sessionLookup) snap(replyID string) *wslive.Snapshot {
	if l.snapshot == nil {
		return nil
	}
	return l.snapshot(replyID)
}

func (l sessionLookup) observedSnap(replyID string) *wslive.Snapshot {
	if l.observed != nil {
		return l.observed(replyID)
	}
	return l.snap(replyID)
}

// adapterPresent is wslive.AdapterPresent on an already read snapshot.
func adapterPresent(snap *wslive.Snapshot, now time.Time) bool {
	return snap != nil && snap.Adapter != "" && !snap.Stale(now)
}

// A shared PID cannot establish that a particular child runs. The index
// projects the runner's in-memory heartbeat onto its registration.
func harnessRunning(reg Registration, now time.Time) bool {
	if reg.Hosted {
		if reg.SharedHolderID != "" {
			return !reg.HostStopped && reg.HostPID > 0 && reg.Live(now)
		}
		return !reg.HostStopped && reg.HostPID > 0 && processAlive(reg.HostPID)
	}
	return reg.Live(now)
}

// sessionCompacting gates the runner's compaction state (meta) to a live,
// hosted session that is neither archived nor deleted, as railRow does.
func sessionCompacting(reg Registration, lifecycle SessionLifecycle, live, meta bool) bool {
	return meta && reg.Hosted && live && lifecycle != SessionArchived && lifecycle != SessionPendingDeletion
}

// buildSessionFrameView is the capability projection shared by full views and
// guarded switches. Observed presence does not require sorting model history.
func buildSessionFrameView(in pageInputs) SessionView {
	reg := in.Session.Registration
	v := SessionView{
		Adapter:           adapterPresent(in.Snapshot, in.Now),
		Hosted:            reg.Hosted,
		IsChild:           in.IsChild || reg.ParentReplyID != "",
		WhiteboardCapable: in.WhiteboardCapable && !in.IsChild && reg.ParentReplyID == "",
	}
	if !v.Adapter && !reg.Agent {
		v.SavedConversation = len(in.Ring) > 0 || observedHistoryPresent(in.Snapshot)
	}
	return v
}

func observedHistoryPresent(snap *wslive.Snapshot) bool {
	if snap == nil {
		return false
	}
	if snap.Lead.Observed != nil {
		return true
	}
	for _, observed := range snap.ObservedAgents {
		if observed != nil {
			return true
		}
	}
	for _, agent := range snap.Agents {
		if agent.Observed != nil {
			return true
		}
	}
	return false
}

func buildSessionView(in pageInputs) SessionView {
	reg := in.Session.Registration
	frame := buildSessionFrameView(in)
	streaming := in.streamingReplies
	if !frame.Adapter || in.Snapshot.Lead.Reply == nil {
		streaming.cache.endStreaming(reg.ReplyID)
		streaming.cache = nil
	}
	v := SessionView{
		ReplyID:           reg.ReplyID,
		Parent:            resolveParent(in.Session, in.Parents),
		Label:             in.Session.Label,
		Project:           reg.Project,
		ProjectName:       filepath.Base(reg.Project),
		Harness:           reg.Harness,
		TierBundle:        in.TierBundle,
		TierBundleTier:    in.TierBundleTier,
		Badge:             resolveTierBadge(in.TierBundle, in.TierBundleTier, reg.Harness, in.Badges),
		Live:              reg.Live(in.Now),
		Lifecycle:         DeriveSessionLifecycle(reg, in.Session.Hidden, in.Now),
		ProcessRunning:    harnessRunning(reg, in.Now),
		Adapter:           frame.Adapter,
		Hosted:            frame.Hosted,
		HandedOff:         in.HandedOff && !reg.Hosted && !reg.Live(in.Now),
		IsChild:           frame.IsChild,
		ChildCloseKnown:   in.ChildCloseKnown,
		ChildClosed:       in.ChildClosed,
		ChildActive:       in.ChildActive,
		WhiteboardCapable: frame.WhiteboardCapable,
		SavedConversation: frame.SavedConversation,
		WhiteboardOnly:    in.WhiteboardOnly && in.WhiteboardCapable && !in.IsChild && reg.ParentReplyID == "",
		Model:             in.Model,
		Effort:            in.Effort,
		Version:           in.Version,
		HasBoard:          in.Page.HasBoard,
		Seq:               in.Page.Seq,
		BoardIncarnation:  in.Page.BoardIncarnation,
		BoardItemStates:   in.Page.BoardItemStates,
		CountPolicy:       in.Page.Board.CountPolicy,
		CountAcks:         in.Page.Board.CountAcks,
		Board:             in.Page.Board.Board,
		BoardUnits:        in.Page.BoardUnits,
		BoardProjection:   in.Page.BoardProjection,
		Panels:            in.Page.Board.Panels,
		Mermaid:           in.Page.Board.Mermaid,
		Math:              in.Page.Board.Math,
	}
	v.StagedActionFailures = in.Page.StagedActionFailures
	if v.WhiteboardCapable {
		v.WhiteboardOnlyRev = in.WhiteboardOnlyRev
	}
	preRouterEligible := (in.PreRouterCapable || in.WhiteboardCapable) && !in.IsChild && reg.ParentReplyID == ""
	v.PreRouterCapable = preRouterEligible
	v.UserMessagePreRouter = in.UserMessagePreRouter && preRouterEligible
	if v.PreRouterCapable {
		v.UserMessagePreRouterRev = in.UserMessagePreRouterRev
	}
	v.Compacting = sessionCompacting(reg, v.Lifecycle, v.Live, in.Compacting)
	if reg.Hosted {
		v.WorkflowModeApplied = in.WorkflowModeApplied
		v.WorkflowModeEffective = in.WorkflowModeEffective
		v.WorkflowModeActive = in.WorkflowModeActive
		v.WorkflowModeOverride = in.WorkflowModeOverride
		v.WorkflowModeStale = in.WorkflowModeStale
		v.WorkflowModeFallback = in.WorkflowModeFallback
	}
	v.CredentialStale = in.CredentialStale
	v.AuthRefreshQueued = in.AuthRefreshQueued
	if in.HarnessInstructions != nil {
		v.HarnessInstructions = &AgentHarnessInstructionsStatus{
			State:        in.HarnessInstructions.State,
			Stale:        append([]string(nil), in.HarnessInstructions.Stale...),
			AppliedModel: in.HarnessInstructions.AppliedModel,
		}
	}
	if in.Snapshot != nil {
		v.ActivityAt = in.Snapshot.UpdatedAt
		v.LiveHosted = in.Snapshot.InProcessLive
		if o := in.Snapshot.Lead.Observed; o != nil {
			v.ModelHistory = append(v.ModelHistory, ModelHistoryRow{Observed: o})
			if v.Model == "" {
				v.Model = o.Current.Model
			}
			if v.Effort == "" {
				v.Effort = o.Current.Effort
			}
		}
		histories := map[string]ModelHistoryRow{}
		for id, o := range in.Snapshot.ObservedAgents {
			if o != nil {
				histories[id] = ModelHistoryRow{ID: id, Observed: o}
			}
		}
		for _, a := range in.Snapshot.Agents {
			if a.Observed != nil {
				histories[a.ID] = ModelHistoryRow{ID: a.ID, Label: a.Label, Observed: a.Observed}
			}
		}
		var ids []string
		for id := range histories {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			v.ModelHistory = append(v.ModelHistory, histories[id])
		}
	}
	v.CanEditSettings = v.Hosted && !v.IsChild
	if !v.Adapter {
		// The registry/page source already applies serving eligibility. Do not
		// promote a runner child to a lead, or use stale snapshot activity.
		if v.SavedConversation {
			contacts := resolvedContacts(in.Page.Contacts, reg.ReplyID)
			v.Conversation = conversation(wslive.Lead{}, in.Ring, in.Page.MailBodies, contacts, in.Lookup, pageReplyMarkdown(reg.Project, reg.ReplyID, in.Page, streaming), reg)
			splitUserEntries(v.Conversation.Entries, in.AttachDir, reg.ReplyID)
			v.Conversation.Users = countUserEntries(v.Conversation.Entries)
			attributeBoardNavigation(&v.Conversation, in.Page.BoardTargets, in.Page)
		}
		return v
	}
	lookup := in.Lookup
	v.Lead = leadView(in.Snapshot.Lead)
	if g := v.Lead.Generating; v.LiveHosted && g != nil && v.Lead.LiveAt > 0 {
		v.QuietSince = max(v.Lead.LiveAt, g.PhaseStartedAt)
	}
	v.Band = bandView(in.Snapshot)
	v.Commands = in.Snapshot.Commands
	v.Host = in.Snapshot.Host
	v.Background, v.Monitors = taskBadgeCounts(in.Snapshot)
	if h := in.Snapshot.Host; h != nil {
		v.BgExecCount = max(0, h.BgExecCount)
		v.BgExecSelf = max(0, h.BgExecSelf)
		v.BgExecDesc = max(0, h.BgExecDesc)
	}
	v.Tree.Agents = agentTree(in.Snapshot.Agents, lookup)
	markNativeAgents(v.Tree.Agents, v.Harness, lookup.harnesses)
	for _, a := range in.Snapshot.Agents {
		switch {
		case activeChild(a):
			v.Tree.Running++
		case hudEndUnknown(a, hudNative(a, v.Harness, lookup.harnesses)):
			// Observation ended, outcome unknown: neither done nor failed.
		case a.Status == wslive.StatusFailed:
			v.Tree.Failed++
		default:
			v.Tree.Finished++
		}
	}
	selfBranch := ""
	if in.Snapshot != nil && in.Snapshot.Repo != nil {
		selfBranch = in.Snapshot.Repo.Branch
	}
	decoratePanelTree(v.Tree.Agents, reg.ReplyID, reg.Project, selfBranch, lookup, in.Now)
	v.Tree.DirectRunning, v.Tree.SubRunning = panelRunning(v.Tree.Agents)
	if v.Lead.Permission != nil {
		v.Tree.LeadArgs = shortenPaths(v.Lead.Permission.ArgsPreview, reg.Project)
	} else if v.Lead.Running != nil {
		v.Tree.LeadArgs = shortenPaths(v.Lead.Running.ArgsPreview, reg.Project)
	}
	contacts := resolvedContacts(in.Page.Contacts, reg.ReplyID)
	// Peer leads never repeat the session's own agents, which the panel
	// already lists as cards (RAM only: the snapshot and the session index).
	peerContacts := excludeOwnedPeers(contacts, reg.ReplyID, panelReplyIDs(v.Tree.Agents, in.Snapshot.Agents), lookup)
	v.Tree.Peers = peerGroup(peerContacts, reg.Project, lookup, in.Now)
	v.Conversation = conversation(in.Snapshot.Lead, in.Ring, in.Page.MailBodies, contacts, lookup, pageReplyMarkdown(reg.Project, reg.ReplyID, in.Page, streaming), reg)
	splitUserEntries(v.Conversation.Entries, in.AttachDir, reg.ReplyID)
	v.Conversation.Users = countUserEntries(v.Conversation.Entries)
	v.CanSteer = in.CanSteer == nil || *in.CanSteer
	v.Conversation.Held = heldViewsWithSteer(in.Held, in.AttachDir, reg.ReplyID, v.CanSteer)
	attributeBoardNavigation(&v.Conversation, in.Page.BoardTargets, in.Page)
	heldForMarks := in.Held
	if len(in.Claimed) > 0 {
		heldForMarks = make([]wsinbox.Record, 0, len(in.Claimed)+len(in.Held))
		heldForMarks = append(heldForMarks, in.Claimed...)
		heldForMarks = append(heldForMarks, in.Held...)
	}
	v.Conversation.Sent = sentMarks(in.Drained, heldForMarks, in.Page.Reasked, settledTurnStart(in.Ring))
	v.Tree.Subagents, v.Tree.CompactAgents = subagentProjection(reg.ReplyID, in.Snapshot.Agents, lookup, in.Now)
	v.Tree.HUD = hudProjection(reg.ReplyID, v.Label, v.Harness, reg.Project, selfBranch, in.Snapshot.Agents, len(v.Tree.Peers.Live), lookup, in.Now)
	v.Conversation.Subagents = v.Tree.Subagents
	v.projectTierBadges(in.Badges)
	return v
}

// leadView splits the lead's batches into finished ones and its live row.
func leadView(lead wslive.Lead) LeadView {
	lv := LeadView{Lead: lead}
	lv.Finished, lv.Running, lv.Generating = splitBatches(lead.Batches)
	return lv
}

// splitBatches separates finished batches from the running call and the
// message still generating.
func splitBatches(batches []wslive.BatchView) (finished []wslive.BatchView, running *wslive.RunningView, generating *wslive.GeneratingView) {
	for i := range batches {
		b := batches[i]
		switch {
		case b.Running != nil:
			running = b.Running
		case b.Generating != nil:
			generating = b.Generating
		default:
			finished = append(finished, b)
		}
	}
	return finished, running, generating
}

// agentTree nests the snapshot's flat agent list by parent id, keeping the
// snapshot's order among siblings. An agent whose parent is not in the list
// hangs from the root, so retention never hides a running grandchild.
func agentTree(agents []wslive.Agent, lookup sessionLookup) []AgentNode {
	known := map[string]bool{}
	for _, a := range agents {
		known[a.ID] = true
	}
	children := map[string][]wslive.Agent{}
	var roots []wslive.Agent
	for _, a := range agents {
		if a.ParentID != "" && a.ParentID != a.ID && known[a.ParentID] {
			children[a.ParentID] = append(children[a.ParentID], a)
		} else {
			roots = append(roots, a)
		}
	}
	seen := map[string]bool{}
	var build func(list []wslive.Agent) []AgentNode
	build = func(list []wslive.Agent) []AgentNode {
		var out []AgentNode
		for _, a := range list {
			if seen[a.ID] {
				continue // a parent cycle in a malformed snapshot
			}
			seen[a.ID] = true
			a = endedPiRow(a)
			node := AgentNode{Agent: a}
			node.Finished, node.Running, node.Generating = splitBatches(a.Batches)
			if a.ReplyID != "" {
				if s, ok := lookup.get(a.ReplyID); ok && (s.HasBoard || s.Agent) {
					node.Linked = true
				}
			}
			node.Children = build(children[a.ID])
			out = append(out, node)
		}
		return out
	}
	return build(roots)
}

// markNativeAgents marks the harness's own subagents of a session whose
// harness is ownerHarness (hudNative), at every depth.
func markNativeAgents(nodes []AgentNode, ownerHarness string, set HarnessTraitSet) {
	for i := range nodes {
		nodes[i].Native = hudNative(nodes[i].Agent, ownerHarness, set)
		if nodes[i].Native {
			nodes[i].Linked = false
		}
		markNativeAgents(nodes[i].Children, ownerHarness, set)
	}
}

// resolvedContacts drops the session's own address and orders the rest by
// last exchange, newest first.
func resolvedContacts(contacts []Contact, self string) []Contact {
	out := make([]Contact, 0, len(contacts))
	for _, c := range contacts {
		if c.ReplyID == self || c.Address == wsmailbox.ReplyIDPrefix+self {
			continue
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastExchange.After(out[j].LastExchange) })
	return out
}
