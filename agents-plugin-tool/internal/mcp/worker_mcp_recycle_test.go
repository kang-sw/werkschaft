package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// recycleWorkerBinding is a fake runner entry: admission and the current
// forwarding credential flip atomically, like a parked/reactivated entry.
type recycleWorkerBinding struct {
	active   atomic.Bool
	dead     atomic.Bool
	credsOK  atomic.Bool
	token    atomic.Value // string
	endpoint string
	credConv atomic.Value // last conversation Credentials was asked for
}

func (b *recycleWorkerBinding) binding() *wsdashboard.WorkerMCPBinding {
	return &wsdashboard.WorkerMCPBinding{
		Admit: func(conv string) func() {
			if b.dead.Load() || !b.active.Load() || conv != "conv-1" {
				return nil
			}
			return func() {}
		},
		Credentials: func(conv string) (string, string, bool) {
			b.credConv.Store(conv)
			if b.dead.Load() || !b.active.Load() || !b.credsOK.Load() || conv != "conv-1" {
				return "", "", false
			}
			token, _ := b.token.Load().(string)
			return token, b.endpoint, token != ""
		},
	}
}

func (b *recycleWorkerBinding) setToken(token string) { b.token.Store(token) }

// recycleForwardDaemon records every forwarded call's Authorization header.
type recycleForwardDaemon struct {
	mu   sync.Mutex
	auth []string
	srv  *httptest.Server
}

func newRecycleForwardDaemon(t *testing.T) *recycleForwardDaemon {
	t.Helper()
	d := &recycleForwardDaemon{}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.auth = append(d.auth, r.Header.Get("Authorization"))
		d.mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/by-token/list") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"conversations": []any{}})
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *recycleForwardDaemon) hits() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.auth...)
}

type recycleServer struct {
	t         *testing.T
	server    *Server
	binding   *recycleWorkerBinding
	fw        *FileWriteSession
	record    atomic.Int32
	recordFn  atomic.Value // func(context.Context, FileWriteCall) error
	key       string
	authority atomic.Value // wsfs.Authority
	grantOn   atomic.Bool
	outside   string
	daemon    *recycleForwardDaemon
}

func newRecycleServer(t *testing.T) *recycleServer {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	daemon := newRecycleForwardDaemon(t)
	b := &recycleWorkerBinding{endpoint: daemon.srv.URL}
	b.active.Store(true)
	b.credsOK.Store(true)
	b.setToken("cap-1")
	rs := &recycleServer{t: t, binding: b, daemon: daemon, outside: wstestutil.CanonicalTempDir(t)}
	rs.authority.Store(wsfs.AuthorityWorkdirWrite)
	rs.fw = &FileWriteSession{
		Root:          root,
		Authority:     wsfs.AuthorityWorkdirWrite,
		LiveAuthority: true,
		CurrentAuthority: func() wsfs.Authority {
			level, _ := rs.authority.Load().(wsfs.Authority)
			return level
		},
		Record: func(ctx context.Context, call FileWriteCall) error {
			if fn, _ := rs.recordFn.Load().(func(context.Context, FileWriteCall) error); fn != nil {
				return fn(ctx, call)
			}
			rs.record.Add(1)
			return nil
		},
		Grants: func() wsfs.CapabilityGrants {
			if rs.grantOn.Load() {
				return wsfs.CapabilityGrants{WriteRoots: []string{rs.outside}}
			}
			return wsfs.CapabilityGrants{}
		},
	}
	// The hello-env snapshot carries a stale credential on purpose: a bound
	// worker must never fall back to it (b0a80a72).
	rs.server = NewServerWithOptions(ServerOptions{
		Root: root, Version: "test",
		Env:          []string{wsagent.EnvPiToken + "=env-stale-token", wsagent.EnvPiEndpoint + "=" + daemon.srv.URL},
		Conversation: "conv-1",
		ExecCutover:  wsagent.BackendWerk,
		FileWrites:   rs.fw,
		WorkerMCP:    b.binding(),
	})
	key, err := rs.server.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatalf("mint session key: %v", err)
	}
	rs.key = key
	t.Cleanup(func() { rs.server.Close() })
	return rs
}

func (rs *recycleServer) root() string { return rs.fw.Root }

func (rs *recycleServer) write(name string) (string, bool) {
	return rawCorrelatedToolCall(rs.t, rs.server, "fs.write", "recycle-"+name, map[string]any{
		"path": filepath.Join(rs.root(), name), "content": "x",
	})
}

// TestWorkerMCPRecycleDispatchGuardAndCredentialRotation drives one cached
// server through active -> credential rotation -> live authority/grant
// changes -> parked -> terminal, proving the dispatch guard refuses local
// and forwarded work with zero side effects while parked.
func TestWorkerMCPRecycleDispatchGuardAndCredentialRotation(t *testing.T) {
	t.Parallel()
	rs := newRecycleServer(t)
	s := rs.server

	piList := func() string {
		return callToolOnce(t, s, 7, "pi.list", map[string]any{"session_key": rs.key})
	}

	// Active: local fs.write lands and records; forwarding uses cap-1.
	if text, failed := rs.write("active.txt"); failed {
		t.Fatalf("active fs.write failed: %s", text)
	}
	if rs.record.Load() != 1 {
		t.Fatalf("record = %d, want 1", rs.record.Load())
	}

	// Rotation on the same cached server: per-call credentials pick cap-2.
	rs.binding.setToken("cap-2")
	if raw := piList(); toolIsError(t, raw) {
		t.Fatalf("active pi.list failed: %s", raw)
	}
	if conv, _ := rs.binding.credConv.Load().(string); conv != "conv-1" {
		t.Fatalf("Credentials asked for conversation %q, want conv-1", conv)
	}
	if hits := rs.daemon.hits(); len(hits) < 1 || hits[len(hits)-1] != "Bearer cap-2" {
		t.Fatalf("forwarded Authorization after rotation = %v, want last Bearer cap-2", hits)
	}

	// Live authority narrowing takes effect on the same server, then widens.
	rs.authority.Store(wsfs.AuthorityReadOnly)
	if text, failed := rs.write("narrowed.txt"); !failed {
		t.Fatalf("narrowed fs.write succeeded: %s", text)
	}
	if _, err := os.Stat(filepath.Join(rs.root(), "narrowed.txt")); !os.IsNotExist(err) {
		t.Fatal("narrowed fs.write left a file behind")
	}
	rs.authority.Store(wsfs.AuthorityWorkdirWrite)
	if text, failed := rs.write("widened.txt"); failed {
		t.Fatalf("re-widened fs.write failed: %s", text)
	}

	// Live file-grant closure: outside write denied, granted, revoked.
	outside := filepath.Join(rs.outside, "granted.txt")
	outsideWrite := func() (string, bool) {
		return rawCorrelatedToolCall(t, s, "fs.write", "recycle-outside", map[string]any{"path": outside, "content": "x"})
	}
	if _, failed := outsideWrite(); !failed {
		t.Fatal("ungranted outside fs.write succeeded")
	}
	rs.grantOn.Store(true)
	if text, failed := outsideWrite(); failed {
		t.Fatalf("granted outside fs.write failed: %s", text)
	}
	rs.grantOn.Store(false)
	if _, failed := outsideWrite(); !failed {
		t.Fatal("revoked outside fs.write succeeded")
	}

	recordBefore := rs.record.Load()
	hitsBefore := len(rs.daemon.hits())
	// Park: every local and forwarded tool class refuses at the dispatch
	// guard before any handler side effect.
	rs.binding.active.Store(false)
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "recycle-parked", map[string]any{"path": filepath.Join(rs.root(), "parked.txt"), "content": "x"}); !failed || !strings.Contains(text, "session parked") {
		t.Fatalf("parked fs.write = %v %s, want parked refusal", failed, text)
	}
	if rs.record.Load() != recordBefore {
		t.Fatalf("parked fs.write recorded (record %d -> %d)", recordBefore, rs.record.Load())
	}
	if _, err := os.Stat(filepath.Join(rs.root(), "parked.txt")); !os.IsNotExist(err) {
		t.Fatal("parked fs.write left a file behind")
	}
	for _, tool := range []string{"pi.list", "git.status", "tickets.query", "exec.run"} {
		args := map[string]any{}
		if tool == "exec.run" {
			args["exe"] = "true"
		}
		raw := callToolOnce(t, s, 8, tool, args)
		if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
			t.Fatalf("parked %s = %s, want parked refusal", tool, raw)
		}
	}
	if got := len(rs.daemon.hits()); got != hitsBefore {
		t.Fatalf("parked forwarding hits %d -> %d, want zero new hits", hitsBefore, got)
	}

	// Terminal: even a would-be reactivation cannot reopen dispatch.
	rs.binding.dead.Store(true)
	rs.binding.active.Store(true)
	if raw := piList(); !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
		t.Fatalf("terminal pi.list = %s, want parked refusal", raw)
	}
	// Credential failure while admitted fails closed with no env fallback:
	// the daemon must never see the stale hello-env token.
	rs.binding.dead.Store(false)
	rs.binding.credsOK.Store(false)
	hitsBefore = len(rs.daemon.hits())
	if raw := piList(); !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "credentials unavailable") {
		t.Fatalf("credentialless pi.list = %s, want credentials-unavailable refusal", raw)
	}
	if got := rs.daemon.hits(); len(got) != hitsBefore {
		t.Fatalf("credentialless pi.list reached the daemon (%v); env snapshot must never be presented", got)
	}
	rs.binding.credsOK.Store(true)
	if raw := piList(); toolIsError(t, raw) {
		t.Fatalf("restored pi.list failed: %s", raw)
	}
	if hits := rs.daemon.hits(); len(hits) == 0 || hits[len(hits)-1] != "Bearer cap-2" {
		t.Fatalf("restored pi.list Authorization = %v, want last Bearer cap-2", hits)
	}
	for _, auth := range rs.daemon.hits() {
		if auth == "Bearer env-stale-token" {
			t.Fatal("stale hello-env credential was presented to the daemon")
		}
	}
}

// TestWorkerMCPRecycleQueuedCallCancellationBarrier holds a call inside its
// handler (the fs.write recorder), parks, proves fresh calls refuse, then
// cancels the held call's context and proves it aborts without recording a
// second time or reopening admission.
func TestWorkerMCPRecycleQueuedCallCancellationBarrier(t *testing.T) {
	t.Parallel()
	rs := newRecycleServer(t)
	s := rs.server
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	rs.recordFn.Store(func(ctx context.Context, _ FileWriteCall) error {
		rs.record.Add(1)
		enterOnce.Do(func() { close(entered) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		select {
		case <-release:
		default:
			close(release)
		}
	})
	done := make(chan string, 1)
	go func() {
		resp := s.callTool(ctx, request{ID: json.RawMessage("31"), Method: "tools/call", Params: json.RawMessage(`{"name":"fs.write","arguments":{"path":` + strconvQuote(filepath.Join(rs.root(), "held.txt")) + `,"content":"x"},"_meta":{"ws/modelToolCallID":"held-1"}}`)})
		raw, _ := json.Marshal(resp)
		done <- string(raw)
	}()
	wstestutil.WaitSignal(t, "held fs.write reached its recorder", entered)

	rs.binding.active.Store(false)
	if raw := callToolOnce(t, s, 32, "runtime.read", map[string]any{}); !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
		t.Fatalf("fresh call while held+parked = %s, want parked refusal", raw)
	}
	cancel()
	var rawOut string
	wstestutil.Wait(t, "held call returned after cancellation", func() (bool, string) {
		select {
		case rawOut = <-done:
			return true, ""
		default:
			return false, "still held"
		}
	})
	if !toolIsError(t, rawOut) {
		t.Fatalf("cancelled held call = %s, want error", rawOut)
	}
	if rs.record.Load() != 1 {
		t.Fatalf("record = %d, want exactly the held call", rs.record.Load())
	}
	if raw := callToolOnce(t, s, 33, "runtime.read", map[string]any{}); !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
		t.Fatalf("post-cancellation call = %s, want still parked", raw)
	}
}

// TestWorkerMCPRecycleNestedAdmissionMarker (b0a80a72): a nested ws/do or
// ws/call re-entry rides the outer admission only with this server's exact
// marker; without it (or with a wrong binding/conversation) it admits
// fresh and therefore refuses while parked.
func TestWorkerMCPRecycleNestedAdmissionMarker(t *testing.T) {
	t.Parallel()
	rs := newRecycleServer(t)
	s := rs.server
	binding := s.workerMCP
	params := json.RawMessage(`{"name":"runtime.read","arguments":{}}`)
	call := func(ctx context.Context) string {
		resp := s.callToolInternal(ctx, request{ID: json.RawMessage("41"), Method: "tools/call", Params: params}, dispatchOptions{})
		raw, _ := json.Marshal(resp)
		return string(raw)
	}
	marker := func(b *wsdashboard.WorkerMCPBinding, conv string) context.Context {
		return context.WithValue(context.Background(), workerMCPAdmissionKey{}, &workerMCPAdmission{server: s, binding: b, conversation: conv})
	}
	rs.binding.active.Store(false)
	if raw := call(marker(binding, "conv-1")); toolIsError(t, raw) {
		t.Fatalf("nested call riding outer admission refused: %s", raw)
	}
	for name, ctx := range map[string]context.Context{
		"no marker":          context.Background(),
		"wrong conversation": marker(binding, "conv-2"),
		"wrong binding":      marker(&wsdashboard.WorkerMCPBinding{}, "conv-1"),
	} {
		if raw := call(ctx); !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
			t.Fatalf("%s nested call = %s, want parked refusal", name, raw)
		}
	}
}

// TestWorkerMCPRecycleMissingBindingFieldsFailClosed: a bound server whose
// binding cannot admit (nil Admit, empty conversation, nil release) refuses
// every dispatch.
func TestWorkerMCPRecycleMissingBindingFieldsFailClosed(t *testing.T) {
	t.Parallel()
	root := wstestutil.CanonicalTempDir(t)
	opts := ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "conv-1"}
	cases := map[string]*wsdashboard.WorkerMCPBinding{
		"nil Admit":         {},
		"nil release Admit": {Admit: func(string) func() { return nil }},
	}
	for name, binding := range cases {
		o := opts
		o.WorkerMCP = binding
		s := NewServerWithOptions(o)
		raw := callToolOnce(t, s, 5, "runtime.read", map[string]any{})
		s.Close()
		if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
			t.Fatalf("%s: runtime.read = %s, want parked refusal", name, raw)
		}
	}
	o := opts
	o.Conversation = ""
	o.WorkerMCP = (&recycleWorkerBinding{}).binding()
	s := NewServerWithOptions(o)
	raw := callToolOnce(t, s, 5, "runtime.read", map[string]any{})
	s.Close()
	if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "session parked") {
		t.Fatalf("empty conversation: runtime.read = %s, want parked refusal", raw)
	}
}
