package wsagent

import (
	"strings"
	"testing"
)

func TestParsePlaybookSpec(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		spec string
		want PlaybookSpec
	}{
		{"ticket-worker", PlaybookSpec{Stem: "ticket-worker"}},
		{"ops-runner:ops", PlaybookSpec{Stem: "ops-runner", Group: "ops"}},
		{"ops-runner:ops:small", PlaybookSpec{Stem: "ops-runner", Group: "ops", Size: "small"}},
		{"ticket-selector:triage", PlaybookSpec{Stem: "ticket-selector", Group: "triage"}},
		{"ticket-selector:triage:small", PlaybookSpec{Stem: "ticket-selector", Group: "triage", Size: "small"}},
		{"ticket-worker:large", PlaybookSpec{Stem: "ticket-worker", Size: "large"}},
		{"ticket-worker:design", PlaybookSpec{Stem: "ticket-worker", Group: "design"}},
		{"ticket-worker:design:xlarge", PlaybookSpec{Stem: "ticket-worker", Group: "design", Size: "xlarge"}},
		{"x:explore:small", PlaybookSpec{Stem: "x", Group: "explore", Size: "small"}},
	} {
		got, err := ParsePlaybookSpec(tc.spec)
		if err != nil || got != tc.want {
			t.Errorf("ParsePlaybookSpec(%q) = %+v, %v; want %+v", tc.spec, got, err, tc.want)
		}
	}
	for _, spec := range []string{
		"", ":design", "x:", "x::large", "x:design:", "x:bogus", "x:large:design",
		"x:ops:explore", "x:small:ops", "x:triage:explore", "x:small:triage", "x:design:large:small", "x:design:implement", "x:large:small", "x:opus",
	} {
		if got, err := ParsePlaybookSpec(spec); err == nil {
			t.Errorf("ParsePlaybookSpec(%q) = %+v, want an error", spec, got)
		}
	}
	if _, err := ParsePlaybookSpec("x:large:design"); err == nil || !strings.Contains(err.Error(), "after the size") {
		t.Errorf("reversed spec error = %v", err)
	}
}

func TestPlaybookSpawnRequestValidateCarriesGroup(t *testing.T) {
	t.Parallel()
	req := AgentPlaybookSpawnRequest{Playbook: "ticket-worker:design:large", Prompt: "go"}
	ref, err := req.Validate()
	if err != nil || ref != (AgentPlaybookRef{Stem: "ticket-worker", Group: "design", Size: "large"}) {
		t.Fatalf("ref = %+v, %v", ref, err)
	}
	for _, bad := range []string{"a/b:large", "..:design", "x:large:design", "x:y"} {
		req := AgentPlaybookSpawnRequest{Playbook: bad, Prompt: "go"}
		if _, err := req.Validate(); err == nil {
			t.Errorf("Validate(%q) accepted", bad)
		}
	}
}
