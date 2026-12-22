package wsagent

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
	stale     bool
	fallback  bool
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
	return workflowModeProjection{
		applied:   string(applied),
		effective: string(resolved.EffectiveID),
		stale:     applied != resolved.EffectiveID,
		fallback:  resolved.Fallback,
	}
}

// refreshWorkflowModeState re-settles the projection on the conversation
// loop and publishes it to State's cache and the live snapshot state. It
// wakes the session's dashboard streams only when the projection
// actually changed, so a config write that resolves to the same
// effective mode (a plain-folder toggle, another session's override)
// stays silent. It returns whether the projection changed.
//
// The fresh resolution and the applied read both snapshot rec first, so
// ordering is by construction: a config edit that lands while a launch
// or rotation is blocked is read here exactly once the loop reaches
// this refresh — never against a half-published stamp.
func (c *conv) refreshWorkflowModeState() bool {
	rec := c.record()
	var proj workflowModeProjection
	if workflowModeProjected(rec) {
		proj = c.r.resolveWorkflowModeProjection(rec)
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
	}
	c.changed(false)
	return true
}

// enqueueWorkflowModeRefresh asks the loop to re-settle the projection
// without blocking the caller: config-write handlers must never wait
// behind a blocked launch, and a coalesced pending run resolves fresh
// whenever the loop reaches it, which is exactly the settlement
// ordering the mismatch needs.
func (c *conv) enqueueWorkflowModeRefresh() {
	if c.silent != nil || !c.workflowModeRefreshPending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.workflowModeRefreshPending.Store(false)
		c.do(func() { c.refreshWorkflowModeState() })
	}()
}

// RefreshWorkflowModes re-settles every resident lead's launch-pin
// projection after a workflow.mode write (config set, reset, or tune at
// any scope). It never blocks on a conversation loop: each refresh is
// enqueued coalesced and resolves on that loop when reached. Sessions
// whose effective mode is unchanged are not woken.
func (r *Runner) RefreshWorkflowModes() {
	if r == nil {
		return
	}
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

// workflowModeProjectionOf is the pure applied-vs-effective read for a
// record no resident loop serves (closed rows): appliedWorkflowMode
// against itself, so it never reads config and never reports stale.
func workflowModeProjectionOfAgreed(rec Record) workflowModeProjection {
	applied := string(appliedWorkflowMode(rec))
	return workflowModeProjection{applied: applied, effective: applied}
}
