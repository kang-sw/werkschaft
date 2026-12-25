package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// recycleAdmission is a fake runner-side admission boundary: active admits
// (counting each admission and release), parked refuses every conversation.
type recycleAdmission struct {
	active   atomic.Bool
	admitted atomic.Int32
	released atomic.Int32
}

func (a *recycleAdmission) binding() *WorkerMCPBinding {
	return &WorkerMCPBinding{Admit: func(string) func() {
		if !a.active.Load() {
			return nil
		}
		a.admitted.Add(1)
		var once sync.Once
		return func() { once.Do(func() { a.released.Add(1) }) }
	}}
}

func recycleHTTPSession(t *testing.T, d *Daemon, token string) *httpMCPSession {
	t.Helper()
	d.httpMu.Lock()
	defer d.httpMu.Unlock()
	s := d.httpSessions[token]
	if s == nil {
		t.Fatalf("no cached HTTP session for token %q", token)
	}
	return s
}

// TestWorkerMCPRecycleAdmitHTTPWorkerMCPTupleTable pins the ingress tuple
// rule: when either hello is bound, both must name the identical binding
// pointer and the same non-empty conversation; nil/nil keeps legacy admits.
func TestWorkerMCPRecycleAdmitHTTPWorkerMCPTupleTable(t *testing.T) {
	t.Parallel()
	a := &recycleAdmission{}
	a.active.Store(true)
	b1 := a.binding()
	b2 := a.binding()
	sess := func(b *WorkerMCPBinding, conv string) *httpMCPSession {
		return &httpMCPSession{hello: ProxyHello{WorkerMCP: b, Conversation: conv}}
	}
	hello := func(b *WorkerMCPBinding, conv string) ProxyHello {
		return ProxyHello{WorkerMCP: b, Conversation: conv}
	}
	for _, tc := range []struct {
		name     string
		hello    ProxyHello
		session  *httpMCPSession
		admitted bool
	}{
		{"nil nil admits legacy", hello(nil, ""), sess(nil, ""), true},
		{"nil session nil binding admits", hello(nil, ""), nil, true},
		{"stable pointer same conversation", hello(b1, "c1"), sess(b1, "c1"), true},
		{"resolved missing beside cached refuses", hello(nil, "c1"), sess(b1, "c1"), false},
		{"cached missing beside resolved refuses", hello(b1, "c1"), sess(nil, ""), false},
		{"different binding pointer refuses", hello(b2, "c1"), sess(b1, "c1"), false},
		{"conversation mismatch refuses", hello(b1, "c2"), sess(b1, "c1"), false},
		{"empty resolved conversation refuses", hello(b1, ""), sess(b1, "c1"), false},
		{"empty both conversations refuses when bound", hello(b1, ""), sess(b1, ""), false},
		{"bound without a session refuses", hello(b1, "c1"), nil, false},
		{"binding without Admit refuses", hello(&WorkerMCPBinding{}, "c1"), sess(&WorkerMCPBinding{}, "c1"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release, admitted := admitHTTPWorkerMCP(tc.hello, tc.session)
			if admitted != tc.admitted {
				t.Fatalf("admitted = %v, want %v", admitted, tc.admitted)
			}
			if admitted && release == nil {
				t.Fatal("admitted with a nil release")
			}
			if !admitted && release != nil {
				t.Fatal("refused with a non-nil release")
			}
			if release != nil {
				release()
			}
		})
	}
	// A parked boundary refuses even the perfect tuple; activation reopens.
	a.active.Store(false)
	if _, admitted := admitHTTPWorkerMCP(hello(b1, "c1"), sess(b1, "c1")); admitted {
		t.Fatal("parked binding admitted")
	}
	// Mismatched pointers never consult the other binding's Admit.
	if a.admitted.Load() == 0 {
		t.Fatal("no admission was counted for the matching rows")
	}
}

// TestWorkerMCPRecycleBindingNotSerialized proves the runtime binding and
// its conversation never enter the wire hello.
func TestWorkerMCPRecycleBindingNotSerialized(t *testing.T) {
	t.Parallel()
	a := &recycleAdmission{}
	hello := httpTestHello("agy")
	hello.Conversation = "conv-wire-secret"
	hello.WorkerMCP = a.binding()
	raw, err := json.Marshal(hello)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "conv-wire-secret") || strings.Contains(string(raw), "WorkerMCP") || strings.Contains(string(raw), "Conversation") {
		t.Fatalf("binding leaked into wire hello: %s", raw)
	}
}

// TestWorkerMCPRecycleCachedSessionIngressAndHousekeeping drives the real
// HTTP route: one stable cached session per token, parked/mismatched
// tool calls refused before queueing, housekeeping live while parked, and
// a queued (held) call that survives parking until its client cancels.
func TestWorkerMCPRecycleCachedSessionIngressAndHousekeeping(t *testing.T) {
	t.Parallel()
	d, h, agents := startHTTPProxyDaemon(t)
	const token = "tok-recycle"
	adm := &recycleAdmission{}
	adm.active.Store(true)
	b1 := adm.binding()
	b2Adm := &recycleAdmission{}
	b2Adm.active.Store(true)
	b2 := b2Adm.binding()

	hello := httpTestHello("agy")
	hello.WorkerMCP, hello.Conversation = b1, "conv-1"
	agents.issue(token, hello)
	if status, body, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, initializeBody); status != http.StatusOK {
		t.Fatalf("initialize = %d %s", status, body)
	}
	if status, body, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("initialized notification = %d %s", status, body)
	}
	cached := recycleHTTPSession(t, d, token)
	rpc := h.session(t, 0)
	call := func(id int, name string) (int, string) {
		body := `{"jsonrpc":"2.0","id":` + jsonNumber(int64(id)) + `,"method":"tools/call","params":{"name":"` + name + `","arguments":{}}}`
		status, raw, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, body)
		return status, raw
	}
	queuedLines := func() int { return len(rpc.lines()) }

	if status, body := call(2, "echo"); status != http.StatusOK || decodeReply(t, body).Result.Method != "tools/call" {
		t.Fatalf("active tools/call = %d %s", status, body)
	}
	if h.count() != 1 || recycleHTTPSession(t, d, token) != cached {
		t.Fatal("active call did not reuse the one cached session")
	}

	// A freshly resolved hello naming a different binding pointer, another
	// conversation, or no binding refuses at ingress and never queues,
	// while the cached session stays the same object.
	for i, mutate := range []func(*ProxyHello){
		func(x *ProxyHello) { x.WorkerMCP = b2 },
		func(x *ProxyHello) { x.Conversation = "conv-2" },
		func(x *ProxyHello) { x.WorkerMCP = nil },
	} {
		changed := hello
		mutate(&changed)
		agents.issue(token, changed)
		before := queuedLines()
		status, body := call(10+i, "echo")
		if status != http.StatusOK || decodeReply(t, body).Error == nil || !strings.Contains(decodeReply(t, body).Error.Message, "session parked") {
			t.Fatalf("mismatch row %d tools/call = %d %s, want parked refusal", i, status, body)
		}
		if queuedLines() != before {
			t.Fatalf("mismatch row %d queued work behind a refused call: %q", i, rpc.lines())
		}
		if recycleHTTPSession(t, d, token) != cached {
			t.Fatalf("mismatch row %d replaced the cached session", i)
		}
	}
	if b2Adm.admitted.Load() != 0 {
		t.Fatal("the mismatched binding's Admit was consulted")
	}
	agents.issue(token, hello)

	// Parked: tool calls refuse before queueing; every housekeeping method
	// keeps the same session alive.
	adm.active.Store(false)
	before := queuedLines()
	if status, body := call(20, "echo"); status != http.StatusOK || !strings.Contains(body, "session parked") {
		t.Fatalf("parked tools/call = %d %s", status, body)
	}
	// An id-less tools/call delivery takes the notification path in other
	// servers; the ingress gate must refuse it before queueing too.
	if status, body, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"echo","arguments":{}}}`); status != http.StatusOK || !strings.Contains(body, "session parked") {
		t.Fatalf("parked id-less tools/call = %d %s", status, body)
	}
	if queuedLines() != before {
		t.Fatalf("parked calls queued behind the gate: %q", rpc.lines())
	}
	for i, method := range []string{"tools/list", "ping"} {
		body := `{"jsonrpc":"2.0","id":` + jsonNumber(int64(30+i)) + `,"method":"` + method + `","params":{}}`
		if status, raw, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, body); status != http.StatusOK || decodeReply(t, raw).Result.Method != method {
			t.Fatalf("parked housekeeping %s = %d %s", method, status, raw)
		}
	}
	if status, _, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("parked notification = %d, want 202", status)
	}
	if status, body, _ := mcpPost(t, context.Background(), d, http.MethodPost, token, initializeBody); status != http.StatusOK {
		t.Fatalf("parked re-initialize = %d %s", status, body)
	}
	if h.count() != 1 || recycleHTTPSession(t, d, token) != cached {
		t.Fatal("housekeeping while parked replaced the cached session")
	}

	// Queued barrier: a held call admitted while active stays queued across
	// the park transition; new calls refuse; cancelling the held request
	// delivers notifications/cancelled and its ingress release happens once.
	adm.active.Store(true)
	heldCtx, cancelHeld := context.WithCancel(context.Background())
	heldDone := make(chan struct{})
	go func() {
		defer close(heldDone)
		url := "http://127.0.0.1:" + jsonNumber(int64(d.Endpoint().Port)) + ProxyHTTPPath
		req, err := http.NewRequestWithContext(heldCtx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"hold","arguments":{}}}`))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	wstestutil.Wait(t, "held call queued in session", func() (bool, string) {
		for _, line := range rpc.lines() {
			if strings.Contains(line, `"id":40`) {
				return true, ""
			}
		}
		return false, strings.Join(rpc.lines(), "\n")
	})
	adm.active.Store(false)
	before = queuedLines()
	if status, body := call(41, "echo"); status != http.StatusOK || !strings.Contains(body, "session parked") {
		t.Fatalf("call behind a held queued call = %d %s", status, body)
	}
	if queuedLines() != before {
		t.Fatalf("late call queued while a held call was in flight: %q", rpc.lines())
	}
	cancelHeld()
	wstestutil.WaitSignal(t, "held HTTP request returned after cancellation", heldDone)
	wstestutil.Wait(t, "cancellation notification reached session", func() (bool, string) {
		for _, line := range rpc.lines() {
			if strings.Contains(line, "notifications/cancelled") {
				return true, ""
			}
		}
		return false, strings.Join(rpc.lines(), "\n")
	})
	// Still parked for fresh calls; activation on the same session reopens.
	if _, body := call(42, "echo"); !strings.Contains(body, "session parked") {
		t.Fatalf("post-cancellation parked call = %s", body)
	}
	adm.active.Store(true)
	if status, body := call(43, "echo"); status != http.StatusOK || decodeReply(t, body).Result.Method != "tools/call" {
		t.Fatalf("reactivated tools/call = %d %s", status, body)
	}
	if h.count() != 1 || recycleHTTPSession(t, d, token) != cached {
		t.Fatal("park/cancel/reactivate replaced the cached session")
	}
	if adm.admitted.Load() != adm.released.Load() {
		t.Fatalf("admitted %d releases %d, want balanced", adm.admitted.Load(), adm.released.Load())
	}
}
