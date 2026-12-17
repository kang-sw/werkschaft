package wsdashboard

import (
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

// shutdownUsageAgents emits a provider-priced late Werk source event from Close.
type shutdownUsageAgents struct {
	startOrderAgents
	d  *Daemon
	at int64

	emitted   bool
	openDrain bool
	deferred  bool
	lateTimer bool
}

func (a *shutdownUsageAgents) Close() {
	s := a.d.planUsage
	s.mu.Lock()
	a.openDrain = s.closed && !s.sealed && s.tokenFlushTimer == nil && s.werkFlushTimer == nil
	s.mu.Unlock()
	a.d.RecordHarnessTokenUsage(usageCostLateDelta(usageCostLateEventID, a.at))
	s.mu.Lock()
	row, pending := s.costPending[usageCostLateEventID]
	a.deferred = pending && row.deferred
	a.lateTimer = s.tokenFlushTimer != nil || s.werkFlushTimer != nil
	s.mu.Unlock()
	a.emitted = true
}

// TestDaemonCloseFlushesLateWerkUsageDuringAgentTeardown drains a Close-emitted event once.
func TestDaemonCloseFlushesLateWerkUsageDuringAgentTeardown(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	dir := t.TempDir()
	agents := &shutdownUsageAgents{startOrderAgents: startOrderAgents{dir: dir}}
	d, err := startDaemonWithPricing(DaemonOptions{
		Dir:       dir,
		Home:      t.TempDir(),
		Port:      0,
		Version:   "1.0.0",
		LockWait:  200 * time.Millisecond,
		Harnesses: testHarnessTraits(),
		Agents:    agents,
	}, func(*planUsageStore) {})
	usageCostNoErr(t, err, "start daemon")
	t.Cleanup(d.Close)

	at := time.Now().UnixMilli() - 1000
	agents.d, agents.at = d, at
	d.Close()
	waitDone(t, d)
	usageCostCheck(t, agents.emitted, "agent host Close did not emit the late Werk event")
	usageCostCheck(t, agents.openDrain, "agent Close ran outside the open drain")
	usageCostCheck(t, agents.deferred, "late Werk event was not deferred")
	usageCostCheck(t, !agents.lateTimer, "late Werk event scheduled a flush timer")

	late := usageCostLateDelta(usageCostLateEventID, at)
	meta := usageCostReopenMeta(t, dir, wsmeta.Options{})
	usageCostAssertExactOnce(t, meta, late)
	usageCostNoErr(t, meta.Close(), "close metadata")
	usageCostAssertRawCostEvent(t, filepath.Join(dir, wsmeta.DBName), late.EventID, 1)
}
