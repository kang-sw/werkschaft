package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Session curl slot grants (explicit-grant HTTP auth slot IDs) are written
// only by Session Controls settings and lead creation, and removed by
// PurgeCurlSlot when the auth store deletes a slot.
//
// Lock order: curlGrantMu is the outermost lock of every grant path. Grant
// writers hold its read side from validation through publication; purge holds
// its write side across the whole scan. It is taken before any conversation
// loop, r.mu, c.mu, or registration lock, never inside a conversation loop,
// and never re-entered. The validator runs under it and must not take a lock
// that the auth store holds while it calls PurgeCurlSlot.
//
// The purge's cold pass then takes archiveAdoptMu and parkedWatchMu, in that
// order (AdoptArchived holds the first while loadParked takes the second),
// and under them only r.mu, c.mu, recordBaseMu, and the metadata store. It
// never enters a conversation loop or the registration lock there, because a
// loop that parks takes parkedWatchMu and an archive promotion may hold
// daemon locks while it adopts.

const (
	maxCurlSlotGrants     = 128
	maxCurlSlotIDLen      = 64
	curlSlotPurgeAttempts = 4
	curlSlotColdPage      = 64
)

// SetCurlSlotValidator registers the immutable-ID check for newly granted
// slots (the auth store's Grantable). Without one, a request that adds any
// grant fails closed; clearing or narrowing grants never needs it.
func (r *Runner) SetCurlSlotValidator(valid func(string) bool) {
	r.curlGrantMu.Lock()
	r.curlSlotValidator = valid
	r.curlGrantMu.Unlock()
}

// lockCurlSlotGrants holds the grant writers' side until the returned
// release runs. Callers publish the grant before releasing it.
func (r *Runner) lockCurlSlotGrants() func() {
	r.curlGrantMu.RLock()
	return r.curlGrantMu.RUnlock
}

func curlSlotIDValid(id string) bool {
	if id == "" || len(id) > maxCurlSlotIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		switch b := id[i]; {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', b == '_', b == '-', b == ':':
		default:
			return false
		}
	}
	return true
}

// normalizeCurlSlotGrants owns its result: sorted, unique, nil when empty.
func normalizeCurlSlotGrants(ids []string) ([]string, error) {
	if len(ids) > maxCurlSlotGrants {
		return nil, badRequest("curl_slot_grants allows at most %d slots", maxCurlSlotGrants)
	}
	for _, id := range ids {
		if !curlSlotIDValid(id) {
			return nil, badRequest("invalid curl_slot_grants slot ID")
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out), nil
}

// validateCurlSlotGrantsLocked checks only IDs absent from current; kept IDs
// stay valid because deletion purges them. Caller holds curlGrantMu.
func (r *Runner) validateCurlSlotGrantsLocked(next, current []string) error {
	for _, id := range next {
		if slices.Contains(current, id) {
			continue
		}
		if r.curlSlotValidator == nil {
			return &requestError{status: http.StatusServiceUnavailable, msg: "curl slot grants are unavailable"}
		}
		if !r.curlSlotValidator(id) {
			return badRequest("curl_slot_grants names an unknown HTTP auth slot")
		}
	}
	return nil
}

func withoutCurlSlot(ids []string, slot string) []string {
	out := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == slot })
	if len(out) == 0 {
		return nil
	}
	return out
}

func curlSlotGrantsRefusal() error {
	return &requestError{status: http.StatusForbidden, msg: "curl_slot_grants applies to top-level lead sessions only"}
}

// SetCurlSlotGrants replaces a live top-level lead's grant list without
// restarting its process.
func (r *Runner) SetCurlSlotGrants(id string, ids []string) (State, error) {
	ids, err := normalizeCurlSlotGrants(ids)
	if err != nil {
		return State{}, err
	}
	release := r.lockCurlSlotGrants()
	defer release()
	return r.act(id, func(c *conv) error { return c.setCurlSlotGrants(ids) })
}

// GrantCurlSlot adds one slot to a running or parked top-level lead's grant
// list, keeping every grant it already holds. It is the owner's explicit
// grant-on-save choice for the session that requested the slot, so it never
// wakes a closed, historical, or archived session: those fail with 409.
// Merging under the grant writers' lock in the loop makes concurrent grant
// edits and a purge serialize with it instead of overwriting each other.
func (r *Runner) GrantCurlSlot(id, slot string) error {
	if !curlSlotIDValid(slot) {
		return badRequest("invalid curl_slot_grants slot ID")
	}
	release := r.lockCurlSlotGrants()
	defer release()
	r.mu.Lock()
	resident := r.convs[id] != nil || r.parked[id]
	r.mu.Unlock()
	if !resident {
		return &requestError{status: http.StatusConflict, msg: "the session is not running"}
	}
	_, err := r.act(id, func(c *conv) error {
		current := c.record().CurlSlotGrants
		if slices.Contains(current, slot) {
			if !c.record().topLevelInteractiveLead() {
				return curlSlotGrantsRefusal()
			}
			return nil
		}
		return c.commitCurlSlotGrants(append(slices.Clone(current), slot), false)
	})
	return err
}

// setCurlSlotGrants runs in the loop; the caller holds lockCurlSlotGrants.
func (c *conv) setCurlSlotGrants(ids []string) error {
	return c.commitCurlSlotGrants(ids, false)
}

// precheckCurlSlotGrants validates a combined settings request's grant list
// in the loop before that request commits any other setting. The caller holds
// lockCurlSlotGrants until it publishes the list with prevalidated set: no
// purge can run meanwhile, so every ID checked here (or already held) stays
// publishable even if its deletion becomes pending.
func (c *conv) precheckCurlSlotGrants(ids []string) error {
	ids, err := normalizeCurlSlotGrants(ids)
	if err != nil {
		return err
	}
	rec := c.record()
	if !rec.topLevelInteractiveLead() {
		return curlSlotGrantsRefusal()
	}
	if slices.Equal(rec.CurlSlotGrants, ids) {
		return nil
	}
	return c.r.validateCurlSlotGrantsLocked(ids, rec.CurlSlotGrants)
}

// commitCurlSlotGrants publishes ids; prevalidated skips the validator for a
// list precheckCurlSlotGrants accepted under the same lockCurlSlotGrants hold.
func (c *conv) commitCurlSlotGrants(ids []string, prevalidated bool) error {
	ids, err := normalizeCurlSlotGrants(ids)
	if err != nil {
		return err
	}
	rec := c.record()
	if !rec.topLevelInteractiveLead() {
		return curlSlotGrantsRefusal()
	}
	if slices.Equal(rec.CurlSlotGrants, ids) {
		return nil
	}
	if !prevalidated {
		if err := c.r.validateCurlSlotGrantsLocked(ids, rec.CurlSlotGrants); err != nil {
			return err
		}
	}
	if err := c.update(func(rec *Record) { rec.CurlSlotGrants = slices.Clone(ids) }); err != nil {
		return err
	}
	c.r.curlSlotsRevoked(rec.ReplyID, rec.CurlSlotGrants, ids)
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// hasCurlSlotGrant reads the live record without copying it.
func (c *conv) hasCurlSlotGrant(slot string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.rec.CurlSlotGrants, slot)
}

// dropCurlSlotGrant runs in the loop, including a closing one, so the record
// it publishes on close already lacks the slot.
func (c *conv) dropCurlSlotGrant(slot string) error {
	if !c.hasCurlSlotGrant(slot) {
		return nil
	}
	if err := c.update(func(rec *Record) { rec.CurlSlotGrants = withoutCurlSlot(rec.CurlSlotGrants, slot) }); err != nil {
		return err
	}
	rec := c.record()
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// PurgeCurlSlot removes slot from every session grant list: live, parked,
// closed, and archive-detached. Resident closed sessions are found through
// their in-memory summaries and cold rows through a bounded metadata query by
// slot ID, so only a session that holds the slot is ever rewritten, and no
// cold session is hydrated, adopted, or promoted. It holds the grant writers'
// lock exclusively, so no grant naming slot can be validated or published
// until it returns; the auth store must already refuse slot in its validator
// (pending deletion) before calling it. A failure leaves the remaining grants
// in place and the caller keeps the slot.
func (r *Runner) PurgeCurlSlot(slot string) error {
	if slot == "" {
		return nil
	}
	r.curlGrantMu.Lock()
	defer r.curlGrantMu.Unlock()
	// The store already refuses the slot, so no approval of it can follow.
	r.InvalidateCurlApprovals(slot)
	for range curlSlotPurgeAttempts {
		if err := r.purgeResidentCurlSlot(slot); err != nil {
			return err
		}
		done, err := r.purgeColdCurlSlot(slot)
		if err != nil {
			return fmt.Errorf("purge curl slot grants: %w", err)
		}
		if done {
			return nil
		}
	}
	return errors.New("purge curl slot grants: sessions holding the slot kept changing")
}

// purgeResidentCurlSlot drops slot from one scan of resident holders. A
// session that moves meanwhile (loop ended, reopened, or detached to the
// archive) is decided by the next scan or by the cold pass.
func (r *Runner) purgeResidentCurlSlot(slot string) error {
	live, closed := r.curlSlotHolders(slot)
	var errs []error
	for _, c := range live {
		// A loop that ended moved its record to the closed index (or
		// parked it); the next scan finds it there.
		var err error
		if c.do(func() { err = c.dropCurlSlotGrant(slot) }) && err != nil {
			errs = append(errs, err)
		}
	}
	for _, id := range closed {
		if err := r.dropClosedCurlSlotGrant(id, slot); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("purge curl slot grants: %w", err)
	}
	return nil
}

// purgeColdCurlSlot drops slot from metadata rows with no resident entry,
// such as sessions ArchiveDetach released, including their deltas and
// private durable rows. Adoption and detach are the only moves between
// resident and cold, and both wait for it. It reports false, writing
// nothing, when a resident session still holds slot.
func (r *Runner) purgeColdCurlSlot(slot string) (bool, error) {
	r.archiveAdoptMu.Lock()
	defer r.archiveAdoptMu.Unlock()
	r.parkedWatchMu.Lock()
	defer r.parkedWatchMu.Unlock()
	if live, closed := r.curlSlotHolders(slot); len(live) != 0 || len(closed) != 0 {
		return false, nil
	}
	// Archive detach and adoption require the shared metadata store; without
	// it every session record stays resident.
	db := r.meta
	if db == nil {
		return true, nil
	}
	ctx := context.Background()
	after := ""
	for {
		ids, err := db.CurlSlotGrantCandidates(ctx, slot, after, curlSlotColdPage)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			if r.curlSlotResident(id) {
				// Memory owns this record; the holder scan above found
				// no grant to drop.
				continue
			}
			if err := r.dropColdCurlSlotGrant(db, id, slot); err != nil {
				return false, err
			}
		}
		if len(ids) < curlSlotColdPage {
			return true, nil
		}
		after = ids[len(ids)-1]
	}
}

// curlSlotResident reports whether the runner holds any in-memory entry
// for id, so its record is purged through memory instead of the store.
func (r *Runner) curlSlotResident(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, indexed := r.closedIndex[id]
	_, cached := r.closed[id]
	return indexed || cached || r.convs[id] != nil || r.parked[id] || r.unparking[id] != nil || r.expiring[id] != nil
}

// dropColdCurlSlotGrant rewrites one cold row and keeps the delta base of a
// previously resident record in step, under the same lock that orders it
// against persistSQLiteRecord.
func (r *Runner) dropColdCurlSlotGrant(db *wsmeta.Store, id, slot string) error {
	r.recordBaseMu.Lock()
	defer r.recordBaseMu.Unlock()
	res, err := db.DropCurlSlotGrant(context.Background(), id, slot)
	if err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	prev, ok := r.recordBase[id]
	if !res.Common || !ok || len(prev) == 0 {
		return nil
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(prev, &members) != nil || members == nil {
		// An unreadable base cannot diff; the next write rewrites the row.
		delete(r.recordBase, id)
		return nil
	}
	if res.Remaining == nil {
		delete(members, "curl_slot_grants")
	} else if members["curl_slot_grants"], err = json.Marshal(res.Remaining); err != nil {
		delete(r.recordBase, id)
		return nil
	}
	if rebased, err := json.Marshal(members); err == nil {
		r.recordBase[id] = rebased
	} else {
		delete(r.recordBase, id)
	}
	return nil
}

// curlSlotHolders scans one consistent snapshot of resident and closed
// sessions. Closed rows are read from summaries; no record is hydrated.
func (r *Runner) curlSlotHolders(slot string) ([]*conv, []string) {
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	var closed []string
	for id, s := range r.closedIndex {
		if _, open := r.convs[id]; open {
			continue
		}
		if slices.Contains(s.state.CurlSlotGrants, slot) {
			closed = append(closed, id)
		} else if rec, ok := r.closed[id]; ok && slices.Contains(rec.CurlSlotGrants, slot) {
			closed = append(closed, id)
		}
	}
	r.mu.Unlock()
	// Release r.mu before taking c.mu.
	live := convs[:0]
	for _, c := range convs {
		if c.hasCurlSlotGrant(slot) {
			live = append(live, c)
		}
	}
	slices.Sort(closed)
	return live, closed
}

// dropClosedCurlSlotGrant edits a closed or parked record the way closed
// settings edits do: serialized against reopen by the registration lock,
// hydrating only this session, and preserving unknown record members.
func (r *Runner) dropClosedCurlSlotGrant(id, slot string) error {
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return err
	}
	defer unlock()
	r.mu.Lock()
	_, open := r.convs[id]
	_, indexed := r.closedIndex[id]
	r.mu.Unlock()
	if open || !indexed {
		// Reopened or forgotten meanwhile: the next scan decides.
		return nil
	}
	rec, ok := r.loadClosedRecord(id)
	if !ok {
		return fmt.Errorf("session %s: closed record unavailable", id)
	}
	changed := slices.Contains(rec.CurlSlotGrants, slot)
	rec.CurlSlotGrants = withoutCurlSlot(rec.CurlSlotGrants, slot)
	if changed {
		if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
			return err
		}
	}
	r.mu.Lock()
	if _, still := r.closedIndex[id]; !still || r.convs[id] != nil {
		r.mu.Unlock()
		return nil
	}
	st := r.memoryClosedState(rec)
	st.CurlSlotGrants = slices.Clone(rec.CurlSlotGrants)
	r.storeClosedLocked(rec, st)
	r.bumpClosedRevLocked(id)
	r.mu.Unlock()
	r.pruneClosedBase()
	if changed {
		r.notify(rec.ReplyID, rec.Root)
	}
	return nil
}
