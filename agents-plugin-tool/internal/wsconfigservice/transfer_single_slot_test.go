package wsconfigservice

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func singleSlotTransferPreview(t *testing.T, c *Catalog, opts wsconfig.Options, scope wsconfig.Scope, raw string) TransferPreview {
	t.Helper()
	record := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, raw, nil)
	preview, err := c.PreviewTransfer(opts, scope, TransferBundle{Records: []TransferRecord{record}})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Rows) != 1 {
		t.Fatalf("preview rows = %+v", preview.Rows)
	}
	return preview
}

func storedRoutingNode(t *testing.T, opts wsconfig.Options, scope wsconfig.Scope, node string) map[string]string {
	t.Helper()
	cfg, _, err := wsconfig.ReadStoredConfig(opts, scope)
	if err != nil {
		t.Fatal(err)
	}
	routing, err := wsconfig.ParseTierRouting(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting])
	if err != nil {
		t.Fatal(err)
	}
	return routing.Nodes[node]
}

// (6181) transfer authorship: a new or changed per-size selector for a
// single-slot role is refused in preview and never applied, while the
// destination's stored routing is left untouched.
func TestSingleSlotTransferRejectsNewAndChangedSelectors(t *testing.T) {
	c := transferCatalog(t)

	t.Run("changed_legacy_selector", func(t *testing.T) {
		opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		prior := `{"nodes":{"decision":{"small":"claude.large"}}}`
		saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{
			StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(prior)},
		})
		candidate := `{"nodes":{"decision":{"small":"codex.large"}}}`
		preview := singleSlotTransferPreview(t, c, opts, wsconfig.ScopeGlobal, candidate)
		row := preview.Rows[0]
		if row.Applicable || row.Status == "changed" || row.Status == "unchanged" {
			t.Fatalf("changed legacy selector preview = %+v, want refusal", row)
		}
		record := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, candidate, nil)
		if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, TransferBundle{Records: []TransferRecord{record}}, []string{record.ID}, preview.Revision); err == nil {
			t.Fatal("changed legacy selector applied")
		}
		if got := storedRoutingNode(t, opts, wsconfig.ScopeGlobal, wsconfig.DecisionTierRole); got["small"] != "claude.large" || len(got) != 1 {
			t.Fatalf("stored decision after refusal = %v, want untouched legacy", got)
		}
	})

	t.Run("new_selector_for_each_role", func(t *testing.T) {
		for _, role := range []string{
			wsconfig.DecisionTierRole, "compaction-summary", "worker-supervisor-triage",
			"worker-supervisor-alert", "whiteboard-executor", "whiteboard-explore",
		} {
			opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
			candidate := `{"nodes":{"` + role + `":{"medium":"codex.medium"}}}`
			preview := singleSlotTransferPreview(t, c, opts, wsconfig.ScopeGlobal, candidate)
			if preview.Rows[0].Applicable {
				t.Fatalf("%s new per-size selector preview = %+v, want refusal", role, preview.Rows[0])
			}
		}
	})
}

// (6181) transfer retention: unchanged legacy selectors carried verbatim
// transfer successfully (with a new "*" alongside), and the stored
// destination keeps the legacy selector text.
func TestSingleSlotTransferRetainsUnchangedLegacySelectors(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	prior := `{"nodes":{"decision":{"small":"claude.large"},"compaction-summary":{"medium":"codex.small"}}}`
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{
		StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(prior)},
	})
	candidate := `{"nodes":{"decision":{"*":"codex.small","small":"claude.large"},"compaction-summary":{"medium":"codex.small"},"mine":{"*":"pi.*"}}}`

	record := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, candidate, nil)
	bundle := TransferBundle{Records: []TransferRecord{record}}
	preview := singleSlotTransferPreview(t, c, opts, wsconfig.ScopeGlobal, candidate)
	if !preview.Rows[0].Applicable {
		t.Fatalf("unchanged legacy transfer preview = %+v, want applicable", preview.Rows[0])
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); err != nil {
		t.Fatalf("apply unchanged legacy transfer: %v", err)
	}
	got := storedRoutingNode(t, opts, wsconfig.ScopeGlobal, wsconfig.DecisionTierRole)
	if got["small"] != "claude.large" || got["*"] != "codex.small" {
		t.Fatalf("stored decision = %v, want legacy retained plus new star", got)
	}
	if got := storedRoutingNode(t, opts, wsconfig.ScopeGlobal, "compaction-summary"); got["medium"] != "codex.small" {
		t.Fatalf("stored compaction-summary = %v, want legacy retained", got)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting]), "single_slot") {
		t.Fatal("single_slot serialized into transferred routing")
	}
}

// (6181) first Project transfer: a Project destination storing nothing
// inherits Global, so Global's legacy selectors are its prior — carrying
// them verbatim applies, changing one refuses.
func TestSingleSlotTransferProjectFirstEditInheritsGlobal(t *testing.T) {
	c := transferCatalog(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{
		StructuredOverrides: map[string]json.RawMessage{wsconfig.ItemAgentTierRouting: json.RawMessage(`{"nodes":{"decision":{"small":"claude.large"}}}`)},
	})

	carry := `{"nodes":{"decision":{"small":"claude.large"},"mine":{"*":"claude.*"}}}`

	record := transferRecord(wsconfig.ScopeGlobal, wsconfig.ItemAgentTierRouting, carry, nil)
	preview := singleSlotTransferPreview(t, c, opts, wsconfig.ScopeProject, carry)
	if !preview.Rows[0].Applicable {
		t.Fatalf("project carry preview = %+v, want applicable", preview.Rows[0])
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeProject, TransferBundle{Records: []TransferRecord{record}}, []string{record.ID}, preview.Revision); err != nil {
		t.Fatalf("apply project carry: %v", err)
	}
	if got := storedRoutingNode(t, opts, wsconfig.ScopeProject, wsconfig.DecisionTierRole); got["small"] != "claude.large" {
		t.Fatalf("stored project decision = %v, want inherited legacy verbatim", got)
	}

	changed := `{"nodes":{"decision":{"small":"codex.large"}}}`
	preview = singleSlotTransferPreview(t, c, opts, wsconfig.ScopeProject, changed)
	if preview.Rows[0].Applicable {
		t.Fatalf("project changed-legacy preview = %+v, want refusal", preview.Rows[0])
	}
}
