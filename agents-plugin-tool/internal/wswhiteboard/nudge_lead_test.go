package wswhiteboard

import (
	"strings"
	"testing"
	"time"
)

func TestApplyLeadNudgesOnlyWhenTheLeadReadsTheResult(t *testing.T) {
	seed := func() *State {
		st := new(State)
		var commands strings.Builder
		for _, name := range []string{"s1", "s2", "s3", "s4", "s5"} {
			commands.WriteString(`<wb:topic name="` + name + `"><wb:log>old</wb:log></wb:topic>`)
		}
		applyAt(t, st, commands.String(), testNow)
		return st
	}
	later := testNow.Add(2 * time.Hour)
	const write = `<wb:topic name="s1"><wb:log>new</wb:log></wb:topic>`
	for _, tc := range []struct {
		name string
		env  Env
	}{{"skip", Env{Now: later, SkipLeadNudges: true}}, {"status", Env{Now: later, StatusAuthor: "runner"}}} {
		st := seed()
		out, problems := Apply(st, write, tc.env)
		if len(problems) > 0 {
			t.Fatalf("%s: %v", tc.name, problems)
		}
		if len(out.LeadNudges) != 0 || st.StaleNudgeRevision != "" || strings.Contains(out.Info, "s2, s3") {
			t.Fatalf("%s: nudges %q, receipt %q, info %q", tc.name, out.LeadNudges, st.StaleNudgeRevision, out.Info)
		}
	}
	st := seed()
	out := applyAt(t, st, write, later)
	if len(out.LeadNudges) != 1 || !strings.Contains(out.Info, out.LeadNudges[0]) || st.StaleNudgeRevision == "" {
		t.Fatalf("lead write: nudges %q, info %q, receipt %q", out.LeadNudges, out.Info, st.StaleNudgeRevision)
	}
}
