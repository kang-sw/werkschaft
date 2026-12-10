package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExtChatRecordT0DefaultsAndDowngrade(t *testing.T) {
	t.Parallel()
	var old Record
	if err := json.Unmarshal([]byte(`{"id":"lead-old","lead":true}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.ExtChatAccess != nil || old.MCPExtChatAccess != nil {
		t.Fatalf("old grants: %+v", old)
	}
	newRecord := Record{ReplyID: "lead-new", Lead: true, ExtChatAccess: []string{"alpha", "zeta"}, MCPExtChatAccess: []string{"beta"}}
	raw, err := json.Marshal(newRecord)
	if err != nil {
		t.Fatal(err)
	}
	// Freeze the landed reader's known field set by removing only the new
	// tags from Record's shape. Its reflective codec retains unknown members.
	typ := reflect.TypeOf(Record{})
	fields := []reflect.StructField{}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.IsExported() && f.Name != "ExtChatAccess" && f.Name != "MCPExtChatAccess" {
			fields = append(fields, f)
		}
	}
	legacy := reflect.New(reflect.StructOf(fields)).Interface()
	if err := json.Unmarshal(raw, legacy); err != nil {
		t.Fatal(err)
	}
	var unknown map[string]json.RawMessage
	if err := json.Unmarshal(raw, &unknown); err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		for key := range unknown {
			if key == stringTagName(f) {
				delete(unknown, key)
			}
		}
	}
	// An old writer edits a known field and overlays its retained unknowns.
	reflect.ValueOf(legacy).Elem().FieldByName("Label").SetString("old edit")
	known, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var overlay map[string]json.RawMessage
	if err := json.Unmarshal(known, &overlay); err != nil {
		t.Fatal(err)
	}
	for key, value := range unknown {
		if _, ok := overlay[key]; !ok {
			overlay[key] = value
		}
	}
	out, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Record
	if err := json.Unmarshal(out, &reopened); err != nil {
		t.Fatal(err)
	}
	if reopened.Label != "old edit" || !slices.Equal(reopened.ExtChatAccess, newRecord.ExtChatAccess) || !slices.Equal(reopened.MCPExtChatAccess, newRecord.MCPExtChatAccess) {
		t.Fatalf("downgrade lost grants: %s", out)
	}
	var future Record
	if err := json.Unmarshal([]byte(`{"id":"lead-future","ext_chat_access":["alpha"],"future":{"a":1}}`), &future); err != nil {
		t.Fatal(err)
	}
	future.ExtChatAccess = nil
	out, err = json.Marshal(future)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(out, &members); err != nil {
		t.Fatal(err)
	}
	if members["future"] == nil || members["ext_chat_access"] != nil {
		t.Fatalf("omitempty/unknown: %s", out)
	}
}

func stringTagName(f reflect.StructField) string {
	name := f.Tag.Get("json")
	for i, c := range name {
		if c == ',' {
			return name[:i]
		}
	}
	return name
}

func TestExtChatNormalizeAndForget(t *testing.T) {
	t.Parallel()
	in := []string{"zeta", "alpha", "alpha"}
	out, err := normalizeExtChatAccess(in)
	if err != nil || !slices.Equal(out, []string{"alpha", "zeta"}) {
		t.Fatalf("normalize: %v %v", out, err)
	}
	out[0] = "changed"
	if in[0] != "zeta" || in[1] != "alpha" {
		t.Fatal("aliased input")
	}
	for _, ids := range [][]string{nil, {}, {""}, {"../bad"}, {"Bad ID"}} {
		got, err := normalizeExtChatAccess(ids)
		if len(ids) == 0 {
			if err != nil || got != nil {
				t.Fatalf("empty: %v %v", got, err)
			}
		} else if e, ok := err.(*requestError); !ok || e.status != 400 {
			t.Fatalf("invalid: %v", err)
		}
	}
	rec := Record{ExtChatAccess: []string{"alpha"}, MCPExtChatAccess: []string{"beta"}, MCPToken: "secret"}
	rec.forgetMCP()
	if rec.MCPExtChatAccess != nil || !slices.Equal(rec.ExtChatAccess, []string{"alpha"}) {
		t.Fatalf("forget: %+v", rec)
	}
	if st := closedState(Record{ExtChatAccess: []string{"alpha"}}); st.ExtChatAccess != nil || st.ExtChatAccessEffective != nil {
		t.Fatal("non-lead closed state leaked grants")
	}
}

func TestExtChatUnchangedSQLiteAndReload(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{ExtChatAccess: []string{"alpha", "zeta"}})
	if err != nil {
		t.Fatal(err)
	}
	c := r.conv(st.ID)
	writes := 0
	c.do(func() { c.onPersistRecord = func(Record) error { writes++; return nil } })
	before, _, err := store.Record(context.Background(), st.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := r.SetExtChatAccess(st.ID, []string{"zeta", "alpha", "alpha"}); err != nil {
			t.Fatal(err)
		}
	}
	after, _, err := store.Record(context.Background(), st.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		if writes != 0 {
			t.Errorf("unchanged persistRecord calls=%d", writes)
		}
		c.onPersistRecord = nil
	})
	if before.Deltas != after.Deltas || string(before.JSON) != string(after.JSON) {
		t.Fatal("unchanged update wrote SQLite")
	}
	grants := r.ExtChatAccess(st.ID)
	grants[0] = "mutated"
	rec, _ := r.RecordByReplyID(st.ID)
	rec.ExtChatAccess[0] = "mutated"
	snapshot, _ := r.AgentRecord(st.ID)
	snapshot.ExtChatAccess[0] = "mutated"
	if got := r.ExtChatAccess(st.ID); !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Fatalf("aliased policy: %v", got)
	}
	if _, err := r.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	// A restored closed record may not yet have a presentation-cache entry.
	r.mu.Lock()
	delete(r.closedRows, st.ID)
	r.mu.Unlock()
	if _, err := r.SetExtChatAccess(st.ID, []string{"beta"}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get(st.ID); err != nil || got.ID != st.ID || !slices.Equal(got.ExtChatAccess, []string{"beta"}) {
		t.Fatalf("uncached closed state: %+v %v", got, err)
	}
	r.Close()
	snap, err = store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r2 := NewRunner(h.opts)
	r2.SetMeta(store, snap)
	r2.Start(nil)
	t.Cleanup(r2.Close)
	if got := r2.ExtChatAccess(st.ID); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("reload: %v", got)
	}
	st, err = r2.Get(st.ID)
	if err != nil || !slices.Equal(st.ExtChatAccessEffective, []string{"beta"}) {
		t.Fatalf("closed reload: %+v %v", st, err)
	}
	_ = wsdashboard.AgentExtChatHost(r2)
}

func TestExtChatHTTPCreateSettingsAndChildIsolation(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	for _, path := range []string{"/agents/leads", "/agents/leads/permission"} {
		body := map[string]any{"root": h.root, "harness": BackendClaude, "ext_chat_access": []string{"zeta", "alpha", "alpha"}}
		if path == "/agents/leads/permission" {
			body["permission_level"] = "read-only"
		}
		res := h.route(localBrowser, http.MethodPost, path, body)
		if res.status != 201 {
			t.Fatalf("%s: %d %s", path, res.status, res.body)
		}
		st := decodeState(t, res)
		if !slices.Equal(st.ExtChatAccess, []string{"alpha", "zeta"}) || !slices.Equal(st.ExtChatAccessEffective, st.ExtChatAccess) {
			t.Fatalf("create: %+v", st)
		}
		for _, suffix := range []string{"settings", "settings/permission"} {
			settings := map[string]any{"ext_chat_access": []string{"beta"}}
			if suffix == "settings/permission" {
				settings["permission_level"] = "read-only"
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+suffix, settings)
			if res.status != 200 || !slices.Equal(decodeState(t, res).ExtChatAccess, []string{"beta"}) {
				t.Fatalf("%s: %d %s", suffix, res.status, res.body)
			}
			settings["ext_chat_access"] = []string{"../invalid"}
			bad := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+suffix, settings)
			if bad.status != 400 {
				t.Fatalf("invalid %s: %d %s", suffix, bad.status, bad.body)
			}
		}
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"ext_chat_access": []string{}})
		if res.status != 200 || len(decodeState(t, res).ExtChatAccess) != 0 {
			t.Fatalf("clear: %d %s", res.status, res.body)
		}
		body["ext_chat_access"] = []string{""}
		bad := h.route(localBrowser, http.MethodPost, path, body)
		if bad.status != 400 {
			t.Fatalf("invalid create: %d %s", bad.status, bad.body)
		}
	}
	ch, _ := agentLeadHarness(t)
	parent := ch.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ExtChatAccess: []string{"alpha"}})
	spawned, err := ch.runner.AgentSpawn(ch.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	child := agentID(spawned.Address)
	if len(ch.runner.ExtChatAccess(child)) != 0 {
		t.Fatal("child inherited grants")
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		res := ch.route(localBrowser, http.MethodPost, "/agents/"+child+"/"+suffix, map[string]any{"permission_level": "read-only", "ext_chat_access": []string{"alpha"}})
		if res.status != 403 {
			t.Fatalf("child %s: %d %s", suffix, res.status, res.body)
		}
	}
}

func TestExtChatTokenSnapshotRejoinAndLiveRevoke(t *testing.T) {
	t.Parallel()
	h := cutoverHarness(t)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default", ExtChatAccess: []string{"alpha"}})
	_, rec := leadLaunch(t, h, st.ID)
	h.quiesce(st.ID)
	if !slices.Equal(rec.MCPExtChatAccess, []string{"alpha"}) {
		t.Fatalf("start snapshot: %+v", rec)
	}
	hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || !slices.Equal(hello.ExtChatAccess, []string{"alpha"}) {
		t.Fatalf("hello=%+v ok=%v", hello, ok)
	}
	hello.ExtChatAccess[0] = "mutated"
	changed := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"ext_chat_access": []string{"beta"}})
	if changed.status != http.StatusOK {
		t.Fatalf("live HTTP update: %d %s", changed.status, changed.body)
	}
	state := decodeState(t, changed)
	if !state.Process || !slices.Equal(state.ExtChatAccess, []string{"beta"}) || !slices.Equal(state.ExtChatAccessEffective, []string{"alpha"}) {
		t.Fatalf("live state: %+v", state)
	}
	hello, _, ok = h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || !slices.Equal(hello.ExtChatAccess, []string{"alpha"}) {
		t.Fatalf("snapshot changed: %+v", hello)
	}
	h.runner.Close()
	h.holders.restart()
	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	h.runner.Start(func(string, string) {})
	h.runner.BindExecJobs(h.execJobs)
	t.Cleanup(h.runner.Close)
	h.quiesce(st.ID)
	hello, _, ok = h.runner.ResolveMCPToken(rec.MCPToken)
	state = h.state(st.ID)
	if !ok || !slices.Equal(hello.ExtChatAccess, []string{"alpha"}) || !slices.Equal(state.ExtChatAccessEffective, []string{"alpha"}) || !slices.Equal(state.ExtChatAccess, []string{"beta"}) {
		t.Fatalf("rejoin hello=%+v state=%+v ok=%v", hello, state, ok)
	}
	if _, err := h.runner.SetExtChatAccess(st.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := h.runner.ExtChatAccess(st.ID); len(got) != 0 {
		t.Fatalf("live revoke: %v", got)
	}
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/stop", map[string]any{})
	if res.status != 200 {
		t.Fatalf("stop: %d %s", res.status, res.body)
	}
	state = h.state(st.ID)
	if len(state.ExtChatAccessEffective) != 0 {
		t.Fatalf("stopped effective: %v", state.ExtChatAccessEffective)
	}
}

func TestExtChatStartBindingBranchesAndCompanionCreate(t *testing.T) {
	t.Parallel()
	rec := Record{Lead: true, ExtChatAccess: []string{"desired"}, MCPExtChatAccess: []string{"effective"}, MCPToken: "secret", MCPHolder: "holder", HolderID: "holder"}
	for _, tc := range []struct {
		name            string
		attach, durable bool
		rec             Record
		want            []string
	}{
		{"fresh", false, false, rec, []string{"desired"}},
		{"held rejoin", true, false, rec, []string{"effective"}},
		{"durable rejoin", true, true, rec, []string{"desired"}},
		{"unbound", true, false, Record{Lead: true, ExtChatAccess: rec.ExtChatAccess}, nil},
		{"stale holder", true, false, Record{Lead: true, MCPToken: "secret", HolderID: "new", MCPHolder: "old", MCPExtChatAccess: rec.MCPExtChatAccess}, nil},
		{"child", false, false, Record{Lead: true, Parent: &ParentRef{ReplyID: "parent"}, ExtChatAccess: rec.ExtChatAccess}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := leadExtChatAccess(tc.rec, tc.attach, tc.durable)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("%v want %v", got, tc.want)
			}
			if len(got) > 0 {
				got[0] = "changed"
				if rec.ExtChatAccess[0] != "desired" || rec.MCPExtChatAccess[0] != "effective" {
					t.Fatal("binding alias")
				}
			}
		})
	}
	h := newLeadHarness(t).start()
	for _, grants := range [][]string{nil, {"chat-test"}} {
		st := h.lead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, ExtChatAccess: grants})
		if !slices.Equal(st.ExtChatAccess, grants) {
			t.Fatalf("companion grant changed: %v want %v", st.ExtChatAccess, grants)
		}
	}
}

func TestExtChatRevokeDuringClosedHydrationNotOverwritten(t *testing.T) {
	t.Parallel()
	assertRevokedEverywhere := func(t *testing.T, r *Runner, id, wantModel string) {
		t.Helper()
		if got := r.ExtChatAccess(id); len(got) != 0 {
			t.Fatalf("ExtChatAccess(%s) = %v, want empty", id, got)
		}
		var listed *State
		for _, st := range r.List() {
			if st.ID == id {
				copySt := st
				listed = &copySt
				break
			}
		}
		if listed == nil || len(listed.ExtChatAccess) != 0 || len(listed.ExtChatAccessEffective) != 0 {
			t.Fatalf("List(%s) kept revoked grant: %+v", id, listed)
		}
		if listed.Observed == nil || listed.Observed.Model != wantModel || listed.ContextTokens == nil || *listed.ContextTokens != 2400 {
			t.Fatalf("List(%s) lost hydrated snapshot evidence: %+v", id, listed)
		}
		got, err := r.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if len(got.ExtChatAccess) != 0 || len(got.ExtChatAccessEffective) != 0 {
			t.Fatalf("Get(%s) kept revoked grant: %+v", id, got)
		}
		if got.Observed == nil || got.Observed.Model != wantModel || got.ContextTokens == nil || *got.ContextTokens != 2400 {
			t.Fatalf("Get(%s) lost hydrated snapshot evidence: %+v", id, got)
		}
		reopened, err := r.Reopen(id)
		if err != nil {
			t.Fatalf("Reopen(%s): %v", id, err)
		}
		if len(reopened.ExtChatAccess) != 0 || len(reopened.ExtChatAccessEffective) != 0 {
			t.Fatalf("Reopen(%s) resurrected grant: %+v", id, reopened)
		}
		if got := r.ExtChatAccess(id); len(got) != 0 {
			t.Fatalf("post-reopen ExtChatAccess(%s) = %v, want empty", id, got)
		}
		persisted, err := readRecord(wsdashboard.SessionDir(r.opts.Dir, id))
		if err != nil {
			t.Fatalf("readRecord(%s): %v", id, err)
		}
		if len(persisted.ExtChatAccess) != 0 {
			t.Fatalf("persisted record(%s) resurrected grant: %v", id, persisted.ExtChatAccess)
		}
	}

	t.Run("get_evicted", func(t *testing.T) {
		h := newLeadHarness(t)
		var gate atomic.Bool
		var once sync.Once
		var proceedOnce sync.Once
		entered := make(chan struct{})
		proceed := make(chan struct{})
		closeProceed := func() {
			proceedOnce.Do(func() { close(proceed) })
		}

		var targetID string
		opts := h.opts
		opts.closedSnapshotRead = func(id string) {
			if gate.Load() && id == targetID {
				once.Do(func() { close(entered) })
				<-proceed
			}
		}
		r := NewRunner(opts)
		r.Start(nil)
		t.Cleanup(r.Close)

		st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{ExtChatAccess: []string{"alpha"}})
		if err != nil {
			t.Fatal(err)
		}
		targetID = st.ID
		if _, err := r.CloseConversation(targetID); err != nil {
			t.Fatal(err)
		}
		writeRetentionSnapshotEvidence(t, opts.Dir, targetID, "claude-hydrated", 2400, 200000, "hydrated-cmd")

		// Force cold eviction so Get runs closedStateWithCommands outside r.mu.
		r.mu.Lock()
		delete(r.closed, targetID)
		delete(r.closedRows, targetID)
		r.mu.Unlock()

		gate.Store(true)
		var got State
		var getErr error
		getDone := make(chan struct{})
		t.Cleanup(func() {
			closeProceed()
			<-getDone
		})
		go func() {
			defer close(getDone)
			got, getErr = r.Get(targetID)
		}()

		wstestutil.WaitSignal(t, "Get entered snapshot read", entered)
		if _, err := r.SetExtChatAccess(targetID, nil); err != nil {
			t.Fatalf("concurrent SetExtChatAccess: %v", err)
		}
		closeProceed()
		wstestutil.WaitSignal(t, "Get finished", getDone)
		if getErr != nil {
			t.Fatalf("Get: %v", getErr)
		}
		if len(got.ExtChatAccess) != 0 || len(got.ExtChatAccessEffective) != 0 {
			t.Fatalf("in-flight Get returned revoked grant: %+v", got)
		}
		assertRevokedEverywhere(t, r, targetID, "claude-hydrated")
	})

	t.Run("panel_hydrate_closed_rows", func(t *testing.T) {
		h := newLeadHarness(t)
		r1 := NewRunner(h.opts)
		r1.Start(nil)
		st, err := r1.CreateLead(BackendClaude, h.root, LeadOptions{ExtChatAccess: []string{"alpha"}})
		if err != nil {
			r1.Close()
			t.Fatal(err)
		}
		targetID := st.ID
		if _, err := r1.CloseConversation(targetID); err != nil {
			r1.Close()
			t.Fatal(err)
		}
		writeRetentionSnapshotEvidence(t, h.opts.Dir, targetID, "claude-hydrated", 2400, 200000, "hydrated-cmd")
		r1.Close()

		var once sync.Once
		var proceedOnce sync.Once
		entered := make(chan struct{})
		proceed := make(chan struct{})
		closeProceed := func() {
			proceedOnce.Do(func() { close(proceed) })
		}

		opts := h.opts
		opts.closedSnapshotRead = func(id string) {
			if id == targetID {
				once.Do(func() { close(entered) })
				<-proceed
			}
		}
		r2 := NewRunner(opts)
		serving := make(chan struct{})
		r2.StartForPublication(nil, serving)
		t.Cleanup(r2.Close)
		t.Cleanup(closeProceed)
		close(serving)

		r2.scheduleClosedHydration(targetID)
		wstestutil.WaitSignal(t, "panel hydration entered snapshot read", entered)
		if _, err := r2.SetExtChatAccess(targetID, nil); err != nil {
			t.Fatalf("concurrent SetExtChatAccess: %v", err)
		}
		closeProceed()
		wstestutil.Wait(t, "startup row hydrated", func() (bool, string) {
			r2.mu.Lock()
			_, ok := r2.closedRows[targetID]
			r2.mu.Unlock()
			return ok, "waiting for closedRows"
		})
		assertRevokedEverywhere(t, r2, targetID, "claude-hydrated")
	})
}
