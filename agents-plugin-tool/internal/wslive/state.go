package wslive

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Event kinds an adapter sends.
const (
	// KindReset clears the lead and the tree: an adapter sends it when it
	// starts, so state from an earlier host process never lingers.
	KindReset = "reset"
	// KindTurnStart and KindTurnEnd bound a lead turn. turn_end writes the
	// turn summary to the ring.
	KindTurnStart = "turn_start"
	KindTurnEnd   = "turn_end"
	// KindAgent updates the lead (no agentId) or one subagent: its batches,
	// caption, and, for a subagent, its parent, label, delegate session key,
	// status, and telemetry (model, effort, context tokens, output rate).
	KindAgent = "agent"
	// KindPermission sets or (clear) ends a permission wait.
	KindPermission = "permission"
	// KindReply carries the lead's reply text so far; final moves it to the
	// ring.
	KindReply = "reply"
	// KindUser is a finished user message for the ring.
	KindUser = "user"
	// KindStatus replaces the session's usage figures (context, limits,
	// cost); a part it omits is shown as unknown. reset clears them too.
	KindStatus = "status"
	// KindCompact marks a main-conversation compaction: phase start shows
	// the lead compacting, and end or failed settles it into a ring entry.
	KindCompact          = "compact"
	KindPermissionDenied = "permission_denied"
	// KindCommands replaces the slash commands the session's adapter can
	// run for the page (Commands); an empty list clears them, and so does
	// reset, so an adapter re-sends its list after a reset.
	KindCommands = "commands"
	// KindCommand is a slash command the adapter ran from a page command
	// entry: Command its typed line, Text the output it showed as text
	// (empty when it showed none). It writes a command ring entry.
	KindCommand = "command"
	// KindWake names an observable notification delivered to the lead.
	KindWake = "wake"
)

// Compaction phases a compact event carries.
const (
	CompactStart  = "start"
	CompactEnd    = "end"
	CompactFailed = "failed"
)

// Compaction triggers: the host's own threshold or overflow compaction, or
// one a person (or a command acting for one) asked for.
const (
	TriggerAuto   = "auto"
	TriggerManual = "manual"
)

// Compaction origins a hosted agent row names for its latest completed
// compaction: ws's own threshold request, a request a user or lead made
// through ws, or the harness compacting on its own.
const (
	CompactOriginAuto   = "auto"
	CompactOriginManual = "manual"
	CompactOriginNative = "native"
)

// MaxCompactions bounds a row's reported compaction count.
const MaxCompactions = 1_000_000

// OptionalKinds are the event kinds an older ws-mcp refuses: the intake
// result names them in an "accepts:" line, and an adapter sends one only
// while the latest result it received names it.
var OptionalKinds = []string{KindStatus, KindCompact, KindCommands, KindCommand, KindWake}

// Event is one adapter event. Clocks are epoch milliseconds; an absent At
// is the intake time.
type Event struct {
	PermissionDenial *PermissionDenial `json:"permission_denial,omitempty"`
	Kind             string            `json:"kind"`
	At               int64             `json:"at,omitempty"`
	// AgentID selects a subagent by its native agent id; empty is the lead.
	AgentID  string `json:"agentId,omitempty"`
	ParentID string `json:"parentId,omitempty"`
	Label    string `json:"label,omitempty"`
	// SessionKey is a delegate's ws session key. It is relabelled to the
	// delegate's reply-id and never stored.
	SessionKey string `json:"sessionKey,omitempty"`
	// AgentKind marks what runs a subagent when it is not the host's own
	// (AgentKindPi); it is a subagent's alone and, once set, stays. The
	// event type is Kind, under "kind", so the marker has a key of its own.
	AgentKind string `json:"agentKind,omitempty"`
	// Harness is the backend running a daemon-spawned subagent (e.g. "claude",
	// "pi", "codex", "agy"); absent for native subagents or legacy producers.
	Harness        string `json:"harness,omitempty"`
	TierBundle     string `json:"tier_bundle,omitempty"`
	TierBundleTier string `json:"tier_bundle_tier,omitempty"`
	Status         string `json:"status,omitempty"`
	// EndUnknown, on a subagent's terminal status, ends a running row as
	// observation ended with the outcome unknown: the adapter stopped
	// observing it and does not know when, or whether, it finished (an agy
	// native subagent at its parent's turn end). The row's end time is the
	// observation's end (the event time), the unobserved span adds no work
	// to ActiveMs, and the row carries Agent.EndUnknown. The event flag is a
	// daemon-internal runtime input, never accepted from the wire.
	EndUnknown bool `json:"-"`
	// LeadGeneratingSet replaces (or clears when nil) hosted lead progress.
	// Only KindAgent with an empty AgentID consumes these internal fields;
	// pulses update liveness alone and never reopen a generating block.
	LeadGeneratingSet bool            `json:"-"`
	LeadGenerating    *GeneratingView `json:"-"`
	LeadLiveAt        int64           `json:"-"`
	// ActiveMs excludes the open segment. Hosted rows carry its start
	// independently of TurnStartedAt. Hosted events overwrite all four
	// millisecond timing fields, including zero.
	ActivityStartedAt int64 `json:"activity_started_at,omitempty"`
	ActiveMs          int64 `json:"activeMs,omitempty"`
	TurnStartedAt     int64 `json:"turnStartedAt,omitempty"`
	LastTurnStartedAt int64 `json:"lastTurnStartedAt,omitempty"`
	// BackgroundTasks counts running background tasks for a subagent row.
	BackgroundTasks int `json:"backgroundTasks,omitempty"`
	// Holding and Alive carry live hosted-worker liveness onto Pi agent rows.
	Holding bool `json:"holding,omitempty"`
	Alive   bool `json:"alive,omitempty"`
	// HoldingShell qualifies Holding for a worker waiting only on shell work.
	HoldingShell bool `json:"-"`
	// Compacting, Compactions and CompactOrigin carry a Pi agent's compaction
	// state (Agent.Compacting, Agent.Compactions, Agent.CompactOrigin). Like
	// Holding they are authoritative on a Pi event, zero values included.
	Compacting         bool   `json:"compacting,omitempty"`
	Compactions        int    `json:"compactions,omitempty"`
	CompactionWarnings int    `json:"compactionWarnings,omitempty"`
	CompactOrigin      string `json:"compactOrigin,omitempty"`
	// Caption replaces the caption when present; "" clears it.
	Caption *string `json:"caption,omitempty"`
	// Batches replaces the agent's batch list when present.
	Batches []json.RawMessage `json:"batches,omitempty"`
	Tool    string            `json:"tool,omitempty"`
	Args    any               `json:"args,omitempty"`
	Clear   bool              `json:"clear,omitempty"`
	Text    string            `json:"text,omitempty"`
	Final   bool              `json:"final,omitempty"`
	Origin  string            `json:"origin,omitempty"`
	// Cause and Source describe a wake; Caption and Text carry its preview and body.
	Cause  string `json:"cause,omitempty"`
	Source string `json:"source,omitempty"`
	// Phase and Trigger are a compact event's: CompactStart, CompactEnd, or
	// CompactFailed, and TriggerAuto, TriggerManual, or empty when the host
	// names neither.
	Phase   string `json:"phase,omitempty"`
	Trigger string `json:"trigger,omitempty"`
	// CompactionBytes is the ws-built compaction carryover size (T0 additive,
	// RingEntry.CompactionBytes): on a landed compact end the checkpoint's
	// size, the line's initial figure; on a turn_start the carryover bundle
	// the confirmed send delivered, which the turn's closing line carries
	// unless a compaction lands first. Non-positive values are ignored.
	CompactionBytes int64 `json:"compaction_bytes,omitempty"`
	// ResetSeq is a daemon-internal live KindReset boundary sequence,
	// assigned once at the /clear source and propagated unchanged on every
	// delivery or retry of that boundary. Zero means the producer assigned
	// none (legacy/external): such unsequenced resets never advance the
	// idle-nudge compaction epoch. Never accepted from the wire.
	ResetSeq uint64 `json:"-"`
	// Context, Limits, and Cost are a status event's figures. They are not
	// under a "status" key, which is an agent's status above.
	Context *UsageContext `json:"context,omitempty"`
	Limits  []UsageLimit  `json:"limits,omitempty"`
	// LimitsAsOf is the host observation time for Limits, not this status
	// event's delivery time. It is absent for legacy producers.
	LimitsAsOf int64      `json:"limitsAsOf,omitempty"`
	Cost       *UsageCost `json:"cost,omitempty"`
	// Task counts are sent only when intake advertises task_counts as well as status.
	Background *int `json:"background,omitempty"`
	Monitors   *int `json:"monitors,omitempty"`
	// Model, Effort, ContextTokens, and OutputTps are a subagent's
	// telemetry on an agent event: each replaces the held value when
	// present and keeps it when absent. A blank text or a negative or
	// out-of-range number is ignored. Numbers are floats so a fractional
	// count never fails the whole event.
	// Observed is optional response evidence on status (lead) or agent (child).
	// It never changes the meaning of Model/Effort or permits lead telemetry.
	Observed      *ModelObservation `json:"observed,omitempty"`
	OutputRate    *OutputRate       `json:"outputRate,omitempty"`
	Model         string            `json:"model,omitempty"`
	Effort        string            `json:"effort,omitempty"`
	ContextTokens *float64          `json:"contextTokens,omitempty"`
	OutputTps     *float64          `json:"outputTps,omitempty"`
	// ContextWindow and ContextCompaction are an agent event's context scale
	// (Agent.ContextWindow, Agent.ContextCompaction): present values replace
	// the held ones, as for ContextTokens. A positive window is authoritative
	// for the pair: a nil compaction beside it clears the held thresholds.
	ContextWindow     *float64         `json:"contextWindow,omitempty"`
	ContextCompaction *UsageCompaction `json:"contextCompaction,omitempty"`
	// Commands is a commands event's list. Command is a command event's
	// typed line ("/name args"), its output in Text.
	Commands []SlashCommand `json:"commands,omitempty"`
	Command  string         `json:"command,omitempty"`
	// Reason is a turn_end's end reason, as the adapter names it (the Claude
	// mod: answer, aborted, or error); the turn's ring entry keeps it.
	// Absent when the adapter names none (an older adapter, the hosted
	// runner).
	Reason           string            `json:"reason,omitempty"`
	ReasoningSummary *ReasoningSummary `json:"reasoningSummary,omitempty"`
}

// TurnAborted is the turn_end reason of a turn the user stopped.
const TurnAborted = "aborted"

// Result is what one event changed.
type Result struct {
	// Changed reports a snapshot change; Urgent a change to the lead's phase
	// or streamed reply, which the writer follows on a shorter debounce.
	Changed bool
	Urgent  bool
	// Ring holds the conversation entries the event finished.
	Ring []RingEntry
	// Observed holds the response evidence durable storage now needs to keep
	// its fold equal to this state's (State.addObserved): a newly accepted
	// record that is its agent's first, latest or a model change, and the
	// record after it when a late record makes that one a change point.
	Observed []ObservedRecord
	// OutputRate holds a newly updated session output rate that durable storage
	// should persist to OutputRateName.
	OutputRate *OutputRate
}

type activityState struct {
	batches []BatchView
	// generating is hosted lead progress, never an accounted tool batch.
	generating *GeneratingView
	caption    string
	permission *Permission
	// counted holds the finished batches already added to done and failed,
	// keyed epoch/seq; it is pruned to the batches the adapter still lists
	// (more than the BatchCap kept in batches: see BatchWireCap).
	counted        map[string]bool
	done, failed   int
	phase          string
	phaseStartedAt int64
}

type agentState struct {
	activityState
	id, parentID, label, replyID, status                          string
	kind, harness                                                 string
	tierBundle                                                    string
	tierBundleTier                                                string
	startedAt, endedAt, touched                                   int64
	activityStartedAt, activeMs, turnStartedAt, lastTurnStartedAt int64
	model, effort                                                 string
	contextTokens                                                 int64
	contextWindow                                                 int64
	contextCompaction                                             *UsageCompaction
	outputTps                                                     float64
	bgTasks                                                       int
	holding, holdingShell, alive                                  bool
	// compacting is whether a compaction is queued or running; compactions
	// counts the completed ones and compactOrigin names the latest's origin.
	compacting         bool
	compactionWarnings int
	compactions        int
	compactOrigin      string
	// endUnknown marks a row whose observation ended with the outcome
	// unknown (Event.EndUnknown); endedAt is then the observation's end.
	endUnknown bool
}

// State is one session's live state: the reducer from adapter events to a
// snapshot. It is not safe for concurrent use.
type State struct {
	observations map[string]ObservedRecord
	observed     map[string]*ObservedModel
	replyID      string
	adapter      string
	scrub        scrubber

	lead                activityState
	leadLiveAt          int64
	turnStartedAt       int64
	turnOrigin          string
	turnStartTokens     int64
	hasTurnStartTokens  bool
	turnAddedTokens     int64
	turnCompactionBytes int64
	turnBatches         int
	pendingWake         bool
	turnWake            bool
	previousTurnMs      int64
	summary             summaryState
	lastTurnOutput      *ModelObservation
	outputRate          *OutputRate
	reply               *Reply
	// compactStartedAt is the running compaction's start, 0 when none runs;
	// compactTrigger is its trigger, which an end without one inherits.
	compactStartedAt int64
	compactTrigger   string

	// pending holds completions until the owner drains them for one append.
	pending []RingEntry
	// callBatches follows the adapter's full batch window; callIDs survives
	// resets and is bounded independently of that window.
	callBatches map[string]*callBatchLedger
	callIDs     map[string]struct{}
	callUsage   map[string]*TokenUsage
	callIDOrder []string
	callIDNext  int

	agents map[string]*agentState
	// spawnAliases groups native/daemon producer ids for retention. A native
	// alias cannot revive an evicted daemon lifecycle; only the daemon can.
	spawnAliases map[string]string
	// spawnReplies preserves delegate identity across the same eviction window,
	// including a native producer first seen after canonical eviction.
	spawnReplies map[string]string
	usage        *Usage
	// commands is the adapter's slash command list (KindCommands).
	commands []SlashCommand
	// host is what a host that runs the harness itself reports (SetHost);
	// an adapter's reset keeps it.
	host *Host
	// workflowModeApplied/Effective/Stale/Fallback mirror the hosted
	// lead's launch-pin projection (SetWorkflowMode); Snapshot copies
	// them verbatim. Zero for adapter-fed and non-lead sessions.
	workflowModeApplied   string
	workflowModeEffective string
	workflowModeStale     bool
	workflowModeFallback  bool
	// batchesEnded counts the tool batches finished so far, the lead's and
	// every subagent's (BatchesEnded).
	batchesEnded uint64
	// evicted names the finished subagents retain dropped, oldest first (at
	// most evictedCap), so a late event for one does not bring it back as a
	// running agent (staleEvent). evictedSet mirrors evicted for O(1) lookup.
	evicted    []string
	evictedSet map[string]struct{}
	// retentionHeld defers retain (HoldRetention) while a caller folds a
	// batch of agent lifecycles.
	retentionHeld bool
}

// HoldRetention defers agent retention while the caller applies a batch of
// agent events whose final lifecycles, not their intermediate ones, decide
// what is kept (a rejoin's staged native rows): no running or finished cap
// applies until the returned release, which runs one retention pass over
// the folded roster. Release is idempotent.
func (st *State) HoldRetention() (release func()) {
	if st.retentionHeld {
		return func() {}
	}
	st.retentionHeld = true
	done := false
	return func() {
		if done {
			return
		}
		done = true
		st.retentionHeld = false
		st.retain()
	}
}

// evictedCap bounds State.evicted; an id forgotten past it is recreated by a
// late event, as before it was remembered.
const evictedCap = 256

func (st *State) isEvicted(id string) bool {
	_, ok := st.evictedSet[id]
	return ok
}

func (st *State) pushEvicted(id string) {
	st.evicted = append(st.evicted, id)
	if st.evictedSet == nil {
		st.evictedSet = make(map[string]struct{}, 16)
	}
	st.evictedSet[id] = struct{}{}
}

func (st *State) trimEvicted() {
	if over := len(st.evicted) - evictedCap; over > 0 {
		for _, id := range st.evicted[:over] {
			delete(st.evictedSet, id)
		}
		st.evicted = slices.Delete(st.evicted, 0, over)
		for _, id := range st.evicted {
			st.evictedSet[id] = struct{}{}
		}
	}
}

func (st *State) unmarkEvicted(id string) {
	if _, ok := st.evictedSet[id]; !ok {
		return
	}
	delete(st.evictedSet, id)
	st.evicted = slices.DeleteFunc(st.evicted, func(e string) bool { return e == id })
}

// NewState is an empty state for the session holding sessionKey. The key
// names the session's reply-id and is scrubbed from every stored text.
func NewState(sessionKey string) *State {
	st := &State{replyID: wsmailbox.ReplyID(sessionKey), agents: map[string]*agentState{}}
	st.scrub.add(sessionKey)
	st.lead.phase = PhaseIdle
	return st
}

// SetWorkflowMode installs the hosted lead's launch-pin projection:
// the applied (launch) mode, the live effective mode, their mismatch,
// and the plain-folder fallback flag. It reports whether the projection
// changed. The caller owns the values; the runner refreshes them only
// at cold boundaries (launch, rejoin, rotation settlement, config
// writes), never on the streaming hot path.
func (st *State) SetWorkflowMode(applied, effective string, stale, fallback bool) bool {
	if st.workflowModeApplied == applied && st.workflowModeEffective == effective &&
		st.workflowModeStale == stale && st.workflowModeFallback == fallback {
		return false
	}
	st.workflowModeApplied, st.workflowModeEffective = applied, effective
	st.workflowModeStale, st.workflowModeFallback = stale, fallback
	return true
}

// BatchesEnded counts the tool batches finished so far, the lead's and
// every subagent's: it moves whenever a tool call may have changed the
// working tree, and never moves back (a reset keeps it).
func (st *State) BatchesEnded() uint64 { return st.batchesEnded }

// RecordDoSubCall records a finished orchestration call in memory. It deliberately
// leaves the adapter's current batches and their deduplication map untouched.
func (st *State) RecordDoSubCall(callID, parentID, tool, argsPreview string, startedAt, endedAt int64, failed bool) {
	st.batchesEnded++
	st.turnBatches++
	failures := 0
	if failed {
		failures = 1
		st.lead.failed++
	} else {
		st.lead.done++
	}
	st.queueTools(BatchView{
		Epoch: "ws-do", Seq: int64(st.batchesEnded), ToolNames: []string{tool},
		CallCount: 1, Failed: failures, StartedAt: startedAt, EndedAt: endedAt,
		Calls: []BatchCall{{Name: tool, ID: cleanLine(callID, CallIDMaxBytes),
			ParentID:    cleanLine(parentID, CallIDMaxBytes),
			ArgsPreview: cleanLine(st.scrub.scrub(argsPreview), ArgsPreviewCap),
			StartedAt:   startedAt, EndedAt: endedAt, Failed: failed}},
	})
}

// ReplyID is the session's reply-id.
func (st *State) ReplyID() string { return st.replyID }

// SetAdapter records the adapter name and reports whether it changed.
func (st *State) SetAdapter(name string) bool {
	name = cleanLine(name, 32)
	if name == st.adapter {
		return false
	}
	st.adapter = name
	return true
}

var agentIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ClearReplayedCompaction removes a historical start when the replayed
// command settled without a compact boundary. It changes only the projection,
// leaving tool batches, usage and ring history intact.
func (st *State) ClearReplayedCompaction(now int64) bool {
	if st.compactStartedAt == 0 {
		return false
	}
	st.compactStartedAt, st.compactTrigger = 0, ""
	st.refreshPhases(now)
	return true
}

// Apply applies one event at now (epoch ms). An event that cannot apply
// returns an error and changes nothing.
func (st *State) Apply(ev Event, now int64) (Result, error) {
	at := ev.At
	if at <= 0 {
		at = now
	}
	if ev.AgentID != "" && !agentIDPattern.MatchString(ev.AgentID) {
		return Result{}, fmt.Errorf("agentId must be 1-128 letters, digits, or ._:-")
	}
	if ev.SessionKey != "" {
		st.scrub.add(ev.SessionKey)
	}
	if err := st.checkSummary(ev); err != nil {
		return Result{}, err
	}
	leadPhase, leadReply := st.lead.phase, st.reply
	var res Result
	switch ev.Kind {
	case KindReset:
		st.summary.resync = st.turnStartedAt > 0
		*st = State{replyID: st.replyID, adapter: st.adapter, scrub: st.scrub, agents: map[string]*agentState{}, batchesEnded: st.batchesEnded, host: st.host, summary: st.summary, observations: st.observations, observed: st.observed, lastTurnOutput: st.lastTurnOutput, outputRate: st.outputRate, callBatches: st.callBatches, callUsage: st.callUsage, callIDs: st.callIDs, callIDOrder: st.callIDOrder, callIDNext: st.callIDNext, pending: st.pending}
		st.lead.phase = PhaseIdle
		res.Changed = true
	case KindTurnStart:
		origin, err := turnOrigin(ev.Origin)
		if err != nil {
			return Result{}, err
		}
		if st.reply != nil {
			st.flushTools(&res)
			res.Ring = append(res.Ring, st.finishReply(""))
		}
		st.beginSummaryTurn()
		st.turnWake = st.pendingWake && (origin == "" || origin == OriginMail)
		st.pendingWake = false
		st.turnStartedAt, st.turnOrigin = at, origin
		st.turnAddedTokens = 0
		st.turnCompactionBytes = max(ev.CompactionBytes, 0)
		if tok, ok := usageContextTokens(st.usage); ok {
			st.turnStartTokens, st.hasTurnStartTokens = tok, true
		} else {
			st.turnStartTokens, st.hasTurnStartTokens = 0, false
		}
		st.lead.done, st.lead.failed, st.lead.permission = 0, 0, nil
		st.lead.generating = nil
		st.turnBatches = 0
		// No adapter starts a turn while a compaction runs, so one still
		// marked running lost its end (the host failed under it): it stops
		// showing, with no ring entry, since how it ended is unknown.
		st.compactStartedAt, st.compactTrigger = 0, ""
		res.Changed = true
	case KindTurnEnd:
		// Validate final data before any lifecycle/accounting mutation.
		st.acceptSummary(ev.ReasoningSummary)
		if st.reply != nil {
			st.flushTools(&res)
			res.Ring = append(res.Ring, st.finishReply(""))
		}
		fresh := closeBatches(&st.lead, at)
		st.turnBatches += len(fresh)
		st.batchesEnded += uint64(len(fresh))
		st.completeCalls(st.lead.batches, fresh, false)
		st.lead.permission = nil
		st.flushTools(&res)
		if st.turnStartedAt > 0 {
			duration := max(at-st.turnStartedAt, 0)
			done, failed := st.lead.totals()
			// Preserve aggregate clipping without extending summaryHistory's
			// selected v/commit/requests shape or changing provider status.
			truncated := st.summary.current != nil && st.summary.current.Truncated
			res.Ring = append(res.Ring, RingEntry{Kind: RingTurn, Origin: st.turnOrigin, WakeTurn: st.turnWake, Done: done, Failed: failed, DurationMs: duration, AddedTokens: st.turnAddedTokens, CompactionBytes: st.turnCompactionBytes, Reason: ev.Reason, Truncated: truncated, SummaryHistory: st.finishSummary(ev.Reason)})
			st.previousTurnMs = duration
			st.lastTurnOutput = nil
			if o := st.observed[""]; o != nil && o.Current.At >= st.turnStartedAt {
				copy := o.Current
				st.lastTurnOutput = &copy
			}
		}
		st.turnCompactionBytes = 0
		st.turnStartedAt, st.turnOrigin = 0, ""
		st.turnStartTokens, st.hasTurnStartTokens, st.turnAddedTokens = 0, false, 0
		res.Changed = true
	case KindAgent:
		if st.staleEvent(ev) || st.nativeSettled(ev) {
			return res, nil
		}
		if err := st.applyAgent(ev, at); err != nil {
			return Result{}, err
		}
		st.acceptSummary(ev.ReasoningSummary)
		st.flushTools(&res)
		res.Changed = true
	case KindPermission:
		if !ev.Clear && strings.TrimSpace(ev.Tool) == "" {
			return Result{}, fmt.Errorf("permission needs tool, or clear: true")
		}
		if st.staleEvent(ev) {
			return res, nil
		}
		act, err := st.activityFor(ev.AgentID, at)
		if err != nil {
			return Result{}, err
		}
		if ev.Clear {
			act.permission = nil
		} else {
			act.permission = &Permission{ToolName: cleanToolName(ev.Tool), ArgsPreview: st.argsPreview(flattenArgs(ev.Args)), StartedAt: at}
		}
		res.Changed = true
	case KindReply:
		if ev.AgentID != "" {
			return Result{}, fmt.Errorf("reply is the lead's only; omit agentId")
		}
		st.lead.generating = nil
		if ev.Final {
			if ev.Text != "" || st.reply != nil {
				st.flushTools(&res)
				res.Ring = append(res.Ring, st.finishReply(ev.Text))
			}
		} else {
			text, truncated := capText(st.scrub.scrub(ev.Text))
			started := at
			if st.reply != nil {
				started = st.reply.StartedAt
			}
			st.reply = &Reply{Text: text, StartedAt: started, Truncated: truncated}
		}
		res.Changed = true
	case KindUser:
		origin := strings.TrimSpace(ev.Origin)
		switch origin {
		case "":
			origin = OriginTerminal
		case OriginTerminal, OriginWhiteboard:
		default:
			return Result{}, fmt.Errorf("user origin must be %q or %q", OriginTerminal, OriginWhiteboard)
		}
		text, truncated := capText(st.scrub.scrub(ev.Text))
		st.flushTools(&res)
		res.Ring = append(res.Ring, RingEntry{Kind: RingUser, Origin: origin, Text: text, Truncated: truncated})
	case KindWake:
		entry, err := st.wakeEntry(ev)
		if err != nil {
			return Result{}, err
		}
		st.flushTools(&res)
		res.Ring = append(res.Ring, entry)
		if st.turnStartedAt == 0 {
			st.pendingWake = true
		} else if (st.turnOrigin == "" || st.turnOrigin == OriginMail) && st.reply == nil && len(st.lead.batches) == 0 && st.lead.done == 0 && st.lead.failed == 0 {
			// Pi announces agent_start before consuming its custom input.
			// A cause delivered before any work still belongs to that turn.
			st.turnWake = true
		}
	case KindStatus:
		if ev.AgentID != "" {
			return Result{}, fmt.Errorf("status is the session's only; omit agentId")
		}
		usage := normalizeUsage(ev)
		// Output-rate telemetry carries no new usage sample. Retain the
		// display here, never on the event consumed by threshold observers.
		if usage == nil && ev.Context == nil && (ev.OutputTps != nil || ev.OutputRate != nil) {
			usage = st.usage
		}
		res.Changed = !reflect.DeepEqual(usage, st.usage)
		st.usage = usage
		if st.turnStartedAt > 0 {
			if tok, ok := usageContextTokens(usage); ok {
				if !st.hasTurnStartTokens {
					st.turnStartTokens, st.hasTurnStartTokens = tok, true
				} else {
					added := max(tok-st.turnStartTokens, 0)
					if added != st.turnAddedTokens {
						st.turnAddedTokens = added
						res.Changed = true
					}
				}
			}
		}
	case KindPermissionDenied:
		if ev.PermissionDenial != nil {
			d := *ev.PermissionDenial
			st.flushTools(&res)
			res.Ring = append(res.Ring, RingEntry{Kind: RingPermissionDenied, PermissionDenial: &d})
			res.Changed = true
		}
	case KindCompact:
		if ev.AgentID != "" {
			return Result{}, fmt.Errorf("compact is the main conversation's only; omit agentId")
		}
		trigger := strings.TrimSpace(ev.Trigger)
		switch trigger {
		case "", TriggerAuto, TriggerManual:
		default:
			return Result{}, fmt.Errorf("compact trigger must be %q or %q", TriggerAuto, TriggerManual)
		}
		switch ev.Phase {
		case CompactStart:
			// The previous context is no longer authoritative. Keep billing
			// and completed-call baselines across native compaction.
			if st.usage != nil {
				st.usage.Context = nil
			}
			st.turnStartTokens, st.hasTurnStartTokens = 0, false
			st.turnAddedTokens = 0
			st.compactStartedAt, st.compactTrigger = at, trigger
		case CompactEnd, CompactFailed:
			if ev.Phase == CompactEnd {
				if st.usage != nil {
					st.usage.Context = nil
				}
				st.turnStartTokens, st.hasTurnStartTokens = 0, false
				st.turnAddedTokens = 0
			}
			if trigger == "" {
				trigger = st.compactTrigger
			}
			st.flushTools(&res)
			entry := RingEntry{Kind: RingCompact, Trigger: trigger, CompactFailed: ev.Phase == CompactFailed}
			if !entry.CompactFailed {
				entry.CompactionBytes = max(ev.CompactionBytes, 0)
				st.turnCompactionBytes = 0
			}
			if entry.CompactFailed {
				// A failed compaction's own error text, when the host has it.
				entry.Text = cleanLine(st.scrub.scrub(ev.Text), NoticeTextRunes)
			}
			res.Ring = append(res.Ring, entry)
			st.compactStartedAt, st.compactTrigger = 0, ""
		default:
			return Result{}, fmt.Errorf("compact phase must be %q, %q, or %q", CompactStart, CompactEnd, CompactFailed)
		}
		st.lead.generating = nil
		res.Changed = true
	case KindCommands:
		if ev.AgentID != "" {
			return Result{}, fmt.Errorf("commands are the session's only; omit agentId")
		}
		commands := normalizeCommands(ev.Commands)
		res.Changed = !reflect.DeepEqual(commands, st.commands)
		st.commands = commands
	case KindCommand:
		if ev.AgentID != "" {
			return Result{}, fmt.Errorf("command is the main conversation's only; omit agentId")
		}
		line := cleanLine(st.scrub.scrub(ev.Command), CommandLineRunes)
		if !strings.HasPrefix(line, "/") || len(line) < 2 {
			return Result{}, fmt.Errorf("command must be the typed line, /name or /name args")
		}
		text, truncated := capText(st.scrub.scrub(ev.Text))
		st.flushTools(&res)
		res.Ring = append(res.Ring, RingEntry{Kind: RingCommand, Command: line, Text: text, Truncated: truncated})
	case "":
		return Result{}, fmt.Errorf("event kind is required")
	default:
		return Result{}, fmt.Errorf("unknown event kind %q", ev.Kind)
	}
	if (ev.Kind == KindStatus || (ev.Kind == KindAgent && ev.AgentID != "")) && ev.Observed != nil {
		if o := st.cleanObservation(ev.Observed); o != nil {
			r := ObservedRecord{AgentID: ev.AgentID, ModelObservation: *o}
			if accepted, persist := st.addObserved(r); accepted {
				res.Observed = append(res.Observed, persist...)
				res.Changed = true
			}
		}
	}
	if ev.Kind == KindStatus && ev.OutputRate != nil {
		if changed, persist := st.setOutputRate(ev.OutputRate); changed {
			res.OutputRate = persist
			res.Changed = true
		}
	}
	st.refreshPhases(at)
	if !st.retentionHeld {
		st.retain()
	}
	if st.lead.phase != leadPhase || st.reply != leadReply {
		res.Urgent = true
	}
	return res, nil
}

// CardTitleRunes caps a card line's title.
const CardTitleRunes = 200

// Card applies a tracker card reference the lead showed at now: the reply
// streamed so far and pending completions are written first, so the card
// follows the text and the calls that led to it. It is not an adapter event
// kind: only a host that reads tool results itself (the agent runner) shows
// cards.
func (st *State) Card(ref CardRef, now int64) (Result, error) {
	if !cardIDPattern.MatchString(ref.Store) || !cardIDPattern.MatchString(ref.Alias) {
		return Result{}, fmt.Errorf("card store and alias must be 1-128 letters, digits, or ._- starting with a letter or digit")
	}
	ref.Title = cleanLine(st.scrub.scrub(ref.Title), CardTitleRunes)
	return st.lineAfterReply(RingEntry{Kind: RingCard, Card: &ref}, now), nil
}

// lineAfterReply writes entry at now after the reply streamed so far and
// pending completions, so the line follows the text and the calls that led
// to it (a card line, a ui line).
func (st *State) lineAfterReply(entry RingEntry, now int64) Result {
	leadReply := st.reply
	var res Result
	if st.reply != nil {
		st.flushTools(&res)
		res.Ring = append(res.Ring, st.finishReply(""))
	}
	st.flushTools(&res)
	res.Ring = append(res.Ring, entry)
	res.Changed = true
	st.refreshPhases(now)
	if st.reply != leadReply {
		res.Urgent = true
	}
	return res
}

func turnOrigin(origin string) (string, error) {
	switch origin = strings.TrimSpace(origin); origin {
	case "", OriginTerminal, OriginWhiteboard, OriginMail:
		return origin, nil
	default:
		return "", fmt.Errorf("turn origin must be %q, %q, or %q", OriginTerminal, OriginWhiteboard, OriginMail)
	}
}

// finishReply ends the streamed reply: text (or, when empty, the text
// streamed so far) becomes a ring entry.
func (st *State) finishReply(text string) RingEntry {
	entry := RingEntry{Kind: RingReply}
	if text != "" {
		entry.Text, entry.Truncated = capText(st.scrub.scrub(text))
	} else if st.reply != nil {
		entry.Text, entry.Truncated = st.reply.Text, st.reply.Truncated
	}
	st.reply = nil
	return entry
}

// staleEvent reports whether ev, an agent or permission event, names a
// subagent the state does not hold and must not create: a permission clear
// (nothing to clear), or an agent event short of status running for a
// finished subagent retain already dropped. Either would otherwise recreate
// the subagent as running, a phantom until the next reset. An explicit
// running status brings the subagent back.
func (st *State) staleEvent(ev Event) bool {
	if ev.AgentID == "" {
		return false
	}
	if ev.AgentKind != AgentKindPi {
		target := st.spawnAliases[ev.AgentID]
		if target == "" && strings.TrimSpace(ev.SessionKey) != "" {
			target = st.spawnReplies[wsmailbox.ReplyID(strings.TrimSpace(ev.SessionKey))]
		}
		if target == "" && st.isEvicted("pi:"+ev.AgentID) {
			target = "pi:" + ev.AgentID
		}
		if target != "" && st.isEvicted(target) {
			if st.spawnAliases == nil {
				st.spawnAliases = map[string]string{}
			}
			st.spawnAliases[ev.AgentID] = target
			return true
		}
	}
	if _, ok := st.agents[ev.AgentID]; ok {
		return false
	}
	if ev.Kind == KindPermission {
		return ev.Clear
	}
	return ev.Status != StatusRunning && st.isEvicted(ev.AgentID)
}

// nativeSettled reports whether ev, an agent event, names a prefixed native
// subagent row (NativeAgentID) that already ended: native transitions are
// monotonic, so a later running or terminal event for it (a holder replay
// over a restored row, a duplicate protocol envelope) changes nothing and the
// row keeps its status, end time (or its absence), and ActiveMs.
func (st *State) nativeSettled(ev Event) bool {
	if !NativeAgentID(ev.AgentID) {
		return false
	}
	a, ok := st.agents[ev.AgentID]
	return ok && a.status != StatusRunning
}

// HasAgent reports whether the state holds the subagent row id.
func (st *State) HasAgent(id string) bool {
	_, ok := st.agents[id]
	return ok
}

// RunningAgents lists the running subagents whose id starts with prefix, in
// id order.
func (st *State) RunningAgents(prefix string) []string {
	var out []string
	for id, a := range st.agents {
		if a.status == StatusRunning && strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// AgentRow is one subagent row's identity and lifecycle as Snapshot lists
// it, without its activity, batches or observed model.
type AgentRow struct {
	ID                 string
	ReplyID            string
	AgentKind          string
	Status             string
	CompactionWarnings int `json:"compactionWarnings,omitempty"`
	Compactions        int
	CompactOrigin      string
}

// AgentRows lists, in no particular order, the rows Snapshot(now).Agents
// lists: a native row merged into its daemon (pi) row is left out, as
// mergeSpawnAgents leaves it out, and no other listed field differs from
// the snapshot's. It copies no activity, batch or observed model, so a
// per-event caller does not pay for a whole snapshot.
func (st *State) AgentRows() []AgentRow {
	out := make([]AgentRow, 0, len(st.agents))
	hasPi := false
	for _, a := range st.agents {
		out = append(out, AgentRow{ID: a.id, ReplyID: a.replyID, AgentKind: a.kind, Status: a.status, Compactions: a.compactions, CompactionWarnings: a.compactionWarnings, CompactOrigin: a.compactOrigin})
		hasPi = hasPi || a.kind == AgentKindPi
	}
	if !hasPi {
		// spawnAgentTargets merges only into a pi row.
		return out
	}
	rows := make([]Agent, len(out))
	for i, r := range out {
		rows[i] = Agent{ID: r.ID, ReplyID: r.ReplyID, AgentKind: r.AgentKind}
	}
	// Which rows merge does not depend on order, only on which match exists.
	merged := spawnAgentTargets(rows, st.spawnAliases)
	if len(merged) == 0 {
		return out
	}
	kept := out[:0]
	for i, r := range out {
		if _, drop := merged[i]; !drop {
			kept = append(kept, r)
		}
	}
	return kept
}

// RunningNativeAgents counts the running host-native rows (AgentKind empty)
// Snapshot(now).Agents lists, as AgentRows reads them.
func (st *State) RunningNativeAgents() int {
	n := 0
	for _, r := range st.AgentRows() {
		if r.Status == StatusRunning && r.AgentKind == "" {
			n++
		}
	}
	return n
}

// activityFor is the lead's activity for an empty id, else the subagent's,
// created running when new.
func (st *State) activityFor(id string, at int64) (*activityState, error) {
	if id == "" {
		return &st.lead, nil
	}
	return &st.agent(id, at).activityState, nil
}

func (st *State) agent(id string, at int64) *agentState {
	a, ok := st.agents[id]
	if !ok {
		a = &agentState{id: id, status: StatusRunning, startedAt: at, turnStartedAt: at}
		st.agents[id] = a
		st.unmarkEvicted(id)
	}
	a.touched = at
	return a
}
