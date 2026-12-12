package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
type companionImportBackend struct{ starts, choices atomic.Int32 }

func (b *companionImportBackend) Start(context.Context, wsagent.StartSpec) (wsagent.Process, error) {
	b.starts.Add(1)
	return nil, errors.New("unexpected launch")
}
func (*companionImportBackend) Executable() string { return "" }
func (b *companionImportBackend) Choices(context.Context) ([]wsagent.ModelChoice, []string, error) {
	b.choices.Add(1)
	return []wsagent.ModelChoice{{ID: "raw/model", Efforts: []string{"high"}}}, []string{"high"}, nil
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
	for _, raw := range []string{`{"harness":"codex","model":"raw/model","effort":"low"}`, `{"harness":"werk","provider":"local/lab","model":"raw/model"}`} {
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
