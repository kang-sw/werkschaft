package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type recoverySessions struct{}

func (recoverySessions) Owner(id string) (execjob.HostedOwner, error) {
	return execjob.HostedOwner{ID: id, Gen: 1, Lead: true}, nil
}
func (recoverySessions) Approve(context.Context, string, execjob.HostedCall) (bool, error) {
	return false, nil
}
func (recoverySessions) LockExecAuthority(string) (func(), error) { return func() {}, nil }
func (recoverySessions) Immediate(string) (bool, error)           { return true, nil }
func (recoverySessions) Notify(string, uint64, string, string) (execjob.NoticeOutcome, error) {
	return execjob.NoticeAccepted, nil
}
func (recoverySessions) StopNote(string) string                    { return "" }
func (recoverySessions) Hand(string, uint64, string, string) error { return nil }

type recoverySink struct {
	hosted *atomic.Pointer[execjob.Hosted]
}

func (s recoverySink) HolderEvent(id string, ev wsholder.Event) {
	if h := s.hosted.Load(); h != nil {
		h.HolderEvent(id, ev)
	}
}

// The same pre-store sink and durable-hook ordering as hostedExecLink: initial
// records disappear, but a failed exit hook keeps Core's output alive for Start.
func TestHostedExecRecoveryBeforeDurableAck(t *testing.T) {
	for _, exitedBeforeStore := range []bool{true, false} {
		t.Run(fmt.Sprint(exitedBeforeStore), func(t *testing.T) {
			var bound atomic.Pointer[execjob.Hosted]
			preStoreExit := make(chan struct{}, 16)
			settled := make(chan struct{}, 16)
			hub, _, client, g, processes, _ := fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
				if h := bound.Load(); h != nil {
					err := h.HolderGoneDurable(d, e)
					if err == nil {
						settled <- struct{}{}
					}
					return err
				}
				preStoreExit <- struct{}{}
				return errors.New("hosted exec store is not ready")
			})
			hub.AddSink(recoverySink{&bound})
			id := reserve(t, hub, g, "exec")
			session := json.RawMessage(`{"kind":"exec","exec_id":"exec_recovery-fixture-job"}`)
			hub.mu.Lock()
			entry := hub.entries[id]
			entry.launch.Session = session
			hub.mu.Unlock()
			spawn(t, hub, id)
			p := <-processes
			if _, err := p.write.Write([]byte("retained stdout\n")); err != nil {
				t.Fatal(err)
			}
			if _, err := p.errWrite.Write([]byte("retained stderr\n")); err != nil {
				t.Fatal(err)
			}
			if exitedBeforeStore {
				p.finish()
				wstestutil.WaitSignal(t, "pre-store exit refused", preStoreExit)
			}
			// Census retries precisely the unacknowledged exit that Start's Scan/List
			// would encounter. It must not settle a restored row before replay.
			hub.census(context.Background(), g, client)
			state := t.TempDir()
			store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			row := execjob.HostedJobRow{ID: "exec_recovery-fixture-job", Owner: "lead", HolderID: id, State: execjob.HostedRunning}
			if err = store.Put(row); err != nil {
				t.Fatal(err)
			}
			hosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: hub, Sessions: recoverySessions{}, ExitDir: filepath.Join(state, "exits")})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hosted.Close() })
			bound.Store(hosted)
			// The fixture's generation is already authenticated and adopted; disable
			// filesystem rediscovery of its deliberately synthetic PID.
			hub.opts.Core = nil
			hosted.Start()
			if !exitedBeforeStore {
				p.finish()
				wstestutil.WaitSignal(t, "live exit durably settled", settled)
				wstestutil.WaitSignal(t, "live exit Ack worker joined", entry.workerDone)
			}
			view, tail, err := hosted.Tail("lead", row.ID, 4096)
			if err != nil || view.State != execjob.HostedExited || view.ExitCode == nil || *view.ExitCode != 7 {
				t.Fatalf("terminal view=%+v err=%v", view, err)
			}
			if !strings.Contains(string(tail.Data), "retained stdout\n") || !strings.Contains(string(tail.Data), "retained stderr\n") {
				t.Fatalf("tail=%+v", tail)
			}
			if string(view.Tails[execjob.StreamStdout]) != "retained stdout\n" || string(view.Tails[execjob.StreamStderr]) != "retained stderr\n" {
				t.Fatalf("per-stream tails = %q / %q", view.Tails[execjob.StreamStdout], view.Tails[execjob.StreamStderr])
			}
			if view.Written[execjob.StreamStdout] != int64(len("retained stdout\n")) || view.Written[execjob.StreamStderr] != int64(len("retained stderr\n")) {
				t.Fatalf("written=%v", view.Written)
			}
			// Join settlement (which owns Ack) rather than triggering another List retry.
			hub.mu.Lock()
			acked := entry.status.Acked
			retained := hub.entries[id] != nil
			hub.mu.Unlock()
			if !acked || retained {
				t.Fatalf("acked=%v retained=%v", acked, retained)
			}
		})
	}
}

type fakeCoreClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*fakeCoreTimer]struct{}
}

type fakeCoreTimer struct {
	clock  *fakeCoreClock
	due    time.Time
	f      func()
	active bool
}

func (c *fakeCoreClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeCoreClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	var due []func()
	for tm := range c.timers {
		if !tm.due.After(c.now) {
			tm.active = false
			delete(c.timers, tm)
			due = append(due, tm.f)
		}
	}
	c.mu.Unlock()
	for _, f := range due {
		go f()
	}
}

func (c *fakeCoreClock) AfterFunc(d time.Duration, f func()) core.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &fakeCoreTimer{clock: c, due: c.now.Add(d), f: f}
	if d <= 0 {
		go f()
		return tm
	}
	tm.active = true
	if c.timers == nil {
		c.timers = make(map[*fakeCoreTimer]struct{})
	}
	c.timers[tm] = struct{}{}
	return tm
}

func (t *fakeCoreTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.active = false
	delete(t.clock.timers, t)
	return was
}

func TestTranslateAndChildStatusPreserveStoppedAt(t *testing.T) {
	stamp := "2026-12-13T10:00:05.123456789Z"
	ev := translate(core.Event{
		Op: "exit",
		Exit: &core.ExitStatus{
			Code:      0,
			Reason:    "exit",
			Detail:    "ok",
			StoppedAt: stamp,
		},
	})
	if ev.StoppedAt != stamp {
		t.Fatalf("translate StoppedAt = %q, want %q", ev.StoppedAt, stamp)
	}
	for _, kind := range []string{"exec", "terminal"} {
		st := childStatus(core.Status{
			State: "exited",
			Kind:  kind,
			Exit: &core.ExitStatus{
				Code:      2,
				Reason:    "exit",
				Detail:    "done",
				StoppedAt: stamp,
			},
		})
		if st.StoppedAt != stamp {
			t.Fatalf("childStatus(%s) StoppedAt = %q, want %q", kind, st.StoppedAt, stamp)
		}
	}
}

func TestHostedExecRecoveryPreservesStoppedAt(t *testing.T) {
	tStart := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tExit := tStart.Add(12500 * time.Millisecond)
	tRecover := tStart.Add(110*time.Minute + 2*time.Second)

	clk := &fakeCoreClock{now: tStart}
	var bound atomic.Pointer[execjob.Hosted]
	preStoreExit := make(chan struct{}, 4)
	hub, _, client, g, processes, _ := fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
		if h := bound.Load(); h != nil {
			return h.HolderGoneDurable(d, e)
		}
		preStoreExit <- struct{}{}
		return errors.New("hosted exec store is not ready")
	}, func(o *core.Options) {
		o.Clock = clk
	})
	hub.AddSink(recoverySink{&bound})

	id := reserve(t, hub, g, "exec")
	session := json.RawMessage(`{"kind":"exec","exec_id":"exec_stopped-at-recovery"}`)
	hub.mu.Lock()
	hub.entries[id].launch.Session = session
	hub.mu.Unlock()
	spawn(t, hub, id)
	p := <-processes

	clk.Set(tExit)
	p.finish()
	wstestutil.WaitSignal(t, "pre-store exit refused", preStoreExit)

	hub.census(context.Background(), g, client)

	state := t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	row := execjob.HostedJobRow{
		ID:        "exec_stopped-at-recovery",
		Owner:     "lead",
		HolderID:  id,
		State:     execjob.HostedRunning,
		StartedAt: tStart.UnixMilli(),
	}
	if err = store.Put(row); err != nil {
		t.Fatal(err)
	}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{
		Store:    store,
		Holders:  hub,
		Sessions: recoverySessions{},
		ExitDir:  filepath.Join(state, "exits"),
		Now:      func() time.Time { return tRecover },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hosted.Close() })
	bound.Store(hosted)
	hub.opts.Core = nil
	hosted.Start()

	view, _, err := hosted.Tail("lead", row.ID, 4096)
	if err != nil || view.State != execjob.HostedExited {
		t.Fatalf("terminal view=%+v err=%v", view, err)
	}
	if view.EndedAt != tExit.UnixMilli() {
		t.Fatalf("EndedAt = %d (%s), want %d (%s); must not use recovery clock %d",
			view.EndedAt, time.UnixMilli(view.EndedAt).UTC(),
			tExit.UnixMilli(), tExit, tRecover.UnixMilli())
	}
	if gotElapsed := view.EndedAt - view.StartedAt; gotElapsed != 12500 {
		t.Fatalf("elapsed ms = %d, want 12500", gotElapsed)
	}
}
