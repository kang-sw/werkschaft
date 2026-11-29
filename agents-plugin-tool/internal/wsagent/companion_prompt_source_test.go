package wsagent

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type fakePromptSource struct {
	head       string
	tone       string
	langs      atomic.Pointer[string]
	launchHead atomic.Int32 // BrainPromptHead calls (may read config)
	langHead   atomic.Int32 // BrainPromptHeadForLang calls (memory only)
}

func (s *fakePromptSource) BrainPromptHead(string) string {
	s.launchHead.Add(1)
	return s.head
}
func (s *fakePromptSource) BrainPromptHeadForLang(string) string {
	s.langHead.Add(1)
	return s.head
}
func (s *fakePromptSource) BrainToneReminder(lang string) string {
	s.langs.Store(&lang)
	return s.tone
}

func brainHead(name string) string {
	return wsdashboard.BuildCompanionBrainPromptHead(wsdashboard.CharacteristicSheet{Name: name, Voice: "crisp"}, "")
}

func TestComposeLeadInstructionsPutsBrainPersonaBeforeManual(t *testing.T) {
	dir := t.TempDir()
	head := brainHead("Aria")
	workRec := Record{WSKey: "brain-key", Backend: BackendClaude, Lead: true, CompanionRole: companionRoleWork, CompanionSystemPrompt: head}
	path, err := composeLeadInstructions(dir, workRec, "# Full Lead Workflow Manual\nFollow tickets.", "Use ws/agent.spawn.", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	key := strings.Index(text, "Your ws session key is `brain-key`")
	persona := strings.Index(text, "## Companion Brain Role")
	manual := strings.Index(text, "# Full Lead Workflow Manual")
	steer := strings.Index(text, "Use ws/agent.spawn.")
	if key != 0 || persona < 0 || manual < 0 || steer < 0 {
		t.Fatalf("missing parts: key=%d persona=%d manual=%d steer=%d\n%s", key, persona, manual, steer, text)
	}
	if !(key < persona && persona < steer && persona < manual) {
		t.Fatalf("persona block must lead, right after the key sentence: key=%d persona=%d steer=%d manual=%d", key, persona, steer, manual)
	}
	if strings.Count(text, "## Companion Brain Role") != 1 {
		t.Fatalf("persona block duplicated:\n%s", text)
	}

	// A non-Brain lead keeps the plain key + manual layout.
	plain, err := composeLeadInstructions(t.TempDir(), Record{WSKey: "k", Backend: BackendClaude, Lead: true, CompanionSystemPrompt: head}, "# Manual", "", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(plain)
	if strings.Contains(string(raw), "## Companion Brain Role") {
		t.Fatalf("a non-companion-work lead must not carry the Brain persona:\n%s", raw)
	}
	if got := combineLeadManualAndAddendum("# Manual", "## Persona"); got != "## Persona\n\n# Manual" {
		t.Fatalf("combineLeadManualAndAddendum = %q, want addendum first", got)
	}
}

func TestCompanionBrainPromptRefreshOnLaunch(t *testing.T) {
	fresh := brainHead("Aria")
	src := &fakePromptSource{head: fresh}
	r := NewRunner(Options{})
	r.SetCompanionPromptSource(src)

	obsoleteWithCheckpoint := "You have no persona. [companion delegation]\n\n[companion handoff]\ncheckpoint body"
	rec := Record{CompanionRole: companionRoleWork, CompanionSystemPrompt: obsoleteWithCheckpoint}
	got, changed := r.refreshedCompanionPrompt(rec)
	if !changed || !strings.HasPrefix(got, fresh) || strings.Contains(got, "You have no persona") {
		t.Fatalf("obsolete prompt kept after refresh: %q", got)
	}
	if !strings.Contains(got, "[companion handoff]\ncheckpoint body") {
		t.Fatalf("refresh dropped the handoff checkpoint: %q", got)
	}

	// A drifted (older persona) head is swapped; the tail survives.
	older := brainHead("Old") + "\nRecent prior Companion Messenger history\n"
	got, changed = r.refreshedCompanionPrompt(Record{CompanionRole: companionRoleWork, CompanionSystemPrompt: older})
	if !changed || !strings.HasPrefix(got, fresh) || !strings.HasSuffix(got, "Recent prior Companion Messenger history\n") {
		t.Fatalf("drifted head not replaced with tail kept: %q", got)
	}

	// An up-to-date prompt, a non-Brain record, or no source leaves it alone.
	if _, changed = r.refreshedCompanionPrompt(Record{CompanionRole: companionRoleWork, CompanionSystemPrompt: fresh}); changed {
		t.Fatal("a fresh prompt was rewritten")
	}
	if _, changed = r.refreshedCompanionPrompt(Record{CompanionRole: "companion-body", CompanionSystemPrompt: "x"}); changed {
		t.Fatal("a non-Brain record was rewritten")
	}
	r.SetCompanionPromptSource(nil)
	if _, changed = r.refreshedCompanionPrompt(rec); changed {
		t.Fatal("a runner without a source rewrote the prompt")
	}
}

func TestCompanionBrainHandshakeRefreshUsesCachedLangOnly(t *testing.T) {
	src := &fakePromptSource{head: brainHead("Aria")}
	r := NewRunner(Options{})
	r.SetCompanionPromptSource(src)
	rec := Record{CompanionRole: companionRoleWork, CompanionSystemPrompt: brainHead("Old")}

	lang := "Korean"
	if _, changed := r.refreshedCompanionPromptFor(rec, &lang); !changed {
		t.Fatal("a drifted head was not refreshed from the cached lang")
	}
	if src.launchHead.Load() != 0 || src.langHead.Load() != 1 {
		t.Fatalf("handshake refresh must read memory only: launch=%d lang=%d", src.launchHead.Load(), src.langHead.Load())
	}
	if _, changed := r.refreshedCompanionPrompt(rec); !changed || src.launchHead.Load() != 1 {
		t.Fatalf("a launch refresh resolves the root-scoped head: changed=%v launch=%d", changed, src.launchHead.Load())
	}
}

func TestCompanionBrainTurnCarriesToneReminderInAmbient(t *testing.T) {
	r := NewRunner(Options{})
	src := &fakePromptSource{tone: "Companion voice: stay as Aria."}
	r.SetCompanionPromptSource(src)
	block := ambientBlock(WorkflowLanguageInstruction("Korean"))
	lang := "Korean"

	brain := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude, CompanionRole: companionRoleWork}, ambient: block}
	brain.ambientLang.Store(&lang)
	got := brain.turnInput("hello", false)
	if strings.Count(got, "<ws-ambient>") != 1 || !strings.Contains(got, "Companion voice: stay as Aria.") || !strings.Contains(got, "Respond to the user in Korean") {
		t.Fatalf("Brain turn lacks the tone reminder in one ambient block: %q", got)
	}
	if !strings.HasSuffix(got, "</ws-ambient>") || !strings.HasPrefix(got, "hello\n\n<ws-ambient>") {
		t.Fatalf("ambient must stay last: %q", got)
	}
	if l := src.langs.Load(); l == nil || *l != "Korean" {
		t.Fatalf("tone reminder resolved with lang %v, want the session's scoped Korean", l)
	}
	// With no workflow.lang block, the reminder still stands alone.
	bare := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude, CompanionRole: companionRoleWork}}
	if got := bare.turnInput("hi", false); !strings.Contains(got, "<ws-ambient>\nCompanion voice: stay as Aria.\n</ws-ambient>") {
		t.Fatalf("bare Brain turn = %q", got)
	}
	// Other leads and workers never receive it.
	other := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude}, ambient: block}
	if got := other.turnInput("hello", false); strings.Contains(got, "Companion voice") {
		t.Fatalf("a regular lead received the Brain tone reminder: %q", got)
	}
}
