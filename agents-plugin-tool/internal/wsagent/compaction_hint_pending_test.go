package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// assertCheckpointHint checks that a recorded checkpoint carries the whole
// scrubbed/escaped hint section.
func assertCheckpointHint(t *testing.T, label, out, hint string, secrets ...string) {
	t.Helper()
	body := strings.TrimSuffix(strings.TrimPrefix(wscompact.HintSection(hint, secrets...), "<hint>\n"), "\n</hint>\n")
	if body == "" || !strings.Contains(out, "<hint>\n## Compaction hint\n"+body+"\n</hint>\n") {
		t.Fatalf("%s: checkpoint lacks the verbatim scrubbed hint:\n%s", label, out)
	}
	for _, secret := range secrets {
		if strings.Contains(out, secret) {
			t.Fatalf("%s: checkpoint leaks a session key", label)
		}
	}
}

// assertPromptHint checks that prompt carries the scrubbed/escaped hint
// section exactly once and none of the secrets.
func assertPromptHint(t *testing.T, label, prompt, hint string, secrets ...string) {
	t.Helper()
	section := wscompact.HintSection(hint, secrets...)
	if section == "" || strings.Count(prompt, section) != 1 {
		t.Fatalf("%s: prompt lacks the whole hint section %q:\n%s", label, section, prompt)
	}
	for _, secret := range secrets {
		if strings.Contains(prompt, secret) {
			t.Fatalf("%s: prompt leaks a session key", label)
		}
	}
}

// D5 (2869): a hint-less PendingCompaction serializes byte-identically to the
// pre-hint record shape; a hinted one adds only the trailing "hint" member.
func TestPendingCompactionHintlessJSONByteIdentical(t *testing.T) {
	t.Parallel()
	type legacyPendingCompaction struct {
		Note              string  `json:"note"`
		RestoreBundle     bool    `json:"restore_bundle,omitempty"`
		Resume            bool    `json:"resume,omitempty"`
		ResumeInternal    bool    `json:"resume_internal,omitempty"`
		Origin            string  `json:"origin,omitempty"`
		RotatedAfterSends *uint64 `json:"rotated_after_sends,omitempty"`
		Stage             string  `json:"stage,omitempty"`
		AfterSeq          uint64  `json:"after_seq,omitempty"`
	}
	sends := uint64(7)
	cases := []PendingCompaction{
		{},
		{Stage: compactStageRetired, Resume: true, Origin: "manual"},
		{Note: "n", RestoreBundle: true, Resume: true, ResumeInternal: true, Origin: "auto", RotatedAfterSends: &sends, Stage: compactStageQueued, AfterSeq: 9},
	}
	for _, pc := range cases {
		got, err := json.Marshal(pc)
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(legacyPendingCompaction{pc.Note, pc.RestoreBundle, pc.Resume, pc.ResumeInternal, pc.Origin, pc.RotatedAfterSends, pc.Stage, pc.AfterSeq})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("hint-less record changed shape:\n got %s\nwant %s", got, want)
		}
		hinted := pc
		hinted.Hint = "h"
		raw, err := json.Marshal(hinted)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, append(want[:len(want)-1:len(want)-1], []byte(`,"hint":"h"}`)...)) {
			t.Fatalf("hinted record = %s", raw)
		}
		var old legacyPendingCompaction
		if err := json.Unmarshal(raw, &old); err != nil {
			t.Fatalf("an older daemon rejects the hinted record: %v", err)
		}
	}
}

// D5 (2869): the retirement writer records the hint, and a daemon restart
// mid-summary restores it from the retired record, so the restarted ladder
// and its checkpoint still emit <hint>.
func TestCompactHintRetiredRestartEmitsHint(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	t.Cleanup(releaseSummaryOnce(pool))
	key := c.record().WSKey
	hint := hintFixture(key)
	if res := r.CompactWithHint(key, "", nil, hint); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	opts := r.opts
	r.Close()
	rec, err := ReadRecord(opts.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if pc := rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired || pc.Hint != hint {
		t.Fatalf("retired record lost the hint: %+v", pc)
	}

	next := NewRunner(opts)
	pool2 := newRestartSummaryPool()
	installPooledSummary(t, next, pool2)
	release2 := releaseSummaryOnce(pool2)
	t.Cleanup(release2)
	next.Start(nil)
	t.Cleanup(next.Close)
	nc, err := next.open(id)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "startup holder scan", func() (bool, string) { return next.scanDone(), "" })
	nc.do(func() { nc.kick() })
	req := awaitSummaryRequest(t, pool2)
	assertHintSection(t, "restarted retired prompt", req.Prompt, hint, key)
	release2()
	wstestutil.Wait(t, "restart rotation handoff", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, ""
		}
		_, audits := p.audits()
		return len(audits) == 1, ""
	})
	_, audits := b.latest().audits()
	assertCheckpointHint(t, "restarted retired checkpoint", audits[0].Out, hint, key)
}

// D5 (2871)/(2872)/(2882)/(2869): a worker's own hinted ws/compact and its
// lead's hinted hidden-target call coalesce onto the one pending request in
// arrival order. The lead's key is masked at accept time, so neither the
// rewritten queued record nor a request restored from it carries it; the
// restored request still delivers the hint into the worker's prompt and
// checkpoint. A hinted call after capture is reported unapplied and does not
// cancel the running summarizer.
func TestCompactHintTargetCoalescesAndScrubsCallerKey(t *testing.T) {
	r, b, c := rotationWorker(t, BackendClaude, wsconfig.CompactionModeWS)
	pool := newControlledSummaryPool()
	installPooledSummary(t, r, pool)
	release := releaseSummaryOnce(pool)
	t.Cleanup(release)
	worker := c.record()
	lead := r.conv(worker.Parent.ReplyID)
	if lead == nil {
		t.Fatal("no lead conversation")
	}
	workerKey, leadKey := worker.WSKey, lead.record().WSKey
	if len(workerKey) < 8 || len(leadKey) < 8 {
		t.Fatalf("fixture keys too short to scrub: %q %q", workerKey, leadKey)
	}
	selfHint := "worker self hint " + workerKey + " SELF-END"
	parentHint := "parent hint names " + leadKey + " and " + workerKey + " PARENT-END"

	res := r.CompactWithHint(workerKey, "", nil, selfHint)
	if res.Status != "queued" || strings.Contains(res.Reason, "hint") {
		t.Fatalf("self hinted call: %+v", res)
	}
	res = r.CompactWithHint(leadKey, AgentAddress(worker.ReplyID), nil, parentHint)
	if res.Status != "queued" || !strings.Contains(res.Reason, "compaction already pending"+compactHintAppended) {
		t.Fatalf("parent hinted call did not append: %+v", res)
	}
	want := selfHint + "\n\n" + strings.ReplaceAll(parentHint, leadKey, wscompactMask())
	if strings.Contains(want, leadKey) {
		t.Fatal("fixture expectation still carries the lead key")
	}
	var memHint string
	c.do(func() {
		if c.compactPending != nil {
			memHint = c.compactPending.hint
		}
	})
	if memHint != want {
		t.Fatalf("pending hint = %q, want %q", memHint, want)
	}
	disk, err := ReadRecord(r.opts.Dir, worker.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if pc := disk.PendingCompaction; pc == nil || pc.Stage != compactStageQueued || pc.Hint != want || strings.Contains(pc.Hint, leadKey) {
		t.Fatalf("queued record was not rewritten with the scrubbed appended hint: %+v", pc)
	}

	// Rebuild the request from the persisted record, as the restart path does.
	c.doT(t, func(failf func(string, ...any)) {
		c.compactPending = nil
		c.restorePendingCompaction(disk.PendingCompaction)
		if c.compactPending == nil || c.compactPending.hint != want {
			failf("queued restore lost the hint: %+v", c.compactPending)
		}
	})
	old := b.latest()
	old.events <- Event{TurnEnd: true}
	req := awaitSummaryRequest(t, pool)
	assertPromptHint(t, "descendant prompt", req.Prompt, want, workerKey, leadKey)
	if self, parent := strings.Index(req.Prompt, "SELF-END"), strings.Index(req.Prompt, "PARENT-END"); self < 0 || parent < self {
		t.Fatal("descendant prompt reorders the coalesced hints")
	}

	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	late := r.CompactWithHint(leadKey, AgentAddress(worker.ReplyID), nil, "LATE-HINT")
	if late.Status != "queued" || !strings.Contains(late.Reason, compactHintNotAppliedCaptured) {
		t.Fatalf("post-capture hinted call: %+v", late)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.summaryPending != p || p == nil {
			failf("post-capture call replaced the running summarizer")
		}
	})
	select {
	case <-pool.canceled:
		t.Fatal("post-capture call cancelled the running summarizer")
	default:
	}
	release()
	wstestutil.WaitSignal(t, "descendant rotation settles", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	_, audits := b.latest().audits()
	if len(audits) != 1 {
		t.Fatalf("checkpoint count=%d", len(audits))
	}
	assertCheckpointHint(t, "descendant checkpoint", audits[0].Out, want, workerKey)
	if strings.Contains(audits[0].Out, leadKey) || strings.Contains(audits[0].Out, "LATE-HINT") {
		t.Fatal("descendant checkpoint leaks the lead key or a post-capture hint")
	}
}

// wscompactMask is the replacement wscompact.Scrub writes for a secret.
func wscompactMask() string {
	const probe = "probe-secret-0123456789"
	return wscompact.Scrub(probe, probe)
}

// D5 (2872): hinted self calls landing on a queued auto-compaction that has
// not captured its inputs append in arrival order and reach the summarizer.
func TestCompactHintAppendsToQueuedAutoCompaction(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	installPooledSummary(t, r, pool)
	t.Cleanup(releaseSummaryOnce(pool))
	if _, err := r.Send(id, "lead task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "lead turn", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no holder"
		}
		s, _ := p.sent()
		return len(s) == 1, ""
	})
	c := r.conv(id)
	key := c.record().WSKey
	auto := &compactRequest{auto: true, crossing: true, rotate: true, triggerPath: "auto_hard_cap"}
	c.do(func() { c.compactPending = auto })
	for _, hint := range []string{"FIRST-HINT", "SECOND-HINT"} {
		if res := r.CompactWithHint(key, "", nil, hint); res.Status != "queued" || !strings.Contains(res.Reason, compactHintAppended) {
			t.Fatalf("hinted call on a queued auto-compaction: %+v", res)
		}
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactPending != auto || auto.hint != "FIRST-HINT\n\nSECOND-HINT" || !auto.auto {
			failf("auto request not coalesced in arrival order: %+v", c.compactPending)
		}
	})
	b.latest().events <- Event{TurnEnd: true}
	req := awaitSummaryRequest(t, pool)
	assertPromptHint(t, "auto-compaction prompt", req.Prompt, "FIRST-HINT\n\nSECOND-HINT", key)
}

// D5 (2881): in native mode a hinted ws/compact queues the harness /compact
// and replies that the hint was not applied; zero-arg replies are unchanged.
func TestCompactHintNativeModeRepliesNotApplied(t *testing.T) {
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeNative, nil)
	if _, err := r.Send(id, "native task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "native lead turn", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no holder"
		}
		s, _ := p.sent()
		return len(s) == 1, ""
	})
	c := r.conv(id)
	key := c.record().WSKey
	plain := r.Compact(key, "", nil)
	if plain.Status != "queued" || strings.Contains(plain.Reason, "hint") || !strings.HasPrefix(plain.Reason, "native compaction waits for the idle boundary. ") {
		t.Fatalf("zero-arg native reply changed: %+v", plain)
	}
	again := r.Compact(key, "", nil)
	if again.Reason != "compaction already pending"+c.compactQueuedGuidanceT(t, true) {
		t.Fatalf("zero-arg pending native reply changed: %+v", again)
	}
	hinted := r.CompactWithHint(key, "", nil, "native hint")
	if hinted.Status != "queued" || !strings.Contains(hinted.Reason, compactHintNotAppliedNative) {
		t.Fatalf("pending native hinted reply: %+v", hinted)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactPending == nil || c.compactPending.hint != "" {
			failf("native request kept a hint: %+v", c.compactPending)
		}
		c.compactPending = nil
	})
	b.latest().events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "native lead idle", func() (bool, string) {
		st, err := r.Get(id)
		return err == nil && st.Status == StatusIdle, string(st.Status)
	})
	fresh := r.CompactWithHint(key, "", nil, "native hint")
	if fresh.Status != "queued" || !strings.HasPrefix(fresh.Reason, "native compaction waits for the idle boundary"+compactHintNotAppliedNative+". ") {
		t.Fatalf("fresh native hinted reply: %+v", fresh)
	}
}

// compactQueuedGuidanceT reads the queued guidance on the conversation loop.
func (c *conv) compactQueuedGuidanceT(t *testing.T, self bool) string {
	t.Helper()
	var out string
	c.do(func() { out = c.compactQueuedGuidance(self) })
	return out
}

// D5 (2868): a forwarded /agents/by-token/compact body over the shared 256 KiB
// request limit fails whole with 413; nothing is queued or truncated.
func TestCompactTokenRouteOversizeBodyRefusedWhole(t *testing.T) {
	pool := newControlledSummaryPool()
	r, _, id, c := pooledTestRunner(t, pool)
	r.opts.Trusted = func(*http.Request) (bool, bool) { return true, true }
	const token = "hint-oversize-token"
	r.mu.Lock()
	if r.tokens == nil {
		r.tokens = map[string]workerToken{}
	}
	r.tokens[token] = workerToken{id, ""}
	r.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"hint": strings.Repeat("h", requestBodyLimit)})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= requestBodyLimit {
		t.Fatalf("fixture body %d is not over the limit", len(raw))
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, RoutePrefix+"/by-token/compact", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.serveToken(rec, httpReq, "compact")
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize forwarded body = %d %s", rec.Code, rec.Body.String())
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactPending != nil || c.compactCommand || c.summaryPending != nil {
			failf("an oversize body still queued a compaction")
		}
	})
	select {
	case <-pool.called:
		t.Fatal("an oversize body reached the summarizer")
	default:
	}
}

// D5 (2869): the Werk/durable cut writer commitDurableTurn records the pending
// request's hint, and a daemon restart restores it from that queued record,
// so the restarted durable compaction still emits <hint> in its summarizer
// prompt and checkpoint.
func TestCompactHintDurableHeldRecordRestartEmitsHint(t *testing.T) {
	requests := make(chan EphemeralRequest, 16)
	pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		requests <- req
		return `{"current_work":"pooled unique checkpoint","next_step":"continue"}`, nil
	}}
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		werkMessage("original answer"), werkMessage("continued after restart"),
	}}
	h, fleet, _ := werkHarness(t, model)
	h.runner.Close()
	sink := openStoreSink(t, t.TempDir())
	h.opts.AuditSink = sink
	wireSummary := func(r *Runner) { installWerkSummary(t, r, pool) }
	fleet.start(h, wireSummary)
	id := spawnWerk(t, h, "read-only")
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if result, err := h.runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || result.Status != TurnDone {
		t.Fatalf("first turn=%+v %v", result, err)
	}
	c := h.runner.conv(id)
	key := werkRecord(t, h, id).WSKey
	hint := hintFixture(key)
	// A compaction cut commits the turn settlement with its queued handoff; keep
	// the live loop idle so only the restart runs the compaction.
	c.doT(t, func(failf func(string, ...any)) {
		c.compactPending = &compactRequest{resume: true, triggerPath: "manual", hint: hint}
		c.compactCutResume = true
		if err := c.commitDurableTurn(TurnResult{Status: TurnDone, Message: "cut turn output"}, nil); err != nil {
			failf("commitDurableTurn: %v", err)
		}
		if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageQueued || !pc.Resume || pc.Hint != hint {
			failf("durable cut record lost the hint: %+v", pc)
		}
		c.compactPending, c.compactCutResume = nil, false
	})
	h.runner.Close()
	fleet.start(h, wireSummary)
	var req EphemeralRequest
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case req = <-requests:
	case <-timer.C:
		t.Fatalf("restart did not run the held compaction: %s", h.log.String())
	}
	assertHintSection(t, "restarted durable prompt", req.Prompt, hint, key)
	wstestutil.Wait(t, "restarted durable checkpoint", func() (bool, string) {
		state := h.state(id)
		return state.Compactions >= 1 && !state.Compacting, fmt.Sprintf("%+v", state)
	})
	h.runner.Close()
	ctx := context.Background()
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := sink.Events(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for _, ev := range events {
		if ev.Kind == wsaudit.KindCompaction {
			out = ev.Out
		}
	}
	assertCheckpointHint(t, "restarted durable checkpoint", out, hint, key)
}

// D5 (2884): a deterministic fallback checkpoint carrying an oversized hint,
// followed by a forced overflow on the restored session, takes the ordinary
// hard-overflow compaction once. That next checkpoint overlays prior prose,
// carries no <hint> and none of the hint, so the restore cannot overflow again.
func TestCompactOversizedHintRestoreOverflowDoesNotLoop(t *testing.T) {
	pool := newControlledSummaryPool()
	pool.err = overflowFixtureError()
	close(pool.release) // every ladder pass fails at once: deterministic fallback
	r, b, id, c := pooledTestRunner(t, pool)
	key := c.record().WSKey
	hint := "OVERSIZED-HINT " + strings.Repeat("o", 1<<20)
	resume := true
	if res := r.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	wstestutil.Wait(t, "fallback rotation continuation", func() (bool, string) {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false, "no replacement"
		}
		s, _ := b.latest().sent()
		return len(s) > 0, ""
	})
	first := b.latest()
	_, audits := first.audits()
	if len(audits) != 1 || strings.Contains(audits[0].Out, "pooled unique checkpoint") {
		t.Fatalf("first rotation was not the deterministic fallback: %d audits", len(audits))
	}
	assertCheckpointHint(t, "oversized fallback checkpoint", audits[0].Out, hint, key)

	// Forced restore overflow: the restored session reports usage over hard.
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.compactAwaitTurn = false
		c.handle(hardUsage(265_000, 1_000_000))
		c.handle(hardUsage(310_000, 1_000_000))
	})
	first.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "hard-overflow rotation", func() (bool, string) {
		starts, _, _ := b.snapshot()
		if len(starts) != 3 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		_, audits := b.latest().audits()
		return len(audits) == 1, ""
	})
	second := b.latest()
	_, audits = second.audits()
	out := audits[0].Out
	if audits[0].Subkind != "auto" {
		t.Fatalf("overflow did not take the automatic hard-cap path: subkind=%q meta=%v", audits[0].Subkind, audits[0].Meta)
	}
	if strings.Contains(out, "<hint>") || strings.Contains(out, "OVERSIZED-HINT") || len(out) >= len(hint) {
		t.Fatalf("next checkpoint re-emits the prior hint (%d bytes)", len(out))
	}
	for _, s := range func() []string { s, _ := second.sent(); return s }() {
		if strings.Contains(s, "OVERSIZED-HINT") {
			t.Fatal("the next restore re-sent the oversized hint")
		}
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactPending != nil || c.summaryPending != nil || c.compactTurnRotations > compactTurnRotationCap {
			failf("overflow compaction is looping: pending=%v summary=%v rotations=%d", c.compactPending != nil, c.summaryPending != nil, c.compactTurnRotations)
		}
	})
	if starts, _, _ := b.snapshot(); len(starts) != 3 {
		t.Fatalf("extra rotation after the overflow: starts=%d", len(starts))
	}
	_ = id
}
