// runner_create.go holds conversation creation and backend resolution.
package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type requestError struct {
	status int
	msg    string
}

func (e *requestError) Error() string { return e.msg }

// HTTPStatus exposes the HTTP status code to sibling packages without importing wsagent.
func (e *requestError) HTTPStatus() int { return e.status }

func badRequest(format string, args ...any) error {
	return &requestError{status: http.StatusBadRequest, msg: fmt.Sprintf(format, args...)}
}

var errUnknown = &requestError{status: http.StatusNotFound, msg: "unknown agent conversation"}
var errClosed = &requestError{status: http.StatusConflict, msg: "the conversation is closed"}
var errHandedOff = &requestError{status: http.StatusConflict, msg: "the session was handed to a terminal: it runs there, not in the dashboard"}

// endedError is the refusal of a write to a conversation no loop serves.
var errPiRetired = &requestError{status: http.StatusConflict, msg: "the Pi harness is retired; its sessions are available as history"}

// Retained name check: legacy profile and record backend (TestRetiredPiProfileRemainsReadable).
func endedError(rec Record) error {
	if rec.Backend == BackendPi {
		return errPiRetired
	}
	if rec.ClosedAt == "" && rec.handedOff() {
		return errHandedOff
	}
	return errClosed
}

// distinctLaunchCwd is the cwd a launch records on its new key: the
// explicit launch working directory, cleaned, when it is absolute and
// differs from the key's root. Empty (unknown, fail-open) when the launch
// shape carries no cwd, when it is not absolute, or when cwd == root by
// construction (a worktree-only spawn, a same-root lead): no binding is
// synthesized for those shapes.
func distinctLaunchCwd(root, cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	cwd = filepath.Clean(cwd)
	if cwd == filepath.Clean(strings.TrimSpace(root)) {
		return ""
	}
	return cwd
}

// The launch-cwd mint helpers prefer a store's optional WithCwd form
// (runner.go) per launch and fall back to the plain mint/ensure otherwise.
// They never mutate shared store state to carry the cwd.
func mintKeyWithLaunchCwd(ks KeyStore, root, cwd string) (string, error) {
	if withCwd, ok := ks.(MintCwdKeyStore); ok {
		return withCwd.MintWithCwd(root, cwd)
	}
	return ks.Mint(root)
}

func mintChildKeyWithLaunchCwd(ks ChildKeyStore, root, parentKey, cwd string) (string, error) {
	if withCwd, ok := ks.(ChildMintCwdKeyStore); ok {
		return withCwd.MintChildWithCwd(root, parentKey, cwd)
	}
	return ks.MintChild(root, parentKey)
}

func mintPlaybookChildWithLaunchCwd(ks PlaybookChildKeyStore, root, parentKey, role, cwd string) (string, PlaybookCredential, error) {
	if withCwd, ok := ks.(PlaybookMintCwdKeyStore); ok {
		return withCwd.MintPlaybookChildWithCwd(root, parentKey, role, cwd)
	}
	return ks.MintPlaybookChild(root, parentKey, role)
}

func mintBoardSidecarChildWithLaunchCwd(ks interface {
	MintBoardSidecarChild(root, parentKey string) (string, PlaybookCredential, error)
}, root, parentKey, cwd string) (string, PlaybookCredential, error) {
	if withCwd, ok := ks.(PlaybookMintCwdKeyStore); ok {
		return withCwd.MintBoardSidecarChildWithCwd(root, parentKey, cwd)
	}
	return ks.MintBoardSidecarChild(root, parentKey)
}

func mintLeadWithLaunchCwd(ks LeadKeyStore, root, cwd string) (string, error) {
	if withCwd, ok := ks.(LeadMintCwdKeyStore); ok {
		return withCwd.MintLeadWithCwd(root, cwd)
	}
	return ks.MintLead(root)
}

// cloneLeadKeyStore is optional so legacy stores retain ordinary lead minting.
// The production store uses this trusted intention only for a new clone claim.
type cloneLeadKeyStore interface {
	MintCloneLeadWithCwd(root, cwd string) (string, error)
}

func mintCloneLeadWithLaunchCwd(ks LeadKeyStore, root, cwd string) (string, error) {
	if clones, ok := ks.(cloneLeadKeyStore); ok {
		return clones.MintCloneLeadWithCwd(root, cwd)
	}
	return mintLeadWithLaunchCwd(ks, root, cwd)
}

func ensureLeadWithLaunchCwd(ks LeadKeyStore, root, key, cwd string) error {
	if withCwd, ok := ks.(LeadMintCwdKeyStore); ok {
		return withCwd.EnsureLeadWithCwd(root, key, cwd)
	}
	return ks.EnsureLead(root, key)
}

func mintCompanionLeadWithLaunchCwd(ks CompanionLeadKeyStore, root, role, cwd string) (string, error) {
	if withCwd, ok := ks.(CompanionMintCwdKeyStore); ok {
		return withCwd.MintCompanionLeadWithCwd(root, role, cwd)
	}
	return ks.MintCompanionLead(root, role)
}

// LeadOptions are a lead conversation's spawn choices; an empty one takes
// the profile's value (the harness default when it has none), except for
// an exact direct Work binding.
type LeadOptions struct {
	TierBundle     string
	TierBundleTier string
	Label          string
	// HireRequestID and HireLabel are set only by CreateHireLead, never HTTP.
	HireRequestID string
	HireLabel     string
	// CompanionRole and CompanionSystemPrompt are set only by internal daemon
	// companion session launch ("companion-body" or "companion-work"), never HTTP.
	// miniCwd retains the owner's process directory when key minting canonicalizes
	// the setup root. Only MiniManager supplies it.
	miniCwd               string
	MiniOwnerReplyID      string
	CompanionRole         string
	CompanionSystemPrompt string
	// CompanionHandoffSource stages this internal recipient without starting
	// it or allowing startup adoption until CommitCompanionHandoff publishes it.
	CompanionHandoffSource string
	// CompanionWorkDirect preserves exact model, provider and effort, including
	// empty values, only for internal companion-work launches. Never HTTP.
	CompanionWorkDirect bool
	Model               string
	Provider            string
	Effort              string
	PermissionMode      string
	PluginIsolation     string
	// AccountSlotID selects the harness account slot for the new lead (empty
	// uses the harness's active default slot). Additive T0 field.
	AccountSlotID string
	// ConvHistoryAccess opts the new lead into conv.* MCP tools. Additive T0.
	ConvHistoryAccess bool
	// ComputerUseAccess opts only a new top-level lead into desktop control.
	ComputerUseAccess bool
	// ComputerUseRemoteAccess opts only a new top-level lead into remote
	// desktop control over ComputerUseRemoteProfile, which must name a
	// configured exec.lock_profiles entry; the profile is ignored when the
	// remote bit is off.
	ComputerUseRemoteAccess  bool
	ComputerUseRemoteProfile string
	// CurlSlotGrants are explicit-grant HTTP auth slot IDs for a new top-level
	// interactive lead only; each must pass the registered slot validator.
	CurlSlotGrants []string
	ExtChatAccess  []string
	// WhiteboardFirst initializes the new lead's sticky WhiteboardOnly state at
	// creation so pre-chat wake turns run in whiteboard-only mode. Nil
	// defaults to true for non-companion hosted leads; explicit false turns it
	// off. Additive T0.
	WhiteboardFirst *bool
	// WhiteboardSidecar is opt-in for this interactive lead only.
	WhiteboardSidecar    bool
	UserMessagePreRouter bool
	// WorkflowMode selects an optional per-session workflow.mode override
	// ("wsflow" or "vanilla") written to ScopeSession before first launch.
	// Empty preserves workspace default inheritance. Additive T0.
	WorkflowMode string
	// WorkflowPreferSubagent selects an optional per-session
	// workflow.prefer_subagent override (exactly "on" or "off") written to
	// ScopeSession before first launch, sharing WorkflowMode's rollback.
	// Empty preserves cascade inheritance. Additive T0.
	WorkflowPreferSubagent string
	// Common intent is transient; selection is stored separately from Record.
	PermissionLevel        PermissionLevel
	ApprovalStrategy       ApprovalStrategy
	PermissionFullAck      bool
	permissionUser         bool // set by the trusted control owner, never request JSON
	DashboardControlAccess bool
	importStagingDir       string
	// prepareImport returns after all create preflight checks, before key minting.
	prepareImport *ResolvedProfile
	// migrationSeed is set only by createMigratedLead for cross-workspace Clone/Move.
	migrationSeed *migrationSeed
}

// leadPluginIsolation supplies the additive field's legacy default.
func leadPluginIsolation(value string) string {
	if value == "" {
		return "default"
	}
	return value
}

// Create opens a conversation of profile bound to root. It resolves and
// checks the profile (backend, instruction file) now, so a bad launch fails
// here; the process itself starts on the first send. A lead profile is
// refused: its conversations open through CreateLead, behind the trusted
// gate.
func (r *Runner) Create(profile, root string) (State, error) {
	return r.create(profile, root, nil, nil)
}

// CreateLead opens a hosted lead session of harness backend on root, with
// the builtin lead profile of that harness (or the user's definition of the
// same name). The caller has passed the trusted gate.
func (r *Runner) CreateLead(backend, root string, opts LeadOptions) (State, error) {
	if opts.CompanionHandoffSource != "" {
		// Explicit source close and recipient creation share the lifecycle
		// fence, so finishClose cannot miss a recipient created afterward.
		r.resumeMu.Lock()
		defer r.resumeMu.Unlock()
		source, ok := r.recordOf(opts.CompanionHandoffSource)
		if !ok || source.ClosedAt != "" || source.handedOff() || !source.CompanionHandoffHeld ||
			source.CompanionHandoffSource != "" || source.CompanionHandoffTarget != "" ||
			opts.CompanionRole == "" || source.CompanionRole != opts.CompanionRole {
			return State{}, badRequest("companion handoff source is not held")
		}
	}
	profile, opts, err := r.prepareLeadOptions(backend, opts)
	if err != nil {
		return State{}, err
	}
	return r.create(profile, root, &opts, nil)
}

func (r *Runner) prepareLeadOptions(backend string, opts LeadOptions) (string, LeadOptions, error) {
	backend = wsconfig.DirectTierHarness(strings.TrimSpace(backend))
	label, err := wsdashboard.NewSessionLabel(opts.Label)
	if err != nil {
		return "", opts, badRequest("%s", err)
	}
	opts.Label = label
	if opts.WhiteboardSidecar && (opts.CompanionRole != "" || opts.HireRequestID != "" || opts.migrationSeed != nil) {
		return "", opts, badRequest("whiteboard_sidecar requires an interactive top-level lead")
	}
	if opts.WhiteboardSidecar && opts.WhiteboardFirst != nil && !*opts.WhiteboardFirst {
		return "", opts, badRequest("whiteboard_sidecar requires whiteboard_first")
	}
	if opts.UserMessagePreRouter && (opts.CompanionRole != "" || opts.HireRequestID != "") {
		return "", opts, badRequest("user_message_pre_router requires an interactive top-level lead")
	}
	opts.WorkflowMode = strings.ToLower(strings.TrimSpace(opts.WorkflowMode))
	if opts.WorkflowMode != "" {
		if opts.CompanionRole != "" || opts.HireRequestID != "" {
			return "", opts, badRequest("workflow_mode requires an interactive top-level lead")
		}
		if !wsflowmode.IsValid(wsflowmode.ModeID(opts.WorkflowMode)) {
			return "", opts, badRequest("invalid workflow_mode %q", opts.WorkflowMode)
		}
	}
	if opts.WorkflowPreferSubagent != "" {
		if opts.CompanionRole != "" || opts.HireRequestID != "" {
			return "", opts, badRequest("workflow_prefer_subagent requires an interactive top-level lead")
		}
		if !validWorkflowPreferSubagent(opts.WorkflowPreferSubagent) {
			return "", opts, badRequest("invalid workflow_prefer_subagent %q; want on or off", opts.WorkflowPreferSubagent)
		}
	}
	if opts.CompanionRole == companionRoleRigStudio {
		mode, err := r.RigStudioPermissionMode(strings.TrimSpace(backend))
		if err != nil {
			return "", opts, err
		}
		opts.PermissionMode, opts.PermissionLevel = mode, ""
		opts.ApprovalStrategy = ""
	}
	if opts.CompanionRole != "" && opts.ApprovalStrategy != "" {
		return "", opts, badRequest("approval_strategy does not apply to companion sessions")
	}
	if opts.ApprovalStrategy != "" && opts.ApprovalStrategy != ApprovalStrategyManual && opts.ApprovalStrategy != ApprovalStrategyNativeAuto {
		return "", opts, badRequest("approval_strategy must be manual or native_auto")
	}
	profile := LeadProfileFor(strings.TrimSpace(backend), r.opts.Backends)
	if profile == "" {
		return "", opts, categorized(ErrInvalidProfile, badRequest("harness must be one of %s; got %q", strings.Join(r.leadHarnesses(), ", "), backend))
	}
	if err := r.checkExplicitHarness(backend); err != nil {
		return "", opts, err
	}
	if opts.Model != "" && !modelPattern.MatchString(opts.Model) {
		return "", opts, categorized(ErrInvalidProfile, badRequest("model %q must match %s", opts.Model, modelPattern.String()))
	}
	if opts.Effort != "" && !effortPattern.MatchString(opts.Effort) {
		return "", opts, categorized(ErrInvalidProfile, badRequest("effort %q must be a lowercase word", opts.Effort))
	}
	modes := permissionModes(strings.TrimSpace(backend), []map[string]BackendRegistration{r.opts.Backends})
	if opts.PermissionMode != "" && !slices.Contains(modes, opts.PermissionMode) {
		return "", opts, categorized(ErrInvalidProfile, badRequest("permission_mode %q must be one of %s", opts.PermissionMode, strings.Join(modes, ", ")))
	}
	opts.PluginIsolation = leadPluginIsolation(opts.PluginIsolation)
	if opts.PluginIsolation != "default" && opts.PluginIsolation != "isolated" {
		return "", opts, categorized(ErrInvalidProfile, badRequest("plugin_isolation must be default or isolated; got %q", opts.PluginIsolation))
	}
	if opts.AccountSlotID != "" {
		slotID := wscred.NormalizeAccountSlotID(opts.AccountSlotID)
		if !wscred.ValidAccountSlotID(slotID) {
			return "", opts, categorized(ErrInvalidProfile, badRequest("account_slot_id %q is invalid", opts.AccountSlotID))
		}
		if r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(strings.TrimSpace(backend)) {
			if _, ok := r.opts.AccountSlots.ResolveSlot(strings.TrimSpace(backend), slotID); !ok {
				return "", opts, categorized(ErrInvalidProfile, badRequest("account_slot_id %q is not registered for %s", opts.AccountSlotID, strings.TrimSpace(backend)))
			}
		}
	}
	return profile, opts, nil
}

// lastCommands is the command list in the persisted snapshot of the
// newest other hosted lead session of rec's root and profile that has
// one; nil when none has. A new lead's process starts only at its first
// send, and the composer offers commands only from the snapshot's list,
// so without this an empty session would offer none until then.
func (r *Runner) lastCommands(rec Record) []wslive.SlashCommand {
	r.mu.Lock()
	recs := make([]Record, 0, len(r.convs)+len(r.closedIndex))
	commands := map[string][]wslive.SlashCommand{}
	commandsLoaded := map[string]bool{}
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	for _, summary := range r.closedIndex {
		prev := summary.record()
		recs = append(recs, prev)
		commands[prev.ReplyID] = slices.Clone(summary.commands)
		commandsLoaded[prev.ReplyID] = summary.commandsLoaded
	}
	r.mu.Unlock()
	for _, c := range convs {
		prev := c.record()
		recs = append(recs, prev)
		cached := c.cachedCommands()
		commands[prev.ReplyID] = cached
		commandsLoaded[prev.ReplyID] = len(cached) > 0
	}
	recs = slices.DeleteFunc(recs, func(prev Record) bool {
		return !prev.Lead || prev.ReplyID == rec.ReplyID || prev.Root != rec.Root || prev.Profile != rec.Profile || prev.Backend != rec.Backend
	})
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].CreatedAt != recs[j].CreatedAt {
			return recs[i].CreatedAt > recs[j].CreatedAt
		}
		return recs[i].ReplyID > recs[j].ReplyID
	})
	for _, prev := range recs {
		if list := commands[prev.ReplyID]; len(list) > 0 {
			return list
		}
		if commandsLoaded[prev.ReplyID] {
			continue
		}
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(r.opts.Dir, prev.ReplyID)))
		if err == nil {
			r.rememberClosedCommands(prev.ReplyID, snap.Commands)
			if len(snap.Commands) > 0 {
				return snap.Commands
			}
		} else if errors.Is(err, os.ErrNotExist) {
			r.rememberClosedCommands(prev.ReplyID, nil)
		}
	}
	return nil
}

func (r *Runner) mcpCommand(durable bool) func(string) (MCPCommand, error) {
	if durable && r.opts.DaemonMCP != nil {
		return r.opts.DaemonMCP
	}
	return r.opts.WSMCP
}

// resolve resolves profile through root and checks everything a launch
// needs: a backend this daemon has, an existing instruction file, and a
// ws-mcp command when the profile allows ws tools.
// Retained name check: legacy profile and record backend (TestRetiredPiProfileRemainsReadable).
func (r *Runner) resolve(profile, root string) (ResolvedProfile, error) {
	var rp ResolvedProfile
	var err error
	if r.fixedProfile != nil {
		if profile != r.fixedProfile.Name {
			return ResolvedProfile{}, badRequest("private answer runner profile mismatch")
		}
		rp = *r.fixedProfile
	} else {
		rp, err = ResolveProfile(r.opts.Config, root, strings.TrimSpace(profile), r.opts.Backends)
	}
	if err != nil {
		return ResolvedProfile{}, categorized(ErrInvalidProfile, badRequest("%v", err))
	}
	if rp.Definition.Backend == BackendPi {
		return ResolvedProfile{}, errPiRetired
	}
	if _, err := r.backend(rp.Name, rp.Definition.Backend); err != nil {
		return ResolvedProfile{}, err
	}
	if path := rp.Definition.InstructionsPath(root); path != "" {
		info, err := wsstate.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return ResolvedProfile{}, categorized(ErrInvalidProfile, badRequest("agent profile %q: instruction file %s does not exist", rp.Name, path))
		}
	}
	durable := r.durableProcess(rp.Definition.Backend)
	mcp := r.mcpCommand(durable)
	if len(rp.Definition.WSTools) > 0 && mcp == nil {
		return ResolvedProfile{}, categorized(ErrInvalidProfile, badRequest("agent profile %q allows ws tools, but this daemon cannot attach ws-mcp", rp.Name))
	}
	if !rp.Definition.Lead && mcp != nil && !slices.Contains(rp.Definition.WSTools, "compact") {
		rp.Definition.WSTools = append(slices.Clone(rp.Definition.WSTools), "compact")
	}
	if rp.Definition.Lead && durable && r.opts.LeadKeys == nil {
		return ResolvedProfile{}, categorized(ErrInvalidProfile, badRequest("agent profile %q requires a lead key store", rp.Name))
	}
	if rp.Definition.Lead && !durable && (r.opts.LeadKeys == nil || r.opts.Holders == nil) {
		return ResolvedProfile{}, categorized(ErrInvalidProfile, badRequest("agent profile %q is a lead profile, but this daemon runs no session holders", rp.Name))
	}
	return rp, nil
}

// backend is shared by profile validation and both launch paths. Keep
// unavailable backends explicit, including when rejoining a held process.
func (r *Runner) backend(profile, name string) (Backend, error) {
	backend := r.opts.Backends[name].Backend
	if backend == nil {
		return nil, categorized(ErrBackendUnavailable, badRequest("agent profile %q: backend %q is not available in this daemon", profile, name))
	}
	return backend, nil
}

func (c *conv) startBackend(spec StartSpec) (Process, error) {
	backend, err := c.r.backend(c.rec.Profile, c.rec.Backend)
	if err != nil {
		return nil, err
	}
	if c.r.lifecycle(c.rec.Backend).RestoreUsage &&
		(c.r.durableProcess(c.rec.Backend) || spec.Holder != nil && spec.Holder.id != "") {
		spec.restoredUsage = c.live.st.Snapshot(c.live.now().UnixMilli()).Usage
	}
	if sink := c.r.opts.AuditSink; sink != nil && !spec.silentReport {
		class := wsaudit.SessionHostedChild
		if spec.Lead != nil {
			class = wsaudit.SessionHostedLead
		}
		spec.audit = &auditTap{Session: wsaudit.Session{ID: c.rec.ReplyID, Class: class}, Sink: sink, Log: c.r.opts.Log}
	}
	start := backend.Start
	// Non-durable starts use the runner's start context, which BeginShutdown
	// cancels; their backends use it only for the open handshake. A durable
	// loop keeps context.Background(): startLoop stores it as the in-process
	// loop's lifetime, which only the durable Full Quit fence may end. A
	// loop backend supplied without ProcessDurable (WerkBackend.Start) keeps
	// it for the same reason. A holder attach (a rejoin of a live process)
	// runs no handshake and is never refused or cancelled: failing it would
	// settle the open turn and revoke the live holder's credentials
	// (recoveryFailed), which is the harm shutdown deferral avoids.
	ctx := context.Background()
	durable := c.r.durableProcess(c.rec.Backend)
	attach := spec.Holder != nil && spec.Holder.id != ""
	if !durable && !attach {
		if c.r.stopping.Load() {
			return nil, errRunnerStopping
		}
		if _, loop := backend.(durableStarter); !loop && c.r.startCtx != nil {
			ctx = c.r.startCtx
		}
	}
	if durable {
		ds, ok := backend.(durableStarter)
		if !ok {
			return nil, categorized(ErrLaunchFailed, errors.New("the backend has no durable process"))
		}
		start = ds.startLoop
		spec.closedTurnID = c.rec.DurableClosedTurnID
		spec.recoverExec = c.r.recoverModelExec(c.rec.ReplyID, c.rec.OpenGen)
		spec.compactState = c.r.compactionState(c.rec.ReplyID)
		spec.summarizeCompaction = c.werkCompactionSummarizer()
		replyID := c.rec.ReplyID
		spec.priorSummary = func(ctx context.Context) *wscompact.LeadSummary {
			return c.r.loadPriorCompactionSummary(ctx, replyID)
		}
		spec.sessionSecret = c.rec.WSKey
		spec.liveTokens = c.r.LiveTokens
		spec.sessionConfig = c.sessionConfigProvider()
	}
	if !attach {
		if spec.shardVersions == nil {
			spec.shardVersions = &c.r.shardVersions
		}
		if spec.shardLog == nil {
			spec.shardLog = c.r.opts.Log
		}
		if spec.mcpConfigDir == "" && c.r.opts.Dir != "" {
			spec.mcpConfigDir = mcpConfigTempDir(c.r.opts.Dir)
		}
		if spec.mcpConfigInstance == "" {
			spec.mcpConfigInstance = c.r.instance
		}
	}
	if !attach && spec.Holder != nil {
		// Fresh holder starts observe runner cancellation between admission
		// attempts through the existing shardStartErr hook; shard backends
		// replace it with their own ctx.Err inside Start.
		if spec.Holder.shardStartErr == nil {
			spec.Holder.shardStartErr = ctx.Err
		}
		if adapter, ok := backend.(interface{ configureShard(*conv, StartSpec) }); ok {
			adapter.configureShard(c, spec)
		}
		required, ok := backend.(interface{ requiresShard(StartSpec) bool })
		if spec.Holder.shardEnabled || ok && required.requiresShard(spec) {
			spec.Holder.slotCredGen = c.r.slotCredGen
		}
	}
	if !attach && !durable && !spec.Ephemeral && !spec.silentReport && BackendLaunchCompactionPolicy(c.rec.Backend, c.r.opts.Backends) {
		spec.wsManagedCompaction = c.configuredPiCompaction()
	}
	proc, err := start(ctx, spec)
	if err != nil && !durable && !attach && c.r.stopping.Load() {
		// Once stopping, every start failure is a shutdown deferral whatever
		// the backend returned (ctx.Err(), an exit while opening, an MCP
		// connect timeout against the closing listener).
		return nil, fmt.Errorf("%w: %w", errRunnerStopping, err)
	}
	return proc, categorized(ErrLaunchFailed, err)
}

func (c *conv) sessionConfigProvider() func() (wsconfig.Options, wsconfig.SessionReader, string) {
	if c.r.fixedProfile != nil {
		// Private fixed-profile runners do not read layered session config.
		return nil
	}
	return func() (wsconfig.Options, wsconfig.SessionReader, string) {
		rec := c.record()
		cfg := c.r.opts.Config
		cfg.RepoRoot = rec.Root
		if roots, ok := c.r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
			if root, found := roots.Root(rec.WSKey); found {
				cfg.RepoRoot = root
			}
		}
		reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
		return cfg, reader, rec.WSKey
	}
}

// SetLeadLabelInitializer binds the daemon label cache before serving requests.
func (r *Runner) SetLeadLabelInitializer(fn func(string, string, map[string]struct{}) (string, error), rollback func(string) error) {
	r.rollbackLeadLabel = rollback
	r.initializeLeadLabel = fn
}

// Caller holds leadLabelMu through publication of the assigned label.
func (r *Runner) assignLeadLabelLocked(rec Record, dir, label string) (string, error) {
	active, used := map[string]struct{}{}, map[string]struct{}{}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		prev := c.record()
		if prev.ClosedAt == "" && prev.ReplyID != rec.ReplyID {
			active[prev.ReplyID] = struct{}{}
			used[prev.Label] = struct{}{}
			used[r.createdLeadLabels[prev.ReplyID]] = struct{}{}
		}
	}
	for id := range r.createdLeadLabels {
		if _, ok := active[id]; !ok {
			delete(r.createdLeadLabels, id)
		}
	}
	var err error
	if r.initializeLeadLabel != nil {
		label, err = r.initializeLeadLabel(rec.ReplyID, label, active)
	} else {
		label = wsdashboard.UniqueSessionLabel(label, used)
		if r.meta != nil {
			err = r.meta.SetLabel(context.Background(), rec.ReplyID, label)
		} else {
			err = wsdashboard.WriteSessionLabel(dir, label)
		}
	}
	if err != nil {
		return "", err
	}
	return label, nil
}
