package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wspackage"
)

func transferCatalogFixture(t *testing.T) (*wsconfigservice.Catalog, wsconfig.Options) {
	t.Helper()
	t.Setenv(wspackage.EnvDevCheckout, "")
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	return catalog, wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
}

func transferCatalogRecord(scope wsconfig.Scope, key, value string, selectors map[string]string) wsconfigservice.TransferRecord {
	r := wsconfigservice.TransferRecord{Scope: scope, Key: key, Value: json.RawMessage(value), Selectors: selectors}
	r.ID = wsconfigservice.TransferRecordID(r)
	return r
}

func transferCatalogBundle(t *testing.T, records ...wsconfigservice.TransferRecord) wsconfigservice.TransferBundle {
	t.Helper()
	raw, err := wsconfigservice.EncodeTransferBundle(wsconfigservice.TransferBundle{Records: records})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := wsconfigservice.DecodeTransferBundle(raw)
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func transferCatalogPreview(t *testing.T, catalog *wsconfigservice.Catalog, opts wsconfig.Options, scope wsconfig.Scope, bundle wsconfigservice.TransferBundle) wsconfigservice.TransferPreview {
	t.Helper()
	preview, err := catalog.PreviewTransfer(opts, scope, bundle)
	if err != nil {
		t.Fatal(err)
	}
	return preview
}

func transferCatalogBytes(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope) []byte {
	t.Helper()
	path, err := wsconfig.GlobalPath(opts)
	if scope == wsconfig.ScopeProject {
		path, err = wsconfig.Path(opts)
	}
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func transferCatalogSeed(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, raw string) {
	t.Helper()
	path, err := wsconfig.GlobalPath(opts)
	if scope == wsconfig.ScopeProject {
		path, err = wsconfig.Path(opts)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func transferCatalogApply(t *testing.T, catalog *wsconfigservice.Catalog, opts wsconfig.Options, scope wsconfig.Scope, bundle wsconfigservice.TransferBundle) {
	t.Helper()
	preview := transferCatalogPreview(t, catalog, opts, scope, bundle)
	var ids []string
	for _, row := range preview.Rows {
		if !row.Applicable {
			t.Fatalf("unusable row: %+v", row)
		}
		ids = append(ids, row.ID)
	}
	if _, err := catalog.ApplyTransfer(opts, scope, bundle, ids, preview.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestConfigTransferCatalogProjectGraphRules(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	// Seed a legacy project bundle to distinguish unchanged bundles from edits.
	transferCatalogSeed(t, opts, wsconfig.ScopeProject, `{"overrides":{"workflow.lang":"en"},"structured_overrides":{"agent.tier_routing":{"bundles":{"legacy":{"harness":"claude","model":"old"}}}}}`)
	for _, tc := range []struct{ name, value string }{
		{"new-bundle", `{"bundles":{"new":{"harness":"codex","model":"new"}}}`},
		{"modified-bundle", `{"bundles":{"legacy":{"harness":"claude","model":"changed"}}}`},
		{"new-multi-tier-bundle", `{"bundles":{"new":{"slots":{"small":{"harness":"codex","model":"small"},"large":{"harness":"claude","model":"large"}}}}}`},
		{"new-prefixed-multi-tier-bundle", `{"bundles":{"ws-pin-new":{"slots":{"small":{"harness":"codex","model":"small"}}}}}`},
		{"missing-global-bundle", `{"nodes":{"review":{"*":"shared:*"}}}`},
		{"unchanged-legacy-reference-missing-global", `{"bundles":{"legacy":{"harness":"claude","model":"old"}},"nodes":{"review":{"*":"legacy:*"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, tc.value, nil)
			scalar := transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
			bundle := transferCatalogBundle(t, scalar, r)
			preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, bundle)
			if len(preview.Rows) != 2 || preview.Rows[1].Applicable || preview.Rows[1].Status != "project_bundle" {
				t.Fatalf("project graph must be blocking in preview: %+v", preview.Rows)
			}
			before := transferCatalogBytes(t, opts, wsconfig.ScopeProject)
			if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeProject, bundle, []string{scalar.ID, r.ID}, preview.Revision); err == nil {
				t.Fatal("forged blocking graph selection accepted")
			}
			if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeProject)) {
				t.Fatal("late graph validation partially saved scalar")
			}
		})
	}
	// A project graph can retain an identical legacy bundle.
	legacy := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{"bundles":{"legacy":{"harness":"claude","model":"old"}}}`, nil)
	bundle := transferCatalogBundle(t, legacy)
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, bundle)
	if !preview.Rows[0].Applicable || preview.Rows[0].Status != "unchanged" {
		t.Fatalf("unchanged legacy bundle refused: %+v", preview.Rows)
	}
	transferCatalogApply(t, catalog, opts, wsconfig.ScopeProject, bundle)

	// Importing Global first makes the same Project reference applicable.
	global := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, `{"bundles":{"shared":{"slots":{"small":{"harness":"codex","model":"small"},"large":{"harness":"claude","model":"large"}}}}}`, nil)
	transferCatalogApply(t, catalog, opts, wsconfig.ScopeGlobal, transferCatalogBundle(t, global))
	project := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{"nodes":{"review":{"small":"shared:small","large":"shared:large"}}}`, nil)
	transferCatalogApply(t, catalog, opts, wsconfig.ScopeProject, transferCatalogBundle(t, project))
	routing, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
	if err != nil || routing.Routing.Nodes["review"]["small"] != "shared:small" {
		t.Fatalf("stored Project graph = %+v %v", routing, err)
	}

	// Existing Global reference protection applies to the full import batch.
	replacement := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, `{"nodes":{"review":{"*":"codex.*"}}}`, nil)
	bundle = transferCatalogBundle(t, replacement)
	preview = transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
	if preview.Rows[0].Applicable || preview.Rows[0].Status != "project_bundle" {
		t.Fatalf("Global deletion of referenced bundle selectable: %+v", preview.Rows)
	}
	before := transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)
	if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{replacement.ID}, preview.Revision); err == nil {
		t.Fatal("deleted referenced Global bundle")
	}
	if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) {
		t.Fatal("refused Global deletion wrote config")
	}
}

func TestConfigTransferCatalogGlobalOnlyAndForgedSelectors(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	transferCatalogSeed(t, opts, wsconfig.ScopeProject, `{"overrides":{"workflow.lang":"en"}}`)
	for _, r := range []wsconfigservice.TransferRecord{
		transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierAliases, `"{\"fast\":\"codex.small\"}"`, nil),
		transferCatalogRecord(wsconfig.ScopeGlobal, "dashboard.companion_level", `"off"`, nil),
	} {
		bundle := transferCatalogBundle(t, r)
		preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, bundle)
		if preview.Rows[0].Applicable || preview.Rows[0].Status != "global_only" {
			t.Fatalf("Global-only preview = %+v", preview.Rows)
		}
		before := transferCatalogBytes(t, opts, wsconfig.ScopeProject)
		if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeProject, bundle, []string{r.ID}, preview.Revision); err == nil {
			t.Fatalf("forged Global-only selection accepted: %s", r.Key)
		}
		if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeProject)) {
			t.Fatal("Global-only refusal wrote config")
		}
	}
	for _, r := range []wsconfigservice.TransferRecord{
		transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, map[string]string{"harness": "codex"}),
		transferCatalogRecord(wsconfig.ScopeGlobal, "agents.tier", `{"backend":"codex","model":"m"}`, map[string]string{"tier": "invalid"}),
		transferCatalogRecord(wsconfig.ScopeGlobal, "agents.model_aliases", `{"backend":"codex","model":"m"}`, map[string]string{"tier": "small", "harness": "unknown"}),
		transferCatalogRecord(wsconfig.ScopeGlobal, "agents.model_aliases", `{"backend":"claude","model":"m"}`, map[string]string{"tier": "small", "harness": "codex"}),
	} {
		scalar := transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
		bundle := transferCatalogBundle(t, scalar, r)
		preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, bundle)
		if preview.Rows[1].Applicable {
			t.Fatalf("forged selectors allowed: %+v", preview.Rows[1])
		}
		before := transferCatalogBytes(t, opts, wsconfig.ScopeProject)
		if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeProject, bundle, []string{scalar.ID, r.ID}, preview.Revision); err == nil {
			t.Fatalf("forged selector apply accepted: %+v", r)
		}
		if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeProject)) {
			t.Fatal("late selector failure partially saved scalar")
		}
	}
}

func TestConfigTransferCatalogProviderWarnings(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	for _, key := range []string{"agents.tier", "agents.model_aliases"} {
		for _, provider := range []string{"local/desk", "openai", wsconfig.WerkDefaultProvider} {
			t.Run(key+"/"+provider, func(t *testing.T) {
				selectors := map[string]string{"tier": "small"}
				if key == "agents.model_aliases" {
					selectors["harness"] = "werk"
				}
				value, _ := json.Marshal(wsconfig.AgentTier{Backend: "werk", Model: "qwen", Provider: provider})
				r := transferCatalogRecord(wsconfig.ScopeGlobal, key, string(value), selectors)
				bundle := transferCatalogBundle(t, r)
				preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, bundle)
				row := preview.Rows[0]
				wantWarning := wsconfig.IsLocalWerkProvider(provider)
				if !row.Applicable || slices.Contains(row.Warnings, "missing_provider") != wantWarning || len(row.Warnings) != map[bool]int{true: 1, false: 0}[wantWarning] {
					t.Fatalf("provider preview = %+v, want local-only warning %v", row, wantWarning)
				}
				transferCatalogApply(t, catalog, opts, wsconfig.ScopeProject, bundle)
				cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
				if err != nil {
					t.Fatal(err)
				}
				got := cfg.Agents.Tiers["small"]
				if key == "agents.model_aliases" {
					got = cfg.Agents.ModelAliases["small"]["werk"]
				}
				if got.Provider != provider {
					t.Fatalf("provider stripped: %+v", got)
				}
			})
		}
	}
	// Matching destination endpoint resolves local references without exporting it.
	transferCatalogSeed(t, opts, wsconfig.ScopeGlobal, `{"overrides":{"agent.werk_endpoints":"{\"desk\":{\"base_url\":\"http://localhost:8000/v1\",\"kind\":\"vllm\"}}"}}`)
	r := transferCatalogRecord(wsconfig.ScopeGlobal, "agents.model_aliases", `{"backend":"werk","model":"qwen","provider":"local/desk"}`, map[string]string{"tier": "large", "harness": "werk"})
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, transferCatalogBundle(t, r))
	if !preview.Rows[0].Applicable || len(preview.Rows[0].Warnings) != 0 {
		t.Fatalf("configured endpoint warned: %+v", preview.Rows)
	}
	raw, _ := json.Marshal(preview)
	if bytes.Contains(raw, []byte("localhost")) || bytes.Contains(raw, []byte("base_url")) {
		t.Fatalf("endpoint definition leaked: %s", raw)
	}
}

func TestConfigTransferCatalogBareStrippingAndRawTargets(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	value := `{"bare":{"large":"claude.*"},"nodes":{"mine":{"*":"codex.*","small":"review:*"}}}`
	r := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, value, nil)
	bundle := transferCatalogBundle(t, r)
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
	if !preview.Rows[0].Applicable || !slices.Equal(preview.Rows[0].Warnings, []string{"bare_stripped"}) {
		t.Fatalf("bare stripping = %+v", preview.Rows)
	}
	transferCatalogApply(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
	cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	var routing wsconfig.TierRouting
	if err := json.Unmarshal(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], &routing); err != nil {
		t.Fatal(err)
	}
	if len(routing.Bare) != 0 || routing.Nodes["mine"]["*"] != "codex.*" || routing.Nodes["mine"]["small"] != "review:*" {
		t.Fatalf("other raw targets changed: %+v", routing)
	}

	// Raw encodings are retained through the active parser whenever supported.
	for _, token := range []string{"@caller.*", "@lead.*"} {
		t.Run(token, func(t *testing.T) {
			value := `{"nodes":{"mine":{"*":"` + token + `"}}}`
			if _, err := wsconfig.ParseTierRouting(json.RawMessage(value)); err != nil {
				t.Skip("deferred: active routing grammar does not support @caller/@lead")
			}
			r := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, value, nil)
			transferCatalogApply(t, catalog, opts, wsconfig.ScopeGlobal, transferCatalogBundle(t, r))
			cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil || !bytes.Contains(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], []byte(token)) {
				t.Fatalf("raw target rewritten: %s %v", cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting], err)
			}
		})
	}
}

func TestConfigTransferCatalogExcludedAndUnknownNeverWritable(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	for _, tc := range []struct{ key, value, status string }{
		{"dashboard.voice_openrouter_shared_key", `"secret-marker"`, "excluded"},
		{"agent.werk_endpoints", `"{\"desk\":{\"base_url\":\"secret-marker\"}}"`, "excluded"},
		{"future.unknown", `"secret-marker"`, "unknown_key"},
		{"preference.unsafe", `"{\"api_key\":\"secret-marker\"}"`, "unsafe_value"},
		{"preference.portable", `"/Users/secret-marker/private"`, "unsafe_value"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			r := transferCatalogRecord(wsconfig.ScopeGlobal, tc.key, tc.value, nil)
			bundle := transferCatalogBundle(t, r)
			preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, bundle)
			raw, _ := json.Marshal(preview)
			if preview.Rows[0].Applicable || preview.Rows[0].Status != tc.status || bytes.Contains(raw, []byte("secret-marker")) {
				t.Fatalf("unsafe preview = %s", raw)
			}
			before := transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)
			if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{r.ID}, preview.Revision); err == nil {
				t.Fatal("unsafe-only apply succeeded")
			}
			if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) {
				t.Fatal("unsafe row persisted")
			}
		})
	}
}

// Releasing Global and Project writers together must yield exactly one valid
// serialization: remove the bundle first and refuse the new reference, or save
// the reference first and refuse bundle removal. Both succeeding is corruption.
func TestConfigTransferCatalogConcurrentProjectGlobalWriters(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	for i := 0; i < 12; i++ {
		transferCatalogSeed(t, opts, wsconfig.ScopeGlobal, `{"structured_overrides":{"agent.tier_routing":{"bundles":{"shared":{"harness":"codex","model":"m"}}}}}`)
		transferCatalogSeed(t, opts, wsconfig.ScopeProject, `{"overrides":{"preference.keep":"unchanged"}}`)
		global := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, `{"nodes":{"review":{"*":"codex.*"}}}`, nil)
		project := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{"nodes":{"review":{"*":"shared:*"}}}`, nil)
		gb, pb := transferCatalogBundle(t, global), transferCatalogBundle(t, project)
		gp := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeGlobal, gb)
		pp := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, pb)
		if !gp.Rows[0].Applicable || !pp.Rows[0].Applicable {
			t.Fatalf("initial graphs unusable: %+v %+v", gp.Rows, pp.Rows)
		}
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = catalog.ApplyTransfer(opts, wsconfig.ScopeGlobal, gb, []string{global.ID}, gp.Revision)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = catalog.ApplyTransfer(opts, wsconfig.ScopeProject, pb, []string{project.ID}, pp.Revision)
		}()
		close(start)
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("writers need one winner, got %v", errs)
		}
		g, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		p, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
		if err != nil {
			t.Fatal(err)
		}
		if p.Routing.Nodes["review"]["*"] == "shared:*" {
			if _, ok := g.Routing.Bundles["shared"]; !ok {
				t.Fatal("Project references deleted Global bundle")
			}
		}
		cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
		if err != nil || cfg.Overrides["preference.keep"] != "unchanged" {
			t.Fatalf("concurrent import lost unrelated Project value: %+v %v", cfg, err)
		}
	}
}

func TestConfigTransferCatalogConcurrentScalarWriters(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	r := transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)
	bundle := transferCatalogBundle(t, r)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		transferCatalogSeed(t, opts, scope, `{"overrides":{"workflow.lang":"en"}}`)
		preview := transferCatalogPreview(t, catalog, opts, scope, bundle)
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = catalog.ApplyTransfer(opts, scope, bundle, []string{r.ID}, preview.Revision)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = wsconfig.UpdateStoredConfigIf(opts, scope, preview.Revision, func(cfg *wsconfig.Config) error {
				wsconfig.SetStoredOverride(cfg, "preference.concurrent", "kept")
				return nil
			})
		}()
		close(start)
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("%s same-revision writers = %v", scope, errs)
		}
		for _, err := range errs {
			if err != nil && !errors.Is(err, wsconfig.ErrConfigStale) {
				t.Fatal(err)
			}
		}
		cfg, _, err := wsconfig.ReadStoredConfig(opts, scope)
		if err != nil {
			t.Fatal(err)
		}
		if errs[0] == nil && cfg.Overrides["workflow.lang"] != "ko" {
			t.Fatalf("winning import lost: %+v", cfg)
		}
		if errs[1] == nil && (cfg.Overrides["preference.concurrent"] != "kept" || cfg.Overrides["workflow.lang"] != "en") {
			t.Fatalf("stale import overwrote scalar writer: %+v", cfg)
		}
	}
}

// The registered rule adds the packaged roles and harnesses to the import
// check, so a stripped payload must still resolve through Global there.
func TestProjectTierPinTransferCatalog(t *testing.T) {
	catalog, opts := transferCatalogFixture(t)
	const shared = `"shared":{"slots":{"small":{"harness":"codex","model":"small"}}}`
	const nodes = `"nodes":{"review":{"*":"shared:*","large":"ws-pin-p"}}`
	const pin = `"ws-pin-p":{"harness":"claude","model":"p"}`
	transferCatalogSeed(t, opts, wsconfig.ScopeGlobal, `{"structured_overrides":{"agent.tier_routing":{"bundles":{`+shared+`}}}}`)
	transferCatalogSeed(t, opts, wsconfig.ScopeProject, `{"overrides":{"workflow.lang":"en"}}`)
	global := transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)

	fromGlobal := transferCatalogRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, `{`+nodes+`,"bundles":{`+shared+`,`+pin+`}}`, nil)
	fromProject := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{`+nodes+`,"bundles":{`+pin+`}}`, nil)
	other := transferCatalogRecord(wsconfig.ScopeProject, wsconfig.ItemAgentTierRouting, `{"bundles":{"ws-pin-p":{"harness":"claude","model":"other"}}}`, nil)
	scalar := transferCatalogRecord(wsconfig.ScopeGlobal, "workflow.lang", `"ko"`, nil)

	conflict := transferCatalogBundle(t, scalar, fromGlobal, other)
	preview := transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, conflict)
	before := transferCatalogBytes(t, opts, wsconfig.ScopeProject)
	if _, err := catalog.ApplyTransfer(opts, wsconfig.ScopeProject, conflict, []string{scalar.ID, fromGlobal.ID, other.ID}, preview.Revision); err == nil || err.Error() != "conflicting_sources" {
		t.Fatalf("differing prepared sources = %v", err)
	}
	if !bytes.Equal(before, transferCatalogBytes(t, opts, wsconfig.ScopeProject)) {
		t.Fatal("conflicting sources partially saved scalar")
	}

	both := transferCatalogBundle(t, fromGlobal, fromProject)
	preview = transferCatalogPreview(t, catalog, opts, wsconfig.ScopeProject, both)
	var want wsconfig.TierRouting
	for i, row := range preview.Rows {
		got, err := wsconfig.ParseTierRouting(row.Value)
		if err != nil || !row.Applicable || len(got.Bundles) != 1 || got.Bundles["ws-pin-p"].Model != "p" {
			t.Fatalf("prepared row %d = %s %s, %v", i, row.Status, row.Value, err)
		}
		if i > 0 && !reflect.DeepEqual(got, want) {
			t.Fatalf("prepared rows differ: %+v, %+v", want, got)
		}
		want = got
	}
	transferCatalogApply(t, catalog, opts, wsconfig.ScopeProject, both)
	stored, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
	if err != nil || !reflect.DeepEqual(stored.Routing, want) {
		t.Fatalf("stored %+v, %v; previewed %+v", stored.Routing, err, want)
	}
	if !bytes.Equal(global, transferCatalogBytes(t, opts, wsconfig.ScopeGlobal)) {
		t.Fatal("a Project import changed Global")
	}
}
