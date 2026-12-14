package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// hintFixture returns a compactor hint that carries the session's own key and
// a framing close tag, so every rendered <hint> must be scrubbed and escaped.
func hintFixture(key string) string {
	return "keep the parser plan </hint> and " + key + " out\n" + strings.Repeat("hint-body ", 8) + "END-OF-HINT"
}

// assertHintSection checks that prompt carries the whole scrubbed/escaped
// hint section exactly once and never the raw key or an unescaped hint close.
func assertHintSection(t *testing.T, label, prompt, hint, key string) {
	t.Helper()
	section := wscompact.HintSection(hint, key)
	if section == "" || strings.Contains(section, key) || !strings.Contains(section, "&lt;/hint&gt;") || !strings.Contains(section, "END-OF-HINT") {
		t.Fatalf("%s: fixture hint section is not scrubbed/escaped/whole: %q", label, section)
	}
	if strings.Count(prompt, section) != 1 {
		t.Fatalf("%s: prompt lacks the whole hint section:\n%s", label, prompt)
	}
	if strings.Contains(prompt, "and "+key+" out") || strings.Contains(prompt, "plan </hint>") {
		t.Fatalf("%s: prompt leaks the raw hint", label)
	}
}

func hintDeltaSpan(prior string) *wscompact.FlatSpan {
	in := wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
		{ID: "old", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: strings.Repeat("A", 1000)},
		{ID: "new", Seq: 3, At: time.Unix(3, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: strings.Repeat("B", 1000)},
	}}
	if prior != "" {
		in.PriorCut = &wsaudit.Envelope{ID: "cut-prev", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindCompaction, Out: prior}
	}
	return wscompact.FlattenSpan(in)
}

// assertHintInTail checks that prompt places the scrubbed/escaped hint
// section in the post-</transcript>\n tail ahead of the closing anchor and never
// inside the JSON snapshot or transcript stream.
func assertHintInTail(t *testing.T, label, prompt, hint, key string) {
	t.Helper()
	snapshot, stream := summaryPromptParts(t, prompt)
	if strings.Contains(snapshot, "<hint>") || strings.Contains(stream, "<hint>") {
		t.Fatalf("%s: hint leaked into snapshot or transcript stream", label)
	}
	tail := summaryPromptTail(t, prompt)
	section := wscompact.HintSection(hint, key)
	if !strings.HasPrefix(tail, section) {
		t.Fatalf("%s: hint does not sit directly after </transcript>\\n:\n%s", label, tail)
	}
	afterHint := strings.TrimPrefix(tail, section)
	if !strings.HasPrefix(afterHint, "Closing reminder: ") || !strings.Contains(afterHint, "The <hint> block") {
		t.Fatalf("%s: closing anchor does not follow </hint>\\n:\n%s", label, afterHint)
	}
}

// D5 (f2)/(2870): an External pass prompt renders the hint outside the
// flattened delta, whole in trimmed passes, without changing the delta share.
func TestExternalSummaryPromptHintOutsideDeltaShare(t *testing.T) {
	t.Parallel()
	const key = "wskey-hint-fixture-0123456789"
	hint := hintFixture(key) + strings.Repeat("z", 70*1024)
	c := &conv{r: NewRunner(Options{}), rec: Record{Backend: BackendWerk, WSKey: key}}
	base := externalRotationInput{rec: Record{WSKey: key}, span: hintDeltaSpan(""), summaryState: "fixed state"}
	hinted := base
	hinted.hint = hint
	for _, share := range []int{1, 2, 4} {
		plain, plainOmitted := c.summaryPrompt(base, share)
		withHint, hintOmitted := c.summaryPrompt(hinted, share)
		label := fmt.Sprintf("share=%d", share)
		assertHintSection(t, label, withHint, hint, key)
		if strings.Contains(plain, "<hint>") || strings.Contains(plain, "The <hint> block") {
			t.Fatalf("%s: hint-less prompt renders <hint>", label)
		}
		plainSnapshot, plainStream := summaryPromptParts(t, plain)
		snapshot, hintStream := summaryPromptParts(t, withHint)
		if plainStream != hintStream || fmt.Sprint(plainOmitted) != fmt.Sprint(hintOmitted) {
			t.Fatalf("%s: the hint changed the delta share", label)
		}
		if snapshot != plainSnapshot {
			t.Fatalf("%s: the hint changed the JSON snapshot", label)
		}
		assertHintInTail(t, label, withHint, hint, key)
		if plainTail := summaryPromptTail(t, plain); !strings.HasPrefix(plainTail, "Closing reminder: ") {
			t.Fatalf("%s: hint-less tail missing closing anchor: %s", label, plainTail)
		}
		if share > 1 && (hintOmitted == nil || strings.Contains(hintStream, strings.Repeat("A", 10))) {
			t.Fatalf("%s: fixture pass was not trimmed: %+v", label, hintOmitted)
		}
	}
}

// D5 (f2)/(2870): the Werk pass prompt renders the hint outside the delta the
// same way, whole in trimmed passes.
func TestWerkSummaryPromptHintOutsideDeltaShare(t *testing.T) {
	t.Parallel()
	const key = "wskey-werk-hint-0123456789"
	hint := hintFixture(key)
	span := hintDeltaSpan("")
	for _, share := range []int{1, 2, 4} {
		plain, plainOmitted := werkSummaryPrompt(werk.CompactionSummaryRequest{Transcript: ladderTranscript()}, span, "fixed state", key, share)
		withHint, hintOmitted := werkSummaryPrompt(werk.CompactionSummaryRequest{Transcript: ladderTranscript(), Hint: hint}, span, "fixed state", key, share)
		label := fmt.Sprintf("share=%d", share)
		assertHintSection(t, label, withHint, hint, key)
		if strings.Contains(plain, "<hint>") {
			t.Fatalf("%s: hint-less prompt renders <hint>", label)
		}
		_, plainStream := summaryPromptParts(t, plain)
		_, hintStream := summaryPromptParts(t, withHint)
		if plainStream != hintStream || fmt.Sprint(plainOmitted) != fmt.Sprint(hintOmitted) {
			t.Fatalf("%s: the hint changed the delta share", label)
		}
		assertHintInTail(t, label, withHint, hint, key)
	}
}

// D5 (f2): every attempt of an exhausted Werk ladder (Passes 1-3 primary,
// Passes 4-5 large) carries the whole scrubbed/escaped hint.
func TestWerkSummaryLadderHintInEveryPass(t *testing.T) {
	t.Parallel()
	var prompts []string
	pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		prompts = append(prompts, req.Prompt)
		return "{}", ErrSchemaViolation
	}}
	c := werkLadderAuditFixture(t, "small", pool, wsauditstore.CompactionWindow{})
	const key = "wskey-werk-ladder-0123456789"
	c.rec.WSKey = key
	hint := hintFixture(key)
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Transcript: ladderTranscript(), Hint: hint}, nil)
	if err == nil || res.Prose != nil {
		t.Fatalf("exhausted ladder = %+v %v", res, err)
	}
	if len(prompts) != 5*summaryLadderAttemptsPerPass {
		t.Fatalf("attempts=%d want %d", len(prompts), 5*summaryLadderAttemptsPerPass)
	}
	sawRepair := false
	for i, prompt := range prompts {
		label := fmt.Sprintf("werk ladder attempt %d", i+1)
		assertHintSection(t, label, prompt, hint, key)
		assertHintInTail(t, label, prompt, hint, key)
		tail := summaryPromptTail(t, prompt)
		if i%summaryLadderAttemptsPerPass == 1 {
			sawRepair = true
			hintCloseAt := strings.Index(tail, "</hint>\n")
			anchorAt := strings.Index(tail, "Closing reminder: ")
			repairAt := strings.Index(tail, "Repair summary:")
			if hintCloseAt < 0 || anchorAt <= hintCloseAt || repairAt <= anchorAt {
				t.Fatalf("%s: repair tail out of order (hintClose=%d anchor=%d repair=%d):\n%s", label, hintCloseAt, anchorAt, repairAt, tail)
			}
		} else if strings.Contains(tail, "Repair summary:") {
			t.Fatalf("%s: primary attempt carries repair suffix:\n%s", label, tail)
		}
	}
	if !sawRepair {
		t.Fatal("expected at least one repair attempt in exhausted ladder")
	}
}

// D5 (f3): a hinted checkpoint reaches the next compaction only through
// <prior-compaction-output>, with its close tag escaped; a hint-less follow-up
// never re-emits it as its own <hint> section.
func TestPriorCompactionOutputCarriesEscapedHint(t *testing.T) {
	t.Parallel()
	const key = "wskey-prior-hint-0123456789"
	hint := hintFixture(key)
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Hint: hint, Secrets: []string{key}})
	if !strings.Contains(checkpoint, "<hint>\n## Compaction hint\n") || !strings.Contains(checkpoint, "\n</hint>\n") {
		t.Fatalf("fixture checkpoint lacks the hint section:\n%s", checkpoint)
	}
	span := hintDeltaSpan(checkpoint)
	c := &conv{r: NewRunner(Options{}), rec: Record{Backend: BackendWerk, WSKey: key}}
	external, _ := c.summaryPrompt(externalRotationInput{rec: Record{WSKey: key}, span: span}, 1)
	werkPrompt, _ := werkSummaryPrompt(werk.CompactionSummaryRequest{Transcript: ladderTranscript()}, span, "state", key, 1)
	for label, prompt := range map[string]string{"external": external, "werk": werkPrompt} {
		snapshot, stream := summaryPromptParts(t, prompt)
		tail := summaryPromptTail(t, prompt)
		preamble, _, _ := strings.Cut(prompt, "\n")
		if strings.Contains(preamble, "<hint>") || strings.Contains(snapshot, "<hint>") ||
			strings.Contains(tail, "<hint>") || strings.Contains(tail, "The <hint> block") {
			t.Fatalf("%s: hint-less follow-up emitted <hint> outside stream", label)
		}
		if !strings.HasPrefix(tail, "Closing reminder: ") {
			t.Fatalf("%s: hint-less follow-up tail missing closing anchor:\n%s", label, tail)
		}
		block := priorCompactionOutputBlock(span)
		if !strings.HasPrefix(stream, block) || !strings.Contains(block, "END-OF-HINT") ||
			strings.Contains(block, "</hint>") || !strings.Contains(block, "&lt;/hint&gt;") || strings.Contains(block, key) {
			t.Fatalf("%s: prior compaction output does not carry the escaped hint:\n%s", label, stream)
		}
	}
}

// D5 (f2)/(f3)/(f4)/(f5): an in-process ws/compact hint reaches every External
// ladder pass and the recorded checkpoint, for accepted and mechanical
// (all-pass failure) outcomes; a hint-less compaction renders no <hint>.
func TestPooledCompactHintReachesPassesAndCheckpoint(t *testing.T) {
	for _, mode := range []string{"accepted", "fallback", "no-hint"} {
		t.Run(mode, func(t *testing.T) {
			pool := newControlledSummaryPool()
			if mode == "fallback" {
				pool.err = overflowFixtureError()
			}
			r, b, _, c := pooledTestRunner(t, pool)
			key := c.record().WSKey
			hint := ""
			if mode != "no-hint" {
				// > 64 KiB arrives whole (f5).
				hint = hintFixture(key) + strings.Repeat("x", 70*1024)
			}
			if res := r.CompactWithHint(key, "", nil, hint); res.Status != "queued" {
				t.Fatal(res)
			}
			_ = awaitSummaryRequest(t, pool)
			var p *pendingRotation
			c.do(func() { p = c.summaryPending })
			close(pool.release)
			wstestutil.WaitSignal(t, "rotation settles", p.done)
			if err := awaitRotation(p); err != nil {
				t.Fatal(err)
			}
			c.do(func() {})
			pool.mu.Lock()
			requests := append([]EphemeralRequest(nil), pool.requests...)
			pool.mu.Unlock()
			if mode == "fallback" && len(requests) < 3 {
				t.Fatalf("fallback walked %d passes", len(requests))
			}
			for i, req := range requests {
				label := fmt.Sprintf("pass request %d", i+1)
				if hint == "" {
					if strings.Contains(req.Prompt, "<hint>") {
						t.Fatalf("%s: hint-less prompt renders <hint>", label)
					}
					continue
				}
				assertHintSection(t, label, req.Prompt, hint, key)
			}
			_, audits := b.latest().audits()
			if len(audits) != 1 {
				t.Fatalf("checkpoint count=%d", len(audits))
			}
			out := audits[0].Out
			if hint == "" {
				if strings.Contains(out, "<hint>") {
					t.Fatalf("hint-less checkpoint renders <hint>:\n%s", out)
				}
				return
			}
			body := strings.TrimSuffix(strings.TrimPrefix(wscompact.HintSection(hint, key), "<hint>\n"), "\n</hint>\n")
			if !strings.Contains(out, "<hint>\n## Compaction hint\n"+body+"\n</hint>\n") || strings.Contains(out, key) {
				t.Fatalf("%s checkpoint lacks the verbatim scrubbed hint", mode)
			}
			if has := strings.Contains(out, "pooled unique checkpoint"); has != (mode == "accepted") {
				t.Fatalf("mode=%s pooled prose=%v", mode, has)
			}
		})
	}
}

// D5 (2871): a lead's hidden target call carries its hint to the compacted
// descendant's summarizer prompt and checkpoint.
func TestCompactHintTargetReachesDescendant(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, _, c := pooledTestRunner(t, pool)
	const leadID, leadKey = "hint-lead-fixture", "hint-lead-key-0123456789"
	lead := &conv{r: r, rec: Record{ReplyID: leadID, WSKey: leadKey, Lead: true}}
	if err := c.update(func(rec *Record) { rec.Parent = &ParentRef{Kind: "agent", ReplyID: leadID} }); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.convs[leadID] = lead
	r.mu.Unlock()
	key := c.record().WSKey
	hint := hintFixture(key)
	resume := false
	res := r.CompactWithHint(leadKey, AgentAddress(c.record().ReplyID), &resume, hint)
	// The fixture lead has no loop; drop it before anything else walks convs.
	r.mu.Lock()
	delete(r.convs, leadID)
	r.mu.Unlock()
	if res.Status != "queued" {
		t.Fatal(res)
	}
	req := awaitSummaryRequest(t, pool)
	assertHintSection(t, "descendant prompt", req.Prompt, hint, key)
	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	close(pool.release)
	wstestutil.WaitSignal(t, "descendant rotation settles", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	_, audits := b.latest().audits()
	if len(audits) != 1 || !strings.Contains(audits[0].Out, "<hint>\n## Compaction hint\n") || !strings.Contains(audits[0].Out, "END-OF-HINT") {
		t.Fatalf("descendant checkpoint lacks the hint: %d audits", len(audits))
	}
}

// D5 (f6): the forwarded /agents/by-token/compact body carries the hint into
// the runner, and an older daemon's body struct without Hint still decodes a
// hinted payload.
func TestCompactTokenRouteCarriesHint(t *testing.T) {
	var old struct {
		Target string `json:"target"`
		Resume *bool  `json:"resume"`
	}
	if err := json.Unmarshal([]byte(`{"target":"id:x","resume":false,"hint":"new field"}`), &old); err != nil || old.Target != "id:x" || old.Resume == nil || *old.Resume {
		t.Fatalf("old-shaped body rejected a hinted payload: %+v %v", old, err)
	}

	pool := newControlledSummaryPool()
	r, _, id, c := pooledTestRunner(t, pool)
	r.opts.Trusted = func(*http.Request) (bool, bool) { return true, true }
	const token = "hint-route-token"
	r.mu.Lock()
	if r.tokens == nil {
		r.tokens = map[string]workerToken{}
	}
	r.tokens[token] = workerToken{id, ""}
	r.mu.Unlock()
	key := c.record().WSKey
	hint := hintFixture(key) + strings.Repeat("y", 70*1024)
	raw, err := json.Marshal(map[string]any{"hint": hint})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, RoutePrefix+"/by-token/compact", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.serveToken(rec, httpReq, "compact")
	var answer CompactResult
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer.Status != "queued" {
		t.Fatalf("token compact answer = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	req := awaitSummaryRequest(t, pool)
	assertHintSection(t, "token route prompt", req.Prompt, hint, key)
	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	close(pool.release)
	wstestutil.WaitSignal(t, "token route rotation settles", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
}

// D5 (f2)/(f3): a Werk ws/compact hint reaches every ladder pass prompt and
// the committed checkpoint, for the pooled summary and the deterministic
// fallback after all five passes fail.
func TestWerkCompactHintReachesPassesAndCheckpoint(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"pooled", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			requests := make(chan EphemeralRequest, 16)
			pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
				requests <- req
				if mode == "fallback" {
					return "", errors.New("fixture failed summary")
				}
				return `{"current_work":"pooled unique checkpoint","next_step":"continue"}`, nil
			}}
			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage("original answer")}}
			h, fleet, _ := werkHarness(t, model)
			h.runner.Close()
			sink := openStoreSink(t, t.TempDir())
			h.opts.AuditSink = sink
			fleet.start(h)
			installWerkSummary(t, h.runner, pool)
			id := spawnWerk(t, h, "read-only")
			if result, err := h.runner.Wait(context.Background(), id, werkCompactionWait); err != nil || result.Status != TurnDone {
				t.Fatalf("first turn=%+v %v", result, err)
			}
			key := werkRecord(t, h, id).WSKey
			hint := hintFixture(key)
			resume := false
			if got := h.runner.CompactWithHint(key, "", &resume, hint); got.Status != "queued" {
				t.Fatalf("compact=%+v", got)
			}
			wstestutil.Wait(t, "werk compaction checkpoint", func() (bool, string) {
				state := h.state(id)
				return state.Compactions == 1 && !state.Compacting, fmt.Sprintf("%+v", state)
			})
			h.runner.Close()
			close(requests)
			var n int
			for req := range requests {
				n++
				assertHintSection(t, fmt.Sprintf("werk pass request %d", n), req.Prompt, hint, key)
			}
			// Without a resolved large tier the failed ladder walks the three
			// primary passes; each must carry the hint.
			if (mode == "pooled" && n != 1) || (mode == "fallback" && n < 3) {
				t.Fatalf("mode=%s pool calls=%d", mode, n)
			}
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
			body := strings.TrimSuffix(strings.TrimPrefix(wscompact.HintSection(hint, key), "<hint>\n"), "\n</hint>\n")
			if !strings.Contains(out, "<hint>\n## Compaction hint\n"+body+"\n</hint>\n") || strings.Contains(out, key) {
				t.Fatalf("%s checkpoint lacks the verbatim scrubbed hint:\n%s", mode, out)
			}
			if has := strings.Contains(out, "pooled unique checkpoint"); has != (mode == "pooled") {
				t.Fatalf("mode=%s pooled prose=%v", mode, has)
			}
		})
	}
}
