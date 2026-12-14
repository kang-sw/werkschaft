package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const obsoleteBrainPrompt = "You have no persona. You are the hidden work brain behind the companion.\n[companion delegation] Execute briefs verbatim."

var hangul = regexp.MustCompile(`\p{Hangul}`)

func writeRepoWorkflowLang(t *testing.T, root, lang string) {
	t.Helper()
	// Use the config writer's synchronous snapshot publication before invoking
	// the one-shot persona hook; raw file writes await native watcher delivery.
	resolver := wsconfig.NewResolver(wsconfig.Options{RepoRoot: root}, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowLang, lang, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeRepo}); err != nil {
		t.Fatal(err)
	}
}

func (f *companionFixture) brainDiag(replyID string) string {
	f.backend.mu.Lock()
	procCount := len(f.backend.procs)
	var last *companionTestProc
	if procCount > 0 {
		last = f.backend.procs[procCount-1]
	}
	f.backend.mu.Unlock()

	var lastSends, lastInstrLen int
	if last != nil {
		lastSends = len(last.receivedSends())
		lastInstrLen = len(last.instructions)
	}
	lang := f.rt.scopedWorkflowLang(f.daemon, f.root)
	st, err := f.agents.Get(replyID)
	if err != nil {
		return fmt.Sprintf("replyID=%s agents.Get err=%v procs=%d lastSends=%d lastInstrLen=%d lang=%q",
			replyID, err, procCount, lastSends, lastInstrLen, lang)
	}
	return fmt.Sprintf("replyID=%s status=%s process=%v held=%d lastError=%q procs=%d lastSends=%d lastInstrLen=%d lang=%q",
		replyID, st.Status, st.Process, st.Held, st.Error, procCount, lastSends, lastInstrLen, lang)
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
	waitCompanionUntilDiag(t, 5*time.Second, "a hosted process launched", func() bool {
		f.backend.mu.Lock()
		defer f.backend.mu.Unlock()
		if len(f.backend.procs) == 0 {
			return false
		}
		text = f.backend.procs[len(f.backend.procs)-1].instructions
		return text != ""
	}, func() string { return f.brainDiag(replyID) })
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
	if !strings.Contains(instr, "<<<CHARACTERISTIC_SHEET>>>") || !hangul.MatchString(instr) {
		t.Fatalf("instructions.md lacks the Korean characteristic sheet:\n%s", instr)
	}
	// Per-turn <ws-ambient> must NOT inject a redundant/truncated Companion voice
	// tone reminder; the system prompt's <<<CHARACTERISTIC_SHEET>>> is the sole
	// persona authority.
	var sends []string
	wstestutil.Wait(t, "Brain turn received by hosted process", func() (bool, string) {
		f.backend.mu.Lock()
		if n := len(f.backend.procs); n > 0 {
			sends = f.backend.procs[n-1].receivedSends()
		}
		f.backend.mu.Unlock()
		return len(sends) > 0, f.brainDiag(info.ReplyID)
	})
	if len(sends) == 0 || !strings.Contains(sends[0], "<ws-ambient>") || !strings.Contains(sends[0], "Respond to the user in Korean") {
		t.Fatalf("Brain turn lacks workflow.lang ambient: %q", sends)
	}
	if strings.Contains(sends[0], "Companion voice") {
		t.Fatalf("Brain per-turn <ws-ambient> must not carry Companion voice reminder: %q", sends)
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

func TestCompanionBrainPersonaChangeHookRotatesLiveBrainMechanically(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	f.daemon.SetCompanionPersonaChanged(f.rt.OnPersonaChanged)

	info, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	// Launch the live Brain process and settle its initial turn idle.
	instr1 := f.lastInstructions(t, info.ReplyID)
	if !strings.Contains(instr1, "<<<CHARACTERISTIC_SHEET>>>") {
		t.Fatalf("initial instructions.md missing characteristic sheet:\n%s", instr1)
	}
	f.backend.mu.Lock()
	p1 := f.backend.procs[len(f.backend.procs)-1]
	f.backend.mu.Unlock()
	waitCompanionUntilDiag(t, 5*time.Second, "initial turn delivered", func() bool {
		return len(p1.receivedSends()) == 1
	}, func() string { return f.brainDiag(info.ReplyID) })
	p1.emitEvent(wsagent.Event{TurnEnd: true})
	waitCompanionUntilDiag(t, 5*time.Second, "brain settled idle", func() bool {
		st, err := f.agents.Get(info.ReplyID)
		return err == nil && st.Status == wsagent.StatusIdle
	}, func() string { return f.brainDiag(info.ReplyID) })

	// Change repo workflow.lang -> triggers OnPersonaChanged -> mechanical
	// rotation spawns a fresh process carrying the Korean voice_by_lang sheet
	// without emitting any autonomous turn (resume=false).
	writeRepoWorkflowLang(t, f.root, "Korean")
	f.rt.OnPersonaChanged()
	waitCompanionUntilDiag(t, 5*time.Second, "mechanical rotation launched fresh Brain process", func() bool {
		f.backend.mu.Lock()
		defer f.backend.mu.Unlock()
		return len(f.backend.procs) == 2
	}, func() string { return f.brainDiag(info.ReplyID) })
	f.backend.mu.Lock()
	p2 := f.backend.procs[1]
	f.backend.mu.Unlock()
	if !hangul.MatchString(p2.instructions) || !strings.Contains(p2.instructions, "Reply to the user in Korean") {
		t.Fatalf("rotated instructions.md missing Korean voice overlay:\n%s", p2.instructions)
	}
	if len(p2.receivedSends()) != 0 {
		t.Fatalf("rotated idle Brain must not emit an autonomous turn, got %d sends", len(p2.receivedSends()))
	}

	// Repeating OnPersonaChanged with unchanged persona is a no-op (fingerprint guard).
	if err := f.rt.RefreshBrainPersona(); err != nil {
		t.Fatalf("RefreshBrainPersona(unchanged): %v", err)
	}
	f.backend.mu.Lock()
	procCount := len(f.backend.procs)
	f.backend.mu.Unlock()
	if procCount != 2 {
		t.Fatalf("unchanged persona unexpectedly rotated Brain: procs=%d", procCount)
	}
}
