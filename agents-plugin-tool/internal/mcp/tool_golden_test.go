package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestToolsGoldenParity pins the complete pre-migration wire definitions,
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
	if len(want) != 156 || len(got) != 157 {
		t.Fatalf("tool count: golden=%d current=%d; want golden=156 current=157", len(want), len(got))
	}
	var legacy []map[string]any
	var doc map[string]any
	for _, tool := range got {
		if tool["name"] == "doc" {
			if doc != nil {
				t.Fatal("duplicate doc")
			}
			doc = tool
		} else {
			legacy = append(legacy, tool)
		}
	}
	if doc == nil || len(legacy) != len(want) {
		t.Fatal("missing doc or wrong pre-migration inventory")
	}
	var expectedDoc map[string]any
	if err := json.Unmarshal([]byte(expectedDocSchema), &expectedDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc, expectedDoc) {
		t.Fatalf("doc schema differs:\n%s", mustGoldenJSON(t, doc))
	}
	got = legacy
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

// Independent wire contract for the additive tool; the 156-tool migration
// baseline stays immutable and order-sensitive.
const expectedDocSchema = `{
  "name": "doc",
  "description": "Search visible ws tools or fetch lossless full documentation and TypeScript signature for one tool.",
  "inputSchema": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "tool": {"type": "string", "description": "Exact tool name (canonical or advertised alias) to inspect in full."},
      "query": {"type": "string", "description": "Case-insensitive keyword search across visible tool names, briefs, and descriptions."},
      "namespace": {"type": "string", "description": "Filter visible tools by namespace prefix (e.g. \"git\", \"tickets\", \"daemon\", \"conv\")."},
      "tier": {"type": "integer", "enum": [0, 1, 2], "description": "Optional catalog tier filter: 0 (direct), 1 (core catalog), or 2 (on-demand)."},
      "session_key": {"type": "string", "description": "Caller ws session key for visibility and authority filtering."},
      "format": {"type": "string", "description": "\"json\" for structured output; compact text by default."}
    }
  }
}`
