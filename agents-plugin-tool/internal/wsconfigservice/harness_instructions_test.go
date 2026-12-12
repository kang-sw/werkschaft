package wsconfigservice

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"path/filepath"
	"testing"
)

func TestHarnessInstructionsTransfer(t *testing.T) {
	c, err := NewCatalog([]Rule{{Key: wsconfig.HarnessInstructionsPrefix + "*", Structured: true, GlobalOnly: true, Type: "object"}})
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: filepath.Join(t.TempDir(), "global"), CacheHome: t.TempDir()}
	key := wsconfig.HarnessInstructionsKey("codex")
	bundle, err := c.StoredTransfer(opts)
	if err != nil || len(bundle.Records) != 0 {
		t.Fatal(bundle, err)
	}
	if err := wsconfig.UpdateGlobalHarnessInstructions(opts, wsconfig.HarnessInstructionEdit{Harness: "codex", Model: "other", Action: "set", Text: "sibling"}); err != nil {
		t.Fatal(err)
	}
	if err := wsconfig.UpdateGlobalHarnessInstructions(opts, wsconfig.HarnessInstructionEdit{Harness: "codex", Action: "set", Text: "base"}); err != nil {
		t.Fatal(err)
	}
	bundle, err = c.StoredTransfer(opts)
	if err != nil || len(bundle.Records) != 1 {
		t.Fatal(bundle, err)
	}
	if string(bundle.Records[0].Value) == "" {
		t.Fatal("no explicit value")
	}
	incoming := TransferBundle{Records: []TransferRecord{transferRecord(wsconfig.ScopeGlobal, key, `{"models":{"chosen":{"text":"new"}}}`, nil)}}
	preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, incoming)
	if err != nil || len(preview.Rows) != 1 || !preview.Rows[0].Applicable || preview.Rows[0].Status != "changed" {
		t.Fatal(preview, err)
	}
	if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, incoming, []string{incoming.Records[0].ID}, preview.Revision); err != nil {
		t.Fatal(err)
	}
	got, err := wsconfig.GlobalHarnessInstructions(opts, "codex")
	if err != nil || got.Level.Text != "base" || got.Models["other"].Text != "sibling" || got.Models["chosen"].Text != "new" {
		t.Fatal(got, err)
	}
	preview, err = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, incoming)
	if err != nil || preview.Rows[0].Status != "unchanged" {
		t.Fatal(preview, err)
	}
	for _, action := range []string{"set", "reset"} {
		var value any
		if action == "set" {
			value = map[string]any{"text": "bad"}
		}
		if _, err := c.Validate(wsconfig.ScopeGlobal, Operation{Key: key, Action: action, Value: value}); err == nil {
			t.Fatal("generic mutation accepted")
		}
	}
	if err := (Mutation{Operation: Operation{Key: key, Action: "set"}, StoredKey: key, Structured: json.RawMessage(`{}`)}).Apply(wsconfig.ScopeGlobal, opts, "", nil); err == nil {
		t.Fatal("manual mutation accepted")
	}
	project, err := c.PreviewTransfer(opts, wsconfig.ScopeProject, incoming)
	if err != nil || project.Rows[0].Status != "global_only" {
		t.Fatal(project, err)
	}
	incoming.Records[0].Scope = wsconfig.ScopeProject
	if _, _, err := c.prepareTransfer(wsconfig.ScopeGlobal, incoming.Records[0]); err == nil {
		t.Fatal("project source accepted")
	}
	// An exporter without this catalog family continues to diagnose the key.
	old, _ := NewCatalog(nil)
	oldBundle, err := old.StoredTransfer(opts)
	if err != nil || len(oldBundle.Records) != 0 || len(oldBundle.Diagnostics) != 1 || oldBundle.Diagnostics[0].Code != "unknown_key" {
		t.Fatal(oldBundle, err)
	}
}
