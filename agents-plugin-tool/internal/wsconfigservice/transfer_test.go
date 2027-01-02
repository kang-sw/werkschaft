package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func transferCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := NewCatalog([]Rule{
		{Key: "workflow.lang", Normalize: func(v string) (string, error) {
			if v != "en" && v != "ko" {
				return "", ErrInvalid
			}
			return v, nil
		}},
		{Key: "workflow.profile", Harnesses: []string{"codex", "*"}},
		{Key: "agent.tier_aliases", GlobalOnly: true},
		{Key: "agents.tier", Harnesses: []string{"codex", "default", "werk"}},
		{Key: wsconfig.ItemAgentTierRouting, Structured: true, Editable: true, ProjectStored: true, GlobalOnly: true, CheckObject: func(opts wsconfig.Options, scope wsconfig.Scope, raw json.RawMessage, current wsconfig.Config) error {
			if scope != wsconfig.ScopeProject {
				return nil
			}
			routing, err := wsconfig.ParseTierRouting(raw)
			if err != nil {
				return err
			}
			return wsconfig.CheckProjectTierRoutingWrite(opts, routing, nil, []string{"codex", "claude", "werk", "agy", "pi-rpc"}, current)
		}, NormalizeObject: func(v any, scope wsconfig.Scope) (json.RawMessage, error) {
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			routing, err := wsconfig.ParseTierRouting(raw)
			if err != nil {
				return nil, err
			}
			if err := wsconfig.ValidateTierRoutingScope(routing, scope); err != nil {
				return nil, err
			}
			return raw, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func transferRecord(scope wsconfig.Scope, key, value string, selectors map[string]string) TransferRecord {
	r := TransferRecord{Scope: scope, Key: key, Value: json.RawMessage(value), Selectors: selectors}
	r.ID = TransferRecordID(r)
	return r
}

func saveTransferConfig(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, cfg wsconfig.Config) {
	t.Helper()
	_, rev, err := wsconfig.ReadStoredConfig(opts, scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsconfig.UpdateStoredConfigIf(opts, scope, rev, func(current *wsconfig.Config) error { *current = cfg; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestTransferRawSelectiveRoundTrip(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	rawRouting := json.RawMessage(`{ "nodes": { "worker": { "*": "codex.*" } } }`)
	source := wsconfig.Config{Overrides: map[string]string{"workflow.lang": "ko", "workflow.profile.codex": "direct", "agent.werk_endpoints": `{"never":"SECRET"}`, "unknown.key": "SECRET"},
		StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: rawRouting},
		Agents:              wsconfig.AgentsConfig{Tiers: map[string]wsconfig.AgentTier{"small": {Model: "raw-legacy"}}, ModelAliases: map[string]map[string]wsconfig.AgentTier{"large": {"codex": {Model: "raw-model"}}}}}
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, source)
	stored, _, _ := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	rawRouting = stored.StructuredOverrides[wsconfig.ItemAgentTierRouting]
	bundle, err := c.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Records) != 5 {
		t.Fatalf("raw records=%+v", bundle.Records)
	}
	for _, r := range bundle.Records {
		if strings.Contains(string(r.Value), "SECRET") {
			t.Fatal("secret leaked")
		}
	}
	var selection []string
	for _, r := range bundle.Records {
		if r.Key != "workflow.profile" {
			selection = append(selection, r.ID)
		}
	}
	zipData, err := c.ExportTransfer(opts, selection)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeTransferBundle(zipData)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range decoded.Records {
		if r.Key == wsconfig.ItemAgentTierRouting && !bytes.Equal(r.Value, rawRouting) {
			t.Fatalf("raw routing changed: %s", r.Value)
		}
	}
	destination := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	saveTransferConfig(t, destination, wsconfig.ScopeGlobal, wsconfig.Config{Overrides: map[string]string{"workflow.lang": "en", "workflow.profile.codex": "preserve"}})
	preview, err := c.PreviewTransfer(destination, wsconfig.ScopeGlobal, decoded)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ApplyTransfer(destination, wsconfig.ScopeGlobal, decoded, selection, preview.Revision)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := wsconfig.ReadStoredConfig(destination, wsconfig.ScopeGlobal)
	if cfg.Overrides["workflow.lang"] != "ko" || cfg.Overrides["workflow.profile.codex"] != "preserve" || cfg.Agents.Tiers["small"].Model != "raw-legacy" || cfg.Agents.ModelAliases["large"]["codex"].Model != "raw-model" {
		t.Fatalf("wrong result: %+v", cfg)
	}
	// A repeated no-op preserves config bytes and revision.
	path, _ := wsconfig.GlobalPath(destination)
	before, _ := os.ReadFile(path)
	preview, _ = c.PreviewTransfer(destination, wsconfig.ScopeGlobal, decoded)
	next, err := c.ApplyTransfer(destination, wsconfig.ScopeGlobal, decoded, selection, preview.Revision)
	after, _ := os.ReadFile(path)
	if err != nil || next != preview.Revision || !bytes.Equal(before, after) {
		t.Fatalf("no-op: %v", err)
	}
}

func TestTransferPreviewSecurityAndAtomicFailure(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	saveTransferConfig(t, opts, wsconfig.ScopeProject, wsconfig.Config{Overrides: map[string]string{"workflow.lang": "en"}})
	cases := []struct {
		key, value, status string
		selectors          map[string]string
	}{
		{"agent.werk_endpoints", `"SECRET"`, "excluded", nil},
		{"unknown.key", `"SECRET"`, "unknown_key", nil},
		{"workflow.lang", `"{\"api_key\":\"SECRET\"}"`, "unsafe_value", nil},
		{"workflow.lang", `"/Users/person/secret"`, "unsafe_value", nil},
		{"agent.tier_aliases", `"{}"`, "global_only", nil},
		{wsconfig.ItemAgentTierRouting, `{"bundles":{"portable":{"slots":{"small":{"harness":"codex","model":"m"}}}}}`, "project_bundle", nil},
		{wsconfig.ItemAgentTierRouting, `{"nodes":{"worker":{"*":"absent:small"}}}`, "project_bundle", nil},
		{"agents.model_aliases", `{"backend":"werk","model":"m","provider":"local/missing"}`, "changed", map[string]string{"tier": "large", "harness": "werk"}},
		{"agents.model_aliases", `{"backend":"werk","model":"m","provider":"openrouter"}`, "changed", map[string]string{"tier": "large", "harness": "werk"}},
	}
	for _, test := range cases {
		t.Run(test.key+"/"+test.status+test.value, func(t *testing.T) {
			record := transferRecord(wsconfig.ScopeGlobal, test.key, test.value, test.selectors)
			bundle := TransferBundle{Records: []TransferRecord{record}}
			preview, err := c.PreviewTransfer(opts, wsconfig.ScopeProject, bundle)
			if err != nil {
				t.Fatal(err)
			}
			encodedPreview, _ := json.Marshal(preview)
			if bytes.Contains(encodedPreview, []byte("diagnostics\":null")) {
				t.Fatal("diagnostics must serialize as an array")
			}
			row := preview.Rows[0]
			if row.Status != test.status {
				t.Fatalf("row=%+v", row)
			}
			if test.status == "excluded" || test.status == "unknown_key" || test.status == "unsafe_value" {
				encoded, _ := json.Marshal(preview)
				if bytes.Contains(encoded, []byte("SECRET")) {
					t.Fatal("unsafe preview leaks source")
				}
			}
			if strings.Contains(test.value, "local/missing") && !slicesContains(row.Warnings, "missing_provider") {
				t.Fatal("missing local endpoint warning")
			}
			if strings.Contains(test.value, "openrouter") && slicesContains(row.Warnings, "missing_provider") {
				t.Fatal("built-in provider warned")
			}
			if test.status != "changed" {
				_, err = c.ApplyTransfer(opts, wsconfig.ScopeProject, bundle, []string{record.ID}, preview.Revision)
				if err == nil {
					t.Fatal("forged invalid selection accepted")
				}
			}
		})
	}
	good := transferRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
	bad := transferRecord(wsconfig.ScopeGlobal, "workflow.profile", `42`, map[string]string{"harness": "codex"})
	bundle := TransferBundle{Records: []TransferRecord{good, bad}}
	preview, _ := c.PreviewTransfer(opts, wsconfig.ScopeProject, bundle)
	_, err := c.ApplyTransfer(opts, wsconfig.ScopeProject, bundle, []string{good.ID, bad.ID}, preview.Revision)
	if err == nil {
		t.Fatal("late invalid batch accepted")
	}
	cfg, _, _ := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
	if cfg.Overrides["workflow.lang"] != "en" {
		t.Fatal("partial write")
	}
}

func slicesContains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func TestTransferConflictsAndBareStrip(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	a := transferRecord(wsconfig.ScopeGlobal, "workflow.lang", `"en"`, nil)
	b := transferRecord(wsconfig.ScopeProject, "workflow.lang", `"ko"`, nil)
	bundle := TransferBundle{Records: []TransferRecord{a, b}}
	preview, _ := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{a.ID, b.ID}, preview.Revision); err == nil {
		t.Fatal("conflicting source winner chosen")
	}
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{Overrides: map[string]string{"workflow.lang": "ko"}})
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: []TransferRecord{a}}, []string{a.ID}, preview.Revision); !errors.Is(err, wsconfig.ErrConfigStale) {
		t.Fatalf("stale scalar=%v", err)
	}
	route := transferRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{"bare":{"large":"codex.large"},"nodes":{"worker":{"*":"codex.*"}}}`, nil)
	bundle = TransferBundle{Records: []TransferRecord{route}}
	preview, _ = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
	if !slicesContains(preview.Rows[0].Warnings, "bare_stripped") || !preview.Rows[0].Applicable {
		t.Fatalf("bare preview=%+v", preview)
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{route.ID}, preview.Revision); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if bytes.Contains(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], []byte("bare")) || !bytes.Contains(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], []byte("codex.*")) {
		t.Fatal("bare strip lost routing")
	}
}

func TestTransferNestedRedactionScansDuplicateMembers(t *testing.T) {
	for _, key := range []string{"accesskey", "access_key", "privatekey", "private_key", "bearer_token", "auth_token", "id_token", "oauth_token", "api-key", "source_dir", "source.list"} {
		nested, _ := json.Marshal(map[string]string{key: "SECRET"})
		encoded, _ := json.Marshal(string(nested))
		for _, raw := range []json.RawMessage{nested, encoded} {
			if portableJSON(raw) {
				t.Errorf("unsafe credential member accepted: %s", key)
			}
		}
	}
	for _, raw := range []string{
		`{"safe":{"api_key":"hidden"},"safe":"visible"}`,
		`{"token":"hidden"}`,
		`"{\"token\":\"hidden\"}"`,
		`{"model":"m","model":"n"}`,
		`"C:\\Users\\person\\secret"`,
		`"run from /Users/person/private"`,
	} {
		if portableJSON(json.RawMessage(raw)) {
			t.Errorf("unsafe nested input accepted: %s", raw)
		}
	}
}

func TestTransferFileOperationMeasurements(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		saveTransferConfig(t, opts, scope, wsconfig.Config{Overrides: map[string]string{"workflow.lang": "en"}})
	}
	bundle, _ := c.StoredTransfer(opts)
	var selected []string
	for _, r := range bundle.Records {
		if r.Scope == wsconfig.ScopeGlobal {
			selected = append(selected, r.ID)
		}
	}
	measure := func(name string, action func() error) {
		t.Helper()
		before := wsstate.FileIOCounters()
		start := time.Now()
		if err := action(); err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		after := wsstate.FileIOCounters()
		delta := map[string]int64{}
		for key, value := range after {
			if strings.HasPrefix(key, "file_io_") && !strings.HasPrefix(key, "file_io_site:") && value != before[key] {
				delta[key] = value - before[key]
			}
		}
		t.Logf("%s: %v wrapper operations, %s (macOS; flock internal syscalls excluded)", name, delta, elapsed)
	}
	measure("export", func() error { _, err := c.ExportTransfer(opts, selected); return err })
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		record := transferRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
		input := TransferBundle{Records: []TransferRecord{record}}
		var preview TransferPreview
		measure("preview/"+string(scope), func() error { var err error; preview, err = c.PreviewTransfer(opts, scope, input); return err })
		measure("apply/"+string(scope), func() error {
			_, err := c.ApplyTransfer(opts, scope, input, []string{record.ID}, preview.Revision)
			return err
		})
		preview, _ = c.PreviewTransfer(opts, scope, input)
		measure("noop/"+string(scope), func() error {
			_, err := c.ApplyTransfer(opts, scope, input, []string{record.ID}, preview.Revision)
			return err
		})
	}
}

func TestTransferReviewRulesRoundTripAndTombstone(t *testing.T) {
	c, err := NewCatalog([]Rule{{
		Key:          wsconfig.ReviewRulePrefix + "*",
		Type:         "string",
		BuiltinSlots: map[string]string{wsconfig.ReviewRulePrefix + "default_posture": "builtin"},
		Normalize:    func(v string) (string, error) { return v, nil },
	}})
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	customKey := wsconfig.ReviewRulePrefix + "custom-slot"
	hiddenKey := wsconfig.ReviewRulePrefix + "default_posture"
	saveTransferConfig(t, opts, wsconfig.ScopeProject, wsconfig.Config{Overrides: map[string]string{
		customKey: "custom rule",
		hiddenKey: "",
	}})
	bundle, err := c.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Records) != 2 {
		t.Fatalf("records = %+v, want 2", bundle.Records)
	}
	var selection []string
	for _, r := range bundle.Records {
		selection = append(selection, r.ID)
	}
	zipData, err := c.ExportTransfer(opts, selection)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeTransferBundle(zipData)
	if err != nil {
		t.Fatal(err)
	}
	dest := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	preview, err := c.PreviewTransfer(dest, wsconfig.ScopeProject, decoded)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range preview.Rows {
		if !row.Applicable || row.Category != "workflow" || row.Status != "changed" {
			t.Fatalf("unexpected row = %+v", row)
		}
	}
	if _, err := c.ApplyTransfer(dest, wsconfig.ScopeProject, decoded, selection, preview.Revision); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(dest, wsconfig.ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := cfg.Overrides[hiddenKey]; !ok || v != "" {
		t.Fatalf("hiddenKey = %q (ok=%v), want empty tombstone", v, ok)
	}
	if cfg.Overrides[customKey] != "custom rule" {
		t.Fatalf("customKey = %q, want %q", cfg.Overrides[customKey], "custom rule")
	}
}
