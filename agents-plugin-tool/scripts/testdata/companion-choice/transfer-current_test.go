package wsconfigservice

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func compatTransferCatalog(t *testing.T) *Catalog {
	c := companionTransferCatalog(t)
	c.ValidateCompanionChoice = func(choice wsconfig.CompanionModelChoice) error {
		harness, provider := "werk", "local/compat"
		if os.Getenv("COMPAT_MODEL") == "" {
			harness, provider = "codex", ""
		}
		if choice.Harness != harness || choice.Provider != provider || choice.Model != os.Getenv("COMPAT_MODEL") || choice.Effort != "high" {
			t.Fatal("destination admission changed raw choice")
		}
		return nil
	}
	return c
}

func compatTransferCheckPreview(t *testing.T, row TransferRow) {
	t.Helper()
	if row.Key != compatTransferBinding || !row.Applicable {
		t.Fatalf("new destination refused projection: %+v", row)
	}
}

func compatTransferCheckApplied(t *testing.T, before, after wsconfig.Config, fields map[string]any) {
	t.Helper()
	choice, active := wsconfig.ActiveCompanionWorkChoice(after)
	provider, _ := fields["provider"].(string)
	if !active || choice.Model != fields["model"] || choice.Provider != provider || choice.Effort != fields["effort"] || choice.Harness != fields["harness"] {
		t.Fatal("new importer lost raw choice")
	}
	var source struct {
		Marker string `json:"marker"`
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv("COMPAT_SOURCE"), "pair.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &source); err != nil {
		t.Fatal(err)
	}
	if after.Overrides[compatTransferTier] == source.Marker {
		t.Fatal("new import retained source pair ID")
	}
	base := os.Getenv("COMPAT_CASE")
	opts := wsconfig.Options{ConfigHome: filepath.Join(base, "config"), CacheHome: filepath.Join(base, "cache")}
	_, got, ok, err := wsconfig.CompanionWorkSelection(opts)
	if err != nil || !ok || got != choice {
		t.Fatal("imported choice did not reopen")
	}
	stored, err := compatTransferCatalog(t).StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range stored.Records {
		if r.Key != compatTransferBinding {
			continue
		}
		var gotFields map[string]any
		if err := json.Unmarshal(r.Value, &gotFields); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotFields, fields) {
			t.Fatalf("re-export changed projection: %s", r.Value)
		}
		return
	}
	t.Fatal("imported choice did not re-export")
}
