package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func oversizedRestoreAgenda() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"implement": json.RawMessage(`{"target": "preserve entire target"}`),
		"a":         json.RawMessage(`{"value":"` + strings.Repeat("a", 7000) + `"}`),
		"b":         json.RawMessage(`{"value":"` + strings.Repeat("b", 9000) + `"}`),
		"z":         json.RawMessage("{\n  \"small\": true\n}"),
	}
}

func TestHostedRestoreBundleCapsOversizedAgenda(t *testing.T) {
	agenda := oversizedRestoreAgenda()
	got := renderHostedRestoreBundle("cap-key", "compaction", sessionRecord{Agenda: agenda}, nil, false)
	for _, want := range []string{"Your ws session key is `cap-key`", `{"target":"preserve entire target"}`, `{"small":true}`, fmt.Sprintf("b (%d bytes)", len(agenda["b"])), "Read them in full with workflow_state."} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(got, "### agenda: b") {
		t.Fatal("oversized b retained")
	}
	if !(strings.Index(got, "### agenda: a") < strings.Index(got, "### agenda: implement") && strings.Index(got, "### agenda: implement") < strings.Index(got, "### agenda: z")) {
		t.Fatal("agenda order changed")
	}
	section := renderRestoreAgenda(agenda, true)
	lines := strings.SplitAfter(section, "\n")
	size := 0
	for _, line := range lines {
		if !strings.HasPrefix(line, "note: agenda section capped") {
			size += len(line)
		}
	}
	if size > 8192 {
		t.Fatalf("agenda bytes = %d", size)
	}
}

func TestHostedRestoreBundleImplementAloneExceedsCap(t *testing.T) {
	blob := json.RawMessage(`{"target":"` + strings.Repeat("x", 10000) + `"}`)
	agenda := map[string]json.RawMessage{"implement": blob, "a": json.RawMessage(`true`), "z": json.RawMessage(`false`)}
	got := renderHostedRestoreBundle("large-key", "compaction", sessionRecord{Agenda: agenda}, nil, false)
	if !strings.Contains(got, string(blob)) {
		t.Fatal("implement truncated")
	}
	for _, key := range []string{"a", "z"} {
		if strings.Contains(got, "### agenda: "+key) || !strings.Contains(got, fmt.Sprintf("%s (%d bytes)", key, len(agenda[key]))) {
			t.Fatalf("wrong omission for %s", key)
		}
	}
}

func TestWorkflowStateAgendaRenderStaysUncapped(t *testing.T) {
	agenda := oversizedRestoreAgenda()
	got := renderSessionState(sessionRecord{Agenda: agenda})
	for key, blob := range agenda {
		var value any
		if err := json.Unmarshal(blob, &value); err != nil {
			t.Fatal(err)
		}
		pretty, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "### agenda: "+key+"\n```json\n"+string(pretty)+"\n```") {
			t.Fatalf("missing pretty agenda %s", key)
		}
	}
	if strings.Contains(got, "agenda section capped") {
		t.Fatal("non-restore capped")
	}
}

func TestHostedRestoreBundleSmallAgendaHasNoMarker(t *testing.T) {
	got := renderHostedRestoreBundle("small-key", "compaction", sessionRecord{Agenda: map[string]json.RawMessage{"scratch": json.RawMessage("{\n \"ok\": true\n}")}}, nil, false)
	if !strings.Contains(got, "```json\n{\"ok\":true}\n```") || strings.Contains(got, "agenda section capped") {
		t.Fatalf("unexpected small agenda: %s", got)
	}
}
