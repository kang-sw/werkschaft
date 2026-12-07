package wsdashboard

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestCompanionCueBuiltinsKeepScenarioIDs(t *testing.T) {
	builtins, err := companionBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	got := append([]string(nil), builtins["scenarios"]...)
	sort.Strings(got)
	want := []string{"attention_point", "celebrate_done", "drag_dangle", "global_session_done", "gloom_fail", "idle_roam", "mail_send", "mailbox_bonk", "route_switch", "session_compacted", "startled_poke", "subagent_dispatch", "subagent_return", "working_tatata"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scenario IDs: got %v, want %v", got, want)
	}
}

// TestCompanionCueBuiltinsReflexBeatsCarryNoExpression pins the vocabulary
// removal: the three reflex scenarios keep their IDs and every other field,
// but the oo expression left the director-facing vocabulary, so they set no
// face. The renderer preset tables still accept oo for pack-declared beats.
func TestCompanionCueBuiltinsReflexBeatsCarryNoExpression(t *testing.T) {
	raw, err := dashboardFS.ReadFile("assets/dashboard-companion-builtins.js")
	if err != nil {
		t.Fatal(err)
	}
	const marker = "window.WsCompanionBuiltins = "
	_, body, ok := strings.Cut(string(raw), marker)
	if !ok {
		t.Fatal("companion builtins: assignment not found")
	}
	body = strings.TrimSuffix(strings.TrimSpace(body), ";")
	var parsed struct {
		Scenarios map[string]map[string]json.RawMessage `json:"scenarios"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"attention_point", "startled_poke", "drag_dangle"} {
		scenario, ok := parsed.Scenarios[id]
		if !ok {
			t.Fatalf("builtins: scenario %q missing", id)
		}
		if beat, has := scenario["expression"]; has {
			t.Fatalf("builtins: %q still carries an expression: %s", id, beat)
		}
	}
}
