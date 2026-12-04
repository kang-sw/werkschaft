package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

const transferOwnOrigin = "http://127.0.0.1:43210"

func transferHTTPFixture(t *testing.T) (*Daemon, wsconfig.Options) {
	t.Helper()
	backend := settingsTestBackend(t)
	d := authFixture(t)
	d.config = backend
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: "workflow.lang", Default: "en"},
		{Key: "workflow.profile", Default: "direct", Harnesses: []string{"codex", "*"}},
		{Key: "agents.tier", Harnesses: []string{"codex", "default"}},
		{Key: wsconfig.ItemAgentTierAliases, GlobalOnly: true},
		{Key: wsconfig.ItemAgentTierRouting, Type: "object", Structured: true, Editable: true, GlobalOnly: true, ProjectStored: true,
			NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) {
				raw, err := json.Marshal(value)
				if err != nil {
					return nil, err
				}
				_, err = wsconfig.ParseTierRouting(raw)
				return raw, err
			}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend.Catalog = catalog
	opts := backend.Options
	opts.ProjectRoot = settingsTestWorkspace(t, d)
	return d, opts
}

func transferHTTPRecord(scope wsconfig.Scope, key, value string, selectors map[string]string) wsconfigservice.TransferRecord {
	r := wsconfigservice.TransferRecord{Scope: scope, Key: key, Value: json.RawMessage(value), Selectors: selectors}
	r.ID = wsconfigservice.TransferRecordID(r)
	return r
}

func transferHTTPZip(t *testing.T, records ...wsconfigservice.TransferRecord) []byte {
	t.Helper()
	data, err := wsconfigservice.EncodeTransferBundle(wsconfigservice.TransferBundle{Records: records})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func transferHTTPCall(t *testing.T, d *Daemon, action string, body map[string]any, want int) []byte {
	t.Helper()
	if scope, ok := body["scope"]; ok && (scope == wsconfig.ScopeProject || scope == "project") && body["target"] == nil && body["context"] == nil {
		body["target"] = transferHTTPWorkspace(t, d)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	got := settingsRequest(t, d, http.MethodPost, "/api/config/transfer/"+action, string(raw), transferOwnOrigin)
	if got.Code != want {
		t.Fatalf("%s = %d %s, want %d", action, got.Code, got.Body, want)
	}
	if got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s response is cacheable: %v", action, got.Header())
	}
	if action == "export" && want == http.StatusOK {
		if got.Header().Get("Content-Type") != "application/zip" || got.Header().Get("Content-Disposition") != `attachment; filename="ws-settings.zip"` {
			t.Fatalf("export headers = %v", got.Header())
		}
	}
	return got.Body.Bytes()
}

func transferHTTPPreview(t *testing.T, d *Daemon, scope wsconfig.Scope, bundle []byte) wsconfigservice.TransferPreview {
	t.Helper()
	var preview wsconfigservice.TransferPreview
	raw := transferHTTPCall(t, d, "preview", map[string]any{"scope": scope, "bundle": bundle}, 200)
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Revision) != 64 {
		t.Fatalf("missing full-state revision: %s", raw)
	}
	return preview
}

func transferHTTPPath(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope) string {
	t.Helper()
	path, err := wsconfig.Path(opts)
	if scope == wsconfig.ScopeGlobal {
		path, err = wsconfig.GlobalPath(opts)
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func transferHTTPSeed(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, raw string) {
	t.Helper()
	path := transferHTTPPath(t, opts, scope)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func transferHTTPBytes(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope) []byte {
	t.Helper()
	raw, err := os.ReadFile(transferHTTPPath(t, opts, scope))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Wire contract: catalog GET uses settings scope/context query; export POST
// selects record IDs and returns ZIP; preview/apply POST carry base64 ZIP bytes.
// Apply additionally sends checked IDs and the full target revision.
func TestConfigTransferHTTPRoundTrip(t *testing.T) {
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			source, opts := transferHTTPFixture(t)
			transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"overrides":{"workflow.lang":"ko"}}`)
			transferHTTPSeed(t, opts, scope, `{"schema_version":1,"overrides":{"workflow.lang":"ja","workflow.profile.codex":"orchestrate","dashboard.voice_openrouter_shared_key":"never-export-secret"},"agents":{"tiers":{"small":{"backend":"codex","model":"raw-small","effort":"high"}},"model_aliases":{"large":{"codex":{"backend":"codex","model":"raw-alias"}}}},"structured_overrides":{"agent.tier_routing":{"nodes":{"mine":{"*":"codex.*","large":"large"}}}}}`)
			got := settingsRequest(t, source, http.MethodGet, "/api/config/transfer/catalog?scope="+string(scope)+transferHTTPContextQuery(t, source, scope), "", "")
			if got.Code != 200 {
				t.Fatalf("catalog = %d %s", got.Code, got.Body)
			}
			if strings.Contains(got.Body.String(), "never-export-secret") {
				t.Fatal("catalog disclosed excluded value")
			}
			var catalog wsconfigservice.TransferPreview
			if err := json.Unmarshal(got.Body.Bytes(), &catalog); err != nil {
				t.Fatal(err)
			}
			var ids []string
			var profileID string
			for _, row := range catalog.Rows {
				if row.Scope != scope {
					continue
				}
				if !row.Applicable {
					t.Fatalf("source row unusable: %+v", row)
				}
				ids = append(ids, row.ID)
				if row.Key == "workflow.profile" {
					profileID = row.ID
				}
			}
			if len(ids) != 5 || profileID == "" {
				t.Fatalf("raw catalog synthesized or lost records: %+v", catalog.Rows)
			}
			bundle := transferHTTPCall(t, source, "export", map[string]any{"scope": scope, "selection": ids}, 200)
			decoded, err := wsconfigservice.DecodeTransferBundle(bundle)
			if err != nil || len(decoded.Records) != len(ids) {
				t.Fatalf("export = %+v %v", decoded, err)
			}
			for _, r := range decoded.Records {
				if r.Scope != scope {
					t.Fatalf("export included unselected source scope: %+v", r)
				}
			}

			target, targetOpts := transferHTTPFixture(t)
			transferHTTPSeed(t, targetOpts, scope, `{"schema_version":1,"overrides":{"workflow.profile.codex":"keep-unchecked","preference.keep":"keep-absent"},"agents":{"model_aliases":{"medium":{"codex":{"backend":"codex","model":"keep-tier"}}}},"future":{"untouched":true}}`)
			before := transferHTTPBytes(t, targetOpts, scope)
			preview := transferHTTPPreview(t, target, scope, bundle)
			if len(preview.Rows) != 5 {
				t.Fatalf("preview lost rows: %+v", preview)
			}
			if !bytes.Equal(before, transferHTTPBytes(t, targetOpts, scope)) {
				t.Fatal("preview wrote config")
			}
			selection := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == profileID })
			transferHTTPCall(t, target, "apply", map[string]any{"scope": scope, "bundle": bundle, "selection": selection, "revision": preview.Revision}, 200)
			cfg, _, err := wsconfig.ReadStoredConfig(targetOpts, scope)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Overrides["workflow.lang"] != "ja" || cfg.Overrides["workflow.profile.codex"] != "keep-unchecked" || cfg.Overrides["preference.keep"] != "keep-absent" {
				t.Fatalf("selected/unchecked/absent values = %+v", cfg.Overrides)
			}
			if cfg.Agents.Tiers["small"].Model != "raw-small" || cfg.Agents.ModelAliases["large"]["codex"].Model != "raw-alias" || cfg.Agents.ModelAliases["medium"]["codex"].Model != "keep-tier" {
				t.Fatalf("raw tier selectors = %+v", cfg.Agents)
			}
			var routing map[string]any
			if err := json.Unmarshal(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], &routing); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"nodes": map[string]any{"mine": map[string]any{"*": "codex.*", "large": "large"}}}
			if !reflect.DeepEqual(routing, want) {
				t.Fatalf("raw relative targets rewritten: %s", cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting])
			}
			if !bytes.Contains(transferHTTPBytes(t, targetOpts, scope), []byte(`"untouched": true`)) {
				t.Fatal("unknown config member lost")
			}
			// A renewed no-op apply retains exact target bytes and revision.
			next := transferHTTPPreview(t, target, scope, bundle)
			before = transferHTTPBytes(t, targetOpts, scope)
			transferHTTPCall(t, target, "apply", map[string]any{"scope": scope, "bundle": bundle, "selection": selection, "revision": next.Revision}, 200)
			if !bytes.Equal(before, transferHTTPBytes(t, targetOpts, scope)) {
				t.Fatal("no-op apply rewrote config")
			}
		})
	}
}

func TestConfigTransferHTTPNoInheritedRecords(t *testing.T) {
	d, opts := transferHTTPFixture(t)
	transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"overrides":{"workflow.lang":"ko"}}`)
	got := settingsRequest(t, d, http.MethodGet, "/api/config/transfer/catalog?scope=project&target="+transferHTTPWorkspace(t, d), "", "")
	if got.Code != 200 {
		t.Fatalf("catalog = %d %s", got.Code, got.Body)
	}
	var catalog wsconfigservice.TransferPreview
	if err := json.Unmarshal(got.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Rows) != 1 || catalog.Rows[0].Scope != wsconfig.ScopeGlobal || catalog.Rows[0].Key != "workflow.lang" {
		t.Fatalf("effective/default/inherited records synthesized: %+v", catalog)
	}
	bundle := transferHTTPCall(t, d, "export", map[string]any{"scope": "project", "selection": []string{}}, 200)
	decoded, err := wsconfigservice.DecodeTransferBundle(bundle)
	if err != nil || len(decoded.Records) != 0 {
		t.Fatalf("empty selection exported inherited records: %+v %v", decoded, err)
	}
}

func TestConfigTransferHTTPRejectsWithoutMutation(t *testing.T) {
	d, opts := transferHTTPFixture(t)
	transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"overrides":{"workflow.lang":"en","preference.keep":"preserve"}}`)
	good := transferHTTPRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
	conflicting := transferHTTPRecord(wsconfig.ScopeProject, "workflow.lang", `"ja"`, nil)
	for _, tc := range []struct {
		name      string
		records   []wsconfigservice.TransferRecord
		selection []string
	}{
		{"conflicting-source-scopes", []wsconfigservice.TransferRecord{good, conflicting}, []string{good.ID, conflicting.ID}},
		{"unknown-record-id", []wsconfigservice.TransferRecord{good}, []string{"forged"}},
		{"duplicate-selection", []wsconfigservice.TransferRecord{good}, []string{good.ID, good.ID}},
		{"empty-selection", []wsconfigservice.TransferRecord{good}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle := transferHTTPZip(t, tc.records...)
			preview := transferHTTPPreview(t, d, wsconfig.ScopeGlobal, bundle)
			before := transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)
			transferHTTPCall(t, d, "apply", map[string]any{"scope": "global", "bundle": bundle, "selection": tc.selection, "revision": preview.Revision}, 400)
			if !bytes.Equal(before, transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)) {
				t.Fatal("rejected request wrote config")
			}
		})
	}
	bundle := transferHTTPZip(t, good)
	preview := transferHTTPPreview(t, d, wsconfig.ScopeGlobal, bundle)
	before := transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)
	for _, tc := range []struct {
		action string
		body   map[string]any
	}{
		{"apply", map[string]any{"scope": "global", "selection": []string{good.ID}, "revision": preview.Revision}},
		{"apply", map[string]any{"scope": "global", "token": preview.Revision, "selection": []string{good.ID}}},
		{"apply", map[string]any{"scope": "global", "bundle": bundle, "selection": []string{good.ID}}},
		{"preview", map[string]any{"scope": "global", "bundle": []byte("invalid ZIP")}},
		{"apply", map[string]any{"scope": "global", "bundle": []byte("invalid ZIP"), "selection": []string{good.ID}, "revision": preview.Revision}},
	} {
		want := 400
		if tc.action == "apply" && tc.body["bundle"] != nil && tc.body["revision"] == nil {
			want = 409
		}
		transferHTTPCall(t, d, tc.action, tc.body, want)
		if !bytes.Equal(before, transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)) {
			t.Fatal("malformed/stateless request wrote config")
		}
	}
	transferHTTPCall(t, d, "apply", map[string]any{"scope": "global", "bundle": bundle, "selection": []string{good.ID}, "revision": preview.Revision}, 200)
	// A successful apply does not leave a reusable preview token/revision.
	transferHTTPCall(t, d, "apply", map[string]any{"scope": "global", "bundle": bundle, "selection": []string{good.ID}, "revision": preview.Revision}, 409)
}

func TestConfigTransferHTTPStaleScalarAndRouting(t *testing.T) {
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		for _, writer := range []string{"scalar", "routing"} {
			t.Run(string(scope)+"/"+writer, func(t *testing.T) {
				d, opts := transferHTTPFixture(t)
				transferHTTPSeed(t, opts, scope, `{"overrides":{"workflow.lang":"en"}}`)
				r := transferHTTPRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
				bundle := transferHTTPZip(t, r)
				preview := transferHTTPPreview(t, d, scope, bundle)
				_, err := wsconfig.UpdateStoredConfigIf(opts, scope, preview.Revision, func(cfg *wsconfig.Config) error {
					if writer == "scalar" {
						wsconfig.SetStoredOverride(cfg, "preference.other", "concurrent")
					} else {
						cfg.StructuredOverrides = map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"nodes":{"other":{"*":"claude.*"}}}`)}
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				before := transferHTTPBytes(t, opts, scope)
				raw := transferHTTPCall(t, d, "apply", map[string]any{"scope": scope, "bundle": bundle, "selection": []string{r.ID}, "revision": preview.Revision}, 409)
				if !bytes.Contains(raw, []byte("stale_revision")) || !bytes.Equal(before, transferHTTPBytes(t, opts, scope)) {
					t.Fatalf("stale apply = %s", raw)
				}
			})
		}
	}
}

func TestConfigTransferHTTPAccessAndTargets(t *testing.T) {
	d, opts := transferHTTPFixture(t)
	transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"overrides":{"workflow.lang":"en"}}`)
	before := transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"catalog", "export", "preview", "apply"} {
		method := http.MethodPost
		path := "/api/config/transfer/" + action
		if action == "catalog" {
			method = http.MethodGet
			path += "?scope=global"
		}
		r := authRequest(method, path, `{"scope":"global"}`)
		if got := authServe(d, r); got.Code != 401 {
			t.Errorf("unauthenticated %s = %d %s", action, got.Code, got.Body)
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		r = authRequest(method, path+sep+"token="+url.QueryEscape(token), `{"scope":"global"}`)
		r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
		if got := authServe(d, r); got.Code != 403 {
			t.Errorf("LAN %s = %d %s", action, got.Code, got.Body)
		}
		if action != "catalog" {
			for _, origin := range []string{"", "http://evil.example"} {
				if got := settingsRequest(t, d, method, path, `{"scope":"global"}`, origin); got.Code != 403 {
					t.Errorf("%s origin %q = %d %s", action, origin, got.Code, got.Body)
				}
			}
		}
		wrong := http.MethodGet
		if action == "catalog" {
			wrong = http.MethodPost
		}
		if got := settingsRequest(t, d, wrong, path, "", transferOwnOrigin); got.Code != 405 {
			t.Errorf("%s wrong method = %d", action, got.Code)
		}
	}
	for _, tc := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"scope": "repo"}, 409},
		{map[string]any{"scope": "global", "target": "/tmp/forged-config.json"}, 400},
		{map[string]any{"scope": "project", "target": "unknown-workspace"}, 404},
		{map[string]any{"scope": "global", "context": map[string]string{"worktree": "unknown"}}, 400},
	} {
		transferHTTPCall(t, d, "export", tc.body, tc.want)
	}
	if !bytes.Equal(before, transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)) {
		t.Fatal("access refusal changed config")
	}
}

func transferHTTPWorkspace(t *testing.T, d *Daemon) string {
	t.Helper()
	workspaces, _, _ := d.settingsTargets()
	if len(workspaces) != 1 {
		t.Fatalf("fixture needs one explicitly selected workspace: %v", workspaces)
	}
	for target := range workspaces {
		return target
	}
	return ""
}

func transferHTTPContextQuery(t *testing.T, d *Daemon, scope wsconfig.Scope) string {
	t.Helper()
	if scope == wsconfig.ScopeProject {
		return "&target=" + transferHTTPWorkspace(t, d)
	}
	return ""
}
