package wswhiteboard

import (
	"encoding/json"
	"testing"
)

func TestAnyStringTypedAndOpaqueValues(t *testing.T) {
	var state State
	if err := json.Unmarshal([]byte(`{
		"topics":[{"body":"typed.txt","entries":[{
			"topic_state":{"key-only.txt":"metadata.txt"},
			"future":{"replies":[{"text":"docs\u002fdesign notes.md"}]}
		}],"body_time_proof":{"future":["proof.txt"]}}],
		"items":[{"answer":"answer.txt"}]
	}`), &state); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"typed.txt", "metadata.txt", "docs/design notes.md", "proof.txt", "answer.txt"} {
		if !state.AnyString(func(s string) bool { return s == value }) {
			t.Errorf("string value lost: %q", value)
		}
	}
	if state.AnyString(func(s string) bool { return s == "key-only.txt" }) {
		t.Fatal("object key visited as content")
	}
	visits := 0
	if !state.AnyString(func(string) bool { visits++; return true }) || visits != 1 {
		t.Fatalf("walk continued past first match: %d", visits)
	}
	var absent *State
	if absent.AnyString(func(string) bool { t.Fatal("nil state called matcher"); return true }) {
		t.Fatal("nil state matched")
	}
}

func TestAnyStringMalformedOpaqueValueStops(t *testing.T) {
	state := &State{Topics: []TopicDoc{{Entries: []Entry{{Inputs: json.RawMessage(`[invalid`)}}}}}
	if state.AnyString(func(string) bool { return false }) {
		t.Fatal("malformed metadata matched")
	}
}
