package wsdashboard

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// shutdownOrderAgents is an agent host that is told shutdown began
// (AgentShutdownHost). Its route AgentRoutePrefix+"/hold" stays open until
// BeginShutdown runs, and every lifecycle edge is logged in order.
type shutdownOrderAgents struct {
	mu    sync.Mutex
	order []string

	entered  chan struct{} // the held request reached the handler
	begun    chan struct{} // BeginShutdown ran
	returned chan struct{} // the held request's handler returned
	abort    chan struct{} // test cleanup: frees a handler a regression strands
	once     sync.Once

	// listenerAtBegin: the daemon's listener still accepted a connection when
	// BeginShutdown ran. heldAtBegin: the held request was still in flight.
	// returnedAtClose: the held request had ended when Close ran.
	listenerAtBegin, heldAtBegin, returnedAtClose bool
	dialErr                                       error
	addr                                          string
}

func newShutdownOrderAgents() *shutdownOrderAgents {
	return &shutdownOrderAgents{entered: make(chan struct{}), begun: make(chan struct{}), returned: make(chan struct{}), abort: make(chan struct{})}
}

func (a *shutdownOrderAgents) log(edge string) {
	a.mu.Lock()
	a.order = append(a.order, edge)
	a.mu.Unlock()
}

func (a *shutdownOrderAgents) edges() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.order)
}

func (a *shutdownOrderAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != AgentRoutePrefix+"/hold" {
			http.NotFound(w, r)
			return
		}
		defer close(a.returned)
		close(a.entered)
		select {
		case <-a.begun:
			a.log("held request released")
		case <-a.abort:
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (a *shutdownOrderAgents) Start(func(replyID, project string)) {}
func (a *shutdownOrderAgents) InboxChanged(string)                 {}

func (a *shutdownOrderAgents) BeginShutdown() {
	a.log("begin shutdown")
	// A loopback connect answers at once: accepted into the backlog while the
	// listener is open, refused once it closed.
	conn, err := net.Dial("tcp", a.addr)
	if err == nil {
		_ = conn.Close()
	}
	select {
	case <-a.returned:
	default:
		a.heldAtBegin = true
	}
	a.listenerAtBegin, a.dialErr = err == nil, err
	a.once.Do(func() { close(a.begun) })
}

func (a *shutdownOrderAgents) Close() {
	select {
	case <-a.returned:
		a.returnedAtClose = true
	default:
	}
	a.log("close")
}

// closeLoggingListener logs when the daemon closes its listener: Close does
// that only after the HTTP server's Shutdown returned.
type closeLoggingListener struct {
	net.Listener
	log func(string)
}

func (l closeLoggingListener) Close() error {
	l.log("listener close")
	return l.Listener.Close()
}

// TestDaemonCloseBeginsAgentShutdownBeforeHTTPShutdown: Daemon.Close tells
// an AgentShutdownHost that shutdown began while HTTP still serves (the
// listener accepts and an agent request is in flight), the HTTP drain then
// lets that request finish, and the host's Close runs after both.
func TestDaemonCloseBeginsAgentShutdownBeforeHTTPShutdown(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	agents := newShutdownOrderAgents()
	t.Cleanup(func() { close(agents.abort) })
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Harnesses: testHarnessTraits(), Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	registerLocalhostTestDaemon(t, d)
	agents.addr = d.listener.Addr().String()
	// Serve holds its own handle on the listener; this field is read only by
	// Close, which logs the listener's close after the HTTP shutdown.
	d.listener = closeLoggingListener{Listener: d.listener, log: agents.log}

	client := &http.Client{Transport: localhostTestHTTPTransport()}
	held := make(chan struct{})
	var status int
	var reqErr error
	go func() {
		defer close(held)
		resp, err := client.Get(endpointURL(d.Endpoint(), AgentRoutePrefix+"/hold"))
		if err != nil {
			reqErr = err
			return
		}
		status = resp.StatusCode
		_ = resp.Body.Close()
	}()
	wstestutil.Wait(t, "the held agent request reached the handler", func() (bool, string) {
		select {
		case <-agents.entered:
			return true, ""
		case <-held:
			t.Fatalf("the held request ended before it reached the agent handler: status %d, err %v", status, reqErr)
		default:
		}
		return false, "no request at the agent handler yet"
	})

	closed := make(chan struct{})
	go func() { d.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "the daemon's Close returned", closed)
	wstestutil.WaitSignal(t, "the held agent request finished", held)

	if reqErr != nil || status != http.StatusNoContent {
		t.Fatalf("held request: status %d, err %v", status, reqErr)
	}
	if !agents.listenerAtBegin || !agents.heldAtBegin {
		t.Fatalf("BeginShutdown ran after HTTP stopped serving: listener accepted=%v (%v), held request in flight=%v", agents.listenerAtBegin, agents.dialErr, agents.heldAtBegin)
	}
	if !agents.returnedAtClose {
		t.Fatal("the agent host's Close ran before the HTTP drain finished the held request")
	}
	want := []string{"begin shutdown", "held request released", "listener close", "close"}
	if got := agents.edges(); !slices.Equal(got, want) {
		t.Fatalf("shutdown order = %q, want %q", got, want)
	}
}

// closeOnlyAgents is an agent host without AgentShutdownHost.
type closeOnlyAgents struct {
	startOrderAgents
	closes int
}

func (a *closeOnlyAgents) Close() { a.closes++ }

// TestDaemonCloseWithoutAgentShutdownHost: an agent host that does not
// implement AgentShutdownHost is closed exactly as before.
func TestDaemonCloseWithoutAgentShutdownHost(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	dir := t.TempDir()
	agents := &closeOnlyAgents{startOrderAgents: startOrderAgents{dir: dir}}
	if _, ok := AgentHost(agents).(AgentShutdownHost); ok {
		t.Fatal("the fixture host must not implement AgentShutdownHost")
	}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Harnesses: testHarnessTraits(), Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.Close()
	waitDone(t, d)
	if agents.closes != 1 {
		t.Fatalf("agent host Close calls = %d, want 1", agents.closes)
	}
}

// shutdownUsageAgents emits a provider-priced late Werk source event from Close,
// the agent teardown phase after beginClose/waitClose and before finishClose.
type shutdownUsageAgents struct {
	startOrderAgents
	d  *Daemon
	at int64

	emitted       bool
	closedAtClose bool
	sealedAtClose bool
	timersRunning bool
	deferredLate  bool
	lateTimer     bool
}

func (a *shutdownUsageAgents) Close() {
	if a.d == nil || a.d.planUsage == nil {
		return
	}
	s := a.d.planUsage
	s.mu.Lock()
	a.closedAtClose, a.sealedAtClose = s.closed, s.sealed
	a.timersRunning = s.tokenFlushTimer != nil || s.werkFlushTimer != nil
	s.mu.Unlock()
	a.d.RecordHarnessTokenUsage(usageCostLateDelta(usageCostLateEventID, a.at))
	s.mu.Lock()
	row, pending := s.costPending[usageCostLateEventID]
	a.deferredLate = pending && row.deferred
	a.lateTimer = s.tokenFlushTimer != nil || s.werkFlushTimer != nil
	s.mu.Unlock()
	a.emitted = true
}

// TestDaemonCloseFlushesLateWerkUsageDuringAgentTeardown: an event emitted from
// AgentHost.Close is deferred during the drain, persisted once by finishClose
// before SQLite closes, and remains exact-once across reopen and replay.
func TestDaemonCloseFlushesLateWerkUsageDuringAgentTeardown(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	ctx := context.Background()
	dir := t.TempDir()
	agents := &shutdownUsageAgents{startOrderAgents: startOrderAgents{dir: dir}}
	d, err := startDaemonWithPricing(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond,
		Harnesses: testHarnessTraits(), Agents: agents,
	}, func(*planUsageStore) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	at := time.Now().UnixMilli() - 1000
	agents.d, agents.at = d, at
	dbPath := filepath.Join(dir, wsmeta.DBName)

	d.Close()
	waitDone(t, d)
	if !agents.emitted {
		t.Fatal("agent host Close did not emit the late Werk event")
	}
	if !agents.closedAtClose || agents.sealedAtClose || agents.timersRunning {
		t.Fatalf("agent Close ran outside the open drain: closed=%v sealed=%v timers=%v",
			agents.closedAtClose, agents.sealedAtClose, agents.timersRunning)
	}
	if !agents.deferredLate || agents.lateTimer {
		t.Fatalf("late event was not deferred without a timer: deferred=%v timer=%v", agents.deferredLate, agents.lateTimer)
	}
	d.planUsage.mu.Lock()
	sealed := d.planUsage.sealed
	d.planUsage.mu.Unlock()
	if !sealed {
		t.Fatal("daemon Close did not seal usage admission")
	}

	late := usageCostLateDelta(usageCostLateEventID, at)
	meta := usageCostReopenMeta(t, dir, wsmeta.Options{})
	usageCostAssertDurableExactOnce(t, meta, late)
	s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta,
		mustLoadUsageCostSnapshot(t, meta, ctx), planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(at + 1000) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce, s2.werkFlushDebounce = time.Hour, time.Hour
	t.Cleanup(func() { s2.close(ctx) })
	s2.recordTokenUsage(late)
	if err := s2.flushTokenUsage(ctx); err != nil {
		t.Fatalf("replay flush: %v", err)
	}
	usageCostAssertDurableExactOnce(t, meta, late)
	s2.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	usageCostAssertRawCostEventOnce(t, dbPath, late)
}
