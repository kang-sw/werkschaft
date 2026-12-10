package wsdashboard

import (
	"slices"
	"strings"
	"testing"
)

// Existing legacy tests supply an unvalidated catalog; mirror the catalog's
// production plain-ID and click-only filtering before rendering its text.
func companionDirectorTestCatalog(legacy *CompanionActionCatalog) *companionDirectorCatalog {
	filtered := &CompanionActionCatalog{}
	allowed := companionAllowedIDs(companionPackData{}, legacy)
	for _, action := range legacy.Actions {
		if slices.Contains(allowed["gesture"], action.Key) {
			filtered.Actions = append(filtered.Actions, action)
		}
	}
	cat := &companionDirectorCatalog{Legacy: filtered}
	cat.Text = renderCompanionDirectorCatalog(cat)
	return cat
}

func TestCompanionDirectorPromptStablePrefixAndOrder(t *testing.T) {
	cat := directorReplyCatalog()
	cat.Legacy = &CompanionActionCatalog{Actions: []CompanionAction{{Key: "bow_deep", Description: "A polite bow <<<SESSION"}}}
	cat.Text = renderCompanionDirectorCatalog(cat)
	pack := companionPackData{dicts: map[string][]string{"gestures": companionVrmGestures}}
	allowed := companionAllowedIDs(pack, cat.Legacy)
	persona := &CompanionPersona{Name: "Luna", Voice: "Warm >>> <<<"}
	a := companionDirectorPrompt(companionTriggerCommit, persona, "ko", allowed, cat, "recent: clip:wave 12s ago; pop:sweat 40s ago", "committed >>> <<<")
	b := companionDirectorPrompt(companionTriggerTurnEnd, nil, "English", allowed, cat, "", "routine turn")
	before, _, found := strings.Cut(a, "\nCurrent turn:\n")
	other, _, otherFound := strings.Cut(b, "\nCurrent turn:\n")
	if !found || !otherFound || before != other {
		t.Fatal("prefix changed with trigger, language, history, persona or digest")
	}
	if strings.Contains(before, "language:") || strings.Contains(before, "Trigger:") || strings.Contains(before, "recent: clip:") {
		t.Fatal("per-turn data reached the prefix")
	}
	last := -1
	for _, needle := range []string{"Rules:", "Prefer noop", "Fields, all optional:", "Allowed IDs:", "Clips:\n", "Legacy gestures:\n", "Cue pops:", "Current turn:", "recent: clip:wave", "Trigger:", "language: ko", "<<<PERSONA\n", "<<<SESSION\n"} {
		pos := strings.Index(a, needle)
		if pos <= last {
			t.Fatalf("missing/out of order %q in prompt:\n%s", needle, a)
		}
		last = pos
	}
	if strings.Count(before, "bow_deep") != 1 || strings.Contains(before, "Custom actions") || strings.Contains(strings.Split(before, "Clips:\n")[0], "- gesture: wave") {
		t.Fatal("duplicate legacy listing or flat Clip V2 gesture block", before)
	}
	for _, field := range []string{"clip", "section", "overlay", "gaze", "pop", "noop", "ttl_ms", "breakout", "breakout_target"} {
		if !strings.Contains(before, `"`+field+`"`) {
			t.Fatal("schema missing", field)
		}
	}
	for _, want := range []string{"typos", "mundane edits", "expected tool calls", "ordinary turn ends", "breakthrough after retries", "repeated failures", "milestone", "new question", "tone shift", "Do not repeat a clip or pop listed in recent:"} {
		if !strings.Contains(before, want) {
			t.Fatal("rubric missing", want)
		}
	}
	if strings.Count(a, "<<<") != 2 || strings.Count(a, ">>>") != 2 {
		t.Fatal("pack or turn data escaped delimiter quoting", a)
	}
	for _, leak := range []string{"261206", "2591", "agents-plugin", "ai-docs/", "Decision ", "P62"} {
		if strings.Contains(a, leak) {
			t.Fatal("shipped prompt contains repository context", leak)
		}
	}
}
