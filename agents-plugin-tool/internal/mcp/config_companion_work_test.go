package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestCompanionBindingRegistryAndGenericRefusal(t *testing.T) {
	entry, ok := resolveConfigEntryForKey(wsconfig.ItemCompanionWorkBinding)
	if !ok || !entry.Structured || !entry.GlobalOnly() || !entry.HiddenFromDiscovery() {
		t.Fatalf("registry=%+v", entry)
	}
	// Namespace sharing does not allow an adapter to redeclare the private key.
	_, _, err := parseConfigManifestBytes("private.json", []byte(`{"schema_version":1,"namespace":"dashboard.","keys":[{"key":"dashboard.companion_work_binding","type":"string","default":"","description":"private"}]}`), builtinConfigKeySet(), map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "reserved for built-in keys") {
		t.Fatalf("manifest redeclared private key: %v", err)
	}
	_, _, err = parseConfigManifestBytes("other.json", []byte(`{"schema_version":1,"namespace":"other.","keys":[{"key":"other.setting","type":"string","default":"","description":"setting"}]}`), map[string]struct{}{"other.private": {}}, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "collides with built-in key") {
		t.Fatalf("different builtin namespace accepted: %v", err)
	}
	catalog, opts := transferCatalogFixture(t)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		for _, action := range []string{"set", "reset"} {
			op := wsconfigservice.Operation{Key: entry.Key, Action: action}
			if action == "set" {
				op.Value = map[string]any{"harness": "codex", "model": "m", "pair_id": "aaaaaaaaaaaaaa"}
			}
			if _, err := catalog.Validate(scope, op); !errors.Is(err, wsconfigservice.ErrScope) {
				t.Fatalf("%s %s=%v", scope, action, err)
			}
		}
	}
	f := roleRenderFixture(t)
	initializePi(t, f.s)
	before := globalFile(t, f)
	for i, args := range []map[string]any{
		{"key": entry.Key, "value": map[string]any{"harness": "codex", "model": "m", "pair_id": "aaaaaaaaaaaaaa"}},
		{"key": entry.Key, "reset": true},
		{"key": wsconfig.ItemCompanionWorkTier, "value": "companion.d-aaaaaaaaaaaaaa"},
		{"key": wsconfig.ItemCompanionWorkTier, "value": "companion.d"},
	} {
		resp := callRaw(t, f, 100+i, "config.tune", args)
		if !toolIsError(t, resp) {
			t.Fatalf("generic write admitted: %s", toolText(t, resp))
		}
	}
	if globalFile(t, f) != before {
		t.Fatal("refused config.tune changed file")
	}
	response := callRaw(t, f, 200, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, response) || strings.Contains(toolText(t, response), entry.Key) {
		t.Fatalf("private key discovered: %s", toolText(t, response))
	}
	// No callback means direct import fails closed, even though the catalog rule
	// exists. The command wiring injects the runtime's cached validator.
	r := transferCatalogRecord(wsconfig.ScopeGlobal, entry.Key, `{"harness":"codex","model":"m","effort":"high"}`, nil)
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, wsconfigservice.TransferBundle{Records: []wsconfigservice.TransferRecord{r}})
	if preview.Rows[0].Applicable || preview.Rows[0].Status != "companion_unavailable" {
		t.Fatalf("cold preview=%+v", preview)
	}
}

// Runtime validation must not launch a Brain or fetch models from an import.
// The test explicitly warms just one fake harness through Support beforehand.
type companionImportBackend struct {
	starts, choices atomic.Int32
	unsupported     atomic.Bool
}

func (b *companionImportBackend) Start(context.Context, wsagent.StartSpec) (wsagent.Process, error) {
	b.starts.Add(1)
	return nil, errors.New("unexpected launch")
}
func (*companionImportBackend) Executable() string { return "" }
func (b *companionImportBackend) Choices(context.Context) ([]wsagent.ModelChoice, []string, error) {
	b.choices.Add(1)
	efforts := []string{"high"}
	if b.unsupported.Load() {
		efforts = []string{"low"}
	}
	return []wsagent.ModelChoice{{ID: "raw/model", Efforts: efforts}}, efforts, nil
}

func TestCompanionProductionCatalogImportValidation(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	fake := &companionImportBackend{}
	runner := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir(), Config: opts, Backends: map[string]wsagent.BackendRegistration{
		"codex": {Backend: fake, LeadProfile: "codex-lead", WorkerProfile: "codex-worker", WorkerCapable: true},
		"werk":  {Backend: fake, LeadProfile: "werk-lead", WorkerProfile: "werk-worker", WorkerCapable: true},
	}})
	defer runner.Close()
	support := wsagent.NewSupport(wsagent.SupportOptions{Runner: runner, Dir: t.TempDir(), DeferLoad: true})
	catalog.ValidateCompanionChoice = runner.ValidateCompanionModelChoice
	record := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, `{"harness":"codex","model":"raw/model","effort":"high"}`, nil)
	bundle := transferCatalogBundle(t, record)
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
	if preview.Rows[0].Applicable || preview.Rows[0].Status != "companion_unavailable" || fake.choices.Load() != 0 {
		t.Fatalf("cold import probed or admitted: %+v calls=%d", preview, fake.choices.Load())
	}
	support.RefreshChoices("codex")
	calls := fake.choices.Load()
	if calls == 0 {
		t.Fatal("fixture did not warm capabilities")
	}
	preview = transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
	if !preview.Rows[0].Applicable {
		t.Fatalf("warm import unavailable=%+v", preview)
	}
	if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	choice, active := wsconfig.ActiveCompanionWorkChoice(cfg)
	if err != nil || !active || choice.Model != "raw/model" || choice.Effort != "high" {
		t.Fatalf("cfg=%+v choice=%+v %v", cfg, choice, err)
	}
	for _, raw := range []string{`{"harness":"codex","model":"raw/model","effort":"low"}`, `{"harness":"werk","provider":"local/lab","model":"raw/model"}`, `{"harness":"werk","provider":"local/lab","model":""}`} {
		r := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, raw, nil)
		rejected := transferCatalogBundle(t, r)
		p := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, rejected)
		if p.Rows[0].Applicable || p.Rows[0].Status != "companion_unavailable" {
			t.Fatalf("runtime refusal lost=%+v", p)
		}
		if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, rejected, []string{r.ID}, p.Revision); err == nil {
			t.Fatal("runtime rejected choice applied")
		}
	}
	if fake.starts.Load() != 0 || fake.choices.Load() != calls {
		t.Fatalf("import launched/probed: starts=%d choices=%d prior=%d", fake.starts.Load(), fake.choices.Load(), calls)
	}
}

// Both admitted forms travel as raw fields, despite a different destination
// profile default. A new runner reads them with a cold capability cache.
func TestCompanionProductionCatalogImportRoundTrip(t *testing.T) {
	for _, model := range []string{"raw/model", ""} {
		t.Run(map[bool]string{false: "concrete", true: "harness-default"}[model == ""], func(t *testing.T) {
			source, sourceOpts := transferCatalogFixture(t)
			want := wsconfig.CompanionModelChoice{Harness: "codex", Model: model, Effort: "high"}
			if err := wsconfig.SaveCompanionWorkChoice(sourceOpts, "", &want); err != nil {
				t.Fatal(err)
			}
			sourceConfig, _, err := wsconfig.ReadStoredConfig(sourceOpts, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			sourceMarker := sourceConfig.Overrides[wsconfig.ItemCompanionWorkTier]
			assertChoiceJSON := func(raw json.RawMessage) {
				t.Helper()
				expected, _ := json.Marshal(want)
				var gotFields, wantFields map[string]any
				if json.Unmarshal(raw, &gotFields) != nil || json.Unmarshal(expected, &wantFields) != nil || !reflect.DeepEqual(gotFields, wantFields) {
					t.Fatalf("portable fields=%s, want=%s", raw, expected)
				}
				if value, present := gotFields["model"]; !present || value != model {
					t.Fatalf("model must be explicit: %s", raw)
				}
			}
			exported := func(catalog *wsconfigservice.Catalog, opts wsconfig.Options) wsconfigservice.TransferBundle {
				t.Helper()
				stored, err := catalog.StoredTransfer(opts)
				if err != nil {
					t.Fatal(err)
				}
				var selected string
				for _, row := range catalog.TransferSourceRows(stored).Rows {
					if row.Key == wsconfig.ItemCompanionWorkTier {
						t.Fatal("export exposed marker scalar")
					}
					if row.Key == wsconfig.ItemCompanionWorkBinding {
						if !row.Applicable {
							t.Fatalf("source row=%+v", row)
						}
						assertChoiceJSON(row.Value)
						selected = row.ID
					}
				}
				if selected == "" {
					t.Fatal("export omitted active choice")
				}
				data, err := catalog.ExportTransfer(opts, []string{selected})
				if err != nil {
					t.Fatal(err)
				}
				bundle, err := wsconfigservice.DecodeTransferBundle(data)
				if err != nil || len(bundle.Records) != 1 {
					t.Fatalf("bundle=%+v %v", bundle, err)
				}
				assertChoiceJSON(bundle.Records[0].Value)
				raw, _ := json.Marshal(bundle)
				if bytes.Contains(raw, []byte("pair_id")) || bytes.Contains(raw, []byte("companion.d")) || bytes.Contains(raw, []byte(sourceMarker)) {
					t.Fatalf("export leaked local pair: %s", raw)
				}
				return bundle
			}
			bundle := exported(source, sourceOpts)
			record := bundle.Records[0]
			catalog, opts := transferCatalogFixture(t)
			resolver := wsconfig.NewResolver(opts, nil, nil, nil)
			profile, err := wsagent.ResolveProfile(opts, opts.ProjectRoot, wsagent.LeadProfileCodex)
			if err != nil {
				t.Fatal(err)
			}
			profile.Definition.Model, profile.Definition.Effort = "destination-profile-model", "low"
			profileJSON, _ := json.Marshal(profile.Definition)
			if err := resolver.SetStructured(wsagent.ProfilePrefix+wsagent.LeadProfileCodex, profileJSON, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			routing := json.RawMessage(`{"bundles":{"keep":{"harness":"codex","model":"routing-model"}}}`)
			_, revision, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wsconfig.UpdateStoredConfigIf(opts, wsconfig.ScopeGlobal, revision, func(cfg *wsconfig.Config) error {
				wsconfig.SetStoredOverride(cfg, "workflow.lang", "en")
				cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting] = routing
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			before, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			// Include an unchecked source row that would change the destination.
			unchecked := transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
			bundle.Records = append(bundle.Records, unchecked)
			fake := &companionImportBackend{}
			agentDir := t.TempDir()
			open := func() (*wsagent.Runner, *wsagent.Support) {
				t.Helper()
				runner := wsagent.NewRunner(wsagent.Options{Dir: agentDir, Config: opts, Backends: map[string]wsagent.BackendRegistration{
					"codex": {Backend: fake, LeadProfile: wsagent.LeadProfileCodex, WorkerProfile: "codex-worker", WorkerCapable: true},
				}})
				support := wsagent.NewSupport(wsagent.SupportOptions{Runner: runner, Dir: t.TempDir(), DeferLoad: true})
				catalog.ValidateCompanionChoice = runner.ValidateCompanionModelChoice
				return runner, support
			}
			runner, support := open()
			defer func() { runner.Close() }()
			cold := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
			if cold.Rows[0].Applicable || cold.Rows[0].Status != "companion_unavailable" || fake.choices.Load() != 0 {
				t.Fatalf("cold preview=%+v", cold)
			}
			support.RefreshChoices("codex")
			calls := fake.choices.Load()
			preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
			if !preview.Rows[0].Applicable {
				t.Fatalf("preview=%+v", preview)
			}
			assertChoiceJSON(preview.Rows[0].Value)
			previewJSON, _ := json.Marshal(preview)
			if bytes.Contains(previewJSON, []byte("pair_id")) || bytes.Contains(previewJSON, []byte("companion.d")) {
				t.Fatalf("preview leaked pair: %s", previewJSON)
			}
			if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); err != nil {
				t.Fatal(err)
			}
			saved, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			choice, active := wsconfig.ActiveCompanionWorkChoice(saved)
			if err != nil || !active || choice != want || saved.Overrides[wsconfig.ItemCompanionWorkTier] == sourceMarker {
				t.Fatalf("import=%+v choice=%+v %v", saved, choice, err)
			}
			for _, key := range []string{wsconfig.ItemAgentTierRouting, wsagent.ProfilePrefix + wsagent.LeadProfileCodex} {
				var gotValue, priorValue any
				if json.Unmarshal(saved.StructuredOverrides[key], &gotValue) != nil || json.Unmarshal(before.StructuredOverrides[key], &priorValue) != nil || !reflect.DeepEqual(gotValue, priorValue) {
					t.Fatalf("unchecked structured setting changed: %s", key)
				}
			}
			if saved.Overrides["workflow.lang"] != "en" {
				t.Fatal("unchecked language changed")
			}
			savedBytes := transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)
			if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); !errors.Is(err, wsconfig.ErrConfigStale) {
				t.Fatalf("stale apply=%v", err)
			}
			if !bytes.Equal(savedBytes, transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) {
				t.Fatal("stale apply changed pair")
			}
			if fake.starts.Load() != 0 || fake.choices.Load() != calls {
				t.Fatal("import launched or probed")
			}
			runner.Close()
			catalog, err = DashboardConfigCatalog("ws")
			if err != nil {
				t.Fatal(err)
			}
			runner, support = open()
			resolved := runner.ResolveCompanionWork(opts, "medium")
			if !resolved.Direct || !resolved.Available || resolved.Harness != want.Harness || resolved.Provider != want.Provider || resolved.Model != want.Model || resolved.Effort != want.Effort {
				t.Fatalf("cold restart substituted profile: %+v", resolved)
			}
			reopened, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil || reopened.Overrides[wsconfig.ItemCompanionWorkTier] != saved.Overrides[wsconfig.ItemCompanionWorkTier] {
				t.Fatalf("reopen changed pair: %+v %v", reopened, err)
			}
			reexported := exported(catalog, opts)
			assertChoiceJSON(reexported.Records[0].Value)
			if fake.starts.Load() != 0 || fake.choices.Load() != calls {
				t.Fatal("reopen/export launched or probed")
			}
			// Effort support changes after a successful preview, without a config
			// revision change. Explicit cache refresh occurs outside apply.
			support.RefreshChoices("codex")
			preview = transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
			if !preview.Rows[0].Applicable {
				t.Fatalf("reopened preview=%+v", preview)
			}
			assertChoiceJSON(preview.Rows[0].Current)
			fake.unsupported.Store(true)
			support.RefreshChoices("codex")
			calls = fake.choices.Load()
			if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); !errors.Is(err, wsconfigservice.ErrInvalid) {
				t.Fatalf("changed supported effort=%v", err)
			}
			if !bytes.Equal(savedBytes, transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) {
				t.Fatal("effort refusal changed saved pair")
			}
			if fake.starts.Load() != 0 || fake.choices.Load() != calls {
				t.Fatal("apply launched or refreshed choices")
			}
		})
	}
}

func TestCompanionConfigAPIRefusalAndPortableImport(t *testing.T) {
	_, opts := transferCatalogFixture(t)
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The production backend's instance hook is installed exactly as dashboard.go
	// does; runtime admission itself is exercised independently above.
	backend.Catalog.ValidateCompanionChoice = func(choice wsconfig.CompanionModelChoice) error { return wsconfig.ValidateCompanionModelChoice(choice) }
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Config: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	post := func(path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, base+path, bytes.NewReader(data))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		return out
	}
	for _, request := range []struct {
		path, key string
		value     any
	}{
		{"set", wsconfig.ItemCompanionWorkBinding, map[string]any{"harness": "codex", "model": "m", "pair_id": "aaaaaaaaaaaaaa"}},
		{"reset", wsconfig.ItemCompanionWorkBinding, nil},
		{"set", wsconfig.ItemCompanionWorkTier, "companion.d-aaaaaaaaaaaaaa"},
	} {
		body := map[string]any{"scope": "global", "key": request.key}
		if request.value != nil {
			body["value"] = request.value
		}
		out := post("/api/config/"+request.path, body)
		want := http.StatusBadRequest
		if request.key == wsconfig.ItemCompanionWorkBinding {
			want = http.StatusConflict
		}
		if out.Code != want {
			t.Fatalf("%s %s=%d %s", request.path, request.key, out.Code, out.Body)
		}
	}
	record := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkBinding, `{"harness":"codex","model":"m"}`, nil)
	zip, err := wsconfigservice.EncodeTransferBundle(wsconfigservice.TransferBundle{Records: []wsconfigservice.TransferRecord{record}})
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"scope": "global", "bundle": zip}
	out := post("/api/config/transfer/preview", body)
	var preview wsconfigservice.TransferPreview
	if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &preview) != nil || !preview.Rows[0].Applicable {
		t.Fatalf("preview=%d %s", out.Code, out.Body)
	}
	body["selection"], body["revision"] = []string{record.ID}, preview.Revision
	out = post("/api/config/transfer/apply", body)
	if out.Code != http.StatusOK {
		t.Fatalf("apply=%d %s", out.Code, out.Body)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	choice, active := wsconfig.ActiveCompanionWorkChoice(cfg)
	if err != nil || !active || choice.Model != "m" {
		t.Fatalf("pair=%+v %v", cfg, err)
	}
}
