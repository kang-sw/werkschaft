package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const obsoleteBrainPrompt = "You have no persona. You are the hidden work brain behind the companion.\n[companion delegation] Execute briefs verbatim."

var hangul = regexp.MustCompile(`\p{Hangul}`)

func writeRepoWorkflowLang(t *testing.T, root, lang string) {
	t.Helper()
	dir := filepath.Join(root, ".ws-workflow")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := `{"overrides":{"workflow.lang":"` + lang + `"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
}

// lastInstructions sends one message to the Brain replyID (a hosted lead
// launches its process on first input), waits for the process, and returns the
// instructions.md text of the newest one.
func (f *companionFixture) lastInstructions(t *testing.T, replyID string) string {
	t.Helper()
	if _, err := f.agents.Send(replyID, "hello"); err != nil {
		t.Fatalf("send to Brain: %v", err)
	}
	var text string
	waitCompanionUntil(t, 5*time.Second, "a hosted process launched", func() bool {
		f.backend.mu.Lock()
		defer f.backend.mu.Unlock()
		if len(f.backend.procs) == 0 {
			return false
		}
		text = f.backend.procs[len(f.backend.procs)-1].instructions
		return text != ""
	})
	return text
}

func TestCompanionBrainRepoScopedKoreanActivatesVoiceOverlay(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	writeRepoWorkflowLang(t, f.root, "Korean")
	if got := f.rt.scopedWorkflowLang(f.daemon, f.root); got != "Korean" {
		t.Fatalf("scopedWorkflowLang(repo) = %q, want Korean", got)
	}
	if got := f.rt.scopedWorkflowLang(f.daemon, t.TempDir()); got != "" {
		t.Fatalf("scopedWorkflowLang(other root) = %q, want the empty global value", got)
	}

	info, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatalf("EnsureBrainSession: %v", err)
	}
	rec, ok := f.agents.CompanionRecord(info.ReplyID)
	if !ok {
		t.Fatal("missing Brain record")
	}
	if !hangul.MatchString(rec.CompanionSystemPrompt) {
		t.Fatalf("repo-scoped workflow.lang=Korean did not activate voice_by_lang[ko]:\n%s", rec.CompanionSystemPrompt)
	}
	if !strings.Contains(rec.CompanionSystemPrompt, "Reply to the user in Korean") {
		t.Fatalf("Brain prompt lacks the Korean reply line:\n%s", rec.CompanionSystemPrompt)
	}
	want := f.daemon.CompanionBrainPromptHead("Korean")
	if !strings.HasPrefix(rec.CompanionSystemPrompt, want) {
		t.Fatalf("Brain head differs from the Korean-scoped head")
	}
	if enHead := f.daemon.CompanionBrainPromptHead(""); hangul.MatchString(enHead) || enHead == want {
		t.Fatalf("an unscoped head must keep the English core")
	}
	instr := f.lastInstructions(t, info.ReplyID)
	if !strings.Contains(instr, "voice_by_lang") && !hangul.MatchString(instr) {
		t.Fatalf("instructions.md lacks the Korean voice:\n%s", instr)
	}
	if tone := f.rt.BrainToneReminder("Korean"); !strings.Contains(tone, "Companion voice") || !hangul.MatchString(tone) {
		t.Fatalf("tone reminder for Korean = %q", tone)
	}
	// The per-turn <ws-ambient> block of the message the Brain received
	// carries the tone reminder, resolved with the session's scoped language.
	// The first turn is delivered asynchronously, so poll for it.
	var sends []string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		f.backend.mu.Lock()
		if n := len(f.backend.procs); n > 0 {
			sends = f.backend.procs[n-1].receivedSends()
		}
		f.backend.mu.Unlock()
		if len(sends) > 0 {
			break
		}
	}
	if len(sends) == 0 || !strings.Contains(sends[0], "<ws-ambient>") || !strings.Contains(sends[0], "Companion voice") || !hangul.MatchString(sends[0]) {
		t.Fatalf("Brain turn lacks the per-turn Korean tone reminder: %q", sends)
	}
}

func TestCompanionBrainObsoletePromptHandoffAndPersonaFirst(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	// Seed a surviving Brain from before the persona-first prompt: the source
	// is detached so the launch itself does not refresh it.
	f.agents.SetCompanionPromptSource(nil)
	stale, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
		CompanionRole:         mcp.CompanionRoleWork,
		CompanionSystemPrompt: obsoleteBrainPrompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.agents.SetCompanionPromptSource(f.rt)
	if rec, _ := f.agents.CompanionRecord(stale.ID); !wsdashboard.CompanionBrainPromptObsolete(rec.CompanionSystemPrompt) {
		t.Fatalf("seed prompt should be obsolete: %q", rec.CompanionSystemPrompt)
	}

	info, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatalf("EnsureBrainSession: %v", err)
	}
	if info.ReplyID == stale.ID {
		t.Fatalf("an obsolete Brain was reattached instead of handed off")
	}
	if f.agents.IsConversationOpen(stale.ID) {
		t.Fatalf("the obsolete Brain %s stayed open", stale.ID)
	}
	rec, _ := f.agents.CompanionRecord(info.ReplyID)
	if wsdashboard.CompanionBrainPromptObsolete(rec.CompanionSystemPrompt) || strings.Contains(rec.CompanionSystemPrompt, "hidden work brain") {
		t.Fatalf("the replacement Brain carries an obsolete prompt:\n%s", rec.CompanionSystemPrompt)
	}
	instr := f.lastInstructions(t, info.ReplyID)
	persona, key := strings.Index(instr, "## Companion Brain Role"), strings.Index(instr, "Your ws session key is `")
	manual := strings.Index(instr, "workflow_manual")
	if key != 0 || persona < key || (manual >= 0 && persona > manual) {
		t.Fatalf("instructions.md must open with the key then the persona block: key=%d persona=%d manual=%d\n%s", key, persona, manual, instr)
	}
	if strings.Contains(instr, "hidden work brain") {
		t.Fatalf("instructions.md still carries the obsolete prompt:\n%s", instr)
	}

	// The fresh Brain is reused, not handed off again.
	again, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || again.ReplyID != info.ReplyID {
		t.Fatalf("second EnsureBrainSession = %+v, %v; want reuse of %s", again, err, info.ReplyID)
	}
}

func TestCompanionBrainStartReplacesObsoleteSurvivor(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	f.agents.SetCompanionPromptSource(nil)
	stale, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
		CompanionRole:         mcp.CompanionRoleWork,
		CompanionSystemPrompt: obsoleteBrainPrompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.agents.SetCompanionPromptSource(f.rt)
	f.rt.Start()
	waitCompanionUntil(t, 5*time.Second, "startup replaced the obsolete Brain", func() bool {
		id, _ := f.workIDs()
		return id != "" && id != stale.ID && !f.agents.IsConversationOpen(stale.ID) && f.daemon.CompanionBrainReplyID() == id
	})
}

func TestCompanionBrainLaunchNeverKeepsObsoletePrompt(t *testing.T) {
	// With the source installed, a launch rewrites an obsolete prompt before
	// instructions.md is composed: this is the single path compaction rotation,
	// harness switching, and --resume all take (startProcess -> startLead).
	f := newCompanionFixture(t, "agent")
	st, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
		CompanionRole:         mcp.CompanionRoleWork,
		CompanionSystemPrompt: obsoleteBrainPrompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	instr := f.lastInstructions(t, st.ID)
	if strings.Contains(instr, "hidden work brain") || !strings.Contains(instr, "## Companion Brain Role") {
		t.Fatalf("launch kept the obsolete prompt:\n%s", instr)
	}
	rec, _ := f.agents.CompanionRecord(st.ID)
	if wsdashboard.CompanionBrainPromptObsolete(rec.CompanionSystemPrompt) {
		t.Fatalf("the persisted prompt stayed obsolete: %q", rec.CompanionSystemPrompt)
	}
}

func TestCompanionBrainPersonaDriftPropagatesWithoutHandoff(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	info, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := f.agents.CompanionRecord(info.ReplyID)
	if hangul.MatchString(before.CompanionSystemPrompt) {
		t.Fatalf("test premise: unscoped launch must not carry Korean")
	}
	// workflow.lang changes in the repo layer (config.tune republishes every
	// lead's cached ambient lang, as done here): the persisted head follows on
	// the next handshake from that cache, with the same live session.
	writeRepoWorkflowLang(t, f.root, "Korean")
	f.agents.RefreshAmbient()
	again, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || again.ReplyID != info.ReplyID {
		t.Fatalf("drift must not restart the Brain: %+v, %v", again, err)
	}
	after, _ := f.agents.CompanionRecord(info.ReplyID)
	if !hangul.MatchString(after.CompanionSystemPrompt) || after.CompanionSystemPrompt == before.CompanionSystemPrompt {
		t.Fatalf("persisted prompt did not pick up the new language:\n%s", after.CompanionSystemPrompt)
	}
}
