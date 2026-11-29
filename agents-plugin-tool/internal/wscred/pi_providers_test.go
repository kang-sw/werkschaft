package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReadPiSlotProvidersMissingFile(t *testing.T) {
	got, err := ReadPiSlotProviders(t.TempDir())
	if err != nil || got != nil {
		t.Fatalf("missing auth.json: got %v, %v; want nil, nil", got, err)
	}
	if got, err := ReadPiSlotProviders(""); err != nil || got != nil {
		t.Fatalf("empty dir: got %v, %v", got, err)
	}
}

func TestReadPiSlotProvidersSortedTypesOnly(t *testing.T) {
	dir := t.TempDir()
	doc := `{
	  "zai":        {"type":"api_key","key":"sk-secret-zai"},
	  "anthropic":  {"type":"oauth","access":"acc-secret","refresh":"ref-secret","expires":1},
	  "bedrock":    {"type":"api_key","env":{"AWS_PROFILE":"p"}},
	  "empty":      {},
	  "notobject":  "x",
	  "weird":      {"type":"bearer","key":"k"},
	  "":           {"type":"api_key","key":"k"}
	}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadPiSlotProviders(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []PiSlotProvider{{ID: "anthropic", Type: "oauth"}, {ID: "bedrock", Type: "api_key"}, {ID: "zai", Type: "api_key"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("providers = %+v, want %+v", got, want)
	}
	raw, _ := json.Marshal(got)
	for _, secret := range []string{"secret", `"key"`, "access", "refresh", "AWS_PROFILE"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("serialized providers leak %q: %s", secret, raw)
		}
	}
}

func TestReadPiSlotProvidersCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPiSlotProviders(dir); err == nil {
		t.Fatal("expected a parse error for corrupt auth.json")
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadPiSlotProviders(dir); err != nil || got != nil {
		t.Fatalf("empty object: got %v, %v", got, err)
	}
}

func TestAccountSlotViewPiProvidersOmittedWhenEmpty(t *testing.T) {
	raw, err := json.Marshal(AccountSlotView{ID: "default", Harness: "pi-rpc"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "pi_providers") {
		t.Fatalf("pi_providers must be omitted when empty: %s", raw)
	}
	raw, _ = json.Marshal(AccountSlotView{ID: "a", PiProviders: []PiSlotProvider{{ID: "openai", Type: "oauth"}}})
	if !strings.Contains(string(raw), `"pi_providers":[{"id":"openai","type":"oauth"}]`) {
		t.Fatalf("unexpected JSON: %s", raw)
	}
}
