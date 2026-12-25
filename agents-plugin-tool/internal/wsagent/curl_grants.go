package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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

const (
	maxCurlSlotGrants     = 128
	maxCurlSlotIDLen      = 64
	curlSlotPurgeAttempts = 4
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

// setCurlSlotGrants runs in the loop; the caller holds lockCurlSlotGrants.
func (c *conv) setCurlSlotGrants(ids []string) error {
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
	if err := c.r.validateCurlSlotGrantsLocked(ids, rec.CurlSlotGrants); err != nil {
		return err
	}
	if err := c.update(func(rec *Record) { rec.CurlSlotGrants = slices.Clone(ids) }); err != nil {
		return err
	}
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
// and closed. Closed sessions are found through their in-memory summaries, so
// only a session that holds the slot is ever hydrated. It holds the grant
// writers' lock exclusively, so no grant naming slot can be validated or
// published until it returns; the auth store must already refuse slot in its
// validator (pending deletion) before calling it. A failure leaves the
// remaining grants in place and the caller keeps the slot.
func (r *Runner) PurgeCurlSlot(slot string) error {
	if slot == "" {
		return nil
	}
	r.curlGrantMu.Lock()
	defer r.curlGrantMu.Unlock()
	for range curlSlotPurgeAttempts {
		live, closed := r.curlSlotHolders(slot)
		if len(live) == 0 && len(closed) == 0 {
			return nil
		}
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
	}
	if live, closed := r.curlSlotHolders(slot); len(live) != 0 || len(closed) != 0 {
		return errors.New("purge curl slot grants: sessions holding the slot kept changing")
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
