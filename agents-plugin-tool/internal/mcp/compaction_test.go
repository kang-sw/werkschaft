package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wslive"
)

type compactAccessRunner struct {
	AgentHost
	caller string
}

func (*compactAccessRunner) Watch(func(wsagent.State)) func() { return func() {} }

func (r *compactAccessRunner) CompactWithHint(caller, _ string, _ *bool, _ string) wsagent.CompactResult {
	r.caller = caller
	return wsagent.CompactResult{Status: "queued"}
}

func TestCompactionToolIsListedAndCallableForBuiltinProfiles(t *testing.T) {
	setupMailboxTestEnv(t)
	for name, raw := range wsagent.BuiltinProfiles() {
		profile, err := wsagent.ParseProfile(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, authority := range []wsagent.PermissionLevel{wsagent.PermissionReadOnly, wsagent.PermissionWorkdirWrite, wsagent.PermissionFull} {
			t.Run(name+"/"+string(authority), func(t *testing.T) {
				root := t.TempDir()
				runner := &compactAccessRunner{}
				env := append(os.Environ(), envAllowedTools+"="+strings.Join(profile.WSTools, ","), wsagent.EnvPermissionLevel+"="+string(authority))
				s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, Agents: runner})
				t.Cleanup(s.Close)
				role := roleDelegate
				if profile.Lead {
					role = roleLead
				} else if len(profile.WSTools) == 0 {
					t.Fatal("worker profile has no ws attachment")
				}
				key, err := s.sessions.mint(root, role, "")
				if err != nil {
					t.Fatal(err)
				}
				if !listedToolNames(t, s)["compact"] {
					t.Fatal("tools/list omitted compact")
				}
				resp := keyedCall(t, s, 1, key, "compact", nil)
				if toolIsError(t, resp) || runner.caller != key {
					t.Fatalf("compact did not reach the runner: %s", resp)
				}
			})
		}
	}
}

func TestCompactionRegistryManifestParity(t *testing.T) {
	t.Parallel()

	legacy, _ := loadDeclaredConfig(claudeManifestPath).lookup("claude.compaction_advisory_percent")
	if legacy.Pattern != wsconfig.ThresholdPattern {
		t.Fatal("threshold grammar drifted from shipped manifests")
	}
	for key, def := range wsconfig.CompactionDefaults {
		e, ok := resolveConfigEntryForKey(key)
		if !ok || e.HarnessBucketed() || !e.HarnessStored() || !e.RepoScoped() {
			t.Fatal(key, e)
		}
		if builtinConfigDefaults()[key] != def {
			t.Fatal(key)
		}
		if key == wsconfig.ItemCompactionIdleNudgeTokens || key == wsconfig.ItemCompactionIdleNudgeSeconds {
			for _, v := range []string{"1", def} {
				if _, err := normalizeTuneScalar(e, v, true); err != nil {
					t.Fatal(err)
				}
			}
			for _, v := range []string{"-1", "abc", ""} {
				if _, err := normalizeTuneScalar(e, v, true); err == nil {
					t.Fatalf("%s accepted %q", key, v)
				}
			}
			_, err := normalizeTuneScalar(e, "0", true)
			if (err == nil) != (key == wsconfig.ItemCompactionIdleNudgeTokens) {
				t.Fatalf("%s zero: %v", key, err)
			}
			if key == wsconfig.ItemCompactionIdleNudgeSeconds {
				if _, err := normalizeTuneScalar(e, strconv.FormatInt(wsconfig.MaxCompactionIdleNudgeSeconds, 10), true); err != nil {
					t.Fatalf("%s max: %v", key, err)
				}
				if _, err := normalizeTuneScalar(e, strconv.FormatInt(wsconfig.MaxCompactionIdleNudgeSeconds+1, 10), true); err == nil {
					t.Fatalf("%s accepted overflow", key)
				}
			}
			continue
		}
		if key == wsconfig.ItemCompactionNativeFallbackPercent {
			if _, err := normalizeTuneScalar(e, "120", true); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if key == wsconfig.ItemCompactionSummaryMode {
			if def != wsconfig.CompactionSummaryPooled {
				t.Fatalf("summary default = %q", def)
			}
			for _, v := range []string{"self", "pooled"} {
				if _, err := normalizeTuneScalar(e, v, true); err != nil {
					t.Fatal(err)
				}
			}
			for _, v := range []string{"native", "ws", "off", "50%", ""} {
				if _, err := normalizeTuneScalar(e, v, true); err == nil {
					t.Fatalf("summary mode accepted %q", v)
				}
			}
			continue
		}
		if key == wsconfig.ItemCompactionLeadMode || key == wsconfig.ItemCompactionWorkerMode {
			if def != wsconfig.CompactionModeWS {
				t.Fatalf("%s default = %q, want %q", key, def, wsconfig.CompactionModeWS)
			}
			for _, v := range []string{wsconfig.CompactionModeNative, wsconfig.CompactionModeWS} {
				if _, err := normalizeTuneScalar(e, v, true); err != nil {
					t.Fatalf("%s rejected %s: %v", key, v, err)
				}
			}
			for _, v := range []string{"auto", "off", "50%", ""} {
				if _, err := normalizeTuneScalar(e, v, true); err == nil {
					t.Fatalf("%s accepted %s", key, v)
				}
			}
			continue
		}
		for _, v := range thresholdAccepted {
			if _, err := e.Normalize(v); err != nil {
				t.Fatalf("%s rejected %s", key, v)
			}
		}
		for _, v := range thresholdRejected {
			if _, err := e.Normalize(v); err == nil {
				t.Fatalf("%s accepted %s", key, v)
			}
		}
	}
}

func TestCompactionConfigGetTuneAndLegacy(t *testing.T) {
	t.Parallel()
	s, _, key := newParallelManifestServer(t)
	s.observeHarness("test", "agy")
	tune := func(k, v, harness, scope string) {
		t.Helper()
		r := keyedCall(t, s, 1, key, "config.tune", map[string]any{"key": k, "value": v, "harness": harness, "scope": scope})
		if toolIsError(t, r) {
			t.Fatal(r)
		}
	}
	// New harness values remain scalar overrides, including agy.
	tune("compaction.lead_advisory", "70%", "agy", "global")
	tune("compaction.lead_advisory", "40%", "*", "project")
	result, err := s.resolveConfigGet(key, "compaction.lead_advisory")
	if err != nil || result.Value != "40%" || result.Scope != "project" {
		t.Fatal(result, err)
	}
	tune("compaction.worker_hard", "90%", "agy", "project")
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	rv, err := resolver.Get(key, "compaction.worker_hard.agy")
	if err != nil || rv.Value != "90%" {
		t.Fatal(rv, err)
	}
	// Unknown tool refusal remains the older-daemon contract (no dispatch).
	r := keyedCall(t, s, 2, key, "compact", map[string]any{})
	if toolIsError(t, r) || !strings.Contains(toolText(t, r), "unsupported") {
		t.Fatal(r)
	}
}

type compactionLiveBackend struct {
	mu     sync.Mutex
	starts int
	sends  []string
	proc   *compactionLiveProcess
}

func (b *compactionLiveBackend) Start(context.Context, wsagent.StartSpec) (wsagent.Process, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.starts++
	p := &lifecycleProcess{
		backend: &lifecycleBackend{},
		id:      fmt.Sprintf("compact-holder-%d", b.starts),
		events:  make(chan wsagent.Event, 32),
	}
	b.proc = &compactionLiveProcess{lifecycleProcess: p, parent: b}
	return b.proc, nil
}

func (b *compactionLiveBackend) counts() (int, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.starts, append([]string(nil), b.sends...)
}

// emit delivers ev to the current process unless the runner already retired
// it: retire-first rotation can close the holder (from an idle kick that sees
// a freshly tuned threshold) while the test is still emitting. Sending under
// b.mu orders the send against Close; the 32-slot buffer keeps it non-blocking.
func (b *compactionLiveBackend) emit(ev wsagent.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.proc.closed {
		return
	}
	b.proc.events <- ev
}

type compactionLiveProcess struct {
	*lifecycleProcess
	parent *compactionLiveBackend
	closed bool // guarded by parent.mu
}

func (p *compactionLiveProcess) Close() error {
	p.parent.mu.Lock()
	defer p.parent.mu.Unlock()
	p.closed = true
	return p.lifecycleProcess.Close()
}

func (p *compactionLiveProcess) Detach() bool { _ = p.Close(); return true }

func (p *compactionLiveProcess) Send(text string) error {
	p.parent.mu.Lock()
	p.parent.sends = append(p.parent.sends, text)
	p.parent.mu.Unlock()
	return nil
}

func startCompactionTestRunner(t *testing.T, s *Server) (*wsagent.Runner, *compactionLiveBackend) {
	t.Helper()
	keys := NewAgentKeyStore()
	backend := &compactionLiveBackend{}
	runner := wsagent.NewRunner(wsagent.Options{
		Dir:      t.TempDir(),
		Config:   s.configOptions(),
		Keys:     keys,
		LeadKeys: keys,
		Holders:  lifecycleHolders{},
		Backends: map[string]wsagent.BackendRegistration{
			wsagent.BackendClaude: {
				Backend:         backend,
				Permission:      wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude].Permission,
				Lifecycle:       wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude].Lifecycle,
				Catalog:         wsagent.ClaudeCatalog(),
				LeadProfile:     wsagent.LeadProfileClaude,
				PermissionModes: wsagent.LeadPermissionModes,
			},
		},
	})
	runner.Start(nil)
	t.Cleanup(runner.Close)
	return runner, backend
}

func TestCompactionConfigTuneLiveReloadsRunningConversation(t *testing.T) {
	s, root, key := manifestServer(t)
	s.observeHarness("test", wsagent.BackendClaude)
	tune := func(id int, args map[string]any) {
		t.Helper()
		r := keyedCall(t, s, id, key, "config.tune", args)
		if toolIsError(t, r) {
			t.Fatalf("config.tune(%v) failed: %s", args, r)
		}
	}

	// Keep 60% below advisory so this test exercises the hard threshold.
	tune(1, map[string]any{"key": "compaction.lead_advisory", "value": "70%", "harness": "*", "scope": "global"})
	tune(2, map[string]any{"key": "compaction.lead_hard", "value": "80%", "harness": "*", "scope": "global"})
	runner, backend := startCompactionTestRunner(t, s)
	st, err := runner.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(st.ID, "first"); err != nil {
		t.Fatal(err)
	}
	lifecycleEventually(t, "first turn sent", func() bool { _, sends := backend.counts(); return len(sends) == 1 })

	// Turn 1 ends at 60% usage: below X=80%, so no compaction triggers.
	tokens := int64(60000)
	backend.emit(wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}}})
	backend.emit(wsagent.Event{TurnEnd: true})
	lifecycleEventually(t, "idle after turn 1", func() bool {
		got, err := runner.Get(st.ID)
		return err == nil && got.Status == wsagent.StatusIdle
	})
	if starts, sends := backend.counts(); starts != 1 || len(sends) != 1 {
		t.Fatalf("unexpected start/compact at 60%% < 80%%: starts=%d sends=%q", starts, sends)
	}

	// Tune global hard threshold to Y = 55% via config.tune without restarting.
	tune(3, map[string]any{"key": "compaction.lead_hard", "value": "55%", "harness": "*", "scope": "global"})
	if starts, _ := backend.counts(); starts != 1 {
		t.Fatalf("conversation restarted on live reload: starts=%d, want 1", starts)
	}

	// Next threshold check uses Y=55%: the idle ws-mode lead rotates directly
	// (no self-summary prompt on the running process).
	backend.emit(wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}}})
	lifecycleEventually(t, "rotation at tuned threshold Y=55%", func() bool {
		starts, _ := backend.counts()
		return starts == 2
	})
	if _, sends := backend.counts(); strings.Contains(strings.Join(sends, "\n"), "Call ws/compact") {
		t.Fatalf("tuned threshold sent a self-summary prompt: %q", sends)
	}
}

func TestCompactionConfigTuneProjectShadowsGlobalLiveReload(t *testing.T) {
	s, root, key := manifestServer(t)
	s.observeHarness("test", wsagent.BackendClaude)
	tune := func(id int, args map[string]any) {
		t.Helper()
		r := keyedCall(t, s, id, key, "config.tune", args)
		if toolIsError(t, r) {
			t.Fatalf("config.tune(%v) failed: %s", args, r)
		}
	}

	// Opt out to native lead compaction and keep 60% below advisory so this test exercises the hard /compact threshold.
	tune(0, map[string]any{"key": "compaction.lead_mode", "value": wsconfig.CompactionModeNative, "harness": "*", "scope": "global"})
	tune(1, map[string]any{"key": "compaction.lead_advisory", "value": "70%", "harness": "*", "scope": "global"})
	tune(2, map[string]any{"key": "compaction.lead_hard", "value": "90%", "harness": "*", "scope": "project"})
	runner, backend := startCompactionTestRunner(t, s)
	st, err := runner.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(st.ID, "first"); err != nil {
		t.Fatal(err)
	}
	lifecycleEventually(t, "first turn sent", func() bool { _, sends := backend.counts(); return len(sends) == 1 })

	tokens60 := int64(60000)
	backend.emit(wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens60, Window: 100000}}})
	backend.emit(wsagent.Event{TurnEnd: true})
	lifecycleEventually(t, "idle after turn 1", func() bool {
		got, err := runner.Get(st.ID)
		return err == nil && got.Status == wsagent.StatusIdle
	})

	// Global tune to 55% must still be shadowed by project scope 90%.
	tune(3, map[string]any{"key": "compaction.lead_hard", "value": "55%", "harness": "*", "scope": "global"})
	if _, err := runner.Send(st.ID, "second"); err != nil {
		t.Fatal(err)
	}
	// kick runs compactIdle before draining inbox: receiving "second" instead of
	// "/compact" proves 60% did not trigger under the shadowed global 55%.
	lifecycleEventually(t, "second turn sent without compact", func() bool {
		_, sends := backend.counts()
		return len(sends) == 2
	})
	if starts, sends := backend.counts(); starts != 1 || !strings.Contains(sends[1], "second") {
		t.Fatalf("global tune bypassed project shadow: starts=%d sends=%q", starts, sends)
	}
	backend.emit(wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens60, Window: 100000}}})
	backend.emit(wsagent.Event{TurnEnd: true})
	lifecycleEventually(t, "idle after turn 2", func() bool {
		got, err := runner.Get(st.ID)
		return err == nil && got.Status == wsagent.StatusIdle
	})

	// Resetting the project override via config.tune exposes the global 55% live.
	tune(4, map[string]any{"key": "compaction.lead_hard", "reset": true, "harness": "*", "scope": "project"})
	backend.emit(wsagent.Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens60, Window: 100000}}})
	lifecycleEventually(t, "compact sent after project reset exposes global 55%", func() bool {
		_, sends := backend.counts()
		return len(sends) == 3 && sends[2] == "/compact"
	})
	if starts, _ := backend.counts(); starts != 1 {
		t.Fatalf("conversation restarted: starts=%d, want 1", starts)
	}
}

type compactAgendaTestRunner struct {
	AgentHost
	result      wsagent.CompactResult
	calls       int
	calledNoArg bool
	lastCaller  string
	lastTarget  string
	lastResume  *bool
	lastHint    string
}

func (*compactAgendaTestRunner) Watch(func(wsagent.State)) func() { return func() {} }
func (r *compactAgendaTestRunner) CompactWithHint(caller, target string, resume *bool, hint string) wsagent.CompactResult {
	r.calls++
	r.lastHint = hint
	r.calledNoArg = true
	r.lastCaller = caller
	r.lastTarget = target
	if resume != nil {
		b := *resume
		r.lastResume = &b
	} else {
		r.lastResume = nil
	}
	return r.result
}

func TestCompactAgendaUpdatesBatchAndRestoreBundle(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ws-managed compaction waits for the idle boundary"}}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	t.Cleanup(s.Close)

	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	// Seed initial agenda blobs.
	for k, raw := range map[string]string{
		"keep":       `{"a":1}`,
		"merge_me":   `{"keep":1,"drop":2,"nested":{"x":10,"y":20},"big":9007199254740993}`,
		"replace_me": `{"old":true}`,
		"delete_me":  `{"gone":true}`,
	} {
		if err := s.sessions.setAgenda(key, k, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}

	summaryArg := map[string]any{
		"user_preferences": "concise", "working_practices": "", "unrecorded_decisions": "",
		"current_work": "agenda_updates", "next_step": "verify", "mood_rapport": "", "residual_details": "",
	}
	resp := keyedCall(t, s, 1, key, "compact", map[string]any{
		"target":       key,
		"lead_summary": summaryArg,
		"agenda_updates": map[string]any{
			"merge_me": map[string]any{
				"merge": true,
				"value": map[string]any{
					"drop":   nil,
					"added":  "ok",
					"nested": map[string]any{"y": nil, "z": 30},
				},
			},
			"replace_me":     map[string]any{"value": map[string]any{"new": 42}},
			"created":        map[string]any{"value": []any{1, 2, 3}},
			"delete_me":      nil,
			"missing_delete": nil,
		},
	})
	if toolIsError(t, resp) {
		t.Fatalf("compact with agenda_updates failed: %s", resp)
	}
	if runner.calls != 1 || !runner.calledNoArg {
		t.Fatalf("runner must be invoked via plain Compact: calls=%d calledNoArg=%v", runner.calls, runner.calledNoArg)
	}

	rec, ok := s.sessions.readState(key, partAgenda)
	if !ok {
		t.Fatal("failed to read session agenda")
	}
	if _, exists := rec.Agenda["delete_me"]; exists {
		t.Fatalf("delete_me was not cleared: %s", rec.Agenda["delete_me"])
	}
	if _, exists := rec.Agenda["missing_delete"]; exists {
		t.Fatalf("missing_delete should remain absent: %s", rec.Agenda["missing_delete"])
	}
	if string(rec.Agenda["keep"]) != `{"a":1}` {
		t.Fatalf("keep mutated: %s", rec.Agenda["keep"])
	}
	if string(rec.Agenda["replace_me"]) != `{"new":42}` {
		t.Fatalf("replace_me = %s, want {\"new\":42}", rec.Agenda["replace_me"])
	}
	if string(rec.Agenda["created"]) != `[1,2,3]` {
		t.Fatalf("created = %s, want [1,2,3]", rec.Agenda["created"])
	}
	mergedStr := string(rec.Agenda["merge_me"])
	for _, want := range []string{`"keep":1`, `"added":"ok"`, `"x":10`, `"z":30`, `"big":9007199254740993`} {
		if !strings.Contains(mergedStr, want) {
			t.Fatalf("merge_me = %s, missing %s", mergedStr, want)
		}
	}
	for _, forbidden := range []string{`"drop"`, `"y"`} {
		if strings.Contains(mergedStr, forbidden) {
			t.Fatalf("merge_me = %s, unexpectedly kept %s", mergedStr, forbidden)
		}
	}

	// RenderHostedRestoreBundle reads the updated agenda.
	t.Cleanup(func() { drainMCPBackground(t) })
	bundle, err := RenderHostedRestoreBundle(os.Environ(), root, HostedRender{Harness: wsagent.BackendClaude}, key, "compaction", nil)
	if err != nil {
		t.Fatalf("RenderHostedRestoreBundle: %v", err)
	}
	for _, want := range []string{"### agenda: merge_me", `"added":"ok"`, "### agenda: replace_me", "### agenda: created"} {
		if !strings.Contains(bundle, want) {
			t.Fatalf("restore bundle missing %q:\n%s", want, bundle)
		}
	}
	if strings.Contains(bundle, "delete_me") {
		t.Fatalf("restore bundle still contains cleared key delete_me:\n%s", bundle)
	}

	// compactTool() advertises session_key plus optional hint and fits cap.
	full := compactTool()
	rawFull, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawFull) > toolSchemaByteCap {
		t.Fatalf("compactTool() = %d bytes, exceeds cap %d", len(rawFull), toolSchemaByteCap)
	}
	t.Logf("compactTool() serialized size = %d bytes (cap %d)", len(rawFull), toolSchemaByteCap)
	assertCompactSchema(t, full, "compactTool()")
}

func TestCompactAgendaUpdatesValidationAtomic(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ok"}}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	t.Cleanup(s.Close)

	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.sessions.setAgenda(key, "stable", json.RawMessage(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args map[string]any
	}{
		{name: "non-object string", args: map[string]any{"agenda_updates": "bad"}},
		{name: "non-object array", args: map[string]any{"agenda_updates": []any{"a"}}},
		{name: "non-self target", args: map[string]any{"target": "other-session-key", "agenda_updates": map[string]any{"a": map[string]any{"value": 1}}}},
		{name: "non-self target empty updates", args: map[string]any{"target": "id:child1", "agenda_updates": map[string]any{}}},
		{name: "empty key", args: map[string]any{"agenda_updates": map[string]any{"": map[string]any{"value": 1}}}},
		{name: "whitespace key", args: map[string]any{"agenda_updates": map[string]any{"   ": map[string]any{"value": 1}}}},
		{name: "post-trim duplicate key", args: map[string]any{"agenda_updates": map[string]any{"dup": map[string]any{"value": 1}, " dup ": map[string]any{"value": 2}}}},
		{name: "missing value", args: map[string]any{"agenda_updates": map[string]any{"k": map[string]any{"merge": true}}}},
		{name: "unknown field", args: map[string]any{"agenda_updates": map[string]any{"k": map[string]any{"value": 1, "extra": true}}}},
		{name: "non-bool merge", args: map[string]any{"agenda_updates": map[string]any{"k": map[string]any{"value": map[string]any{"a": 1}, "merge": "yes"}}}},
		{name: "merge true non-object value", args: map[string]any{"agenda_updates": map[string]any{"k": map[string]any{"value": []any{1}, "merge": true}}}},
		{name: "merge true null value", args: map[string]any{"agenda_updates": map[string]any{"k": map[string]any{"value": nil, "merge": true}}}},
		{name: "mixed valid and invalid batch", args: map[string]any{"agenda_updates": map[string]any{"stable": map[string]any{"value": map[string]any{"v": 999}}, "bad": map[string]any{"merge": true}}}},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner.calls = 0
			resp := keyedCall(t, s, i+1, key, "compact", tc.args)
			if !toolIsError(t, resp) {
				t.Fatalf("expected error for %s, got: %s", tc.name, resp)
			}
			if runner.calls != 0 {
				t.Fatalf("runner called %d times on validation error", runner.calls)
			}
			rec, ok := s.sessions.readState(key, partAgenda)
			if !ok || len(rec.Agenda) != 1 || string(rec.Agenda["stable"]) != `{"v":1}` {
				t.Fatalf("agenda mutated on validation error: %+v", rec.Agenda)
			}
		})
	}

	// Null and empty object agenda_updates succeed and leave agenda untouched.
	for i, args := range []map[string]any{
		{"agenda_updates": nil},
		{"agenda_updates": map[string]any{}},
	} {
		runner.calls = 0
		resp := keyedCall(t, s, 100+i, key, "compact", args)
		if toolIsError(t, resp) || runner.calls != 1 {
			t.Fatalf("expected success for %v, got resp=%s calls=%d", args, resp, runner.calls)
		}
		rec, ok := s.sessions.readState(key, partAgenda)
		if !ok || len(rec.Agenda) != 1 || string(rec.Agenda["stable"]) != `{"v":1}` {
			t.Fatalf("agenda unexpectedly changed: %+v", rec.Agenda)
		}
	}
}

func TestCompactAgendaUpdatesPlainValuesReplace(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ok"}}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	t.Cleanup(s.Close)

	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	resp := keyedCall(t, s, 1, key, "compact", map[string]any{
		"agenda_updates": map[string]any{
			"object": map[string]any{"nested": map[string]any{"ok": true}},
			"scalar": "plain value",
			"array":  []any{1, "two"},
		},
	})
	if toolIsError(t, resp) {
		t.Fatalf("plain agenda values rejected: %s", resp)
	}
	rec, ok := s.sessions.readState(key, partAgenda)
	if !ok {
		t.Fatal("failed to read session agenda")
	}
	for key, want := range map[string]string{
		"object": `{"nested":{"ok":true}}`,
		"scalar": `"plain value"`,
		"array":  `[1,"two"]`,
	} {
		if got := string(rec.Agenda[key]); got != want {
			t.Errorf("agenda[%q] = %s, want %s", key, got, want)
		}
	}
}

func TestCompactAgendaUpdatesNoMutationOnRunnerFailureOrUnsupported(t *testing.T) {
	setupMailboxTestEnv(t)
	for _, tc := range []struct {
		name   string
		runner AgentHost
		want   string
	}{
		{name: "runner unsupported", runner: &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "unsupported", Reason: "no native compact"}}, want: "unsupported"},
		{name: "runner error", runner: &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "error", Reason: "boom"}}, want: "error"},
		{name: "non-hosted server", runner: nil, want: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: tc.runner})
			t.Cleanup(s.Close)
			key, err := s.sessions.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.sessions.setAgenda(key, "stable", json.RawMessage(`{"v":1}`)); err != nil {
				t.Fatal(err)
			}
			resp := keyedCall(t, s, 1, key, "compact", map[string]any{
				"agenda_updates": map[string]any{
					"stable": map[string]any{"value": map[string]any{"v": 2}},
					"added":  map[string]any{"value": "nope"},
				},
			})
			if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), tc.want) {
				t.Fatalf("got %s, want %q status", resp, tc.want)
			}
			rec, ok := s.sessions.readState(key, partAgenda)
			if !ok || len(rec.Agenda) != 1 || string(rec.Agenda["stable"]) != `{"v":1}` {
				t.Fatalf("agenda mutated when compact returned %s: %+v", tc.want, rec.Agenda)
			}
		})
	}
}

func TestWhiteboardAgendaProviderDirtiedByCompact(t *testing.T) {
	t.Parallel()

	if !whiteboardDirtyingTool("compact") {
		t.Fatal("whiteboardDirtyingTool(\"compact\") = false, want true")
	}
	for _, p := range whiteboardProviders {
		if p.id == "agenda" {
			if !slices.Contains(p.dirtiedBy, "compact") {
				t.Fatalf("agenda provider dirtiedBy = %v, missing \"compact\"", p.dirtiedBy)
			}
			return
		}
	}
	t.Fatal("agenda provider not found in whiteboardProviders")
}

func TestCompactionSummaryConfigGetTuneAndInvalid(t *testing.T) {
	t.Parallel()
	s, _, key := newParallelManifestServer(t)
	s.observeHarness("test", "codex")
	for _, tc := range []struct {
		value, harness, scope, want string
		invalid                     bool
	}{
		{"pooled", "codex", "global", "pooled", false},
		{"self", "*", "project", "self", false},
		{"pooled", "codex", "project", "pooled", false},
		{"native", "codex", "project", "pooled", true},
		{"unknown", "codex", "project", "pooled", true},
	} {
		resp := keyedCall(t, s, 1, key, "config.tune", map[string]any{"key": wsconfig.ItemCompactionSummaryMode, "value": tc.value, "harness": tc.harness, "scope": tc.scope})
		if toolIsError(t, resp) != tc.invalid {
			t.Fatalf("tune %q = %s", tc.value, resp)
		}
		got, err := s.resolveConfigGet(key, wsconfig.ItemCompactionSummaryMode)
		if err != nil || got.Value != tc.want {
			t.Fatalf("get = %+v %v", got, err)
		}
	}
}

// Observe the generation through the public lead-mode cache: an unrelated
// direct file edit stays hidden until a successful routing/binding tune.
func TestCompactionSummaryRoutingTuneInvalidatesCachedConfig(t *testing.T) {
	s, root, key := manifestServer(t)
	s.observeHarness("test", wsagent.BackendClaude)
	runner, _ := startCompactionTestRunner(t, s)
	st, err := runner.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(st.ID, "warm"); err != nil {
		t.Fatal(err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	for _, name := range []string{wsconfig.ItemCompactionSummaryMode, "agents.tier", wsconfig.ItemAgentTierRouting, wsconfig.ItemAgentTierAliases} {
		for _, reset := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reset=%v", name, reset), func(t *testing.T) {
				if err := resolver.Set(wsconfig.ItemCompactionLeadMode, "ws", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				wsagent.NotifyCompactionConfigChanged()
				if got := runner.LeadCompactionMode(st.ID); got != "ws" {
					t.Fatal(got)
				}
				if err := resolver.Set(wsconfig.ItemCompactionLeadMode, "native", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				if got := runner.LeadCompactionMode(st.ID); got != "ws" {
					t.Fatalf("direct edit invalidated cached mode: %q", got)
				}
				bad := map[string]any{"key": name, "scope": "global", "value": "invalid"}
				if name == "agents.tier" {
					bad["value"] = map[string]any{"tier": "invalid"}
				}
				if name == wsconfig.ItemAgentTierRouting {
					bad["value"] = map[string]any{"unknown": true}
				}
				resp := keyedCall(t, s, 1, key, "config.tune", bad)
				if !toolIsError(t, resp) {
					t.Fatalf("invalid write succeeded: %s", resp)
				}
				if got := runner.LeadCompactionMode(st.ID); got != "ws" {
					t.Fatalf("rejected mutation invalidated cache: %q", got)
				}
				args := map[string]any{"key": name, "scope": "global"}
				if reset {
					args["reset"] = true
				}
				switch name {
				case wsconfig.ItemCompactionSummaryMode:
					args["harness"] = "*"
					if !reset {
						args["value"] = "pooled"
					}
				case "agents.tier":
					args["harness"] = "claude"
					value := map[string]any{"tier": "small"}
					if !reset {
						value["model"] = "haiku"
						value["effort"] = "low"
					}
					args["value"] = value
				case wsconfig.ItemAgentTierRouting:
					if !reset {
						args["value"] = map[string]any{"nodes": map[string]any{"compaction-summary": map[string]any{"*": "claude.small"}}}
					}
				case wsconfig.ItemAgentTierAliases:
					if !reset {
						args["value"] = "summary=claude.small"
					}
				}
				resp = keyedCall(t, s, 1, key, "config.tune", args)
				if toolIsError(t, resp) {
					t.Fatalf("valid tune failed: %s", resp)
				}
				if got := runner.LeadCompactionMode(st.ID); got != "native" {
					t.Fatalf("successful mutation did not invalidate cache: %q", got)
				}
			})
		}
	}
}

func TestNativeFallbackConfigAndDashboard(t *testing.T) {
	t.Parallel()
	s, _, session := newParallelManifestServer(t)
	s.observeHarness("test", "codex")
	key := wsconfig.ItemCompactionNativeFallbackPercent
	listed := keyedCall(t, s, 1, session, "config.list", nil)
	if toolIsError(t, listed) || !strings.Contains(toolText(t, listed), key) {
		t.Fatal(listed)
	}
	for _, tc := range []struct {
		value, harness, want string
		invalid, reset       bool
	}{
		{"135", "*", "135", false, false},
		{"150", "codex", "150", false, false},
		{"99", "codex", "150", true, false},
		{"abc", "codex", "150", true, false},
		{"", "codex", "135", false, true},
		{"", "*", "120", false, true},
	} {
		args := map[string]any{"key": key, "harness": tc.harness, "scope": "project"}
		if tc.reset {
			args["reset"] = true
		} else {
			args["value"] = tc.value
		}
		resp := keyedCall(t, s, 1, session, "config.tune", args)
		if toolIsError(t, resp) != tc.invalid {
			t.Fatalf("tune %+v: %s", tc, resp)
		}
		got, err := s.resolveConfigGet(session, key)
		if err != nil || fmt.Sprint(got.Value) != tc.want {
			t.Fatalf("get %+v %v", got, err)
		}
		resp = keyedCall(t, s, 1, session, "config.get", map[string]any{"key": key})
		if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), tc.want) {
			t.Fatal(resp)
		}
	}
	if !isCompactionKey(key) || !isCompactionTuneKey(key) {
		t.Fatal("missing tune notification classification")
	}
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	entries := catalog.KeyEntries(key, wsconfig.ScopeProject, wsconfigservice.Layers{})
	if len(entries) == 0 {
		t.Fatal("missing dashboard key")
	}
	for _, e := range entries {
		if e.Type != "integer" || e.Minimum == nil || *e.Minimum != 100 || e.Default != int64(120) || e.Selectors["harness"] == "" {
			t.Fatalf("%+v", e)
		}
	}
	for _, value := range []string{"135", "99", "abc"} {
		_, err := catalog.Validate(wsconfig.ScopeProject, wsconfigservice.Operation{Key: key, Action: "set", Value: value, Selectors: map[string]string{"harness": "codex"}})
		if (err == nil) != (value == "135") {
			t.Fatalf("%s: %v", value, err)
		}
	}
}

func TestIdleNudgeTokensConfigAndDashboard(t *testing.T) {
	t.Parallel()
	s, _, session := newParallelManifestServer(t)
	s.observeHarness("test", "codex")
	key := wsconfig.ItemCompactionIdleNudgeTokens
	listed := keyedCall(t, s, 1, session, "config.list", nil)
	if toolIsError(t, listed) || !strings.Contains(toolText(t, listed), key) {
		t.Fatal(listed)
	}
	for _, tc := range []struct {
		value, harness, want string
		invalid, reset       bool
	}{
		{"135", "*", "135", false, false},
		{"150", "codex", "150", false, false},
		{"-1", "codex", "150", true, false},
		{"abc", "codex", "150", true, false},
		{"0", "codex", "0", false, false},
		{"", "codex", "135", false, true},
		{"", "*", "100000", false, true},
	} {
		args := map[string]any{"key": key, "harness": tc.harness, "scope": "project"}
		if tc.reset {
			args["reset"] = true
		} else {
			args["value"] = tc.value
		}
		resp := keyedCall(t, s, 1, session, "config.tune", args)
		if toolIsError(t, resp) != tc.invalid {
			t.Fatalf("tune %+v: %s", tc, resp)
		}
		got, err := s.resolveConfigGet(session, key)
		if err != nil || fmt.Sprint(got.Value) != tc.want {
			t.Fatalf("get %+v %v", got, err)
		}
		resp = keyedCall(t, s, 1, session, "config.get", map[string]any{"key": key})
		if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), tc.want) {
			t.Fatal(resp)
		}
	}
	if !isCompactionKey(key) || !isCompactionTuneKey(key) {
		t.Fatal("missing tune notification classification")
	}
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	entries := catalog.KeyEntries(key, wsconfig.ScopeProject, wsconfigservice.Layers{})
	if len(entries) == 0 {
		t.Fatal("missing dashboard key")
	}
	for _, e := range entries {
		if e.Type != "integer" || e.Minimum == nil || *e.Minimum != 0 || e.Default != int64(100000) || e.Selectors["harness"] == "" {
			t.Fatalf("%+v", e)
		}
	}
	for _, value := range []string{"135", "-1", "abc"} {
		_, err := catalog.Validate(wsconfig.ScopeProject, wsconfigservice.Operation{Key: key, Action: "set", Value: value, Selectors: map[string]string{"harness": "codex"}})
		if (err == nil) != (value == "135") {
			t.Fatalf("%s: %v", value, err)
		}
	}
}

func TestIdleNudgeSecondsConfigAndDashboard(t *testing.T) {
	t.Parallel()
	s, _, session := newParallelManifestServer(t)
	s.observeHarness("test", "codex")
	key := wsconfig.ItemCompactionIdleNudgeSeconds
	listed := keyedCall(t, s, 1, session, "config.list", nil)
	if toolIsError(t, listed) || !strings.Contains(toolText(t, listed), key) {
		t.Fatal(listed)
	}
	maxSec := strconv.FormatInt(wsconfig.MaxCompactionIdleNudgeSeconds, 10)
	overflowSec := strconv.FormatInt(wsconfig.MaxCompactionIdleNudgeSeconds+1, 10)
	for _, tc := range []struct {
		value, harness, want string
		invalid, reset       bool
	}{
		{"135", "*", "135", false, false},
		{"150", "codex", "150", false, false},
		{maxSec, "codex", maxSec, false, false},
		{overflowSec, "codex", maxSec, true, false},
		{"-1", "codex", maxSec, true, false},
		{"abc", "codex", maxSec, true, false},
		{"0", "codex", maxSec, true, false},
		{"", "codex", "135", false, true},
		{"", "*", "1500", false, true},
	} {
		args := map[string]any{"key": key, "harness": tc.harness, "scope": "project"}
		if tc.reset {
			args["reset"] = true
		} else {
			args["value"] = tc.value
		}
		resp := keyedCall(t, s, 1, session, "config.tune", args)
		if toolIsError(t, resp) != tc.invalid {
			t.Fatalf("tune %+v: %s", tc, resp)
		}
		got, err := s.resolveConfigGet(session, key)
		if err != nil || fmt.Sprint(got.Value) != tc.want {
			t.Fatalf("get %+v %v", got, err)
		}
		resp = keyedCall(t, s, 1, session, "config.get", map[string]any{"key": key})
		if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), tc.want) {
			t.Fatal(resp)
		}
	}
	if !isCompactionKey(key) || !isCompactionTuneKey(key) {
		t.Fatal("missing tune notification classification")
	}
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	entries := catalog.KeyEntries(key, wsconfig.ScopeProject, wsconfigservice.Layers{})
	if len(entries) == 0 {
		t.Fatal("missing dashboard key")
	}
	for _, e := range entries {
		if e.Type != "integer" || e.Minimum == nil || *e.Minimum != 1 || e.Maximum == nil || *e.Maximum != wsconfig.MaxCompactionIdleNudgeSeconds || e.Default != int64(1500) || e.Selectors["harness"] == "" {
			t.Fatalf("%+v", e)
		}
	}
	for _, tc := range []struct {
		value string
		ok    bool
	}{{"135", true}, {maxSec, true}, {overflowSec, false}, {"0", false}, {"-1", false}, {"abc", false}} {
		_, err := catalog.Validate(wsconfig.ScopeProject, wsconfigservice.Operation{Key: key, Action: "set", Value: tc.value, Selectors: map[string]string{"harness": "codex"}})
		if (err == nil) != tc.ok {
			t.Fatalf("%s: %v", tc.value, err)
		}
	}
}

func TestCompactToolsListZeroArgAcrossRolesAndSessionKinds(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	assertZeroArgTools := func(t *testing.T, tools []map[string]any, label string) {
		t.Helper()
		var found bool
		for _, tool := range tools {
			if tool["name"] != "compact" {
				continue
			}
			found = true
			assertCompactSchema(t, tool, label)
		}
		if !found {
			t.Fatalf("%s compact missing from tool list", label)
		}
	}

	for _, tc := range []struct {
		name          string
		role          toolRole
		companionRole string
		backend       string
		hosted        bool
		forwarding    bool
	}{
		{name: "cli", role: roleLead},
		{name: "lead-claude", role: roleLead, backend: wsagent.BackendClaude, hosted: true},
		{name: "delegate-codex", role: roleDelegate, backend: wsagent.BackendCodex, hosted: true},
		{name: "leaf-agy", role: roleLeaf, backend: wsagent.BackendAgy, hosted: true},
		{name: "companion-work", role: roleLead, companionRole: CompanionRoleWork, hosted: true},
		{name: "companion-mini-assistant", role: roleLead, companionRole: CompanionRoleMiniAssistant, hosted: true},
		{name: "companion-rig-studio", role: roleLead, companionRole: CompanionRoleRigStudio, hosted: true},
		{name: "forwarding-worker", role: roleDelegate, forwarding: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opts ServerOptions
			opts.Root = root
			opts.Version = "test"
			if tc.hosted {
				opts.Agents = &compactSchemaRunner{state: wsagent.State{ID: "sess", Lead: tc.role == roleLead, Backend: tc.backend}}
			}
			if tc.forwarding {
				t.Setenv(wsagent.EnvPiToken, "tok")
				t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
			}
			s := NewServerWithOptions(opts)
			t.Cleanup(s.Close)
			if tc.hosted {
				s.conversation = "sess"
				if tc.backend != "" {
					s.observeHarness("test", tc.backend)
				}
			}
			var key string
			if tc.companionRole != "" {
				key = mintCompanionTestKey(t, s, root, tc.companionRole)
			} else {
				var err error
				key, err = s.sessions.mint(root, tc.role, "")
				if err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv(wsagent.EnvAgentSessionKey, key)
			assertZeroArgTools(t, s.filteredTools(), "filteredTools")
			if entry, ok := s.lookupSession(key); ok {
				assertZeroArgTools(t, s.callDiscoveryTools(key, entry, true), "callDiscoveryTools")
			}
		})
	}
}

// TestCompactHintReachesRunnerAndForwardedBody covers D5 (f2)/(f4)/(f5)/(f6)
// on the MCP side: the optional hint reaches the in-process runner whole (no
// cap), Code Mode ws.compact({hint}) carries it, the forwarded worker body
// carries it only when non-empty, and it never mutates agenda.
func TestCompactHintReachesRunnerAndForwardedBody(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	agendaOf := func(t *testing.T, s *Server, key string) string {
		t.Helper()
		rec, _ := s.sessions.readState(key, partAgenda)
		raw, err := json.Marshal(rec.Agenda)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	t.Run("in-process runner gets whole hint and agenda stays unchanged", func(t *testing.T) {
		runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ok"}}
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
		t.Cleanup(s.Close)
		key, err := s.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		before := agendaOf(t, s, key)

		hint := "keep </hint> exactly\n" + strings.Repeat("0123456789abcdef", 70*1024/16) + "\nTAIL"
		if len(hint) <= 64*1024 {
			t.Fatalf("fixture hint is %d bytes, want > 64 KiB", len(hint))
		}
		resp := keyedCall(t, s, 1, key, "compact", map[string]any{"hint": hint})
		if toolIsError(t, resp) || runner.calls != 1 || runner.lastHint != hint {
			t.Fatalf("direct hint forwarding failed: resp=%s calls=%d hintLen=%d want %d", resp, runner.calls, len(runner.lastHint), len(hint))
		}
		if after := agendaOf(t, s, key); after != before {
			t.Fatalf("hint mutated agenda: before=%s after=%s", before, after)
		}

		// Zero-arg call stays valid and carries no hint.
		resp = keyedCall(t, s, 2, key, "compact", map[string]any{})
		if toolIsError(t, resp) || runner.calls != 2 || runner.lastHint != "" {
			t.Fatalf("zero-arg compact: resp=%s calls=%d hint=%q", resp, runner.calls, runner.lastHint)
		}
	})

	t.Run("code mode ws.compact hint reaches runner", func(t *testing.T) {
		runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ok"}}
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
		t.Cleanup(s.Close)
		key, err := s.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		before := agendaOf(t, s, key)
		hint := "code-mode hint </hint> body"
		doResp := keyedCall(t, s, 3, key, "do", map[string]any{"code": "return ws.compact({ hint: " + fmt.Sprintf("%q", hint) + " });"})
		if toolIsError(t, doResp) || runner.calls != 1 || runner.lastHint != hint {
			t.Fatalf("ws/do compact hint failed: resp=%s calls=%d hint=%q", doResp, runner.calls, runner.lastHint)
		}
		if after := agendaOf(t, s, key); after != before {
			t.Fatalf("ws/do hint mutated agenda: before=%s after=%s", before, after)
		}
		runner.calls = 0
		// The zero-arg call still returns the advertised result object (hidden
		// format alias keeps JSON auto-injection), not the text rendering.
		doResp = keyedCall(t, s, 4, key, "do", map[string]any{"code": "const r = ws.compact(); return (typeof r === 'object' && r !== null && typeof r.status === 'string') ? 'object-result:' + r.status : 'text-result';"})
		if toolIsError(t, doResp) || runner.calls != 1 || runner.lastHint != "" || !strings.Contains(string(doResp), "object-result:") {
			t.Fatalf("ws/do zero-arg compact: resp=%s calls=%d hint=%q", doResp, runner.calls, runner.lastHint)
		}
	})

	t.Run("workerCall forwards hint only when non-empty", func(t *testing.T) {
		var (
			mu     sync.Mutex
			bodies []map[string]any
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != wsagent.RoutePrefix+"/by-token/compact" {
				http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wsagent.CompactResult{Status: "queued", Reason: "forwarded"})
		}))
		defer srv.Close()
		t.Setenv(wsagent.EnvPiToken, "fwd-token")
		t.Setenv(wsagent.EnvPiEndpoint, srv.URL)
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
		t.Cleanup(s.Close)
		key, err := s.sessions.mint(root, roleDelegate, "")
		if err != nil {
			t.Fatal(err)
		}
		hint := "forwarded hint " + strings.Repeat("x", 70*1024)
		if resp := keyedCall(t, s, 1, key, "compact", map[string]any{"hint": hint, "target": "id:sub1"}); toolIsError(t, resp) {
			t.Fatalf("forwarding compact with hint failed: %s", resp)
		}
		if resp := keyedCall(t, s, 2, key, "compact", map[string]any{}); toolIsError(t, resp) {
			t.Fatalf("forwarding zero-arg compact failed: %s", resp)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 2 {
			t.Fatalf("forwarded bodies = %d, want 2", len(bodies))
		}
		if bodies[0]["hint"] != hint || bodies[0]["target"] != "id:sub1" {
			t.Fatalf("forwarded hinted body lost hint/target: target=%v hintLen=%d", bodies[0]["target"], len(fmt.Sprint(bodies[0]["hint"])))
		}
		if _, ok := bodies[1]["hint"]; ok {
			t.Fatalf("zero-arg forwarded body carries hint key: %+v", bodies[1])
		}
	})
}

func TestCompactTargetResumeForwardingAndDoHiddenAliases(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()

	t.Run("runner target resume and do hidden aliases", func(t *testing.T) {
		runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "ok"}}
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
		t.Cleanup(s.Close)
		key, err := s.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}

		// Direct call forwards target and resume to compactRunner.
		resp := keyedCall(t, s, 1, key, "compact", map[string]any{
			"target": "id:child1",
			"resume": false,
		})
		if toolIsError(t, resp) || runner.calls != 1 || runner.lastCaller != key || runner.lastTarget != "id:child1" || runner.lastResume == nil || *runner.lastResume {
			t.Fatalf("direct target/resume forwarding failed: resp=%s caller=%q target=%q resume=%v", resp, runner.lastCaller, runner.lastTarget, runner.lastResume)
		}

		// Direct call accepts legacy string summary & lead_summary and ignores both.
		for i, args := range []map[string]any{
			{"summary": "legacy string summary"},
			{"lead_summary": "legacy string lead_summary"},
		} {
			runner.calls = 0
			resp := keyedCall(t, s, 10+i, key, "compact", args)
			if toolIsError(t, resp) || runner.calls != 1 {
				t.Fatalf("legacy string alias %v failed: resp=%s calls=%d", args, resp, runner.calls)
			}
		}

		// Code Mode ws/do accepts all hidden aliases without schema rejection.
		runner.calls = 0
		doCode := `
const res = ws.compact({
  agenda_updates: { saved_note: { value: "from-do" } },
  target: ` + fmt.Sprintf("%q", key) + `,
  resume: false,
  format: "json",
  summary: { current_work: "ignored-obj" },
  lead_summary: "ignored-str"
});
return res;
`
		doResp := keyedCall(t, s, 20, key, "do", map[string]any{"code": doCode})
		if toolIsError(t, doResp) || runner.calls != 1 || runner.lastTarget != key || runner.lastResume == nil || *runner.lastResume {
			t.Fatalf("ws/do compact with hidden aliases failed: resp=%s calls=%d target=%q resume=%v", doResp, runner.calls, runner.lastTarget, runner.lastResume)
		}
		if rec, ok := s.sessions.readState(key, partAgenda); !ok || string(rec.Agenda["saved_note"]) != `"from-do"` {
			t.Fatalf("ws/do compact did not apply agenda_updates: ok=%v agenda=%+v", ok, rec.Agenda)
		}
		if !strings.Contains(toolText(t, doResp), `"status":"queued"`) {
			t.Fatalf("ws/do compact format=json missing JSON status: %s", doResp)
		}
	})

	t.Run("workerCall forwards target and resume", func(t *testing.T) {
		var gotBody map[string]any
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != wsagent.RoutePrefix+"/by-token/compact" {
				http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
				return
			}
			gotAuth = r.Header.Get("Authorization")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			_ = json.NewEncoder(w).Encode(wsagent.CompactResult{Status: "queued", Reason: "forwarded"})
		}))
		defer srv.Close()

		t.Setenv(wsagent.EnvPiToken, "fwd-token")
		t.Setenv(wsagent.EnvPiEndpoint, srv.URL)
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
		t.Cleanup(s.Close)
		key, err := s.sessions.mint(root, roleDelegate, "")
		if err != nil {
			t.Fatal(err)
		}

		resp := keyedCall(t, s, 1, key, "compact", map[string]any{
			"target":       "id:sub1",
			"resume":       false,
			"summary":      "ignored",
			"lead_summary": map[string]any{"current_work": "ignored"},
			"format":       "json",
		})
		if toolIsError(t, resp) {
			t.Fatalf("forwarding compact failed: %s", resp)
		}
		if gotAuth != "Bearer fwd-token" {
			t.Fatalf("Authorization = %q, want Bearer fwd-token", gotAuth)
		}
		if gotBody["target"] != "id:sub1" || gotBody["resume"] != false {
			t.Fatalf("forwarded body = %+v, want target=id:sub1 resume=false", gotBody)
		}
		if !strings.Contains(toolText(t, resp), `"status":"queued"`) {
			t.Fatalf("forwarding compact json output = %s", resp)
		}
	})
}
