package wsconfigservice

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestDiskGuardTransferExclusion(t *testing.T) {
	key := wslockremote.DiskGuardsConfigKey
	if _, disposition := TransferClassification(key); disposition != "excluded" {
		t.Fatalf("machine-local policy classification=%s", disposition)
	}
	catalog, err := NewCatalog([]Rule{
		{Key: key, GlobalOnly: true},
		{Key: "workflow.lang"},
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	// A root-only policy has no path or credential-shaped values. Exclusion
	// must come from the key's machine-local contract, not content redaction.
	policy := `{"build":{"min_free_bytes":123,"require_guard":true}}`
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{Overrides: map[string]string{key: policy, "workflow.lang": "en"}})
	bundle, err := catalog.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	foundPortable := false
	for _, record := range bundle.Records {
		if record.Key == key {
			t.Fatal("stored transfer exported disk guards")
		}
		if record.Key == "workflow.lang" {
			foundPortable = true
		}
	}
	if !foundPortable {
		t.Fatal("portable control record missing")
	}
	foundExcluded := false
	for _, diagnostic := range bundle.Diagnostics {
		if diagnostic.Key == key && diagnostic.Code == "excluded" {
			foundExcluded = true
		}
	}
	if !foundExcluded {
		t.Fatalf("missing exclusion diagnostic: %+v", bundle.Diagnostics)
	}
	encoded, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	record := transferRecord(wsconfig.ScopeGlobal, key, string(encoded), nil)
	forged := TransferBundle{Records: []TransferRecord{record}}
	if _, err := catalog.ExportTransfer(opts, []string{record.ID}); err == nil {
		t.Fatal("explicit export selection bypassed exclusion")
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			before, beforeRev, err := wsconfig.ReadStoredConfig(opts, scope)
			if err != nil {
				t.Fatal(err)
			}
			preview, err := catalog.PreviewTransfer(opts, scope, forged)
			if err != nil {
				t.Fatal(err)
			}
			if len(preview.Rows) != 1 || preview.Rows[0].Status != "excluded" || preview.Rows[0].Applicable {
				t.Fatalf("forged import preview=%+v", preview)
			}
			if _, err := catalog.ApplyTransfer(opts, scope, forged, []string{record.ID}, preview.Revision); err == nil {
				t.Fatal("explicit import selection bypassed exclusion")
			}
			after, afterRev, err := wsconfig.ReadStoredConfig(opts, scope)
			if err != nil {
				t.Fatal(err)
			}
			if beforeRev != afterRev || !reflect.DeepEqual(before, after) {
				t.Fatal("refused transfer changed config")
			}
		})
	}
}
