package wsagent

import (
	"encoding/json"
	"reflect"
	"testing"
)

func reportedModels(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		if ev.ReportedModel != "" {
			out = append(out, ev.ReportedModel)
		}
	}
	return out
}

// The ACP session's current model is published as a display-only reported
// model: once per change, never blanked by an empty config value, and never
// carried as an observation or a token-attribution change.
func TestACPReportedModelIsDisplayOnly(t *testing.T) {
	t.Parallel()
	m := newAgyMapper("")
	evs := m.opened(json.RawMessage(`{"sessionId":"sid-1","models":{"currentModelId":"gemini-3.8-flash","availableModels":[{"modelId":"gemini-3.8-flash"},{"modelId":"gemini-3.9-pro"}]}}`))
	if got := reportedModels(evs); !reflect.DeepEqual(got, []string{"gemini-3.8-flash"}) {
		t.Fatalf("session/new reported %q", got)
	}
	if got := reportedModels(m.mapLine(agyConfigUpdateLine("gemini-3.8-flash", "high"), nopReplies{})); len(got) != 0 {
		t.Fatalf("an unchanged model reported again: %q", got)
	}
	// A blank currentValue publishes nothing: the display keeps the last
	// reported model. Token attribution (m.model) keeps its own semantics.
	if got := reportedModels(m.mapLine(agyConfigUpdateLine("", ""), nopReplies{})); len(got) != 0 || m.reported != "gemini-3.8-flash" {
		t.Fatalf("a blank currentValue reported %q, display model %q", got, m.reported)
	}
	evs = m.mapLine(agyConfigUpdateLine("gemini-3.9-pro", ""), nopReplies{})
	if got := reportedModels(evs); !reflect.DeepEqual(got, []string{"gemini-3.9-pro"}) || m.model != "gemini-3.9-pro" {
		t.Fatalf("model change reported %q, model %q", got, m.model)
	}
	for _, ev := range evs {
		if ev.Live != nil || len(ev.TokenUsages) != 0 {
			t.Fatalf("a reported model rode a live or usage event: %+v", ev)
		}
	}
}

// The runner publishes the reported model on its Host and leaves the lead's
// observed model (output identity) exactly as it was.
func TestRunnerReportedModelNeverBecomesObserved(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "warm")
	holder := h.holder(id)
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	before := h.snapshot(id).Lead.Observed

	c := h.runner.conv(id)
	c.do(func() { c.handle(Event{ReportedModel: "acp-reported"}) })
	eventually(t, "the reported model on the host", func() bool {
		snap := h.snapshot(id)
		return snap.Host != nil && snap.Host.ReportedModel == "acp-reported"
	})
	snap := h.snapshot(id)
	if !reflect.DeepEqual(snap.Lead.Observed, before) {
		t.Fatalf("reported model touched the observation: before %+v, after %+v", before, snap.Lead.Observed)
	}
	if o := snap.Lead.Observed; o != nil && o.Current.Model == "acp-reported" {
		t.Fatalf("reported model became output identity: %+v", o)
	}
	for _, a := range snap.Agents {
		if a.Observed != nil && a.Observed.Current.Model == "acp-reported" {
			t.Fatalf("reported model leaked into an agent observation: %+v", a)
		}
	}
}
