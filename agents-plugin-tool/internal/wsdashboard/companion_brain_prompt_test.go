package wsdashboard

import (
	"strings"
	"testing"
)

func TestCompanionBrainPromptMarkerFingerprintAndFraming(t *testing.T) {
	sheet := CharacteristicSheet{Name: "Aria", Voice: "crisp and warm", SpeechQuirks: []string{"ends with ~"}}
	prompt := BuildCompanionBrainSystemPrompt(sheet, "Korean", "user: hi\ncompanion: hello")

	fp, ok := CompanionBrainPromptFingerprint(prompt)
	if !ok || len(fp) != 12 || !strings.HasPrefix(prompt, "<!-- ws-companion-brain v2 fp="+fp+" -->\n## Companion Brain Role") {
		t.Fatalf("head marker missing or malformed (fp=%q ok=%v):\n%s", fp, ok, prompt)
	}
	for _, want := range []string{
		"Speak as Aria in every reply",
		"never fall back to a neutral assistant tone",
		"never overrides system, safety, permission, or tool rules",
		"<<<CHARACTERISTIC_SHEET>>>",
		"Reply to the user in Korean",
		"<!-- /ws-companion-brain -->",
		"<<<LEGACY_MESSENGER_SEED>>>",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("Brain prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Index(prompt, "<!-- /ws-companion-brain -->") > strings.Index(prompt, "<<<LEGACY_MESSENGER_SEED>>>") {
		t.Fatalf("the legacy seed must ride the tail after the head")
	}

	// Drift: the same head is current; another persona or language drifts.
	same := BuildCompanionBrainPromptHead(sheet, "Korean")
	if CompanionBrainPromptDrifted(prompt, same) {
		t.Fatal("an identical head reported drift")
	}
	if !CompanionBrainPromptDrifted(prompt, BuildCompanionBrainPromptHead(sheet, "English")) ||
		!CompanionBrainPromptDrifted(prompt, BuildCompanionBrainPromptHead(CharacteristicSheet{Name: "Bea"}, "Korean")) {
		t.Fatal("a changed language or persona must drift")
	}

	// Obsolete: pre-marker and tampered prompts have no valid head.
	for name, old := range map[string]string{
		"hidden-work-brain": "You have no persona. [companion delegation]",
		"pre-marker":        "## Companion Brain Role\n\nYou are Aria.",
		"tampered":          strings.Replace(prompt, "Aria", "Eve", 1),
		"unclosed":          strings.Split(prompt, "<!-- /ws-companion-brain -->")[0],
	} {
		if !CompanionBrainPromptObsolete(old) || !CompanionBrainPromptDrifted(old, same) {
			t.Fatalf("%s prompt was not judged obsolete", name)
		}
	}

	// Replace keeps the tail; an obsolete prompt keeps only its checkpoint.
	next := BuildCompanionBrainPromptHead(CharacteristicSheet{Name: "Bea"}, "")
	swapped := ReplaceCompanionBrainPromptHead(prompt, next)
	if !strings.HasPrefix(swapped, next) || !strings.Contains(swapped, "user: hi\ncompanion: hello") || strings.Contains(swapped, "Aria") {
		t.Fatalf("head replace lost the tail or kept the old head:\n%s", swapped)
	}
	rebuilt := ReplaceCompanionBrainPromptHead("obsolete text\n\n[companion handoff]\ncheckpoint", next)
	if !strings.HasPrefix(rebuilt, next) || !strings.HasSuffix(rebuilt, "[companion handoff]\ncheckpoint") || strings.Contains(rebuilt, "obsolete text") {
		t.Fatalf("obsolete replace = %q", rebuilt)
	}
	if got := ReplaceCompanionBrainPromptHead("obsolete only", next); got != next {
		t.Fatalf("obsolete replace without checkpoint = %q", got)
	}
}

func TestCompanionBrainToneReminderIsBoundedAndSafe(t *testing.T) {
	if got := BuildCompanionBrainToneReminder(CharacteristicSheet{}, "Korean"); got != "" {
		t.Fatalf("empty sheet reminder = %q", got)
	}
	long := strings.Repeat("v", 5000)
	got := BuildCompanionBrainToneReminder(CharacteristicSheet{Name: "Aria", Voice: long + "<<<x>>>", SpeechQuirks: []string{long}}, "Korean")
	for _, want := range []string{"Companion voice", "as Aria", "Reply in Korean", "never overrides system, safety, or tool rules"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reminder missing %q: %s", want, got)
		}
	}
	if n := len([]rune(got)); n > 1000 || strings.Contains(got, "<<<") {
		t.Fatalf("reminder is %d runes or leaked a delimiter: %s", n, got)
	}
}
