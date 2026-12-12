package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestDashboardSettingsHarnessInstructionsCatalog(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*wsconfigservice.Catalog{catalog, backend.Catalog} {
		missing := wsagent.BuiltinBackendRegistrations()
		for _, entry := range c.Entries(wsconfig.ScopeGlobal, wsconfigservice.Layers{}) {
			name, ok := strings.CutPrefix(entry.Key, wsconfig.HarnessInstructionsPrefix)
			if !ok {
				continue
			}
			if _, registered := missing[name]; !registered {
				t.Fatalf("unexpected or repeated row %q", name)
			}
			delete(missing, name)
			want := wsconfig.HarnessInstructions{}
			if name == wsagent.BackendCodex {
				want = wsconfig.DefaultHarnessInstructions(name)
				if want.Text == nil || *want.Text == "" {
					t.Fatal("missing Codex seed")
				}
			}
			if entry.Type != "object" || !entry.Editable || entry.Selectors == nil || len(entry.Selectors) != 0 ||
				entry.SourceScope != wsconfig.ScopeBuiltin || !reflect.DeepEqual(entry.Default, want) || !reflect.DeepEqual(entry.Value, want) {
				t.Errorf("unexpected instruction row: %+v", entry)
			}
		}
		for name := range missing {
			t.Errorf("missing instruction row for %s", name)
		}
	}
}

func TestDashboardSettingsHarnessInstructionsHTTP(t *testing.T) {
	setupMailboxTestEnv(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	regs := harnessExtensionRegistrations()
	delete(regs, wsagent.BackendClaude)
	runner := wsagent.NewRunner(wsagent.Options{Config: opts, Dir: t.TempDir(), Backends: regs})
	defer runner.Close()
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil, runner.BackendRegistrations())
	if err != nil {
		t.Fatal(err)
	}
	const extension = wsconfig.HarnessInstructionsPrefix + "fixture"
	const missing = wsconfig.HarnessInstructionsPrefix + wsagent.BackendClaude
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(missing, json.RawMessage(`{"text":"saved for another registry"}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Config: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, base+"/api/config/"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("%s %s = %d %s", path, body, out.Code, out.Body)
		}
		return out.Body.Bytes()
	}
	var snapshot struct {
		Entries []wsconfigservice.Entry `json:"entries"`
	}
	if err := json.Unmarshal(call(http.MethodGet, "snapshot", "", 200), &snapshot); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, entry := range snapshot.Entries {
		name, ok := strings.CutPrefix(entry.Key, wsconfig.HarnessInstructionsPrefix)
		if !ok {
			continue
		}
		if _, admitted := regs[name]; !admitted || seen[name] {
			t.Fatalf("unexpected instruction row %q", name)
		}
		seen[name] = true
		if entry.Key == extension && (!entry.Editable || !reflect.DeepEqual(entry.Value, map[string]any{}) || !reflect.DeepEqual(entry.Default, map[string]any{})) {
			t.Errorf("extension = %+v", entry)
		}
	}
	if len(seen) != len(regs) {
		t.Fatalf("incomplete instruction rows: %v", seen)
	}
	for _, action := range []string{"set", "reset"} {
		body := `{"scope":"global","key":"` + missing + `"`
		if action == "set" {
			body += `,"value":{"text":"replacement"}`
		}
		call(http.MethodPost, action, body+"}", 400)
	}
	call(http.MethodPost, "set", `{"scope":"global","key":"`+extension+`","selectors":{},"value":{"models":{"vendor/m.1":{"text":"custom"}}}}`, 200)
	view, err := wsconfig.LoadHarnessInstructions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if h, m := view.Resolve("fixture", "vendor/m.1"); h != "" || m != "custom" {
		t.Fatalf("extension = %q %q", h, m)
	}
	if h, _ := view.Resolve(wsagent.BackendClaude, ""); h != "saved for another registry" {
		t.Fatalf("unregistered row changed: %q", h)
	}
	bundle, err := backend.Catalog.StoredTransfer(opts)
	if err != nil || len(bundle.Records) != 1 || bundle.Records[0].Key != extension {
		t.Fatalf("export = %+v, %v", bundle, err)
	}
}
