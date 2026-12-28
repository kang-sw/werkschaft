package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const fixtureWorkerSummary = `{"user_preferences":"","working_practices":"","unrecorded_decisions":"","current_work":"carry forward","next_step":"","mood_rapport":"","residual_details":""}`

// These tests wait for durable writes and model callbacks on loaded runners.
const werkCompactionWait = 30 * time.Second

// installWerkFixtureSummary routes Werk compaction through a pooled fixture
// that answers fixtureWorkerSummary; Werk never summarizes with its own model.
func installWerkFixtureSummary(t *testing.T, r *Runner) {
	t.Helper()
	installWerkSummary(t, r, werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) {
		return fixtureWorkerSummary, nil
	}})
}

type unavailableCutSink struct{ *storeSink }

func (s unavailableCutSink) AppendCheckpoint(context.Context, wsaudit.SourceID, wsaudit.Envelope) error {
	return errors.New("injected checkpoint audit failure")
}

func TestWerkCompactionCommitsAtBoundaryAndRestoresAuditCut(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"committed", "failed summary", "missing audit cut"} {
		t.Run(mode, func(t *testing.T) {
			started, allow := make(chan struct{}), make(chan struct{})
			// Every ladder attempt lands here; a failed summary walks all passes.
			requests := make(chan EphemeralRequest, 16)
			pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
				requests <- req
				if mode == "failed summary" {
					return "", errors.New("fixture failed summary")
				}
				return fixtureWorkerSummary, nil
			}}
			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
				func(ctx context.Context, req werk.Request) (*werk.Response, error) {
					close(started)
					select {
					case <-allow:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return werkMessage("original answer")(ctx, req)
				},
				werkMessage("after replacement"),
			}}
			h, fleet, reports := werkHarness(t, model)
			h.runner.Close()
			sink := openStoreSink(t, t.TempDir())
			h.opts.AuditSink = sink
			if mode == "missing audit cut" {
				h.opts.AuditSink = unavailableCutSink{sink}
			}
			fleet.start(h, func(r *Runner) { installWerkSummary(t, r, pool) })
			id := spawnWerk(t, h, "read-only")
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("the first turn never reached the model")
			}
			key := werkRecord(t, h, id).WSKey
			resume := false
			if got := h.runner.Compact(key, "", &resume); got.Status != "queued" {
				t.Fatalf("compact = %+v", got)
			}
			select {
			case <-requests:
				t.Fatal("compaction ran inside the first turn")
			default:
			}
			close(allow)
			select {
			case req := <-requests:
				if !strings.Contains(req.Prompt, "original answer") {
					t.Fatalf("summary request did not use the settled dialog:\n%s", req.Prompt)
				}
			case <-time.After(werkCompactionWait):
				t.Fatal("the summary never reached the pool")
			}
			eventually(t, "the original report and compaction settlement", func() bool {
				st := h.state(id)
				if len(reports.list()) != 1 || st.Compacting {
					return false
				}
				// A failed summary lands on the deterministic fallback and
				// still commits a checkpoint.
				if mode == "missing audit cut" {
					return !st.Process
				}
				return st.Compactions == 1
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
			before := wsaudit.FindModelSeenCut(events)
			if before.HasCompaction != (mode != "missing audit cut") {
				t.Fatalf("unexpected pre-replacement audit cut: %+v", before)
			}
			h.opts.AuditSink = sink
			fleet.start(h)
			if _, err := h.runner.Send(id, "follow-up"); err != nil {
				t.Fatal(err)
			}
			result, err := h.runner.Wait(ctx, id, werkCompactionWait)
			if err != nil || result.Status != TurnDone {
				t.Fatalf("waiting for the follow-up turn: %+v, %v", result, err)
			}
			// The turn's settlement wakes Wait before the report callback.
			h.runner.Close()
			if got := len(reports.list()); got != 2 {
				t.Fatalf("got %d reports after the follow-up, want 2", got)
			}
			model.mu.Lock()
			last := model.reqs[len(model.reqs)-1]
			model.mu.Unlock()
			if len(last.Input) != 2 || !strings.Contains(string(last.Input[0]), "Compacted worker conversation") {
				t.Fatal("the successor did not first send the committed summary")
			}
			if err := sink.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			events, err = sink.Events(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			seen, after := wsaudit.ApplyModelSeenCut(events)
			var cuts int
			for _, ev := range seen {
				if ev.Kind == wsaudit.KindCompaction {
					cuts++
				}
			}
			if cuts != 1 || !after.HasCompaction || strings.Contains(seen[after.Index].Out, "carry forward") != (mode != "failed summary") {
				t.Fatalf("audit restored %d cuts: %+v", cuts, after)
			}
			if before.HasCompaction && before.EventID != after.EventID {
				t.Fatalf("replacement changed audit cut identity: %+v to %+v", before, after)
			}
			if !slices.ContainsFunc(seen[:after.Index], func(e wsaudit.Envelope) bool {
				return e.Kind == wsaudit.KindSystem && e.Subkind == werk.LineUsage && !e.ModelSeen
			}) {
				t.Fatal("the original model response usage did not precede the cutoff")
			}
			if !slices.ContainsFunc(seen[after.Index+1:], func(e wsaudit.Envelope) bool {
				return e.Kind == wsaudit.KindSystem && e.Subkind == werk.LineUsage && e.ModelSeen
			}) {
				t.Fatal("the replacement model response usage did not follow the cutoff")
			}
		})
	}
}

func TestWerkCompactionUsesCachedModelWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		window int
	}{
		// 200 tokens must cross soft (196) while staying below hard (224).
		{name: "advisory", window: 280},
		{name: "hard", window: 240},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups atomic.Int32
			picker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				lookups.Add(1)
				fmt.Fprintf(w, `{"data":[{"id":"vendor/some-model","context_length":%d}]}`, tc.window)
			}))
			t.Cleanup(picker.Close)
			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
				werkMessage("first reply"), werkMessage("second reply"),
			}}
			hard := tc.name == "hard"
			h, fleet, reports := werkHarness(t, model)
			h.runner.Close()
			reg := h.opts.Backends[BackendWerk]
			backend := reg.Backend.(werkFixtureBackend)
			backend.modelsURL = picker.URL
			if _, _, err := backend.Choices(context.Background()); err != nil {
				t.Fatal(err)
			}
			reg.Backend = backend
			h.opts.Backends[BackendWerk] = reg
			var summaries atomic.Int32
			pool := werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) {
				summaries.Add(1)
				return fixtureWorkerSummary, nil
			}}
			fleet.start(h, func(r *Runner) { installWerkSummary(t, r, pool) })
			id := spawnWerk(t, h, "read-only")
			eventually(t, "first report", func() bool { return len(reports.list()) == 1 })
			if hard {
				eventually(t, "automatic compaction", func() bool { return h.state(id).Compactions == 1 })
				if got := model.requestCount(); got != 1 || summaries.Load() != 1 {
					t.Fatalf("hard threshold made %d model and %d summary requests before new input, want one each", got, summaries.Load())
				}
			} else if got := model.requestCount(); got != 1 {
				t.Fatalf("advisory made %d requests before new input, want one turn", got)
			}
			h.send(id, "second question")
			eventually(t, "second report", func() bool { return len(reports.list()) == 2 })
			model.mu.Lock()
			followUp := model.reqs[1]
			model.mu.Unlock()
			if !strings.Contains(string(followUp.Input[len(followUp.Input)-1]), "second question") {
				t.Fatal("compaction discarded the next input")
			}
			if hard {
				if !strings.Contains(string(followUp.Input[0]), "Compacted worker conversation") {
					t.Fatal("hard-threshold checkpoint did not replace input")
				}
			} else if !strings.Contains(string(followUp.Input[len(followUp.Input)-1]), "advisory point") {
				t.Fatal("advisory was not included with the next real input")
			}
			if n := lookups.Load(); n != 1 {
				t.Fatalf("made %d model list requests, want one picker request", n)
			}
		})
	}
}

func TestWerkCompactionResumeUsesSeparateDurableTurn(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	continuation := make(chan werk.Request, 1)
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			close(started)
			select {
			case <-release:
				return werkMessage("first reply")(ctx, req)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			continuation <- req
			<-ctx.Done()
			return nil, ctx.Err()
		},
		werkMessage("resumed continuation"),
		werkMessage("answer to real input"),
	}}
	h, fleet, reports := werkHarness(t, model, func(r *Runner) { installWerkFixtureSummary(t, r) })
	id := spawnWerk(t, h, "read-only")
	wstestutil.WaitSignal(t, "first turn did not start", started)
	first := werkRecord(t, h, id)
	if first.DurableTurn == nil {
		t.Fatal("first turn has no durable identity")
	}
	resume := true
	if got := h.runner.Compact(first.WSKey, "", &resume); got.Status != "queued" {
		t.Fatalf("compact = %+v", got)
	}
	close(release)
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case req := <-continuation:
		if len(req.Input) != 2 || !strings.Contains(string(req.Input[0]), "carry forward") ||
			!strings.Contains(string(req.Input[1]), "Continue the work that was pending") {
			t.Fatal("the continuation did not use the summary and its own prompt")
		}
	case <-timer.C:
		t.Fatalf("compaction never opened its continuation (%d model requests)", model.requestCount())
	}
	second := werkRecord(t, h, id)
	if second.DurableTurn == nil || second.DurableTurn.ID == first.DurableTurn.ID {
		t.Fatalf("continuation did not journal a distinct durable turn: first=%+v second=%+v", first.DurableTurn, second.DurableTurn)
	}
	if mails := reports.list(); len(mails) != 0 {
		t.Fatalf("interim held turn during resume unexpectedly emitted mail: %+v", mails)
	}
	h.runner.Close()
	fleet.start(h)
	wstestutil.Wait(t, "the resumed continuation mail", func() (bool, string) {
		mails := reports.list()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if mails := reports.list(); len(mails) != 1 || mails[0].recipient != leadParent.ReplyID ||
		mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id ||
		mails[0].env.Content != "resumed continuation" || mails[0].hold != nil {
		t.Fatalf("unexpected resumed continuation mail: %+v", mails)
	}
	h.send(id, "a new input")
	wstestutil.Wait(t, "the later mail", func() (bool, string) {
		mails := reports.list()
		return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
	})
	if mails := reports.list(); len(mails) != 2 || mails[1].recipient != leadParent.ReplyID ||
		mails[1].env.From != "" || mails[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+id ||
		mails[1].env.Content != "answer to real input" || mails[1].hold != nil {
		t.Fatalf("unexpected later mail: %+v", mails)
	}
	if final := werkRecord(t, h, id); final.TurnOpen || final.DurableTurn != nil || final.LastTurn == nil || final.LastTurn.Result.Status != TurnDone {
		t.Fatalf("unexpected final record after completion: %+v", final)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.reqs) != 4 || !slices.EqualFunc(model.reqs[1].Input, model.reqs[2].Input, func(a, b json.RawMessage) bool {
		return bytes.Equal(a, b)
	}) || !strings.Contains(string(model.reqs[3].Input[len(model.reqs[3].Input)-1]), "a new input") {
		t.Fatal("replacement changed the continuation or took the later ordinary input")
	}
}
