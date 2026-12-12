package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

const instructionKey = wsconfig.HarnessInstructionsPrefix + "codex"

func instructionSettingsFixture(t *testing.T) (*Daemon, *reloadAgents) {
	t.Helper()
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{wsconfigservice.HarnessInstructionsRule("codex")})
	if err != nil {
		t.Fatal(err)
	}
	d.config.Catalog = catalog
	agents := &reloadAgents{}
	d.agents = agents
	return d, agents
}

func TestSettingsHarnessInstructionsEdits(t *testing.T) {
	d, agents := instructionSettingsFixture(t)
	if !IsDaemonGlobalConfigKey(instructionKey) {
		t.Fatal("missing global invalidation")
	}
	seed := wsconfig.DefaultHarnessInstructions("codex").Text
	if seed == nil {
		t.Fatal("missing Codex seed")
	}
	for i, tc := range []struct{ action, fields, selected string }{
		{"set", `"value":{"text":"custom","models":{"vendor/m.1":{"text":"one"},"m2":{"text":"two"}}}`,
			`{"text":"custom","models":{"vendor/m.1":{"text":"one"},"m2":{"text":"two"}}}`},
		{"set", `"value":{"disabled":true,"models":{"m2":{"disabled":true}}}`,
			`{"text":"custom","disabled":true,"models":{"vendor/m.1":{"text":"one"},"m2":{"text":"two","disabled":true}}}`},
		{"reset", `"selectors":{"model":"vendor/m.1"}`,
			`{"text":"custom","disabled":true,"models":{"m2":{"text":"two","disabled":true}}}`},
		{"reset", `"selectors":{}`, `{"models":{"m2":{"text":"two","disabled":true}}}`},
		{"reset", `"selectors":{"model":"m2"}`, `null`},
	} {
		body := fmt.Sprintf(`{"key":%q,"scope":"global",%s}`, instructionKey, tc.fields)
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+tc.action, body, transferOwnOrigin)
		var result configResult
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &result) != nil || len(result.Warnings) != 0 || agents.reloads != i+1 {
			t.Fatalf("%s = %d %s, reloads %d", body, got.Code, got.Body, agents.reloads)
		}
		e := result.Entry
		if e.Key != instructionKey || e.Selectors == nil || len(e.Selectors) != 0 || !e.Editable || e.Type != "object" ||
			!reflect.DeepEqual(result.Affected, []wsconfigservice.Entry{e}) {
			t.Fatalf("unexpected edited and affected rows: %s", got.Body)
		}
		var explicit map[string]any
		if err := json.Unmarshal([]byte(tc.selected), &explicit); err != nil {
			t.Fatal(err)
		}
		effective := map[string]any{"text": *seed}
		for k, v := range explicit {
			effective[k] = v
		}
		if !reflect.DeepEqual(e.Default, map[string]any{"text": *seed}) || !reflect.DeepEqual(e.Value, effective) {
			t.Fatalf("effective value for %s = %s", body, got.Body)
		}
		var global wsconfigservice.Layer
		for _, layer := range e.Layers {
			if layer.Scope == wsconfig.ScopeGlobal {
				global = layer
			}
		}
		if global.Present == nil || *global.Present != (explicit != nil) || (explicit == nil && global.Selected != nil) ||
			(explicit != nil && !reflect.DeepEqual(global.Selected, explicit)) {
			t.Fatalf("global layer = %+v, want %s", global, tc.selected)
		}
	}
}

func TestSettingsHarnessInstructionsInvalidRequests(t *testing.T) {
	d, agents := instructionSettingsFixture(t)
	const prefix = `{"scope":"global","key":"` + instructionKey + `",`
	for _, tc := range []struct{ action, fields string }{
		{"set", `"value":{"models":{"m":{"text":"first"},"m":{"disabled":true}}}`},
		{"set", `"value":{"text":"first","text":"last"}`},
		{"set", `"value":{"models":{"invalid id":{"text":"added"}}}`},
		{"set", `"selectors":{"model":"m"},"value":{"text":"wrong level"}`},
		{"set", `"selectors":{"harness":"codex"},"value":{"text":"wrong bucket"}`},
		{"reset", `"selectors":{"model":"invalid id"}`},
		{"reset", `"selectors":{"model":""}`},
		{"reset", `"selectors":{"model":"m","tier":"small"}`},
		{"reset", `"selectors":{"harness":"codex"}`},
		{"reset", `"value":null`},
	} {
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+tc.action, prefix+tc.fields+"}", transferOwnOrigin)
		if got.Code != 400 || !strings.Contains(got.Body.String(), "invalid_request") {
			t.Errorf("%s = %d %s", tc.fields, got.Code, got.Body)
		}
	}
	if _, err := os.Stat(d.config.Options.ConfigHome); !os.IsNotExist(err) || agents.reloads != 0 {
		t.Fatalf("invalid requests touched storage or reloaded: %v, %d", err, agents.reloads)
	}
}

func TestSettingsHarnessInstructionsTransfer(t *testing.T) {
	d, agents := instructionSettingsFixture(t)
	opts := d.config.Options
	opts.ProjectRoot = settingsTestWorkspace(t, d)
	transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"structured_overrides":{"agent.harness_instructions.codex":{"models":{"m":{"text":"before"},"other":{"text":"sibling"}}}}}`)
	record := transferHTTPRecord(wsconfig.ScopeGlobal, instructionKey, `{"models":{"m":{"disabled":true}}}`, nil)
	bundle := transferHTTPZip(t, record)
	apply := func(scope wsconfig.Scope, status int) {
		t.Helper()
		preview := transferHTTPPreview(t, d, scope, bundle)
		if len(preview.Rows) != 1 || preview.Rows[0].Applicable != (scope == wsconfig.ScopeGlobal) {
			t.Fatalf("preview = %+v", preview)
		}
		transferHTTPCall(t, d, "apply", map[string]any{"scope": scope, "revision": preview.Revision, "bundle": bundle, "selection": []string{record.ID}}, status)
	}
	apply(wsconfig.ScopeProject, 400)
	if _, err := os.Stat(mustProjectConfigPath(t, opts)); !os.IsNotExist(err) || agents.reloads != 0 {
		t.Fatalf("project import touched storage or reloaded: %v, %d", err, agents.reloads)
	}
	apply(wsconfig.ScopeGlobal, 200)
	apply(wsconfig.ScopeGlobal, 200)
	if agents.reloads != 1 {
		t.Fatalf("changed and unchanged imports produced %d reloads", agents.reloads)
	}
	raw := transferHTTPCall(t, d, "export", map[string]any{"scope": "global", "selection": []string{record.ID}}, 200)
	exported, err := wsconfigservice.DecodeTransferBundle(raw)
	if err != nil || len(exported.Records) != 1 {
		t.Fatalf("export = %+v, %v", exported, err)
	}
	edit, err := wsconfig.ParseHarnessInstructions(exported.Records[0].Value)
	model := edit.Models["m"]
	sibling := edit.Models["other"]
	if err != nil || edit.Text != nil || model.Disabled == nil || !*model.Disabled || model.Text == nil || *model.Text != "before" || sibling.Text == nil || *sibling.Text != "sibling" {
		t.Fatalf("exported edit = %s, %v", exported.Records[0].Value, err)
	}
}

// Add uses the same set route as editing a level. Exercise all four forms
// against real targets so an unavailable target cannot mask scope validation.
func TestSettingsHarnessInstructionsReadOnly(t *testing.T) {
	d, agents := instructionSettingsFixture(t)
	opts := d.config.Options
	root := settingsTestWorkspace(t, d)
	opts.ProjectRoot, opts.RepoRoot = root, root
	d.index.opts.Source = newFakeSource()
	d.index.opts.Now = func() time.Time { return testNow }
	t.Cleanup(d.index.Close)
	const session = "livesession"
	register(t, d.dir, session, root, testNow)
	d.index.Refresh()
	d.config.Session = func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{Effective: map[string]string{instructionKey: "session"}}, nil, "session", true
	}
	d.beforeConfigWrite = func(key string) { t.Fatalf("unexpected write for %s", key) }
	worktree := settingsID("worktree", root)
	transferHTTPSeed(t, opts, wsconfig.ScopeGlobal, `{"structured_overrides":{"agent.harness_instructions.codex":{"text":"global","models":{"m":{"text":"one"}}}}}`)
	before := transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)
	operations := []wsconfigservice.Operation{
		{Key: instructionKey, Action: "set", Value: json.RawMessage(`{"text":"edit"}`)},
		{Key: instructionKey, Action: "set", Value: json.RawMessage(`{"models":{"new":{"text":"add"}}}`)},
		{Key: instructionKey, Action: "reset"},
		{Key: instructionKey, Action: "reset", Selectors: map[string]string{"model": "m"}},
	}
	refuse := func(path string, body any, origin string, failure configError) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		got := settingsRequest(t, d, http.MethodPost, "/api/config/"+path, string(raw), origin)
		if got.Code != failure.status || !strings.Contains(got.Body.String(), failure.code) {
			t.Errorf("%s %s = %d %s", path, raw, got.Code, got.Body)
		}
	}
	bodyFor := func(sel configSelection, op wsconfigservice.Operation) any {
		// Omit value completely on reset, as required by the wire contract.
		return struct {
			configSelection
			Key       string            `json:"key"`
			Selectors map[string]string `json:"selectors"`
			Value     any               `json:"value,omitempty"`
		}{sel, op.Key, op.Selectors, op.Value}
	}
	for _, sel := range []configSelection{
		{Scope: wsconfig.ScopeBuiltin},
		settingsProjectSelection(root),
		{Scope: wsconfig.ScopeRepo, Target: worktree, Context: configContext{Worktree: worktree}},
		{Scope: wsconfig.ScopeSession, Target: session, Context: configContext{Worktree: worktree, Session: session}},
	} {
		query := fmt.Sprintf("?scope=%s&target=%s&worktree=%s&session=%s", sel.Scope, sel.Target, sel.Context.Worktree, sel.Context.Session)
		got := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot"+query, "", "")
		var snap configSnapshot
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &snap) != nil {
			t.Fatalf("%s = %d %s", query, got.Code, got.Body)
		}
		found := false
		for _, e := range snap.Entries {
			if e.Key == instructionKey {
				value, ok := e.Value.(map[string]any)
				found = ok && !e.Editable && e.SourceScope == wsconfig.ScopeGlobal && value["text"] == "global"
			}
		}
		if !found {
			t.Fatalf("%s missing read-only global value: %s", query, got.Body)
		}
		for _, op := range operations {
			refuse(op.Action, bodyFor(sel, op), transferOwnOrigin, configUnsupported)
		}
	}
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range operations {
		refuse("proposal", configProposalRequest{Target: worktree, Operations: []wsconfigservice.Operation{op}}, transferOwnOrigin, badConfigRequest)
		body := bodyFor(configSelection{Scope: wsconfig.ScopeGlobal}, op)
		for _, origin := range []string{"", "http://foreign.example"} {
			refuse(op.Action, body, origin, configForbidden)
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := authRequest(http.MethodPost, "/api/config/"+op.Action+"?token="+url.QueryEscape(token), string(raw))
		r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:12345"
		r.Header.Set("Origin", "http://"+r.Host)
		if got := authServe(d, r); got.Code != http.StatusForbidden {
			t.Errorf("LAN %s = %d %s", raw, got.Code, got.Body)
		}
	}
	repo, _ := wsconfig.RepoPath(opts)
	for _, path := range []string{repo, mustProjectConfigPath(t, opts)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("read-only requests touched %s: %v", path, err)
		}
	}
	if !bytes.Equal(before, transferHTTPBytes(t, opts, wsconfig.ScopeGlobal)) || agents.reloads != 0 {
		t.Fatal("read-only requests changed global settings or reloaded")
	}
}
