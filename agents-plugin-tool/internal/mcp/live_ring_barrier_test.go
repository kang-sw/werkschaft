package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Keep background recovery timers out of these synchronous ring-order fixtures.
func ringBarrierFixture(t *testing.T) liveFixture {
	t.Helper()
	f := newLiveFixture(t, true)
	fastLive(t, time.Hour)
	intake(t, f.server, f.keyA)
	return f
}

func ringBarrierBatch(seq int, ids ...string) map[string]any {
	calls := make([]any, len(ids))
	for i, id := range ids {
		calls[i] = map[string]any{"id": id, "name": "Read", "startedAt": 100, "endedAt": 200 + i}
	}
	return map[string]any{"epoch": "barrier", "seq": seq, "toolNames": []any{"Read"}, "callCount": len(ids), "startedAt": 100, "endedAt": 300, "calls": calls}
}

func ringBarrierIntake(t *testing.T, f liveFixture, seq int, ids ...string) {
	t.Helper()
	got := intake(t, f.server, f.keyA, map[string]any{"kind": "agent", "batches": []any{ringBarrierBatch(seq, ids...)}})
	if !strings.HasPrefix(got, "ok: 1 of 1 events applied") {
		t.Fatalf("intake rejected: %s", got)
	}
}

func ringBarrierLabels(t *testing.T, dir string) []string {
	t.Helper()
	records, err := wslive.ReadRingRecords(wslive.RingDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, rec := range records {
		switch rec.Kind {
		case wslive.RingTools:
			if rec.Tools == nil || rec.Tools.Calls != 1 || len(rec.Tools.Batches) != 1 || len(rec.Tools.Batches[0].CallArgs) != 1 {
				t.Fatalf("expected one completed call: %+v", rec)
			}
			labels = append(labels, rec.Tools.Batches[0].CallArgs[0].ID)
		case wslive.RingMail:
			labels = append(labels, "mail:"+rec.Title)
		default:
			labels = append(labels, string(rec.Kind))
		}
	}
	return labels
}

func ringBarrierWant(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := ringBarrierLabels(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("ring order = %v, want %v", got, want)
	}
}

func ringBarrierEffect(s *Server, key string) {
	s.recordWhiteboardEffects(key, []wswhiteboard.Effect{{Kind: "topic", Topic: "order", Field: "body", After: "committed"}})
}

func ringBarrierInvoke(s *Server, key string, step int) wsdo.CallResult {
	return s.invokeDoTool(context.Background(), json.RawMessage("1"), nil, key, 77, "doc",
		map[string]any{"session_key": key, "tool": "doc"}, wsdo.CallRequest{Step: step, PauseTimer: func() {}, ResumeTimer: func() {}}, nil)
}

func TestLiveRingIntakeBeforeWhiteboard(t *testing.T) {
	f := ringBarrierFixture(t)
	ringBarrierIntake(t, f, 1, "tool")
	ringBarrierWant(t, f.sessionDir(f.replyA), "tool")
	ringBarrierEffect(f.server, f.keyA)
	ringBarrierWant(t, f.sessionDir(f.replyA), "tool", string(wslive.RingWhiteboardEffects))
}

func TestLiveRingConcurrentIntakeWhiteboardDo(t *testing.T) {
	f := ringBarrierFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	orig := setLiveSeams(func(seam *liveSeams) {
		seam.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
			if len(entries) > 0 && entries[0].Tools != nil && entries[0].Tools.Batches[0].CallArgs[0].ID == "received" {
				close(entered)
				<-release
			}
			return wslive.AppendRingN(dir, entries)
		}
	})
	t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = orig }) })
	var wg sync.WaitGroup
	// Release and join before cleanup can restore seams or remove the stores.
	t.Cleanup(func() { unblock(); wg.Wait() })
	wg.Add(1)
	go func() { defer wg.Done(); ringBarrierIntake(t, f, 1, "received") }()
	wstestutil.WaitSignal(t, "intake completion applied and waiting to append", entered)
	ready := make(chan struct{}, 2)
	wg.Add(2)
	go func() { defer wg.Done(); ready <- struct{}{}; ringBarrierEffect(f.server, f.keyA) }()
	go func() {
		defer wg.Done()
		ready <- struct{}{}
		if result := ringBarrierInvoke(f.server, f.keyA, 1); result.Err != nil {
			t.Errorf("do child: %v", result.Err)
		}
	}()
	wstestutil.WaitSignal(t, "first competing writer launched", ready)
	wstestutil.WaitSignal(t, "second competing writer launched", ready)
	unblock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all three ring writers complete without deadlock", done)
	got := ringBarrierLabels(t, f.sessionDir(f.replyA))
	// Both possible competing-writer orders preserve the already-received tool.
	if len(got) != 3 || got[0] != "received" || !slices.Contains(got[1:], string(wslive.RingWhiteboardEffects)) || !slices.Contains(got[1:], "do-77-1") {
		t.Fatalf("received completion inverted or lost: %v", got)
	}
}

func TestLiveRingDoWaitsForAppend(t *testing.T) {
	f := ringBarrierFixture(t)
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	orig := setLiveSeams(func(seam *liveSeams) {
		seam.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
			close(entered)
			<-release
			return wslive.AppendRingN(dir, entries)
		}
	})
	t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = orig }) })
	t.Cleanup(func() { unblock(); <-returned })
	go func() {
		defer close(returned)
		if result := ringBarrierInvoke(f.server, f.keyA, 1); result.Err != nil {
			t.Errorf("do child: %v", result.Err)
		}
	}()
	wstestutil.WaitSignal(t, "child reached the blocked append", entered)
	// The fixture has reached the synchronous append boundary, which is held.
	select {
	case <-returned:
		t.Fatal("do child returned before its append finished")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "child returned after append", returned)
	ringBarrierWant(t, f.sessionDir(f.replyA), "do-77-1")
}

func TestLiveRingDoWhiteboardSequence(t *testing.T) {
	f := ringBarrierFixture(t)
	resp := runDo(t, f.server, f.keyA, `ws.doc({tool:"doc"}); ws.whiteboard.update({commands:'<wb:topic name="sequence"><wb:body>Committed</wb:body></wb:topic>'}); return ws.doc({tool:"doc"});`)
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	records := readLiveRing(t, f.sessionDir(f.replyA))
	if len(records) != 4 {
		t.Fatalf("ring = %+v", records)
	}
	first := records[0].Tools.Batches[0].CallArgs[0].ID
	var seq, step int
	if n, err := fmt.Sscanf(first, "do-%d-%d", &seq, &step); n != 2 || err != nil || step != 1 {
		t.Fatalf("first child ID = %q", first)
	}
	ringBarrierWant(t, f.sessionDir(f.replyA), first, string(wslive.RingWhiteboardEffects), fmt.Sprintf("do-%d-2", seq), fmt.Sprintf("do-%d-3", seq))
	for i, want := range map[int]string{0: "doc", 2: "whiteboard.update", 3: "doc"} {
		if got := records[i].Tools.Batches[0].CallArgs[0].Name; got != want {
			t.Fatalf("entry %d tool = %q, want %q", i, got, want)
		}
	}
}

func TestLiveRingMailInterleaving(t *testing.T) {
	for _, path := range []string{"recordLiveMail", "LeadMailbox.Drain"} {
		t.Run(path, func(t *testing.T) {
			f := ringBarrierFixture(t)
			ringBarrierIntake(t, f, 1, "before")
			if path == "recordLiveMail" {
				// Sending from B creates no entry in A; recv exercises recordLiveMail.
				mustSend(t, f.server, 20, f.keyB, wsmailbox.ReplyIDPrefix+f.replyA, "between")
				callToolWithKey(t, f.server, 21, f.keyA, "mailbox.recv", nil)
			} else {
				mustSend(t, f.server, 20, f.keyB, wsmailbox.ReplyIDPrefix+f.replyA, "between")
				m := &LeadMailbox{server: f.server, dir: f.stateDir}
				got, err := m.Drain(f.root, f.keyA, nil)
				if err != nil || len(got) != 1 {
					t.Fatalf("Drain = %+v, %v", got, err)
				}
				again, err := m.Drain(f.root, f.keyA, nil)
				if err != nil || len(again) != 0 {
					t.Fatalf("second Drain = %+v, %v", again, err)
				}
			}
			ringBarrierIntake(t, f, 2, "after")
			ringBarrierWant(t, f.sessionDir(f.replyA), "before", "mail:between", "after")
		})
	}
}

func TestLiveRingBarrierFlushesPendingTools(t *testing.T) {
	for _, path := range []string{"whiteboard", "recordLiveMail", "Drain"} {
		t.Run(path, func(t *testing.T) {
			f := ringBarrierFixture(t)
			ls := f.server.live.existing(f.keyA)
			ls.mu.Lock()
			ls.state.RecordDoSubCall("do-90-1", "", "doc", "", 100, 200, false)
			ls.mu.Unlock()
			switch path {
			case "whiteboard":
				ringBarrierEffect(f.server, f.keyA)
				ringBarrierWant(t, ls.dir, "do-90-1", string(wslive.RingWhiteboardEffects))
			case "recordLiveMail":
				f.server.recordLiveMail(f.keyA, []mailboxHistoryEntry{{Body: "between", Direction: wslive.MailRecv}}, nil)
				ringBarrierWant(t, ls.dir, "do-90-1", "mail:between")
			case "Drain":
				mustSend(t, f.server, 20, f.keyB, wsmailbox.ReplyIDPrefix+f.replyA, "between")
				m := &LeadMailbox{server: f.server, dir: f.stateDir}
				got, err := m.Drain(f.root, f.keyA, nil)
				if err != nil || len(got) != 1 {
					t.Fatalf("Drain = %+v, %v", got, err)
				}
				ringBarrierWant(t, ls.dir, "do-90-1", "mail:between")
			}
			ls.mu.Lock()
			pending, snap := ls.state.FlushTools(), ls.state.Snapshot(300)
			dirty := ls.dirty
			ls.mu.Unlock()
			if len(pending) != 0 || snap.Lead.ToolGap != nil || !dirty {
				t.Fatalf("barrier did not drain and dirty state: pending=%+v lead=%+v dirty=%v", pending, snap.Lead, dirty)
			}
		})
	}
}

func TestLiveRingAppendFailureRetry(t *testing.T) {
	for _, committed := range []int{0, 1} {
		t.Run(fmt.Sprintf("committed=%d", committed), func(t *testing.T) {
			f := ringBarrierFixture(t)
			var attempts [][]string
			fail := true
			orig := setLiveSeams(func(seam *liveSeams) {
				seam.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
					var ids []string
					for _, e := range entries {
						if e.Kind == wslive.RingTools {
							ids = append(ids, e.Tools.Batches[0].CallArgs[0].ID)
						} else {
							ids = append(ids, string(e.Kind))
						}
					}
					attempts = append(attempts, ids)
					if fail {
						fail = false
						n, err := wslive.AppendRingN(dir, entries[:committed])
						if err != nil {
							return n, err
						}
						return n, errors.New("injected append failure")
					}
					return wslive.AppendRingN(dir, entries)
				}
			})
			t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = orig }) })
			ringBarrierIntake(t, f, 1, "A", "B", "C")
			ls := f.server.live.existing(f.keyA)
			ls.ringMu.Lock()
			retained := len(ls.unwritten)
			ls.ringMu.Unlock()
			if retained != 3-committed {
				t.Fatalf("retained = %d, want %d", retained, 3-committed)
			}
			ringBarrierEffect(f.server, f.keyA)
			ringBarrierWant(t, ls.dir, "A", "B", "C", string(wslive.RingWhiteboardEffects))
			ringBarrierIntake(t, f, 2, "D")
			ringBarrierWant(t, ls.dir, "A", "B", "C", string(wslive.RingWhiteboardEffects), "D")
			want := [][]string{{"A", "B", "C"}, append([]string{"A", "B", "C"}[committed:], string(wslive.RingWhiteboardEffects)), {"D"}}
			if !reflect.DeepEqual(attempts, want) {
				t.Fatalf("append attempts = %v, want %v", attempts, want)
			}
			ls.ringMu.Lock()
			retained = len(ls.unwritten)
			ls.ringMu.Unlock()
			if retained != 0 {
				t.Fatalf("successful suffix retained for duplicate retry: %d", retained)
			}
		})
	}
}

func TestLiveRingRetryToolsOnlyAndBounded(t *testing.T) {
	f := ringBarrierFixture(t)
	// The default debug ring is process-wide and survives -count iterations.
	// This assertion owns its diagnostics rather than counting earlier tests.
	f.server.debug = &debugRing{logPath: func() string { return "" }}
	ls := f.server.live.existing(f.keyA)
	old := setLiveSeams(func(seam *liveSeams) {
		seam.appendRing = func(string, []wslive.RingEntry) (int, error) { return 0, errors.New("disk full") }
	})
	t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = old }) })
	release, ownerErr := f.server.lockLiveRingOwner(f.keyA, ls.dir, ls.slot)
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	ls.mu.Lock()
	for i := 0; i < 258; i++ {
		ls.state.RecordDoSubCall(fmt.Sprintf("do-91-%d", i), "", "doc", "", 100, 200, false)
	}
	entries := ls.state.FlushTools()
	ls.ringMu.Lock()
	ls.mu.Unlock()
	entries = append(entries, wslive.RingEntry{Kind: wslive.RingMail, Title: "best effort"})
	ok := f.server.appendSessionRingOwned(f.keyA, ls, entries, true)
	retained := slices.Clone(ls.unwritten)
	ls.ringMu.Unlock()
	release()
	n := len(retained)
	if n != 256 {
		t.Fatalf("retained %d entries, want 256", n)
	}
	first, last := retained[0].Tools.Batches[0].CallArgs[0].ID, retained[n-1].Tools.Batches[0].CallArgs[0].ID
	if ok || first != "do-91-2" || last != "do-91-257" {
		t.Fatalf("retry bound = %d (%q..%q), success=%v", n, first, last, ok)
	}
	var drops int
	for _, ev := range f.server.debug.recent(0) {
		if ev["event"] == "dashboard.ring_retry_dropped" {
			drops++
			if ev["dropped"] != 2 {
				t.Fatalf("drop diagnostic = %+v", ev)
			}
		}
	}
	if drops != 1 {
		t.Fatalf("drop diagnostics = %d", drops)
	}
	setLiveSeams(func(seam *liveSeams) { seam.appendRing = old.appendRing })
	ringBarrierEffect(f.server, f.keyA)
	labels := ringBarrierLabels(t, ls.dir)
	if len(labels) != 257 || labels[0] != first || labels[255] != last || labels[256] != string(wslive.RingWhiteboardEffects) {
		t.Fatalf("retry replayed a non-tool or dropped wrong end: %v", labels)
	}
}

func TestLiveRingSessionSeedsRetainedCallIDs(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(fmt.Sprintf("pinned=%v", pinned), func(t *testing.T) {
			f := newLiveFixture(t, true)
			fastLive(t, time.Hour)
			dir := f.sessionDir(f.replyA)
			if pinned {
				unpin := wslive.PinRing(wslive.RingDir(dir))
				t.Cleanup(func() {
					if err := unpin(); err != nil {
						t.Error(err)
					}
				})
			}
			source := wslive.NewState(f.keyA)
			raw, err := json.Marshal(ringBarrierBatch(1, "X"))
			if err != nil {
				t.Fatal(err)
			}
			res, err := source.Apply(wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{raw}}, 400)
			if err != nil || len(res.Ring) != 1 {
				t.Fatalf("seed source: %+v, %v", res, err)
			}
			if err := wslive.AppendRing(wslive.RingDir(dir), res.Ring); err != nil {
				t.Fatal(err)
			}
			// The MCP liveSession does not yet exist; its creation reads retained IDs.
			ringBarrierIntake(t, f, 1, "X")
			ringBarrierWant(t, dir, "X")
			intake(t, f.server, f.keyA, map[string]any{"kind": "reset"})
			ringBarrierIntake(t, f, 1, "X")
			ringBarrierWant(t, dir, "X")
		})
	}
}

// Intake returns only after completed calls have reached the synchronous ring barrier.
func TestLiveRingClaudeRunningCalls(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%v", legacy), func(t *testing.T) {
			f := ringBarrierFixture(t)
			batch := ringBarrierBatch(1, "first", "second")
			calls := batch["calls"].([]any)
			delete(batch, "endedAt")
			delete(calls[1].(map[string]any), "endedAt")
			batch["running"] = map[string]any{"toolName": "Read", "startedAt": 100, "done": 1, "othersRunning": 0}
			batch["usage"] = map[string]any{"input": 5, "output": 60}
			if legacy {
				delete(batch, "calls")
			}
			send := func() {
				t.Helper()
				got := intake(t, f.server, f.keyA, map[string]any{"kind": "agent", "batches": []any{batch}})
				if !strings.HasPrefix(got, "ok: 1 of 1 events applied") {
					t.Fatal(got)
				}
			}
			send()
			dir := f.sessionDir(f.replyA)
			records := readLiveRing(t, dir)
			if legacy {
				if len(records) != 0 {
					t.Fatalf("legacy running ring = %+v", records)
				}
			} else {
				ringBarrierWant(t, dir, "first")
				ls := f.server.live.existing(f.keyA)
				ls.mu.Lock()
				snap := ls.state.Snapshot(250)
				ls.mu.Unlock()
				gap := snap.Lead.ToolGap
				if gap == nil || gap.Calls != 1 || len(gap.Batches) != 1 || len(gap.Batches[0].CallArgs) != 1 || gap.Batches[0].CallArgs[0].ID != "second" {
					t.Fatalf("in-flight snapshot = %+v", gap)
				}
			}
			batch["endedAt"] = 300
			delete(batch, "running")
			calls[1].(map[string]any)["endedAt"] = 250
			if legacy {
				for _, c := range calls {
					delete(c.(map[string]any), "id")
					c.(map[string]any)["argsPreview"] = "file_path: test"
				}
			}
			batch["calls"] = calls
			send()
			send() // Replayed ended batches must not duplicate either call or usage.
			records = readLiveRing(t, dir)
			if len(records) != 2 {
				t.Fatalf("ended ring = %+v", records)
			}
			usageEntries := 0
			for _, rec := range records {
				if rec.Kind != wslive.RingTools || rec.Tools == nil || rec.Tools.Calls != 1 {
					t.Fatalf("not a single-call entry: %+v", rec)
				}
				if rec.Tools.Usage != nil {
					usageEntries++
					if rec.Tools.Usage.Input != 5 || rec.Tools.Usage.Output != 60 {
						t.Fatalf("usage = %+v", rec.Tools.Usage)
					}
				}
			}
			if usageEntries != 1 {
				t.Fatalf("usage entries = %d", usageEntries)
			}
			if !legacy {
				ringBarrierWant(t, dir, "first", "second")
			}
		})
	}
}
