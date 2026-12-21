// agent_admission.go holds child authority and width admission.
package wsagent

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// admissionRefusal refuses a process start while keeping its input. checkout
// is set when the refusal is a release of the conversation's checkout
// (checkoutReleasedRefusal), which no later admission lifts.
type admissionRefusal struct {
	reason   string
	checkout string
}

func (e *admissionRefusal) Error() string { return e.reason }

// explicitPolicyHarness resolves a fresh explicit harness argument before a
// policy check: the active Pi direct alias expands to pi-rpc, while other names
// pass through unchanged.
func explicitPolicyHarness(harness string) string {
	name := strings.TrimSpace(harness)
	if name == "" {
		return ""
	}
	return concretePolicyHarness(wsconfig.DirectTierHarness(name))
}

// checkExplicitHarness applies the global disabled-harness policy to a fresh
// explicit harness selection.
func (r *Runner) checkExplicitHarness(harness string) error {
	concrete := explicitPolicyHarness(harness)
	if concrete == "" {
		return nil
	}
	return wsconfig.LoadHarnessPolicy(r.opts.Config).Check(concrete)
}

// checkStoredHarness applies the global disabled-harness policy to a stored
// record or profile harness, including the legacy Pi redirect to werk.
func (r *Runner) checkStoredHarness(harness string) error {
	concrete := concretePolicyHarness(harness)
	if concrete == "" {
		return nil
	}
	return wsconfig.LoadHarnessPolicy(r.opts.Config).Check(concrete)
}

// holdParentAdmission keeps a parent's current selection stable from the
// child's admission read through the operation that follows it. Permission
// controls take the same session slot exclusively while changing selection.
func (r *Runner) holdParentAdmission(parent *ParentRef) func() {
	if parent == nil {
		return func() {}
	}
	slot := r.permissionSlot(parent.ReplyID, wsdashboard.SessionDir(r.opts.Dir, parent.ReplyID))
	slot.admission.RLock()
	return slot.admission.RUnlock
}

// agentCeiling is the highest authority parent's children may take: its
// current level. A lead parent's reply-id resolves to its Runner record.
// agent.spawn delegation and omitted legacy Pi spawns retain the historical
// detached-lead ceiling; new explicit generic workers require current parent
// state. A conversation parent always needs its record and current level.
func (r *Runner) agentCeiling(parent ParentRef, detachedLeadFallback bool) (PermissionLevel, error) {
	rec, ok := r.memoryRecordOf(parent.ReplyID)
	dir := wsdashboard.SessionDir(r.opts.Dir, parent.ReplyID)
	if parent.Kind == ParentLead {
		if !ok || !rec.Lead {
			if detachedLeadFallback {
				return PermissionWorkdirWrite, nil
			}
			return "", fmt.Errorf("the parent lead %s has no hosted record, so its permission level is unknown", parent.ReplyID)
		}
		level, _, err := r.leadPermission(rec, dir)
		if err != nil {
			return "", fmt.Errorf("the parent lead's permission level is unreadable: %w", err)
		}
		if level == "" {
			if detachedLeadFallback {
				return PermissionWorkdirWrite, nil
			}
			return "", fmt.Errorf("the parent lead %s has no permission level of its own", parent.ReplyID)
		}
		return level, nil
	}
	if !ok {
		return "", fmt.Errorf("the parent conversation %s has no record, so its permission level is unknown", parent.ReplyID)
	}
	level, _, err := r.currentWorkerPermission(rec)
	if err != nil {
		return "", fmt.Errorf("the parent conversation's permission level is unreadable: %w", err)
	}
	if level.rank() == 0 {
		return "", fmt.Errorf("the parent conversation %s has no permission level of its own", parent.ReplyID)
	}
	return level, nil
}

// admitWorkerLevel applies the current-parent ceiling to a worker creation or
// launch. Root workers have no ceiling; a child with unresolved own authority
// is pending rather than guessed.
func (r *Runner) admitWorkerLevel(parent *ParentRef, level PermissionLevel, detachedLeadFallback bool) error {
	if parent == nil {
		return nil
	}
	if level.rank() == 0 {
		return &admissionRefusal{reason: "permission admission: the worker's own permission level is unresolved"}
	}
	ceiling, err := r.agentCeiling(*parent, detachedLeadFallback)
	if err != nil {
		return &admissionRefusal{reason: "permission admission: " + err.Error()}
	}
	if level.rank() > ceiling.rank() {
		return &admissionRefusal{reason: fmt.Sprintf("permission admission: authority %s is above the parent's current level %s", level, ceiling)}
	}
	return nil
}

// legacyDetachedWorkerLevel preserves the omitted top-level pi.spawn contract:
// an external lead has no Runner record, but its existing fixed Pi child
// loadout remains workdir-write/advisory. Hosted and conversation parents must
// still resolve normally, and explicit new generic selections get no fallback.
func (r *Runner) legacyDetachedWorkerLevel(parent *ParentRef, level PermissionLevel, source string) PermissionLevel {
	if level.rank() != 0 || source != "legacy-derived" || parent == nil || parent.Kind != ParentLead {
		return level
	}
	if _, ok := r.memoryRecordOf(parent.ReplyID); !ok {
		return PermissionWorkdirWrite
	}
	return level
}

// detachedWorkerFallback distinguishes new generic explicit workers (stored
// false) from agent.spawn (true), while absence preserves sidecars written
// before immutable provenance was introduced. Omitted legacy Pi spawns retain
// their pre-change detached-lead behavior without writing a sidecar.
func detachedWorkerFallback(dir, source string) bool {
	if source == "legacy-derived" {
		return true
	}
	delegated, set := delegatedPermissionState(dir)
	return delegated || !set
}

// childAdmission resolves a worker's current explicit or legacy-derived level,
// then admits it against its parent's current level. No derived value is
// stored, and an unresolved child never guesses a ceiling.
func (r *Runner) childAdmission(rec Record, def Profile) (PermissionLevel, string, error) {
	if rec.Lead {
		return "", "", nil
	}
	// A cross-harness worker record (admitWorkerRecord) is kept but never
	// launched or woken again.
	if err := r.admitWorkerRecord(rec); err != nil {
		return "", "", err
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	level, source, err := r.workerPermission(rec, def, dir)
	if err != nil {
		return "", "", &admissionRefusal{reason: fmt.Sprintf("permission admission: own level unreadable: %v", err)}
	}
	if isAgentWorkerProfile(rec.Profile) && source != "explicit" {
		return "", "", &admissionRefusal{reason: "permission admission: agent.spawn child has no explicit authority record"}
	}
	level = r.legacyDetachedWorkerLevel(rec.Parent, level, source)
	if err := r.admitWorkerLevel(rec.Parent, level, r.detachedWorkerFallback(rec.ReplyID, dir, source)); err != nil {
		return "", "", err
	}
	return level, source, nil
}

// childLevel is rec's explicit authority, "" for none.
func childLevel(dir string) PermissionLevel {
	level, explicit, err := cachedPermissionSelection(dir)
	if err != nil || !explicit {
		return ""
	}
	return level
}

// awakeLocked reports an awake child for the width cap and its expiry:
// its process, or the one sleep predicate (keepsAwakeLocked). Under mu.
func (c *conv) awakeLocked() bool {
	return !c.closed && (c.proc != nil || c.keepsAwakeLocked())
}

// awakeNoExecLocked is awakeLocked without the lock-free ownsLiveExec check,
// mirrored into awakeMirror under mu by syncStateLocked.
func (c *conv) awakeNoExecLocked() bool {
	return !c.closed && !c.parkedOut && (c.proc != nil || c.turn || c.bgTasks != 0 || c.holding || c.spawnPending ||
		(!c.wakeRefused && (c.sends > max(c.settled.mark, c.voided) || len(c.rec.Mail) > 0)))
}

// syncStateLocked mirrors lock-guarded lifecycle and awake flags into atomic
// fields so lock-free readers (OwnsLive, awakeChildrenLocked) never take c.mu.
// Caller holds c.mu (or owns c before publication).
func (c *conv) syncStateLocked() {
	// Conservatively invalidate inbox evidence on every published state change,
	// including queued input mutations and turn start/end transitions.
	c.inboxEpoch++
	if c.rec.HolderID != "" {
		c.lifecycleHolderID = c.rec.HolderID
	}
	c.closedMirror.Store(c.closed)
	c.hiddenMirror.Store(c.hidden)
	c.closedOrParked.Store(c.closed || c.parkedOut)
	c.awakeMirror.Store(c.awakeNoExecLocked())
	c.procMirror.Store(c.proc != nil && !c.closed)
}

// isAwake reports awakeLocked without acquiring c.mu.
func (c *conv) isAwake() bool {
	return !c.closedOrParked.Load() && (c.awakeMirror.Load() || c.ownsLiveExec())
}

// keepsAwakeLocked is the one sleep predicate, which a parent's idle gate
// (idleNow) reads for each child: work of its own (workingLocked), an
// initial spawn before its first Send, or input or claimed mail it has not
// taken whose start was not refused. A sleeping child, or one whose
// finished process merely waits for its own idle stop, keeps no parent
// awake. Under mu.
func (c *conv) keepsAwakeLocked() bool {
	return !c.closed && (c.workingLocked() || c.spawnPending ||
		(!c.wakeRefused && (c.sends > max(c.settled.mark, c.voided) || len(c.rec.Mail) > 0)))
}

// workingLocked reports the conversation's own work: a running turn, a
// live job (a harness background task, monitors included, or a hosted exec
// job it owns), or a done turn held for its children. Under mu or in the
// loop.
func (c *conv) workingLocked() bool {
	return c.turn || c.bgTasks != 0 || c.holding || c.ownsLiveExec()
}

// awakeChildren counts parent's open, awake direct children.
func (r *Runner) awakeChildren(parent ParentRef) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.awakeChildrenLocked(parent)
}

// awakeChildrenLocked counts parent's awake direct children plus in-flight
// width-checked spawns. Caller holds r.mu. Never acquires c.mu.
func (r *Runner) awakeChildrenLocked(parent ParentRef) int {
	n := r.pendingSpawns[parent]
	for id := range r.childrenIndex[parent] {
		if c := r.convs[id]; c != nil && c.isAwake() {
			n++
		}
	}
	return n
}

// releasePendingSpawnLocked drops one in-flight spawn slot for parent.
// Caller holds r.mu. Bumps childGCRev on every release (decrement, delete,
// or claim) so child-GC proofs see pending-reservation changes, and
// broadcasts so tree-stop settlement rechecks without holding r.mu.
func (r *Runner) releasePendingSpawnLocked(parent ParentRef) {
	r.childGCRev++
	if r.pendingSpawns[parent] <= 1 {
		delete(r.pendingSpawns, parent)
		r.broadcastSpawnChangeLocked()
		return
	}
	r.pendingSpawns[parent]--
	r.broadcastSpawnChangeLocked()
}

// reserveSpawnWidth checks parent's awake direct children under r.mu and
// reserves a slot for an in-flight agent.spawn. It waits out any expiry
// cascade already closing parent so a concurrent spawn never publishes a live
// child under an expiring parent. claimLocked transfers the slot when the
// conversation is registered in r.convs under r.mu; release drops an unclaimed
// slot on error.
func (r *Runner) reserveSpawnWidth(parent ParentRef) (claimLocked func(), release func(), err error) {
	return r.reserveParentSlot(parent, true)
}

// reserveParentSpawn reserves an in-flight spawn slot for direct Runner.Spawn
// calls with a parent, fencing them against in-progress expiry cascades without
// enforcing the agent.spawn width cap.
func (r *Runner) reserveParentSpawn(parent ParentRef) (claimLocked func(), release func(), err error) {
	return r.reserveParentSlot(parent, false)
}

func (r *Runner) reserveParentSlot(parent ParentRef, checkWidth bool) (claimLocked func(), release func(), err error) {
	waited := false
	for {
		r.mu.Lock()
		if ch := r.expiring[parent.ReplyID]; ch != nil {
			r.mu.Unlock()
			<-ch
			waited = true
			continue
		}
		// A reversible tree stop fencing this parent refuses the spawn
		// at once instead of parking the caller: the caller may be a
		// turn callback whose completion a settling cascade awaits, so
		// waiting here (even lock-free) can deadlock the stop. The
		// refusal is clean: nothing is reserved, and a retry after the
		// stop settles finds the parent resumable.
		if r.treeFences[parent.ReplyID] > 0 {
			r.mu.Unlock()
			return nil, nil, conflict("the session tree is stopping; spawning is refused until the stop settles, then retry")
		}
		if parent.Kind == ParentConversation && r.convs[parent.ReplyID] == nil && !r.parked[parent.ReplyID] {
			_, closed := r.closedIndex[parent.ReplyID]
			if waited || closed {
				r.mu.Unlock()
				return nil, nil, errClosed
			}
		}
		if checkWidth {
			if n := r.awakeChildrenLocked(parent); n >= MaxSpawnWidth {
				r.mu.Unlock()
				return nil, nil, &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("agent.spawn: the spawn width cap is %d awake direct children, and this agent has %d; wait for one to finish (a sleeping child does not count)", MaxSpawnWidth, n)}
			}
		}
		if r.pendingSpawns == nil {
			r.pendingSpawns = map[ParentRef]int{}
		}
		r.pendingSpawns[parent]++
		r.childGCRev++
		r.broadcastSpawnChangeLocked()
		r.mu.Unlock()
		break
	}
	done := false
	claimLocked = func() {
		if done {
			return
		}
		done = true
		r.releasePendingSpawnLocked(parent)
	}
	release = func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		claimLocked()
	}
	return claimLocked, release, nil
}

// depthRefusal is the spawn depth cap's refusal.
func depthRefusal(tool string, depth int) error {
	return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: the spawn depth cap is %d (a lead is depth 0, each spawned agent one deeper); this conversation is at depth %d, so it spawns no subagent: do the work itself", tool, MaxSpawnDepth, depth)}
}
