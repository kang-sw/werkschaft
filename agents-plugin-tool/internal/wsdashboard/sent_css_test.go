package wsdashboard

import (
	"strings"
	"testing"
)

// TestSentStateDimsAckAndCheckRows pins the sent and held dimming to the
// board's own row classes: ack rows (.arow) and check rows (.ckrow), whose
// sent-sent / sent-held classes applySent sets. .aline is the agents
// panel's row wrapper, never a board item, so a rule on it dims nothing.
func TestSentStateDimsAckAndCheckRows(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, row := range []string{".arow", ".ckrow"} {
		for _, want := range []string{
			row + ".sent-sent .why, " + row + ".sent-sent input",
			row + ".sent-held .why, " + row + ".sent-held input",
			row + ".sent-sent .head .title",
			row + ".sent-held .head .title",
			row + ":is(.sent-sent, .sent-held):focus-within :is(.why, input, .head .title)",
		} {
			if !strings.Contains(css, want) {
				t.Errorf("dashboard.css lacks %q", want)
			}
		}
	}
	if strings.Contains(css, ".aline.sent-") || strings.Contains(css, ".aline:is(.sent-") {
		t.Error("dashboard.css dims the agents panel's .aline as if it were a board row")
	}
}

// TestHchipsTopicChipStacksAndWrapsNote pins the conversation-bubble topic
// chip layout: .hchips .achip.tchip stacks its single-line [topic] header above
// a full-width wrapped .anote body when non-empty, hides empty .anote nodes,
// and leaves composer .cchips .achip.tchip compact single-line pill rules intact.
func TestHchipsTopicChipStacksAndWrapsNote(t *testing.T) {
	traceCSS := mustAsset(t, "dashboard-conv-trace.css") + mustAsset(t, "dashboard-conv-trace-grid.css")
	for _, want := range []string{
		".hchips { display: flex; flex-wrap: wrap; align-items: flex-start;",
		".hchips .achip.tchip:has(> .anote:not(:empty)) { flex-direction: column; align-items: flex-start; border-radius: 10px; padding: 5px 9px; }",
		".hchips .achip.tchip > b { white-space: nowrap; max-width: 100%; overflow: hidden; text-overflow: ellipsis; }",
		".hchips .achip.tchip > .anote { max-width: none; width: 100%; white-space: pre-wrap; overflow-wrap: anywhere; overflow: visible; text-overflow: clip; color: var(--wb-fg); }",
		".hchips .achip.tchip > .anote:empty { display: none; }",
	} {
		if !strings.Contains(traceCSS, want) {
			t.Errorf("dashboard-conv-trace.css lacks %q", want)
		}
	}

	composerCSS := mustAsset(t, "dashboard-composer-input.css")
	if !strings.Contains(composerCSS, ".achip .anote { color: var(--wb-muted-fg); min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 22ch; }") {
		t.Error("dashboard-composer-input.css no longer keeps compact single-line .achip .anote defaults for .cchips")
	}
}
