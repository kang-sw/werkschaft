package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestConfigTransferHTTPCloneIsolationAndNoLegacyCopy(t *testing.T) {
	d, optsA := transferHTTPFixture(t)
	optsB := d.config.Options
	optsB.ProjectRoot = settingsTestWorkspace(t, d)
	targetA, targetB := settingsID("workspace", optsA.ProjectRoot), settingsID("workspace", optsB.ProjectRoot)
	transferHTTPSeed(t, optsA, wsconfig.ScopeProject, `{"schema_version":1,"overrides":{"workflow.lang":"ko"},"legacy_copy":{"source":"source-a","copied_at":"2026-12-04T00:00:00Z"}}`)
	transferHTTPSeed(t, optsB, wsconfig.ScopeProject, `{"schema_version":1,"overrides":{"workflow.lang":"ja"},"legacy_copy":{"source":"source-b","copied_at":"2026-12-04T01:00:00Z"}}`)
	got := settingsRequest(t, d, http.MethodGet, "/api/config/transfer/catalog?scope=project&target="+targetA, "", "")
	var catalog wsconfigservice.TransferPreview
	if err := json.Unmarshal(got.Body.Bytes(), &catalog); err != nil || got.Code != 200 || len(catalog.Rows) != 1 || string(catalog.Rows[0].Value) != `"ko"` {
		t.Fatalf("clone A catalog = %d %s, %v", got.Code, got.Body, err)
	}
	bundle := transferHTTPCall(t, d, "export", map[string]any{"scope": "project", "target": targetA, "selection": []string{catalog.Rows[0].ID}}, 200)
	decoded, err := wsconfigservice.DecodeTransferBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(decoded)
	if len(decoded.Records) != 1 || bytes.Contains(raw, []byte("legacy_copy")) || bytes.Contains(raw, []byte("source-a")) {
		t.Fatalf("provenance exported: %s", raw)
	}
	beforeA := transferHTTPBytes(t, optsA, wsconfig.ScopeProject)
	var preview wsconfigservice.TransferPreview
	raw = transferHTTPCall(t, d, "preview", map[string]any{"scope": "project", "target": targetB, "bundle": bundle}, 200)
	if err := json.Unmarshal(raw, &preview); err != nil || len(preview.Rows) != 1 || string(preview.Rows[0].Current) != `"ja"` {
		t.Fatalf("clone B preview = %s %v", raw, err)
	}
	transferHTTPCall(t, d, "apply", map[string]any{"scope": "project", "target": targetB, "bundle": bundle, "selection": []string{decoded.Records[0].ID}, "revision": preview.Revision}, 200)
	cfg, _, err := wsconfig.ReadStoredConfig(optsB, wsconfig.ScopeProject)
	if err != nil || cfg.Overrides["workflow.lang"] != "ko" || cfg.LegacyCopy == nil || cfg.LegacyCopy.Source != "source-b" {
		t.Fatalf("clone B import overwrote provenance: %+v %v", cfg, err)
	}
	if !bytes.Equal(beforeA, transferHTTPBytes(t, optsA, wsconfig.ScopeProject)) {
		t.Fatal("clone B import changed clone A")
	}
	forged := transferHTTPRecord(wsconfig.ScopeProject, "legacy_copy", `{"source":"forged","copied_at":"forged"}`, nil)
	forgedBundle := transferHTTPZip(t, forged)
	raw = transferHTTPCall(t, d, "preview", map[string]any{"scope": "project", "target": targetB, "bundle": forgedBundle}, 200)
	if err := json.Unmarshal(raw, &preview); err != nil || len(preview.Rows) != 1 || preview.Rows[0].Applicable || strings.Contains(string(raw), "forged") {
		t.Fatalf("forged marker preview = %s %v", raw, err)
	}
	beforeB := transferHTTPBytes(t, optsB, wsconfig.ScopeProject)
	transferHTTPCall(t, d, "apply", map[string]any{"scope": "project", "target": targetB, "bundle": forgedBundle, "selection": []string{forged.ID}, "revision": preview.Revision}, 400)
	if !bytes.Equal(beforeB, transferHTTPBytes(t, optsB, wsconfig.ScopeProject)) {
		t.Fatal("forged provenance changed the target")
	}
	// Global source inspection has a project layer only when context names it.
	for _, query := range []struct{ suffix, value string }{
		{"", ""},
		{"&worktree=" + settingsID("worktree", optsA.ProjectRoot), `"ko"`},
	} {
		got := settingsRequest(t, d, http.MethodGet, "/api/config/transfer/catalog?scope=global"+query.suffix, "", "")
		var rows wsconfigservice.TransferPreview
		if err := json.Unmarshal(got.Body.Bytes(), &rows); err != nil || got.Code != 200 {
			t.Fatalf("global transfer context = %d %s", got.Code, got.Body)
		}
		if query.value == "" && len(rows.Rows) != 0 || query.value != "" && (len(rows.Rows) != 1 || string(rows.Rows[0].Value) != query.value) {
			t.Fatalf("wrong project layer for global context: %+v", rows.Rows)
		}
	}
}
