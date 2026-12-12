package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const compatTransferTier = "dashboard.companion_work_tier"
const compatTransferBinding = "dashboard.companion_work_binding"

func TestCompanionChoiceCompatibilityTransfer(t *testing.T) {
	base := os.Getenv("COMPAT_CASE")
	if base == "" {
		t.Fatal("missing isolated case")
	}
	opts := wsconfig.Options{ConfigHome: filepath.Join(base, "config"), CacheHome: filepath.Join(base, "cache")}
	t.Setenv("WS_CONFIG_HOME", opts.ConfigHome)
	t.Setenv("WS_CACHE_HOME", opts.CacheHome)
	c := compatTransferCatalog(t)
	if os.Getenv("COMPAT_ACTION") == "export" {
		stored, err := c.StoredTransfer(opts)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range stored.Records {
			if r.Key == compatTransferBinding || r.Key == "workflow.lang" {
				ids = append(ids, r.ID)
			}
			if r.Key == compatTransferTier {
				t.Fatal("raw marker escaped source projection")
			}
		}
		if len(ids) != 2 {
			t.Fatalf("expected direct projection plus unrelated row: %+v", stored)
		}
		raw, err := c.ExportTransfer(opts, ids)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("pair_id")) || bytes.Contains(raw, []byte("companion.d-")) {
			t.Fatal("local link escaped portable export")
		}
		if err := os.WriteFile(filepath.Join(base, "export.zip"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv("COMPAT_SOURCE"), "export.zip"))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := DecodeTransferBundle(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Records) != 2 {
		t.Fatal("unexpected export inventory")
	}
	var direct TransferRecord
	var ids []string
	for _, r := range bundle.Records {
		if r.Key == compatTransferBinding {
			direct = r
		}
		ids = append(ids, r.ID)
	}
	var fields map[string]any
	if err := json.Unmarshal(direct.Value, &fields); err != nil {
		t.Fatal(err)
	}
	model, present := fields["model"]
	wantHarness, wantProvider, wantFields := "werk", "local/compat", 4
	if os.Getenv("COMPAT_MODEL") == "" {
		wantHarness, wantProvider, wantFields = "codex", "", 3
	}
	provider, hasProvider := fields["provider"].(string)
	if wantProvider == "" && hasProvider {
		t.Fatal("empty provider should be omitted from portable projection")
	}
	if !present || model != os.Getenv("COMPAT_MODEL") || fields["effort"] != "high" || provider != wantProvider || fields["harness"] != wantHarness || len(fields) != wantFields {
		t.Fatalf("portable projection lost raw choice: %s", direct.Value)
	}
	if bytes.Contains(direct.Value, []byte("pair_id")) {
		t.Fatal("portable row linked to source")
	}
	before, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Rows) != 2 || len(preview.Diagnostics) != 0 {
		t.Fatalf("unexpected preview diagnostics: %+v", preview)
	}
	var row TransferRow
	for _, r := range preview.Rows {
		if len(r.Warnings) != 0 {
			t.Fatalf("unexpected preview warning: %+v", r)
		}
		if r.Key == compatTransferBinding {
			row = r
		} else if !r.Applicable {
			t.Fatal("unrelated row is not applicable")
		}
	}
	compatTransferCheckPreview(t, row)
	// Include the unknown row in the selected IDs. The real old apply filters
	// non-applicable rows while applying the unrelated language change.
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, ids, preview.Revision); err != nil {
		t.Fatal(err)
	}
	after, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if after.Overrides["workflow.lang"] != "ko" {
		t.Fatal("mixed import failed to apply unrelated row")
	}
	compatTransferCheckApplied(t, before, after, fields)
	// Every unchecked sibling, routing, profile and tier slot stays intact.
	delete(before.Overrides, "workflow.lang")
	delete(after.Overrides, "workflow.lang")
	delete(before.Overrides, compatTransferTier)
	delete(after.Overrides, compatTransferTier)
	delete(before.StructuredOverrides, compatTransferBinding)
	delete(after.StructuredOverrides, compatTransferBinding)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("import modified unchecked config siblings")
	}
	report, err := json.MarshalIndent(preview, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "import-preview.json"), report, 0600); err != nil {
		t.Fatal(err)
	}
}
