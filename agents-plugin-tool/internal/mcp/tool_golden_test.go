package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestToolsGoldenParity pins the complete wire definitions,
// including absent keys, explicit nulls, empty lists, and declaration order.
func TestToolsGoldenParity(t *testing.T) {
	data, err := os.ReadFile("testdata/tools_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want, got []map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(tools())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if len(want) != 159 || len(got) != len(want) {
		t.Fatalf("tool count: golden=%d current=%d; want 159", len(want), len(got))
	}
	for i := range want {
		if !reflect.DeepEqual(want[i], got[i]) {
			t.Errorf("tool[%d] %v: complete definition differs\ngolden: %s\ncurrent: %s", i, want[i]["name"], mustGoldenJSON(t, want[i]), mustGoldenJSON(t, got[i]))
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
