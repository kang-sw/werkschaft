package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// envRegenToolsGolden rewrites the tools golden from the current tool catalog.
const envRegenToolsGolden = "WS_REGEN_TOOLS_GOLDEN"

const toolsGoldenFixture = "testdata/tools_golden.json"

// regenToolsGoldenHint is the exact regeneration command appended to parity
// failures.
const regenToolsGoldenHint = envRegenToolsGolden + "=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'"

// TestToolsGoldenParity pins the complete wire definitions,
// including absent keys, explicit nulls, empty lists, and declaration order.
func TestToolsGoldenParity(t *testing.T) {
	t.Parallel()

	live := tools()
	if os.Getenv(envRegenToolsGolden) == "1" {
		raw, err := json.MarshalIndent(live, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(toolsGoldenFixture, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("regenerated %s from the live tools() slice", toolsGoldenFixture)
		return
	}
	data, err := os.ReadFile(toolsGoldenFixture)
	if err != nil {
		t.Fatalf("%v (regenerate with %s)", err, regenToolsGoldenHint)
	}
	var want, got []map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if len(want) != 182 || len(got) != len(want) {
		t.Fatalf("tool count: golden=%d current=%d; want 182\nregenerate with %s after reviewing the catalog diff", len(want), len(got), regenToolsGoldenHint)
	}
	for i := range want {
		if !reflect.DeepEqual(want[i], got[i]) {
			t.Errorf("tool[%d] %v: complete definition differs\ngolden: %s\ncurrent: %s\nregenerate with %s after reviewing the catalog diff", i, want[i]["name"], mustGoldenJSON(t, want[i]), mustGoldenJSON(t, got[i]), regenToolsGoldenHint)
		}
	}
}

func mustGoldenJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
