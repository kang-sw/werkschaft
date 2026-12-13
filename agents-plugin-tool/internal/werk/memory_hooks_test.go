package werk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func memoryHookAgent(t *testing.T, cfg Config) *Agent {
	t.Helper()
	if cfg.Authority == "" {
		cfg.Authority = AuthorityReadOnly
	}
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	if cfg.Endpoint == nil {
		cfg.Endpoint = &scripted{}
	}
	a, err := New(cfg)
	must(t, err)
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func TestSummarizeCompactionHook(t *testing.T) {
	for _, lead := range []bool{false, true} {
		t.Run(map[bool]string{false: "worker", true: "lead"}[lead], func(t *testing.T) {
			model := &scripted{}
			var requests []CompactionSummaryRequest
			secret := "fixture-private-key"
			a := memoryHookAgent(t, Config{Lead: lead, Endpoint: model, SummarySecrets: []string{secret},
				SummarizeCompaction: func(_ context.Context, req CompactionSummaryRequest) ([]string, bool, error) {
					requests = append(requests, req)
					prose := make([]string, len(wscompact.ProseFields()))
					// Above the former 2 KiB field, 16 KiB prior-summary and 32 KiB reply cuts.
					prose[0] = secret + strings.Repeat("x", 40<<10)
					prose[1] = "Pooled summary"
					return prose, true, nil
				},
			})
			a.append(userItem("Keep " + secret + " private"))
			a.append(json.RawMessage(callOf("ticket", "playbook_read", `{"name":"implement","ticket_stem":"261204-feat-example","phase":1}`)))
			a.append(functionOutputItem("ticket", "ok"))
			commands := make(chan Command, 1)
			commands <- Command{Type: CmdCompact}
			a.out.emit = func(l Line) {
				if l.T == LineCheckpoint || l.T == LineCompactFailed {
					close(commands)
				}
			}
			must(t, a.ServeCommands(context.Background(), commands))
			a.out.emit = func(Line) {}
			if len(requests) != 1 || len(model.requests()) != 0 {
				t.Fatal("hook did not bypass primary model")
			}
			req := requests[0]
			if req.Lead != lead || req.Dialog == "" || req.Evidence != req.Dialog || req.PreviousSummary != "" ||
				req.Ticket != "261204-feat-example" || req.Phase != "1" || req.Playbook != "implement" ||
				strings.Contains(req.Evidence, secret) {
				t.Fatalf("request=%+v", req)
			}
			cp := a.store.checkpointLine()
			if cp == nil || !strings.Contains(cp.Summary, "Pooled summary") || strings.Contains(cp.Summary, secret) ||
				!strings.Contains(cp.Summary, strings.Repeat("x", 40<<10)) {
				t.Fatal("invalid/sensitive/truncated checkpoint")
			}
			// Zero-delta repeat compact skips the hook and reuses prior summary.
			must(t, a.compact(context.Background()))
			if len(requests) != 1 || len(model.requests()) != 0 {
				t.Fatalf("zero-delta compact invoked summarizer: hooks=%d model=%d", len(requests), len(model.requests()))
			}
			// A new post-cut turn triggers the hook with structured prior summary and strictly post-cut dialog.
			a.append(userItem("Follow up turn after first cut"))
			must(t, a.compact(context.Background()))
			if len(requests) != 2 || requests[1].PreviousSummary == "" || requests[1].PriorSummary == nil ||
				!strings.Contains(requests[1].Dialog, "Follow up turn") || strings.Contains(requests[1].Dialog, "private") {
				t.Fatalf("prior structured summary or post-cut delta missing on second hook call: %+v", requests[1])
			}
			// Prior-summary carryover (formatPriorProseJSON) keeps authored prose whole.
			if !strings.Contains(requests[1].PreviousSummary, strings.Repeat("x", 40<<10)) || strings.Contains(requests[1].PreviousSummary, secret) {
				t.Fatalf("prior summary carryover cut or leaked: %d bytes", len(requests[1].PreviousSummary))
			}
			a.cfg.SummarizeCompaction = func(context.Context, CompactionSummaryRequest) ([]string, bool, error) {
				t.Error("explicit summary entered hook")
				return nil, false, nil
			}
			must(t, a.compactWithSummary(context.Background(), wscompact.DraftFromSummary(&wscompact.LeadSummary{Prose: []string{strings.Repeat("verbatim", 500)}})))
			if !strings.Contains(a.store.checkpointLine().Summary, strings.Repeat("verbatim", 500)) {
				t.Fatal("explicit summary was bounded")
			}
			must(t, a.compactWithSummary(context.Background(), wscompact.NewLeadDraft()))
			if len(model.requests()) != 0 {
				t.Fatal("mechanical explicit checkpoint invoked model")
			}
			must(t, a.Close())
			store, items, err := OpenStore(a.cfg.Dir, a.session, nil)
			must(t, err)
			defer store.Close()
			if store.checkpointLine() == nil || len(items) != 1 {
				t.Fatal("checkpoint failed replay")
			}
		})
	}
}

func TestSummarizeCompactionFallbacks(t *testing.T) {
	for _, mode := range []string{"nil", "unhandled", "error", "malformed", "empty", "cancel", "double-failure"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){reply(compactProseReply("self summary"))}}
			if mode == "double-failure" {
				model.steps[0] = failWith(errors.New("primary failed"))
			}
			var lines []Line
			a := memoryHookAgent(t, Config{Endpoint: model, Emit: func(l Line) { lines = append(lines, l) }})
			if mode != "nil" {
				a.cfg.SummarizeCompaction = func(context.Context, CompactionSummaryRequest) ([]string, bool, error) {
					switch mode {
					case "unhandled":
						return []string{"ignored"}, false, nil
					case "error", "double-failure":
						return nil, true, errors.New("pool failed")
					case "malformed":
						return []string{"wrong shape"}, true, nil
					case "cancel":
						cancel()
						return nil, true, ctx.Err()
					default:
						return make([]string, len(wscompact.ProseFields())), true, nil
					}
				}
			}
			original := userItem("original")
			a.append(original)
			must(t, a.log.Flush())
			rawBefore, err := os.ReadFile(segmentPath(a.cfg.Dir, a.session))
			must(t, err)
			a.reportCompaction(ctx, nil)
			if mode == "cancel" || mode == "double-failure" {
				if len(lines) == 0 || lines[len(lines)-1].T != LineCompactFailed {
					t.Fatal("missing failure event")
				}
				if !reflect.DeepEqual(a.Transcript(), []json.RawMessage{original}) {
					t.Fatal("failed summary replaced transcript")
				}
				must(t, a.Close())
				rawAfter, err := os.ReadFile(segmentPath(a.cfg.Dir, a.session))
				must(t, err)
				if !bytes.Equal(rawBefore, rawAfter) {
					t.Fatal("failed summary changed store")
				}
				if mode == "cancel" && len(model.requests()) != 0 {
					t.Fatal("cancellation invoked fallback")
				}
			} else if mode == "empty" {
				if cp := a.store.checkpointLine(); cp == nil || len(model.requests()) != 0 {
					t.Fatalf("all-empty handled summary should succeed without primary-model fallback: cp=%+v reqs=%d", cp, len(model.requests()))
				}
			} else if cp := a.store.checkpointLine(); cp == nil || !strings.Contains(cp.Summary, "self summary") || len(model.requests()) != 1 {
				t.Fatal("did not fall back to primary model")
			}
		})
	}
}

func TestTransformInputRequestOnlyAndRetry(t *testing.T) {
	for _, mode := range []string{"project", "nil", "error", "empty", "retry", "effort retry", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){reply(msgItem("ok"))}}
			if mode == "retry" || mode == "effort retry" {
				refusal := error(&HTTPError{Status: 503})
				if mode == "effort retry" {
					refusal = effortRefusal("low", "high")
				}
				model.steps = []func(context.Context, Request, StreamHandler) (*Response, error){
					failWith(refusal), reply(msgItem("ok")),
				}
			}
			var notices []Line
			a := memoryHookAgent(t, Config{Endpoint: model, SummarySecrets: []string{"secret-hook"}, Model: "fixture", Effort: "medium", Instructions: "instructions",
				Emit: func(l Line) {
					if l.T == LineNotice {
						notices = append(notices, l)
					}
				}, Sleep: func(context.Context, time.Duration) error { return nil },
			})
			a.append(userItem("canonical"))
			a.append(json.RawMessage(callOf("pending", "fs_read", `{"path":"a"}`)))
			must(t, a.log.Flush())
			original := a.Transcript()
			pending := pendingCalls(original)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			if mode != "nil" {
				a.cfg.TransformInput = func(_ context.Context, in RequestProjection) ([]json.RawMessage, error) {
					calls++
					// Transcript locks here prove the callback is outside a.mu.
					if !reflect.DeepEqual(a.Transcript(), original) || in.Turn != 7 || in.Model != "fixture" || !strings.Contains(in.Instructions, "instructions") {
						t.Error("projection snapshot/lock contract")
					}
					switch mode {
					case "error":
						return nil, errors.New("secret-hook")
					case "empty":
						return nil, nil
					case "cancel":
						cancel()
						return nil, ctx.Err()
					default:
						return []json.RawMessage{userItem("projected")}, nil
					}
				}
			}
			budget := &turnSearchBudget{enabled: true, remaining: 2}
			_, err := a.request(ctx, 7, budget)
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) || len(model.requests()) != 0 || budget.remaining != 2 {
					t.Fatal("canceled projection consumed search budget or invoked model")
				}
			} else {
				must(t, err)
				reqs := model.requests()
				want := original
				if mode == "project" || mode == "retry" || mode == "effort retry" {
					want = []json.RawMessage{userItem("projected")}
				}
				for _, r := range reqs {
					if !reflect.DeepEqual(r.Input, want) {
						t.Fatal("wrong outgoing projection")
					}
				}
				if (mode == "retry" || mode == "effort retry") && (calls != 2 || len(reqs) != 2) {
					t.Fatal("projection did not run per retry")
				}
				if mode == "effort retry" && (reqs[0].Effort != "medium" || reqs[1].Effort != "low") {
					t.Fatal("effort fallback and per-attempt projection did not compose")
				}
				if (mode == "error" || mode == "empty") && (len(notices) != 1 || strings.Contains(notices[0].Text, "secret-hook")) {
					t.Fatal("missing/sensitive fallback notice")
				}
			}
			if !reflect.DeepEqual(a.Transcript(), original) || !reflect.DeepEqual(pendingCalls(a.Transcript()), pending) {
				t.Fatal("projection changed canonical recovery input")
			}
			must(t, a.Close())
			store, items, err := OpenStore(a.cfg.Dir, a.session, nil)
			must(t, err)
			if !reflect.DeepEqual(items, original) {
				t.Fatal("projection changed store replay")
			}
			must(t, store.Close())
			// Startup repairs the canonical pending call, even though projection hid it.
			b, err := New(Config{Dir: a.cfg.Dir, Session: a.session, Authority: AuthorityReadOnly, Endpoint: &scripted{}})
			must(t, err)
			defer b.Close()
			if b.repaired != 1 || len(pendingCalls(b.Transcript())) != 0 {
				t.Fatal("projection changed pending-call repair")
			}
		})
	}
}

func TestTransformInputKeepsDurableToolRecovery(t *testing.T) {
	dir, session := t.TempDir(), NewSessionID()
	cmd := Command{Type: CmdUser, TurnID: "recover", Text: "original"}
	store, _, err := OpenStore(dir, session, nil)
	must(t, err)
	must(t, store.appendBarrier(turnStartRecord{K: "turn_start", TurnID: cmd.TurnID, User: userItem(cmd.Text)}))
	must(t, store.AppendResponse(&Response{ID: "committed", Output: []json.RawMessage{json.RawMessage(callOf("read", "fs_read", `{"path":"a"}`))}}))
	must(t, store.Close())
	ws := &fakeWS{tools: []MCPTool{{Name: "fs_read"}}}
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){reply(msgItem("done"))}}
	a := memoryHookAgent(t, Config{Dir: dir, Session: session, Endpoint: model, WS: ws, Authority: AuthorityWorkdirWrite,
		TransformInput: func(context.Context, RequestProjection) ([]json.RawMessage, error) {
			return []json.RawMessage{userItem("projection")}, nil
		},
	})
	must(t, a.runDurableTurn(context.Background(), context.Background(), cmd))
	if !reflect.DeepEqual(ws.callNames(), []string{"fs_read"}) || !reflect.DeepEqual(model.requests()[0].Input, []json.RawMessage{userItem("projection")}) {
		t.Fatal("durable read recovery or projection missing")
	}
	original := a.Transcript()
	if len(original) != 4 || len(pendingCalls(original)) != 0 || !bytes.Contains(original[2], []byte("ran fs_read")) {
		t.Fatal("durable canonical tool result lost")
	}
	must(t, a.Close())
	store, items, err := OpenStore(dir, session, nil)
	must(t, err)
	defer store.Close()
	if !reflect.DeepEqual(items, original) {
		t.Fatal("durable replay changed")
	}
}

func TestAfterTurnPostFlushAndReplay(t *testing.T) {
	for _, durable := range []bool{false, true} {
		for _, mode := range []string{"done", "aborted", "failed-flush", "panic"} {
			t.Run(map[bool]string{false: "ordinary", true: "durable"}[durable]+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				turnCtx, abort := context.WithCancel(ctx)
				defer abort()
				step := reply(msgItem("answer"))
				if mode == "aborted" {
					step = func(context.Context, Request, StreamHandler) (*Response, error) { abort(); return nil, turnCtx.Err() }
				}
				model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){step}}
				var a *Agent
				var lines []Line
				var results []TurnResult
				var hookContexts []context.Context
				a = memoryHookAgent(t, Config{Endpoint: model, Emit: func(l Line) { lines = append(lines, l) },
					BeforeAppend: func(raw json.RawMessage) error {
						if mode == "failed-flush" && (!durable || bytes.Contains(raw, []byte(`"k":"turn_end"`))) {
							return errors.New("append failed")
						}
						return nil
					},
					AfterTurn: func(host context.Context, res TurnResult) {
						results = append(results, res)
						hookContexts = append(hookContexts, host)
						if len(lines) == 0 || lines[len(lines)-1].T != LineTurnEnd || res.TranscriptLen != len(a.Transcript()) {
							t.Error("hook preceded event or held lock")
						}
						a.mu.Lock()
						running := a.running
						a.mu.Unlock()
						if running {
							t.Error("hook observed active turn")
						}
						raw, err := os.ReadFile(segmentPath(a.cfg.Dir, a.session))
						if err != nil || !bytes.Contains(raw, []byte("original")) || (durable && !bytes.Contains(raw, []byte(`"k":"turn_end"`))) {
							t.Error("hook preceded log flush")
						}
						if mode == "panic" {
							panic("hook")
						}
					},
				})
				cmd := Command{Type: CmdUser, TurnID: "turn", Text: "original"}
				if durable {
					err := a.runDurableTurn(turnCtx, ctx, cmd)
					if mode == "failed-flush" {
						if err == nil {
							t.Fatal("turn end commit accepted failure")
						}
					} else {
						must(t, err)
					}
				} else {
					a.runTurn(turnCtx, ctx, cmd.Text)
				}
				if mode == "failed-flush" {
					if len(results) != 0 {
						t.Fatal("hook ran on failed flush")
					}
					return
				}
				if len(results) != 1 || results[0].Turn != 1 || results[0].TranscriptLen != len(a.Transcript()) {
					t.Fatal("missing turn result")
				}
				wantReason := ReasonDone
				if mode == "aborted" {
					wantReason = ReasonAborted
				}
				if results[0].Reason != wantReason || hookContexts[0].Err() != nil {
					t.Fatal("wrong result or per-turn context passed")
				}
				if durable {
					if results[0].TurnID != "turn" {
						t.Fatal("missing durable id")
					}
					must(t, a.runDurableTurn(context.Background(), ctx, cmd))
					if len(results) != 1 {
						t.Fatal("duplicate replay called hook")
					}
				} else if results[0].TurnID != "" {
					t.Fatal("ordinary turn got durable id")
				}
				cancel()
				if hookContexts[0].Err() != context.Canceled {
					t.Fatal("host shutdown did not cancel hook context")
				}
			})
		}
	}
}

func TestAfterTurnServeCommandsHostAndQueue(t *testing.T) {
	for _, durable := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "durable"}[durable], func(t *testing.T) {
			host, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered := make(chan struct{}, 1)
			contexts := make(chan context.Context, 2)
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
				func(ctx context.Context, _ Request, _ StreamHandler) (*Response, error) {
					entered <- struct{}{}
					<-ctx.Done()
					return nil, ctx.Err()
				},
				reply(msgItem("next")),
			}}
			a := memoryHookAgent(t, Config{Endpoint: model, AfterTurn: func(ctx context.Context, res TurnResult) { contexts <- ctx; panic("hook stays isolated") }})
			commands := make(chan Command, 3)
			first := Command{Type: CmdUser, Text: "first"}
			second := Command{Type: CmdUser, Text: "second"}
			if durable {
				first.TurnID = "first"
				second.TurnID = "second"
			}
			commands <- first
			done := make(chan struct{})
			go func() { defer close(done); _ = a.ServeCommands(host, commands) }()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "serve joined", done) })
			wstestutil.WaitSignal(t, "model entered", entered)
			commands <- Command{Type: CmdInterrupt}
			commands <- second
			// Both hooks must finish despite panic before the queue can advance.
			var received []context.Context
			wstestutil.Wait(t, "both turn hooks", func() (bool, string) {
				for {
					select {
					case ctx := <-contexts:
						received = append(received, ctx)
					default:
						return len(received) == 2, "waiting for hooks"
					}
				}
			})
			for _, ctx := range received {
				if ctx.Err() != nil {
					t.Fatal("abort canceled hook host")
				}
			}
			cancel()
			for _, ctx := range received {
				if ctx.Err() != context.Canceled {
					t.Fatal("shutdown did not cancel hook host")
				}
			}
		})
	}
}
