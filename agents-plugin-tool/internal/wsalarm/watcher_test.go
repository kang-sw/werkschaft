package wsalarm

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type watcherTimer struct {
	f       func()
	stopped bool
}
type watcherFixture struct {
	t                                *testing.T
	store                            *Store
	watcher                          *Watcher
	timers                           []*watcherTimer
	tail                             string
	reads, boards, calls, deliveries int
	prompt, message, response        string
	run                              func(context.Context) (string, error)
	deliveryErr                      error
}

func newWatcherFixture(t *testing.T) *watcherFixture {
	f := &watcherFixture{t: t, store: newTestStore(t), tail: "initial", response: `{"suspected":[]}`}
	f.watcher = NewWatcher(WatcherOptions{
		Store: f.store,
		ReadRingTail: func(_ string, n int) ([]wslive.RingRecord, bool) {
			f.reads++
			return []wslive.RingRecord{{Name: f.tail}}, true
		},
		BoardVersion:    func(string, string) string { return "board" },
		BoardSnapshot:   func(string, string) ([]byte, error) { f.boards++; return nil, errors.New("no board") },
		ActiveChildren:  func(string) []ChildSummary { return []ChildSummary{{ReplyID: "child", Label: "worker", State: "busy"}} },
		HostedExecCount: func(string) int { return 2 },
		AfterFunc: func(d time.Duration, fn func()) func() {
			if d != 8*time.Second {
				t.Errorf("delay %v", d)
			}
			timer := &watcherTimer{f: fn}
			f.timers = append(f.timers, timer)
			return func() { timer.stopped = true }
		},
		RunStage1: func(ctx context.Context, root, id, harness, prompt, system string, schema json.RawMessage) (string, error) {
			f.calls++
			f.prompt = prompt
			if !json.Valid(schema) || !strings.Contains(system, `{"suspected"`) {
				t.Error("missing JSON contract")
			}
			if f.run != nil {
				return f.run(ctx)
			}
			return f.response, nil
		},
		DeliverCheck: func(id string, gen uint64, message string) error {
			f.deliveries++
			f.message = message
			f.watcher.OnLeadBusy(id)
			return f.deliveryErr
		},
	})
	t.Cleanup(f.watcher.Close)
	return f
}
func (f *watcherFixture) arm() Alarm {
	a, _, _, e := f.store.Add("lead", "workers finished", ActivityFingerprint{"initial", "board"})
	if e != nil {
		f.t.Fatal(e)
	}
	return a
}
func (f *watcherFixture) external() {
	f.watcher.OnLeadBusy("lead")
	f.tail += "x"
	f.watcher.OnLeadTurnSettled("lead", TurnSnapshot{})
	f.watcher.OnLeadIdle("lead", IdleSnapshot{ActivityGen: 7})
}
func (f *watcherFixture) fire() {
	f.t.Helper()
	if len(f.timers) == 0 {
		f.t.Fatal("no timer")
	}
	f.timers[len(f.timers)-1].f()
}
func TestWatcherFastPathsAndInternalPending(t *testing.T) {
	f := newWatcherFixture(t)
	before := f.store.Ops()
	f.watcher.OnLeadTurnSettled("lead", TurnSnapshot{})
	f.watcher.OnLeadIdle("lead", IdleSnapshot{})
	if f.reads != 0 || f.boards != 0 || f.store.Ops() != before {
		t.Fatal("empty path touched storage")
	}
	f.arm()
	before = f.store.Ops()
	f.watcher.OnLeadIdle("lead", IdleSnapshot{})
	f.watcher.OnLeadIdle("lead", IdleSnapshot{DaemonInternal: true})
	if len(f.timers) != 0 || f.boards != 0 {
		t.Fatal("unchanged evaluated")
	}
	for i := 0; i < 5; i++ {
		f.external()
	}
	for _, timer := range f.timers[:len(f.timers)-1] {
		timer.f()
	}
	f.watcher.OnLeadBusy("lead")
	f.tail += "internal"
	f.watcher.OnLeadTurnSettled("lead", TurnSnapshot{DaemonInternal: true})
	f.watcher.OnLeadIdle("lead", IdleSnapshot{DaemonInternal: true})
	f.fire()
	if f.calls != 1 || f.deliveries != 0 || f.store.EvalPending("lead") || f.store.Ops() != before {
		t.Fatal(f.calls, f.deliveries, f.store.Ops())
	}
	f.watcher.OnLeadIdle("lead", IdleSnapshot{DaemonInternal: true})
	if f.boards != 1 {
		t.Fatal("extra board snapshot")
	}
}
func TestWatcherBatchRejectCooldownAndDelivery(t *testing.T) {
	f := newWatcherFixture(t)
	ids := []string{}
	for i := 0; i < 4; i++ {
		ids = append(ids, f.arm().ID)
	}
	entries := []alarmSuspect{}
	for _, id := range ids {
		entries = append(entries, alarmSuspect{AlarmID: id, Urgency: "invalid", Reason: "done", Evidence: "ring"})
	}
	entries = append(entries, entries[0], alarmSuspect{AlarmID: "unknown", Urgency: "normal", Reason: "none", Evidence: "none"})
	b, _ := json.Marshal(map[string]any{"suspected": entries})
	f.response = string(b)
	before := f.store.Ops()
	f.external()
	f.fire()
	if f.calls != 1 || f.deliveries != 1 || !strings.Contains(f.message, "matching alarm_id") || !strings.Contains(f.message, `"urgency":"normal"`) {
		t.Fatal(f.calls, f.message)
	}
	var input struct {
		Alarms         []Alarm
		Board          any
		ActiveChildren []ChildSummary `json:"active_children"`
		Exec           int            `json:"hosted_exec_count"`
	}
	if err := json.Unmarshal([]byte(f.prompt), &input); err != nil || len(input.Alarms) != 4 || input.Board != nil || len(input.ActiveChildren) != 1 || input.Exec != 2 {
		t.Fatal(input, err)
	}
	f.watcher.OnLeadTurnSettled("lead", TurnSnapshot{AlarmCheckOnly: true, TurnReply: "not finished"})
	for _, id := range ids {
		if r, ok := f.store.Rejection("lead", id); !ok || r.LeadSummary != "not finished" {
			t.Fatal(r)
		}
	}
	f.watcher.OnLeadIdle("lead", IdleSnapshot{AlarmCheckOnly: true})
	f.external()
	f.fire()
	if f.calls != 1 || f.boards != 1 || f.store.EvalPending("lead") || f.store.Ops() != before {
		t.Fatal("cooldown performed evaluation")
	}
}
func TestWatcherCancellationAndClosed(t *testing.T) {
	f := newWatcherFixture(t)
	f.arm()
	f.external()
	entered := make(chan struct{})
	released := make(chan struct{})
	done := make(chan struct{})
	f.run = func(ctx context.Context) (string, error) {
		close(entered)
		<-ctx.Done()
		close(released)
		return f.response, nil
	}
	go func() { f.fire(); close(done) }()
	wstestutil.WaitSignal(t, "stage1 entered", entered)
	f.watcher.OnLeadBusy("lead")
	wstestutil.WaitSignal(t, "stage1 cancelled", released)
	wstestutil.WaitSignal(t, "stage1 finished", done)
	if f.deliveries != 0 || !f.store.EvalPending("lead") {
		t.Fatal("cancelled result consumed pending")
	}
	f.watcher.OnLeadClosed("lead")
	f.watcher.Close()
	if f.store.HasActive("lead") {
		t.Fatal("close failed to purge")
	}
	f.watcher.OnLeadIdle("lead", IdleSnapshot{})
}
func TestWatcherMalformedAndDeliveryFailure(t *testing.T) {
	for _, reply := range []string{"not JSON", `{}`, `{"suspected":null}`, `{"suspected":[]} {}`, `{"suspected":[{"alarm_id":"x"}]}`, `{"suspected":[null]}`} {
		t.Run(reply, func(t *testing.T) {
			f := newWatcherFixture(t)
			f.arm()
			f.response = reply
			f.external()
			f.fire()
			if f.store.EvalPending("lead") || f.deliveries != 0 {
				t.Fatal("malformed wake")
			}
		})
	}
	f := newWatcherFixture(t)
	a := f.arm()
	f.response = `{"suspected":[{"alarm_id":"` + a.ID + `","urgency":"alarm","reason":"done","evidence":"tail"}]}`
	f.deliveryErr = errors.New("busy")
	f.external()
	f.fire()
	if !f.store.EvalPending("lead") {
		t.Fatal("delivery failure lost pending")
	}
	f.watcher.OnLeadTurnSettled("lead", TurnSnapshot{AlarmCheckOnly: true})
	if _, ok := f.store.Rejection("lead", a.ID); ok {
		t.Fatal("failed delivery rejection")
	}
}

func TestWatcherExpiredStage1PreservesPending(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancelled", true: "deadline"}[expired], func(t *testing.T) {
			f := newWatcherFixture(t)
			f.arm()
			f.external()
			before, _ := f.store.LastEvaluated("lead")
			var ctx context.Context
			var cancel context.CancelFunc
			if expired {
				ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
			} else {
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
			}
			defer cancel()
			f.run = func(got context.Context) (string, error) {
				if got.Err() == nil {
					t.Error("expected expired context")
				}
				return `{"suspected":[]}`, nil
			}
			state := f.watcher.sessions["lead"]
			f.watcher.evaluate(ctx, "lead", state, state.seq, IdleSnapshot{})
			after, _ := f.store.LastEvaluated("lead")
			if f.calls != 1 || f.deliveries != 0 || !f.store.EvalPending("lead") || before != after {
				t.Fatal("expired evaluation consumed pending activity")
			}
		})
	}
}
func TestWatcherDeliveryCompletionCannotOverwriteNewTurn(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			f := newWatcherFixture(t)
			a := f.arm()
			f.response = `{"suspected":[{"alarm_id":"` + a.ID + `","urgency":"normal","reason":"done","evidence":"tail"}]}`
			f.watcher.opts.DeliverCheck = func(id string, _ uint64, _ string) error {
				f.watcher.OnLeadBusy(id) // synchronous alarm-check turn start
				f.watcher.OnLeadTurnSettled(id, TurnSnapshot{AlarmCheckOnly: true})
				f.watcher.OnLeadBusy(id) // newer real activity before delivery returns
				f.tail += "newer"
				f.watcher.OnLeadTurnSettled(id, TurnSnapshot{})
				f.watcher.OnLeadIdle(id, IdleSnapshot{})
				// Represent a newer delivery's check state: stale completion must not erase it.
				f.watcher.mu.Lock()
				f.watcher.sessions[id].checks = []string{"newer-check"}
				f.watcher.mu.Unlock()
				if fail {
					return errors.New("late delivery failure")
				}
				return nil
			}
			f.external()
			f.fire()
			if !f.store.EvalPending("lead") {
				t.Fatal("stale delivery cleared newer pending activity")
			}
			if got := f.watcher.sessions["lead"].checks; len(got) != 1 || got[0] != "newer-check" {
				t.Fatal("stale delivery cleared newer checks", got)
			}
		})
	}
}

// Close is the completion barrier for both the purge and its callback.
func TestWatcherOnPurgedSnapshotAndClose(t *testing.T) {
	store := newTestStore(t)
	var want []Alarm
	for _, condition := range []string{"first done", "second done"} {
		a, _, _, err := store.Add("lead", condition, ActivityFingerprint{})
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, a)
	}
	called := false
	w := NewWatcher(WatcherOptions{Store: store, OnPurged: func(id string, purged []Alarm) {
		if id != "lead" || !reflect.DeepEqual(purged, want) {
			t.Errorf("purge callback = %s %+v, want %+v", id, purged, want)
		}
		if store.HasActive(id) {
			t.Error("callback preceded purge")
		}
		called = true
	}})
	t.Cleanup(w.Close)
	w.OnLeadClosed("lead")
	w.Close()
	if !called {
		t.Fatal("Close returned before OnPurged completed")
	}
}

func TestWatcherOnPurgedSkipsEmptyAndFailedPurge(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "failed"}[failed], func(t *testing.T) {
			store := newTestStore(t)
			if failed {
				if _, _, _, err := store.Add("lead", "done", ActivityFingerprint{}); err != nil {
					t.Fatal(err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			w := NewWatcher(WatcherOptions{Store: store, OnPurged: func(string, []Alarm) { called = true }})
			w.OnLeadClosed("lead")
			w.Close()
			if called {
				t.Fatal("OnPurged called without a successful nonempty purge")
			}
		})
	}
}

func TestWatcherOnPurgedExcludesDisarmed(t *testing.T) {
	store := newTestStore(t)
	a, b := addTest(t, store, "lead"), addTest(t, store, "lead")
	if found, err := store.Disarm("lead", a.ID); !found || err != nil {
		t.Fatal(found, err)
	}
	var removed []Alarm
	done := make(chan struct{})
	w := NewWatcher(WatcherOptions{Store: store, OnPurged: func(id string, alarms []Alarm) {
		if id != "lead" || store.HasActive(id) {
			t.Error("invalid post-purge callback", id)
		}
		removed = alarms
		close(done)
	}})
	t.Cleanup(w.Close)
	w.OnLeadClosed("lead")
	wstestutil.WaitSignal(t, "purged remaining alarm", done)
	if !reflect.DeepEqual(removed, []Alarm{b}) {
		t.Fatalf("OnPurged = %+v, want %+v", removed, b)
	}
}
