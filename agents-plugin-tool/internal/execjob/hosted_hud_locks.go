package execjob

// RemoteCleanupDeltaSink is an optional extension of the existing full proof
// sink. NewHosted seeds the full sink once; subsequent calls upsert rows and
// remove lock domains. Blank proof overrides transient wake-cache proof, so
// implementations must retain pending/running entries as fail-closed authority.
// Methods are serialized by Hosted.lockMu and must not call back into Hosted.
type RemoteCleanupDeltaSink interface {
	UpdateRemoteCleanupProofs(rows []HostedJobRow, removed []string)
}

func (h *Hosted) hudProofChangedLocked(j *hostedJob) {
	if h.jobs[j.row.ID] == j && j.row.LockProfile != "" && j.row.LockDomain != "" {
		h.hud.remote[j.row.LockDomain] = j
		h.hudProofDirtyLocked(j.row.LockDomain)
	}
}

// Only proof sinks consume dirty domains. Without one, an evicted domain
// would otherwise remain dirty forever when lifecycle projection is disabled.
func (h *Hosted) hudProofDirtyLocked(domain string) {
	if _, ok := h.opts.Locks.(interface{ SetRemoteCleanupProofs([]HostedJobRow) }); ok {
		h.hud.proofDirty[domain] = true
	}
}

// reconcileHUDLocks copies changed domains outside h.mu, then translates them
// through the retained index. The source never calls back into Hosted. Each
// reader has its own revision query; no consumer drains another's subscription.
func (h *Hosted) reconcileHUDLocks() (uint64, <-chan struct{}) {
	source, ok := h.opts.Locks.(HUDLockSource)
	if !ok {
		return 0, nil
	}
	h.hudLockMu.Lock()
	defer h.hudLockMu.Unlock()
	revision, domains, overflow, changed := source.HUDLockChanges(h.hudLockRevision)
	h.mu.Lock()
	if overflow {
		// Explicit overflow recovery invalidates every earlier HUD cursor.
		// A full reset enriches all scope rows; no history walk is needed here.
		h.hud.seq++
		h.hud.floor = h.hud.seq
	} else {
		for _, domain := range domains {
			for _, j := range h.hud.domains[domain] {
				h.hudAppendLocked(h.hudIdentityLocked(j))
			}
		}
	}
	h.hudLockRevision = revision
	h.mu.Unlock()
	return revision, changed
}

// SyncHUDLocks reconciles cached projector changes before an external lock
// route publishes its wake. It performs no filesystem or lifecycle resync.
func (h *Hosted) SyncHUDLocks() {
	if h != nil {
		h.reconcileHUDLocks()
	}
}

// hudChanged publishes an opaque wake only after affected retained lock rows
// have journal entries. Lifecycle tracking/cleanup is deliberately separate.
func (h *Hosted) hudChanged() {
	h.SyncHUDLocks()
	if h.opts.OnRunning != nil {
		h.opts.OnRunning()
	}
}

func (h *Hosted) watchHUDLocks() {
	var observed uint64
	for {
		if h.quitting() {
			return
		}
		revision, changed := h.reconcileHUDLocks()
		if revision != observed {
			observed = revision
			// Construction has not returned its Hosted to the observer yet.
			// Initial reconciliation seeds memory without a constructor callback.
			h.mu.Lock()
			started := h.started && !h.closed
			h.mu.Unlock()
			if started && h.opts.OnRunning != nil {
				h.opts.OnRunning()
			}
		}
		if changed == nil {
			return
		}
		select {
		case <-h.quit:
			return
		case <-changed:
			// The channel is a broadcast subscription. A synchronous reader
			// may reconcile first, but cannot consume this watcher's wake.
		}
	}
}
