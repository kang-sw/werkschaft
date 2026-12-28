package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// httpAuthOwnerHost is an agent host with an owner approval queue. It records
// each decision and each slot whose approvals were ended.
type httpAuthOwnerHost struct {
	httpAuthRouteHost
	queue       sync.Mutex
	cards       []ApprovalCard
	decideErr   error
	decisions   []string
	invalidated []string
}

func (h *httpAuthOwnerHost) PendingOwnerApprovals() []ApprovalCard {
	h.queue.Lock()
	defer h.queue.Unlock()
	return slices.Clone(h.cards)
}

func (h *httpAuthOwnerHost) DecideOwnerApproval(id string, approve bool) error {
	h.queue.Lock()
	defer h.queue.Unlock()
	h.decisions = append(h.decisions, fmt.Sprintf("%s=%t", id, approve))
	return h.decideErr
}

func (h *httpAuthOwnerHost) InvalidateCurlApprovals(slotID string) {
	h.queue.Lock()
	defer h.queue.Unlock()
	h.invalidated = append(h.invalidated, slotID)
}

// ended drains the recorded invalidations.
func (h *httpAuthOwnerHost) ended() []string {
	h.queue.Lock()
	defer h.queue.Unlock()
	out := h.invalidated
	h.invalidated = nil
	return out
}

// httpAuthKeySource is a linked key source with both generations: key moves
// with the key material, meta also when the same key is verified again.
type httpAuthKeySource struct {
	*curlTestSource
	key, meta atomic.Uint64
}

func (s *httpAuthKeySource) OpenRouterKeyGeneration() uint64 { return s.key.Load() }
func (s *httpAuthKeySource) OpenRouterUsageMeta() (bool, string, bool, uint64) {
	return true, "", false, s.meta.Load()
}

// httpAuthFaultyDelegations fails on demand in front of a real store.
type httpAuthFaultyDelegations struct {
	httpAuthDelegationStore
	readErr, writeErr error
}

func (s *httpAuthFaultyDelegations) HTTPAuthDelegations(ctx context.Context) (map[string]bool, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}
	return s.httpAuthDelegationStore.HTTPAuthDelegations(ctx)
}

func (s *httpAuthFaultyDelegations) SetHTTPAuthDelegable(ctx context.Context, id string, on bool) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	return s.httpAuthDelegationStore.SetHTTPAuthDelegable(ctx, id, on)
}

// httpAuthDelegationFixture is the owner's routes over a real sealed slot
// store and a real metadata store, without a running daemon.
type httpAuthDelegationFixture struct {
	*httpAuthRouteFixture
	owner   *httpAuthOwnerHost
	meta    *wsmeta.Store
	faults  *httpAuthFaultyDelegations
	source  *httpAuthKeySource
	keyring *wssecret.Keyring
	log     *syncLogBuf
}

func newHTTPAuthDelegationFixture(t *testing.T) *httpAuthDelegationFixture {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	meta, err := wsmeta.Open(filepath.Join(base, "dashboard"), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, meta.Close)
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Join(base, "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyring, _ := wssecret.OpenWithProtector(authDir, wssecret.MachineProtector(wssecret.ProtectorMachineID,
		func() string { return "0123456789abcdef0123456789abcdef" }))
	if keyring == nil {
		t.Fatal("no keyring handle")
	}
	owner, log := &httpAuthOwnerHost{}, &syncLogBuf{}
	store := wshttpauth.NewWithKeyring(authDir, 1, owner.PurgeCurlSlot, keyring)
	source := &httpAuthKeySource{curlTestSource: &curlTestSource{secret: httpAuthSecret(t, "")}}
	faults := &httpAuthFaultyDelegations{httpAuthDelegationStore: meta}
	d := &Daemon{agents: owner, meta: meta, log: log, httpAuth: newHTTPAuth(store, source, 1, curlTestNetwork(), nil)}
	d.httpAuth.bindDelegation(faults, owner, log)
	return &httpAuthDelegationFixture{
		httpAuthRouteFixture: &httpAuthRouteFixture{pageFixture: &pageFixture{d: d}, host: &owner.httpAuthRouteHost, store: store},
		owner:                owner, meta: meta, faults: faults, source: source, keyring: keyring, log: log,
	}
}

// slot registers one stored slot through the owner's form.
func (f *httpAuthDelegationFixture) slot(t *testing.T, name string) wshttpauth.Slot {
	t.Helper()
	return f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce,
		"profile": httpAuthRouteProfile(name, "https://"+name+".example.test/v1"), "secret": map[string]string{"value": f.secret(t)}}).Slot
}

// link creates one linked slot at path through the owner's form.
func (f *httpAuthDelegationFixture) link(t *testing.T, name, path string) wshttpauth.Slot {
	t.Helper()
	profile := httpAuthRouteProfile(name, "https://openrouter.ai"+path)
	profile.Alias = name
	return f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": profile, "linked_provider": "openrouter"}).Slot
}

// editLink saves slot, a stored linked slot.
func (f *httpAuthDelegationFixture) editLink(t *testing.T, slot wshttpauth.Slot) {
	t.Helper()
	f.save(t, map[string]any{"nonce": f.register(t, "", slot.ID).Nonce, "slot_id": slot.ID, "profile": slot})
}

func (f *httpAuthDelegationFixture) remove(t *testing.T, slotID string) {
	t.Helper()
	if status, out := f.call(t, http.MethodPost, "delete", map[string]string{"slot_id": slotID, "nonce": f.register(t, "", slotID).Nonce}); status != http.StatusOK {
		t.Fatalf("delete %s: %d %s", slotID, status, httpAuthRouteCode(out))
	}
}

func (f *httpAuthRouteFixture) mint(t *testing.T, sub string, body any) string {
	t.Helper()
	status, out := f.call(t, http.MethodPost, sub, body)
	var nonce string
	if status != http.StatusOK || len(out) != 1 || json.Unmarshal(out["nonce"], &nonce) != nil || len(nonce) != 2*httpAuthNonceLen {
		t.Fatalf("%s: %d %s", sub, status, httpAuthRouteCode(out))
	}
	return nonce
}

func (f *httpAuthRouteFixture) delegationNonce(t *testing.T, slotID string) string {
	t.Helper()
	return f.mint(t, "delegation-nonce", map[string]string{"slot_id": slotID})
}

func (f *httpAuthRouteFixture) delegate(t *testing.T, slotID string, on bool) {
	t.Helper()
	status, out := f.call(t, http.MethodPost, "delegation", map[string]any{"slot_id": slotID, "delegable": on, "nonce": f.delegationNonce(t, slotID)})
	if status != http.StatusOK || string(out["delegable"]) != fmt.Sprint(on) {
		t.Fatalf("delegate %s %t: %d %s", slotID, on, status, httpAuthRouteCode(out))
	}
}

// requireDelegation reads the slots route, whose map must hold exactly want.
func (f *httpAuthRouteFixture) requireDelegation(t *testing.T, want map[string]string) {
	t.Helper()
	status, out := f.call(t, http.MethodGet, "slots", nil)
	var got map[string]json.RawMessage
	var slots []map[string]json.RawMessage
	if status != http.StatusOK || json.Unmarshal(out["delegation"], &got) != nil || json.Unmarshal(out["slots"], &slots) != nil {
		t.Fatalf("slots: %d %s", status, httpAuthRouteCode(out))
	}
	if len(got) != len(want) || len(slots) != len(want) {
		t.Fatalf("delegation = %s for %d slots, want %v", out["delegation"], len(slots), want)
	}
	for id, view := range want {
		if string(got[id]) != view {
			t.Fatalf("delegation of %s = %s, want %s", id, got[id], view)
		}
	}
	for _, s := range slots {
		if _, ok := s["delegable"]; ok {
			t.Fatal("the setting leaked into the slot's own metadata")
		}
	}
}

const (
	httpAuthDelegableOff  = `{"delegable":false}`
	httpAuthDelegableOn   = `{"delegable":true}`
	httpAuthDelegableGone = `{"delegable":false,"unavailable":true}`
)

func TestHTTPAuthDelegationDefaultsToggleAndNonces(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	a, b := f.slot(t, "alpha"), f.slot(t, "beta")
	link := f.link(t, "openrouter", "/")
	linked := link.ID
	f.requireDelegation(t, map[string]string{linked: httpAuthDelegableOff, a.ID: httpAuthDelegableOff, b.ID: httpAuthDelegableOff})
	if got := f.owner.ended(); len(got) != 0 {
		t.Fatalf("creating slots ended approvals: %v", got)
	}

	f.delegate(t, a.ID, true)
	f.delegate(t, linked, true)
	if got := f.owner.ended(); !slices.Equal(got, []string{a.ID, linked}) {
		t.Fatalf("ended approvals = %v", got)
	}
	f.requireDelegation(t, map[string]string{linked: httpAuthDelegableOn, a.ID: httpAuthDelegableOn, b.ID: httpAuthDelegableOff})
	if rows, err := f.meta.HTTPAuthDelegations(context.Background()); err != nil || len(rows) != 2 || !rows[a.ID] || !rows[linked] {
		t.Fatalf("stored rows = %v, %v", rows, err)
	}
	// Choosing the current value again is no change.
	f.delegate(t, a.ID, true)
	if got := f.owner.ended(); len(got) != 0 {
		t.Fatalf("an unchanged choice ended approvals: %v", got)
	}

	set := func(id, nonce string) map[string]any {
		return map[string]any{"slot_id": id, "delegable": false, "nonce": nonce}
	}
	spent := f.delegationNonce(t, a.ID)
	f.expectError(t, "delegation", set(b.ID, spent), http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "delegation", set(a.ID, spent), http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "delegation", set(a.ID, f.register(t, "", a.ID).Nonce), http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "delete", map[string]string{"slot_id": a.ID, "nonce": f.delegationNonce(t, a.ID)}, http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "decide", map[string]any{"approval_id": a.ID, "approve": true, "nonce": f.delegationNonce(t, a.ID)}, http.StatusForbidden, "invalid_nonce")

	f.expectError(t, "delegation-nonce", `{}`, http.StatusBadRequest, "slot_required")
	f.expectError(t, "delegation-nonce", map[string]string{"slot_id": "slt_" + strings.Repeat("0", 32)}, http.StatusNotFound, "slot_not_found")
	f.expectError(t, "delegation", map[string]any{"delegable": true}, http.StatusBadRequest, "slot_required")
	f.expectError(t, "delegation", map[string]any{"slot_id": a.ID, "nonce": f.delegationNonce(t, a.ID)}, http.StatusBadRequest, "delegable_required")
	f.expectError(t, "delegation", map[string]any{"slot_id": a.ID, "delegable": true, "actor": "lead"}, http.StatusBadRequest, "invalid_json")
	if got := f.owner.ended(); len(got) != 0 || len(f.owner.decisions) != 0 {
		t.Fatalf("a refused write had an effect: %v %v", got, f.owner.decisions)
	}
	f.requireDelegation(t, map[string]string{linked: httpAuthDelegableOn, a.ID: httpAuthDelegableOn, b.ID: httpAuthDelegableOff})

	// A nonce covers the slot and the setting the owner saw.
	stale := map[string]struct {
		id     string
		change func()
	}{
		"setting": {a.ID, func() { f.delegate(t, a.ID, false); f.delegate(t, a.ID, true) }},
		"slot": {a.ID, func() {
			f.save(t, map[string]any{"nonce": f.register(t, "", a.ID).Nonce, "slot_id": a.ID, "profile": a, "secret": map[string]string{"value": f.secret(t)}})
		}},
		"linked slot": {linked, func() { link.TargetURL = "https://openrouter.ai/api"; f.editLink(t, link) }},
		"linked key":  {linked, func() { f.source.key.Add(1) }},
	}
	for name, tc := range stale {
		nonce := f.delegationNonce(t, tc.id)
		tc.change()
		if status, out := f.call(t, http.MethodPost, "delegation", set(tc.id, nonce)); status != http.StatusConflict || httpAuthRouteCode(out) != "stale" {
			t.Fatalf("nonce after a %s change: %d %s", name, status, httpAuthRouteCode(out))
		}
	}
}

// The owner's writes answer only the dashboard page on this machine, and a
// refused caller does not spend the nonce.
func TestHTTPAuthDelegationWritesNeedTheOwnerPage(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	slot := f.slot(t, "alpha")
	nonce := f.delegationNonce(t, slot.ID)
	body, _ := json.Marshal(map[string]any{"slot_id": slot.ID, "delegable": true, "nonce": nonce})
	for _, sub := range []string{"delegation-nonce", "delegation", "approval-nonce", "decide"} {
		for _, tc := range []struct {
			remote, origin string
			status         int
			code           string
		}{
			{"192.0.2.10:5000", "http://" + httpAuthRouteHostPort, http.StatusNotFound, "not_found"},
			{"127.0.0.1:5000", "http://evil.example", http.StatusForbidden, "cross_origin"},
		} {
			req := httptest.NewRequest(http.MethodPost, "http://"+httpAuthRouteHostPort+httpAuthRoutePrefix+"/"+sub, bytes.NewReader(body))
			req.RemoteAddr, req.Host = tc.remote, httpAuthRouteHostPort
			req.Header.Set("Origin", tc.origin)
			if status, out := f.serve(t, req); status != tc.status || httpAuthRouteCode(out) != tc.code {
				t.Fatalf("%s from %s %s: %d %s", sub, tc.remote, tc.origin, status, httpAuthRouteCode(out))
			}
		}
		if status, _ := f.call(t, http.MethodGet, sub, nil); status != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: %d", sub, status)
		}
	}
	if status, out := f.call(t, http.MethodPost, "delegation", string(body)); status != http.StatusOK {
		t.Fatalf("the owner's nonce was spent: %d %s", status, httpAuthRouteCode(out))
	}
}

// Owner writes end the open approvals of the slot they change and keep its
// setting; a policy snapshot from before never becomes current again.
func TestHTTPAuthDelegationOwnerWritesEndApprovals(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	a := f.d.httpAuth
	slot, other := f.slot(t, "alpha"), f.slot(t, "beta")
	f.delegate(t, slot.ID, true)
	f.owner.ended()
	untouched := a.policy(other.ID)

	for _, tc := range []struct {
		name   string
		ends   int
		change func()
	}{
		{"same values", 0, func() {
			f.save(t, map[string]any{"nonce": f.register(t, "", slot.ID).Nonce, "slot_id": slot.ID, "profile": slot, "keep_secret": true})
		}},
		{"new alias", 1, func() {
			slot.Alias = "alphaalias"
			f.save(t, map[string]any{"nonce": f.register(t, "", slot.ID).Nonce, "slot_id": slot.ID, "profile": slot, "keep_secret": true})
		}},
		{"new secret", 1, func() {
			f.save(t, map[string]any{"nonce": f.register(t, "", slot.ID).Nonce, "slot_id": slot.ID, "profile": slot, "secret": map[string]string{"value": f.secret(t)}})
		}},
		{"off and on", 2, func() { f.delegate(t, slot.ID, false); f.delegate(t, slot.ID, true) }},
	} {
		before := a.policy(slot.ID)
		if !before.current() || !before.Delegable || before.Unavailable {
			t.Fatalf("%s: fresh policy = %+v", tc.name, before)
		}
		tc.change()
		if got := f.owner.ended(); len(got) != tc.ends || len(got) > 0 && got[0] != slot.ID {
			t.Fatalf("%s ended approvals of %v, want %d", tc.name, got, tc.ends)
		}
		if before.current() != (tc.ends == 0) {
			t.Fatalf("%s: old policy current = %v", tc.name, before.current())
		}
		if now := a.policy(slot.ID); !now.Delegable || !now.current() {
			t.Fatalf("%s lost the owner's setting: %+v", tc.name, now)
		}
	}

	last := a.policy(slot.ID)
	f.remove(t, slot.ID)
	if got := f.owner.ended(); !slices.Equal(got, []string{slot.ID}) || last.current() {
		t.Fatalf("delete ended %v, old policy current = %v", got, last.current())
	}
	if rows, err := f.meta.HTTPAuthDelegations(context.Background()); err != nil || len(rows) != 0 {
		t.Fatalf("settings after delete = %v, %v", rows, err)
	}
	if !untouched.current() {
		t.Fatal("another slot's policy ended")
	}
}

// A linked slot follows the same rules; its edits need no secret.
func TestHTTPAuthDelegationLinkedOwnerWritesEndApprovals(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	a := f.d.httpAuth
	linked, other := f.link(t, "openrouter", "/"), f.link(t, "second", "/api")
	f.delegate(t, linked.ID, true)
	f.owner.ended()
	untouched, before := a.policy(other.ID), a.policy(linked.ID)
	f.editLink(t, linked)
	if got := f.owner.ended(); len(got) != 0 || !before.Delegable || !before.current() {
		t.Fatalf("an unchanged save ended %v, policy = %+v", got, before)
	}
	linked.TargetURL = "https://openrouter.ai/api/v1"
	f.editLink(t, linked)
	last := a.policy(linked.ID)
	if got := f.owner.ended(); !slices.Equal(got, []string{linked.ID}) || before.current() || !last.Delegable || !last.current() {
		t.Fatalf("a path edit ended %v, old policy current = %v, new = %+v", got, before.current(), last)
	}
	f.remove(t, linked.ID)
	if got := f.owner.ended(); !slices.Equal(got, []string{linked.ID}) || last.current() || !untouched.current() {
		t.Fatalf("delete ended %v, old policy current = %v, other = %v", got, last.current(), untouched.current())
	}
}

// A linked slot inherits neither the setting stored for the former built-in
// slot nor that of a deleted link. The next deletion removes the stored row.
func TestHTTPAuthDelegationLegacyRowIsNotInherited(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	const legacy = wshttpauth.LinkedOpenRouterID
	if err := f.meta.SetHTTPAuthDelegable(context.Background(), legacy, true); err != nil {
		t.Fatal(err)
	}
	first := f.link(t, "openrouter", "/")
	f.requireDelegation(t, map[string]string{first.ID: httpAuthDelegableOff})
	if p := f.d.httpAuth.policy(first.ID); p.Delegable || p.Unavailable {
		t.Fatalf("linked policy = %+v", p)
	}
	f.expectError(t, "delegation-nonce", map[string]string{"slot_id": legacy}, http.StatusNotFound, "slot_not_found")
	f.delegate(t, first.ID, true)
	f.remove(t, first.ID)
	if rows, err := f.meta.HTTPAuthDelegations(context.Background()); err != nil || len(rows) != 0 {
		t.Fatalf("settings after delete = %v, %v", rows, err)
	}
	second := f.link(t, "openrouter", "/")
	if second.ID == first.ID {
		t.Fatal("a recreated link kept its ID")
	}
	f.requireDelegation(t, map[string]string{second.ID: httpAuthDelegableOff})
}

func TestHTTPAuthDelegationUnreadableSettingsFailClosed(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	a := f.d.httpAuth
	slot, linked := f.slot(t, "alpha"), f.link(t, "openrouter", "/").ID
	if err := f.meta.SetHTTPAuthDelegable(context.Background(), slot.ID, true); err != nil {
		t.Fatal(err)
	}
	const detail = "synthetic-store-detail"
	f.faults.readErr = errors.New(detail)
	gone := map[string]string{linked: httpAuthDelegableGone, slot.ID: httpAuthDelegableGone}
	f.requireDelegation(t, gone)
	f.requireDelegation(t, gone)
	f.expectError(t, "delegation-nonce", map[string]string{"slot_id": slot.ID}, http.StatusServiceUnavailable, "delegation_unavailable")
	during := a.policy(slot.ID)
	if during.Delegable || !during.Unavailable || !during.current() {
		t.Fatalf("policy during the outage = %+v", during)
	}
	// One line per outage, with the error's type only.
	if text := f.log.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, "*errors.errorString") || strings.Contains(text, detail) {
		t.Fatalf("diagnostic = %q", text)
	}

	// Once readable, the stored choice is back. The outage snapshot stays valid,
	// because only the owner can have answered it, until the owner edits.
	f.faults.readErr = nil
	f.requireDelegation(t, map[string]string{linked: httpAuthDelegableOff, slot.ID: httpAuthDelegableOn})
	if !during.current() || !a.policy(slot.ID).Delegable {
		t.Fatal("recovery ended the owner's request or lost the setting")
	}
	f.owner.ended()

	// A failed write may have landed: nothing is delegable until the next read.
	before := a.policy(slot.ID)
	nonce := f.delegationNonce(t, slot.ID)
	f.faults.writeErr, f.faults.readErr = errors.New(detail), errors.New(detail)
	off := map[string]any{"slot_id": slot.ID, "delegable": false, "nonce": nonce}
	f.expectError(t, "delegation", off, http.StatusServiceUnavailable, "delegation_unavailable")
	if got := f.owner.ended(); !slices.Equal(got, []string{slot.ID}) || before.current() || during.current() {
		t.Fatalf("failed write ended %v, old policies current = %v %v", got, before.current(), during.current())
	}
	if a.policy(slot.ID).Delegable {
		t.Fatal("delegable after a failed write")
	}
	f.faults.writeErr, f.faults.readErr = nil, nil
	f.expectError(t, "delegation", off, http.StatusForbidden, "invalid_nonce")
	if !a.policy(slot.ID).Delegable || strings.Contains(f.log.String(), detail) {
		t.Fatal("the stored setting was lost, or a diagnostic quoted the store error")
	}

	// Without a metadata store every slot is unavailable.
	bare := newHTTPAuth(f.store, f.source, 1, curlTestNetwork(), nil)
	bare.bindDelegation(nil, f.owner, f.log)
	if p := bare.policy(slot.ID); p.Delegable || !p.Unavailable {
		t.Fatalf("policy without a store = %+v", p)
	}
}

// The account key changes without its slots: the approvals of every linked slot
// follow the key material and ignore a recheck of the same key.
func TestHTTPAuthDelegationLinkedKeyRotation(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	a, linked, second := f.d.httpAuth, f.link(t, "openrouter", "/").ID, f.link(t, "second", "/api").ID
	stored := f.slot(t, "alpha")
	f.delegate(t, linked, true)
	f.owner.ended()
	other := a.policy(stored.ID)
	p := a.policy(linked)
	if !p.Delegable || !p.current() {
		t.Fatalf("linked policy = %+v", p)
	}
	f.source.meta.Add(1)
	if !p.current() {
		t.Fatal("verifying the same key again ended the policy")
	}
	f.source.key.Add(1)
	if p.current() {
		t.Fatal("the policy survived a new key")
	}
	p = a.policy(linked)
	if !p.Delegable || !p.current() {
		t.Fatalf("policy after rotation = %+v", p)
	}
	f.d.notifyOpenRouterKeyChanged()
	got, want := f.owner.ended(), []string{linked, second}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) || p.current() || !other.current() {
		t.Fatalf("key change ended %v; linked current %v, stored current %v", got, p.current(), other.current())
	}

	// A source that cannot identify its key never supports a delegable policy.
	blind := newHTTPAuth(f.store, f.source.curlTestSource, 1, curlTestNetwork(), nil)
	blind.bindDelegation(f.meta, f.owner, f.log)
	if p := blind.policy(linked); p.Delegable || p.current() {
		t.Fatalf("policy over an unidentified key = %+v", p)
	}
}

// The account route ends the approvals of every linked slot on new key material
// only, and a removed key leaves the slots failing closed.
func TestHTTPAuthDelegationAccountKeyRoute(t *testing.T) {
	d := authFixture(t)
	owner := &httpAuthOwnerHost{}
	store := &openRouterKeyTestStore{Store: wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))}
	d.agents, d.credentials = owner, store
	slots := newHTTPAuthTestStore()
	linked := slots.link(wshttpauth.DefaultShared)
	second := linked
	second.ID, second.Name, second.Alias, second.TargetURL = "slt_linked_b", "second", "", "https://openrouter.ai/api"
	slots.put(second, wshttpauth.Material{})
	d.httpAuth = newHTTPAuth(slots, store, 1, curlTestNetwork(), nil)
	d.httpAuth.bindDelegation(nil, owner, nil)
	key := func() string {
		t.Helper()
		_, target, err := d.httpAuth.resolveSession(httpAuthURL(t, "https://openrouter.ai/v1"), "", httpAuthSession(&httpAuthGrants{}, nil))
		if err != nil || target == nil {
			t.Fatalf("resolve: %v %v", target, err)
		}
		cred, err := target.Credential(context.Background())
		if configured := d.httpAuth.linkedKey().configured; configured != (err == nil) || err != nil && !strings.Contains(err.Error(), "Settings Account") {
			t.Fatalf("credential with a configured key (%v): %v", configured, err)
		}
		return strings.TrimPrefix(cred.value, "Bearer ")
	}
	if key() != "" {
		t.Fatal("a key before any was set")
	}
	for _, step := range []struct {
		body string
		ends bool
		key  string
	}{
		{`{"op":"set","provider":"openrouter","key":"` + credFixtureKey + `"}`, true, credFixtureKey},
		{`{"op":"set","provider":"openrouter","key":"` + credFixtureKey + `"}`, false, credFixtureKey},
		{`{"op":"recheck","provider":"openrouter"}`, false, credFixtureKey},
		{`{"op":"set","provider":"openrouter_voice","key":"` + credFixtureKey2 + `"}`, false, credFixtureKey},
		{`{"op":"set","provider":"openrouter","key":"` + credFixtureKey2 + `"}`, true, credFixtureKey2},
		{`{"op":"remove","provider":"openrouter"}`, true, ""},
	} {
		before, beforeSecond := d.httpAuth.policy(linked.ID), d.httpAuth.policy(second.ID)
		if w := requestAccount(t, d, http.MethodPost, "key", step.body); w.Code != http.StatusOK {
			t.Fatalf("account key: %d", w.Code)
		}
		var want []string
		if step.ends {
			want = []string{linked.ID, second.ID}
		}
		if got := owner.ended(); !slices.Equal(got, want) || before.current() == step.ends || beforeSecond.current() == step.ends {
			t.Fatalf("ended %v, want %v; old policies current = %v %v", got, want, before.current(), beforeSecond.current())
		}
		if key() != step.key {
			t.Fatal("the linked slot does not send the account's current key")
		}
	}
}

// httpAuthDocV0570 is the sealed document as v0.57.0 decodes it. That version
// refuses unknown members, so this copy must never gain one.
type httpAuthDocV0570 struct {
	Slots []struct {
		ID                 string    `json:"id"`
		Name               string    `json:"slot"`
		Alias              string    `json:"alias"`
		TargetURL          string    `json:"target_url"`
		AllowHTTPPlaintext bool      `json:"allow_http_plaintext"`
		GitHost            string    `json:"git_host"`
		APIHost            string    `json:"api_host"`
		Visibility         string    `json:"visibility"`
		Method             string    `json:"auth_method"`
		Field              string    `json:"field"`
		Prefix             string    `json:"prefix"`
		TokenEndpoint      string    `json:"token_endpoint"`
		ClientID           string    `json:"client_id"`
		Scopes             []string  `json:"scopes"`
		ExpiresAt          time.Time `json:"expires_at"`
		ProviderRef        string    `json:"provider_ref"`
		Generation         uint64    `json:"generation"`
		Secrets            struct {
			Value        string `json:"value"`
			Username     string `json:"username"`
			Password     string `json:"password"`
			ClientSecret string `json:"client_secret"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"secrets"`
	} `json:"slots"`
}

// requireV0570Reads decodes raw as v0.57.0 does. It must hold exactly the slots
// of ids, whose value says whether the slot is linked: v0.57.0 refuses a store
// with a provider reference, so a link shows only as a slot without a secret.
func (f *httpAuthDelegationFixture) requireV0570Reads(t *testing.T, raw []byte, ids map[string]bool) {
	t.Helper()
	strict := func(data []byte, v any) {
		t.Helper()
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if dec.Decode(v) != nil {
			t.Fatal("v0.57.0 cannot decode the sealed store")
		}
	}
	var outer struct {
		SchemaVersion int                `json:"schema_version"`
		Envelope      *wssecret.Envelope `json:"envelope"`
	}
	strict(raw, &outer)
	sealer, err := f.keyring.Sealer(wssecret.PurposeHTTPAuth)
	if err != nil || outer.SchemaVersion != 1 || outer.Envelope == nil {
		t.Fatalf("sealed file: schema %d, %v", outer.SchemaVersion, err)
	}
	plain, err := sealer.OpenEnvelope(*outer.Envelope, []byte("werkschaft/http-auth.json/v1"))
	if err != nil {
		t.Fatal(err)
	}
	var doc httpAuthDocV0570
	strict(plain, &doc)
	if len(doc.Slots) != len(ids) || bytes.Contains(plain, []byte("provider_ref")) {
		t.Fatalf("sealed slots = %d, or a provider reference was stored", len(doc.Slots))
	}
	for _, s := range doc.Slots {
		linked, ok := ids[s.ID]
		if !ok || reflect.ValueOf(s.Secrets).IsZero() != linked {
			t.Fatalf("sealed slot %s: expected %v, linked %v, or its secrets do not match", s.ID, ok, linked)
		}
		if linked && (!strings.HasPrefix(s.TargetURL, "https://openrouter.ai/") || s.Method != wshttpauth.Bearer || s.Visibility != wshttpauth.ExplicitGrant || s.Generation == 0) {
			t.Fatalf("sealed linked slot = %s %s %s, generation %d", s.TargetURL, s.Method, s.Visibility, s.Generation)
		}
	}
}

func TestHTTPAuthDelegationKeepsTheSealedStoreReadableByV0570(t *testing.T) {
	f := newHTTPAuthDelegationFixture(t)
	slot, linked := f.slot(t, "alpha"), f.link(t, "openrouter", "/")
	ids := map[string]bool{slot.ID: false, linked.ID: true}
	read := func() []byte {
		t.Helper()
		raw, err := os.ReadFile(f.store.Path())
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := read()
	f.delegate(t, slot.ID, true)
	f.delegate(t, linked.ID, true)
	after := read()
	if !bytes.Equal(before, after) {
		t.Fatal("a delegation change rewrote the sealed slot store")
	}
	f.requireV0570Reads(t, after, ids)
	slot.Alias = "alphaalias"
	f.save(t, map[string]any{"nonce": f.register(t, "", slot.ID).Nonce, "slot_id": slot.ID, "profile": slot, "keep_secret": true})
	linked.TargetURL = "https://openrouter.ai/api/v1"
	f.editLink(t, linked)
	f.requireV0570Reads(t, read(), ids)
}

// An agent's request reaches the owner without a delegation choice, and
// neither it nor the save form can carry one.
func TestHTTPAuthDelegationIsNotProposable(t *testing.T) {
	dec := json.NewDecoder(strings.NewReader(`{"target_url":"https://api.example.test/v1","slot":"api","auth_method":"bearer","reason":"r","delegable":true}`))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&HTTPAuthRecipe{}); err == nil {
		t.Fatal("the agent recipe has a delegable member")
	}
	f := newHTTPAuthDelegationFixture(t)
	body := fmt.Sprintf(`{"nonce":%q,"profile":{"slot":"api","target_url":"https://api.example.test/v1","visibility":"explicit-grant","auth_method":"bearer","delegable":true},"secret":{"value":%q}}`,
		f.register(t, "", "").Nonce, f.secret(t))
	f.expectError(t, "save", body, http.StatusBadRequest, "invalid_json")
	f.requireDelegation(t, map[string]string{})
}

// The started daemon binds the settings to its metadata store and its runner.
func TestHTTPAuthDelegationSurvivesARestart(t *testing.T) {
	owner := &httpAuthOwnerHost{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = owner })
	// Only the slots are in memory: the sealed store would use the host identity.
	slots := newHTTPAuthTestStore()
	linked := slots.link(wshttpauth.ExplicitGrant).ID
	f.d.httpAuth.store = slots
	routes := &httpAuthRouteFixture{pageFixture: f}
	routes.requireDelegation(t, map[string]string{linked: httpAuthDelegableOff})
	routes.delegate(t, linked, true)
	if got := owner.ended(); !slices.Equal(got, []string{linked}) {
		t.Fatalf("ended approvals = %v", got)
	}
	f.d.Close()
	f.d = restartHiringFixture(t, f, DaemonOptions{Agents: &httpAuthOwnerHost{}})
	f.d.httpAuth.store = slots
	routes.requireDelegation(t, map[string]string{linked: httpAuthDelegableOn})
}
