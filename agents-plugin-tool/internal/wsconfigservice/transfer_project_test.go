package wsconfigservice

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestTransferNeverCopiesLegacyProvenance(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	marker := &wsconfig.LegacyCopy{Source: "source-clone", CopiedAt: "2026-12-04T00:00:00Z"}
	saveTransferConfig(t, opts, wsconfig.ScopeProject, wsconfig.Config{LegacyCopy: marker, Overrides: map[string]string{"workflow.lang": "ko"}})
	bundle, err := c.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(bundle)
	if bytes.Contains(raw, []byte("legacy_copy")) || bytes.Contains(raw, []byte(marker.Source)) {
		t.Fatalf("provenance exported: %s", raw)
	}
	r := transferRecord(wsconfig.ScopeProject, "legacy_copy", `{"source":"forged","copied_at":"forged"}`, nil)
	input := TransferBundle{Records: []TransferRecord{r}}
	preview, err := c.PreviewTransfer(opts, wsconfig.ScopeProject, input)
	if err != nil || len(preview.Rows) != 1 || preview.Rows[0].Applicable || preview.Rows[0].Status != "unknown_key" {
		t.Fatalf("provenance import preview = %+v %v", preview, err)
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeProject, input, []string{r.ID}, preview.Revision); err == nil {
		t.Fatal("imported provenance")
	}
	cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeProject)
	if err != nil || cfg.LegacyCopy == nil || *cfg.LegacyCopy != *marker {
		t.Fatalf("provenance changed: %+v %v", cfg.LegacyCopy, err)
	}
}
