package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTierBundleConfigRootAliases(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		name := "symlink"
		if unavailable {
			name = "unavailable"
		}
		t.Run(name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			t.Cleanup(wsconfig.CloseWatchers)
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + base, "USERPROFILE=" + base, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
			if root := os.Getenv("SYSTEMROOT"); root != "" {
				env = append(env, "SYSTEMROOT="+root)
			}
			alias, target := filepath.Join(base, "alias"), filepath.Join(base, "target")
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			defaults := wsconfig.Options{RepoRoot: filepath.Join(base, "daemon"), ProjectRoot: filepath.Join(base, "project"), ConfigHome: filepath.Join(base, "config"), CacheHome: filepath.Join(base, "cache"), Env: env}
			r := &Runner{opts: Options{Config: defaults}}
			lexical := alias + string(filepath.Separator) + "."
			check := func(t *testing.T, want string) {
				t.Helper()
				got := r.leadTierConfig(lexical)
				expected := defaults
				expected.RepoRoot, expected.ProjectRoot = want, want
				if !reflect.DeepEqual(got, expected) {
					t.Fatalf("lead config roots = %q / %q, want %q with preserved options", got.RepoRoot, got.ProjectRoot, want)
				}
				if !reflect.DeepEqual(r.opts.Config, defaults) {
					t.Fatal("runner config defaults mutated")
				}
			}
			if unavailable {
				check(t, filepath.Clean(lexical))
			}
			t.Run("resolved", func(t *testing.T) {
				if err := os.Symlink(target, alias); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("directory symlink unavailable: %v", err)
					}
					t.Fatal(err)
				}
				check(t, target)
				cfg := r.leadTierConfig(lexical)
				path, err := wsconfig.Path(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				// Legacy project bundles distinguish the requested worktree from daemon defaults.
				if err := os.WriteFile(path, []byte(`{"schema_version":1,"structured_overrides":{"agent.tier_routing":{"bundles":{"requested":{"slots":{"small":{"harness":"claude","model":"requested-model","effort":"high"}}}}}}}`), 0600); err != nil {
					t.Fatal(err)
				}
				wsconfig.InvalidatePath(path)
				slug, size := r.validLeadTierSlot(leadRequest{Root: lexical, TierBundle: "requested", TierBundleTier: "small", Harness: "claude", Model: "requested-model", Effort: "high"})
				if slug != "requested" || size != "small" {
					t.Fatalf("requested worktree slot = %q, %q", slug, size)
				}
				check(t, target)
			})
		})
	}
}

func TestTierBundleSerialization(t *testing.T) {
	t.Parallel()
	for _, value := range []any{Record{}, State{}, wslive.Event{}, wslive.Agent{}, wsdashboard.AgentRecordSnapshot{}} {
		typ := reflect.TypeOf(value)
		t.Run(typ.PkgPath()+"/"+typ.Name(), func(t *testing.T) {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(`"tier_bundle"`)) || bytes.Contains(raw, []byte(`"tier_bundle_tier"`)) {
				t.Fatalf("empty provenance serialized: %s", raw)
			}
			ptr := reflect.New(typ)
			if err := json.Unmarshal(raw, ptr.Interface()); err != nil {
				t.Fatal(err)
			}
			if got := ptr.Elem().FieldByName("TierBundle").String(); got != "" {
				t.Fatalf("old payload provenance = %q", got)
			}
			if got := ptr.Elem().FieldByName("TierBundleTier").String(); got != "" {
				t.Fatalf("old payload bundle tier = %q", got)
			}
			ptr.Elem().FieldByName("TierBundle").SetString("budget")
			ptr.Elem().FieldByName("TierBundleTier").SetString("medium")
			raw, err = json.Marshal(ptr.Interface())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(raw, []byte(`"tier_bundle":"budget"`)) || !bytes.Contains(raw, []byte(`"tier_bundle_tier":"medium"`)) {
				t.Fatalf("missing top-level provenance: %s", raw)
			}
			restored := reflect.New(typ)
			if err := json.Unmarshal(raw, restored.Interface()); err != nil {
				t.Fatal(err)
			}
			if got := restored.Elem().FieldByName("TierBundle").String(); got != "budget" {
				t.Fatalf("round trip = %q", got)
			}
			if got := restored.Elem().FieldByName("TierBundleTier").String(); got != "medium" {
				t.Fatalf("round trip bundle tier = %q", got)
			}
		})
	}
	t.Run("SupportTier", func(t *testing.T) {
		raw, err := json.Marshal(SupportTier{Name: "budget:medium"})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(`"tier_bundle_tier"`)) {
			t.Fatalf("empty support tier_bundle_tier serialized: %s", raw)
		}
		raw, err = json.Marshal(SupportTier{Name: "budget:medium", Bundle: "budget", TierBundleTier: "medium"})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte(`"tier_bundle_tier":"medium"`)) {
			t.Fatalf("missing support tier_bundle_tier: %s", raw)
		}
		var restored SupportTier
		if err := json.Unmarshal(raw, &restored); err != nil || restored.TierBundleTier != "medium" || restored.Bundle != "budget" {
			t.Fatalf("support round trip = %+v, err=%v", restored, err)
		}
	})
	var rec Record
	if err := json.Unmarshal([]byte(`{"tier_bundle":"budget","tier_bundle_tier":"medium","future":{"keep":true}}`), &rec); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"future":{"keep":true}`)) {
		t.Fatalf("unknown field lost: %s", raw)
	}
	rec.TierBundle, rec.TierBundleTier = "", ""
	raw, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"tier_bundle"`)) || bytes.Contains(raw, []byte(`"tier_bundle_tier"`)) {
		t.Fatalf("cleared known field resurrected as unknown: %s", raw)
	}
}

func TestTierBundlePinnedLegacyRecordRoundTrip(t *testing.T) {
	cmd := legacyHarnessCommand(t, "tierbundle", "TestTierBundlePinnedLegacy")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off")
	output, err := cmd.CombinedOutput()
	t.Logf("pinned legacy fixture:\n%s", output)
	if err != nil || bytes.Contains(output, []byte("no tests to run")) || !bytes.Contains(output, []byte("--- PASS: TestTierBundlePinnedLegacy")) {
		t.Fatalf("legacy fixture failed: %v", err)
	}
}

func TestTierBundleSpawnProjections(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"budget:*"},"implement":{"*":"single:*"}},"bundles":{"budget":{"slots":{"medium":{"harness":"claude","model":"balanced","effort":"high"}}},"single":{"harness":"claude","model":"single-model","effort":"high"}}}`)
	for _, tc := range []struct{ tier, wantTier, want, wantSize string }{
		{"budget:medium", "medium", "budget", "medium"},
		{"ticket-reviewer-design:medium", "medium", "budget", "medium"},
		{"single", "xlarge", "single", ""},
		{"ticket-worker:medium", "medium", "single", ""},
		{"budget:small", "small", "", ""},
		{"claude.medium", "medium", "", ""},
	} {
		t.Run(tc.tier, func(t *testing.T) {
			id := h.agentSpawn(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: tc.tier, Authority: "read-only"})
			rec := h.record(id)
			st := h.state(id)
			if rec.Tier != tc.wantTier || rec.TierBundle != tc.want || rec.TierBundleTier != tc.wantSize ||
				st.Tier != tc.wantTier || st.TierBundle != tc.want || st.TierBundleTier != tc.wantSize {
				t.Fatalf("record/state provenance: %+v / %+v", rec, st)
			}
			if got := durableHistoryProjection(rec); got.Tier != tc.wantTier || got.TierBundle != tc.want || got.TierBundleTier != tc.wantSize {
				t.Fatalf("durable projection = %+v", got)
			}
			if got := closedState(rec); got.Tier != tc.wantTier || got.TierBundle != tc.want || got.TierBundleTier != tc.wantSize {
				t.Fatalf("closed state = %+v", got)
			}
			if got := (closedSummary{state: closedState(rec)}).record(); got.Tier != tc.wantTier || got.TierBundle != tc.want || got.TierBundleTier != tc.wantSize {
				t.Fatalf("closed projection = %+v", got)
			}
			snap, ok := h.runner.AgentRecord(id)
			if !ok || snap.Tier != tc.wantTier || snap.TierBundle != tc.want || snap.TierBundleTier != tc.wantSize {
				t.Fatalf("record snapshot: %+v, %v", snap, ok)
			}
			meta, ok := h.runner.SessionMeta(id)
			if !ok || meta.TierBundle != tc.want || meta.TierBundleTier != tc.wantSize {
				t.Fatalf("session metadata: %+v, %v", meta, ok)
			}
			ev := SpawnAgentEvent(st, rec.WSKey)
			if ev.TierBundle != tc.want || ev.TierBundleTier != tc.wantSize {
				t.Fatalf("live event = %+v", ev)
			}
		})
	}
}

func TestTierBundleLegacyRecordAndLeadFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		lead     bool
		bundle   string
		size     string
		tier     string
		wantSize string
	}{
		{name: "no_nonlead_tier_fallback", lead: false, bundle: "budget", tier: "medium", wantSize: ""},
		{name: "nonlead_explicit_slot", lead: false, bundle: "budget", size: "small", tier: "medium", wantSize: "small"},
		{name: "no_lead_tier_fallback", lead: true, bundle: "budget", tier: "medium", wantSize: ""},
		{name: "lead_explicit_slot", lead: true, bundle: "budget", size: "small", tier: "medium", wantSize: "small"},
		{name: "no_size_without_slug_nonlead", lead: false, bundle: "", size: "small", tier: "medium", wantSize: ""},
		{name: "no_size_without_slug_lead", lead: true, bundle: "", size: "small", tier: "medium", wantSize: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := Record{ReplyID: "r-" + tc.name, Lead: tc.lead, TierBundle: tc.bundle, TierBundleTier: tc.size, Tier: tc.tier}
			if got := rec.bundleTier(); got != tc.wantSize {
				t.Fatalf("bundleTier() = %q, want %q", got, tc.wantSize)
			}
			if got := closedState(rec); got.TierBundleTier != tc.wantSize || got.Tier != tc.tier {
				t.Fatalf("closedState = %+v, want Tier=%q TierBundleTier=%q", got, tc.tier, tc.wantSize)
			}
			if got := durableHistoryProjection(rec); got.TierBundleTier != tc.wantSize || got.Tier != tc.tier {
				t.Fatalf("durableHistoryProjection = %+v, want Tier=%q TierBundleTier=%q", got, tc.tier, tc.wantSize)
			}
			st := State{ID: rec.ReplyID, Lead: tc.lead, TierBundle: tc.bundle, TierBundleTier: tc.size, Tier: tc.tier}
			if got := stateBundleTier(st); got != tc.wantSize {
				t.Fatalf("stateBundleTier() = %q, want %q", got, tc.wantSize)
			}
			if got := SpawnAgentEvent(st, "ws-"+tc.name).TierBundleTier; got != tc.wantSize {
				t.Fatalf("SpawnAgentEvent.TierBundleTier = %q, want %q", got, tc.wantSize)
			}
		})
	}
}

func TestTierBundleProjectSingleSlotShadow(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	h.config.Config.RepoRoot = h.root
	h.config.Config.ProjectRoot = h.root
	h.runner.Close()
	h.start()

	// Global defines a multi-tier bundle under the same slug "shadow".
	setTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"shadow:*"}},"bundles":{"shadow":{"slots":{"small":{"harness":"claude","model":"global-small","effort":"low"},"medium":{"harness":"claude","model":"global-medium","effort":"high"},"large":{"harness":"claude","model":"global-large","effort":"high"}}}}}`)

	// Project shadows "shadow" with a single-slot bundle and re-points bare medium.
	// Project bundle definitions are retained legacy data refused by SetStructured.
	projectPath, err := wsconfig.Path(h.config.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(projectPath), 0700); err != nil {
		t.Fatal(err)
	}
	projectConfig := `{"schema_version":1,"structured_overrides":{"agent.tier_routing":{"nodes":{"review":{"*":"shadow:*"}},"bare":{"medium":"shadow:*"},"bundles":{"shadow":{"harness":"claude","model":"project-single","effort":"high"}}}}}`
	if err := os.WriteFile(projectPath, []byte(projectConfig), 0600); err != nil {
		t.Fatal(err)
	}
	// Raw os.WriteFile bypasses wsconfig's write-through invalidation after prior resolution cached absence.
	wsconfig.InvalidatePath(projectPath)

	assertProjections := func(t *testing.T, id, wantModel, wantTier, wantBundle, wantSlot string) {
		t.Helper()
		rec := h.record(id)
		st := h.state(id)
		if rec.Model != wantModel || rec.Tier != wantTier || rec.TierBundle != wantBundle || rec.TierBundleTier != wantSlot {
			t.Fatalf("record = %+v, want model=%q tier=%q bundle=%q slot=%q", rec, wantModel, wantTier, wantBundle, wantSlot)
		}
		if st.Model != wantModel || st.Tier != wantTier || st.TierBundle != wantBundle || st.TierBundleTier != wantSlot {
			t.Fatalf("state = %+v, want model=%q tier=%q bundle=%q slot=%q", st, wantModel, wantTier, wantBundle, wantSlot)
		}
		if got := durableHistoryProjection(rec); got.Model != wantModel || got.Tier != wantTier || got.TierBundle != wantBundle || got.TierBundleTier != wantSlot {
			t.Fatalf("durableHistoryProjection = %+v, want model=%q tier=%q bundle=%q slot=%q", got, wantModel, wantTier, wantBundle, wantSlot)
		}
		if got := closedState(rec); got.Model != wantModel || got.Tier != wantTier || got.TierBundle != wantBundle || got.TierBundleTier != wantSlot {
			t.Fatalf("closedState = %+v, want model=%q tier=%q bundle=%q slot=%q", got, wantModel, wantTier, wantBundle, wantSlot)
		}
		if got := (closedSummary{state: closedState(rec)}).record(); got.Model != wantModel || got.Tier != wantTier || got.TierBundle != wantBundle || got.TierBundleTier != wantSlot {
			t.Fatalf("closedSummary.record = %+v, want model=%q tier=%q bundle=%q slot=%q", got, wantModel, wantTier, wantBundle, wantSlot)
		}
		snap, ok := h.runner.AgentRecord(id)
		if !ok || snap.Model != wantModel || snap.Tier != wantTier || snap.TierBundle != wantBundle || snap.TierBundleTier != wantSlot {
			t.Fatalf("AgentRecord = %+v (%v), want model=%q tier=%q bundle=%q slot=%q", snap, ok, wantModel, wantTier, wantBundle, wantSlot)
		}
		meta, ok := h.runner.SessionMeta(id)
		if !ok || meta.Model != wantModel || meta.TierBundle != wantBundle || meta.TierBundleTier != wantSlot {
			t.Fatalf("SessionMeta = %+v (%v), want model=%q bundle=%q slot=%q", meta, ok, wantModel, wantBundle, wantSlot)
		}
		ev := SpawnAgentEvent(st, rec.WSKey)
		if ev.Model != wantModel || ev.TierBundle != wantBundle || ev.TierBundleTier != wantSlot {
			t.Fatalf("SpawnAgentEvent = %+v, want model=%q bundle=%q slot=%q", ev, wantModel, wantBundle, wantSlot)
		}
	}

	lead := h.leadCaller()

	t.Run("bare_repoint_and_cap_rank", func(t *testing.T) {
		medID, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "bare medium", Tier: "medium", Authority: "read-only"})
		assertProjections(t, medID, "project-single", "medium", "shadow", "")

		holder := h.holderOf(medID)
		childID := h.agentSpawn(holder, AgentSpawnRequest{Prompt: "small child", Tier: "claude.small", Authority: "read-only"})
		if got := h.record(childID); got.Tier != "small" {
			t.Fatalf("child tier = %q, want small", got.Tier)
		}
		for _, over := range []struct{ tier, want string }{
			{"claude.large", `tier "large" is above this conversation's own tier "medium"`},
			{"shadow", `tier "xlarge" is above this conversation's own tier "medium"`},
		} {
			_, err := h.runner.AgentSpawn(holder, AgentSpawnRequest{Prompt: "over", Tier: over.tier, Authority: "read-only"})
			agentRefused(t, err, http.StatusForbidden, over.want)
		}
	})

	t.Run("role_route_and_cap_rank", func(t *testing.T) {
		smallID, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "role small", Tier: "ticket-reviewer-design:small", Authority: "read-only"})
		assertProjections(t, smallID, "project-single", "small", "shadow", "")

		holder := h.holderOf(smallID)
		childID := h.agentSpawn(holder, AgentSpawnRequest{Prompt: "small child", Tier: "claude.small", Authority: "read-only"})
		if got := h.record(childID); got.Tier != "small" {
			t.Fatalf("child tier = %q, want small", got.Tier)
		}
		_, err := h.runner.AgentSpawn(holder, AgentSpawnRequest{Prompt: "over", Tier: "claude.medium", Authority: "read-only"})
		agentRefused(t, err, http.StatusForbidden, `tier "medium" is above this conversation's own tier "small"`)
	})

	t.Run("synthetic_rank_and_cap_rank", func(t *testing.T) {
		bareID, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "bare bundle", Tier: "shadow", Authority: "read-only"})
		assertProjections(t, bareID, "project-single", "xlarge", "shadow", "")

		holder := h.holderOf(bareID)
		largeID := h.agentSpawn(holder, AgentSpawnRequest{Prompt: "large child", Tier: "claude.large", Authority: "read-only"})
		if got := h.record(largeID); got.Tier != "large" {
			t.Fatalf("large child tier = %q, want large", got.Tier)
		}
		nestedID := h.agentSpawn(holder, AgentSpawnRequest{Prompt: "shadow child", Tier: "shadow", Authority: "read-only"})
		assertProjections(t, nestedID, "project-single", "xlarge", "shadow", "")
	})

	t.Run("direct_spawn_keeps_empty_slot", func(t *testing.T) {
		st, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionReadOnly,
			delegatedAuthority: true,
			Root:               h.root,
			Model:              "project-single",
			Effort:             "high",
			Prompt:             "direct spawn",
			Tier:               "medium",
			TierBundle:         "shadow",
			TierBundleTier:     "",
			Parent:             &leadParent,
		})
		if err != nil {
			t.Fatal(err)
		}
		if st.Tier != "medium" || st.TierBundle != "shadow" || st.TierBundleTier != "" {
			t.Fatalf("Spawn returned state = %+v", st)
		}
		assertProjections(t, st.ID, "project-single", "medium", "shadow", "")
	})
}

func TestTierBundleLeadHTTPValidation(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	cfg := h.opts.Config
	cfg.RepoRoot = h.root
	cfg.ProjectRoot = h.root
	setTierRouting(t, cfg, `{"bundles":{"budget":{"harness":"claude","model":"sonnet","effort":"high"},"other":{"harness":"codex","model":"sonnet","effort":"high"},"shadow":{"harness":"claude","model":"global","effort":"high"}}}`)
	// Project bundle definitions are retained legacy data; supported writers
	// allow bundle edits only in Global scope.
	project, err := wsconfig.Path(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(project), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"schema_version":1,"structured_overrides":{"agent.tier_routing":{"bundles":{"shadow":{"slots":{"small":{"harness":"claude","model":"project","effort":"high"}}}}}}}`
	if err := os.WriteFile(project, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	h.start()
	for _, path := range []string{"/agents/leads", "/agents/leads/permission"} {
		for _, tc := range []struct{ slug, model, effort, want string }{
			{"budget", "sonnet", "high", "budget"}, {"missing", "sonnet", "high", ""},
			{"budget", "manual", "high", ""}, {"budget", "sonnet", "low", ""},
			{"other", "sonnet", "high", ""}, {"shadow", "global", "high", ""},
			{"shadow", "project", "high", "shadow"},
		} {
			t.Run(path+"/"+tc.slug+"/"+tc.model+"/"+tc.effort, func(t *testing.T) {
				body := map[string]any{"root": h.root, "harness": BackendClaude, "model": tc.model, "effort": tc.effort, "tier_bundle": tc.slug}
				if path == "/agents/leads/permission" {
					body["permission_level"] = "read-only"
				}
				res := h.route(localBrowser, http.MethodPost, path, body)
				if res.status != http.StatusCreated {
					t.Fatalf("launch failed (%d): %s", res.status, res.body)
				}
				var st State
				if err := json.Unmarshal([]byte(res.body), &st); err != nil {
					t.Fatal(err)
				}
				if st.TierBundle != tc.want || h.record(st.ID).TierBundle != tc.want || st.TierBundleTier != "" || h.record(st.ID).TierBundleTier != "" {
					t.Fatalf("kept wrong provenance: %+v", st)
				}
			})
		}
	}
}

func TestTierBundleLeadSlotHTTPAndImportValidation(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	cfg := h.opts.Config
	cfg.RepoRoot = h.root
	cfg.ProjectRoot = h.root
	setTierRouting(t, cfg, `{"bundles":{"multi":{"slots":{"small":{"harness":"claude","model":"haiku","effort":"low"},"medium":{"harness":"claude","model":"sonnet","effort":"high"}}},"single":{"harness":"claude","model":"sonnet","effort":"high"}}}`)
	h.start()

	cases := []struct {
		name       string
		slug, size string
		model, eff string
		wantSlug   string
		wantSize   string
	}{
		{"exact", "multi", "medium", "sonnet", "high", "multi", "medium"},
		{"absent", "multi", "", "sonnet", "high", "multi", ""},
		{"invalid", "multi", "large", "sonnet", "high", "multi", ""},
		{"mismatched", "multi", "small", "sonnet", "high", "multi", ""},
		{"no_slot_match", "multi", "medium", "opus", "high", "", ""},
		{"single", "single", "medium", "sonnet", "high", "single", ""},
	}
	for _, tc := range cases {
		t.Run("http/"+tc.name, func(t *testing.T) {
			for _, path := range []string{"/agents/leads", "/agents/leads/permission"} {
				body := map[string]any{
					"root":             h.root,
					"harness":          BackendClaude,
					"model":            tc.model,
					"effort":           tc.eff,
					"tier_bundle":      tc.slug,
					"tier_bundle_tier": tc.size,
				}
				if path == "/agents/leads/permission" {
					body["permission_level"] = "read-only"
				}
				res := h.route(localBrowser, http.MethodPost, path, body)
				if res.status != http.StatusCreated {
					t.Fatalf("%s launch failed (%d): %s", path, res.status, res.body)
				}
				var st State
				if err := json.Unmarshal([]byte(res.body), &st); err != nil {
					t.Fatal(err)
				}
				rec := h.record(st.ID)
				if st.TierBundle != tc.wantSlug || st.TierBundleTier != tc.wantSize ||
					rec.TierBundle != tc.wantSlug || rec.TierBundleTier != tc.wantSize {
					t.Fatalf("%s provenance = (%q,%q) rec=(%q,%q), want (%q,%q)", path, st.TierBundle, st.TierBundleTier, rec.TierBundle, rec.TierBundleTier, tc.wantSlug, tc.wantSize)
				}
			}
		})
		t.Run("import/"+tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"root":             h.root,
				"harness":          BackendClaude,
				"model":            tc.model,
				"effort":           tc.eff,
				"tier_bundle":      tc.slug,
				"tier_bundle_tier": tc.size,
			})
			if err != nil {
				t.Fatal(err)
			}
			launch, err := h.runner.prepareImportLaunch(raw)
			if err != nil {
				t.Fatalf("prepareImportLaunch: %v", err)
			}
			if launch.options.TierBundle != tc.wantSlug || launch.options.TierBundleTier != tc.wantSize {
				t.Fatalf("import provenance = (%q,%q), want (%q,%q)", launch.options.TierBundle, launch.options.TierBundleTier, tc.wantSlug, tc.wantSize)
			}
		})
	}
}

func TestTierBundleSupportSizes(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	cfg := h.config.Config
	setTierRouting(t, cfg, `{"bundles":{"multi":{"slots":{"small":{"harness":"claude","model":"haiku","effort":"low"},"medium":{"harness":"claude","model":"sonnet","effort":"high"}}},"single":{"harness":"claude","model":"sonnet","effort":"high"}}}`)
	s := NewSupport(SupportOptions{Runner: h.runner, Dir: t.TempDir(), Config: cfg})
	ans := s.Choices(context.Background())
	if ans.TiersError != "" {
		t.Fatalf("tiers error = %q", ans.TiersError)
	}
	got := map[string]SupportTier{}
	for _, tier := range ans.Tiers {
		got[tier.Name] = tier
	}
	for name, want := range map[string]struct{ bundle, size string }{
		"multi:small":  {"multi", "small"},
		"multi:medium": {"multi", "medium"},
		"single":       {"single", ""},
	} {
		tier, ok := got[name]
		if !ok {
			t.Fatalf("missing support tier %q in %+v", name, ans.Tiers)
		}
		if tier.Bundle != want.bundle || tier.TierBundleTier != want.size {
			t.Fatalf("support tier %q = (%q,%q), want (%q,%q)", name, tier.Bundle, tier.TierBundleTier, want.bundle, want.size)
		}
	}
}

func TestTierBundleLeadProviderValidation(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	cfg := h.opts.Config
	cfg.RepoRoot = h.root
	setTierRouting(t, cfg, `{"bundles":{"cloud":{"slots":{"small":{"harness":"werk","provider":"openrouter","model":"p/m","effort":"low"}}}}}`)
	h.start()
	for _, provider := range []string{"openrouter", "openai", ""} {
		want := ""
		if provider == "openrouter" {
			want = "cloud"
		}
		got := h.runner.validLeadTierBundle(leadRequest{Root: h.root, Harness: BackendWerk, Provider: provider, Model: "p/m", Effort: "low", TierBundle: "cloud"})
		if got != want {
			t.Fatalf("provider %q: got %q, want %q", provider, got, want)
		}
	}
}

func TestTierBundleSettingsOverride(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		body     map[string]any
		want     string
		wantSize string
	}{
		{"unchanged", map[string]any{"model": "sonnet", "effort": "high"}, "budget", "medium"},
		{"model", map[string]any{"model": "opus"}, "", ""},
		{"effort", map[string]any{"effort": "low"}, "", ""},
		{"omitted", map[string]any{}, "budget", "medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLeadHarness(t).start()
			st := h.lead(BackendClaude, LeadOptions{Model: "sonnet", Effort: "high", TierBundle: "budget", TierBundleTier: "medium"})
			res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", tc.body)
			if res.status != http.StatusOK {
				t.Fatalf("settings: %d %s", res.status, res.body)
			}
			if rec := h.record(st.ID); rec.TierBundle != tc.want || rec.TierBundleTier != tc.wantSize {
				t.Fatalf("persisted = (%q,%q), want (%q,%q)", rec.TierBundle, rec.TierBundleTier, tc.want, tc.wantSize)
			}
			if got := h.state(st.ID); got.TierBundle != tc.want || got.TierBundleTier != tc.wantSize {
				t.Fatalf("state = (%q,%q), want (%q,%q)", got.TierBundle, got.TierBundleTier, tc.want, tc.wantSize)
			}
		})
	}
}

func TestTierBundleSwitchHarness(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		name := "commit"
		if fail {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			st := env.createLead(BackendClaude, LeadOptions{Model: "claude-opus-4-6", TierBundle: "budget", TierBundleTier: "medium"})
			env.sendAndSettle(st.ID, "keep", env.claude, "source-session")
			if fail {
				env.codex.mu.Lock()
				env.codex.failStartAt = 1
				env.codex.emitSpawned = true
				env.codex.mu.Unlock()
			}
			err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "gpt-5"})
			if (err != nil) != fail {
				t.Fatalf("switch err=%v, want failure=%v", err, fail)
			}
			want, wantSize := "", ""
			if fail {
				want, wantSize = "budget", "medium"
			}
			if rec := env.diskRecord(st.ID); rec.TierBundle != want || rec.TierBundleTier != wantSize {
				t.Fatalf("persisted=(%q,%q), want (%q,%q)", rec.TierBundle, rec.TierBundleTier, want, wantSize)
			}
			got, err := env.runner.Get(st.ID)
			if err != nil || got.TierBundle != want || got.TierBundleTier != wantSize {
				t.Fatalf("state=%+v err=%v", got, err)
			}
		})
	}
}

func tierBundleLegacySource() (string, error) {
	var b legacySourceBuilder
	source := `package permissionlegacy
import (
 "encoding/json"
 "reflect"
 "strings"
 "testing"
 current "github.com/kang-sw/devenv/internal/wsagent"
 "github.com/kang-sw/devenv/internal/wsinbox"
)
type Profile = current.Profile
type TurnResult = current.TurnResult
type steeredReport struct{}
`
	source += b.permissionLegacyDeclarations("wsagent/record.go", "Record", "ParentRef", "PendingReport", "QueuedInput", "UnmarshalJSON", "MarshalJSON")
	source += `
func TestTierBundlePinnedLegacy(t *testing.T) {
 seed:=current.Record{ReplyID:"legacy",Tier:"medium",TierBundle:"budget",TierBundleTier:"medium"}
 raw,err:=json.Marshal(seed);if err!=nil {t.Fatal(err)}
 var old Record
 if err:=json.Unmarshal(raw,&old);err!=nil {t.Fatal(err)}
 if old.Tier!="medium" {t.Fatalf("legacy decode changed tier: %+v",old)}
 old.Model="changed-by-old"
 raw,err=json.Marshal(old);if err!=nil {t.Fatal(err)}
 var reopened current.Record
 if err:=json.Unmarshal(raw,&reopened);err!=nil {t.Fatal(err)}
 if reopened.TierBundle!="budget" || reopened.TierBundleTier!="medium" || reopened.Model!="changed-by-old" {t.Fatalf("legacy rewrite lost field: %+v",reopened)}
 old=Record{ReplyID:"older",Tier:"small"}
 raw,err=json.Marshal(old);if err!=nil {t.Fatal(err)}
 var older current.Record
 if err:=json.Unmarshal(raw,&older);err!=nil {t.Fatal(err)}
 if older.TierBundle!="" || older.TierBundleTier!="" || older.Tier!="small" {t.Fatalf("older-record decode: %+v",older)}
}
`
	return source, b.err
}
