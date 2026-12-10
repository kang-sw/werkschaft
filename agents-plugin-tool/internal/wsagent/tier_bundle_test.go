package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestTierBundleSerialization(t *testing.T) {
	t.Parallel()
	for _, value := range []any{Record{}, State{}, wslive.Event{}, wslive.Agent{}, wsdashboard.AgentRecordSnapshot{}} {
		typ := reflect.TypeOf(value)
		t.Run(typ.PkgPath()+"/"+typ.Name(), func(t *testing.T) {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(`"tier_bundle"`)) {
				t.Fatalf("empty provenance serialized: %s", raw)
			}
			ptr := reflect.New(typ)
			if err := json.Unmarshal(raw, ptr.Interface()); err != nil {
				t.Fatal(err)
			}
			if got := ptr.Elem().FieldByName("TierBundle").String(); got != "" {
				t.Fatalf("old payload provenance = %q", got)
			}
			ptr.Elem().FieldByName("TierBundle").SetString("budget")
			raw, err = json.Marshal(ptr.Interface())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(raw, []byte(`"tier_bundle":"budget"`)) {
				t.Fatalf("missing top-level provenance: %s", raw)
			}
			restored := reflect.New(typ)
			if err := json.Unmarshal(raw, restored.Interface()); err != nil {
				t.Fatal(err)
			}
			if got := restored.Elem().FieldByName("TierBundle").String(); got != "budget" {
				t.Fatalf("round trip = %q", got)
			}
		})
	}
	var rec Record
	if err := json.Unmarshal([]byte(`{"tier_bundle":"budget","future":{"keep":true}}`), &rec); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"future":{"keep":true}`)) {
		t.Fatalf("unknown field lost: %s", raw)
	}
	rec.TierBundle = ""
	raw, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"tier_bundle"`)) {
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
	setTierRouting(t, h.config.Config, `{"nodes":{"review":{"*":"budget:*"}},"bundles":{"budget":{"slots":{"medium":{"harness":"claude","model":"balanced","effort":"high"}}}}}`)
	for _, tc := range []struct{ tier, want string }{
		{"budget:medium", "budget"}, {"ticket-reviewer-design:medium", "budget"},
		{"budget:small", ""}, {"claude.medium", ""},
	} {
		t.Run(tc.tier, func(t *testing.T) {
			id := h.agentSpawn(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: tc.tier, Authority: "read-only"})
			rec := h.record(id)
			if rec.TierBundle != tc.want || h.state(id).TierBundle != tc.want {
				t.Fatalf("record/state provenance: %+v", rec)
			}
			if got := durableHistoryProjection(rec).TierBundle; got != tc.want {
				t.Fatalf("durable projection = %q", got)
			}
			if got := (closedSummary{state: closedState(rec)}).record().TierBundle; got != tc.want {
				t.Fatalf("closed projection = %q", got)
			}
			snap, ok := h.runner.AgentRecord(id)
			if !ok || snap.TierBundle != tc.want {
				t.Fatalf("record snapshot: %+v, %v", snap, ok)
			}
			meta, ok := h.runner.SessionMeta(id)
			if !ok || meta.TierBundle != tc.want {
				t.Fatalf("session metadata: %+v, %v", meta, ok)
			}
			ev := SpawnAgentEvent(h.state(id), rec.WSKey)
			if ev.TierBundle != tc.want {
				t.Fatalf("live event = %+v", ev)
			}
		})
	}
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
				if st.TierBundle != tc.want || h.record(st.ID).TierBundle != tc.want {
					t.Fatalf("kept wrong provenance: %+v", st)
				}
			})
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
		name string
		body map[string]any
		want string
	}{
		{"unchanged", map[string]any{"model": "sonnet", "effort": "high"}, "budget"},
		{"model", map[string]any{"model": "opus"}, ""},
		{"effort", map[string]any{"effort": "low"}, ""},
		{"omitted", map[string]any{}, "budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLeadHarness(t).start()
			st := h.lead(BackendClaude, LeadOptions{Model: "sonnet", Effort: "high", TierBundle: "budget"})
			res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", tc.body)
			if res.status != http.StatusOK {
				t.Fatalf("settings: %d %s", res.status, res.body)
			}
			if got := h.record(st.ID).TierBundle; got != tc.want {
				t.Fatalf("persisted = %q, want %q", got, tc.want)
			}
			if got := h.state(st.ID).TierBundle; got != tc.want {
				t.Fatalf("state = %q, want %q", got, tc.want)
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
			st := env.createLead(BackendClaude, LeadOptions{Model: "claude-opus-4-6", TierBundle: "budget"})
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
			want := ""
			if fail {
				want = "budget"
			}
			if got := env.diskRecord(st.ID).TierBundle; got != want {
				t.Fatalf("persisted=%q, want %q", got, want)
			}
			got, err := env.runner.Get(st.ID)
			if err != nil || got.TierBundle != want {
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
 seed:=current.Record{ReplyID:"legacy",Tier:"medium",TierBundle:"budget"}
 raw,err:=json.Marshal(seed);if err!=nil {t.Fatal(err)}
 var old Record
 if err:=json.Unmarshal(raw,&old);err!=nil {t.Fatal(err)}
 if old.Tier!="medium" {t.Fatalf("legacy decode changed tier: %+v",old)}
 old.Model="changed-by-old"
 raw,err=json.Marshal(old);if err!=nil {t.Fatal(err)}
 var reopened current.Record
 if err:=json.Unmarshal(raw,&reopened);err!=nil {t.Fatal(err)}
 if reopened.TierBundle!="budget" || reopened.Model!="changed-by-old" {t.Fatalf("legacy rewrite lost field: %+v",reopened)}
 old=Record{ReplyID:"older",Tier:"small"}
 raw,err=json.Marshal(old);if err!=nil {t.Fatal(err)}
 if err:=json.Unmarshal(raw,&reopened);err!=nil {t.Fatal(err)}
 if reopened.TierBundle!="" || reopened.Tier!="small" {t.Fatalf("older-record decode: %+v",reopened)}
}
`
	return source, b.err
}
