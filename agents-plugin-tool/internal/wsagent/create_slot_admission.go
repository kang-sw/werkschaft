package wsagent

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wscred"
)

type createSlot struct {
	id        string
	activeRev uint64
}

func (r *Runner) selectCreateSlot(backend string, lead *LeadOptions, spawn *SpawnSpec) createSlot {
	var slot createSlot
	if wscred.SupportedSlotHarness(backend) {
		if spawn != nil && spawn.WebResearchOnly {
			ownerID := ""
			if spawn.Parent != nil {
				ownerID = spawn.Parent.ReplyID
			}
			slot.id, slot.activeRev = r.webResearchAccountSlot(ownerID, backend)
			if r.strictSlotAdmission(backend) && spawn.webResearchAccountSlotID != "" {
				slot.id = spawn.webResearchAccountSlotID
			}
		} else if r.opts.AccountSlots != nil {
			slot.id, slot.activeRev = r.opts.AccountSlots.ActiveSlotState(backend)
		}
	}
	if lead != nil && lead.AccountSlotID != "" {
		slot.id = lead.AccountSlotID
	}
	return slot
}

// createReacquire re-acquires create admission after the persistent
// Admit drop: parent/permission revalidation plus pinned slot and
// registry revision equality, memory-only (no credential reread).
type createReacquire func() (createSlot, func(), error)

// holdCreateAdmission returns the parent read lock to the caller on
// success. Persistent spawns also get a reacquire for the caller's
// single drop/reacquire around the inline persistent Admit callback
// (runner_create.go); other spawns get nil and pay no closure or
// revision sample, since they never drop. Reacquire must be called
// only after the caller released the previously returned release. It
// is memory-only: the original hold() revalidation (parent generation
// and permission admission), a fresh selectCreateSlot that must equal
// the pinned slot, and the full account registry revision, unchanged
// both across the reacquire bracket and since the validated selection
// (pinnedRevision is that bracket's pre-selection revision, never
// resampled after selection/auth, so a same-slot home swap in that
// window fails reacquire instead of being pinned). No second slot
// auth probe. Keep the original parent generation across retries so
// a closed and evicted hosted lead cannot become a detached lead
// while credentials are checked.
func (r *Runner) holdCreateAdmission(def Profile, lead *LeadOptions, spawn *SpawnSpec) (createSlot, func(), createReacquire, error) {
	var parent *ParentRef
	if spawn != nil {
		parent = spawn.Parent
	}
	var known bool
	var generation uint64
	hold := func() (func(), error) {
		release := r.holdParentAdmission(parent)
		if parent != nil {
			rec, ok := r.memoryRecordOf(parent.ReplyID)
			if rec.ClosedAt != "" || (known && (!ok || rec.OpenGen != generation)) {
				release()
				return nil, errClosed
			}
			known, generation = ok, rec.OpenGen
		}
		if spawn != nil {
			if err := r.admitSpawnPermission(def, spawn); err != nil {
				release()
				return nil, err
			}
		}
		return release, nil
	}
	revision := func() uint64 {
		if r.opts.AccountSlots == nil {
			return 0
		}
		return r.opts.AccountSlots.Revision()
	}
	needsReacquire := spawn != nil && spawn.owned.isPersistent()
	// finish pins the selected slot and the caller-supplied revision
	// from its validated selection bracket; it never resamples.
	finish := func(slot createSlot, release func(), pinnedRevision uint64) (createSlot, func(), createReacquire, error) {
		if !needsReacquire {
			return slot, release, nil, nil
		}
		pinned := slot
		var reacquire createReacquire = func() (createSlot, func(), error) {
			before := revision()
			release, err := hold()
			if err != nil {
				return createSlot{}, nil, err
			}
			current := r.selectCreateSlot(def.Backend, lead, spawn)
			after := revision()
			if current != pinned || after != before || after != pinnedRevision {
				release()
				return createSlot{}, nil, errors.New("account slot changed during creation")
			}
			return current, release, nil
		}
		return slot, release, reacquire, nil
	}

	release, err := hold()
	if err != nil {
		return createSlot{}, nil, nil, err
	}
	if !r.strictSlotAdmission(def.Backend) {
		if !needsReacquire {
			return finish(r.selectCreateSlot(def.Backend, lead, spawn), release, 0)
		}
		before := revision()
		return finish(r.selectCreateSlot(def.Backend, lead, spawn), release, before)
	}

	// Registry writes can replace a named home without moving the active
	// cursor. Bracket selection and the probe with the full revision and
	// pin that pre-selection revision, but persist only activeRev.
	explicit := lead != nil && lead.AccountSlotID != ""
	for range 3 {
		before := revision()
		slot := r.selectCreateSlot(def.Backend, lead, spawn)
		if revision() != before {
			continue
		}
		// An inherited default stays CLI-managed even on a pinned route.
		if !explicit && wscred.NormalizeAccountSlotID(slot.id) == wscred.DefaultAccountSlotID {
			return finish(slot, release, before)
		}

		release()
		authErr := r.slotTargetAuthPreflight(Record{Backend: def.Backend}, slot.id)
		release, err = hold()
		if err != nil {
			return createSlot{}, nil, nil, err
		}
		// Owner inheritance can change independently of the registry. Discard
		// stale refusals as well as stale successes before retrying.
		current := r.selectCreateSlot(def.Backend, lead, spawn)
		if revision() != before || current != slot {
			continue
		}
		if authErr != nil {
			release()
			return createSlot{}, nil, nil, authErr
		}
		return finish(slot, release, before)
	}
	release()
	return createSlot{}, nil, nil, errors.New("account slot selection kept changing during creation")
}

func (r *Runner) admitSpawnPermission(def Profile, spawn *SpawnSpec) error {
	level, source, err := resolveWorkerPermission(def, spawn.PermissionLevel, spawn.PermissionLevel != "", nil)
	if err != nil {
		return err
	}
	level = r.legacyDetachedWorkerLevel(spawn.Parent, level, source)
	if spawn.PermissionLevel != "" && !spawn.delegatedAuthority {
		current := legacyWorkerPermission(def)
		if current.rank() == 0 {
			return badRequest("the worker's current permission level is unresolved")
		}
		if err := authorizePermission(current, level, spawn.permissionUser, spawn.PermissionFullAck); err != nil {
			return err
		}
	}
	return r.admitWorkerLevel(spawn.Parent, level, spawn.delegatedAuthority || source == "legacy-derived")
}
