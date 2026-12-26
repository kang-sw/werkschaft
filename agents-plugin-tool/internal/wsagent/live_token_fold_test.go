package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Each production fold gets source text that nothing masks before the request:
// a fold built without the runner's lookup sends the value to the pool.

// setLiveState makes the summary's session state hold the live value.
func (s liveSurface) setLiveState(r *Runner) {
	w := r.compactionSummaryWiring()
	w.State = func(string) string { return s.text("state") }
	r.SetCompactionSummary(w)
}

// assertRequests checks the prompts of a fold that rejects every first reply.
func (s liveSurface) assertRequests(t *testing.T, prompts []string, intermediate, final []string) {
	t.Helper()
	if len(prompts) < 4 || len(prompts)%2 != 0 {
		t.Fatalf("%d requests, want a retry in each of two or more windows", len(prompts))
	}
	for i, prompt := range prompts {
		want, mode := intermediate, `mode="intermediate"`
		if i >= len(prompts)-2 {
			want, mode = final, `mode="final"`
		}
		label := fmt.Sprintf("request %d", i+1)
		if !strings.Contains(prompt, mode) {
			t.Errorf("%s: want %s", label, mode)
		}
		if i%2 == 1 {
			assertFoldRepairPrompt(t, prompts[i-1], prompt)
		}
		s.assert(t, label, prompt, want...)
	}
}

func TestLiveTokenExternalFoldRequests(t *testing.T) {
	pool := newControlledSummaryPool()
	// The delta fits by itself. The long hint forces a second window.
	r, _, c := rotationWorkerWith(t, BackendClaude, wsconfig.CompactionModeWS, func(o *Options) {
		o.AuditWindow = &evidenceWindowFixture{window: foldAuditFixture(155)}
	})
	installPooledSummary(t, r, pool)
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	s := newLiveSurface(r)
	s.setLiveState(r)
	firstReply := s.summaryReply()
	pool.raw = strings.ReplaceAll(firstReply, "pooled", "pooled final")
	pool.results = []summaryPoolResult{{err: ErrSchemaViolation}, {raw: firstReply}, {err: ErrInvalidJSONResponse}}
	var updateErr error
	c.do(func() {
		updateErr = c.update(func(rec *Record) {
			rec.InitialPrompt, rec.LatestInstruction = s.text("first task"), s.text("latest task")
			rec.Mail = []string{s.text("held mail")}
		})
	})
	if err := updateErr; err != nil {
		t.Fatal(err)
	}
	if got := r.CompactWithHint(c.record().WSKey, "", nil, s.text("hint")+strings.Repeat(" x", 35<<10)); got.Status != "queued" {
		t.Fatalf("compaction status %q", got.Status)
	}
	awaitSummaryRequest(t, pool)
	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	if rec := c.record(); rec.InitialPrompt != s.text("first task") || !slices.Equal(rec.Mail, []string{s.text("held mail")}) {
		t.Error("the fold changed its source record")
	}
	close(pool.release)
	wstestutil.WaitSignal(t, "rotation settles", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	var prompts []string
	for _, req := range pool.requests {
		prompts = append(prompts, req.Prompt)
	}
	pool.mu.Unlock()
	s.assertRequests(t, prompts, []string{"first task"},
		[]string{"first task", "latest task", "state", "held mail", "hint", "pooled", "pooled next"})
}

func TestLiveTokenMigrationFoldRequests(t *testing.T) {
	h, pool, id, _ := startSnapshotFoldFixture(t)
	s := newLiveSurface(h.runner)
	pool.raw = s.summaryReply()
	close(pool.release)
	frozen, _, err := h.runner.resident(id).freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	frozen.InitialPrompt, frozen.LatestInstruction = s.text("first task"), s.text("latest task")
	frozen.SummaryState, frozen.HeldMail = s.text("state"), s.text("held mail")
	frozen.PriorSummary = emptyWorkerSummary()
	frozen.PriorSummary.Prose[0] = s.text("prior")
	// The new turns fit one window, so this fold has one request and a retry.
	pool.results = []summaryPoolResult{{err: ErrSchemaViolation}}
	before, err := json.Marshal(frozen)
	if err != nil {
		t.Fatal(err)
	}
	if _, fallback, err := h.runner.foldMigration(context.Background(), frozen, false); err != nil || fallback {
		t.Fatalf("fold: fallback %v, %v", fallback, err)
	}
	if after, err := json.Marshal(frozen); err != nil || string(after) != string(before) {
		t.Error("the fold changed its frozen snapshot")
	}
	first, retry := awaitSummaryRequest(t, pool).Prompt, awaitSummaryRequest(t, pool).Prompt
	assertFoldRepairPrompt(t, first, retry)
	for _, prompt := range []string{first, retry} {
		s.assert(t, "request", prompt, "first task", "latest task", "state", "held mail", "prior")
	}
}

func TestLiveTokenWerkFoldRequests(t *testing.T) {
	var s liveSurface
	var prompts []string
	c := werkFoldAuditFixture(t, "small", werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		prompts = append(prompts, req.Prompt)
		if len(prompts)%2 == 1 {
			return "", ErrSchemaViolation
		}
		return s.summaryReply()[:1] + fmt.Sprintf(`"residual_details":"window %d",`, len(prompts)) + s.summaryReply()[1:], nil
	}}, foldAuditFixture(180))
	s = newLiveSurface(c.r)
	s.setLiveState(c.r)
	prior := emptyWorkerSummary()
	prior.Prose[0] = s.text("prior")
	request := werk.CompactionSummaryRequest{
		Ticket: s.text("ticket"), Phase: s.text("phase"), Playbook: s.text("playbook"),
		Hint: s.text("hint"), PriorSummary: prior,
	}
	source := request
	source.PriorSummary = prior.Clone()
	rec := c.record()
	if _, err := c.werkCompactionSummarizer()(context.Background(), request, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(request, source) || !reflect.DeepEqual(c.record(), rec) {
		t.Error("the fold changed its request or its record")
	}
	task := []string{"ticket", "phase", "playbook", "prior"}
	s.assertRequests(t, prompts, task, append(slices.Clone(task), "state", "hint", "pooled", "pooled next"))
}

// liveFoldPrompts runs a fold and returns every prompt its pool received.
func liveFoldPrompts(t *testing.T, input summaryFoldInput, live wsredact.LiveLookup, tokens int, reply func(call int) string) []string {
	t.Helper()
	var prompts []string
	f := newFoldDriver(foldDriverRequest(BackendCodex), input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		return reply(len(prompts)), nil
	})
	f.LiveTokens = live
	if r := runSummaryFold(context.Background(), f); !r.Accepted {
		t.Fatalf("the fold ended as %s", r.Class)
	}
	return prompts
}

func liveFoldLookup(values ...string) wsredact.LiveLookup {
	live := wsredact.NewLiveTokens(values, nil, nil)
	return func() *wsredact.LiveTokens { return live }
}

// The delta, the prior cut and the summary that one window hands to the next
// are masked in every window and retry. Nothing else differs from a fold
// without a lookup, so the windows and the repair suffixes are the same.
func TestLiveTokenFoldMasksEveryWindowAndRetry(t *testing.T) {
	s := newLiveSurface(nil)
	in := wscompact.FlattenInput{AuditOK: true, PriorCut: &wsaudit.Envelope{
		ID: "cut", At: time.Unix(1, 0), Kind: wsaudit.KindCompaction, Out: s.text("prior cut"),
	}}
	for i := range 20 {
		in.Audit = append(in.Audit, wsaudit.Envelope{
			ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 2), At: time.Unix(int64(i+2), 0),
			Kind: wsaudit.KindToolResult, Subkind: "read", Out: s.text("output") + strings.Repeat(" x", 500),
		})
	}
	span := wscompact.FlattenSpan(in)
	events := span.Events()
	reply := func(call int) string {
		if call%2 == 1 {
			return `{"unknown":"key"}` // Earns the longest repair suffix.
		}
		return fmt.Sprintf(`{"current_work":%q}`, s.text(fmt.Sprintf("window %d", call/2)))
	}
	run := func(live wsredact.LiveLookup) []string {
		return liveFoldPrompts(t, externalFoldInput(externalRotationInput{span: span}), live, 25_000, reply)
	}
	plain, got := run(nil), run(liveFoldLookup(s.token))
	if len(plain) < 4 || len(got) != len(plain) {
		t.Fatalf("%d requests, and %d without a lookup; want the same, from two windows or more", len(got), len(plain))
	}
	for i := range got {
		if !strings.Contains(plain[i], s.token) {
			t.Fatalf("request %d: the fixture does not send the value", i+1)
		}
		if got[i] != strings.ReplaceAll(plain[i], s.token, wsredact.Mask) {
			t.Errorf("request %d: more or less than the live value changed", i+1)
		}
		if i%2 == 1 {
			assertFoldRepairPrompt(t, got[i-1], got[i])
		}
	}
	s.assert(t, "first window", got[0], "prior cut", "output")
	s.assert(t, "second window", got[2], "window 1", "output")
	if !slices.Equal(span.Events(), events) {
		t.Error("the fold changed its source span")
	}
}

// attempt masks the base prompt and the retry suffix as one text, with and
// without a deadline of its own, and leaves the fold's request alone.
func TestLiveTokenFoldAttemptMasksPromptAndSuffix(t *testing.T) {
	s := newLiveSurface(nil)
	for _, limit := range []time.Duration{0, time.Minute} {
		var got string
		f := newFoldDriver(foldDriverRequest(BackendCodex), summaryFoldInput{}, 128_000, func(_ context.Context, r EphemeralRequest) (string, error) {
			got = r.Prompt
			return "{}", nil
		})
		f.LiveTokens, f.AttemptTimeout = liveFoldLookup(s.token), limit
		for name, c := range map[string][3]string{
			"no suffix":         {s.text("base"), "", s.masked("base")},
			"both":              {s.text("base"), s.text(" suffix"), s.masked("base") + s.masked(" suffix")},
			"across the suffix": {"base " + s.token[:30], s.token[30:] + " " + s.digest, "base " + wsredact.Mask + " " + s.digest},
		} {
			if _, err := f.attempt(context.Background(), c[0], c[1]); err != nil {
				t.Fatal(err)
			}
			if got != c[2] {
				t.Errorf("%s, attempt limit %v: the prompt is not masked as one text", name, limit)
			}
		}
		if f.Request.Prompt != "" {
			t.Error("the fold's own request changed")
		}
	}
}

// foldPreviewOf is the only preview in prompt, as its JSON line and parsed.
func foldPreviewOf(t *testing.T, prompt string) (line, head, tail string) {
	t.Helper()
	_, stream := summaryPromptParts(t, prompt)
	for _, l := range strings.Split(stream, "\n") {
		if !strings.HasPrefix(l, `{"type":"preview"`) {
			continue
		}
		var p struct{ Head, Tail string }
		if err := json.Unmarshal([]byte(l), &p); err != nil || line != "" {
			t.Fatalf("want one preview that decodes: %v", err)
		}
		line, head, tail = l, p.Head, p.Tail
	}
	if line == "" {
		t.Fatal("the fixture record is not a preview")
	}
	return line, head, tail
}

// An oversized record reaches the model as a head and a tail. Wherever the two
// cuts split a value, no digit of it is sent, in the first request or a retry.
func TestLiveTokenFoldMasksPreviewCuts(t *testing.T) {
	s := newLiveSurface(nil)
	const tokens = 25_000
	filler := strings.Repeat("w ", 10_000)
	fold := func(body string, live wsredact.LiveLookup) (text string, prompts []string) {
		span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
			{ID: "big", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: body},
		}})
		text = span.Events()[0].Text
		prompts = liveFoldPrompts(t, externalFoldInput(externalRotationInput{span: span}), live, tokens, func(call int) string {
			if call == 1 {
				return `{"unknown":"key"}`
			}
			return `{"current_work":"done"}`
		})
		if len(prompts) != 2 || span.Events()[0].Text != text {
			t.Fatalf("%d requests, want one window with a retry and an unchanged source", len(prompts))
		}
		return text, prompts
	}
	// Every body has this size and needs no escapes, so the cuts stay here.
	text, prompts := fold(filler, nil)
	_, head, tail := foldPreviewOf(t, prompts[0])
	start := strings.Index(text, filler)
	if start < 0 || len(head)-start < 300 || len(tail) < 300 {
		t.Fatalf("the fixture keeps %d and %d bytes of a body at %d", len(head), len(tail), start)
	}
	put := func(body, value string, at int) string { return body[:at] + value + body[at+len(value):] }
	headCut, tailCut := len(head)-start, len(text)-len(tail)-start
	digests := put(put(filler, s.digest, headCut-200), s.digest, tailCut+136)

	for kept := 1; kept < len(s.token); kept++ {
		body := put(put(digests, s.token, headCut-kept), s.token, tailCut+kept-len(s.token))
		_, plain := fold(body, nil)
		_, got := fold(body, liveFoldLookup(s.token))
		line, head, tail := foldPreviewOf(t, plain[0])
		if !strings.HasSuffix(head, " "+s.token[:kept]) && !strings.HasSuffix(head, "w"+s.token[:kept]) ||
			!strings.HasPrefix(tail, s.token[len(s.token)-kept:]) || strings.Count(line, s.digest) != 2 {
			t.Fatalf("the fixture does not cut the value %d digits in", kept)
		}
		stars := strings.Repeat("*", kept)
		masked := strings.Replace(line, s.token[:kept]+`","omitted_bytes"`, stars+`","omitted_bytes"`, 1)
		masked = strings.Replace(masked, `"tail":"`+s.token[len(s.token)-kept:], `"tail":"`+stars, 1)
		for i := range got {
			if len(got[i]) != len(plain[i]) || got[i] != strings.Replace(plain[i], line, masked, 1) {
				t.Errorf("request %d with %d digits kept: not the plain prompt with those digits masked in place", i+1, kept)
			}
		}
	}
}
