package wsi18n

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSupplementalTablesValidNoDuplicatesAndUnderLimit(t *testing.T) {
	entries, err := supplementalFS.ReadDir("supplemental")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one supplemental table")
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := supplementalFS.ReadFile("supplemental/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) >= 40960 {
			t.Errorf("%s size %d >= 40960", entry.Name(), len(raw))
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			t.Fatalf("%s start: %v %v", entry.Name(), tok, err)
		}
		locales := map[string]bool{}
		for dec.More() {
			tok, err := dec.Token()
			if err != nil {
				t.Fatal(err)
			}
			code := tok.(string)
			if locales[code] {
				t.Errorf("%s duplicate locale %s", entry.Name(), code)
			}
			locales[code] = true
			if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
				t.Fatalf("%s.%s start: %v %v", entry.Name(), code, tok, err)
			}
			seen := map[string]bool{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					t.Fatal(err)
				}
				key := kt.(string)
				if seen[key] {
					t.Errorf("%s.%s duplicate key %s", entry.Name(), code, key)
				}
				seen[key] = true
				var val string
				if err := dec.Decode(&val); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := dec.Token(); err != nil {
				t.Fatal(err)
			}
		}
		if len(locales) != len(Languages()) {
			t.Errorf("%s has %d locales, want %d", entry.Name(), len(locales), len(Languages()))
		}
	}
}
