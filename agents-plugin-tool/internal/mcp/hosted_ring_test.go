package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The wsagent test parks its reducer before append and proves it owns this
// exact mutex. Here the real nil-liveSession whiteboard and mail branches must
// own the same mutex inside their appender, including the row-fenced drain.
func TestHostedExternalAppendsHoldRingOrder(t *testing.T) {
	for _, mode := range []string{"concurrent", "row-fenced-drain"} {
		t.Run(mode, func(t *testing.T) {
			f := newLiveFixture(t, true)
			if f.server.live.existing(f.keyA) != nil {
				t.Fatal("hosted fixture unexpectedly has an MCP liveSession")
			}
			mustSend(t, f.server, 20, f.keyB, wsmailbox.ReplyIDPrefix+f.replyA, "incoming")
			dir := f.sessionDir(f.replyA)
			var mu sync.Mutex
			var seen []string
			prev := setLiveSeams(func(seam *liveSeams) {
				seam.appendRing = func(ringDir string, entries []wslive.RingEntry) (int, error) {
					order, release := wslive.RetainRingOrder(ringDir)
					acquired := order.TryLock()
					if acquired {
						order.Unlock()
					}
					release()
					if acquired {
						t.Error("hosted external append bypassed reducer ordering fence")
					}
					mu.Lock()
					for _, entry := range entries {
						seen = append(seen, entry.Kind)
					}
					mu.Unlock()
					return wslive.AppendRingN(ringDir, entries)
				}
			})
			t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = prev }) })
			m := &LeadMailbox{server: f.server, dir: f.stateDir}
			drain := func() {
				got, err := m.Drain(f.root, f.keyA, nil)
				if err != nil || len(got) != 1 {
					t.Errorf("Drain = %+v, %v", got, err)
				}
			}
			if mode == "row-fenced-drain" {
				release := wslive.LockRingOrder(wslive.RingDir(dir))
				got, err := m.DrainRingOrdered(f.root, f.keyA, nil)
				release()
				if err != nil || len(got) != 1 {
					t.Fatalf("DrainRingOrdered = %+v, %v", got, err)
				}
			} else {
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); ringBarrierEffect(f.server, f.keyA) }()
				go func() { defer wg.Done(); drain() }()
				done := make(chan struct{})
				go func() { wg.Wait(); close(done) }()
				t.Cleanup(func() { <-done })
				wstestutil.WaitSignal(t, "hosted whiteboard and mail appends", done)
			}
			want := 2
			if mode == "row-fenced-drain" {
				want = 1
			}
			if len(seen) != want {
				t.Fatalf("append coverage = %v, want %d entries", seen, want)
			}
		})
	}
}

// Pause the production writer after reduction, at its slot ownership boundary,
// without exposing a runtime test hook on wsagent.
type hostedOrderSlot struct {
	armed           atomic.Bool
	entered, resume chan struct{}
}

func (s *hostedOrderSlot) OpenHostedSlot(string) (wsdashboard.HostedSlot, bool) { return s, true }
func (*hostedOrderSlot) Publish(wslive.Snapshot)                                {}
func (*hostedOrderSlot) RingAppended()                                          {}
func (*hostedOrderSlot) Close()                                                 {}
func (s *hostedOrderSlot) LockOwner() (func(), bool) {
	if s.armed.CompareAndSwap(true, false) {
		close(s.entered)
		<-s.resume
	}
	return func() {}, true
}

type hostedOrderBackend struct{ started chan *lifecycleProcess }

func (b *hostedOrderBackend) Start(context.Context, wsagent.StartSpec) (wsagent.Process, error) {
	p := &lifecycleProcess{backend: &lifecycleBackend{}, id: "hosted-order", events: make(chan wsagent.Event, 8)}
	b.started <- p
	return p, nil
}

func TestHostedReducedCompletionBeforeWhiteboardAndMail(t *testing.T) {
	f := newLiveFixture(t, true)
	keys := NewAgentKeyStore()
	slot := &hostedOrderSlot{entered: make(chan struct{}), resume: make(chan struct{})}
	backend := &hostedOrderBackend{started: make(chan *lifecycleProcess, 1)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	// Match the existing transport-only lifecycle harness: do not inherit
	// the shipped adapter's durable-process driver for this fake backend.
	reg = wsagent.BackendRegistration{Permission: reg.Permission, Lifecycle: reg.Lifecycle,
		Backend: backend, LeadProfile: wsagent.LeadProfileClaude, PermissionModes: wsagent.LeadPermissionModes}
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: f.stateDir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{},
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		LiveHost: slot, Log: io.Discard, Alive: func(int) bool { return true },
		WSMCP: func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
	})
	t.Cleanup(runner.Close)
	runner.Start(nil)
	st, err := runner.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Send(st.ID, "start"); err != nil {
		t.Fatal(err)
	}
	var process *lifecycleProcess
	wstestutil.Wait(t, "hosted process started", func() (bool, string) {
		select {
		case process = <-backend.started:
			return true, ""
		default:
			state, err := runner.Get(st.ID)
			return false, fmt.Sprintf("waiting for Start: state=%+v error=%v", state, err)
		}
	})
	// An unchanged settings action joins the loop after startup, so arming cannot
	// accidentally pause a startup snapshot instead of the completion.
	if _, err := runner.SetSettings(st.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	session, ok := keys.LeadSession(st.Root, st.ID)
	if !ok {
		t.Fatal("missing hosted key")
	}
	key := session.Key
	dir := f.sessionDir(st.ID)
	if f.server.live.existing(key) != nil {
		t.Fatal("unexpected MCP liveSession")
	}
	mustSend(t, f.server, 20, f.keyB, wsmailbox.ReplyIDPrefix+st.ID, "incoming")
	var once sync.Once
	unblock := func() { once.Do(func() { close(slot.resume) }) }
	t.Cleanup(unblock)
	raw, err := json.Marshal(ringBarrierBatch(1, "received"))
	if err != nil {
		t.Fatal(err)
	}
	slot.armed.Store(true)
	process.events <- wsagent.Event{Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{raw}}}
	wstestutil.WaitSignal(t, "completion reduced before ownership/append", slot.entered)
	order, release := wslive.RetainRingOrder(wslive.RingDir(dir))
	acquired := order.TryLock()
	if acquired {
		order.Unlock()
	}
	release()
	if acquired {
		t.Error("reduced hosted completion has no shared ordering fence")
	}
	m := &LeadMailbox{server: f.server, dir: f.stateDir}
	var wg sync.WaitGroup
	ready := make(chan struct{}, 2)
	wg.Add(2)
	go func() { defer wg.Done(); ready <- struct{}{}; ringBarrierEffect(f.server, key) }()
	go func() {
		defer wg.Done()
		ready <- struct{}{}
		got, err := m.Drain(st.Root, key, nil)
		if err != nil || len(got) != 1 {
			t.Errorf("hosted Drain = %+v, %v", got, err)
		}
	}()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	t.Cleanup(func() { unblock(); <-done })
	wstestutil.WaitSignal(t, "hosted external writer launched", ready)
	wstestutil.WaitSignal(t, "second hosted external writer launched", ready)
	unblock()
	wstestutil.WaitSignal(t, "hosted external writers completed", done)
	if _, err := runner.SetSettings(st.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	records, err := wslive.ReadRingRecords(wslive.RingDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	tool, wb, mail := -1, -1, -1
	for i, record := range records {
		switch record.Kind {
		case wslive.RingTools:
			if record.Tools != nil && record.Tools.Batches[0].CallArgs[0].ID == "received" {
				tool = i
			}
		case wslive.RingWhiteboardEffects:
			wb = i
		case wslive.RingMail:
			mail = i
		}
	}
	if tool < 0 || wb <= tool || mail <= tool {
		t.Fatalf("reduced completion overtaken: tool=%d whiteboard=%d mail=%d records=%+v", tool, wb, mail, records)
	}
}
