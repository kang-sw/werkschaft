package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type werkFixtureRoundTripFunc func(*http.Request) (*http.Response, error)

func (f werkFixtureRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func werkFixtureReply(text string) (*http.Response, error) {
	return werkReplacementResponse(map[string]any{"type": "message", "id": "msg_1", "role": "assistant",
		"content": []map[string]string{{"type": "output_text", "text": text}}})
}

type werkFixtureRequest struct {
	Input []json.RawMessage
	Tools []struct{ Name string }
}

func readWerkFixtureRequest(req *http.Request) (werkFixtureRequest, error) {
	defer req.Body.Close()
	var model werkFixtureRequest
	err := json.NewDecoder(req.Body).Decode(&model)
	return model, err
}

func awaitWerkFixture[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case result := <-c:
		return result
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func (f *werkDaemonFixture) readRecord(open *werkDaemonOpening, id string) (wsagent.Record, error) {
	var store *wsmeta.Store
	if open != nil && open.daemon != nil && open.daemon.Meta() != nil {
		store = open.daemon.Meta()
	} else {
		opened, err := wsmeta.Open(f.state, wsmeta.Options{})
		if err == nil {
			defer opened.Close()
			store = opened
		}
	}
	if store != nil {
		if recs, err := store.DurableAgentRecords(context.Background()); err == nil {
			for _, dr := range recs {
				if dr.ReplyID == id {
					var rec wsagent.Record
					if err := json.Unmarshal(dr.JSON, &rec); err != nil {
						return wsagent.Record{}, err
					}
					return rec, nil
				}
			}
		}
		if snap, err := store.Load(context.Background()); err == nil && snap != nil {
			if ar, ok := snap.Records[id]; ok {
				var rec wsagent.Record
				if err := json.Unmarshal(ar.JSON, &rec); err != nil {
					return wsagent.Record{}, err
				}
				return rec, nil
			}
		}
	}
	return wsagent.ReadRecord(f.state, id)
}

func (f *werkDaemonFixture) activeLog(open *werkDaemonOpening, id string) ([]byte, string) {
	f.t.Helper()
	rec, err := f.readRecord(open, id)
	if err != nil {
		f.t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(f.state, id), "werk", rec.SessionID+".jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	var turnID string
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var row struct {
			Kind   string `json:"k"`
			TurnID string `json:"turn_id"`
		}
		if json.Unmarshal(line, &row) == nil && row.Kind == "turn_start" {
			turnID = row.TurnID
		}
	}
	if turnID == "" {
		f.t.Fatal("the interrupted request had no durable turn identity")
	}
	return raw, turnID
}

type werkLastTurn struct {
	Mark   uint64 `json:"mark"`
	Result struct {
		Status string `json:"status"`
	} `json:"result"`
}

func readWerkLastTurn(t *testing.T, rec wsagent.Record) *werkLastTurn {
	t.Helper()
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		LastTurn *werkLastTurn `json:"last_turn"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded.LastTurn
}

func (f *werkDaemonFixture) assertChildMail(mail werkChildMail, childID, wantContent string) {
	f.t.Helper()
	if mail.recipient != "boundworkertestparent" || mail.env.From != "" ||
		mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+childID ||
		mail.env.Content != wantContent || mail.hold != nil {
		f.t.Fatalf("unexpected child mail envelope: %+v", mail)
	}
}

func (f *werkDaemonFixture) assertStoredQueue(recipient string, want []wsmailbox.Envelope) {
	f.t.Helper()
	replyStore, err := (wsmailbox.Paths{}).Store().LoadReply()
	if err != nil {
		f.t.Fatalf("load isolated mailbox store: %v", err)
	}
	got := replyStore.Queues[recipient]
	if !reflect.DeepEqual(got, want) {
		f.t.Fatalf("stored mailbox queue[%q] = %+v, want %+v", recipient, got, want)
	}
}

func (f *werkDaemonFixture) checkSettledMail(next werkDaemonOpening, id, turnID, answer string) {
	f.t.Helper()
	mail := awaitWerkFixture(f.t, f.mails, "the resumed child mail")
	f.assertChildMail(mail, id, answer)
	f.assertStoredQueue("boundworkertestparent", []wsmailbox.Envelope{mail.env})
	wstestutil.Wait(f.t, "resumed worker settles idle without holding", func() (bool, string) {
		st, err := next.runner.Get(id)
		return err == nil && st.Status == wsagent.StatusIdle && !st.Holding, fmt.Sprintf("%+v (%v)", st, err)
	})
	next.daemon.Close()
	rec, err := f.readRecord(nil, id)
	if err != nil {
		f.t.Fatal(err)
	}
	lt := readWerkLastTurn(f.t, rec)
	_, settledTurnID := f.activeLog(nil, id)
	if rec.TurnOpen || rec.DurableTurn != nil || lt == nil || lt.Mark < rec.Sends ||
		lt.Result.Status != wsagent.TurnDone || settledTurnID != turnID || len(f.mails) != 0 {
		f.t.Fatalf("the turn did not settle once under the original turn identity: open=%v durable=%v last_turn=%+v sends=%d turn=%q want=%q mails=%d",
			rec.TurnOpen, rec.DurableTurn, lt, rec.Sends, settledTurnID, turnID, len(f.mails))
	}
}

func TestWerkResendsInterruptedModelRequestAcrossDaemonReplacement(t *testing.T) {
	f := newWerkDaemonFixture(t)
	inputs := make(chan werkFixtureRequest, 4)
	var requests atomic.Int32
	installWerkFixtureTransport(t, func(wrapped http.RoundTripper) http.RoundTripper {
		return werkFixtureRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() != "openrouter.ai" {
				return wrapped.RoundTrip(req)
			}
			model, err := readWerkFixtureRequest(req)
			if err != nil {
				return nil, err
			}
			n := requests.Add(1)
			inputs <- model
			if n == 1 {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			return werkFixtureReply("the original request resumed")
		})
	})
	old := f.open(nil)
	id := f.spawn(old, "finish the original work", "read-only")
	first := awaitWerkFixture(t, inputs, "the first provider request")
	_, turnID := f.activeLog(&old, id)
	old.daemon.Close()
	if err := old.jobs.Close(); err != nil {
		t.Fatal(err)
	}
	if len(f.mails) != 0 {
		t.Fatal("replacement settled the interrupted request")
	}
	f.assertStoredQueue("boundworkertestparent", nil)
	next := f.open(nil)
	resumed := awaitWerkFixture(t, inputs, "the resent provider request")
	if len(first.Input) != 1 || !strings.Contains(string(first.Input[0]), "finish the original work") ||
		!reflect.DeepEqual(first, resumed) {
		t.Fatal("replacement changed the input or tools of the unfinished request")
	}
	f.checkSettledMail(next, id, turnID, "the original request resumed")
	if n := requests.Load(); n != 2 {
		t.Fatalf("provider received %d requests, want exactly one resend", n)
	}
}

func TestWerkRecoversInterruptedFileWritesAcrossDaemonReplacement(t *testing.T) {
	for _, tc := range []struct {
		name, prior, current, outcome string
		newPath                       bool
		stopAfterIntent               bool
	}{
		{name: "prior", prior: "old bytes", current: "old bytes", outcome: "not applied", stopAfterIntent: true},
		{name: "expected", prior: "old bytes", current: "new bytes", outcome: "applied"},
		{name: "created", current: "new bytes", outcome: "applied", newPath: true},
		{name: "changed", prior: "old bytes", current: "external bytes", outcome: "outcome unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWerkDaemonFixture(t)
			const answer = "the file outcome was recovered"
			path := "fixture.txt"
			if tc.newPath {
				path = "new/fixture.txt"
			}
			target := filepath.Join(f.root, path)
			if !tc.newPath {
				if err := os.WriteFile(target, []byte(tc.prior), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args, err := json.Marshal(map[string]string{"path": path, "content": "new bytes"})
			if err != nil {
				t.Fatal(err)
			}
			var modelCalls, fileCalls, recorded atomic.Int32
			continuation := make(chan []json.RawMessage, 1)
			fileReply := make(chan []byte, 1)
			installWerkFixtureTransport(t, func(wrapped http.RoundTripper) http.RoundTripper {
				return werkFixtureRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Hostname() == "openrouter.ai" {
						model, err := readWerkFixtureRequest(req)
						if err != nil {
							return nil, err
						}
						if modelCalls.Add(1) != 1 {
							select {
							case continuation <- model.Input:
							default:
							}
							return werkFixtureReply(answer)
						}
						for _, tool := range model.Tools {
							if tool.Name == "fs_write" {
								return werkReplacementResponse(map[string]any{"type": "function_call", "id": "fc_1", "call_id": "write-1",
									"name": tool.Name, "arguments": string(args)})
							}
						}
						return nil, errors.New("the authenticated worker did not receive fs_write")
					}
					if req.URL.Path != wsdashboard.ProxyHTTPPath || req.GetBody == nil {
						return wrapped.RoundTrip(req)
					}
					body, err := req.GetBody()
					if err != nil {
						return nil, err
					}
					var call struct {
						Method string
						Params struct{ Name string }
					}
					err = json.NewDecoder(body).Decode(&call)
					_ = body.Close()
					if err != nil {
						return nil, err
					}
					if call.Method != "tools/call" || (call.Params.Name != "fs.write" && call.Params.Name != "fs_write") {
						return wrapped.RoundTrip(req)
					}
					if fileCalls.Add(1) != 1 {
						return nil, errors.New("the fixture write was repeated")
					}
					res, err := wrapped.RoundTrip(req)
					if err != nil {
						return nil, err
					}
					raw, err := io.ReadAll(res.Body)
					_ = res.Body.Close()
					if err != nil {
						return nil, err
					}
					fileReply <- raw
					// Drop the in-flight result before its append barrier.
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
			})
			old := f.open(func(ctx context.Context, call wsfs.FileCall, record func(context.Context, wsfs.FileCall) error) error {
				if err := record(ctx, call); err != nil {
					return err
				}
				recorded.Add(1)
				if tc.stopAfterIntent {
					return errors.New("fixture interruption after durable intent")
				}
				return nil
			})
			id := f.spawn(old, "write the fixture file", "workdir-write")
			reply := awaitWerkFixture(t, fileReply, "the withheld fs.write reply")
			if recorded.Load() != 1 || bytes.Contains(reply, []byte(`"isError":true`)) != tc.stopAfterIntent {
				t.Fatal("the authenticated write did not stop at the selected boundary")
			}
			raw, turnID := f.activeLog(&old, id)
			if !bytes.Contains(raw, []byte(`"k":"file_intent"`)) || bytes.Contains(raw, []byte("function_call_output")) {
				t.Fatal("the interrupted turn did not retain exactly the pending intent")
			}
			if tc.outcome == "outcome unknown" {
				if err := os.WriteFile(target, []byte(tc.current), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			old.daemon.Close()
			if err := old.jobs.Close(); err != nil {
				t.Fatal(err)
			}
			next := f.open(nil)
			resumed := awaitWerkFixture(t, continuation, "the original turn's tool recovery")
			want := fmt.Sprintf("Recovered file mutation: %s. The tool was not run again.", tc.outcome)
			var outputs int
			for _, raw := range resumed {
				var item struct {
					Type   string
					CallID string `json:"call_id"`
					Output string
				}
				if json.Unmarshal(raw, &item) == nil && item.Type == "function_call_output" &&
					item.CallID == "write-1" && item.Output == want {
					outputs++
				}
			}
			if outputs != 1 {
				t.Fatal("the resumed request did not report the selected outcome once")
			}
			f.checkSettledMail(next, id, turnID, answer)
			onDisk, err := os.ReadFile(target)
			if err != nil || string(onDisk) != tc.current || fileCalls.Load() != 1 || modelCalls.Load() != 2 {
				t.Fatalf("recovery changed the file or repeated the model/tool call: %v", err)
			}
		})
	}
}

func TestWerkDurablePanicFailsOnlyItsOwnTurn(t *testing.T) {
	f := newWerkDaemonFixture(t)
	panicking, release := make(chan struct{}), make(chan struct{})
	healthy := "the other worker finished"
	installWerkFixtureTransport(t, func(wrapped http.RoundTripper) http.RoundTripper {
		return werkFixtureRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() != "openrouter.ai" {
				return wrapped.RoundTrip(req)
			}
			model, err := readWerkFixtureRequest(req)
			if err != nil {
				return nil, err
			}
			if len(model.Input) == 1 && strings.Contains(string(model.Input[0]), "the panicking turn") {
				close(panicking)
				select {
				case <-release:
					panic("fixture provider panic")
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			return werkFixtureReply(healthy)
		})
	})
	open := f.open(nil)
	panickedID := f.spawn(open, "the panicking turn", "read-only")
	awaitWerkFixture(t, panicking, "the panicking model request")
	_, original := f.activeLog(&open, panickedID)
	healthyID := f.spawn(open, "the healthy turn", "read-only")
	other := awaitWerkFixture(t, f.mails, "the healthy worker's child mail")
	f.assertChildMail(other, healthyID, healthy)
	wstestutil.Wait(t, "healthy worker settles idle without holding", func() (bool, string) {
		st, err := open.runner.Get(healthyID)
		return err == nil && st.Status == wsagent.StatusIdle && !st.Holding, fmt.Sprintf("%+v (%v)", st, err)
	})
	close(release)
	failed := awaitWerkFixture(t, f.mails, "the panicked worker's child mail")
	if failed.recipient != "boundworkertestparent" || failed.env.From != "" ||
		failed.env.ReplyTo != wsmailbox.ReplyIDPrefix+panickedID ||
		!strings.HasPrefix(failed.env.Content, "turn "+wsagent.TurnFailed+": ") ||
		!strings.Contains(failed.env.Content, "failed unexpectedly") || failed.hold != nil {
		t.Fatalf("the provider panic did not mail its own turn failure: %+v", failed)
	}
	f.assertStoredQueue("boundworkertestparent", []wsmailbox.Envelope{other.env, failed.env})
	wstestutil.Wait(t, "panicked worker settles failed without holding", func() (bool, string) {
		st, err := open.runner.Get(panickedID)
		return err == nil && st.Status == wsagent.StatusIdle && !st.Holding && strings.Contains(st.Error, "failed unexpectedly"), fmt.Sprintf("%+v (%v)", st, err)
	})
	open.daemon.Close()
	rec, err := f.readRecord(nil, panickedID)
	if err != nil {
		t.Fatal(err)
	}
	lt := readWerkLastTurn(t, rec)
	_, finalTurnID := f.activeLog(nil, panickedID)
	if rec.TurnOpen || rec.DurableTurn != nil || lt == nil || lt.Mark < rec.Sends ||
		lt.Result.Status != wsagent.TurnFailed || finalTurnID != original || len(f.mails) != 0 {
		t.Fatalf("the panic did not settle once under the original turn identity: open=%v durable=%v last_turn=%+v sends=%d turn=%q want=%q mails=%d",
			rec.TurnOpen, rec.DurableTurn, lt, rec.Sends, finalTurnID, original, len(f.mails))
	}
}
