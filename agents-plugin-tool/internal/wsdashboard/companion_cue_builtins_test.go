package wsdashboard

import (
	"reflect"
	"sort"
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
