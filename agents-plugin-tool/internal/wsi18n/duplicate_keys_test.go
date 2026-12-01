package wsi18n

import (
	"bytes"
	"encoding/json"
	"testing"
)

// Unmarshal silently keeps the last duplicate key; inspect tokens before any
// map conversion so every shipped locale stays unambiguous.
func TestLocaleTablesHaveNoDuplicateKeys(t *testing.T) {
	entries, err := tableFS.ReadDir("tables")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			raw, err := tableFS.ReadFile("tables/" + entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			if token, err := d.Token(); err != nil || token != json.Delim('{') {
				t.Fatalf("object start: %v, %v", token, err)
			}
			seen := map[string]bool{}
			for d.More() {
				token, err := d.Token()
				if err != nil {
					t.Fatal(err)
				}
				key, ok := token.(string)
				if !ok {
					t.Fatalf("key: %v", token)
				}
				if seen[key] {
					t.Errorf("duplicate key: %s", key)
				}
				seen[key] = true
				var value string
				if err := d.Decode(&value); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := d.Token(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
