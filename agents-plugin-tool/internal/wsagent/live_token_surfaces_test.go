package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// liveSurface is a value that is live in a runner, an unrelated digest, and
// texts that hold both.
type liveSurface struct{ token, digest string }

func newLiveSurface(r *Runner) liveSurface {
	s := liveSurface{syntheticBearer(9001), syntheticBearer(9002)}
	if r != nil {
		r.registerPendingMCPRecovery("another-worker", s.token)
	}
	return s
}

func (s liveSurface) text(name string) string {
	return name + " sum " + s.digest + " value " + s.token + " end"
}

func (s liveSurface) masked(name string) string {
	return strings.ReplaceAll(s.text(name), s.token, wsredact.Mask)
}

// leaks reports whether text holds the value or any 12 digits of it, which is
// what a cut through an unmasked value would leave.
func (s liveSurface) leaks(text string) bool {
	for from := 0; from+12 <= len(s.token); from++ {
		if strings.Contains(text, s.token[from:from+12]) {
			return true
		}
	}
	return false
}

// assert checks that got holds each named text with only the live value masked.
func (s liveSurface) assert(t *testing.T, surface, got string, names ...string) {
	t.Helper()
	if s.leaks(got) {
		t.Errorf("%s: the live value is readable", surface)
	}
	for _, name := range names {
		if !strings.Contains(got, s.masked(name)) {
			t.Errorf("%s: the masked %s text with its digest is missing", surface, name)
		}
	}
}

// evidence appends a failed tool call to a store that masks nothing, like one
// written before the value was live.
func (s liveSurface) evidence(t *testing.T, store *wsauditstore.Store, id, backend string) {
	t.Helper()
	for _, kind := range []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult} {
		ev, err := wsaudit.NewEnvelope(id, backend, time.Now(), kind)
		if err != nil {
			t.Fatal(err)
		}
		ev.ID, ev.CallID, ev.Subkind = "live-"+string(kind), "live-call", "Bash"
		if kind == wsaudit.KindToolCall {
			ev.In = s.text("command")
		} else {
			ev.Out, ev.Meta = s.text("tool output"), map[string]any{"is_error": true}
		}
		appendEvidence(t, store, ev)
	}
}

// summaryReply is a summary model's reply that repeats the live value.
func (s liveSurface) summaryReply() string {
	raw, _ := json.Marshal(map[string]string{"current_work": s.text("pooled"), "next_step": s.text("pooled next")})
	return string(raw)
}

func (s liveSurface) draft() *wscompact.LeadDraft {
	draft := wscompact.NewLeadDraft()
	draft.Prose[3], draft.Has[3] = s.text("draft"), true
	return draft
}

// cut is the compaction record of session id, as JSON with its summary.
func (s liveSurface) cut(t *testing.T, store *wsauditstore.Store, id string) string {
	t.Helper()
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, ok, err := store.LatestCompaction(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("read the compaction record: found %v, %v", ok, err)
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func receiveLiveSurface[T any](t *testing.T, what string, from <-chan T) T {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-from:
		return got
	case <-ctx.Done():
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

// The call log masks an open call and a finished one, in all four bodies,
// before its body cap.
func TestLiveTokenEphemeralCallLog(t *testing.T) {
	s := newLiveSurface(nil)
	live := wsredact.NewLiveTokens([]string{s.token}, nil, nil)
	for _, fails := range []bool{false, true} {
		sent, answer := make(chan struct{}), make(chan struct{})
		backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onSend = func(fp *fakeEphemeralProcess, _ string) {
				close(sent)
				<-answer
				if fails {
					fp.events <- Event{TurnEnd: true, TurnError: s.text("failure")}
					return
				}
				fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: s.text("output"), Final: true}}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		}}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends: map[string]Backend{"claude": backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
			LiveTokens: func() *wsredact.LiveTokens { return live },
		})
		t.Cleanup(func() { pool.Close() })
		calls := newTransitionRecorder(pool.CallLog())
		done := make(chan error, 1)
		long := s.text("prompt") + strings.Repeat(" "+s.token, 4<<10)
		go func() {
			_, err := pool.Execute(context.Background(), EphemeralRequest{
				Acquire: AcquireSpec{Harness: "claude", Model: "haiku", Effort: "low", Mode: PureOneShot, SystemPrompt: s.text("system")},
				Prompt:  long,
			})
			done <- err
		}()
		body := func(b *EphemeralCallBody) string {
			if b == nil {
				return ""
			}
			return b.Text
		}
		check := func(when string) EphemeralCallDetail {
			t.Helper()
			detail, ok := pool.CallLog().Get(calls.latestID())
			if !ok {
				t.Fatalf("%s: the call is not in the log", when)
			}
			s.assert(t, when+" system prompt", body(detail.SystemPrompt), "system")
			s.assert(t, when+" prompt", body(detail.Prompt), "prompt")
			if detail.SystemPrompt.Redactions != 1 {
				t.Errorf("%s: %d system prompt redactions, want 1", when, detail.SystemPrompt.Redactions)
			}
			return detail
		}
		wstestutil.WaitSignal(t, "prompt sent", sent)
		check("open")
		close(answer)
		if err := receiveLiveSurface(t, "ephemeral call", done); (err != nil) != fails {
			t.Fatalf("the call failed = %v, want %v", err != nil, fails)
		}
		detail := check("finished")
		if fails {
			s.assert(t, "error", body(detail.Error), "failure")
		} else {
			s.assert(t, "output", body(detail.Output), "output")
		}
		list, err := json.Marshal(pool.CallLog().List(""))
		if err != nil || s.leaks(string(list)) {
			t.Errorf("the call list holds the live value, or fails to encode: %v", err)
		}
	}
}

// An external rotation masks the ring, older audit rows, the model's reply and
// a caller's draft, in the replacement's first input and the stored record.
func TestLiveTokenExternalRotationCheckpoint(t *testing.T) {
	for _, mode := range []string{"mechanical", "pooled", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			h, store := newCarryoverWSFixture(t, "")
			s := newLiveSurface(h.runner)
			pool := newControlledSummaryPool()
			pool.raw = s.summaryReply()
			close(pool.release)
			if mode == "pooled" {
				installPooledSummary(t, h.runner, pool)
			}
			id, first := h.runLead(s.text("task"))
			h.holders.out(first, stateLine(HarnessRunning), initLine("sid-1", "auto"),
				replyLine("u1", s.text("answer")), resultLine(), stateLine(HarnessIdle))
			h.idle(id)
			s.evidence(t, store, id, BackendClaude)
			var draft *wscompact.LeadDraft
			if mode == "explicit" {
				draft = s.draft()
			}
			resume := true
			if out := h.runner.compactSession(h.record(id).WSKey, "", &resume, draft, true, s.text("hint")); out.Status != "queued" {
				t.Fatalf("compaction status %q", out.Status)
			}
			want := map[string][]string{
				"mechanical": {"task", "answer", "hint"}, "pooled": {"pooled", "pooled next", "hint"}, "explicit": {"draft", "hint"},
			}[mode]
			got := waitFirstInput(t, h, waitHolderSwap(t, h, id, first))
			s.assert(t, "restored prompt", got, want...)
			s.assert(t, "compaction record", s.cut(t, store, id), want...)
			if mode == "pooled" {
				s.assert(t, "summary request", awaitSummaryRequest(t, pool).Prompt, "task", "answer", "tool output", "hint")
			}
		})
	}
}

// A session migration folds a frozen snapshot, which keeps source text as it was.
func TestLiveTokenMigrationFoldCheckpoint(t *testing.T) {
	for _, mechanical := range []bool{true, false} {
		h, pool, id, holder := startSnapshotFoldFixture(t)
		s := newLiveSurface(h.runner)
		pool.raw = s.summaryReply()
		close(pool.release)
		h.holders.out(holder, stateLine(HarnessRunning), replyLine("u2", s.text("answer")), resultLine(), stateLine(HarnessIdle))
		c := h.runner.resident(id)
		eventually(t, "the reply in the ring", func() bool {
			found := false
			c.do(func() {
				for _, rec := range c.readRingRecords() {
					found = found || strings.Contains(rec.Text, s.token)
				}
			})
			return found
		})
		// The reply arrives before the result and idle events. Wait after
		// observing it so the previous turn's idle cannot satisfy this wait.
		h.idle(id)
		frozen, _, err := c.freezeMigration(context.Background(), nil)
		if err != nil {
			t.Fatalf("freeze: %v", err)
		}
		frozen.State.ExecJobs = append(frozen.State.ExecJobs, s.text("job"))
		got, fallback, err := h.runner.foldMigration(context.Background(), frozen, mechanical)
		if err != nil || fallback != mechanical {
			t.Fatalf("fold: fallback %v, want %v, %v", fallback, mechanical, err)
		}
		if mechanical {
			s.assert(t, "mechanical fold", got, "answer")
		} else {
			s.assert(t, "pooled fold", got, "pooled", "pooled next")
			s.assert(t, "pooled fold request", awaitSummaryRequest(t, pool).Prompt, "answer")
		}

		prior := emptyWorkerSummary()
		prior.Prose[0] = s.text("prior")
		got, _, err = h.runner.foldMigration(context.Background(), &migrationSnapshot{
			Version: migrationSnapshotVersion, Source: Record{ReplyID: id, Lead: true}, PriorSummary: prior,
			Audit: migrationAuditSnapshot{Available: true, OK: true},
		}, mechanical)
		if err != nil {
			t.Fatalf("fold without new turns: %v", err)
		}
		s.assert(t, "fold without new turns", got, "prior")
	}
}

// Recovery from a lost native session rebuilds the context from the ring and
// the audit store.
func TestLiveTokenNativeRecoveryCheckpoint(t *testing.T) {
	r, _, id := newWSCompactTestRunner(t, t.TempDir(), BackendCodex, wsconfig.CompactionModeWS, nil)
	s := newLiveSurface(r)
	sink := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	r.mu.Lock()
	r.opts.AuditWindow = sink
	r.mu.Unlock()
	s.evidence(t, sink.Store, id, BackendCodex)
	c := r.conv(id)
	var note string
	var err error
	c.do(func() {
		if err = wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{
			{Kind: wslive.RingUser, Text: s.text("task")}, {Kind: wslive.RingReply, Text: s.text("answer")},
		}); err != nil {
			return
		}
		c.queueNativeRecoveryRestore()
		note, c.compactNote = c.compactNote, ""
	})
	if err != nil {
		t.Fatal(err)
	}
	s.assert(t, "recovery note", note, "task", "answer", "tool output")
}

func TestLiveTokenCompanionHandoffCheckpoint(t *testing.T) {
	r := carryRunner(t, "a")
	s := newLiveSurface(r)
	if err := wslive.AppendRing(carryRing(r, "a"), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: s.text("question")}, {Kind: wslive.RingReply, Text: s.text("answer")},
	}); err != nil {
		t.Fatal(err)
	}
	got, _, err := r.CompanionHandoffCarry("a", s.text("digest"))
	if err != nil {
		t.Fatal(err)
	}
	s.assert(t, "handoff checkpoint", got, "question", "answer", "digest")
}

// Werk's summary model reads the audit window and the ring, not Werk's journal.
func TestLiveTokenWerkSummarySpan(t *testing.T) {
	at := time.Now()
	window := &slowAuditWindow{}
	r := NewRunner(Options{AuditWindow: window})
	s := newLiveSurface(r)
	window.window = wsauditstore.CompactionWindow{Available: true, Events: []wsaudit.Envelope{
		{ID: "e1", Seq: 1, Kind: wsaudit.KindToolCall, CallID: "c1", Subkind: "exec", At: at, In: s.text("command")},
		{ID: "e2", Seq: 2, Kind: wsaudit.KindToolResult, CallID: "c1", At: at.Add(time.Second), Out: s.text("tool output")},
		{ID: "e3", Seq: 3, Kind: wsaudit.KindAssistantText, At: at.Add(2 * time.Second), Out: s.text("answer")},
	}}
	dir := t.TempDir()
	if err := wslive.AppendRing(filepath.Join(dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: s.text("task")}}); err != nil {
		t.Fatal(err)
	}
	stream, _ := r.werkSummarySpan(context.Background(), Record{ReplyID: "werk", WSKey: "secret"}, dir, nil).Render(1)
	s.assert(t, "summary span", stream, "command", "tool output", "answer")
	window.window = wsauditstore.CompactionWindow{}
	stream, _ = r.werkSummarySpan(context.Background(), Record{ReplyID: "werk", WSKey: "secret"}, dir, nil).Render(1)
	s.assert(t, "summary span from the ring", stream, "task")
}

// A Werk worker started by a runner gets that runner's lookup.
func TestLiveTokenWerkWorkerCheckpoint(t *testing.T) {
	for _, fails := range []bool{false, true} {
		var s liveSurface
		h, fleet, reports := werkHarness(t, &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
			func(ctx context.Context, req werk.Request) (*werk.Response, error) {
				return werkMessage(s.text("answer"))(ctx, req)
			},
		}})
		h.runner.Close()
		sink := openStoreSink(t, t.TempDir())
		h.opts.AuditSink = sink
		prompts := make(chan string, 32)
		pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
			prompts <- req.Prompt
			if fails {
				return "", errors.New("no summary model")
			}
			return s.summaryReply(), nil
		}}
		fleet.start(h, func(r *Runner) {
			s = newLiveSurface(r)
			installWerkSummary(t, r, pool)
		})
		id := spawnWerk(t, h, "read-only")
		eventually(t, "the worker's report", func() bool { return len(reports.list()) == 1 })
		resume := false
		if got := h.runner.Compact(werkRecord(t, h, id).WSKey, "", &resume); got.Status != "queued" {
			t.Fatalf("compaction status %q", got.Status)
		}
		s.assert(t, "summary request", receiveLiveSurface(t, "summary request", prompts), "answer")
		eventually(t, "the compaction", func() bool { st := h.state(id); return !st.Compacting && st.Compactions == 1 })
		want := []string{"pooled", "pooled next"}
		if fails {
			want = []string{"answer"}
		}
		s.assert(t, "compaction record", s.cut(t, sink.Store, id), want...)
	}
}
