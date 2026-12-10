package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestComputerUseTokenSnapshotRejoinAndLiveToggle(t *testing.T) {
	t.Parallel()
	for _, initial := range []bool{false, true} {
		t.Run(map[bool]string{false: "live ON stale OFF", true: "live OFF start ON"}[initial], func(t *testing.T) {
			h := cutoverHarness(t)
			computerUseLocalOverride(t, h)
			st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default", ComputerUseAccess: initial})
			_, rec := leadLaunch(t, h, st.ID)
			h.quiesce(st.ID)
			if rec.MCPToken == "" || rec.MCPComputerUseAccess != initial {
				t.Fatalf("launch snapshot: %+v", rec)
			}
			res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"computer_use_access": !initial})
			if res.status != http.StatusOK {
				t.Fatalf("toggle: %d %s", res.status, res.body)
			}
			state := decodeState(t, res)
			if !state.Process || state.ComputerUseAccess == initial || state.ComputerUseAccessEffective != initial {
				t.Fatalf("live state: %+v", state)
			}
			hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
			if !ok || hello.ComputerUseAccess != initial {
				t.Fatalf("trusted immutable hello: %+v ok=%v", hello, ok)
			}
			if got := h.runner.ComputerUseAccessRefusal(st.ID); (got == "") == initial {
				t.Fatalf("live gate (initial=%v): %s", initial, got)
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
			if !ok || hello.ComputerUseAccess != initial || state.ComputerUseAccessEffective != initial || state.ComputerUseAccess == initial {
				t.Fatalf("rejoin snapshot hello=%+v state=%+v ok=%v", hello, state, ok)
			}
			if _, err := h.runner.SetComputerUseAccess(st.ID, false); err != nil {
				t.Fatal(err)
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/stop", map[string]any{})
			if res.status != http.StatusOK {
				t.Fatalf("stop: %d %s", res.status, res.body)
			}
			if got := h.state(st.ID); got.ComputerUseAccess || got.ComputerUseAccessEffective {
				t.Fatalf("stopped snapshot: %+v", got)
			}
		})
	}
}

func TestComputerUseSQLiteNoopClosedCacheAndReopen(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	computerUseLocalOverride(t, h)
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{ComputerUseAccess: true})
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
		if _, err := r.SetComputerUseAccess(st.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	after, _, err := store.Record(context.Background(), st.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		if writes != 0 {
			t.Errorf("unchanged toggle attempted %d record writes", writes)
		}
		c.onPersistRecord = nil
	})
	if before.Deltas != after.Deltas || string(before.JSON) != string(after.JSON) {
		t.Fatal("unchanged toggle changed SQLite recovery data")
	}
	if _, err := r.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	delete(r.closed, st.ID)
	delete(r.closedRows, st.ID)
	r.mu.Unlock()
	cached, ok := r.memoryRecordOf(st.ID)
	if !ok || !cached.ComputerUseAccess {
		t.Fatalf("cold summary lost desired capability: %+v", cached)
	}
	if refusal := r.ComputerUseAccessRefusal(st.ID); !strings.Contains(refusal, "open top-level") {
		t.Fatalf("closed gate: %s", refusal)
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
	restored, err := r2.Get(st.ID)
	if err != nil || !restored.ComputerUseAccess || !restored.ComputerUseAccessEffective {
		t.Fatalf("SQLite reload: %+v %v", restored, err)
	}
	reopened, err := r2.Reopen(st.ID)
	if err != nil || !reopened.ComputerUseAccess {
		t.Fatalf("reopen: %+v %v", reopened, err)
	}
	if refusal := r2.ComputerUseAccessRefusal(st.ID); refusal != "" {
		t.Fatalf("reopened live gate: %s", refusal)
	}
}

func TestComputerUseGlobalConfigIgnoresProjectAndRepo(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	computerUseLocalOverride(t, h)
	h.opts.Config.RepoRoot, h.opts.Config.ProjectRoot = h.root, h.root
	repoPath, ok := wsconfig.RepoPath(h.opts.Config)
	if !ok {
		t.Fatal("missing repo config anchor")
	}
	writeOverrides(t, repoPath, map[string]string{
		"computer_use.gotto_hando_path":       "repo-selected-executable",
		"computer_use.gotto_hando_mirror_url": "https://repo.invalid/",
	})
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set("computer_use.gotto_hando_mirror_url", "https://global.invalid/", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(h.opts)
	path, mirror, cacheRoot, err := r.computerUseConfig()
	wantCache, cacheErr := wsstate.CacheRoot(wsstate.Options{CacheHome: h.opts.Config.CacheHome})
	if err != nil || !filepath.IsAbs(path) || strings.Contains(path, "repo-selected") || mirror != "https://global.invalid/" || cacheErr != nil || cacheRoot != wantCache {
		t.Fatalf("global config: path=%q mirror=%q cache=%q err=%v", path, mirror, cacheRoot, err)
	}
	// A malformed committed config cannot select a binary or even break status.
	writeOverrides(t, repoPath, map[string]string{"computer_use.gotto_hando_path": "other"})
	status := r.ComputerUseStatus(context.Background())
	if status.Available || status.Error == "" {
		t.Fatalf("missing explicit local override: %+v", status)
	}
}

func TestComputerUseT0OldWriterRetainsDesiredAndSnapshot(t *testing.T) {
	t.Parallel()
	original := Record{ReplyID: "lead", Lead: true, ComputerUseAccess: true, MCPComputerUseAccess: true}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeOf(Record{})
	var fields []reflect.StructField
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.IsExported() && f.Name != "ComputerUseAccess" && f.Name != "MCPComputerUseAccess" {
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
		delete(unknown, stringTagName(f))
	}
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
		overlay[key] = value
	}
	out, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Record
	if err := json.Unmarshal(out, &reopened); err != nil {
		t.Fatal(err)
	}
	if !reopened.ComputerUseAccess || !reopened.MCPComputerUseAccess || reopened.Label != "old edit" {
		t.Fatalf("old writer lost additive state: %s", out)
	}
}
