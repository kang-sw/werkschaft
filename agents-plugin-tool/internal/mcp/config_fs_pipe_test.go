package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestFSPipeConfigLiveScopes(t *testing.T) {
	const item = wsconfig.ItemFSPipeEnabled
	for _, noAgent := range []string{"0", "1"} {
		t.Run("NoAgent="+noAgent, func(t *testing.T) {
			t.Setenv(envNoAgent, noAgent)
			s, _, key := profileServer(t)
			entry := registryEntryByKey(item)
			allowed := []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeGlobal}
			if !entry.NoAgentVisible || !entry.ResolverBacked || entry.HiddenFromDiscovery() || entry.RepoScoped() ||
				entry.DefaultScope() != wsconfig.ScopeProject || wsconfig.DefaultScope(item) != wsconfig.ScopeProject ||
				!slices.Equal(entry.AllowedScopes(), allowed) {
				t.Fatalf("unexpected registry contract: %+v, scopes %v", entry, entry.AllowedScopes())
			}
			resolver := s.sessionResolver(key, builtinConfigDefaults())
			check := func(value bool, scope wsconfig.Scope) tuningKnob {
				t.Helper()
				got := configGetJSON(t, s, 1, map[string]any{"key": item, "session_key": key})
				if got.Value != strconv.FormatBool(value) || got.Scope != string(scope) || len(got.Warnings) != 0 {
					t.Fatalf("config.get = %+v, want %t/%s", got, value, scope)
				}
				live, err := resolver.Get(key, item)
				if err != nil || live.Value != strconv.FormatBool(value) || live.Scope != scope {
					t.Fatalf("live resolver = %+v, %v", live, err)
				}
				resp := keyedCall(t, s, 2, key, "config.list", map[string]any{"format": "json"})
				knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), item)
				current, ok := knob.Current.(map[string]any)
				if !ok || current["value"] != strconv.FormatBool(value) || current["scope"] != string(scope) || knob.RepoScope {
					t.Fatalf("config.list knob = %+v", knob)
				}
				return knob
			}
			knob := check(false, wsconfig.ScopeBuiltin)
			assertFieldEnum(t, knob.ValueFields, "value", []string{"true", "false"})
			assertFieldEnum(t, knob.SelectorFields, "scope", []string{"session", "project", "global"})
			for _, scope := range allowed {
				mustTune(t, s, 3, key, map[string]any{"key": item, "scope": string(scope), "value": "true"})
				check(true, scope)
				mustTune(t, s, 4, key, map[string]any{"key": item, "scope": string(scope), "reset": true})
				check(false, wsconfig.ScopeBuiltin)
			}
			mustTune(t, s, 5, key, map[string]any{"key": item, "scope": "global", "value": "true"})
			mustTune(t, s, 6, key, map[string]any{"key": item, "value": "false"})
			check(false, wsconfig.ScopeProject)
			mustTune(t, s, 7, key, map[string]any{"key": item, "scope": "session", "value": "true"})
			check(true, wsconfig.ScopeSession)
			for _, bad := range []string{"on", "off", "1", "0", "enabled"} {
				if out, failed := tuneKnob(t, s, 8, key, map[string]any{"key": item, "scope": "session", "value": bad}); !failed {
					t.Fatalf("accepted %q: %s", bad, out)
				}
			}
			for _, args := range []map[string]any{{"value": "true"}, {"reset": true}} {
				args["key"], args["scope"] = item, "repo"
				if out, failed := tuneKnob(t, s, 9, key, args); !failed {
					t.Fatalf("accepted repo write: %s", out)
				}
			}
			check(true, wsconfig.ScopeSession)
			mustTune(t, s, 10, key, map[string]any{"key": item, "scope": "session", "reset": true})
			check(false, wsconfig.ScopeProject)
			mustTune(t, s, 11, key, map[string]any{"key": item, "reset": true})
			check(true, wsconfig.ScopeGlobal)
			mustTune(t, s, 12, key, map[string]any{"key": item, "scope": "global", "reset": true})
			check(false, wsconfig.ScopeBuiltin)
		})
	}
}

func TestFSPipeConfigRepoIgnored(t *testing.T) {
	s, root, key := profileServer(t)
	path, ok := wsconfig.RepoPath(s.sessionConfigOptions(key))
	if !ok {
		t.Fatal("session has no repo config path")
	}
	mustWrite(t, root, ".ws-workflow/config.json", `{"schema_version":1,"overrides":{"fs.pipe.enabled":"true"}}`)
	wsconfig.InvalidatePath(path)
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	got, err := resolver.Get(key, wsconfig.ItemFSPipeEnabled)
	if err != nil || got.Value != "false" || got.Scope != wsconfig.ScopeBuiltin {
		t.Fatalf("repo override applied: %+v, %v", got, err)
	}
	if scopes, err := resolver.ForbiddenOverrideScopes(key, wsconfig.ItemFSPipeEnabled); err != nil || !slices.Equal(scopes, []wsconfig.Scope{wsconfig.ScopeRepo}) {
		t.Fatalf("forbidden scopes = %v, %v", scopes, err)
	}
}

func TestFSPipeConfigDashboardTransfer(t *testing.T) {
	const item = wsconfig.ItemFSPipeEnabled
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			catalog, opts := transferCatalogFixture(t)
			layers := wsconfigservice.Layers{SessionAvailable: true}
			for _, at := range []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeGlobal, wsconfig.ScopeRepo} {
				entry := catalog.Entry(item, nil, at, layers)
				if entry.Default != false || entry.Value != false || entry.Type != "boolean" || entry.Editable != (at != wsconfig.ScopeRepo) {
					t.Fatalf("dashboard entry at %s = %+v", at, entry)
				}
				_, err := catalog.Validate(at, wsconfigservice.Operation{Key: item, Action: "reset"})
				if (at == wsconfig.ScopeRepo && !errors.Is(err, wsconfigservice.ErrScope)) || (at != wsconfig.ScopeRepo && err != nil) {
					t.Fatalf("reset at %s = %v", at, err)
				}
			}
			if _, err := catalog.Validate(scope, wsconfigservice.Operation{Key: item, Action: "set", Value: "on"}); !errors.Is(err, wsconfigservice.ErrInvalid) {
				t.Fatalf("invalid boolean accepted: %v", err)
			}
			mutation, err := catalog.Validate(scope, wsconfigservice.Operation{Key: item, Action: "set", Value: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := mutation.Apply(scope, opts, "", nil); err != nil {
				t.Fatal(err)
			}
			want := transferCatalogRecord(scope, item, `"true"`, nil)
			data, err := catalog.ExportTransfer(opts, []string{want.ID})
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := wsconfigservice.DecodeTransferBundle(data)
			if err != nil || len(bundle.Records) != 1 || string(bundle.Records[0].Value) != string(want.Value) {
				t.Fatalf("exported records = %+v, err = %v", bundle.Records, err)
			}
			dest, destOpts := transferCatalogFixture(t)
			transferCatalogApply(t, dest, destOpts, scope, bundle)
			cfg, _, err := wsconfig.ReadStoredConfig(destOpts, scope)
			if err != nil {
				t.Fatal(err)
			}
			layers.Files = map[wsconfig.Scope]wsconfig.Config{scope: cfg}
			if got := dest.Entry(item, nil, scope, layers); got.Value != true || got.SourceScope != scope {
				t.Fatalf("dashboard entry after transfer = %+v", got)
			}
		})
	}
}

func TestFSPipeConfigAPI(t *testing.T) {
	_, opts := transferCatalogFixture(t)
	backend, err := DashboardConfigBackend("wsflow", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: wstestutil.CanonicalTempDir(t), Home: wstestutil.CanonicalTempDir(t), Config: backend,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	request := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, base+path, bytes.NewReader(data))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("%s %s: status %d, want %d: %s", method, path, out.Code, status, out.Body)
		}
		return out
	}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	check := func(value bool, scope wsconfig.Scope) {
		t.Helper()
		out := request(http.MethodGet, "/api/config/snapshot?scope=global", nil, http.StatusOK)
		var snapshot struct{ Entries []wsconfigservice.Entry }
		if err := json.Unmarshal(out.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range snapshot.Entries {
			if entry.Key == wsconfig.ItemFSPipeEnabled {
				found = true
				if entry.Type != "boolean" || entry.Default != false || entry.Value != value || entry.SourceScope != scope || !entry.Editable {
					t.Fatalf("API entry = %+v", entry)
				}
			}
		}
		if !found {
			t.Fatal("API omitted pipe config")
		}
		if got, err := resolver.Get("", wsconfig.ItemFSPipeEnabled); err != nil || got.Value != strconv.FormatBool(value) || got.Scope != scope {
			t.Fatalf("live resolver = %+v, %v", got, err)
		}
	}
	check(false, wsconfig.ScopeBuiltin)
	for _, value := range []bool{true, false} {
		request(http.MethodPost, "/api/config/set", map[string]any{"scope": "global", "key": wsconfig.ItemFSPipeEnabled, "value": value}, http.StatusOK)
		check(value, wsconfig.ScopeGlobal)
	}
	request(http.MethodPost, "/api/config/set", map[string]any{"scope": "global", "key": wsconfig.ItemFSPipeEnabled, "value": "on"}, http.StatusBadRequest)
	check(false, wsconfig.ScopeGlobal)
	request(http.MethodPost, "/api/config/reset", map[string]any{"scope": "global", "key": wsconfig.ItemFSPipeEnabled}, http.StatusOK)
	check(false, wsconfig.ScopeBuiltin)
}
