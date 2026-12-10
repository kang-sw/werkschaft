package wsagent

import (
	"context"
	"testing"
)

// A committed harness switch clears the source harness's ACP reported model
// from the published Host, even when no other retired host state was set.
func TestSwitchHarnessClearsReportedModel(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendClaude, LeadOptions{Model: "claude-opus-4-6", Effort: "high"})
	env.sendAndSettle(st.ID, "hello", env.claude, "claude-sid-1")
	c := env.runner.resident(st.ID)
	if c == nil {
		t.Fatal("resident conv missing")
	}
	c.do(func() { c.handle(Event{ReportedModel: "acp-source-model"}) })
	var before string
	c.do(func() {
		if h := c.live.st.Snapshot(env.now.UnixMilli()).Host; h != nil {
			before = h.ReportedModel
		}
	})
	if before != "acp-source-model" {
		t.Fatalf("reported model not published before the switch: %q", before)
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "gpt-5-codex", Effort: "medium"}); err != nil {
		t.Fatalf("SwitchHarness: %v", err)
	}
	var after, field string
	c.do(func() {
		field = c.reportedModel
		if h := c.live.st.Snapshot(env.now.UnixMilli()).Host; h != nil {
			after = h.ReportedModel
		}
	})
	if field != "" || after != "" {
		t.Fatalf("reported model survived the switch: conv %q, host %q", field, after)
	}
}
