package wsdoc

import (
	"strings"
	"testing"
)

func phaseScanFixture(body string) string {
	return "---\ntitle: t\n---\n\n# T\n\n" + body
}

func TestTicketPhaseScanNestedResultStaysUnresolved(t *testing.T) {
	raw := phaseScanFixture("### Phase 1: a\n\nwork\n\n#### Result\n\ndone\n")
	phases, any := ticketPhases(raw)
	if len(phases) != 1 || phases[0].ResultPresent || any {
		t.Fatalf("phases=%+v any=%v", phases, any)
	}
	tip := ticketUnresolvedPhaseWarning(raw, true)
	if !strings.Contains(tip, "nested `#### Result` at line 11") || !strings.Contains(tip, "promote it to") {
		t.Fatalf("tip=%q", tip)
	}
	warn := ticketUnresolvedPhaseWarning(raw, false)
	if !strings.Contains(warn, "nested `#### Result` at line 11") || strings.Contains(warn, "promote") {
		t.Fatalf("warn=%q", warn)
	}
}

func TestTicketPhaseScanResolutionAndPlainWording(t *testing.T) {
	raw := phaseScanFixture("### Phase 1: a\n\n### Result (abc) - 2026-12-26\n\n### Phase 2: b\n\n### Phase 3: c [dropped]\n")
	got := ticketUnresolvedPhaseWarning(raw, true)
	if !strings.Contains(got, "no ### Result before close): ### Phase 2: b") || strings.Contains(got, "Phase 1") || strings.Contains(got, "Phase 3") || strings.Contains(got, "nested") {
		t.Fatalf("got=%q", got)
	}
	if ticketUnresolvedPhaseWarning(phaseScanFixture("### Phase 1: a\n\n### Result (abc) - 2026-12-26\n"), true) != "" {
		t.Fatal("resolved phase must not warn")
	}
}

func TestTicketPhaseScanResultUnderLaterPhaseDoesNotResolveEarlier(t *testing.T) {
	for _, h := range []string{"### Result (a) - 2026-12-26", "#### Result"} {
		raw := phaseScanFixture("### Phase 1: a\n\n### Phase 2: b\n\n" + h + "\n")
		phases, _ := ticketPhases(raw)
		if phases[0].ResultPresent {
			t.Fatalf("%q resolved phase 1", h)
		}
		if !strings.Contains(ticketUnresolvedPhaseWarning(raw, true), "### Phase 1: a") {
			t.Fatalf("%q: phase 1 not reported", h)
		}
	}
}

func TestTicketPhaseScanFencedAndQuotedIgnored(t *testing.T) {
	raw := phaseScanFixture("### Phase 1: a\n\n```\n### Result (a) - 2026-12-26\n#### Result\n```\n\n> ### Result (a) - 2026-12-26\n> #### Result\n")
	phases, any := ticketPhases(raw)
	if phases[0].ResultPresent || any {
		t.Fatalf("phases=%+v any=%v", phases, any)
	}
	got := ticketUnresolvedPhaseWarning(raw, true)
	if strings.Contains(got, "nested") || !strings.Contains(got, "### Phase 1: a") {
		t.Fatalf("got=%q", got)
	}
}

func TestTicketPhaseScanUnclosedFenceHidesLaterResult(t *testing.T) {
	raw := phaseScanFixture("### Phase 1: a\n\n```\nopen\n\n### Result (a) - 2026-12-26\n")
	phases, _ := ticketPhases(raw)
	if phases[0].ResultPresent {
		t.Fatal("result after unclosed fence must not resolve")
	}
	if !strings.Contains(ticketUnresolvedPhaseWarning(raw, true), "### Phase 1: a") {
		t.Fatal("phase must be reported")
	}
}

func TestTicketPhaseScanAgreesWithTicketPhases(t *testing.T) {
	fixtures := []string{
		"### Phase 1: a\n\n### Result (a) - 2026-12-26\n### Phase 2: b [dropped]\n### Phase 3: c\n#### Result\n",
		"### Phase 1: a\n```\n### Result (a) - 2026-12-26\n```\n### Phase 2: b\n### Result (b) - 2026-12-26\n",
		"no phases\n",
	}
	for _, f := range fixtures {
		raw := phaseScanFixture(f)
		phases, _ := ticketPhases(raw)
		warn := ticketUnresolvedPhaseWarning(raw, false)
		for _, p := range phases {
			want := !p.ResultPresent && !strings.Contains(p.Heading, "[dropped]")
			if got := strings.Contains(warn, "### "+p.Heading); got != want {
				t.Fatalf("fixture %q phase %q: listed=%v want=%v warn=%q", f, p.Heading, got, want, warn)
			}
		}
	}
}
