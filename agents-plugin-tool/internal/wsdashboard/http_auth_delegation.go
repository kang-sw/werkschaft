package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// The owner's per-slot delegable setting: whether a session that may use the
// slot can approve one request of a session under it. It lives in the metadata
// store, never in the sealed slot file, and only the owner routes below write
// it. A setting that cannot be read counts as off, so the owner is asked.

// httpAuthDelegationStore is the subset of *wsmeta.Store the setting uses.
type httpAuthDelegationStore interface {
	HTTPAuthDelegations(context.Context) (map[string]bool, error)
	SetHTTPAuthDelegable(ctx context.Context, slotID string, delegable bool) error
	DeleteHTTPAuthDelegations(ctx context.Context, slotIDs []string) error
}

// curlApprovalInvalidator is the runner seam (wsagent.Runner) that ends every
// approval of a slot. It never blocks.
type curlApprovalInvalidator interface {
	InvalidateCurlApprovals(slotID string)
}

// httpAuthDelegation mirrors the settings in memory. Lock order: ioMu, then
// the slot store's own locks or mu. mu is a leaf that no I/O runs under, so a
// pin check never waits for the metadata store.
type httpAuthDelegation struct {
	// Set by bindDelegation before the service is shared.
	meta       httpAuthDelegationStore
	invalidate func(slotID string)
	log        io.Writer

	ioMu   sync.Mutex // serializes metadata reads and writes
	failed bool       // under ioMu: the current outage was logged

	mu sync.Mutex
	// rows are the stored settings, valid only while loaded.
	loaded bool
	rows   map[string]bool
	// changes holds the last change of each slot since startup, drawn from
	// seq, so a setting turned off and on again never looks unchanged.
	seq     uint64
	changes map[string]uint64
}

// bindDelegation attaches the metadata store (nil when there is none) and the
// runner's approval seam. Call it once, before the service is shared.
func (a *HTTPAuth) bindDelegation(meta httpAuthDelegationStore, agents any, logw io.Writer) {
	if a == nil {
		return
	}
	a.delegation.meta, a.delegation.log = meta, logw
	if host, ok := agents.(curlApprovalInvalidator); ok {
		a.delegation.invalidate = host.InvalidateCurlApprovals
	}
}

// read returns id's setting, whether the settings are readable, and id's
// change marker. It does no I/O.
func (g *httpAuthDelegation) read(id string) (delegable, known bool, change uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loaded && g.rows[id], g.loaded, g.changes[id]
}

// changed marks id as changed, then ends its approvals. update, when present,
// publishes the change under the same lock.
func (g *httpAuthDelegation) changed(id string, update func()) {
	g.mu.Lock()
	if update != nil {
		update()
	}
	if g.changes == nil {
		g.changes = map[string]uint64{}
	}
	g.seq++
	g.changes[id] = g.seq
	g.mu.Unlock()
	if g.invalidate != nil {
		g.invalidate(id)
	}
}

// load reads the settings unless memory already holds them.
func (g *httpAuthDelegation) load() bool {
	if _, known, _ := g.read(""); known {
		return true
	}
	g.ioMu.Lock()
	defer g.ioMu.Unlock()
	return g.loadLocked()
}

// loadLocked is load with ioMu held. Only the first failure of an outage is
// logged, by its Go type: a store error can quote paths or values.
func (g *httpAuthDelegation) loadLocked() bool {
	if _, known, _ := g.read(""); known {
		return true
	}
	if g.meta == nil {
		if !g.failed {
			g.report("are unavailable without the metadata store; approvals go to the owner", nil)
		}
		g.failed = true
		return false
	}
	ctx, cancel := httpAuthProposalCtx()
	defer cancel()
	rows, err := g.meta.HTTPAuthDelegations(ctx)
	if err != nil {
		if !g.failed {
			g.report("cannot be read; approvals go to the owner", err)
		}
		g.failed = true
		return false
	}
	if rows == nil {
		rows = map[string]bool{}
	}
	g.failed = false
	g.mu.Lock()
	g.rows, g.loaded = rows, true
	g.mu.Unlock()
	return true
}

func (g *httpAuthDelegation) report(what string, err error) {
	if g.log == nil {
		return
	}
	if err != nil {
		fmt.Fprintf(g.log, "dashboard: HTTP auth delegation settings %s (error class %T)\n", what, err)
		return
	}
	fmt.Fprintf(g.log, "dashboard: HTTP auth delegation settings %s\n", what)
}

// httpAuthLinkedKey identifies the account key that linked slots send, which
// changes without any change of the slots. known is false when the source cannot tell.
type httpAuthLinkedKey struct {
	known, configured bool
	generation        uint64
}

func (a *HTTPAuth) linkedKey() httpAuthLinkedKey {
	var key httpAuthLinkedKey
	if source, ok := a.source.(openRouterMetaStore); ok {
		key.known = true
		key.configured, _, _, key.generation = source.OpenRouterUsageMeta()
	}
	// The metadata generation also moves when the same key is verified again,
	// which changes nothing an approval relies on.
	if generation, ok := openRouterKeyGeneration(a.source); ok {
		key.known, key.generation = true, generation
	}
	return key
}

// linkedKeyChanged ends the approvals of every linked slot after the key
// material they send changed. An unreadable store has no slot to approve, and
// each approval's policy compares the key itself.
func (a *HTTPAuth) linkedKeyChanged() {
	if a == nil || a.store == nil {
		return
	}
	slots, err := a.store.List()
	if err != nil {
		return
	}
	for _, s := range slots {
		if s.Linked {
			a.delegation.changed(s.ID, nil)
		}
	}
}

// ownerLookup is Lookup for the owner's writes and for metadata: a slot that
// has no secret still comes back, so the owner can enter it again or delete
// the slot.
func (a *HTTPAuth) ownerLookup(id string) (wshttpauth.Slot, wshttpauth.Material, uint64, error) {
	slot, m, generation, err := a.store.Lookup(id)
	if errors.Is(err, wshttpauth.ErrNoSecret) {
		err = nil
	}
	return slot, m, generation, err
}

// httpAuthPolicy is one slot's delegation policy when a request was prepared.
// It is small and holds no secret, so an approval may keep it.
type httpAuthPolicy struct {
	// Delegable is the owner's setting; false whenever Unavailable is set.
	Delegable bool
	// Unavailable reports that the setting could not be read.
	Unavailable bool
	// Change is the slot's change marker: it moves on every setting change
	// and owner edit, and never on a token refresh.
	Change uint64
	// LinkedGeneration is the generation of the key a linked slot sends, 0
	// for any other slot. The pin carries the slot's own generation.
	LinkedGeneration uint64

	a        *HTTPAuth
	slotID   string
	isLinked bool
	linked   httpAuthLinkedKey
}

// policy snapshots slotID's delegation policy. It may read the metadata store
// once, so call it when preparing a request and use current afterwards. The
// policy of a slot that cannot be read is never current.
func (a *HTTPAuth) policy(slotID string) httpAuthPolicy {
	p := httpAuthPolicy{slotID: slotID, Unavailable: true}
	if a == nil || a.store == nil {
		return p
	}
	slot, _, _, err := a.ownerLookup(slotID)
	if err != nil {
		return p
	}
	p.a, p.isLinked = a, slot.Linked
	a.delegation.load()
	delegable, known, change := a.delegation.read(slotID)
	p.Delegable, p.Unavailable, p.Change = delegable, !known, change
	if p.isLinked {
		p.linked = a.linkedKey()
		p.LinkedGeneration = p.linked.generation
		p.Delegable = p.Delegable && p.linked.known
	}
	return p
}

// current reports whether the policy still holds, from memory only: no setting
// change, owner edit, or deletion since the snapshot, even one undone since,
// and for a linked slot the same key. A delegable snapshot also
// ends while the settings are unreadable. Settings that become readable do not
// end an unavailable snapshot: only the owner can have answered for it.
// A stored slot's generation is left to its pin, which admits token refreshes.
func (p httpAuthPolicy) current() bool {
	if p.a == nil {
		return false
	}
	delegable, _, change := p.a.delegation.read(p.slotID)
	if change != p.Change || p.Delegable && !delegable {
		return false
	}
	if p.isLinked && (!p.linked.known || p.a.linkedKey() != p.linked) {
		return false
	}
	return p.a.store.Grantable(p.slotID)
}

// httpAuthTrackedWriter ends a slot's approvals after each write that changed
// it. A token refresh writes through Store.Rotate and is not seen here.
type httpAuthTrackedWriter struct {
	writer httpAuthWriter
	a      *HTTPAuth
}

func (w httpAuthTrackedWriter) SaveIfGeneration(slot wshttpauth.Slot, m wshttpauth.Material, generation uint64) (wshttpauth.Slot, error) {
	saved, err := w.writer.SaveIfGeneration(slot, m, generation)
	if err != nil {
		return saved, err
	}
	// An edit that changed nothing keeps the generation. A new slot has no
	// approvals to end.
	if generation != 0 {
		if _, _, now, err := w.a.store.Lookup(saved.ID); err != nil || now != generation {
			w.a.delegation.changed(saved.ID, nil)
		}
	}
	return saved, nil
}

func (w httpAuthTrackedWriter) DeleteIfGeneration(id string, generation uint64) error {
	if err := w.writer.DeleteIfGeneration(id, generation); err != nil {
		return err
	}
	w.a.dropDelegation(id)
	return nil
}

// dropDelegation follows id's deletion: it ends id's approvals and removes the
// settings of slots that no longer exist. The slot is already gone and its ID
// is never reused, so a failed removal is only logged; the next one retries it.
func (a *HTTPAuth) dropDelegation(id string) {
	g := &a.delegation
	g.changed(id, nil)
	g.ioMu.Lock()
	defer g.ioMu.Unlock()
	slots, err := a.store.List()
	if err != nil {
		return
	}
	live := make(map[string]bool, len(slots))
	for _, s := range slots {
		live[s.ID] = true
	}
	loaded := g.loadLocked()
	var gone []string
	g.mu.Lock()
	for id := range g.changes {
		if !live[id] {
			delete(g.changes, id)
		}
	}
	if loaded {
		for id := range g.rows {
			if !live[id] {
				gone = append(gone, id)
			}
		}
	}
	g.mu.Unlock()
	if len(gone) == 0 {
		return
	}
	ctx, cancel := httpAuthProposalCtx()
	defer cancel()
	if err := g.meta.DeleteHTTPAuthDelegations(ctx, gone); err != nil {
		g.report("of a deleted slot could not be removed", err)
		return
	}
	g.mu.Lock()
	for _, id := range gone {
		delete(g.rows, id)
	}
	g.mu.Unlock()
}

// httpAuthSlotGeneration is what a delegation nonce binds: the slot's
// generation and, for a linked slot, its key's.
type httpAuthSlotGeneration struct{ slot, key uint64 }

func (a *HTTPAuth) delegationGeneration(id string) (httpAuthSlotGeneration, error) {
	slot, _, generation, err := a.ownerLookup(id)
	if err != nil {
		return httpAuthSlotGeneration{}, httpAuthStoreError(err)
	}
	out := httpAuthSlotGeneration{slot: generation}
	if slot.Linked {
		out.key = a.linkedKey().generation
	}
	return out, nil
}

func httpAuthDelegationUnavailable() error {
	return httpAuthFail(http.StatusServiceUnavailable, "delegation_unavailable")
}

// setDelegable stores the owner's choice for id if neither the slot nor its
// setting changed since generation and change were read. An unchanged choice
// writes nothing.
func (a *HTTPAuth) setDelegable(id string, delegable bool, generation httpAuthSlotGeneration, change uint64) error {
	g := &a.delegation
	g.ioMu.Lock()
	defer g.ioMu.Unlock()
	if !g.loadLocked() {
		return httpAuthDelegationUnavailable()
	}
	now, err := a.delegationGeneration(id)
	if err != nil {
		return err
	}
	current, _, changedAt := g.read(id)
	if now != generation || changedAt != change {
		return wshttpauth.ErrStale
	}
	if current == delegable {
		return nil
	}
	ctx, cancel := httpAuthProposalCtx()
	defer cancel()
	if err := g.meta.SetHTTPAuthDelegable(ctx, id, delegable); err != nil {
		// The commit may have landed: forget the settings, so nothing is
		// delegable until the store is read again.
		g.changed(id, func() { g.loaded, g.rows = false, nil })
		g.report("could not be saved", err)
		return httpAuthDelegationUnavailable()
	}
	g.changed(id, func() { g.rows[id] = delegable })
	return nil
}

// httpAuthDelegationView is one slot's entry in the slots read.
type httpAuthDelegationView struct {
	Delegable   bool `json:"delegable"`
	Unavailable bool `json:"unavailable,omitempty"`
}

func (a *HTTPAuth) delegationViews(slots []wshttpauth.Slot) map[string]httpAuthDelegationView {
	a.delegation.load()
	out := make(map[string]httpAuthDelegationView, len(slots))
	for _, s := range slots {
		delegable, known, _ := a.delegation.read(s.ID)
		out[s.ID] = httpAuthDelegationView{Delegable: delegable, Unavailable: !known}
	}
	return out
}

type httpAuthDelegationNonceBody struct {
	SlotID string `json:"slot_id"`
}

// httpAuthDelegationNonce mints the nonce of one setting change, bound to the
// slot's generation and the setting the owner saw.
func (d *Daemon) httpAuthDelegationNonce(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthDelegationNonceBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	if body.SlotID == "" {
		return nil, httpAuthFail(http.StatusBadRequest, "slot_required")
	}
	a, err := d.httpAuthService()
	if err != nil {
		return nil, err
	}
	generation, err := a.delegationGeneration(body.SlotID)
	if err != nil {
		return nil, err
	}
	if !a.delegation.load() {
		return nil, httpAuthDelegationUnavailable()
	}
	_, _, change := a.delegation.read(body.SlotID)
	return d.mintHTTPAuthNonce(httpAuthNonceIntent{
		Action: httpAuthNonceDelegation, SlotID: body.SlotID, Change: change,
		Generation: generation.slot, LinkedGeneration: generation.key,
	})
}

// mintHTTPAuthNonce answers a nonce route.
func (d *Daemon) mintHTTPAuthNonce(intent httpAuthNonceIntent) (any, error) {
	nonce := d.httpAuthNonces.mint(intent)
	if nonce == "" {
		return nil, httpAuthFail(http.StatusServiceUnavailable, "nonce_unavailable")
	}
	return map[string]string{"nonce": nonce}, nil
}

type httpAuthDelegationBody struct {
	SlotID    string `json:"slot_id"`
	Delegable *bool  `json:"delegable"`
	Nonce     string `json:"nonce"`
}

type httpAuthDelegationResult struct {
	SlotID    string `json:"slot_id"`
	Delegable bool   `json:"delegable"`
}

func (d *Daemon) httpAuthDelegationSet(w http.ResponseWriter, r *http.Request) (any, error) {
	var body httpAuthDelegationBody
	if err := decodeHTTPAuthBody(w, r, &body); err != nil {
		return nil, err
	}
	switch {
	case body.SlotID == "":
		return nil, httpAuthFail(http.StatusBadRequest, "slot_required")
	case body.Delegable == nil:
		return nil, httpAuthFail(http.StatusBadRequest, "delegable_required")
	}
	a, err := d.httpAuthService()
	if err != nil {
		return nil, err
	}
	intent, err := d.consumeHTTPAuthIntent(body.Nonce, httpAuthNonceDelegation)
	if err != nil {
		return nil, err
	}
	if intent.SlotID != body.SlotID {
		return nil, httpAuthFail(http.StatusForbidden, "invalid_nonce")
	}
	generation := httpAuthSlotGeneration{slot: intent.Generation, key: intent.LinkedGeneration}
	if err := a.setDelegable(body.SlotID, *body.Delegable, generation, intent.Change); err != nil {
		return nil, err
	}
	return httpAuthDelegationResult{SlotID: body.SlotID, Delegable: *body.Delegable}, nil
}
