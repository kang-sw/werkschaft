package wsagent

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

// The runner never branches on a harness name. What differs between harnesses
// is declared here: data on the backend's BackendRegistration (PermissionPolicy,
// LifecyclePolicy) and narrow optional interfaces its Backend implements
// (terminalSession, nativeModeAdmitter). The zero value of each declaration is
// the behavior of a backend that asks for nothing special, so a new backend
// registers its differences without editing common code.

// WebResearchPolicy declares a backend's isolated web-tool support. Priority
// orders unconfigured fallback candidates; zero means no research support.
// ProviderSearch requires a configured cloud provider and its search opt-ins.
type WebResearchPolicy struct {
	Priority       int
	ProviderSearch bool
}

func (r *Runner) webResearchPolicy(harness string) WebResearchPolicy {
	if policy := r.opts.Backends[harness].WebResearch; policy.Priority > 0 {
		return policy
	}
	// Minimal registrations used by embedders retain the builtin capability.
	return builtinRegistration(harness).WebResearch
}

func (r *Runner) webResearchHarnesses() []string {
	var names []string
	for name := range r.opts.Backends {
		if r.webResearchPolicy(name).Priority > 0 {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := r.webResearchPolicy(names[i]).Priority, r.webResearchPolicy(names[j]).Priority
		if a == b {
			return names[i] < names[j]
		}
		return a < b
	})
	return names
}

func workerDirectToolAllowed(spec StartSpec, name string) bool {
	return spec.workerDirectTools == nil || slices.Contains(spec.workerDirectTools, name)
}

// PrepareExemptProfile identifies single-purpose profiles whose workflow
// remains available without prepare. Callers must first prove profile identity.
func PrepareExemptProfile(name string) bool {
	switch name {
	case "prepare-selector", "whiteboard-executor", "whiteboard-explore",
		"rig-studio", "companion-body", "companion-work", "mini-assistant",
		SupportProfileClaude, SupportProfilePi,
		SearchAnswerProfileClaude, SearchAnswerProfilePi:
		return true
	default:
		return false
	}
}

// PrepareAdapterConfigRead identifies the exact keyed setting read performed
// by adapter status plumbing. This is not a model capability or a grant.
func PrepareAdapterConfigRead(key string) bool {
	return key == prepareAdapterStatusSetting
}

// PermissionPolicy is how a backend's native permission modes relate to the
// common permission levels. It is runtime-only registration data: nothing here
// is written to a profile, record, or config.
type PermissionPolicy struct {
	// CompanionMode keeps hidden companions on a native mode that emits approvals.
	// Empty retains the backend's existing companion behavior.
	CompanionMode string
	// RigStudioMode is an adapter-proved mode that asks before each native write.
	// Empty refuses Studio launches; approval support alone is insufficient.
	RigStudioMode string
	// ParseRigStudioMCPApproval extracts (canonicalizable tool name, args, handled)
	// from adapter-specific MCP approval requests. When handled is true and tool
	// is empty, the approval is refused fail-closed.
	ParseRigStudioMCPApproval func(ApprovalRequest) (tool string, input json.RawMessage, handled bool)
	// NativeModes maps a common lead level to the native mode a launch opens
	// in for it. Empty: the backend derives no native mode from a level, and
	// its native mode is never observed or reconciled against a selection.
	NativeModes map[PermissionLevel]string
	// LegacyModes maps a recorded native mode, the empty (omitted) mode
	// included, to the common level a session with no explicit selection
	// shows. A mode it does not name derives LegacyDefault.
	LegacyModes map[string]PermissionLevel
	// LegacyDefault is the level derived for a mode LegacyModes does not name;
	// empty derives none.
	LegacyDefault PermissionLevel
	// LegacyDefaultOrdinaryOnly limits LegacyDefault derivation to ordinary
	// leads: a hidden companion role (any non-empty CompanionRole) derives
	// no level from LegacyDefault. Explicit LegacyModes entries still map
	// for every role.
	LegacyDefaultOrdinaryOnly bool
	// LiveModeProjection marks a backend whose launch may omit a mode and keep
	// the user's own native settings while the harness reports the mode it
	// runs in. While its process is live that report derives the display level
	// of a session with no selection, and it never becomes a persisted
	// next-launch mode.
	LiveModeProjection bool
}

func clonePermissionPolicy(p PermissionPolicy) PermissionPolicy {
	p.NativeModes = maps.Clone(p.NativeModes)
	p.LegacyModes = maps.Clone(p.LegacyModes)
	return p
}

// nativeMode is the native mode launched for level, "" when none maps.
func (p PermissionPolicy) nativeMode(level PermissionLevel) string {
	return p.NativeModes[level]
}

// legacyLevel is the common level a recorded native mode derives for an
// ordinary lead.
func (p PermissionPolicy) legacyLevel(mode string) PermissionLevel {
	return p.legacyLevelForRole(mode, "")
}

// legacyLevelForRole is legacyLevel for a session in the given companion
// role: "" is an ordinary lead. When LegacyDefaultOrdinaryOnly is set, a
// hidden role derives no level from LegacyDefault; explicit LegacyModes
// mappings are unaffected.
func (p PermissionPolicy) legacyLevelForRole(mode, role string) PermissionLevel {
	if level, ok := p.LegacyModes[mode]; ok {
		return level
	}
	if p.LegacyDefaultOrdinaryOnly && role != "" {
		return ""
	}
	return p.LegacyDefault
}

// observesNativeMode reports whether the harness reports a native mode ws
// compares against the selection.
func (p PermissionPolicy) observesNativeMode() bool {
	return len(p.NativeModes) > 0
}

// quality is the enforcement evidence for level while the harness runs in the
// active native mode: partial only when the level's own native mode is the
// active read-only one, advisory otherwise.
func (p PermissionPolicy) quality(level PermissionLevel, active string) string {
	if level == PermissionReadOnly {
		if mode := p.NativeModes[PermissionReadOnly]; mode != "" && active == mode {
			return "partial"
		}
	}
	return "advisory"
}

// LifecyclePolicy is how a backend's hosted sessions start, run, and end where
// that differs between harnesses. Every field is runtime-only registration
// data; the zero value asks for none of it.
type LifecyclePolicy struct {
	// ArchiveAsClosed marks a backend whose records are terminal history even
	// when the legacy record omitted ClosedAt. Retired backend aliases may be
	// supplied through archiveClosedBackend below.
	ArchiveAsClosed bool
	// TerminalSummaries marks a backend whose hosted lead publishes reasoning
	// summaries from its terminal bridge: the runner starts and projects them,
	// and a terminal session's ws-mcp accepts the summaries its bridge pushes.
	TerminalSummaries bool
	// ComposedLeadInstructions marks a backend whose hosted lead receives the
	// instruction file the daemon composes on every launch (key and workflow
	// manual); another obtains them through its own extension or bridge.
	ComposedLeadInstructions bool
	// ResumeReappliesInstructions marks a backend whose adapter applies the
	// composed instruction file afresh when it resumes a prior native session
	// (a per-process system prompt), replacing what the earlier process
	// received. Such a resume is an instruction setup that refreshes the
	// session's applied harness instructions. Without it, only a fresh
	// session start is a setup, and a resume keeps the earlier text pending.
	ResumeReappliesInstructions bool
	// LeadHTTPMCP marks a backend whose hosted lead reaches ws-mcp over the
	// daemon's HTTP route with a token drawn at each launch.
	LeadHTTPMCP bool
	// LeadStdioFallback additionally gives that lead the stdio server as its
	// command when the HTTP route is unavailable. A LeadHTTPMCP backend
	// without it has no fallback, so a start whose token was never recorded
	// restarts at a known idle point after a daemon rejoin.
	LeadStdioFallback bool
	// RestoreUsage gives a reattached holder or durable loop's mapper the
	// usage and limits the live state last observed (StartSpec.restoredUsage).
	RestoreUsage bool
	// AsyncResumeErrors marks a backend that may accept input before reporting
	// a missing saved session through startup events instead of Start's error.
	AsyncResumeErrors bool
	// TurnActivity marks a backend whose settled hosted turn signals
	// Options.AgyActivity (a usage refresh), outside replay and compaction.
	TurnActivity bool
	// NoWorkerCompactionSteer marks an external backend whose workers cannot
	// accept mid-turn daemon compaction guidance, so only its lead is steered
	// and worker Stage 2 escalates on the 120% ceiling alone. All built-in
	// backends support worker compaction steers and leave this false.
	NoWorkerCompactionSteer bool
	// WorkerSessionState marks a backend whose agent worker reports its session
	// state and background tasks (StartSpec.SessionState), so a task it still
	// runs keeps it from idling.
	WorkerSessionState bool
	// RetainIdleShardMCP permits a resumable worker to park its authenticated
	// HTTP session across idle stops on the same verified physical shard.
	RetainIdleShardMCP bool
	// ExecReadTools supplies the ws fs.* read tools to a cutover session.
	// A worker's profile must include them before its exec cutover.
	ExecReadTools bool
	// ReadOnlyRemovesNativeReads declares that a read-only launch removes
	// native file reads. Its immutable launch fact promotes daemon reads even
	// outside exec cutover; live permission changes do not change discovery.
	ReadOnlyRemovesNativeReads bool
	// FileWriteTools admits daemon file mutations when the session supplies
	// a write-capable file authority for them.
	FileWriteTools bool
	// ReadOnlyLeadWriteApproval keeps native approval on read-only lead file
	// mutations; these launches cannot advertise preapproved scratch writes.
	ReadOnlyLeadWriteApproval bool
	// WebFetchTool admits the daemon's bounded ws/web.fetch tool for hosted
	// sessions whose harness has no native web fetch tool (werk).
	WebFetchTool bool
	// WebResearchTool admits isolated external research for hosted sessions
	// when their provider search and activation policy allow it.
	WebResearchTool bool
	// DaemonOnlyTools marks a backend whose sessions have no native process
	// or file tools: the daemon's ws tools are their whole reach, so a
	// capability grant that daemon enforcement serves is fully applied.
	DaemonOnlyTools bool
	// PerTurnWriteGrants marks a backend with whole-filesystem native reads
	// and fixture-verified write roots refreshed on every worker turn.
	// Revoked write reach still retires the current native sandbox.
	PerTurnWriteGrants bool
	// ReadOnlyNoExec denies exec launch and stdin writes to a bound read-only
	// lead with live authority, including calls made outside the cutover.
	// Immutable read-only workers use the daemon's read-only exec allowlist.
	ReadOnlyNoExec bool
	// ExecOptIn is the config key and label of an opt-in a backend's exec
	// cutover needs beyond the rollout switch: off unless the key says on, and
	// off when config cannot be read. Zero: the rollout switch alone decides.
	ExecOptIn ExecOptIn
	// TokenBoundMCPNamespace marks a backend whose shared multiplexer hashes
	// the ws-mcp Bearer token into model-facing tool names, so a fresh token
	// strands a resumed conversation's history on stale names. A whiteboard
	// executor that ran under the multiplexer is replaced instead of being
	// continued across such a rotation (board_sidecar_mcp_namespace.go).
	TokenBoundMCPNamespace bool
	// InternalTurns marks a backend whose held worker may start a turn of its
	// own with no runner send (the harness's internal prompt), so the runner
	// stamps its request boundary and a replay adopts that turn.
	InternalTurns bool
	// WorkerTurnIdentity marks a backend whose harness names every turn at its
	// start and in its own saved history. The runner then records the open
	// worker turn's id and whether its prompt still awaits that start
	// (Record.WorkerTurn, Record.TurnPromptSeq), so a rejoin that lost records
	// can find the turn in that history. Without it neither is written nor
	// trusted.
	WorkerTurnIdentity bool
	// WorkerLog marks a backend whose each hosted process writes its own worker
	// log the daemon locates afresh at every lead start.
	WorkerLog bool
	// LeadCompactionWSOnly marks a backend whose hosted leads always run
	// ws-managed compaction and have no native compaction fallback (werk).
	LeadCompactionWSOnly bool
	// WorkerCompactionWSOnly is the worker counterpart (werk).
	WorkerCompactionWSOnly bool
	// MaxMCPToolTimeout is the longest one ws MCP tool call may run on this
	// backend before its harness gives up on it; 0 is unknown or unbounded.
	MaxMCPToolTimeout time.Duration
	// SingleHardCompactionSteer stops repeat ToolBoundary hard-compaction
	// steers once compactHardSteered is set, for backends whose steer injects
	// a full prompt turn instead of an in-turn steer RPC.
	SingleHardCompactionSteer bool
	// EphemeralNoScratchCwd marks an in-process backend that needs no scratch
	// cwd directory created on disk for EphemeralPool slots.
	EphemeralNoScratchCwd bool
	// EphemeralIsolatedStateDir marks a backend whose ephemeral process writes
	// native session state that must be redirected into a pool-owned temporary
	// directory (StartSpec.ephemeralStateDir) and deleted on eviction/close.
	EphemeralIsolatedStateDir bool
	// SourceEventTokenUsage marks a backend whose token usage arrives as
	// individual source events (message or compaction) carrying replay-stable
	// source identities, rather than one per-model turn aggregate. The runner
	// preserves each event's own ID and falls back only to holder sequence, and
	// an ephemeral pool emits each event instead of adding a second aggregate.
	SourceEventTokenUsage bool
	// RestartLeadOnPermissionChange marks an external-process backend whose
	// lead permission enforcement switches via launch-time flags rather than
	// an in-stream native mode RPC: StartSpec.PermissionLevel is propagated
	// on every lead launch, and live lead permission changes restart the
	// process at the turn boundary.
	RestartLeadOnPermissionChange bool
	// DefaultSlotUsesKeychain marks a backend whose implicit default account
	// slot authenticates via the OS keychain rather than a credential file
	// inside an isolated slot directory.
	DefaultSlotUsesKeychain bool
	// SupervisorIneligible marks a backend the worker supervisor must never
	// invoke automatically: a Stage 1 or Stage 2 target whose runtime harness
	// sets it is refused before any EphemeralPool call, whatever tier routing
	// resolved it to. Zero: eligible.
	SupervisorIneligible bool
	// SharedOpenRouterFallback marks a slot-based external backend that injects
	// the daemon's shared OpenRouter API key in memory when native auth is
	// absent: its slotCredGen composes the key-change-only OpenRouter generation
	// and OpenRouterKeyChanged drains its shards and wakes stale leads.
	SharedOpenRouterFallback bool
	// WSToolLossRecovery marks a backend whose turns can settle cleanly after
	// losing the reserved ws MCP server's tools across a daemon reload. The
	// runner holds reportable TurnDone mail, restarts the process, sends at
	// most one automatic continuation per outage, and appends a daemon warning
	// on fallback delivery.
	WSToolLossRecovery bool
}

// supervisorIneligible reports whether harness's backend registration (the
// runner's, else the built-in one) refuses automated supervisor invocation.
func supervisorIneligible(backends map[string]BackendRegistration, harness string) bool {
	if reg, ok := backends[harness]; ok {
		return reg.Lifecycle.SupervisorIneligible
	}
	return builtinRegistration(harness).Lifecycle.SupervisorIneligible
}

// identifiesWorkerTurns reads LifecyclePolicy.WorkerTurnIdentity from the
// built-in declaration, not a runner's registration: a Record is also
// interpreted where no runner is at hand. It takes the name alone because the
// conversation loop may read Record.Backend, but not copy its Record, unlocked.
func identifiesWorkerTurns(backend string) bool {
	return BuiltinLifecycle(backend).WorkerTurnIdentity
}

// ExecOptIn names an exec-cutover opt-in: the config Key that must say on and
// the Label the refusal reason calls it.
type ExecOptIn struct {
	Key   string
	Label string
}

// AnthropicImageMaxBytes bounds raw image bytes to 5 MiB after base64 encoding.
const AnthropicImageMaxBytes = (5 << 20) / 4 * 3

// ConnectionPolicy is how a backend's client reaches ws-mcp and how the
// daemon's MCP server and prompt renderer treat that connection where it
// differs between harnesses. Every field is runtime-only registration data;
// the zero value asks for none of it.
type ConnectionPolicy struct {
	// ImageMaxBytes limits raw MCP image results for the provider.
	// Zero uses the common 10 MiB outer cap.
	ImageMaxBytes int64
	// NamedClient marks a backend whose client announces the backend's own
	// name as its MCP clientInfo.name, so a connection with no daemon registry
	// (a terminal harness's stdio server) resolves its harness by that name.
	// A backend reached only through the daemon is resolved through its
	// registration instead (ManualHarness).
	NamedClient bool
	// BridgeClientName is the exact clientInfo.name of the backend's own
	// bridge extension, which identifies the backend ahead of any other
	// detection. Empty: no such bridge.
	BridgeClientName string
	// ClientDaemonAgents marks a backend whose client may opt in, by the
	// initialize experimental capability the bridge sets, to delegating
	// through the daemon's agent.spawn and mailbox.send.
	ClientDaemonAgents bool
	// DelegatesThroughDaemon reports whether rec, a conversation of this
	// backend the daemon launched, delegates through agent.spawn alone
	// (playbook terminology). launched resolves the conversation's launched
	// profile when rec holds no snapshot of it, nil when it cannot. Nil:
	// the backend's conversations never do.
	DelegatesThroughDaemon func(rec Record, launched func() *Profile) bool
}

// Narrow executable differences are optional interfaces on Backend, asserted
// on the registered instance. A backend that does not implement one takes the
// common default named at its use.

// compactCutAttributor distinguishes a daemon cut from a provider failure.
// Its workers keep the task open across an attributed cut and validate the
// restored request again when replay or a recovery probe finishes.
type compactCutAttributor interface {
	ownsCompactAbort(diagnostic string, observed, replay bool) bool
}

func (c *conv) compactCutAttributor() compactCutAttributor {
	if c.r == nil {
		return nil
	}
	a, _ := c.r.opts.Backends[c.rec.Backend].Backend.(compactCutAttributor)
	return a
}

// terminalSession is implemented by a backend whose hosted lead a terminal can
// take over (handoff.go). Without it TakeOver and HandOff are refused.
// Note: explicit terminal handoff (terminalResume) is deprecated; new
// harnesses only need TakeOver support (checkTerminalSession,
// adoptTerminalSession).
type terminalSession interface {
	// terminalResume is the shell command that resumes rec's conversation in a
	// terminal, "" while it has none.
	//
	// Deprecated: Explicit terminal handoff is deprecated and scheduled for
	// removal in 261124-refactor-remove-terminal-handoff; new harnesses do not
	// need to implement terminal handoff.
	terminalResume(rec Record, sessionDir string) string
	// checkTerminalSession refuses a terminal session the daemon could not
	// adopt, before anything is written.
	checkTerminalSession(session string) error
	// adoptTerminalSession points rec at the terminal's session, carrying over
	// the settings the harness can keep and clearing the rest.
	adoptTerminalSession(rec *Record, session string)
}

// nativeModeAdmitter is implemented by a backend that reserves a native
// permission mode to the user (admitNativeMode); an error refuses the request.
type nativeModeAdmitter interface {
	admitNativeMode(rec Record, mode string, user bool) error
}

// workerSetup is implemented by a backend whose workers need setup beyond an
// installed executable: the daemon reports each gap as the harness's
// unavailability, with the reason, in agent.tiers and the dashboard. Neither
// method runs a process or reads a credential's value.
type workerSetup interface {
	// workerCredentialGap is why no worker can start for lack of a provider
	// credential; "" when one is configured, or none is needed.
	workerCredentialGap() string
	// workerProviderGap checks one tier's provider without refreshing tokens.
	workerProviderGap(provider string) string
	// workerTierGap is why no tier of the harness is usable given the tier
	// models the user configured (none: a harness that ships no default
	// model); "" when it is.
	workerTierGap(tiers map[string]wsconfig.AgentTier) string
}

// ephemeralStatePruner is implemented by a backend whose ephemeral sessions
// write native artifacts inside StartSpec.ephemeralStateDir that need bounded
// LRU pruning between resets while preserving keepSession.
type ephemeralStatePruner interface {
	pruneEphemeralStateDir(dir, keepSession string, maxKeep int)
}

// accountSlotContinuity is implemented by a backend that supports Path 2a
// cross-slot native session resume (pre-flight auth check, transcript copy
// without shared auth/db files, and post-resume turn-rejection detection for
// automatic 2a -> 2b rotation fallback). Backends that do not implement it
// take Path 2b directly on immediate account slot switches.
type accountSlotContinuity interface {
	slotAuthPreflight(configDir string) error
	migrateSlotSession(srcConfigDir, dstConfigDir, sessionID string) error
	isSlot2aTurnRejection(err error) bool
}

// strictSlotAdmitter opts a backend into credential checks before explicit
// switches and named launches. Ordinary implicit default launches remain
// CLI-managed. An auth checker alone does not imply this admission policy.
type strictSlotAdmitter interface {
	strictSlotAdmission() bool
}

func (r *Runner) strictSlotAdmission(backend string) bool {
	if r == nil {
		return false
	}
	a, ok := r.opts.Backends[backend].Backend.(strictSlotAdmitter)
	return ok && a.strictSlotAdmission()
}

// accountSlotAuthChecker is implemented by a backend whose target account slot
// auth preflight depends on session metadata (such as a provider/model prefix).
type accountSlotAuthChecker interface {
	slotTargetAuthPreflight(rec Record, targetSlotID, configDir string) error
}

// slotHomeBinder is implemented by a backend whose Choices/cache lookup reads
// the active account slot's config directory from the runner's registry.
type slotHomeBinder interface {
	withSlotHomeResolver(resolve func() string) Backend
}

// piRuntimeBinder is implemented by a backend that consumes the daemon's
// shared managed Pi runtime manager.
type piRuntimeBinder interface {
	withPiRuntime(mgr *wspiruntime.Manager) Backend
}

// openRouterFallbackBackend is optionally implemented by a backend that uses
// the shared OpenRouter fallback key in memory and can report its bound
// credential source's key-change generation and clear cached model choices.
type openRouterFallbackBackend interface {
	openRouterKeyGeneration() uint64
	clearOpenRouterChoices()
}

func (r *Runner) usesSharedOpenRouterFallback(harness string) bool {
	if r == nil {
		return false
	}
	if reg, ok := r.opts.Backends[harness]; ok {
		if reg.Lifecycle.SharedOpenRouterFallback {
			return true
		}
		if _, ok := reg.Backend.(openRouterFallbackBackend); ok {
			return true
		}
	}
	return builtinRegistration(harness).Lifecycle.SharedOpenRouterFallback
}

func (r *Runner) openRouterFallbackBackend(harness string) openRouterFallbackBackend {
	if r != nil {
		if reg, ok := r.opts.Backends[harness]; ok && reg.Backend != nil {
			if fb, ok := reg.Backend.(openRouterFallbackBackend); ok {
				return fb
			}
		}
	}
	if fb, ok := builtinRegistration(harness).Backend.(openRouterFallbackBackend); ok {
		return fb
	}
	return nil
}

func (r *Runner) sharedOpenRouterFallbackHarnesses() []string {
	if r == nil {
		return nil
	}
	seen := map[string]struct{}{}
	var names []string
	for name := range r.opts.Backends {
		if r.usesSharedOpenRouterFallback(name) {
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	for _, named := range builtinRegistrations() {
		if named.reg.Lifecycle.SharedOpenRouterFallback {
			if _, ok := seen[named.name]; !ok {
				seen[named.name] = struct{}{}
				names = append(names, named.name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func (r *Runner) slotContinuity(backend string) accountSlotContinuity {
	reg, ok := r.opts.Backends[backend]
	if !ok || reg.Backend == nil {
		return nil
	}
	sc, _ := reg.Backend.(accountSlotContinuity)
	return sc
}

func (r *Runner) slotAuthChecker(backend string) accountSlotAuthChecker {
	reg, ok := r.opts.Backends[backend]
	if !ok || reg.Backend == nil {
		return nil
	}
	ac, _ := reg.Backend.(accountSlotAuthChecker)
	return ac
}

func (r *Runner) permissionPolicy(backend string) PermissionPolicy {
	return r.opts.Backends[backend].Permission
}

// heldInternalWorker reports whether rec is a held worker of a backend whose
// held workers start internal turns (LifecyclePolicy.InternalTurns).
func (r *Runner) heldInternalWorker(rec Record) bool {
	return r.lifecycle(rec.Backend).InternalTurns && rec.Parent != nil && rec.heldWorker()
}

// internalPrompt reports whether rec is a worker of such a backend whose
// harness started a turn of its own that the runner stamped but has not opened.
func (r *Runner) internalPrompt(rec Record) bool {
	return r.lifecycle(rec.Backend).InternalTurns && rec.Parent != nil && !rec.TurnOpen && rec.TurnStartedAt != 0
}

func (r *Runner) lifecycle(backend string) LifecyclePolicy {
	return r.opts.Backends[backend].Lifecycle
}

// lifecycleOrDefault reads the runner's registered lifecycle for harness, or
// the built-in declaration when the runner carries no registration for it.
// Minimal embedders and tests construct a runner without the built-in floor.
func (r *Runner) lifecycleOrDefault(harness string) LifecyclePolicy {
	if r != nil {
		if reg, ok := r.opts.Backends[harness]; ok {
			return reg.Lifecycle
		}
	}
	return BuiltinLifecycle(harness)
}

// archiveClosedBackend centralizes archive classification for registered
// backends and legacy aliases that no longer have a live registration.
func (r *Runner) archiveClosedBackend(backend string) bool {
	if r != nil && r.lifecycle(backend).ArchiveAsClosed {
		return true
	}
	return TierRuntimeHarness(backend) != backend
}

// LeadCompactionWSOnly reports whether harness's backend descriptor forces
// ws-managed lead compaction (no native compaction mode).
func LeadCompactionWSOnly(harness string, registries ...map[string]BackendRegistration) bool {
	for _, regs := range registries {
		if reg, ok := regs[harness]; ok {
			return reg.Lifecycle.LeadCompactionWSOnly
		}
	}
	if reg, ok := BuiltinBackendRegistrations()[harness]; ok {
		return reg.Lifecycle.LeadCompactionWSOnly
	}
	return false
}

// MaxMCPToolTimeout is the longest ws MCP tool call harness's backend
// descriptor allows; 0 is unknown or unbounded.
func MaxMCPToolTimeout(harness string, registries ...map[string]BackendRegistration) time.Duration {
	for _, regs := range registries {
		if reg, ok := regs[harness]; ok {
			return reg.Lifecycle.MaxMCPToolTimeout
		}
	}
	if reg, ok := BuiltinBackendRegistrations()[harness]; ok {
		return reg.Lifecycle.MaxMCPToolTimeout
	}
	return 0
}

// WorkerCompactionWSOnly reports whether harness's backend descriptor forces
// ws-managed worker compaction (no native compaction mode).
func WorkerCompactionWSOnly(harness string, registries ...map[string]BackendRegistration) bool {
	for _, regs := range registries {
		if reg, ok := regs[harness]; ok {
			return reg.Lifecycle.WorkerCompactionWSOnly
		}
	}
	if reg, ok := BuiltinBackendRegistrations()[harness]; ok {
		return reg.Lifecycle.WorkerCompactionWSOnly
	}
	return false
}

// EffectiveWorkerCompactionMode normalizes a resolved compaction.worker_mode
// value against the descriptor's WorkerCompactionWSOnly capability.
func EffectiveWorkerCompactionMode(harness, raw string, registries ...map[string]BackendRegistration) string {
	if WorkerCompactionWSOnly(harness, registries...) {
		return wsconfig.CompactionModeWS
	}
	if raw == wsconfig.CompactionModeNative || raw == wsconfig.CompactionModeWS {
		return raw
	}
	return wsconfig.CompactionDefaults[wsconfig.ItemCompactionWorkerMode]
}

// EffectiveLeadCompactionMode normalizes a resolved compaction.lead_mode value
// against the harness descriptor's LeadCompactionWSOnly capability.
func EffectiveLeadCompactionMode(harness, raw string, registries ...map[string]BackendRegistration) string {
	if LeadCompactionWSOnly(harness, registries...) {
		return wsconfig.CompactionModeWS
	}
	if raw == wsconfig.CompactionModeNative {
		return wsconfig.CompactionModeNative
	}
	if raw == wsconfig.CompactionModeWS {
		return wsconfig.CompactionModeWS
	}
	return wsconfig.CompactionDefaults[wsconfig.ItemCompactionLeadMode]
}

// BackendLaunchCompactionPolicy reports whether harness's backend descriptor
// negotiates its hosted compaction owner with the process at launch.
func BackendLaunchCompactionPolicy(harness string, registries ...map[string]BackendRegistration) bool {
	for _, regs := range registries {
		if reg, ok := regs[harness]; ok {
			return reg.LaunchCompactionPolicy
		}
	}
	if reg, ok := BuiltinBackendRegistrations()[harness]; ok {
		return reg.LaunchCompactionPolicy
	}
	return false
}

// SharedSummaryCatalog reports whether harness's summary windows are keyed by
// the public OpenRouter model catalogue.
func SharedSummaryCatalog(harness string, registries ...map[string]BackendRegistration) bool {
	for _, regs := range registries {
		if reg, ok := regs[harness]; ok {
			return reg.SharedSummaryCatalog
		}
	}
	if reg, ok := BuiltinBackendRegistrations()[harness]; ok {
		return reg.SharedSummaryCatalog
	}
	return false
}

// terminalSessionOf is the registered backend's terminal support, nil when it
// has none.
func (r *Runner) terminalSessionOf(backend string) terminalSession {
	ts, _ := r.opts.Backends[backend].Backend.(terminalSession)
	return ts
}

// adoptTerminalSession points rec at a terminal session under rec's own
// backend, which is the resolved profile's target and may differ from the
// harness the terminal ran (a profile override can re-route a lead). A target
// without terminalSession gets the generic adoption: its native mode cleared,
// the session id set.
func (r *Runner) adoptTerminalSession(rec *Record, session string) {
	if ts := r.terminalSessionOf(rec.Backend); ts != nil {
		ts.adoptTerminalSession(rec, session)
		return
	}
	rec.PermissionMode = ""
	rec.SessionID = session
}

// resumeCommand is the shell command that resumes a lead session's harness
// conversation in a terminal, or "" when its backend has none or the
// conversation has none yet.
//
// Deprecated: Explicit terminal handoff is deprecated and scheduled for
// removal in 261124-refactor-remove-terminal-handoff.
func (r *Runner) resumeCommand(rec Record, sessionDir string) string {
	if !rec.Lead {
		return ""
	}
	if ts := r.terminalSessionOf(rec.Backend); ts != nil {
		return ts.terminalResume(rec, sessionDir)
	}
	return ""
}

// projectLiveMode is the display level of a lead with no selection whose
// backend projects its reported native mode (PermissionPolicy.LiveModeProjection):
// live only, never persisted.
func (r *Runner) projectLiveMode(level PermissionLevel, rec Record, source, active string, process bool) PermissionLevel {
	p := r.permissionPolicy(rec.Backend)
	if level == "" && rec.Lead && p.LiveModeProjection && source == "legacy-derived" && process {
		return p.legacyLevelForRole(active, rec.CompanionRole)
	}
	return level
}

// DiscardSpec identifies a harness-native conversation transcript to remove
// from daemon-managed account slot directories.
type DiscardSpec struct {
	// SessionID is the backend-native conversation/thread ID to discard.
	SessionID string
	// AccountSlotID is the recorded slot ID; empty resolves to the implicit default.
	AccountSlotID string
	// SlotConfigDir is the resolved target slot config directory when known.
	SlotConfigDir string
	// ManagedSlotsRoot is <cacheRoot>/dashboard/slots. Implementations must
	// enforce strict containment and never touch unmanaged user homes.
	ManagedSlotsRoot string
	// SearchAllManagedSlots permits scanning sibling slots of the same harness.
	// False restricts deletion to SlotConfigDir / AccountSlotID for migration cleanup.
	SearchAllManagedSlots bool
}

// nativeSessionDiscarder supports safe exact-ID deletion of managed native
// transcripts after discard or migration. Backends without it are no-ops.
type nativeSessionDiscarder interface {
	DiscardNativeSession(ctx context.Context, spec DiscardSpec) error
}

func (r *Runner) nativeDiscarder(backend string) nativeSessionDiscarder {
	reg, ok := r.opts.Backends[backend]
	if !ok || reg.Backend == nil {
		return nil
	}
	d, _ := reg.Backend.(nativeSessionDiscarder)
	return d
}

// nativeOrphanSweeper is optionally implemented by a backend that stores
// per-session native transcripts inside daemon-managed account slots and can
// safely prune unreferenced artifacts whose latest modification time is older
// than cutoff.
type nativeOrphanSweeper interface {
	sweepOrphanNativeSlot(ctx context.Context, slot string, protected map[string]bool, cutoff time.Time) int
}

type namedOrphanSweeper struct {
	harness string
	sweeper nativeOrphanSweeper
}

func (r *Runner) nativeOrphanSweepers() []namedOrphanSweeper {
	var out []namedOrphanSweeper
	if r != nil && len(r.opts.Backends) > 0 {
		names := make([]string, 0, len(r.opts.Backends))
		for name := range r.opts.Backends {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if s, ok := r.opts.Backends[name].Backend.(nativeOrphanSweeper); ok {
				out = append(out, namedOrphanSweeper{harness: name, sweeper: s})
			}
		}
		return out
	}
	for _, value := range builtinRegistrations() {
		if s, ok := value.reg.Backend.(nativeOrphanSweeper); ok {
			out = append(out, namedOrphanSweeper{harness: value.name, sweeper: s})
		}
	}
	return out
}

// grantNativeState computes native reach from registration traits. bound is
// the immutable launch level of a durable file/exec binding, or empty.
func grantNativeState(rec Record, g capabilityGrant, current, bound PermissionLevel, policy LifecyclePolicy) string {
	if g.Authority != "" && !g.Applied {
		return GrantNativePending
	}
	for _, p := range g.Paths {
		if p.Access == GrantAccessWrite && current.rank() < PermissionWorkdirWrite.rank() {
			return GrantNativePending
		}
	}
	if len(g.Commands) > 0 && current == PermissionReadOnly && bound.rank() > PermissionReadOnly.rank() {
		return GrantNativePending
	}
	if policy.DaemonOnlyTools || policy.PerTurnWriteGrants && len(g.Commands) == 0 {
		return GrantNativeApplied
	}
	return grantNativeDaemonOnly(rec.Backend)
}

// isolatedLaunchSupport requires a backend with no native tools or verified
// removal at launch. Refusing permission prompts cannot prevent commands
// allowed by user rules. Minimal registrations inherit the built-in capability.
func (r *Runner) isolatedLaunchSupport(backend string) *ExecCutoverSupport {
	support := r.opts.Backends[backend].ExecCutover
	if support == nil {
		support = builtinRegistration(backend).ExecCutover
	}
	if support == nil || len(support.RejectTools) != 0 {
		return nil
	}
	return support
}

// removesNativeToolsAtLaunch excludes backends that have no tools to remove.
func (r *Runner) removesNativeToolsAtLaunch(backend string) bool {
	support := r.isolatedLaunchSupport(backend)
	return support != nil && !support.NoNativeTools
}
