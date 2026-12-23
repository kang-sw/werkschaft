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
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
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
	ExtChatAccess     []string
	// WhiteboardFirst initializes the new lead's sticky WhiteboardOnly state at
	// creation so pre-chat wake turns run in whiteboard-only mode. Nil
	// defaults to true for non-companion hosted leads; explicit false turns it
	// off. Additive T0.
	WhiteboardFirst *bool
	// WhiteboardSidecar is opt-in for this interactive lead only.
	WhiteboardSidecar    bool
	UserMessagePreRouter bool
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

// create opens a conversation; lead is a lead's spawn choices, spawn a
// spawned conversation's (Runner.Spawn), at most one of them set.
func (r *Runner) create(profile, root string, lead *LeadOptions, spawn *SpawnSpec) (state State, createErr error) {
	var extChatAccess []string
	if lead != nil {
		var err error
		extChatAccess, err = normalizeExtChatAccess(lead.ExtChatAccess)
		if err != nil {
			return State{}, err
		}
	}
	root = strings.TrimSpace(root)
	if !filepath.IsAbs(root) {
		return State{}, badRequest("root must be an absolute path; got %q", root)
	}
	root = filepath.Clean(root)
	if info, err := wsstate.Stat(root); err != nil || !info.IsDir() {
		return State{}, badRequest("root %s is not a directory", root)
	}
	// For direct Runner.Spawn with a parent (not already width-reserved by
	// AgentSpawn), reserve the parent's in-flight spawn slot before taking
	// worktree reservations or holdParentAdmission (selection.admission.RLock):
	// waiting on <-r.expiring[parent] while holding selection.admission.RLock
	// would deadlock against a concurrent SetPermissionLevel on the expiring
	// parent's loop.
	var releaseDirectParent func()
	var claimParent func()
	if spawn != nil && spawn.Parent != nil && spawn.claimWidth == nil {
		if r.IsRouterExplore(spawn.Parent.ReplyID) {
			return State{}, errClosed
		}
		claim, release, err := r.reserveParentSpawn(*spawn.Parent)
		if err != nil {
			return State{}, err
		}
		claimParent = claim
		releaseDirectParent = release
		defer releaseDirectParent()
	}
	// Every path that opens a conversation (agent.spawn, pi.spawn, a lead)
	// holds the worktree's shared release reservation until the conversation
	// is registered, so worktree.release cannot check for bound children in
	// between and then reset and clean under it. It lets go once the
	// conversation is registered, where release counts it: a spawn's first
	// send must not use up release's wait for the lock.
	boundCwd := ""
	if spawn != nil {
		boundCwd = spawn.Cwd
	}
	unlockBound, err := reserveBoundWorktrees(root, boundCwd)
	if err != nil {
		return State{}, boundReservationRefusal(err)
	}
	unlockBound = sync.OnceFunc(unlockBound)
	defer unlockBound()
	rp, err := r.resolve(profile, root)
	if err != nil {
		return State{}, err
	}
	if err := r.checkStoredHarness(rp.Definition.Backend); err != nil {
		return State{}, err
	}
	if rp.Definition.Lead != (lead != nil) {
		if lead == nil {
			return State{}, &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("agent profile %q is a lead profile: a lead session is spawned from the dashboard on this machine", rp.Name)}
		}
		return State{}, badRequest("agent profile %q is not a lead profile (lead: true)", rp.Name)
	}
	spawnerBackend := ""
	if spawn != nil {
		spawnerBackend = spawn.spawnerBackend
		if spawn.silent != nil && spawn.silent.backend != rp.Definition.Backend {
			return State{}, badRequest("explore worker profile backend changed")
		}
	}
	directWork := lead != nil && lead.CompanionRole == companionRoleWork && lead.CompanionWorkDirect
	if lead != nil {
		effectiveProvider := rp.Definition.Provider
		if lead.Provider != "" || directWork {
			effectiveProvider = lead.Provider
		}
		effectiveModel := rp.Definition.Model
		if lead.Model != "" || directWork {
			effectiveModel = lead.Model
		}
		if choice, ok := r.opts.Backends[rp.Definition.Backend].Backend.(leadProviderAdmitter); ok {
			if err := choice.admitLeadProvider(effectiveProvider, effectiveModel); err != nil {
				return State{}, categorized(ErrInvalidProfile, err)
			}
		} else if effectiveProvider != "" {
			return State{}, badRequest("this harness does not take a provider selection")
		}
	}
	if lead == nil {
		// Every worker creation, profile-based or spawned, passes the
		// cross-harness check before anything is minted or written: a
		// spawn for its caller's verified backend, a dashboard or REST
		// creation for none.
		if err := r.admitWorker(rp.Definition.Backend, spawnerBackend); err != nil {
			return State{}, &requestError{status: http.StatusForbidden, msg: err.Error()}
		}
		effectiveProvider := rp.Definition.Provider
		if spawn != nil && spawn.provider != "" {
			effectiveProvider = spawn.provider
		}
		if why := r.workerStartProviderGap(rp.Definition.Backend, effectiveProvider); why != "" {
			return State{}, badRequest("%s", why)
		}
	}
	if lead != nil && lead.ApprovalStrategy == ApprovalStrategyNativeAuto {
		if lead.PermissionLevel != PermissionWorkdirWrite {
			return State{}, badRequest("approval_strategy native_auto requires permission_level workdir-write")
		}
		if !r.supportsNativeClassification(rp.Definition.Backend) {
			return State{}, badRequest("native approval classification is not supported on %s", rp.Definition.Backend)
		}
		if !lead.permissionUser {
			return State{}, &requestError{status: http.StatusForbidden, msg: "only the user may enable approval_strategy \"native_auto\""}
		}
	}
	if lead != nil && lead.PermissionLevel != "" {
		base := Record{Lead: true, Backend: rp.Definition.Backend, CompanionRole: lead.CompanionRole, PermissionMode: rp.Definition.PermissionMode}
		if lead.PermissionMode != "" {
			base.PermissionMode = lead.PermissionMode
		}
		if !r.supportsLeadPermission(base.Backend, lead.PermissionLevel) {
			return State{}, badRequest("permission_level %q is not supported on %s", lead.PermissionLevel, base.Backend)
		}
		if err := authorizePermission(r.legacyLeadPermission(base), lead.PermissionLevel, lead.permissionUser, lead.PermissionFullAck); err != nil {
			return State{}, err
		}
	}
	// Import preparation uses this exact pre-create path and never mints a key,
	// writes a session, or publishes a conversation.
	if lead != nil && lead.prepareImport != nil {
		if _, err := r.opts.LeadKeys.LeadRoot(root); err != nil {
			return State{}, badRequest("a lead session needs a git worktree or a plain folder: %v", err)
		}
		*lead.prepareImport = rp
		return State{}, nil
	}
	// An explicit default and an inherited default have the same stored
	// identity. Check the user's choice before normalization and key creation.
	if spawn != nil && spawn.inlinePlaybook != nil {
		spawn.WebResearchOnly = spawn.WebResearchOnly || spawn.inlinePlaybook.WebResearchOnly
	}
	slot, releaseAdmission, reacquireAdmission, err := r.holdCreateAdmission(rp.Definition, lead, spawn)
	if err != nil {
		return State{}, err
	}
	// Deferred closures over the release variables: the persistent
	// Admit path below drops and reacquires both holds, and each defer
	// must release whichever acquisition is current at return (the
	// dropped ones are no-ops / already-spent OnceFuncs).
	defer func() { releaseAdmission() }()
	var candidate Record
	if spawn != nil && spawn.owned.isPersistent() {
		// Check the actual admitted account and route before minting a key.
		candidate = Record{Model: rp.Definition.Model, Provider: rp.Definition.Provider}
		spawn.apply(&candidate)
		if err := r.checkBoardSidecarReplacement(spawn.owned.persistent.exhausted, rp.Definition.Backend, candidate.Provider, candidate.Model, storedAccountSlotID(slot.id)); err != nil {
			return State{}, err
		}
	}
	durableCreation := r.durableProcess(rp.Definition.Backend)
	releaseDurableCreation := func() {}
	if durableCreation {
		release, err := r.admitDurableTransition()
		if err != nil {
			return State{}, err
		}
		releaseDurableCreation = sync.OnceFunc(release)
	}
	defer func() { releaseDurableCreation() }()
	var key string
	var playbookCredential *PlaybookCredential
	if lead != nil && lead.CompanionRole != "" {
		cks, ok := r.opts.LeadKeys.(CompanionLeadKeyStore)
		if !ok {
			return State{}, badRequest("companion lead sessions require a companion-capable key store")
		}
		if lead.CompanionRole != companionRoleRigStudio {
			if gitRoot, gitErr := r.opts.LeadKeys.LeadRoot(root); gitErr == nil && gitRoot != "" {
				root = gitRoot
			}
		}
		launchCwd := ""
		if lead.CompanionRole == CompanionRoleMiniAssistant {
			launchCwd = distinctLaunchCwd(root, lead.miniCwd)
		}
		if key, err = mintCompanionLeadWithLaunchCwd(cks, root, lead.CompanionRole, launchCwd); err != nil {
			return State{}, fmt.Errorf("mint the companion session key: %w", err)
		}
	} else if lead != nil {
		// A lead key lives at the canonical setup root (a git root or a plain
		// folder), which is then the session's root: its registration and
		// session record must agree.
		if root, err = r.opts.LeadKeys.LeadRoot(root); err != nil {
			return State{}, badRequest("a lead session needs a git worktree or a plain folder: %v", err)
		}
		if lead.migrationSeed != nil && lead.migrationSeed.preallocatedKey != "" {
			key = lead.migrationSeed.preallocatedKey
			if lead.migrationSeed.ensureLead {
				if err := ensureLeadWithLaunchCwd(r.opts.LeadKeys, root, key, ""); err != nil {
					return State{}, fmt.Errorf("ensure the lead session key: %w", err)
				}
			}
		} else if key, err = mintLeadWithLaunchCwd(r.opts.LeadKeys, root, ""); err != nil {
			return State{}, fmt.Errorf("mint the lead session key: %w", err)
		}
	} else if spawn != nil && spawn.silent != nil {
		// A silent worker never owns a recoverable key, even during launch.
		secret := newMCPToken()
		if secret == "" {
			return State{}, errors.New("could not generate private exploration credentials")
		}
		key = routerKeyPrefix + secret
		if route := spawn.silent.board; route != nil {
			if err := route.execution.Bind(key); err != nil {
				return State{}, errors.New("could not bind private whiteboard executor")
			}
			route.bound.Store(true)
		}
	} else {
		launchCwd := ""
		if spawn != nil {
			launchCwd = distinctLaunchCwd(root, spawn.Cwd)
		}
		if spawn != nil && spawn.inlinePlaybook != nil {
			child, ok := r.opts.Keys.(PlaybookChildKeyStore)
			if !ok {
				return State{}, badRequest("%s: playbook key store unavailable", AgentSpawnPlaybookTool)
			}
			var credential PlaybookCredential
			if spawn.owned.isPersistent() && spawn.Playbook == "whiteboard-executor" {
				private, ok := child.(interface {
					MintBoardSidecarChild(root, parentKey string) (string, PlaybookCredential, error)
				})
				if !ok || spawn.inlinePlaybook.Admit == nil || spawn.inlinePlaybook.Role != "worker" ||
					spawn.Parent == nil || spawn.Parent.Kind != ParentLead || spawn.Parent.ReplyID != wsmailbox.ReplyID(spawn.policyKey) ||
					spawn.PermissionLevel != PermissionReadOnly {
					return State{}, badRequest("private whiteboard executor admission unavailable")
				}
				key, credential, err = mintBoardSidecarChildWithLaunchCwd(private, root, spawn.policyKey, launchCwd)
			} else {
				key, credential, err = mintPlaybookChildWithLaunchCwd(child, root, spawn.policyKey, spawn.inlinePlaybook.Role, launchCwd)
			}
			playbookCredential = &credential
		} else if child, ok := r.opts.Keys.(ChildKeyStore); ok && spawn != nil && spawn.policyKey != "" {
			key, err = mintChildKeyWithLaunchCwd(child, root, spawn.policyKey, launchCwd)
		} else {
			key, err = mintKeyWithLaunchCwd(r.opts.Keys, root, launchCwd)
		}
		if err != nil {
			return State{}, fmt.Errorf("mint ws session key: %w", err)
		}
	}
	if spawn != nil && spawn.inlinePlaybook != nil {
		if admit := spawn.inlinePlaybook.Admit; admit != nil {
			if spawn.owned.isPersistent() {
				// Drop both holds so Admit's loop bind cannot deadlock
				// against a permission writer needing the parent lock
				// (or be fenced by a quit). Reacquire revalidates under
				// the original order: parent generation/permission and
				// pinned slot+revision, memory-only; the quota gate
				// reruns below. Failure holds nothing and never reroutes.
				releaseAdmission()
				releaseAdmission = func() {}
				releaseDurableCreation()
				if err := admit(key); err != nil {
					return State{}, fmt.Errorf("admit playbook child: %w", err)
				}
				newSlot, newRelease, err := reacquireAdmission()
				if err != nil {
					return State{}, err
				}
				slot, releaseAdmission = newSlot, newRelease
				if durableCreation {
					release, err := r.admitDurableTransition()
					if err != nil {
						return State{}, err
					}
					releaseDurableCreation = sync.OnceFunc(release)
				}
				if err := r.checkBoardSidecarReplacement(spawn.owned.persistent.exhausted, rp.Definition.Backend, candidate.Provider, candidate.Model, storedAccountSlotID(slot.id)); err != nil {
					return State{}, err
				}
			} else if err := admit(key); err != nil {
				return State{}, fmt.Errorf("admit playbook child: %w", err)
			}
		}
		spawn.SystemPrompt = spawn.inlinePlaybook.Bind(key)
		if spawn.WebResearchOnly && !webResearchPrompt(spawn.SystemPrompt) {
			spawn.SystemPrompt = PlaybookWebResearchOnlyMarker + "\n" + spawn.SystemPrompt
		}
	}
	now := r.opts.Now()
	rec := Record{
		ReplyID:            wsmailbox.ReplyID(key),
		Profile:            rp.Name,
		Backend:            rp.Definition.Backend,
		Provider:           rp.Definition.Provider,
		Root:               root,
		Model:              rp.Definition.Model,
		Effort:             rp.Definition.Effort,
		WSKey:              key,
		PlaybookCredential: playbookCredential,
		Listed:             rp.Definition.ListInIndex,
		CreatedAt:          now.UTC().Format(time.RFC3339),
		// The same instant at nanosecond precision, for the release
		// boundary.
		CreatedUnixNano: now.UnixNano(),
	}
	if lead == nil {
		rec.SpawnerBackend = spawnerBackend
	}
	if lead != nil {
		rec.Lead = true
		rec.TierBundle = lead.TierBundle
		if lead.TierBundle != "" {
			rec.TierBundleTier = lead.TierBundleTier
		}
		if lead.WhiteboardSidecar && r.isChildRecord(rec) {
			return State{}, badRequest("whiteboard_sidecar requires a top-level lead")
		}
		if lead.UserMessagePreRouter && r.isChildRecord(rec) {
			return State{}, badRequest("user_message_pre_router requires a top-level lead")
		}
		rec.BoardSidecarEnabled = lead.WhiteboardSidecar
		rec.WhiteboardOnly = lead.WhiteboardFirst == nil || *lead.WhiteboardFirst
		rec.UserMessagePreRouter = lead.UserMessagePreRouter
		rec.ExtChatAccess = slices.Clone(extChatAccess)
		rec.ConvHistoryAccess = lead.ConvHistoryAccess
		rec.ComputerUseAccess = rec.Parent == nil && lead.ComputerUseAccess
		rec.DashboardControlAccess = lead.DashboardControlAccess
		if lead.CompanionRole != "" {
			rec.Listed = false
			rec.WhiteboardOnly = false
			rec.UserMessagePreRouter = false
			rec.ConvHistoryAccess = false
			rec.ComputerUseAccess = false
			rec.DashboardControlAccess = false
			if lead.CompanionRole == CompanionRoleMiniAssistant && lead.miniCwd != root {
				rec.Cwd = lead.miniCwd
			}
			rec.MiniOwnerReplyID = lead.MiniOwnerReplyID
			rec.CompanionRole = lead.CompanionRole
			rec.CompanionSystemPrompt = lead.CompanionSystemPrompt
		}
		if lead.Provider != "" || directWork {
			rec.Provider = lead.Provider
		}
		rec.PluginIsolation = leadPluginIsolation(lead.PluginIsolation)
		rec.PermissionMode = rp.Definition.PermissionMode
		if lead.Model != "" || directWork {
			rec.Model = lead.Model
		}
		if lead.Effort != "" || directWork {
			rec.Effort = lead.Effort
		}
		if lead.PermissionMode != "" {
			rec.PermissionMode = lead.PermissionMode
		}
		if len(r.opts.Backends[rec.Backend].PermissionModes) == 0 {
			rec.PermissionMode = ""
		}
		if mode := r.companionLaunchMode(rec); mode != "" {
			rec.PermissionMode = mode
		}
		rec.selectPermissionMode(rec.PermissionMode)
	}
	rec.AccountSlotID = storedAccountSlotID(slot.id)
	rec.stampAccountSlot(slot.activeRev)
	if spawn != nil {
		spawn.apply(&rec)
		if rec.RootLeadHarness == "" && rec.Parent != nil {
			rec.RootLeadHarness = r.RootLeadHarness(AgentCaller{Parent: *rec.Parent, Harness: rec.Backend})
		}
	}
	if !wsdashboard.ValidReplyID(rec.ReplyID) {
		return State{}, fmt.Errorf("minted key gives an invalid reply-id %q", rec.ReplyID)
	}
	var stage *CloneStage
	if lead != nil && lead.migrationSeed != nil {
		stage = lead.migrationSeed.stage
	}
	if lead != nil && lead.migrationSeed != nil && lead.migrationSeed.preallocatedKey != "" && stage == nil {
		// A pre-allocated destination key is checked before any session state
		// is written; the job table also keeps destination reply-ids unique.
		dstRef := MigrationSessionRef{ReplyID: rec.ReplyID, WSKey: rec.WSKey, Root: rec.Root}
		if err := r.checkFreshClone(dstRef); err != nil {
			return State{}, err
		}
	}
	if stage != nil {
		if err := stage.begin(r, rec); err != nil {
			return State{}, err
		}
		rec.cloneStaged = true
		defer func() {
			if createErr != nil {
				createErr = errors.Join(createErr, stage.discard())
			}
		}()
	}
	// Fence the fresh address before creating any visible destination state.
	// On success ExecuteSessionMigration owns release through settlement.
	if lead != nil && lead.migrationSeed != nil && lead.migrationSeed.holdDuringMigration {
		r.fenceMigrationDestination(rec.ReplyID)
		defer func() {
			if createErr != nil {
				r.finishMigrationRouting("", rec.ReplyID, false)
			}
		}()
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if rec.silent != nil {
		dir = rec.silent.dir
	} else if stage == nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return State{}, err
		}
	}
	imported := lead != nil && lead.importStagingDir != ""
	migrated := lead != nil && lead.migrationSeed != nil
	if imported || migrated && stage == nil {
		defer func() {
			if createErr != nil {
				createErr = errors.Join(createErr, r.rollbackImportedLead(rec.ReplyID, dir))
			}
		}()
	}
	if lead != nil && lead.PermissionLevel != "" {
		strategyMode := strategyClear
		mode := r.permissionPolicy(rec.Backend).nativeMode(lead.PermissionLevel)
		if lead.ApprovalStrategy == ApprovalStrategyNativeAuto {
			strategyMode, mode = strategySetNativeAuto, "auto"
		}
		if stage != nil {
			stage.permission, stage.strategy = lead.PermissionLevel, strategyMode
		} else if err := r.writePermissionSelectionStrategy(rec.ReplyID, dir, lead.PermissionLevel, strategyMode); err != nil {
			return State{}, err
		}
		if mode != "" {
			rec.PermissionMode = mode
			rec.selectPermissionMode(mode)
		}
	}
	if spawn != nil && spawn.PermissionLevel != "" && spawn.silent == nil {
		writer := r.writeGenericPermissionSelection
		if spawn.delegatedAuthority {
			writer = r.writeDelegatedPermissionSelection
		}
		if err := writer(rec.ReplyID, dir, spawn.PermissionLevel); err != nil {
			return State{}, err
		}
	}
	if spawn != nil && spawn.SystemPrompt != "" {
		if err := writeFileAtomic(filepath.Join(dir, systemPromptFile), []byte(spawn.SystemPrompt), 0o600); err != nil {
			return State{}, err
		}
	}
	assignedLabel := ""
	// Serialize label selection through publication, so concurrent creates see each other.
	if stage != nil {
		stage.label = lead.Label
	} else if lead != nil && lead.HireRequestID == "" && lead.HireLabel == "" && lead.CompanionRole == "" {
		r.leadLabelMu.Lock()
		defer r.leadLabelMu.Unlock()
		assignedLabel, err = r.assignLeadLabelLocked(rec, dir, lead.Label)
		if err != nil {
			return State{}, err
		}
	}
	if lead != nil && lead.HireRequestID != "" {
		if err := r.markHired(rec.ReplyID, lead.HireRequestID, lead.HireLabel); err != nil {
			return State{}, err
		}
	}
	if imported {
		if err := moveImportFiles(lead.importStagingDir, dir); err != nil {
			return State{}, err
		}
	}
	if migrated {
		seed := lead.migrationSeed
		checkpoint := seed.checkpoint
		if seed.notice.SourceReplyID != "" && rec.ReplyID != "" && seed.notice.SourceReplyID != rec.ReplyID {
			checkpoint, _ = rewriteMigrationAttachmentURLs(checkpoint, seed.notice.SourceReplyID, rec.ReplyID)
		}
		rec.PendingCompaction = &PendingCompaction{
			Note:          strings.TrimSpace(checkpoint),
			RestoreBundle: true,
			Origin:        migrationCompactionOrigin,
		}
		notice := seed.notice
		notice.TargetRoot = rec.Root
		rec.MigrationNotice = &notice
	}
	if err := r.persistAgentRecord(dir, rec); err != nil {
		if assignedLabel != "" && !imported && !migrated {
			var cleanup error
			if r.rollbackLeadLabel != nil {
				cleanup = r.rollbackLeadLabel(rec.ReplyID)
			} else if r.meta != nil {
				cleanup = r.meta.SetLabel(context.Background(), rec.ReplyID, "")
			} else {
				cleanup = wsdashboard.WriteSessionLabel(dir, "")
			}
			err = errors.Join(err, cleanup)
		}
		return State{}, err
	}
	var seed []wslive.SlashCommand
	if rec.Lead && (rec.CompanionRole == "" || rec.CompanionRole == companionRoleWork) {
		// A new lead (including the Mobile Full Lead companion-work Brain)
		// offers its playbook commands before its process first reports the
		// harness's own.
		seed = r.withPlaybookCommands(rec, r.lastCommands(rec))
	}
	var claimWidth func()
	spawnPending := false
	if spawn != nil {
		claimWidth = spawn.claimWidth
		// A direct Runner.Spawn's own reservation (claimParent, reserved
		// above when claimWidth is nil) owes the same pending-first-send
		// settlement as an agent.spawn width reservation: without it a
		// tree stop collecting this subtree could retire the child
		// before its first message was admitted.
		spawnPending = claimWidth != nil || claimParent != nil
		if spawn.collectionMember != nil {
			spawn.collectionMember.enroll(rec)
		}
	}
	if claimWidth == nil {
		claimWidth = claimParent
	}
	var c *conv
	if migrated && lead.migrationSeed.holdDuringMigration {
		c = r.startConvWithMigrationHold(rec, seed, spawnPending, claimWidth)
		if stage != nil {
			stage.owner = c
		}
	} else {
		c = r.startConvWith(rec, seed, spawnPending, claimWidth, nil)
	}
	if assignedLabel != "" {
		if r.createdLeadLabels == nil {
			r.createdLeadLabels = map[string]string{}
		}
		r.createdLeadLabels[rec.ReplyID] = assignedLabel
	}
	releaseDurableCreation()
	unlockBound()
	if c.silent != nil {
		if r.resident(c.id) != c {
			return State{}, errClosed
		}
		// The silent path never passes through spawned(), which is what
		// clears spawnPending: clear it here (and wake any tree-stop
		// settlement) so a silent child's pending flag cannot leak and
		// strand a later settlement. Its first turn still starts only
		// from signalInbox below, through the router loop.
		c.mu.Lock()
		c.spawnPending = false
		c.syncStateLocked()
		c.mu.Unlock()
		c.r.broadcastSpawnChange()
		c.signalInbox()
		return c.state(), nil
	}
	if spawn != nil {
		return r.spawned(c, spawn.Prompt, spawn.owned)
	}
	if rec.ComputerUseAccess {
		r.prepareComputerUse()
	}
	st := c.state()
	if assignedLabel != "" {
		st.Label = assignedLabel
	}
	return st, nil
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
		spec.sessionConfig = c.sessionConfigProvider()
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
