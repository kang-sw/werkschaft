package mcp

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTurnCalls records the accounting of each call and lets a test hold a
// call's Ready (the slot wait) until it releases it.
type fakeTurnCalls struct {
	mu      sync.Mutex
	begins  []string
	gens    []uint64
	cancels int
	ready   []string
	ends    int
	hold    chan struct{}
	waiting chan string
	ctxDone chan struct{}
}

type fakeTurnCall struct {
	f *fakeTurnCalls
	n int
}

func (f *fakeTurnCalls) BeginMCPCall(conversation string, processGen uint64) TurnCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begins = append(f.begins, conversation)
	f.gens = append(f.gens, processGen)
	return &fakeTurnCall{f: f, n: len(f.begins)}
}

func (c *fakeTurnCall) Ready(ctx context.Context) {
	c.f.mu.Lock()
	c.f.ready = append(c.f.ready, "ready")
	hold, waiting, done := c.f.hold, c.f.waiting, c.f.ctxDone
	c.f.mu.Unlock()
	if hold == nil {
		return
	}
	if waiting != nil {
		waiting <- "waiting"
	}
	select {
	case <-hold:
	case <-ctx.Done():
		if done != nil {
			close(done)
		}
	}
}

func (c *fakeTurnCall) Cancel() {
	c.f.mu.Lock()
	c.f.cancels++
	c.f.mu.Unlock()
}

func (c *fakeTurnCall) End() {
	c.f.mu.Lock()
	c.f.ends++
	c.f.mu.Unlock()
}

func (f *fakeTurnCalls) counts() (begins, ready, ends int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.begins), len(f.ready), f.ends
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// serveWith runs a hosted server (conversation bound by the daemon) over
// pipes: send writes request lines, out is what it answered, stop ends the
// input and waits for the server.
func serveWith(t *testing.T, conversation string, calls TurnCalls) (send func(lines ...string), out *lockedBuffer, stop func()) {
	t.Helper()
	return serveWithGen(t, conversation, 0, calls)
}

// serveWithGen is serveWith for a connection whose token named process
// generation gen.
func serveWithGen(t *testing.T, conversation string, gen uint64, calls TurnCalls) (send func(lines ...string), out *lockedBuffer, stop func()) {
	t.Helper()
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	server := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: conversation, ProcessGen: gen, TurnCalls: calls})
	in, w := io.Pipe()
	out = &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- server.ServeStdio(context.Background(), in, out) }()
	send = func(lines ...string) {
		for _, line := range lines {
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				t.Errorf("write request: %v", err)
			}
		}
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			w.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("ServeStdio: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("ServeStdio did not end")
			}
		})
	}
	t.Cleanup(stop)
	return send, out, stop
}

func call(id, name, args string) string {
	return `{"jsonrpc":"2.0","id":"` + id + `","method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func TestTurnCallsCountsOnlyQualifyingToolCallsOnceThroughTheEnvelope(t *testing.T) {
	f := &fakeTurnCalls{}
	send, _, stop := serveWith(t, "conv-1", f)
	send(
		`{"jsonrpc":"2.0","id":"i","method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":"l","method":"tools/list","params":{}}`,
		call("direct", "runtime.read", `{}`),
		// Nested dispatch counts once, as the outer call.
		call("nested", "call", `{"tool":"runtime.read","arguments":{}}`),
		// Schema discovery through the envelope is not a model wait.
		call("schema", "call", `{"tool":"runtime.read"}`),
		call("bare", "call", `{}`),
		// The adapter's own dashboard traffic is not either.
		call("dash", "dashboard.intake", `{"events":[]}`),
		call("dash-nested", "call", `{"tool":"dashboard.inbox_drain","arguments":{}}`),
		// An unknown tool is still a call the model waits on.
		call("unknown", "no.such.tool", `{}`),
	)
	stop()
	begins, ready, ends := f.counts()
	if begins != 3 || ready != 3 || ends != 3 {
		t.Fatalf("begins/ready/ends = %d/%d/%d, want 3 each (direct, nested, unknown)", begins, ready, ends)
	}
	if f.cancels != 0 {
		t.Fatalf("calls that finished were cancelled %d times", f.cancels)
	}
	for _, conv := range f.begins {
		if conv != "conv-1" {
			t.Fatalf("a call was attributed to %q", conv)
		}
	}
}

func TestTurnCallsAttributeByTheTrustedBindingAlone(t *testing.T) {
	// A key or a descendant's key in the arguments names no conversation.
	f := &fakeTurnCalls{}
	send, _, stop := serveWith(t, "bound", f)
	send(call("a", "runtime.read", `{"session_key":"someone-elses"}`), call("b", "call", `{"tool":"runtime.read","arguments":{"session_key":"a-descendant"}}`))
	stop()
	if len(f.begins) != 2 || f.begins[0] != "bound" || f.begins[1] != "bound" {
		t.Fatalf("attribution = %v, want the bound conversation for both", f.begins)
	}
	// A connection with no trusted binding is left out of accounting.
	g := &fakeTurnCalls{}
	send, _, stop = serveWith(t, "", g)
	send(call("a", "runtime.read", `{}`))
	stop()
	if begins, _, _ := g.counts(); begins != 0 {
		t.Fatalf("an unbound connection was counted %d times", begins)
	}
}

func TestTurnCallsReadyHoldsTheReplyWhileOtherRepliesFlow(t *testing.T) {
	f := &fakeTurnCalls{hold: make(chan struct{}), waiting: make(chan string, 4)}
	send, out, stop := serveWith(t, "conv-1", f)
	send(call("held", "runtime.read", `{}`))
	select {
	case <-f.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("Ready never ran for the call")
	}
	// An unrelated, uncounted reply is not blocked behind the wait.
	send(`{"jsonrpc":"2.0","id":"other","method":"initialize","params":{}}`)
	eventually(t, "unrelated reply during the wait", func() bool { return strings.Contains(out.String(), `"id":"other"`) })
	if strings.Contains(out.String(), `"id":"held"`) {
		t.Fatal("the reply was written before the slot was taken again")
	}
	close(f.hold)
	eventually(t, "the held reply", func() bool { return strings.Contains(out.String(), `"id":"held"`) })
	stop()
}

func TestTurnCallsPanicReplyAlsoTakesTheSlotFirst(t *testing.T) {
	testPanicHook = func(name string) {
		if name == "todo.add" {
			panic("deliberate test panic")
		}
	}
	t.Cleanup(func() { testPanicHook = nil })
	f := &fakeTurnCalls{hold: make(chan struct{}), waiting: make(chan string, 4)}
	send, out, stop := serveWith(t, "conv-1", f)
	send(call("boom", "todo.add", `{}`))
	select {
	case <-f.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("Ready never ran for the panicking call")
	}
	if strings.Contains(out.String(), `"id":"boom"`) {
		t.Fatal("the panic error was written before the slot was taken again")
	}
	close(f.hold)
	eventually(t, "the panic error", func() bool { return strings.Contains(out.String(), "panicked") })
	stop()
	if _, _, ends := f.counts(); ends != 1 {
		t.Fatalf("ends = %d, want 1", ends)
	}
}

func TestTurnCallsClientCancelEndsTheSlotWait(t *testing.T) {
	f := &fakeTurnCalls{hold: make(chan struct{}), waiting: make(chan string, 4), ctxDone: make(chan struct{})}
	send, _, stop := serveWith(t, "conv-1", f)
	send(call("held", "runtime.read", `{}`))
	select {
	case <-f.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("Ready never ran")
	}
	// The HTTP layer translates a closed request into this notification.
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"held","reason":"HTTP request closed"}}`)
	select {
	case <-f.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancel did not reach the slot wait's context")
	}
	stop()
}

func TestTurnCallsCarryTheProcessGenerationTheTokenBound(t *testing.T) {
	f := &fakeTurnCalls{}
	send, _, stop := serveWithGen(t, "conv-1", 7, f)
	send(call("a", "runtime.read", `{}`), call("b", "call", `{"tool":"runtime.read","arguments":{"session_key":"x"}}`))
	stop()
	if len(f.gens) != 2 || f.gens[0] != 7 || f.gens[1] != 7 {
		t.Fatalf("generations = %v, want the bound 7 for both", f.gens)
	}
}

// A client that abandons a request whose handler is still running counts the
// turn again at the cancellation, before the handler reaches Ready.
func TestTurnCallsCancelCountsTheTurnBeforeTheHandlerReachesReady(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	testPanicHook = func(name string) {
		if name == "todo.add" {
			close(entered)
			<-release
		}
	}
	t.Cleanup(func() { testPanicHook = nil })
	f := &fakeTurnCalls{}
	send, _, stop := serveWith(t, "conv-1", f)
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	send(call("slow", "todo.add", `{}`))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not start")
	}
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"slow","reason":"HTTP request closed"}}`)
	eventually(t, "the cancellation reaching the turn accounting", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.cancels == 1
	})
	if _, ready, ends := f.counts(); ready != 0 || ends != 0 {
		t.Fatalf("the handler was still running: ready/ends = %d/%d", ready, ends)
	}
	close(release)
	released = true
	stop()
	if _, _, ends := f.counts(); ends != 1 {
		t.Fatalf("ends = %d, want 1", ends)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
