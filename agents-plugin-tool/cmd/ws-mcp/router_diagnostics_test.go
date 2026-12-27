package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// The adapter propagates the runner's pre-execute summary (detached,
// session-filtered) without touching the execution call log, and a nil or
// routerless runner omits the optional field entirely.
func TestRouterEphemeralAdapterPreExecute(t *testing.T) {
	runner := &wsagent.Runner{}
	runner.RecordRouterHTTPSkip("sess-a", "http_input_ineligible")
	runner.RecordRouterHTTPSkip("sess-b", "http_page_unavailable")
	a := ephemeralCallLogAdapter{log: &wsagent.EphemeralCallLog{}, runner: runner}

	all := a.List("")
	if all.RouterPreExecute == nil || len(all.Calls) != 0 || all.TotalRecorded != 0 {
		t.Fatalf("unfiltered list = %+v", all)
	}
	if got := all.RouterPreExecute.Counts; got["http_input_ineligible"] != 1 || got["http_page_unavailable"] != 1 {
		t.Fatalf("counts = %v, want global per-reason counts", got)
	}
	if len(all.RouterPreExecute.Recent) != 2 || all.RouterPreExecute.Recent[0].Reason != "http_page_unavailable" {
		t.Fatalf("recent = %+v, want newest first", all.RouterPreExecute.Recent)
	}

	filtered := a.List("sess-a")
	if filtered.RouterPreExecute == nil || len(filtered.RouterPreExecute.Recent) != 1 ||
		filtered.RouterPreExecute.Recent[0].Session != "sess-a" ||
		filtered.RouterPreExecute.Counts["http_page_unavailable"] != 1 {
		t.Fatalf("filtered = %+v, want sess-a rows with global counts", filtered.RouterPreExecute)
	}

	// Returned summaries are detached: mutating one must not leak back.
	all.RouterPreExecute.Counts["http_input_ineligible"] = 99
	all.RouterPreExecute.Recent[0].Reason = "mutated"
	again := a.List("")
	if again.RouterPreExecute.Counts["http_input_ineligible"] != 1 || again.RouterPreExecute.Recent[0].Reason != "http_page_unavailable" {
		t.Fatalf("mutation leaked into runner summary: %+v", again.RouterPreExecute)
	}
	if raw, err := json.Marshal(again); err != nil || !strings.Contains(string(raw), `"router_pre_execute"`) {
		t.Fatalf("list JSON = %s (%v), want router_pre_execute field", raw, err)
	}

	for name, adapter := range map[string]ephemeralCallLogAdapter{
		"nil runner":        {log: &wsagent.EphemeralCallLog{}},
		"routerless runner": {log: &wsagent.EphemeralCallLog{}, runner: &wsagent.Runner{}},
	} {
		list := adapter.List("")
		if list.RouterPreExecute != nil {
			t.Fatalf("%s: RouterPreExecute = %+v, want nil", name, list.RouterPreExecute)
		}
		if raw, err := json.Marshal(list); err != nil || strings.Contains(string(raw), "router_pre_execute") {
			t.Fatalf("%s: list JSON = %s (%v), want field omitted", name, raw, err)
		}
	}
}

// The adapted detail carries the verdict with the log's own field names, and
// a call without one omits the field.
func TestRouterEphemeralAdapterVerdictDetail(t *testing.T) {
	t.Parallel()
	for name, verdict := range map[string]*wsdashboard.RouterVerdict{
		"overridden": {
			Route: "lead", Confidence: "low", Mixed: true,
			OverrideReason: []string{"mixed", "non_high_confidence"}, RouteReason: "why",
		},
		"no reason": {Route: "explore_new", Confidence: "high"},
		"absent":    nil,
	} {
		src := wsagent.EphemeralCallDetail{
			EphemeralCallSummary: wsagent.EphemeralCallSummary{ID: "ep_router", Status: wsagent.EphemeralStatusSucceeded, Role: "user-message-router"},
			Output:               &wsagent.EphemeralCallBody{Text: "{}", OriginalBytes: 2},
			RouterVerdict:        verdict,
		}
		got := adaptEphemeralDetail(src)
		if !reflect.DeepEqual(got.RouterVerdict, verdict) {
			t.Fatalf("%s: verdict = %+v, want %+v", name, got.RouterVerdict, verdict)
		}
		wantJSON, err := json.Marshal(src)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotJSON) != string(wantJSON) || strings.Contains(string(gotJSON), "router_verdict") != (verdict != nil) {
			t.Fatalf("%s: detail JSON = %s, want %s", name, gotJSON, wantJSON)
		}
	}
}
