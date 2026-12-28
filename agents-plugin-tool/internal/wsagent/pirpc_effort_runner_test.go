package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Runner-level pi-rpc effort fallback through the controlled fixture:
// every retry must restore the verified pre-prompt checkpoint, learn,
// set the live effort, and re-send the identical prompt inside the
// same logical turn — with no intermediate failure settlement and no
// queued input admitted in between.

const (
	piEffortRunnerListErr = "reasoning.effort must be one of [low, medium, high]"
	piEffortRunnerNoList  = "reasoning.effort unsupported"
	piEffortRunnerOffOnly = "reasoning is not supported"
)

func piEffortRunnerNoListErr(stage string) string {
	return stage + ": reasoning.effort unsupported"
}

func TestPiRPCEffortRunnerFixtureRejectsStaleCheckpoint(t *testing.T) {
	s := newPiEffortSession()
	cpA := s.prompt("task")
	if cpA["leafId"] == "" {
		t.Fatalf("missing first checkpoint %v", cpA)
	}
	s.appendAssistant("attempt one failed")
	rawA, _ := json.Marshal(cpA)
	if !s.restore(rawA) {
		t.Fatal("fresh checkpoint restore rejected")
	}
	cpB := s.prompt("task")
	if cpB["leafId"] == cpA["leafId"] {
		t.Fatalf("second prompt checkpoint reused leaf %q", cpA["leafId"])
	}
	s.appendAssistant("attempt two failed")
	if s.restore(rawA) {
		t.Fatal("stale checkpoint from attempt one accepted after re-send")
	}
	rawB, _ := json.Marshal(cpB)
	if !s.restore(rawB) {
		t.Fatal("current checkpoint restore rejected")
	}
	// Restoring attempt two's checkpoint truncates its prompt entry,
	// leaving only the seed history (markers excluded).
	if got := s.contextTexts(); !piEffortFxEqual(got, []string{"earlier-history"}) {
		t.Fatalf("context after restores = %v", got)
	}
}

func TestPiRPCEffortRunnerDirectListJumpSuccess(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh"})
	f.failAttempt(piEffortRunnerListErr)
	f.waitPrompts(2)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("thinking requests = %v, want one direct jump to high", got)
	}
	issued := f.sess.issuedCheckpoints()
	if len(issued) != 2 || issued[0] == issued[1] {
		t.Fatalf("checkpoint leaves must differ per prompt: %v", issued)
	}
	if got := f.sess.acceptedRestores(); !piEffortFxEqual(got, []string{issued[0]}) {
		t.Fatalf("accepted restores = %v, want [%s]", got, issued[0])
	}
	if r := f.record(f.id); r.TurnOpen != true || len(f.mail.list()) != 0 {
		t.Fatalf("intermediate failure settled before retry: open=%v mail=%d", r.TurnOpen, len(f.mail.list()))
	}
	sent := f.sentPrompts()
	if len(sent) != 2 || sent[1] != sent[0] || !strings.Contains(sent[0], "original task") {
		t.Fatalf("re-send was not the identical prompt: %q", sent)
	}
	ctx := f.sess.contextTexts()
	if len(ctx) != 2 || ctx[0] != "earlier-history" || ctx[1] != sent[0] {
		t.Fatalf("session context not clean after restore: %q", ctx)
	}
	if live := f.liveLevel(); live != "high" {
		t.Fatalf("live level = %q, want high", live)
	}
	if intent := f.proc.requestedEffortIntent(); intent != "xhigh" {
		t.Fatalf("saved intent = %q, want xhigh preserved", intent)
	}
	row, ok := f.cache.lookup(wsmeta.PiEffortKey{Provider: "openrouter", Endpoint: piEffortFxEndpoint, Model: piEffortFxModel})
	if !ok || !piEffortFxEqual(row.Supported, []string{"low", "medium", "high"}) {
		t.Fatalf("learned row = %+v ok=%v, want supported [low medium high]", row, ok)
	}
	f.complete("done-task")
	f.waitDone("done-task")
	if len(f.mail.list()) != 1 || !strings.Contains(f.mail.list()[0].env.Content, "done-task") {
		t.Fatalf("success mail = %+v", f.mail.list())
	}
}

func TestPiRPCEffortRunnerStepDownCapPreservesOriginalError(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "max"})
	errs := []string{
		piEffortRunnerNoListErr("attempt1"),
		piEffortRunnerNoListErr("attempt2"),
		piEffortRunnerNoListErr("attempt3"),
		piEffortRunnerNoListErr("attempt4"),
	}
	wantThinking := [][]string{{"xhigh"}, {"xhigh", "high"}, {"xhigh", "high", "medium"}}
	for i := 0; i < 3; i++ {
		f.failAttempt(errs[i])
		f.waitPrompts(int32(i + 2))
		if got := f.thinkingRequests(); !piEffortFxEqual(got, wantThinking[i]) {
			t.Fatalf("after failure %d thinking = %v, want %v", i+1, got, wantThinking[i])
		}
		if len(f.mail.list()) != 0 {
			t.Fatalf("intermediate failure published at attempt %d", i+1)
		}
	}
	issued := f.sess.issuedCheckpoints()
	if len(issued) != 4 {
		t.Fatalf("issued checkpoints = %v", issued)
	}
	for i := 1; i < 4; i++ {
		if issued[i] == issued[i-1] {
			t.Fatalf("checkpoint leaf reused at prompt %d: %v", i+1, issued)
		}
	}
	if got := f.sess.acceptedRestores(); !piEffortFxEqual(got, issued[:3]) {
		t.Fatalf("accepted restores = %v, want %v (each attempt restores its own verified checkpoint)", got, issued[:3])
	}
	sent := f.sentPrompts()
	for i := 1; i < len(sent); i++ {
		if sent[i] != sent[0] {
			t.Fatalf("re-send %d diverged: %q", i+1, sent)
		}
	}
	f.failAttempt(errs[3])
	f.waitFailed(errs[0], errs[1], errs[2], errs[3])
	if f.prompts.Load() != 4 {
		t.Fatalf("prompts = %d, want 1 + 3 capped retries", f.prompts.Load())
	}
	row, ok := f.cache.lookup(wsmeta.PiEffortKey{Provider: "openrouter", Endpoint: piEffortFxEndpoint, Model: piEffortFxModel})
	if !ok || !piEffortFxEqual(row.Unsupported, []string{"high", "xhigh", "max"}) {
		t.Fatalf("learned unsupported = %+v ok=%v, want [high xhigh max] (fourth failure settles before learning)", row, ok)
	}
}

func TestPiRPCEffortRunnerOffFallbackRetryFailsWithOriginal(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "low"})
	first := "first: reasoning is not supported"
	second := "second: reasoning is not supported"
	f.failAttempt(first)
	f.waitPrompts(2)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"off"}) {
		t.Fatalf("thinking = %v, want [off] direct jump", got)
	}
	f.failAttempt(second)
	f.waitFailed(first, second)
	if f.prompts.Load() != 2 {
		t.Fatalf("prompts = %d, want 2 (off never retries again)", f.prompts.Load())
	}
}

func TestPiRPCEffortRunnerIneligibleVariants(t *testing.T) {
	errText := "original reasoning.effort unsupported"
	for _, path := range []string{"off initial", "tool activity", "text emitted", "thinking emitted", "missing checkpoint", "restore refused", "thinking rpc failed", "thinking clamped elsewhere"} {
		t.Run(path, func(t *testing.T) {
			opts := piEffortFixtureOptions{effort: "xhigh"}
			switch path {
			case "off initial":
				opts.effort = "off"
			case "missing checkpoint":
				opts.missingCheckpoint = true
			case "restore refused":
				opts.failRestore = true
			case "thinking rpc failed":
				opts.failThinking = true
			case "thinking clamped elsewhere":
				opts.clampThinking = map[string]string{"high": "medium"}
			}
			f := newPiEffortFixture(t, opts)
			switch path {
			case "tool activity":
				f.emitTool()
			case "text emitted":
				f.emitDelta("text_delta", "partial answer")
			case "thinking emitted":
				f.emitDelta("thinking_delta", "partial thought")
			}
			f.failAttempt(errText)
			f.waitFailed(errText)
			if f.prompts.Load() != 1 {
				t.Fatalf("prompts = %d, want no re-send", f.prompts.Load())
			}
			switch path {
			case "off initial", "tool activity", "text emitted", "thinking emitted", "missing checkpoint":
				if f.restores.Load() != 0 || len(f.thinkingRequests()) != 0 {
					t.Fatalf("ineligible attempt reached restore/effort: restores=%d thinking=%v", f.restores.Load(), f.thinkingRequests())
				}
			case "restore refused":
				if len(f.thinkingRequests()) != 0 {
					t.Fatalf("effort change ran after refused restore: %v", f.thinkingRequests())
				}
			case "thinking rpc failed", "thinking clamped elsewhere":
				if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
					t.Fatalf("thinking = %v, want [high] attempt", got)
				}
			}
		})
	}
}

func TestPiRPCEffortRunnerHeldQueuedInputNotAdmittedMidRetry(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockRestore: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "restore pending", f.restoreEntered)
	if _, err := f.runner.Send(f.id, "queued follow-up"); err != nil {
		t.Fatal(err)
	}
	f.quiesce(f.id)
	// The follow-up sits unclaimed in the inbox while the fallback is
	// in flight: only the original prompt has reached the process.
	if got := f.holders.inputs(f.holderID, "prompt"); len(got) != 1 || !strings.Contains(got[0], "original task") {
		t.Fatalf("queued input reached process mid-retry: %q", got)
	}
	if f.prompts.Load() != 1 || len(f.mail.list()) != 0 {
		t.Fatalf("queued input admitted or failure published mid-retry: prompts=%d mail=%d", f.prompts.Load(), len(f.mail.list()))
	}
	f.releaseRestore()
	f.waitPrompts(2)
	sent := f.sentPrompts()
	if len(sent) != 2 || sent[1] != sent[0] {
		t.Fatalf("retry sent queued/other text instead of identical prompt: %q", sent)
	}
	if len(f.mail.list()) != 0 {
		t.Fatal("intermediate failure published before retry outcome")
	}
	f.complete("recovered")
	// The queued follow-up opens the next turn as soon as the retry
	// settles, so mail count (not TurnOpen) is the barrier here.
	wstestutil.Wait(t, "first logical turn mail", func() (bool, string) {
		return len(f.mail.list()) == 1, fmt.Sprintf("mail=%d", len(f.mail.list()))
	})
	f.waitPrompts(3)
	sent = f.sentPrompts()
	if len(sent) != 3 || !strings.Contains(sent[2], "queued follow-up") {
		t.Fatalf("queued input not admitted after success: %q", sent)
	}
	f.complete("queued-done")
	wstestutil.Wait(t, "second logical turn mail", func() (bool, string) {
		return len(f.mail.list()) == 2, fmt.Sprintf("mail=%d", len(f.mail.list()))
	})
}

func TestPiRPCEffortRunnerRapidSettlementBeforePromptAck(t *testing.T) {
	second := "rapid attempt reasoning.effort unsupported"
	f := newPiEffortFixture(t, piEffortFixtureOptions{
		effort: "xhigh", rapidFailSecond: true, secondFailure: second,
	})
	f.failAttempt(piEffortRunnerNoListErr("rapid-first"))
	// Prompt 2 settles (fails again) before its ack returns; the ack is
	// held at the gate while the outcome is stashed as pending.
	wstestutil.WaitSignal(t, "rapid second failure emitted", f.rapidEmitted)
	if len(f.mail.list()) != 0 {
		t.Fatal("rapid settlement published a failure before the send ack")
	}
	f.releaseRapid()
	f.waitPrompts(3)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high", "medium"}) {
		t.Fatalf("thinking = %v, want chained step-down [high medium]", got)
	}
	issued := f.sess.issuedCheckpoints()
	if len(issued) != 3 || issued[1] == issued[0] || issued[2] == issued[1] {
		t.Fatalf("issued checkpoints = %v, want three distinct leaves", issued)
	}
	if got := f.sess.acceptedRestores(); !piEffortFxEqual(got, issued[:2]) {
		t.Fatalf("accepted restores = %v, want %v (rapid retry must restore the NEW verified checkpoint)", got, issued[:2])
	}
	f.complete("rapid-recovered")
	f.waitDone("rapid-recovered")
	if len(f.mail.list()) != 1 || strings.Contains(f.mail.list()[0].env.Content, "rapid attempt") {
		t.Fatalf("rapid failure leaked into success mail: %+v", f.mail.list())
	}
}

func TestPiRPCEffortRunnerInterruptDuringBlockedRestore(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockRestore: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "restore pending", f.restoreEntered)
	if _, _, err := f.runner.Interrupt(f.id); err != nil {
		t.Fatal(err)
	}
	f.releaseRestore()
	wstestutil.Wait(t, "interrupted turn settles", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen, fmt.Sprintf("last=%+v", r.LastTurn)
	})
	f.quiesce(f.id)
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("cancelled attempt re-sent: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
	if r := f.record(f.id); r.LastTurn.Result.Status == TurnDone {
		t.Fatalf("interrupted attempt reported success: %+v", r.LastTurn.Result)
	}
}

func TestPiRPCEffortRunnerInterruptAtRestoreWriteLock(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh"})
	// Hold the stream write lock so the restore RPC queues behind it;
	// the waiters registry is the causal barrier proving the attempt
	// reached the lock before the interrupt lands.
	f.proc.writeMu.Lock()
	var onceUnlocked bool
	unlock := func() {
		if !onceUnlocked {
			onceUnlocked = true
			f.proc.writeMu.Unlock()
		}
	}
	t.Cleanup(unlock)
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.Wait(t, "restore queued at write lock", func() (bool, string) {
		f.proc.ctlMu.Lock()
		defer f.proc.ctlMu.Unlock()
		for id := range f.proc.waiters {
			if strings.HasPrefix(id, "wspi/restoreCheckpoint/") {
				return true, id
			}
		}
		return false, fmt.Sprintf("waiters=%v", f.proc.waiters)
	})
	if _, _, err := f.runner.Interrupt(f.id); err != nil {
		t.Fatal(err)
	}
	unlock()
	wstestutil.Wait(t, "interrupted turn settles", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen, fmt.Sprintf("last=%+v", r.LastTurn)
	})
	f.quiesce(f.id)
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("write-lock interrupted attempt re-sent: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
	if r := f.record(f.id); r.LastTurn.Result.Status == TurnDone {
		t.Fatalf("write-lock interrupted attempt reported success: %+v", r.LastTurn.Result)
	}
}

func TestPiRPCEffortRunnerStalePromptDuringRestore(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockRestore: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "restore pending", f.restoreEntered)
	capture := f.proc.promptSnapshot()
	newRevision := f.proc.invalidatePrompt()
	// A late receipt for the superseded revision must not resurrect it.
	f.proc.capturePromptResponse(capture.revision, capture.text,
		[]byte(`{"disposition":"started","wsCheckpoint":{"sessionId":"fixture-sdk","leafId":"leaf-1"}}`))
	if snap := f.proc.promptSnapshot(); snap.valid || snap.revision != newRevision {
		t.Fatalf("late receipt resurrected stale prompt: %+v (new revision %d)", snap, newRevision)
	}
	f.releaseRestore()
	f.waitFailed(piEffortRunnerNoList)
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("stale prompt re-sent: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
}

func TestPiRPCEffortRunnerReplacementPromptDuringRestore(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockRestore: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "restore pending", f.restoreEntered)
	// A newer unrelated prompt lands (new revision, new verified
	// checkpoint) while the restore is in flight: the stale attempt
	// must never re-send its own text over the replacement.
	newRevision := f.proc.invalidatePrompt()
	replacementCp := fmt.Sprintf(`{"disposition":"started","wsCheckpoint":{"sessionId":"fixture-sdk","leafId":%q}}`, f.sess.lastLeaf())
	f.proc.capturePromptResponse(newRevision, "replacement task", []byte(replacementCp))
	if snap := f.proc.promptSnapshot(); !snap.valid || snap.revision != newRevision || snap.text != "replacement task" {
		t.Fatalf("replacement receipt not installed: %+v", snap)
	}
	f.releaseRestore()
	f.waitFailed(piEffortRunnerNoList)
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("original prompt re-sent over replacement: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
}

func TestPiRPCEffortRunnerRevisionInvalidatedDuringThinking(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockThinking: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "thinking change pending", f.thinkingEntered)
	f.proc.invalidatePrompt()
	f.releaseThinking()
	f.waitFailed(piEffortRunnerNoList)
	if f.prompts.Load() != 1 {
		t.Fatalf("prompts = %d, want no re-send after revision moved during effort stage", f.prompts.Load())
	}
	if got := f.sess.acceptedRestores(); len(got) != 1 {
		t.Fatalf("accepted restores = %v, want the one completed restore", got)
	}
}

func TestPiRPCEffortRunnerFailedThinkingRPCSettlesOriginal(t *testing.T) {
	// Folded into IneligibleVariants ("thinking rpc failed"); this
	// named form pins the stage ordering restore -> learn -> effort.
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", failThinking: true})
	f.failAttempt(piEffortRunnerNoList)
	f.waitFailed(piEffortRunnerNoList)
	if got := f.sess.acceptedRestores(); len(got) != 1 {
		t.Fatalf("accepted restores = %v", got)
	}
	row, ok := f.cache.lookup(wsmeta.PiEffortKey{Provider: "openrouter", Endpoint: piEffortFxEndpoint, Model: piEffortFxModel})
	if !ok || !piEffortFxEqual(row.Unsupported, []string{"xhigh", "max"}) {
		t.Fatalf("learned row after restore-stage learning = %+v ok=%v", row, ok)
	}
}

func TestPiRPCEffortRunnerTTLReprobesSavedIntent(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh"})
	f.failAttempt(piEffortRunnerNoList)
	f.waitPrompts(2)
	f.complete("first-done")
	f.waitDone("first-done")
	if intent := f.proc.requestedEffortIntent(); intent != "xhigh" {
		t.Fatalf("saved intent after fallback = %q, want xhigh", intent)
	}
	// Within TTL the learned constraint clamps the next turn's live
	// level without any set_thinking_level RPC.
	f.send(f.id, "second task")
	f.waitPrompts(3)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("thinking within TTL = %v, want only the fallback [high]", got)
	}
	f.complete("second-done")
	f.waitDone("second-done")
	// Past the 7-day TTL the saved intent re-probes exactly once.
	f.clock.advance(piEffortTTL + time.Hour)
	f.send(f.id, "third task")
	f.waitPrompts(4)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high", "xhigh"}) {
		t.Fatalf("thinking after TTL = %v, want re-probe [high xhigh]", got)
	}
	if intent := f.proc.requestedEffortIntent(); intent != "xhigh" {
		t.Fatalf("saved intent after re-probe = %q, want xhigh", intent)
	}
	f.complete("third-done")
	f.waitDone("third-done")
	if len(f.mail.list()) != 3 {
		t.Fatalf("mail count = %d, want 3 logical turns", len(f.mail.list()))
	}
}

func TestPiRPCEffortRunnerDegenerationBudgetIndependent(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh"})
	// Turn 1 spends the degeneration retry, not any effort budget.
	f.tripDegeneration("thinking_delta")
	f.settleAbort()
	f.waitPrompts(2)
	if got := f.thinkingRequests(); len(got) != 0 {
		t.Fatalf("degeneration retry touched effort: %v", got)
	}
	f.complete("degeneration-recovered")
	f.waitDone("degeneration-recovered")
	// Turn 2: the effort fallback still has its full independent budget.
	f.send(f.id, "effort task")
	f.waitPrompts(3)
	f.failAttempt(piEffortRunnerNoList)
	f.waitPrompts(4)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("effort thinking after degeneration turn = %v, want [high]", got)
	}
	f.complete("effort-recovered")
	f.waitDone("effort-recovered")
	if len(f.mail.list()) != 2 {
		t.Fatalf("mail count = %d, want 2", len(f.mail.list()))
	}
}

func TestPiRPCEffortRunnerSilentListJumpSuccess(t *testing.T) {
	f := newPiEffortSilentFixture(t, "xhigh", false)
	f.failAttempt(piEffortRunnerListErr)
	f.waitPrompts(2)
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("silent thinking = %v, want direct jump [high]", got)
	}
	issued := f.sess.issuedCheckpoints()
	if len(issued) != 2 || issued[0] == issued[1] {
		t.Fatalf("silent checkpoint leaves = %v, want distinct", issued)
	}
	if got := f.sess.acceptedRestores(); !piEffortFxEqual(got, []string{issued[0]}) {
		t.Fatalf("silent accepted restores = %v", got)
	}
	if ctx := f.sess.contextTexts(); len(ctx) != 2 || ctx[0] != "earlier-history" || !strings.Contains(ctx[1], "which file?") {
		t.Fatalf("silent context not clean after restore: %q", ctx)
	}
	f.complete("file.go:42")
	f.result(TurnDone, "file.go:42", "")
}

func TestPiRPCEffortRunnerSilentExhaustionPreservesOriginal(t *testing.T) {
	f := newPiEffortSilentFixture(t, "xhigh", false)
	first := "silent first reasoning.effort must be one of [low, medium, high]"
	second := "silent second reasoning.effort unsupported"
	f.failAttempt(first)
	f.waitPrompts(2)
	f.failAttempt(second)
	// The explicit-list jump is spent: this failure settles silently
	// with the FIRST error, not the second attempt's.
	f.result(TurnFailed, "", first)
	if f.prompts.Load() != 2 {
		t.Fatalf("silent prompts = %d, want 2", f.prompts.Load())
	}
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("silent thinking = %v, want [high]", got)
	}
}

func TestPiRPCEffortRunnerSilentRevokedDuringRestore(t *testing.T) {
	f := newPiEffortSilentFixture(t, "xhigh", true)
	errText := piEffortRunnerNoListErr("silent-revoked")
	f.failAttempt(errText)
	wstestutil.WaitSignal(t, "silent restore pending", f.restoreEntered)
	// Revoke router ownership while the restore RPC is held, then let
	// it land: the attempt must not learn, change effort, or re-send.
	f.c.silent.revoked.Store(true)
	f.answerHeldRestore()
	// The revoked loop ends before or after it takes the restore result, so
	// either the attempt's own failure or the loop's stop settles the receipt.
	r, _ := wstestutil.WaitSignalOr(t, "private router receipt", nil, f.receipt)
	failed := r.Status == TurnFailed && r.Error == errText
	stopped := r.Status == TurnInterrupted && r.Error == "router worker stopped"
	if !failed && !stopped {
		t.Fatalf("revoked receipt = %+v, want the attempt's failure or the router stop", r)
	}
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("revoked silent attempt proceeded: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
	if got := f.sess.acceptedRestores(); len(got) != 1 {
		t.Fatalf("fixture restore = %v, want the held restore applied before answering", got)
	}
}

func TestPiRPCEffortRunnerProcessReplacementDuringRestore(t *testing.T) {
	f := newPiEffortFixture(t, piEffortFixtureOptions{effort: "xhigh", blockRestore: true})
	f.failAttempt(piEffortRunnerNoList)
	wstestutil.WaitSignal(t, "restore pending", f.restoreEntered)
	// Replace the conv's process with a distinct pirpcProcess identity
	// while the checkpoint restore is in flight (the replacement shares
	// the underlying stream/mapper so settlement plumbing keeps working;
	// only the process identity the retry gate compares changes). The
	// landed restore must veto on process replacement alone: no learn,
	// no effort change, no re-send, original error surfaces.
	orig := f.proc
	var replacement *pirpcProcess
	f.runner.conv(f.id).do(func() {
		c := f.runner.conv(f.id)
		replacement = &pirpcProcess{
			streamProcess: orig.streamProcess, m: orig.m, backend: orig.backend,
			epoch: orig.epoch + "-replacement", worker: orig.worker, piHome: orig.piHome,
		}
		c.proc = replacement
	})
	if replacement == nil || replacement == orig {
		t.Fatalf("replacement process not installed: %p (orig %p)", replacement, orig)
	}
	f.releaseRestore()
	f.waitFailed(piEffortRunnerNoList)
	if f.prompts.Load() != 1 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("replaced-process attempt re-sent: prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	}
	if got := f.sess.acceptedRestores(); len(got) != 1 {
		t.Fatalf("accepted restores = %v, want the one in-flight restore", got)
	}
	if row, ok := f.cache.lookup(wsmeta.PiEffortKey{Provider: "openrouter", Endpoint: piEffortFxEndpoint, Model: piEffortFxModel}); ok {
		t.Fatalf("replaced-process attempt learned constraints: %+v", row)
	}
	// Hand the original process back so fixture teardown drives the real
	// process, then prove the conv is quiescent after settlement.
	f.runner.conv(f.id).do(func() { f.runner.conv(f.id).proc = orig })
	f.quiesce(f.id)
}

func TestPiRPCEffortRunnerSilentOffInitialNoRetry(t *testing.T) {
	f := newPiEffortSilentFixture(t, "off", false)
	errText := "silent off reasoning.effort unsupported"
	f.failAttempt(errText)
	f.result(TurnFailed, "", errText)
	if f.prompts.Load() != 1 || f.restores.Load() != 0 || len(f.thinkingRequests()) != 0 {
		t.Fatalf("off silent attempt retried: prompts=%d restores=%d thinking=%v", f.prompts.Load(), f.restores.Load(), f.thinkingRequests())
	}
}

// --- Cancellation fence for a claimed re-send (phase Send) ---
//
// Regression coverage for the Round-1 finding: cancelling after the
// fallback prompt is dispatched but before its ack returns must keep
// the attempt (and its teardown admission gate) alive until the
// prompt Send result, the async abort result, and any started SDK
// turn's TurnEnd have all landed. The fixture holds the second
// prompt's ack asynchronously and delays/fails the abort ack so
// each ordering leg is staged causally.

func startPiEffortCancelledResend(t *testing.T, o piEffortFixtureOptions) (*piEffortFixture, string) {
	t.Helper()
	o.holdSecondPromptAck = true
	if o.effort == "" {
		o.effort = "xhigh"
	}
	f := newPiEffortFixture(t, o)
	original := piEffortRunnerNoListErr("cancel-original")
	f.failAttempt(original)
	wstestutil.WaitSignal(t, "second prompt dispatched with ack held", f.secondPromptEntered)
	if o.deferSecondAgentStart {
		f.quiesce(f.id)
		if s := f.cancelSnapshot(); !s.hasEffort || s.phase != piEffortPhaseSend || s.sdkStarted {
			t.Fatalf("deferred-start resend snapshot = %+v, want phase Send without sdkStarted", s)
		}
	} else {
		f.waitCancelSnapshot("resend sdk start latched", func(s piEffortCancelSnapshot) bool {
			return s.hasEffort && s.phase == piEffortPhaseSend && s.sdkStarted && !s.abortPending
		})
	}
	if f.prompts.Load() != 2 {
		t.Fatalf("prompts = %d, want the held re-send", f.prompts.Load())
	}
	if got := f.thinkingRequests(); !piEffortFxEqual(got, []string{"high"}) {
		t.Fatalf("thinking = %v, want the step-down [high] before re-send", got)
	}
	if got := f.sess.acceptedRestores(); len(got) != 1 {
		t.Fatalf("accepted restores = %v, want the one pre-retry restore", got)
	}
	sent := f.sentPrompts()
	if len(sent) != 2 || sent[1] != sent[0] {
		t.Fatalf("re-send was not the identical prompt: %q", sent)
	}
	return f, original
}

func interruptPiEffortCancelledResend(t *testing.T, f *piEffortFixture) {
	t.Helper()
	for i := 0; i < 2; i++ {
		if _, _, err := f.runner.Interrupt(f.id); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "abort line dispatched", f.abortEntered)
	f.quiesce(f.id)
	if f.aborts.Load() != 1 {
		t.Fatalf("repeated cancellation dispatched %d aborts, want exactly 1", f.aborts.Load())
	}
	f.waitCancelSnapshot("cancellation fence latched", func(s piEffortCancelSnapshot) bool {
		return s.hasEffort && s.phase == piEffortPhaseSend && s.cancelled && s.abortPending
	})
}

func assertPiEffortCancelNotAdmitted(t *testing.T, f *piEffortFixture) {
	t.Helper()
	f.quiesce(f.id)
	if f.prompts.Load() != 2 {
		t.Fatalf("successor admitted before the fence settled: prompts=%d", f.prompts.Load())
	}
	if got := f.holders.inputs(f.holderID, "prompt"); len(got) != 2 {
		t.Fatalf("successor reached the process before settlement: %q", got)
	}
	if len(f.mail.list()) != 0 {
		t.Fatalf("failure published before the fence settled: %d mail", len(f.mail.list()))
	}
	snap := f.cancelSnapshot()
	if !snap.hasEffort || snap.phase != piEffortPhaseSend || !snap.turn || !snap.procSame {
		t.Fatalf("fence dropped before abort settlement: %+v", snap)
	}
	if r := f.record(f.id); !r.TurnOpen {
		t.Fatalf("logical turn closed before the fence settled: %+v", r.LastTurn)
	}
}

func queuePiEffortSuccessor(t *testing.T, f *piEffortFixture) {
	t.Helper()
	if _, err := f.runner.Send(f.id, "queued successor"); err != nil {
		t.Fatal(err)
	}
	assertPiEffortCancelNotAdmitted(t, f)
}

func waitPiEffortSendLeg(t *testing.T, f *piEffortFixture) {
	t.Helper()
	f.waitCancelSnapshot("cancelled send leg landed", func(s piEffortCancelSnapshot) bool {
		return s.sendDone && s.abortPending && !s.abortDone
	})
	assertPiEffortCancelNotAdmitted(t, f)
	f.releaseSecondPromptAck()
	f.waitSecondPromptAck()
	f.quiesce(f.id)
	assertPiEffortCancelNotAdmitted(t, f)
}

func waitPiEffortOriginalMail(t *testing.T, f *piEffortFixture, original string) {
	t.Helper()
	wstestutil.Wait(t, "original failure published", func() (bool, string) {
		mail := f.mail.list()
		return len(mail) == 1 && strings.Contains(mail[0].env.Content, original), fmt.Sprintf("mail=%d", len(mail))
	})
}

func completePiEffortSuccessor(t *testing.T, f *piEffortFixture) {
	t.Helper()
	f.waitPrompts(3)
	sent := f.sentPrompts()
	if len(sent) != 3 || !strings.Contains(sent[2], "queued successor") {
		t.Fatalf("queued successor not admitted after settlement: %q", sent)
	}
	if f.aborts.Load() != 1 {
		t.Fatalf("aborts = %d, want exactly 1", f.aborts.Load())
	}
	f.complete("successor-done")
	wstestutil.Wait(t, "successor logical turn mail", func() (bool, string) {
		return len(f.mail.list()) == 2, fmt.Sprintf("mail=%d", len(f.mail.list()))
	})
}

func TestPiRPCEffortRunnerCancelSendEarlyTurnEndBeforeAbort(t *testing.T) {
	f, original := startPiEffortCancelledResend(t, piEffortFixtureOptions{effort: "xhigh", blockAbort: true})
	interruptPiEffortCancelledResend(t, f)
	queuePiEffortSuccessor(t, f)
	waitPiEffortSendLeg(t, f)
	f.emitAbortedSettled()
	f.waitCancelSnapshot("early SDK turn end latched", func(s piEffortCancelSnapshot) bool {
		return s.sdkTurnEndSeen && !s.abortDone && s.hasEffort
	})
	assertPiEffortCancelNotAdmitted(t, f)
	f.releaseAbort()
	waitPiEffortOriginalMail(t, f, original)
	if snap := f.cancelSnapshot(); snap.hasEffort || !snap.procSame {
		t.Fatalf("snapshot after abort settlement = %+v, want fence dropped and process retained", snap)
	}
	completePiEffortSuccessor(t, f)
}

func TestPiRPCEffortRunnerCancelSendAbortBeforeTurnEnd(t *testing.T) {
	f, original := startPiEffortCancelledResend(t, piEffortFixtureOptions{effort: "xhigh", blockAbort: true})
	interruptPiEffortCancelledResend(t, f)
	queuePiEffortSuccessor(t, f)
	waitPiEffortSendLeg(t, f)
	f.releaseAbort()
	f.waitCancelSnapshot("abort landed before SDK turn end", func(s piEffortCancelSnapshot) bool {
		return s.abortDone && s.sdkStarted && !s.sdkTurnEndSeen && s.hasEffort
	})
	assertPiEffortCancelNotAdmitted(t, f)
	f.emitAbortedSettled()
	waitPiEffortOriginalMail(t, f, original)
	if snap := f.cancelSnapshot(); snap.hasEffort || !snap.procSame {
		t.Fatalf("snapshot after turn-end settlement = %+v, want fence dropped and process retained", snap)
	}
	completePiEffortSuccessor(t, f)
}

func TestPiRPCEffortRunnerCancelSendLateStartAfterCancel(t *testing.T) {
	f, original := startPiEffortCancelledResend(t, piEffortFixtureOptions{
		effort: "xhigh", blockAbort: true, deferSecondAgentStart: true,
	})
	interruptPiEffortCancelledResend(t, f)
	f.waitCancelSnapshot("send leg landed before late start", func(s piEffortCancelSnapshot) bool {
		return s.sendDone && s.abortPending && !s.sdkStarted
	})
	f.releaseSecondPromptAck()
	f.waitSecondPromptAck()
	f.quiesce(f.id)
	f.emitSecondAgentStart()
	f.waitCancelSnapshot("late SDK start latched", func(s piEffortCancelSnapshot) bool {
		return s.sdkStarted && s.abortPending && !s.abortDone && s.hasEffort
	})
	f.releaseAbort()
	f.waitCancelSnapshot("abort landed after late start", func(s piEffortCancelSnapshot) bool {
		return s.abortDone && s.sdkStarted && !s.sdkTurnEndSeen && s.hasEffort
	})
	if f.prompts.Load() != 2 || len(f.mail.list()) != 0 {
		t.Fatalf("settled on abortDone despite the late-started turn: prompts=%d mail=%d", f.prompts.Load(), len(f.mail.list()))
	}
	f.emitAbortedSettled()
	f.waitFailed(original)
	if snap := f.cancelSnapshot(); snap.hasEffort || !snap.procSame {
		t.Fatalf("snapshot after late-start settlement = %+v, want fence dropped and process retained", snap)
	}
	if f.aborts.Load() != 1 {
		t.Fatalf("aborts = %d, want exactly 1", f.aborts.Load())
	}
}

// assertPiEffortRetiredFenceSettled pins the shared post-retirement
// settlement: the exact process is gone, the fence is dropped, the
// logical turn settles without success, and nothing re-sends.
func assertPiEffortRetiredFenceSettled(t *testing.T, f *piEffortFixture) {
	t.Helper()
	f.waitCancelSnapshot("retired process", func(s piEffortCancelSnapshot) bool {
		return s.procNil
	})
	wstestutil.Wait(t, "retired-process turn settles", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen, fmt.Sprintf("last=%+v", r.LastTurn)
	})
	f.quiesce(f.id)
	if r := f.record(f.id); r.LastTurn.Result.Status == TurnDone {
		t.Fatalf("retired-process attempt reported success: %+v", r.LastTurn.Result)
	}
	if f.prompts.Load() != 2 || f.aborts.Load() != 1 {
		t.Fatalf("prompts=%d aborts=%d, want no re-send and exactly one abort", f.prompts.Load(), f.aborts.Load())
	}
	if snap := f.cancelSnapshot(); !snap.procNil || snap.hasEffort {
		t.Fatalf("snapshot after retirement = %+v, want proc retired and fence dropped", snap)
	}
}

func TestPiRPCEffortRunnerCancelSendFailedAbortRetiresProcess(t *testing.T) {
	f, _ := startPiEffortCancelledResend(t, piEffortFixtureOptions{
		effort: "xhigh", blockAbort: true, failAbort: true,
	})
	interruptPiEffortCancelledResend(t, f)
	waitPiEffortSendLeg(t, f)
	f.releaseAbort()
	assertPiEffortRetiredFenceSettled(t, f)
}

func TestPiRPCEffortRunnerCancelSendAbortBeforeAnyStartRetiresProcess(t *testing.T) {
	f, _ := startPiEffortCancelledResend(t, piEffortFixtureOptions{
		effort: "xhigh", blockAbort: true, deferSecondAgentStart: true,
	})
	interruptPiEffortCancelledResend(t, f)
	waitPiEffortSendLeg(t, f)
	if snap := f.cancelSnapshot(); !snap.hasEffort || snap.sdkStarted || snap.sdkTurnEndSeen || snap.abortDone {
		t.Fatalf("pre-abort snapshot = %+v, want fence with no SDK start or end observed and abort still pending", snap)
	}
	assertPiEffortCancelNotAdmitted(t, f)
	f.releaseAbort()
	assertPiEffortRetiredFenceSettled(t, f)
}

// Causal forced-interleaving regression for Race 3: hold the async second
// prompt ack goroutine until after the failed abort retires and stops the
// holder, then release it. The late write must neither panic nor fail the test.
func TestPiRPCEffortRunnerCancelSendLateAckAfterStopDoesNotPanic(t *testing.T) {
	f, _ := startPiEffortCancelledResend(t, piEffortFixtureOptions{
		effort: "xhigh", blockAbort: true, failAbort: true,
	})
	interruptPiEffortCancelledResend(t, f)
	f.waitCancelSnapshot("cancelled send leg landed before ack release", func(s piEffortCancelSnapshot) bool {
		return s.sendDone && s.abortPending && !s.abortDone
	})
	// Keep promptAckGate held while abort fails and retires/stops the holder.
	f.releaseAbort()
	assertPiEffortRetiredFenceSettled(t, f)
	// Release the late async ack after fakeHolders.Stop removed f.holderID.
	f.releaseSecondPromptAck()
	f.waitSecondPromptAck()
}

type fakeHoldersErrorRecorder struct {
	testing.TB
	errors []string
}

func (r *fakeHoldersErrorRecorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestFakeHoldersOutDistinguishesStoppedFromNeverCreated(t *testing.T) {
	rec := &fakeHoldersErrorRecorder{TB: t}
	fh := newFakeHolders(rec)

	id := fh.add(map[string]any{"kind": "worker"})
	if err := fh.Stop(id); err != nil {
		t.Fatalf("Stop(%q): %v", id, err)
	}
	// Late output to a holder removed by Stop must be dropped cleanly without
	// panicking or calling Errorf.
	fh.out(id, `{"type":"response","success":true}`)
	if len(rec.errors) != 0 {
		t.Fatalf("out on stopped holder recorded unexpected errors: %v", rec.errors)
	}

	// Output to a holder that never existed must fail with a readable message
	// naming the holder instead of panicking.
	fh.out("never-created-holder", `{"type":"response","success":true}`)
	if len(rec.errors) != 1 || !strings.Contains(rec.errors[0], "never-created-holder") {
		t.Fatalf("out on never-created holder recorded %v, want 1 error naming never-created-holder", rec.errors)
	}
}
