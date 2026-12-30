// runner_create_flow.go holds Runner.create conversation creation flow.
package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// leadKeyDeleter is an optional key store hook used to roll back a freshly
// minted unused lead key when CreateLead fails downstream.
type leadKeyDeleter interface {
	DeleteLeadKey(key string) error
}

func (r *Runner) leadKeyDeleter() leadKeyDeleter {
	if r == nil {
		return nil
	}
	if d, ok := r.opts.LeadKeys.(leadKeyDeleter); ok {
		return d
	}
	if d, ok := r.opts.Keys.(leadKeyDeleter); ok {
		return d
	}
	return nil
}

// leadSessionOverride is one create-time ScopeSession override written for a
// new lead before its first launch; prior/hadPrior record a preallocated
// key's earlier value for rollback.
type leadSessionOverride struct {
	item, value, field string
	prior              string
	hadPrior           bool
}

// leadSessionOverrides lists lead's create-time session overrides in write
// order (workflow_mode first, then workflow_prefer_subagent).
func leadSessionOverrides(lead *LeadOptions) []leadSessionOverride {
	if lead == nil {
		return nil
	}
	var out []leadSessionOverride
	if lead.WorkflowMode != "" {
		out = append(out, leadSessionOverride{item: wsconfig.ItemWorkflowMode, value: lead.WorkflowMode, field: "workflow_mode"})
	}
	if lead.WorkflowPreferSubagent != "" {
		out = append(out, leadSessionOverride{item: wsconfig.ItemWorkflowPreferSubagent, value: lead.WorkflowPreferSubagent, field: "workflow_prefer_subagent"})
	}
	return out
}

// create opens a conversation; lead is a lead's spawn choices, spawn a
// spawned conversation's (Runner.Spawn), at most one of them set.
func (r *Runner) create(profile, root string, lead *LeadOptions, spawn *SpawnSpec) (state State, createErr error) {
	var extChatAccess, curlSlotGrants []string
	releaseCurlGrants := func() {}
	if lead != nil {
		var err error
		extChatAccess, err = normalizeExtChatAccess(lead.ExtChatAccess)
		if err != nil {
			return State{}, err
		}
		// Prevalidate the remote binding before any key, worktree, or record
		// exists; a companion never receives desktop control.
		if lead.ComputerUseRemoteAccess && lead.CompanionRole == "" {
			if _, err := r.computerUseRemoteProfile(lead.ComputerUseRemoteProfile); err != nil {
				return State{}, err
			}
		}
		if curlSlotGrants, err = normalizeCurlSlotGrants(lead.CurlSlotGrants); err != nil {
			return State{}, err
		}
		if lead.CompanionRole != "" {
			curlSlotGrants = nil
		}
	}
	if len(curlSlotGrants) > 0 {
		// Outermost lock: hold the grant writers' side from validation until
		// the conversation is published, so a concurrent purge either sees
		// the new record or the deleted slot fails validation here.
		releaseCurlGrants = sync.OnceFunc(r.lockCurlSlotGrants())
		defer releaseCurlGrants()
		if err := r.validateCurlSlotGrantsLocked(curlSlotGrants, nil); err != nil {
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
		} else {
			if lead.migrationSeed != nil && lead.migrationSeed.stage != nil {
				key, err = mintCloneLeadWithLaunchCwd(r.opts.LeadKeys, root, "")
			} else {
				key, err = mintLeadWithLaunchCwd(r.opts.LeadKeys, root, "")
			}
			if err != nil {
				return State{}, fmt.Errorf("mint the lead session key: %w", err)
			}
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
		if rec.Parent == nil {
			rec.CurlSlotGrants = slices.Clone(curlSlotGrants)
		}
		rec.ComputerUseAccess = rec.Parent == nil && lead.ComputerUseAccess
		if rec.Parent == nil && lead.ComputerUseRemoteAccess {
			rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = true, lead.ComputerUseRemoteProfile
		}
		rec.DashboardControlAccess = lead.DashboardControlAccess
		if lead.CompanionRole != "" {
			rec.Listed = false
			rec.WhiteboardOnly = false
			rec.UserMessagePreRouter = false
			rec.ConvHistoryAccess = false
			rec.ComputerUseAccess = false
			rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = false, ""
			rec.DashboardControlAccess = false
			if lead.CompanionRole == CompanionRoleMiniAssistant && lead.miniCwd != root {
				rec.Cwd = lead.miniCwd
			}
			rec.MiniOwnerReplyID = lead.MiniOwnerReplyID
			rec.CompanionRole = lead.CompanionRole
			rec.CompanionHandoffSource = lead.CompanionHandoffSource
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
		// Parent here is the spawner's own record, so the live-first walk
		// starts one level up from the child: the copy is the root's current
		// bundle, kept only for a later detached-ancestry read.
		if rec.RootLeadTierBundle == "" && rec.Parent != nil {
			rec.RootLeadTierBundle = r.RootLeadTierBundle(AgentCaller{Parent: *rec.Parent, Harness: rec.Backend})
		}
	}
	if !wsdashboard.ValidReplyID(rec.ReplyID) {
		return State{}, fmt.Errorf("minted key gives an invalid reply-id %q", rec.ReplyID)
	}
	preallocated := lead != nil && lead.migrationSeed != nil && lead.migrationSeed.preallocatedKey != ""
	mintedFreshLeadKey := lead != nil && lead.CompanionRole == "" && !preallocated
	var stage *CloneStage
	if lead != nil && lead.migrationSeed != nil {
		stage = lead.migrationSeed.stage
	}
	if preallocated && stage == nil {
		// A pre-allocated destination key is checked before any session state
		// is written; the job table also keeps destination reply-ids unique.
		dstRef := MigrationSessionRef{ReplyID: rec.ReplyID, WSKey: rec.WSKey, Root: rec.Root}
		if err := r.checkFreshClone(dstRef); err != nil {
			return State{}, err
		}
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	imported := lead != nil && lead.importStagingDir != ""
	migrated := lead != nil && lead.migrationSeed != nil
	dirCreated := false
	if overrides := leadSessionOverrides(lead); len(overrides) > 0 {
		writer := r.sessionConfigWriter()
		if writer == nil {
			if mintedFreshLeadKey {
				if deleter := r.leadKeyDeleter(); deleter != nil {
					_ = deleter.DeleteLeadKey(key)
				}
			}
			return State{}, badRequest("%s requires a session-override-capable key store", overrides[0].field)
		}
		var reader wsconfig.SessionReader
		if preallocated {
			reader = r.sessionConfigReader()
		}
		// One compensating rollback covers every create-time override, so the
		// fresh key is deleted at most once however many overrides were set.
		applied := make([]leadSessionOverride, 0, len(overrides))
		restore := func() error {
			var err error
			for i := len(applied) - 1; i >= 0; i-- {
				o := applied[i]
				if preallocated && o.hadPrior {
					err = errors.Join(err, writer.SetOverride(key, o.item, o.prior))
				} else {
					err = errors.Join(err, writer.DeleteOverride(key, o.item))
				}
			}
			return err
		}
		for _, o := range overrides {
			if reader != nil {
				o.prior, o.hadPrior = reader.GetOverride(key, o.item)
			}
			if err := writer.SetOverride(key, o.item, o.value); err != nil {
				if preallocated || mintedFreshLeadKey {
					if rerr := restore(); rerr != nil {
						err = errors.Join(err, rerr)
					}
				}
				if mintedFreshLeadKey {
					if deleter := r.leadKeyDeleter(); deleter != nil {
						err = errors.Join(err, deleter.DeleteLeadKey(key))
					}
				}
				return State{}, fmt.Errorf("persist %s override: %w", o.field, err)
			}
			applied = append(applied, o)
		}
		defer func() {
			if createErr == nil {
				return
			}
			if preallocated {
				createErr = errors.Join(createErr, restore())
				return
			}
			if mintedFreshLeadKey {
				createErr = errors.Join(createErr, restore())
				if deleter := r.leadKeyDeleter(); deleter != nil {
					createErr = errors.Join(createErr, deleter.DeleteLeadKey(key))
				}
				if dirCreated && !imported && !migrated {
					createErr = errors.Join(createErr, r.rollbackImportedLead(rec.ReplyID, dir))
				}
			}
		}()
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
	if rec.silent != nil {
		dir = rec.silent.dir
	} else if stage == nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return State{}, err
		}
		dirCreated = true
	}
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
	releaseCurlGrants()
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
	// Local preparation follows the local bit only: a remote-only session
	// never resolves or installs a local gotto-hando.
	if rec.ComputerUseAccess {
		r.prepareComputerUse()
	}
	st := c.state()
	if assignedLabel != "" {
		st.Label = assignedLabel
	}
	return st, nil
}
