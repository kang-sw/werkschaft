package wsdashboard

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDaemonGuideStepsClientContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/daemon-guide-steps.test.cjs")
}

func guideStepsDaemon(t *testing.T) (*Daemon, *daemonBridgeStream) {
	t.Helper()
	d := &Daemon{dir: t.TempDir()}
	tab := d.daemonBridge.newStream("tab-1", true, true)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/"}`)
	return d, tab
}

func okHighlightReply(string, map[string]any) (any, string) {
	return map[string]any{"scope": "shell", "visible": true, "rect": map[string]any{"x": 1, "y": 2, "width": 3, "height": 4}}, ""
}

// A single-step call without any hybrid field sends the bridge exactly the
// params it always did (T0): no new keys, no steps.
func TestDaemonHighlightSingleStepParamsAreUnchanged(t *testing.T) {
	d, tab := guideStepsDaemon(t)
	seen := answerBridge(t, d, tab, okHighlightReply)
	resp, err := d.DaemonHighlight(context.Background(), DaemonHighlightRequest{Action: "show", ID: "s", Style: "ring", Comment: "Here", Target: &DaemonHighlightTarget{Selector: "#a"}})
	if err != nil {
		t.Fatal(err)
	}
	params := <-seen
	want := map[string]any{"action": "show", "id": "s", "style": "ring", "comment": "Here", "target": map[string]any{"kind": "selector", "selector": "#a"}}
	if !reflect.DeepEqual(params, want) {
		t.Fatalf("legacy bridge params = %v, want %v", params, want)
	}
	if resp.Steps != 0 || resp.TargetKind != "selector" {
		t.Fatalf("legacy response = %+v", resp)
	}
}

func TestDaemonHighlightSingleStepReflexFields(t *testing.T) {
	d, tab := guideStepsDaemon(t)
	seen := answerBridge(t, d, tab, okHighlightReply)
	_, err := d.DaemonHighlight(context.Background(), DaemonHighlightRequest{
		Action: "show", Target: &DaemonHighlightTarget{Selector: "#a"}, Interaction: " Click ",
		AfterClickMessage: "Nice\u0007!", OffTargetMessage: "Not here", NextPrepMessage: "Preparing…", NextLabel: "Go", FinishLabel: "끝내기", IsFinal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	p := <-seen
	for k, v := range map[string]any{
		"interaction": "click", "after_click_message": "Nice!", "off_target_message": "Not here", "next_prep_message": "Preparing…",
		"next_label": "Go", "finish_label": "끝내기", "is_final": true,
	} {
		if p[k] != v {
			t.Fatalf("param %s = %v, want %v (all %v)", k, p[k], v, p)
		}
	}
	if _, ok := p["steps"]; ok {
		t.Fatalf("single step sent steps: %v", p)
	}
}

func TestDaemonHighlightStepsScript(t *testing.T) {
	d, tab := guideStepsDaemon(t)
	seen := answerBridge(t, d, tab, okHighlightReply)
	resp, err := d.DaemonHighlight(context.Background(), DaemonHighlightRequest{
		Action: "show", ID: "tour", Style: "pulse", NextLabel: "Next →", NextPrepMessage: "Hold on…",
		Steps: []DaemonHighlightStep{
			{Selector: "#one", Message: "One", AfterClickMessage: "ok"},
			{Target: &DaemonHighlightTarget{Text: "Two"}, Label: "Two label", Style: "ring", Interaction: "click"},
			{Selector: "#three", Message: "Three", FinishLabel: "Done", OffTargetMessage: "nope"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Steps != 3 || resp.TargetKind != "steps" || !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	p := <-seen
	steps, _ := p["steps"].([]any)
	if len(steps) != 3 {
		t.Fatalf("bridge steps = %v", p["steps"])
	}
	s0, s1, s2 := steps[0].(map[string]any), steps[1].(map[string]any), steps[2].(map[string]any)
	if s0["style"] != "pulse" || s0["message"] != "One" || s0["after_click_message"] != "ok" || s0["next_label"] != "Next →" || s0["next_prep_message"] != "Hold on…" {
		t.Fatalf("step0 = %v", s0)
	}
	if s1["style"] != "ring" || s1["message"] != "Two label" || s1["interaction"] != "click" || s1["target"].(map[string]any)["kind"] != "text" {
		t.Fatalf("step1 = %v", s1)
	}
	if s2["finish_label"] != "Done" || s2["off_target_message"] != "nope" {
		t.Fatalf("step2 = %v", s2)
	}
	if _, bad := s0["finish_label"]; bad {
		t.Fatalf("finish_label leaked onto a non-final step: %v", s0)
	}
	// Old-shell fallback: the top-level params still describe step 0.
	if p["target"].(map[string]any)["selector"] != "#one" || p["comment"] != "One" || p["style"] != "pulse" {
		t.Fatalf("step-0 fallback params = %v", p)
	}
}

func TestDaemonHighlightStepsValidation(t *testing.T) {
	d, _ := guideStepsDaemon(t)
	ctx := context.Background()
	tgt := &DaemonHighlightTarget{Selector: "#a"}
	many := make([]DaemonHighlightStep, daemonHighlightMaxSteps+1)
	for i := range many {
		many[i] = DaemonHighlightStep{Selector: "#a"}
	}
	for _, tc := range []struct {
		name string
		req  DaemonHighlightRequest
	}{
		{"steps with target", DaemonHighlightRequest{Action: "show", Target: tgt, Steps: []DaemonHighlightStep{{Selector: "#a"}}}},
		{"steps with comment", DaemonHighlightRequest{Action: "show", Comment: "x", Steps: []DaemonHighlightStep{{Selector: "#a"}}}},
		{"too many", DaemonHighlightRequest{Action: "show", Steps: many}},
		{"step without target", DaemonHighlightRequest{Action: "show", Steps: []DaemonHighlightStep{{Message: "x"}}}},
		{"step target and shorthand", DaemonHighlightRequest{Action: "show", Steps: []DaemonHighlightStep{{Target: tgt, Selector: "#b"}}}},
		{"step bad style", DaemonHighlightRequest{Action: "show", Steps: []DaemonHighlightStep{{Selector: "#a", Style: "glow"}}}},
		{"step bad interaction", DaemonHighlightRequest{Action: "show", Steps: []DaemonHighlightStep{{Selector: "#a", Interaction: "tap"}}}},
		{"finish on middle step", DaemonHighlightRequest{Action: "show", Steps: []DaemonHighlightStep{{Selector: "#a", FinishLabel: "x"}, {Selector: "#b"}}}},
		{"long finish label", DaemonHighlightRequest{Action: "show", Target: tgt, FinishLabel: strings.Repeat("가", daemonHighlightLabelMaxRunes+1)}},
		{"long reflex message", DaemonHighlightRequest{Action: "show", Target: tgt, AfterClickMessage: strings.Repeat("가", daemonHighlightCommentMaxRunes+1)}},
		{"bad interaction", DaemonHighlightRequest{Action: "show", Target: tgt, Interaction: "swipe"}},
		{"clear with steps", DaemonHighlightRequest{Action: "clear", Steps: []DaemonHighlightStep{{Selector: "#a"}}}},
		{"clear_all with finish", DaemonHighlightRequest{Action: "clear_all", FinishLabel: "x"}},
	} {
		if _, err := d.DaemonHighlight(ctx, tc.req); guideErrCode(err) != "invalid_request" {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestDaemonHighlightStepsRedactSecrets(t *testing.T) {
	d, tab := guideStepsDaemon(t)
	d.endpoint.Token = "tok-guide-secret-123"
	seen := answerBridge(t, d, tab, okHighlightReply)
	if _, err := d.DaemonHighlight(context.Background(), DaemonHighlightRequest{
		Action: "show", NextLabel: "tok-guide-secret-123", Steps: []DaemonHighlightStep{{Selector: "#a", Message: "use tok-guide-secret-123", AfterClickMessage: "tok-guide-secret-123", FinishLabel: "tok-guide-secret-123"}},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(<-seen)
	if strings.Contains(string(raw), "tok-guide-secret-123") {
		t.Fatalf("secret reached the bridge: %s", raw)
	}
}

// Label length is judged on the raw input, before control characters are
// stripped, exactly like guideMessage.
func TestGuideLabelLengthChecksRawInput(t *testing.T) {
	d, _ := guideStepsDaemon(t)
	padded := strings.Repeat("\u0007", daemonHighlightLabelMaxRunes) + "ok"
	if _, err := guideLabel(d, "finish_label", padded); guideErrCode(err) != "invalid_request" {
		t.Fatalf("control-padded label accepted: %v", err)
	}
	if v, err := guideLabel(d, "finish_label", "  Done\u0007 "); err != nil || v != "Done" {
		t.Fatalf("guideLabel = %q, %v", v, err)
	}
}

func TestGuideMonitorScriptEventsAreOptInAndStructural(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	tab := d.daemonBridge.newStream("tab-1", true, true)
	h := newGuideHarness(t, d)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/a"}`)

	// The default event set stays the original six; script events are opt-in.
	st := mustStart(t, h, "owner1", DaemonMonitorRequest{})
	for _, e := range st.Events {
		if e == "guide_step" || e == "guide_finished" {
			t.Fatalf("default events include %s: %v", e, st.Events)
		}
	}
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_step","step":1,"total":3,"reason":"click"}`)
	h.clock.Advance(time.Second)
	if n := len(h.deliveries()); n != 0 {
		t.Fatalf("guide_step delivered without opt-in: %v", h.deliveries())
	}

	mustStart(t, h, "owner1", DaemonMonitorRequest{Events: []string{"guide_step", "guide_finished"}})
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_step","highlight_id":"tour","step":2,"total":3,"reason":"click"}`)
	h.clock.Advance(time.Second)
	got := h.deliveries()
	if len(got) != 1 {
		t.Fatalf("opt-in deliveries = %v", got)
	}
	m := decodeGuideBody(t, got[0].body)
	if m["event"] != "guide_step" || m["step"] != float64(2) || m["total"] != float64(3) || m["reason"] != "click" || m["highlight_id"] != "tour" {
		t.Fatalf("guide_step line = %v", m)
	}

	// Counts clamp and a free-form reason is dropped: only structure travels.
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_finished","step":99,"total":-4,"reason":"user typed secret text"}`)
	h.clock.Advance(time.Second)
	got = h.deliveries()
	if len(got) != 2 {
		t.Fatalf("finish deliveries = %v", got)
	}
	m = decodeGuideBody(t, got[1].body)
	if m["event"] != "guide_finished" || m["step"] != float64(daemonHighlightMaxSteps) || m["reason"] != nil || m["total"] != nil {
		t.Fatalf("clamped guide_finished line = %v", m)
	}
	if strings.Contains(got[1].body, "secret") {
		t.Fatalf("free-form reason leaked: %s", got[1].body)
	}

	// The step fields never ride on the original event names.
	mustStart(t, h, "owner1", DaemonMonitorRequest{Events: []string{"highlight_clicked"}})
	before := len(h.deliveries())
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"highlight_clicked","step":2,"total":3,"reason":"click"}`)
	h.clock.Advance(time.Second)
	got = h.deliveries()
	if len(got) != before+1 {
		t.Fatalf("highlight_clicked deliveries = %v", got)
	}
	m = decodeGuideBody(t, got[len(got)-1].body)
	if m["event"] != "highlight_clicked" || m["step"] != nil || m["total"] != nil || m["reason"] != nil {
		t.Fatalf("highlight_clicked carried script fields: %v", m)
	}
	if _, err := h.reg.handle(DaemonMonitorRequest{Owner: "owner1", Action: "start", Events: []string{"nope"}}); err == nil {
		t.Fatal("unknown event name accepted")
	}
}

// A click that advances the script and also opens a modal lands both events in
// one debounce window: the flushed frame keeps the script's step/total/reason.
func TestGuideMonitorBatchKeepsScriptFieldsAcrossUIEvents(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	tab := d.daemonBridge.newStream("tab-1", true, true)
	h := newGuideHarness(t, d)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/a"}`)
	mustStart(t, h, "owner1", DaemonMonitorRequest{Events: []string{"guide_step", "guide_finished", "modal_opened", "tab_switched"}})

	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_step","highlight_id":"tour","step":2,"total":3,"reason":"click"}`)
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"modal_opened","modal":"settings"}`)
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"tab_switched","section":"files"}`)
	h.clock.Advance(time.Second)
	got := h.deliveries()
	if len(got) != 1 {
		t.Fatalf("coalesced deliveries = %v", got)
	}
	m := decodeGuideBody(t, got[0].body)
	if m["event"] != "tab_switched" || m["step"] != float64(2) || m["total"] != float64(3) || m["reason"] != "click" {
		t.Fatalf("script fields lost across coalescing: %v", m)
	}
	if m["coalesced_count"] != float64(3) || m["section"] != "files" {
		t.Fatalf("coalesced frame = %v", m)
	}

	// A newer script event in the same window replaces the sticky fields, and a
	// batch with no script event carries none.
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_step","highlight_id":"tour","step":1,"total":3,"reason":"next"}`)
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"modal_opened","modal":"x"}`)
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"guide_finished","step":3,"total":3,"reason":"finished"}`)
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"modal_opened","modal":"y"}`)
	h.clock.Advance(time.Second)
	got = h.deliveries()
	if len(got) != 2 {
		t.Fatalf("second batch deliveries = %v", got)
	}
	m = decodeGuideBody(t, got[1].body)
	if m["step"] != float64(3) || m["total"] != float64(3) || m["reason"] != "finished" {
		t.Fatalf("newer script event not kept: %v", m)
	}
	tab.handleFrame(`{"event":"guide-monitor-event","tab_id":"tab-1","monitor_event":"modal_opened","modal":"z"}`)
	h.clock.Advance(time.Second)
	got = h.deliveries()
	if len(got) != 3 {
		t.Fatalf("third batch deliveries = %v", got)
	}
	m = decodeGuideBody(t, got[2].body)
	if m["step"] != nil || m["total"] != nil || m["reason"] != nil {
		t.Fatalf("stale script fields leaked into a fresh batch: %v", m)
	}
}
