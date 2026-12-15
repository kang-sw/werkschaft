package wsagent

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
)

func withLeadSplit(base string) string {
	const split = "Place <ws:split/> on its own line in a reply to render separate chat bubbles when covering distinct topics or separating a status summary from a follow-up question; omit it for single-topic replies and never place it inside code blocks."
	return strings.TrimRight(base, "\n") + "\n\n" + split + "\n" + `In hosted chat replies, <ws:view> renders directly for structured explanations; start <ws:view> at column 0, outside code fences.
Inside <wb:panel>, wrap the view in <wb:raw>...</wb:raw>, with <ws:view> on its own line.
Use <v:article>, <v:beat num="01" title="...">, <v:lead>, <v:compare>, <v:deep>, <v:mermaid> for diagrams, and <v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart> (inline data.values only) for charts; Markdown is enabled inside <v:article>.
Read ws/convention.read(name: "ws-view") only for advanced tags or state expressions.` + "\n"
}

type fakePromptSource struct {
	mu         sync.Mutex
	head       string
	launchHead atomic.Int32 // BrainPromptHead calls (may read config)
	langHead   atomic.Int32 // BrainPromptHeadForLang calls (memory only)
}

func (s *fakePromptSource) setHead(head string) {
	s.mu.Lock()
	s.head = head
	s.mu.Unlock()
}

func (s *fakePromptSource) BrainPromptHead(string) string {
	s.launchHead.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.head
}
func (s *fakePromptSource) BrainPromptHeadForLang(string) string {
	s.langHead.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.head
}

func brainHead(name string) string {
	return wsdashboard.BuildCompanionBrainPromptHead(wsdashboard.CharacteristicSheet{Name: name, Voice: "crisp"}, "")
}

func TestComposeLeadInstructionsPutsBrainPersonaBeforeManual(t *testing.T) {
	t.Parallel()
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
	if strings.Count(text, "<ws:split/>") != 1 {
		t.Fatal("Brain instructions must contain only the Brain's split guidance")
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
	if !strings.HasSuffix(string(raw), withLeadSplit("# Manual")) {
		t.Fatal("hosted Lead instructions lack the reply split guidance")
	}
	for _, want := range []string{"<v:article>", `ws/convention.read(name: "ws-view")`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("hosted Lead instructions missing %q", want)
		}
	}
	if got := combineLeadManualAndAddendum("# Manual", "## Persona"); got != "## Persona\n\n# Manual" {
		t.Fatalf("combineLeadManualAndAddendum = %q, want addendum first", got)
	}
}

func TestReplySplitGuidanceExcludedFromEmptyBrainAndSubagent(t *testing.T) {
	t.Parallel()
	emptyBrain, err := composeLeadInstructions(t.TempDir(), Record{WSKey: "k", Lead: true, CompanionRole: companionRoleWork}, "# Manual", "", true)
	if err != nil {
		t.Fatal(err)
	}
	subagent, err := composeInstructions(t.TempDir(), Record{WSKey: "child"}, Profile{}, PermissionWorkdirWrite, "Follow the task.", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{emptyBrain, subagent} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "<ws:split/>") {
			t.Fatalf("hosted Lead guidance leaked into %s", path)
		}
	}
}

func TestCompanionBrainPromptRefreshOnLaunch(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestCompanionBrainTurnOmitsToneReminderFromAmbient(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{})
	src := &fakePromptSource{head: brainHead("Aria")}
	r.SetCompanionPromptSource(src)
	block := ambientBlock(WorkflowLanguageInstruction("Korean"))
	lang := "Korean"

	brain := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude, CompanionRole: companionRoleWork}, ambient: block}
	brain.ambientLang.Store(&lang)
	got := brain.turnInput("hello", false)
	if strings.Contains(got, "Companion voice") {
		t.Fatalf("Brain per-turn <ws-ambient> must not inject Companion voice reminder: %q", got)
	}
	if strings.Count(got, "<ws-ambient>") != 1 || !strings.Contains(got, "Respond to the user in Korean") {
		t.Fatalf("Brain turn must keep workflow.lang ambient intact: %q", got)
	}
	if !strings.HasSuffix(got, "</ws-ambient>") || !strings.HasPrefix(got, "hello\n\n<ws-ambient>") {
		t.Fatalf("ambient must stay last: %q", got)
	}
	// With no workflow.lang block and no live source, no <ws-ambient> is added.
	bare := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude, CompanionRole: companionRoleWork}}
	if got := bare.turnInput("hi", false); got != "hi" {
		t.Fatalf("bare Brain turn = %q, want %q", got, "hi")
	}
}

func withWhiteboardLeadSplit(base string) string {
	convention, err := wsdoc.ReadConvention("ws-view")
	if err != nil {
		panic(err)
	}
	text := withLeadSplit(base)
	start := strings.Index(text, "\nIn hosted chat replies,")
	return text[:start] + "\n\n" + strings.TrimSpace(convention) + "\n"
}
