package wsconfigservice

import (
	"encoding/json"
	"errors"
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
	if _, _, err := c.prepareTransfer(wsconfig.ScopeGlobal, incoming.Records[0], wsconfig.Config{}); err == nil {
		t.Fatal("project source accepted")
	}
	// An exporter without this catalog family continues to diagnose the key.
	old, _ := NewCatalog(nil)
	oldBundle, err := old.StoredTransfer(opts)
	if err != nil || len(oldBundle.Records) != 0 || len(oldBundle.Diagnostics) != 1 || oldBundle.Diagnostics[0].Code != "unknown_key" {
		t.Fatal(oldBundle, err)
	}
}

func TestHarnessInstructionsTransferSourceConsistency(t *testing.T) {
	for _, incoming := range []string{
		`{"models":{"new":{"text":"added"}}}`,
		`{"text":"replacement","models":{"chosen":{"disabled":true}}}`,
	} {
		t.Run(incoming, func(t *testing.T) {
			c, _ := NewCatalog([]Rule{{Key: wsconfig.HarnessInstructionsPrefix + "*", Structured: true, GlobalOnly: true, Type: "object"}})
			opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
			key := wsconfig.HarnessInstructionsKey("extension")
			before := json.RawMessage(`{"text":"base","future":{"x":1},"models":{"chosen":{"text":"kept","future":true},"sibling":{"text":"unchanged"}}}`)
			saveTransferConfig(t, opts, wsconfig.ScopeGlobal, wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{key: before}})
			want, err := wsconfig.MergeHarnessInstructions("extension", before, json.RawMessage(incoming))
			if err != nil {
				t.Fatal(err)
			}
			record := transferRecord(wsconfig.ScopeGlobal, key, incoming, nil)
			bundle := TransferBundle{Records: []TransferRecord{record}}
			preview, err := c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
			if err != nil || !preview.Rows[0].Applicable || preview.Rows[0].Status != "changed" {
				t.Fatal(preview, err)
			}
			if _, err := c.ApplyTransfer(opts, wsconfig.ScopeGlobal, bundle, []string{record.ID}, preview.Revision); err != nil {
				t.Fatal(err)
			}
			after, revision, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil || !jsonEqual(after.StructuredOverrides[key], want) {
				t.Fatalf("got %s want %s: %v", after.StructuredOverrides[key], want, err)
			}
			preview, err = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, bundle)
			if err != nil || preview.Rows[0].Status != "unchanged" {
				t.Fatal(preview, err)
			}

			// The interchange decoder rejects duplicate source identities. Direct
			// service callers must get the same refusal, even for disjoint fields.
			duplicate := TransferBundle{Records: []TransferRecord{record, transferRecord(wsconfig.ScopeGlobal, key, `{"disabled":true}`, nil)}}
			preview, err = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, duplicate)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range preview.Rows {
				if row.Applicable || row.Status != "conflicting_sources" {
					t.Fatal(row)
				}
			}
			if _, err = c.ApplyTransfer(opts, wsconfig.ScopeGlobal, duplicate, []string{record.ID}, revision); err == nil || err.Error() != "conflicting_sources" {
				t.Fatal(err)
			}

			// A project source is forbidden even when it agrees with a global
			// source, and therefore cannot disappear through source deduplication.
			project := record
			project.Scope = wsconfig.ScopeProject
			project.ID = TransferRecordID(project)
			mixed := TransferBundle{Records: []TransferRecord{record, project}}
			preview, err = c.PreviewTransfer(opts, wsconfig.ScopeGlobal, mixed)
			if err != nil || preview.Rows[1].Applicable || preview.Rows[1].Status != "global_only" {
				t.Fatal(preview, err)
			}
			if _, err = c.ApplyTransfer(opts, wsconfig.ScopeGlobal, mixed, []string{record.ID, project.ID}, revision); !errors.Is(err, ErrScope) {
				t.Fatal(err)
			}
			final, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil || !jsonEqual(final.StructuredOverrides[key], want) {
				t.Fatal("refused import changed stored data", err)
			}
		})
	}
}
