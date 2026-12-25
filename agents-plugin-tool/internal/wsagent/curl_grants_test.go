package wsagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fakeCurlSlots mirrors wshttpauth.Store's grant seam: Delete publishes a
// pending deletion that Grantable refuses, purges session grants, then
// removes the slot.
type fakeCurlSlots struct {
	mu       sync.Mutex
	slots    map[string]bool
	deleting string
	r        *Runner
	// onGrantable runs after the answer is decided, outside mu.
	onGrantable func(id string)
}

func newFakeCurlSlots(ids ...string) *fakeCurlSlots {
	f := &fakeCurlSlots{slots: map[string]bool{}}
	for _, id := range ids {
		f.slots[id] = true
	}
	return f
}

func (f *fakeCurlSlots) Grantable(id string) bool {
	f.mu.Lock()
	ok := f.slots[id] && f.deleting != id
	hook := f.onGrantable
	f.mu.Unlock()
	if hook != nil {
		hook(id)
	}
	return ok
}

func (f *fakeCurlSlots) Delete(id string, pending, beforeRemove func()) error {
	f.mu.Lock()
	f.deleting = id
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.deleting = ""
		f.mu.Unlock()
	}()
	if pending != nil {
		pending()
	}
	if err := f.r.PurgeCurlSlot(id); err != nil {
		return err
	}
	if beforeRemove != nil {
		beforeRemove()
	}
	f.mu.Lock()
	delete(f.slots, id)
	f.mu.Unlock()
	return nil
}

func curlSlotTestID(i int) string { return fmt.Sprintf("slt_%032x", i) }

func TestCurlSlotGrantsRecordRoundTripAndOmission(t *testing.T) {
	var rec Record
	if err := json.Unmarshal([]byte(`{"id":"old","lead":true,"future":{"a":1}}`), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.CurlSlotGrants != nil {
		t.Fatal("legacy record has grants")
	}
	a, b := curlSlotTestID(1), curlSlotTestID(2)
	rec.CurlSlotGrants = []string{a, b}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"curl_slot_grants":["`+a+`","`+b+`"]`) || !strings.Contains(string(raw), `"future"`) {
		t.Fatalf("round trip: %s", raw)
	}
	var back Record
	if err := json.Unmarshal(raw, &back); err != nil || !slices.Equal(back.CurlSlotGrants, rec.CurlSlotGrants) {
		t.Fatalf("decode: %v %v", back.CurlSlotGrants, err)
	}
	if _, unknown := back.unknown["curl_slot_grants"]; unknown {
		t.Fatal("known member kept as unknown")
	}
	for _, empty := range [][]string{nil, {}} {
		rec.CurlSlotGrants = empty
		raw, _ = json.Marshal(rec)
		if strings.Contains(string(raw), "curl_slot_grants") {
			t.Fatalf("empty grants not omitted: %s", raw)
		}
		st, _ := json.Marshal(State{CurlSlotGrants: empty})
		if strings.Contains(string(st), "curl_slot_grants") {
			t.Fatalf("empty state grants not omitted: %s", st)
		}
	}
	rec.CurlSlotGrants = []string{a}
	st := closedState(rec)
	if !slices.Equal(st.CurlSlotGrants, []string{a}) {
		t.Fatalf("closed projection: %v", st.CurlSlotGrants)
	}
	if got := (closedSummary{state: st}).record(); !slices.Equal(got.CurlSlotGrants, []string{a}) {
		t.Fatalf("summary record: %v", got.CurlSlotGrants)
	}
	got, err := normalizeCurlSlotGrants([]string{b, a, b})
	if err != nil || !slices.Equal(got, []string{a, b}) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	if got, err := normalizeCurlSlotGrants([]string{}); err != nil || got != nil {
		t.Fatalf("empty normalize: %v %v", got, err)
	}
	for _, bad := range [][]string{{""}, {"../x"}, {"slt x"}, {strings.Repeat("a", maxCurlSlotIDLen+1)}} {
		if _, err := normalizeCurlSlotGrants(bad); requestStatus(err) != http.StatusBadRequest {
			t.Fatalf("bad %q: %v", bad, err)
		}
	}
	many := make([]string, maxCurlSlotGrants+1)
	for i := range many {
		many[i] = curlSlotTestID(i)
	}
	if _, err := normalizeCurlSlotGrants(many); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("too many: %v", err)
	}
}

func TestCurlSlotGrantsHTTPCreateSettingsAndGates(t *testing.T) {
	t.Parallel()
	a, b, unknown := curlSlotTestID(1), curlSlotTestID(2), curlSlotTestID(3)
	h := permissionHarness(t).start()
	create := map[string]any{"root": h.root, "harness": BackendClaude, "curl_slot_grants": []string{b, a}}
	if res := h.route(localBrowser, http.MethodPost, "/agents/leads", create); res.status != http.StatusServiceUnavailable {
		t.Fatalf("no validator: %d %s", res.status, res.body)
	}
	fake := newFakeCurlSlots(a, b)
	h.runner.SetCurlSlotValidator(fake.Grantable)
	for _, path := range []string{"/agents/leads", "/agents/leads/permission"} {
		body := map[string]any{"root": h.root, "harness": BackendClaude, "curl_slot_grants": []string{b, a, a}}
		if path == "/agents/leads/permission" {
			body["permission_level"] = "read-only"
		}
		res := h.route(localBrowser, http.MethodPost, path, body)
		if res.status != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, res.status, res.body)
		}
		st := decodeState(t, res)
		if !slices.Equal(st.CurlSlotGrants, []string{a, b}) {
			t.Fatalf("create: %+v", st.CurlSlotGrants)
		}
		for _, suffix := range []string{"settings", "settings/permission"} {
			settings := map[string]any{"curl_slot_grants": []string{b}}
			if suffix == "settings/permission" {
				settings["permission_level"] = "read-only"
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+suffix, settings)
			if res.status != http.StatusOK || !slices.Equal(decodeState(t, res).CurlSlotGrants, []string{b}) {
				t.Fatalf("%s: %d %s", suffix, res.status, res.body)
			}
			for _, bad := range [][]string{{unknown}, {"../x"}} {
				settings["curl_slot_grants"] = bad
				res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+suffix, settings)
				if res.status != http.StatusBadRequest {
					t.Fatalf("invalid %s: %d %s", suffix, res.status, res.body)
				}
			}
			if got := h.state(st.ID).CurlSlotGrants; !slices.Equal(got, []string{b}) {
				t.Fatalf("refusal mutated %s: %v", suffix, got)
			}
		}
		// Omission leaves the list unchanged.
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"curl_access": true})
		if res.status != http.StatusOK || !slices.Equal(decodeState(t, res).CurlSlotGrants, []string{b}) {
			t.Fatalf("omitted: %d %s", res.status, res.body)
		}
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "read-only", "curl_slot_grants": nil})
		if res.status != http.StatusBadRequest {
			t.Fatalf("null selection: %d %s", res.status, res.body)
		}
		// An empty list clears and is omitted on disk.
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"curl_slot_grants": []string{}})
		if res.status != http.StatusOK || len(decodeState(t, res).CurlSlotGrants) != 0 {
			t.Fatalf("clear: %d %s", res.status, res.body)
		}
		raw, err := os.ReadFile(recordPath(wsdashboard.SessionDir(h.dir, st.ID)))
		if err != nil || strings.Contains(string(raw), "curl_slot_grants") {
			t.Fatalf("cleared record: %v %s", err, raw)
		}
		body["curl_slot_grants"] = []string{unknown}
		if res := h.route(localBrowser, http.MethodPost, path, body); res.status != http.StatusBadRequest {
			t.Fatalf("unknown create: %d %s", res.status, res.body)
		}
	}
	// Clearing never needs the validator.
	h.runner.SetCurlSlotValidator(nil)
	st := decodeState(t, h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{"root": h.root, "harness": BackendClaude}))
	if _, err := h.runner.SetCurlSlotGrants(st.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.SetCurlSlotGrants(st.ID, []string{a}); requestStatus(err) != http.StatusServiceUnavailable {
		t.Fatalf("grant without validator: %v", err)
	}
}

func TestCurlSlotGrantsChildAndCompanionExclusion(t *testing.T) {
	t.Parallel()
	a := curlSlotTestID(1)
	ch, _ := agentLeadHarness(t)
	ch.runner.SetCurlSlotValidator(newFakeCurlSlots(a).Grantable)
	parent := ch.lead(BackendClaude, LeadOptions{PermissionMode: "auto", CurlAccess: true, CurlSlotGrants: []string{a}})
	if !slices.Equal(parent.CurlSlotGrants, []string{a}) {
		t.Fatalf("parent: %v", parent.CurlSlotGrants)
	}
	spawned, err := ch.runner.AgentSpawn(ch.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	child := agentID(spawned.Address)
	if rec, ok := ch.runner.recordOf(child); !ok || rec.CurlSlotGrants != nil {
		t.Fatalf("child inherited: %+v", rec.CurlSlotGrants)
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		res := ch.route(localBrowser, http.MethodPost, "/agents/"+child+"/"+suffix, map[string]any{"permission_level": "read-only", "curl_slot_grants": []string{a}})
		if res.status != http.StatusForbidden {
			t.Fatalf("child %s: %d %s", suffix, res.status, res.body)
		}
	}
	if _, err := ch.runner.SetCurlSlotGrants(child, []string{a}); requestStatus(err) != http.StatusForbidden {
		t.Fatalf("setter accepted child: %v", err)
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		t.Run(suffix, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			env.runner.SetCurlSlotValidator(newFakeCurlSlots(a).Grantable)
			st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "sonnet", CurlSlotGrants: []string{a}})
			if st.CurlSlotGrants != nil {
				t.Fatal("companion kept creation grants")
			}
			raw := `{"curl_slot_grants":["` + a + `"]}`
			if suffix == "settings/permission" {
				raw = `{"curl_slot_grants":["` + a + `"],"permission_level":"workdir-write"}`
			}
			if w := choicePost(t, env, st.ID, suffix, raw); w.Code != http.StatusForbidden {
				t.Fatalf("companion: %d %s", w.Code, w.Body.String())
			}
			if rec, _ := env.runner.recordOf(st.ID); rec.CurlSlotGrants != nil {
				t.Fatal("refusal mutated companion")
			}
		})
	}
}

// curlSlotTestRunner starts a file-backed runner with fake slots.
func curlSlotTestRunner(t *testing.T, slots ...string) (*leadHarness, *Runner, *fakeCurlSlots) {
	t.Helper()
	h := newLeadHarness(t)
	r := NewRunner(h.opts)
	r.Start(nil)
	t.Cleanup(r.Close)
	fake := newFakeCurlSlots(slots...)
	fake.r = r
	r.SetCurlSlotValidator(fake.Grantable)
	return h, r, fake
}

func curlSlotCreate(t *testing.T, h *leadHarness, r *Runner, grants ...string) string {
	t.Helper()
	st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{CurlSlotGrants: grants})
	if err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func persistedCurlSlotGrants(t *testing.T, r *Runner, id string) ([]string, map[string]json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile(recordPath(wsdashboard.SessionDir(r.opts.Dir, id)))
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	var grants []string
	if v, ok := members["curl_slot_grants"]; ok {
		if err := json.Unmarshal(v, &grants); err != nil {
			t.Fatal(err)
		}
	}
	return grants, members
}

func TestCurlSlotPurgeLiveClosedColdAndParked(t *testing.T) {
	t.Parallel()
	x, y := curlSlotTestID(1), curlSlotTestID(2)
	h, r, fake := curlSlotTestRunner(t, x, y)
	live := curlSlotCreate(t, h, r, x, y)
	cold := curlSlotCreate(t, h, r, x)
	unrelated := curlSlotCreate(t, h, r, y)
	parked := curlSlotCreate(t, h, r, x)
	for _, id := range []string{cold, unrelated, parked} {
		if _, err := r.CloseConversation(id); err != nil {
			t.Fatal(err)
		}
	}
	// Evict the cold rows to summaries only, and give one record a newer
	// writer's member that the purge must preserve.
	r.mu.Lock()
	for _, id := range []string{cold, unrelated} {
		delete(r.closed, id)
		delete(r.closedRows, id)
	}
	if r.parked == nil {
		r.parked = map[string]bool{}
	}
	r.parked[parked] = true
	r.mu.Unlock()
	t.Cleanup(func() {
		r.mu.Lock()
		delete(r.parked, parked)
		r.mu.Unlock()
	})
	path := recordPath(wsdashboard.SessionDir(r.opts.Dir, cold))
	_, members := persistedCurlSlotGrants(t, r, cold)
	members["future_member"] = json.RawMessage(`{"kept":true}`)
	raw, _ := json.Marshal(members)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := fake.Delete(x, nil, nil); err != nil {
		t.Fatal(err)
	}

	if got := r.conv(live).record().CurlSlotGrants; !slices.Equal(got, []string{y}) {
		t.Fatalf("live record: %v", got)
	}
	for id, want := range map[string][]string{live: {y}, cold: nil, unrelated: {y}, parked: nil} {
		if got, _ := persistedCurlSlotGrants(t, r, id); !slices.Equal(got, want) {
			t.Fatalf("persisted %s: %v want %v", id, got, want)
		}
		st, err := r.Get(id)
		if err != nil || !slices.Equal(st.CurlSlotGrants, want) {
			t.Fatalf("state %s: %v %v", id, st.CurlSlotGrants, err)
		}
	}
	_, members = persistedCurlSlotGrants(t, r, cold)
	var future struct{ Kept bool }
	if err := json.Unmarshal(members["future_member"], &future); err != nil || !future.Kept {
		t.Fatalf("unknown member lost: %s %v", members["future_member"], err)
	}
	r.mu.Lock()
	_, unparked := r.convs[parked]
	r.mu.Unlock()
	if unparked {
		t.Fatal("purge unparked a session")
	}
	if _, err := r.SetCurlSlotGrants(live, []string{x, y}); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("deleted slot regranted: %v", err)
	}
}

func TestCurlSlotPurgeNeverHydratesUnrelatedColdSessions(t *testing.T) {
	t.Parallel()
	x, y := curlSlotTestID(1), curlSlotTestID(2)
	h, r, fake := curlSlotTestRunner(t, x, y)
	holder := curlSlotCreate(t, h, r, x)
	unrelated := curlSlotCreate(t, h, r, y)
	none := curlSlotCreate(t, h, r)
	for _, id := range []string{holder, unrelated, none} {
		if _, err := r.CloseConversation(id); err != nil {
			t.Fatal(err)
		}
	}
	r.mu.Lock()
	for _, id := range []string{holder, unrelated, none} {
		delete(r.closed, id)
		delete(r.closedRows, id)
	}
	r.mu.Unlock()
	if err := fake.Delete(x, nil, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	_, hydratedUnrelated := r.closed[unrelated]
	_, hydratedNone := r.closed[none]
	summary := r.closedIndex[holder].state.CurlSlotGrants
	r.mu.Unlock()
	if hydratedUnrelated || hydratedNone {
		t.Fatal("purge hydrated an unrelated cold session")
	}
	if summary != nil {
		t.Fatalf("holder summary kept slot: %v", summary)
	}
	if got, _ := persistedCurlSlotGrants(t, r, holder); got != nil {
		t.Fatalf("holder persisted: %v", got)
	}
}

func TestCurlSlotPurgeConcurrentGrantNotReadded(t *testing.T) {
	t.Parallel()
	t.Run("pending_refuses_after_purge", func(t *testing.T) {
		x := curlSlotTestID(1)
		h, r, fake := curlSlotTestRunner(t, x)
		id := curlSlotCreate(t, h, r)
		var regrant error
		if err := fake.Delete(x, nil, func() {
			_, regrant = r.SetCurlSlotGrants(id, []string{x})
		}); err != nil {
			t.Fatal(err)
		}
		if requestStatus(regrant) != http.StatusBadRequest {
			t.Fatalf("grant during pending deletion: %v", regrant)
		}
		if got := r.conv(id).record().CurlSlotGrants; got != nil {
			t.Fatalf("stale grant: %v", got)
		}
	})
	for _, mode := range []string{"settings", "create"} {
		t.Run("writer_validated_first_"+mode, func(t *testing.T) {
			x := curlSlotTestID(1)
			h, r, fake := curlSlotTestRunner(t, x)
			id := ""
			if mode == "settings" {
				id = curlSlotCreate(t, h, r)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			fake.onGrantable = func(string) {
				once.Do(func() {
					close(entered)
					<-release
				})
			}
			writerDone := make(chan error, 1)
			go func() {
				if mode == "settings" {
					_, err := r.SetCurlSlotGrants(id, []string{x})
					writerDone <- err
					return
				}
				st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{CurlSlotGrants: []string{x}})
				id = st.ID
				writerDone <- err
			}()
			<-entered
			pendingSet := make(chan struct{})
			deleteDone := make(chan error, 1)
			go func() { deleteDone <- fake.Delete(x, func() { close(pendingSet) }, nil) }()
			<-pendingSet
			close(release)
			if err := <-writerDone; err != nil {
				t.Fatal(err)
			}
			if err := <-deleteDone; err != nil {
				t.Fatal(err)
			}
			if got := r.conv(id).record().CurlSlotGrants; got != nil {
				t.Fatalf("stale grant survived purge: %v", got)
			}
			if got, _ := persistedCurlSlotGrants(t, r, id); got != nil {
				t.Fatalf("stale grant persisted: %v", got)
			}
		})
	}
	t.Run("stress", func(t *testing.T) {
		const rounds, writers = 12, 4
		ids := make([]string, rounds)
		for i := range ids {
			ids[i] = curlSlotTestID(i + 1)
		}
		h, r, fake := curlSlotTestRunner(t, ids...)
		sessions := []string{curlSlotCreate(t, h, r), curlSlotCreate(t, h, r)}
		for _, slot := range ids {
			var wg sync.WaitGroup
			start := make(chan struct{})
			for w := range writers {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					<-start
					session := sessions[w%len(sessions)]
					for i := range 6 {
						grants := []string{slot}
						if i%2 == 1 {
							grants = nil
						}
						if _, err := r.SetCurlSlotGrants(session, grants); err != nil && requestStatus(err) != http.StatusBadRequest {
							t.Error(err)
							return
						}
					}
				}(w)
			}
			close(start)
			if err := fake.Delete(slot, nil, nil); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			for _, session := range sessions {
				if got := r.conv(session).record().CurlSlotGrants; slices.Contains(got, slot) {
					t.Fatalf("deleted slot %s re-added to %s: %v", slot, session, got)
				}
			}
		}
	})
}
