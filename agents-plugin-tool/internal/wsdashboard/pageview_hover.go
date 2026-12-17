package wsdashboard

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// railHover reads only this session's own response evidence. Missing evidence
// never borrows a child's telemetry or a hosted session's requested settings
// as observed: a display fallback carries its own ModelSource.
type railHover struct {
	Band                      BandView
	Phase                     string
	RegisteredAt              int64
	TurnStartedAt, LastTurnMs int64
	Stale                     bool
	Observed                  *wslive.ObservedModel
	Rate, RateAt              int64
	// Model is the header's display model and ModelSource where it came
	// from, in precedence order: ModelObserved (the session's own output
	// evidence, Observed), ModelReported (the harness protocol's current
	// model, wslive.Host.ReportedModel), ModelConfigured (the runner's
	// Record.Model). Only Observed is output identity; the fallbacks are
	// display metadata and never feed usage, pricing, or Observed.
	Model, ModelSource string
	// Effort is the observed reasoning effort, else the configured one
	// (EffortConfigured).
	Effort           string
	EffortConfigured bool
	// Act is what the session is doing now, from live RAM signals only; nil
	// while it is idle, stale, or ended.
	Act *railActivity
	// Children and Execs count the session's running level-one subagents
	// and running agent-origin hosted exec jobs in its subtree, respectively.
	// OwnUserExecJobs counts the session's own running user-origin hosted exec
	// jobs. Exec ownership comes from RAM even when the adapter snapshot is
	// stale.
	Children, Execs                 int
	OwnExecJobs, DescendantExecJobs int
	OwnUserExecJobs                 int
	// OwnCronJobs, OwnCronRecurring, and OwnCronOnce count this session's
	// active scheduled prompts (total, recurring crons, unsettled one-shots)
	// from RAM, independent of adapter staleness.
	OwnCronJobs      int
	OwnCronRecurring int
	OwnCronOnce      int
	// OpenAsks is the board's held-excluded open policy/check count.
	OpenAsks int
	// UserMsg and AgentMsg are the last user message and the last agent
	// reply answering it, one line each; Streaming marks AgentMsg as the
	// reply still being written (Lead.Reply).
	UserMsg, AgentMsg string
	Streaming         bool
	// LastAt is the session's last activity (epoch ms; 0 when unknown): its
	// lead's last tool call or its ring's newest entry, whichever is later.
	LastAt int64
}

// The display model sources (railHover.ModelSource).
const (
	ModelObserved   = "observed"
	ModelReported   = "reported"
	ModelConfigured = "configured"
)

// The activity kinds (railActivity.Kind), in the order the hover ranks them.
const (
	ActPerm       = "perm"
	ActTool       = "tool"
	ActToolPrep   = "toolprep"
	ActChild      = "child"
	ActExec       = "exec"
	ActReply      = "reply"
	ActThinking   = "thinking"
	ActCompacting = "compacting"
)

// railActivity is the hover's "what it is doing now" line: Kind, the tool
// or child it names (Name), a one-line argument preview (Detail), how many
// more run beside it (More), a count (Count, the exec jobs), and when it
// began (Since, epoch ms; 0 when unknown).
type railActivity struct {
	Kind, Name, Detail string
	More, Count        int
	Since              int64
}

// hoverMessageRunes bounds a hover message snippet; the card clamps it to
// two or three lines.
const hoverMessageRunes = 280

// hoverArgsRunes bounds the activity line's argument preview (one chip).
const hoverArgsRunes = 120

// sessionHover reads the hover's live part from the snapshot. compacting is
// RailRow.Compacting: a retire-first compaction stops the harness, so the
// registration's HostStopped does not make the hover stale meanwhile.
func sessionHover(reg Registration, snap *wslive.Snapshot, live, compacting bool, now time.Time) railHover {
	h := railHover{Stale: !live || (reg.HostStopped && !compacting) || snap == nil}
	if at, err := time.Parse(time.RFC3339Nano, reg.RegisteredAt); err == nil {
		h.RegisteredAt = at.UnixMilli()
	}
	if snap == nil {
		return h
	}
	h.Stale = h.Stale || !adapterPresent(snap, now)
	h.Band = bandView(snap)
	h.LastTurnMs = snap.Lead.PreviousTurnMs
	h.Observed = snap.Lead.Observed
	if !h.Stale {
		h.Phase = snap.Lead.Phase
		if compacting {
			// Compaction overrides the lead's phase, as wslive does.
			h.Phase = wslive.PhaseCompacting
		}
		if leadWorking(h.Phase) || h.Phase == wslive.PhasePermission {
			h.TurnStartedAt = snap.Lead.TurnStartedAt
		}
		var rate *wslive.ModelObservation
		if h.TurnStartedAt > 0 && h.Observed != nil && h.Observed.Current.At >= h.TurnStartedAt {
			rate = &h.Observed.Current
		} else if !leadWorking(h.Phase) && h.Phase != wslive.PhasePermission {
			rate = snap.Lead.LastTurnOutput
		}
		if rate != nil && rate.OutputTps != nil && *rate.OutputTps > 0 {
			h.Rate, h.RateAt = max(int64(math.Round(*rate.OutputTps)), 1), rate.At
		} else if h.Observed == nil && snap.Lead.OutputRate != nil && snap.Lead.OutputRate.OutputTps > 0 && snap.Lead.OutputRate.At > 0 {
			h.Rate, h.RateAt = max(int64(math.Round(snap.Lead.OutputRate.OutputTps)), 1), snap.Lead.OutputRate.At
		}
	}
	return h
}

// hoverModel resolves the header's display model: the session's own observed
// output model, else the model its harness protocol reports, else the
// configured one. It only reads; it never writes an observation.
func hoverModel(snap *wslive.Snapshot, configuredModel, configuredEffort string) (model, source, effort string, effortConfigured bool) {
	if snap != nil {
		if o := snap.Lead.Observed; o != nil && strings.TrimSpace(o.Current.Model) != "" {
			model, source, effort = o.Current.Model, ModelObserved, o.Current.Effort
		} else if snap.Host != nil && strings.TrimSpace(snap.Host.ReportedModel) != "" {
			model, source = snap.Host.ReportedModel, ModelReported
		}
	}
	if model == "" && strings.TrimSpace(configuredModel) != "" {
		model, source = configuredModel, ModelConfigured
	}
	if effort == "" && strings.TrimSpace(configuredEffort) != "" {
		effort, effortConfigured = configuredEffort, true
	}
	return model, source, effort, effortConfigured
}

// hoverActivity is what a live session does now, ranked: a pending
// permission, a running tool (or one whose call is still being written), a
// running level-one child, the session's own
// exec jobs, a reply being written, then thinking or compacting. Only the
// snapshot already in memory and the exec count are read; nil when idle.
func hoverActivity(snap *wslive.Snapshot, ownExec int) *railActivity {
	lead := snap.Lead
	if lead.Phase == wslive.PhasePermission {
		a := &railActivity{Kind: ActPerm}
		if p := lead.Permission; p != nil {
			a.Name, a.Detail, a.Since = toolName(p.ToolName), oneLine(p.ArgsPreview, hoverArgsRunes), p.StartedAt
		}
		return a
	}
	var prep *railActivity
	for i := len(lead.Batches) - 1; i >= 0; i-- {
		b := lead.Batches[i]
		if r := b.Running; r != nil {
			return &railActivity{Kind: ActTool, Name: toolName(r.ToolName), Detail: oneLine(r.ArgsPreview, hoverArgsRunes), More: max(r.OthersRunning, 0), Since: r.StartedAt}
		}
		if g := b.Generating; g != nil && prep == nil && g.ToolName != "" {
			prep = &railActivity{Kind: ActToolPrep, Name: toolName(g.ToolName), Since: g.PhaseStartedAt}
		}
	}
	if prep != nil {
		return prep
	}
	if a := hoverChild(snap.Agents); a != nil {
		return a
	}
	if ownExec > 0 {
		return &railActivity{Kind: ActExec, Count: ownExec}
	}
	switch lead.Phase {
	case wslive.PhaseReplying:
		var since int64
		if lead.Reply != nil {
			since = lead.Reply.StartedAt
		}
		return &railActivity{Kind: ActReply, Since: since}
	case wslive.PhaseThinking:
		return &railActivity{Kind: ActThinking, Since: lead.PhaseStartedAt}
	case wslive.PhaseCompacting:
		return &railActivity{Kind: ActCompacting, Since: lead.PhaseStartedAt}
	case wslive.PhaseTool:
		return &railActivity{Kind: ActTool, Since: lead.PhaseStartedAt}
	}
	return nil
}

// hoverChild names the newest running level-one child (its parent is the
// lead, or unknown to this snapshot) and how many more run beside it.
func hoverChild(agents []wslive.Agent) *railActivity {
	// Only a snapshot with nested agents needs the id set.
	var known map[string]bool
	for i := range agents {
		if agents[i].ParentID != "" {
			known = make(map[string]bool, len(agents))
			for _, a := range agents {
				known[a.ID] = true
			}
			break
		}
	}
	var newest *wslive.Agent
	running := 0
	for i := range agents {
		a := &agents[i]
		if !activeChild(*a) || (a.ParentID != "" && a.ParentID != a.ID && known[a.ParentID]) {
			continue
		}
		running++
		if newest == nil || a.StartedAt > newest.StartedAt {
			newest = a
		}
	}
	if newest == nil {
		return nil
	}
	name := newest.Label
	if name == "" {
		name = shortID(newest.ID)
	}
	return &railActivity{Kind: ActChild, Name: oneLine(name, railMessageRunes), More: running - 1, Since: newest.StartedAt}
}

// hoverExchange fills the last user message and the agent reply to it: a
// reply still streaming (Lead.Reply) while the lead replies, else the ring's
// last reply when it came after that user message.
func (h *railHover) hoverExchange(msg railMessage, snap *wslive.Snapshot) {
	h.UserMsg = msg.UserText
	if !msg.AgentBeforeUser {
		h.AgentMsg = msg.AgentText
	}
	if h.Stale || snap == nil || snap.Lead.Phase != wslive.PhaseReplying || snap.Lead.Reply == nil {
		return
	}
	if text := oneLine(wswhiteboard.StripReplySplitTags(replyHead(snap.Lead.Reply.Text)), hoverMessageRunes); text != "" {
		h.AgentMsg, h.Streaming = text, true
	}
}

// replyHead cuts a streaming reply to a rune-safe prefix generous enough for
// the snippet (whitespace and split tags included), so a long reply is not
// scanned in full on every rail render.
func replyHead(text string) string {
	const limit = 8 * hoverMessageRunes
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
