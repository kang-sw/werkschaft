package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// workflow_mode_state.go carries the hosted lead's launch-pin projection:
// the RAM cache behind State.WorkflowMode* and
// wsdashboard.AgentSessionMeta's workflow fields. The cache is refreshed
// only at cold boundaries on the conversation loop — launch settlement,
// rejoin, forced-rotation settlement, and config-write notification —
// because resolving is a layered config walk (session > project > repo
// > global, plus a plain-folder probe). Read paths (State, SessionMeta)
// copy the cache and never resolve.

// workflowModeProjection is one settled launch-pin read.
type workflowModeProjection struct {
	applied   string
	effective string
	active    string
	override  bool
	stale     bool
	fallback  bool

	// The Session Controls inputs. workspace and postureWorkspace are the
	// values without the session layer; plainFolder holds even while a
	// vanilla override hides the fallback; the own flags name entries of
	// this session's record only, never an inherited one.
	workspace        string
	plainFolder      bool
	ownMode          bool
	posture          string
	postureWorkspace string
	ownPosture       bool
}

// workflowModeProjected reports whether rec carries the projection: a
// hosted lead whose instructions compose a workflow manual. Workers,
// companion-body and web-research sessions keep the legacy default and
// project nothing.
func workflowModeProjected(rec Record) bool {
	return rec.Lead && harnessInstructionsEligible(rec)
}

// resolveWorkflowModeProjection settles one projection for rec: the pure
// validated applied read (logical wsflow baseline for a legacy or
// untrusted stamp) against a fresh scoped resolution. Stale is exactly
// applied != effective; the plain-folder fallback flag mirrors the
// resolution and never makes a pair stale by itself (both configured
// modes may resolve through it to the same effective mode).
//
// Callers run this only at cold boundaries and never under c.mu, r.mu
// or any other held lock: the resolution reads config files.
func (r *Runner) resolveWorkflowModeProjection(rec Record) workflowModeProjection {
	applied := appliedWorkflowMode(rec)
	resolved := r.resolveWorkflowMode(rec)
	cfg := r.workflowModeConfigOptions(rec)
	workspaceDefault := resolved.EffectiveID
	if resolved.SourceScope == string(wsconfig.ScopeSession) {
		workspaceDefault = r.scopedWorkflowMode(cfg, "").EffectiveID
	}
	// A failed read keeps the builtin floor, as the mode walk does.
	posture, _ := r.effectiveDelegationPosture(cfg, rec.WSKey)
	postureWorkspace, _ := r.effectiveDelegationPosture(cfg, "")
	var ownMode, ownPosture bool
	if store := r.sessionOverrides(); store != nil {
		_, ownMode = store.OwnOverride(rec.WSKey, wsconfig.ItemWorkflowMode)
		_, ownPosture = store.OwnOverride(rec.WSKey, wsconfig.ItemWorkflowPreferSubagent)
	}
	root := workflowModeWorkspaceRoot(cfg)
	active := activeWorkflowMode(rec, workflowModeProjection{
		applied:   string(applied),
		effective: string(resolved.EffectiveID),
	})
	return workflowModeProjection{
		applied:   string(applied),
		effective: string(resolved.EffectiveID),
		active:    string(active),
		override:  active != "" && workspaceDefault != "" && active != workspaceDefault,
		stale:     applied != resolved.EffectiveID,
		fallback:  resolved.Fallback,

		workspace:        string(workspaceDefault),
		plainFolder:      root != "" && wsstate.IsPlainFolder(cfg.Env, root),
		ownMode:          ownMode,
		posture:          posture,
		postureWorkspace: postureWorkspace,
		ownPosture:       ownPosture,
	}
}

// refreshWorkflowModeState re-settles the projection on the conversation
// loop, publishes it to State's cache and the live snapshot state, flushes
// that snapshot (slot and/or disk, subject to the snapshot throttle), and
// wakes the session's dashboard streams. It publishes and wakes only when
// the projection actually changed, so a config write that resolves to the
// identical projection stays silent. A fallback-only flip is a projection
// change: in a plain folder, toggling the configured mode between wsflow
// and vanilla keeps the effective mode at vanilla but flips the fallback
// flag, so the cache and snapshot update (and readers wake) while stale
// stays false: the flag alone never triggers a banner or rotation. It
// returns whether the projection changed.
//
// The fresh resolution and the applied read both snapshot rec first, so
// ordering is by construction: a config edit that lands while a launch
// or rotation is blocked is read here exactly once the loop reaches
// this refresh — never against a half-published stamp.
func (c *conv) refreshWorkflowModeState() bool {
	return c.settleWorkflowModeState(true)
}

// settleWorkflowModeState is refreshWorkflowModeState with the snapshot
// flush under caller control: registration settlement passes false
// because startRegistration writes the snapshot itself immediately after,
// so the projection still reaches the slot/disk exactly once there.
// Every other boundary (config notification, launch and rotation
// settlement) publishes through the flush: an idle lead with no turn in
// flight would otherwise never carry a config-only transition to disk.
func (c *conv) settleWorkflowModeState(publishSnapshot bool) bool {
	if c.r != nil {
		// Capture the runner generation BEFORE resolving: a mutation whose
		// RefreshWorkflowModes lands during (or after) this resolution
		// bumps the generation past the capture, which the post-insert
		// registration check and any resident enqueue both re-drive.
		c.workflowModeGenSeen.Store(c.r.workflowModeGen.Load())
	}
	rec := c.record()
	var proj workflowModeProjection
	if workflowModeProjected(rec) {
		proj = c.r.resolveWorkflowModeProjection(rec)
		if workflowModeNeverStarted(rec) {
			// A never-started lead has no launch pin to be stale against:
			// its first launch captures the then-effective mode fresh.
			// Reporting the wsflow baseline against a vanilla effective
			// mode here would show a false mismatch banner for a prompt
			// that does not exist yet. Legacy unstamped LIVE sessions
			// (holder/session evidence) keep the real mismatch.
			proj.stale = false
		}
	}
	changed := false
	c.setStatus(func() {
		if c.workflowMode != proj {
			c.workflowMode = proj
			changed = true
		}
	})
	if !changed {
		return false
	}
	if c.live != nil {
		c.live.setWorkflowMode(proj.applied, proj.effective, proj.stale, proj.fallback)
		if publishSnapshot {
			c.live.writeSnapshot()
		}
	}
	c.changed(false)
	return true
}

// workflowModeNeverStarted reports a record with no launch evidence: no
// stamp (stamps publish only after a successful start) and no holder or
// native session/file (set only by a start). Such a lead was registered
// but never launched, so it carries no pinned prompt mode yet.
func workflowModeNeverStarted(rec Record) bool {
	return rec.WorkflowModeApplied == "" && rec.HolderID == "" &&
		rec.SessionID == "" && rec.SessionFile == ""
}

// routerLeadWorkflowMode settles the one workflow restriction a router
// worker (silent explorer or board executor) may inherit from a lead,
// from an atomic record+projection snapshot: a validated stamp wins
// (positive provenance); a previously-live record with no trustworthy
// stamp (holder/session/file evidence, or an untrusted stamp) reads the
// logical wsflow baseline, exactly as its own first launch would;
// a never-started lead (no stamp, no holder/session/file) has no pin
// yet, so its first launch captures the then-effective mode fresh
// (captureWorkflowMode) — the RAM projection's effective mode is that
// settled fresh resolution, propagated here instead of the wsflow
// baseline the unstamped record reads as. Without it the first router
// worker launches unpinned wsflow in a vanilla (e.g. plain-folder)
// workspace, and reuse dies as policy drift the moment the lead's
// first real launch stamps its actual mode. Pure: reads no config and
// touches no disk, so it is safe beside any lock the snapshot caught.
// activeWorkflowMode settles the session's active mode from an atomic
// record+projection snapshot per decision (6995): a validated applied
// launch stamp wins on launched records; legacy unstamped live records
// return appliedWorkflowMode(rec); never-started projected leads return
// the validated proj.effective mode. Pure: reads no config and touches
// no disk.
func activeWorkflowMode(rec Record, proj workflowModeProjection) wsflowmode.ModeID {
	if mode, validated := validatedAppliedWorkflowMode(rec); validated {
		return mode
	}
	if !workflowModeNeverStarted(rec) || !workflowModeProjected(rec) {
		return appliedWorkflowMode(rec)
	}
	if id := wsflowmode.ModeID(proj.effective); id != "" {
		if _, ok := wsflowmode.Get(id); ok {
			return id
		}
	}
	return appliedWorkflowMode(rec)
}

func routerLeadWorkflowMode(rec Record, proj workflowModeProjection) wsflowmode.ModeID {
	return activeWorkflowMode(rec, proj)
}

// enqueueWorkflowModeRefresh asks the loop to re-settle the projection
// without blocking the caller: config-write handlers must never wait
// behind a blocked launch, and a coalesced pending run resolves fresh
// whenever the loop reaches it, which is exactly the settlement
// ordering the mismatch needs.
//
// Lost-wakeup rule: pending is cleared at the loop callback's entry,
// BEFORE resolving -- never after c.do returns. A mutation arriving while
// the queued refresh is resolving can then CAS a fresh pending and queue
// a follow-up run, instead of being coalesced into a run that already
// read the old config and then dropped until the next mutation. A
// mutation arriving before the callback entry needs no follow-up: the
// queued run has not read yet, so its resolution sees that mutation.
// On a rejected do (loop ended) the callback never runs and pending is
// still this goroutine's to clear. Non-projected conversations (workers,
// companion-body and web-research sessions) and clone-staged
// destinations never spawn the goroutine at all.
func (c *conv) enqueueWorkflowModeRefresh() {
	if c.silent != nil {
		return
	}
	rec := c.record()
	if rec.cloneStaged || !workflowModeProjected(rec) {
		return
	}
	if !c.workflowModeRefreshPending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		if !c.do(func() {
			c.workflowModeRefreshPending.Store(false)
			c.refreshWorkflowModeState()
		}) {
			c.workflowModeRefreshPending.Store(false)
		}
	}()
}

// enqueueWorkflowModeRefreshIfGenerationChanged re-drives the refresh when
// the runner's workflow-mode generation moved past the generation this
// conversation last captured at resolution start. Registration calls it
// after inserting the conversation into r.convs: a config mutation that
// landed after startRegistration's settlement but before insertion was
// absent from that RefreshWorkflowModes snapshot, so only the generation
// bump proves it still needs a settlement here. No bump, no goroutine.
func (c *conv) enqueueWorkflowModeRefreshIfGenerationChanged() {
	if c.r == nil || c.workflowModeGenSeen.Load() == c.r.workflowModeGen.Load() {
		return
	}
	c.enqueueWorkflowModeRefresh()
}

// RefreshWorkflowModes re-settles every resident lead's launch-pin
// projection after a workflow.mode or workflow.prefer_subagent write
// (config set, reset, or tune at any scope, or Session Controls). It never
// blocks on a conversation loop: each refresh is enqueued coalesced and
// resolves on that loop when reached. Sessions whose projection is
// unchanged are not woken. The generation bump comes
// BEFORE the convs snapshot: a conversation registering concurrently is
// either in the snapshot (enqueued directly) or absent from it with a
// generation past its captured settlement (re-driven after insertion by
// enqueueWorkflowModeRefreshIfGenerationChanged).
func (r *Runner) RefreshWorkflowModes() {
	if r == nil {
		return
	}
	r.workflowModeGen.Add(1)
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		c.enqueueWorkflowModeRefresh()
	}
}

// workflowModeStaleForMeta gates the cached stale flag for
// SessionMeta: projected resident leads only, never a closed row.
func workflowModeStaleForMeta(proj workflowModeProjection, projected, closed bool) bool {
	return projected && !closed && proj.stale
}

// workflowModeProjectionOfAgreed is the pure applied-vs-itself read for
// a record no resident loop serves (closed rows) and for a resident lead
// before its first settlement: appliedWorkflowMode against itself, so it
// never reads config, never resolves an effective mode, and never
// reports stale. It is not a settlement -- callers must not read it as the
// live effective mode.
func workflowModeProjectionOfAgreed(rec Record) workflowModeProjection {
	applied := string(appliedWorkflowMode(rec))
	return workflowModeProjection{applied: applied, effective: applied, active: applied}
}
