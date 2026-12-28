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

func TestExternalSummaryPromptHintOutsideDelta(t *testing.T) {
	t.Parallel()
	const key = "wskey-hint-fixture-0123456789"
	hint := hintFixture(key) + strings.Repeat("z", 70*1024)
	base := externalRotationInput{rec: Record{WSKey: key}, span: hintDeltaSpan(""), summaryState: "fixed state"}
	hinted := base
	hinted.hint = hint
	plain := singleFoldPrompt(t, externalFoldInput(base))
	withHint := singleFoldPrompt(t, externalFoldInput(hinted))
	assertHintSection(t, "external", withHint, hint, key)
	assertHintInTail(t, "external", withHint, hint, key)
	plainSnapshot, plainStream, plainTail := splitSummaryPrompt(t, plain)
	snapshot, stream := summaryPromptParts(t, withHint)
	if plainSnapshot != snapshot || plainStream != stream || strings.Contains(plain, "<hint>") || !strings.HasPrefix(plainTail, "Closing reminder: ") {
		t.Fatal("hint changed fixed fields or leaked into unhinted prompt")
	}
}

func TestWerkSummaryHintOnlyOnFinalWindowAndRepair(t *testing.T) {
	t.Parallel()
	var prompts []string
	pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		prompts = append(prompts, req.Prompt)
		if len(prompts)%2 == 1 {
			return "", ErrSchemaViolation
		}
		return fmt.Sprintf(`{"current_work":"merged window %d"}`, len(prompts)/2), nil
	}}
	c := werkFoldAuditFixture(t, "small", pool, foldAuditFixture(180))
	const key = "wskey-werk-fold-0123456789"
	c.rec.WSKey = key
	hint := hintFixture(key)
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Hint: hint}, nil)
	if err != nil || res.Link.Pass < 2 || len(prompts) != 2*res.Link.Pass {
		t.Fatalf("link=%+v attempts=%d err=%v", res.Link, len(prompts), err)
	}
	for i, prompt := range prompts {
		label := fmt.Sprintf("request %d", i+1)
		if i%2 == 1 && prompt != prompts[i-1]+summaryRepairSuffix || i%2 == 0 && !strings.HasSuffix(prompt, "</fold-window>") {
			t.Fatalf("%s: misplaced repair", label)
		}
		snapshot, _ := summaryPromptParts(t, prompt)
		if strings.Contains(snapshot, "loaded state") != (i >= len(prompts)-2) {
			t.Fatalf("%s: fresh state must accompany only the final hint", label)
		}
		if i < len(prompts)-2 {
			if !strings.Contains(prompt, `mode="intermediate"`) || strings.Contains(prompt, "<hint>") || strings.Contains(prompt, "END-OF-HINT") {
				t.Fatalf("%s: hint in intermediate prompt", label)
			}
			continue
		}
		if !strings.Contains(prompt, `mode="final"`) {
			t.Fatalf("%s: missing final mode", label)
		}
		assertHintSection(t, label, prompt, hint, key)
		assertHintInTail(t, label, prompt, hint, key)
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
	external := singleFoldPrompt(t, externalFoldInput(externalRotationInput{rec: Record{WSKey: key}, span: span}))
	werkPrompt := singleFoldPrompt(t, werkFoldInput(werk.CompactionSummaryRequest{}, span, "state", key))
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

// Preserve the whole external hint on the final window and in the cut,
// including deterministic fallback after a failed repair.
func TestPooledCompactHintReachesPassesAndCheckpoint(t *testing.T) {
	for _, mode := range []string{"accepted", "fallback", "no-hint"} {
		t.Run(mode, func(t *testing.T) {
			pool := newControlledSummaryPool()
			if mode == "fallback" {
				pool.err = ErrSchemaViolation
			}
			var configure func(*Options)
			if mode == "accepted" {
				// The delta fits by itself. Reserving the final hint forces
				// a second window. Reject both initial responses once.
				configure = func(o *Options) { o.AuditWindow = &evidenceWindowFixture{window: foldAuditFixture(155)} }
				pool.results = []summaryPoolResult{{err: ErrSchemaViolation}, {raw: `{"current_work":"first window"}`}, {err: ErrInvalidJSONResponse}}
			}
			r, b, _, c := pooledTestRunnerWith(t, pool, configure, nil)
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
			// Fallback spends the whole per-window rejection allowance.
			want := map[string]int{"accepted": 4, "fallback": summaryFoldMaxAttemptsPerWindow, "no-hint": 1}[mode]
			if len(requests) != want {
				t.Fatalf("requests=%d want=%d", len(requests), want)
			}
			for i, req := range requests {
				label := fmt.Sprintf("pass request %d", i+1)
				first := i - i%2
				if mode == "fallback" {
					first = 0
				}
				if i != first && req.Prompt != requests[first].Prompt+summaryRepairSuffix {
					t.Fatalf("%s: wrong repair prompt", label)
				}
				if mode == "accepted" && i < 2 {
					if !strings.Contains(req.Prompt, `mode="intermediate"`) || strings.Contains(req.Prompt, "<hint>") || strings.Contains(req.Prompt, "END-OF-HINT") {
						t.Fatalf("%s: expected unhinted intermediate window", label)
					}
					continue
				}
				if !strings.Contains(req.Prompt, `mode="final"`) {
					t.Fatalf("%s: missing final mode", label)
				}
				if hint == "" {
					if strings.Contains(req.Prompt, "<hint>") {
						t.Fatalf("%s: hint-less prompt renders <hint>", label)
					}
					continue
				}
				assertHintSection(t, label, req.Prompt, hint, key)
				assertHintInTail(t, label, req.Prompt, hint, key)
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

// Preserve the Werk hint in the committed checkpoint on success and failure.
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
			fleet.start(h, func(r *Runner) { installWerkSummary(t, r, pool) })
			id := spawnWerk(t, h, "read-only")
			if result, err := h.runner.Wait(context.Background(), id, time.Until(wstestutil.WaitDeadline(t))); err != nil || result.Status != TurnDone {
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
			// An unclassified failure retries as transient turn_failed.
			wantCalls := 1
			if mode == "fallback" {
				wantCalls = summaryFoldMaxAttemptsPerWindow
			}
			if n != wantCalls {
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
