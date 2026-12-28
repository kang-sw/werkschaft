package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests run ws/curl over the real agent runner and an isolated daemon's
// real HTTP transport, through MCP dispatch and Code Mode. Only the harness
// process, the runner's timers and the servers it talks to are scripted.

const (
	curlE2EDirect = "direct"
	curlE2EDo     = "do"

	curlE2EWatchTick = time.Second     // the runner's revocation check
	curlE2ERetention = 5 * time.Minute // the runner's result lifetime
)

// curlE2EClock hands out timers that end only when a test fires them.
type curlE2EClock struct {
	mu     sync.Mutex
	timers []*curlE2ETimer
}

type curlE2ETimer struct {
	d time.Duration
	c chan time.Time
}

func (c *curlE2EClock) timer(d time.Duration) (<-chan time.Time, func()) {
	timer := &curlE2ETimer{d: d, c: make(chan time.Time, 1)}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, timer)
	return timer.c, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.timers = slices.DeleteFunc(c.timers, func(t *curlE2ETimer) bool { return t == timer })
	}
}

// fire ends every pending timer of duration d, once there is one.
func (c *curlE2EClock) fire(t *testing.T, d time.Duration) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("a pending %s timer", d), func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		fired := false
		c.timers = slices.DeleteFunc(c.timers, func(timer *curlE2ETimer) bool {
			if timer.d != d {
				return false
			}
			timer.c <- time.Now()
			fired = true
			return true
		})
		return fired, fmt.Sprintf("%d timers pending", len(c.timers))
	})
}

// curlE2EUpstream is the HTTP server the requests reach. /hold and /stream
// answer only after release or once the client leaves.
type curlE2EUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	hits     map[string]int
	auth     map[string]string
	last     map[string]curlE2EReceived
	arrived  chan string
	left     chan string
	releases chan struct{}
	token    string // newly issued in every response body and header
	big      string
}

// curlE2EReceived is one request as the server read it.
type curlE2EReceived struct {
	method   string
	header   http.Header
	length   int64
	encoding []string
	body     []byte
}

func newCurlE2EUpstream(t *testing.T) *curlE2EUpstream {
	t.Helper()
	u := &curlE2EUpstream{
		hits: map[string]int{}, auth: map[string]string{}, last: map[string]curlE2EReceived{},
		arrived: make(chan string, 32), left: make(chan string, 32), releases: make(chan struct{}, 32),
		token: curlSyntheticSlot(t, "issued"), big: strings.Repeat("0123456789abcdef\n", 4<<10),
	}
	u.Server = httptest.NewServer(http.HandlerFunc(u.serve))
	t.Cleanup(func() {
		u.CloseClientConnections()
		u.Close()
	})
	return u
}

func (u *curlE2EUpstream) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.hits[r.URL.Path]++
	u.auth[r.URL.Path] = r.Header.Get("Authorization")
	u.last[r.URL.Path] = curlE2EReceived{r.Method, r.Header.Clone(), r.ContentLength, r.TransferEncoding, body}
	u.mu.Unlock()
	w.Header().Set("X-Reply-Mark", u.token)
	wait := func() bool {
		u.arrived <- r.URL.Path
		select {
		case <-u.releases:
			return true
		case <-r.Context().Done():
			u.left <- r.URL.Path
			return false
		}
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/hold"):
		if !wait() {
			return
		}
		w.WriteHeader(http.StatusCreated)
	case strings.HasPrefix(r.URL.Path, "/stream"):
		_, _ = io.WriteString(w, "partial download ")
		w.(http.Flusher).Flush()
		if !wait() {
			return
		}
	case r.URL.Path == "/error":
		w.WriteHeader(http.StatusInternalServerError)
	case r.URL.Path == "/big":
		_, _ = io.WriteString(w, u.big)
	}
	_, _ = io.WriteString(w, u.body())
}

func (u *curlE2EUpstream) body() string { return `{"access_token":"` + u.token + `"}` }

func (u *curlE2EUpstream) count(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[path]
}

// received returns the last request that reached path.
func (u *curlE2EUpstream) received(path string) curlE2EReceived {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last[path]
}

func (u *curlE2EUpstream) total() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, hits := range u.hits {
		n += hits
	}
	return n
}

func (u *curlE2EUpstream) wait(t *testing.T, what string, ch <-chan string, path string) {
	t.Helper()
	if got := receiveMCPResearch(t, what, ch); got != path {
		t.Fatalf("%s: %s, want %s", what, got, path)
	}
}

type curlE2EAudit struct {
	mu   sync.Mutex
	rows []wsaudit.Envelope
}

func (a *curlE2EAudit) append(_ context.Context, ev wsaudit.Envelope) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rows = append(a.rows, ev)
	return nil
}

func (a *curlE2EAudit) all() []wsaudit.Envelope {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.rows)
}

// curl returns the rows of ws/curl requests themselves.
func (a *curlE2EAudit) curl() []wsaudit.Envelope {
	return slices.DeleteFunc(a.all(), func(ev wsaudit.Envelope) bool { return ev.Subkind != curlTool })
}

// pair returns the request's two rows and requires that there are just two.
func (a *curlE2EAudit) pair(t *testing.T, id string) (call, result wsaudit.Envelope) {
	t.Helper()
	var rows []wsaudit.Envelope
	for _, ev := range a.curl() {
		if ev.Meta["curl_job_id"] == id {
			rows = append(rows, ev)
		}
	}
	if len(rows) != 2 || rows[0].Kind != wsaudit.KindToolCall || rows[1].Kind != wsaudit.KindToolResult {
		t.Fatalf("job %s has audit rows %+v, want one call and one result", id, rows)
	}
	return rows[0], rows[1]
}

type curlE2EFixture struct {
	root, dir string
	runner    *wsagent.Runner
	daemon    *wsdashboard.Daemon
	creds     *wscred.Store // the daemon's account keys
	backend   *mcpResearchBackend
	clock     *curlE2EClock
	upstream  *curlE2EUpstream
	audit     *curlE2EAudit
}

func newCurlE2EFixture(t *testing.T, stage ...func(*wshttpauth.Store)) *curlE2EFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	root := t.TempDir()
	initGit(t, root)
	root = canonicalRootForTest(t, root)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	if len(stage) > 0 {
		authDir := filepath.Join(dir, "auth")
		if err := os.MkdirAll(authDir, 0o700); err != nil {
			t.Fatal(err)
		}
		keyring, _ := wssecret.OpenWithProtector(authDir, wssecret.SaltOnlyProtector())
		store := wshttpauth.NewWithKeyring(authDir, 1, nil, keyring)
		for _, fn := range stage {
			fn(store)
		}
	}
	f := &curlE2EFixture{
		root: root, dir: dir, clock: &curlE2EClock{}, audit: &curlE2EAudit{}, upstream: newCurlE2EUpstream(t),
		backend: &mcpResearchBackend{started: make(chan mcpResearchStart, 32)},
	}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = executeLeadBackend{f.backend}
	keys, home := NewAgentKeyStore(), t.TempDir()
	f.creds = wscred.NewStore(filepath.Join(home, "credentials.json"))
	f.runner = wsagent.NewRunner(wsagent.Options{
		Dir: dir, ExplicitHome: home, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{}, Mail: NewLeadMailbox(dir),
		Backends:  map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		Config:    wsconfig.Options{RepoRoot: root},
		TierRoles: PackagedTierRoles, Timer: f.clock.timer, ChildMail: PostChildMail,
		SlotAuthPreflight: func(string, string) error { return nil },
		WSMCP:             func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
	})
	f.daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: home, Agents: f.runner, ScratchCapture: true, PollInterval: time.Hour,
		Credentials: f.creds})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.daemon.Close)
	ctx, _ := wstestutil.WaitContext(t)
	if err := f.runner.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

// owner calls one of the isolated daemon's owner routes and returns its body.
func (f *curlE2EFixture) owner(t *testing.T, method, route string, body, out any) string {
	t.Helper()
	var payload io.Reader
	if body != nil {
		payload = strings.NewReader(curlE2EJSON(t, body))
	}
	req := httptest.NewRequest(method, "http://127.0.0.1/api/http-auth/"+route, payload)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1")
	req.AddCookie(dashboardCookieForTest(t, f.daemon))
	rec := httptest.NewRecorder()
	f.daemon.Handler().ServeHTTP(rec, req)
	text := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", route, rec.Code, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s: %v: %s", route, err, text)
		}
	}
	return text
}

func (f *curlE2EFixture) nonce(t *testing.T, route string, body any) string {
	t.Helper()
	var out struct{ Nonce string }
	f.owner(t, http.MethodPost, route, body, &out)
	return out.Nonce
}

// storeAccountKey stores a synthetic OpenRouter account key.
func (f *curlE2EFixture) storeAccountKey(t *testing.T) {
	t.Helper()
	if _, err := f.creds.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter,
		APIKey: wscred.NewSecret(curlSyntheticSlot(t, "account"))}); err != nil {
		t.Fatal(err)
	}
}

// linkOpenRouter links a slot to the account key, as the owner does in
// Settings. Nothing may be sent with it: its host is public.
func (f *curlE2EFixture) linkOpenRouter(t *testing.T) wshttpauth.Slot {
	t.Helper()
	f.storeAccountKey(t)
	var out struct {
		Slot struct {
			wshttpauth.Slot
			LinkedProvider string `json:"linked_provider"`
		}
	}
	f.owner(t, http.MethodPost, "save", map[string]any{
		"nonce": f.nonce(t, "registrations", map[string]any{}), "linked_provider": wshttpauth.ProviderOpenRouter,
		"profile": wshttpauth.Slot{Name: "openrouter", Alias: "openrouter", TargetURL: "https://openrouter.ai/",
			Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Bearer},
	}, &out)
	if !strings.HasPrefix(out.Slot.ID, "slt_") || out.Slot.LinkedProvider != wshttpauth.ProviderOpenRouter {
		t.Fatalf("linked slot: %+v", out.Slot)
	}
	return out.Slot.Slot
}

// curlE2EOpenRouterForms returns one request by the alias and by the real host.
func curlE2EOpenRouterForms() []map[string]any {
	return []map[string]any{
		{"domain": "openrouter", "path": "/api/v1/models"},
		{"url": "https://openrouter.ai/api/v1/models"},
	}
}

// curlE2EConn is one conversation's MCP connection.
type curlE2EConn struct {
	f       *curlE2EFixture
	s       *Server
	id, key string
	files   *wsfs.FileWriteSession
	proc    *mcpResearchProcess
}

// serve builds the connection the daemon gives a resolved hello.
func (f *curlE2EFixture) serve(t *testing.T, h wsdashboard.ProxyHello) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: h.Harness, Env: append(os.Environ(), EnvFromMap(h.Env)...),
		Conversation: h.Conversation, FileWrites: h.FileWrites, WorkerMCP: h.WorkerMCP, ExecCutover: h.ExecCutover,
		NativeReadsRemoved: h.NativeReadsRemoved, ApprovalStrategy: h.ApprovalStrategy, WorkflowMode: h.WorkflowMode,
		CallerBinding: f.runner, RecordReader: f.runner, AgentBackends: f.runner, Live: f.daemon,
		CurlHost: f.daemon, CurlAccessReader: f.runner, AuditSink: wsaudit.SinkFunc(f.audit.append),
	})
	t.Cleanup(s.Close)
	return s
}

// connect resolves the launched process's own token, as its HTTP MCP does,
// and settles its first turn.
func (f *curlE2EFixture) connect(t *testing.T, id string) *curlE2EConn {
	t.Helper()
	start := receiveMCPResearch(t, "harness process start", f.backend.started)
	session := start.spec.MCPSession
	if session == nil || session.Token == "" {
		t.Fatalf("conversation %s started without an MCP token", id)
	}
	session.Started(nil, 123)
	hello, _, ok := f.runner.ResolveMCPToken(session.Token)
	if !ok || hello.Conversation != id {
		t.Fatalf("token resolves to %q (%v), want %q", hello.Conversation, ok, id)
	}
	rec, ok := f.runner.RecordByReplyID(id)
	if !ok {
		t.Fatalf("conversation %s has no record", id)
	}
	c := &curlE2EConn{f: f, s: f.serve(t, hello), id: id, key: rec.WSKey, files: hello.FileWrites, proc: start.proc}
	wstestutil.WaitSignal(t, "first turn sent", start.proc.inputSent)
	c.settle(t)
	return c
}

// settle ends the running turn and waits until the conversation is idle.
func (c *curlE2EConn) settle(t *testing.T) {
	t.Helper()
	c.proc.reply("done")
	wstestutil.Wait(t, "conversation idle", func() (bool, string) {
		st, err := c.f.runner.Get(c.id)
		return err == nil && st.Status == wsagent.StatusIdle, fmt.Sprintf("status %q, err %v", st.Status, err)
	})
}

func (f *curlE2EFixture) lead(t *testing.T) *curlE2EConn {
	t.Helper()
	return f.leadWith(t, wsagent.LeadOptions{PermissionLevel: wsagent.PermissionWorkdirWrite})
}

// fullLead may also spawn children with full authority.
func (f *curlE2EFixture) fullLead(t *testing.T) *curlE2EConn {
	t.Helper()
	return f.leadWith(t, wsagent.LeadOptions{PermissionMode: "bypassPermissions"})
}

func (f *curlE2EFixture) leadWith(t *testing.T, opts wsagent.LeadOptions) *curlE2EConn {
	t.Helper()
	whiteboard := false
	opts.WhiteboardFirst = &whiteboard
	st, err := f.runner.CreateLead(wsagent.BackendClaude, f.root, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Send(st.ID, "start"); err != nil {
		t.Fatal(err)
	}
	return f.connect(t, st.ID)
}

func (f *curlE2EFixture) child(t *testing.T, parent *curlE2EConn, authority wsagent.PermissionLevel) *curlE2EConn {
	t.Helper()
	caller := wsagent.LeadCaller(parent.id, f.root, wsagent.BackendClaude, wsconfig.Options{RepoRoot: f.root})
	caller.VerifiedBackend, caller.PolicyKey = wsagent.BackendClaude, parent.key
	out, err := f.runner.AgentSpawn(caller, wsagent.AgentSpawnRequest{Prompt: "start", Tier: "small", Authority: string(authority)})
	if err != nil {
		t.Fatal(err)
	}
	return f.connect(t, strings.TrimPrefix(out.Address, "id:"))
}

// invoke calls one curl tool directly, or as the only call of a script that
// returns its value.
func (c *curlE2EConn) invoke(via, tool string, args map[string]any) response {
	args = maps.Clone(args)
	if args == nil {
		args = map[string]any{}
	}
	name := tool
	if via == curlE2EDo {
		raw, err := json.Marshal(args)
		if err != nil {
			panic(err)
		}
		name, args = "do", map[string]any{"code": "return ws." + tool + "(" + string(raw) + ");", "trace": true}
	}
	args["session_key"] = c.key
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		panic(err)
	}
	return c.s.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("7"), Method: "tools/call", Params: params})
}

func (c *curlE2EConn) script(code string) response {
	params, err := json.Marshal(map[string]any{"name": "do", "arguments": map[string]any{"session_key": c.key, "code": code, "trace": true}})
	if err != nil {
		panic(err)
	}
	return c.s.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("8"), Method: "tools/call", Params: params})
}

// begin runs invoke beside the test, which must release it.
func (c *curlE2EConn) begin(via, tool string, args map[string]any) <-chan response {
	out := make(chan response, 1)
	go func() { out <- c.invoke(via, tool, args) }()
	return out
}

type curlE2EResult struct {
	curlToolResponse
	Jobs []wsagent.CurlJobMetadata `json:"jobs"`
}

func curlE2EDecode(t *testing.T, resp response, out any) {
	t.Helper()
	text := doResponseText(resp)
	if resp.Error != nil || responseIsError(resp) {
		t.Fatalf("call failed: %s %+v", text, resp.Error)
	}
	// Anything after the first value is the trace or an ambient note.
	if err := json.NewDecoder(strings.NewReader(text)).Decode(out); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
}

func (c *curlE2EConn) ok(t *testing.T, via, tool string, args map[string]any) curlE2EResult {
	t.Helper()
	var out curlE2EResult
	curlE2EDecode(t, c.invoke(via, tool, args), &out)
	return out
}

// refused requires an error answer that contains want.
func (c *curlE2EConn) refused(t *testing.T, via, tool string, args map[string]any, want string) string {
	t.Helper()
	resp := c.invoke(via, tool, args)
	curlAssertRefused(t, resp)
	text := doResponseText(resp)
	if resp.Error != nil {
		text += resp.Error.Message
	}
	if !strings.Contains(text, want) {
		t.Fatalf("%s %s refusal %q lacks %q", via, tool, text, want)
	}
	return text
}

// launch starts a detached request and requires its running envelope.
func (c *curlE2EConn) launch(t *testing.T, via string, args map[string]any) string {
	t.Helper()
	args = maps.Clone(args)
	args["async"] = true
	return curlE2ERunning(t, c.ok(t, via, curlTool, args))
}

func curlE2ERunning(t *testing.T, res curlE2EResult) string {
	t.Helper()
	if res.State != wsagent.CurlJobRunning || !strings.HasPrefix(res.JobID, "curl_") || res.Status != 0 || res.Body != "" || res.Error != "" {
		t.Fatalf("detached answer: %+v", res)
	}
	return res.JobID
}

// notice returns the completion notice of job id as the harness got it, then
// settles the turn it started.
func (c *curlE2EConn) notice(t *testing.T, id string) string {
	t.Helper()
	var got string
	wstestutil.Wait(t, "completion notice of "+id, func() (bool, string) {
		sent := c.proc.sent()
		for _, text := range sent {
			if strings.Contains(text, "[ws curl]") && strings.Contains(text, id) {
				got = text
				return true, ""
			}
		}
		return false, fmt.Sprintf("%d inputs", len(sent))
	})
	c.settle(t)
	return got
}

func curlE2ENoLeak(t *testing.T, where, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("%s contains %q: %s", where, secret, text)
		}
	}
}

func curlE2EJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func curlE2EBothPaths(t *testing.T, fn func(t *testing.T, via string)) {
	for _, via := range []string{curlE2EDirect, curlE2EDo} {
		t.Run(via, func(t *testing.T) { fn(t, via) })
	}
}

// One script uses the callable and its three accessors on the same path, for
// a lead and for a writable subagent.
func TestCodeModeE2ECurlCallableAndAccessorsTogether(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	for name, c := range map[string]*curlE2EConn{"lead": lead, "child": f.child(t, lead, wsagent.PermissionWorkdirWrite)} {
		t.Run(name, func(t *testing.T) {
			code := fmt.Sprintf(`
const fast = ws.curl({url: %[1]q + "/fast"});
const job = ws.curl({url: %[1]q + "/hold/script", async: true});
const id = {curl_job_id: job.curl_job_id};
const running = ws.curl.result(id);
const listed = ws.curl.list({});
const stopped = ws.curl.stop(id);
return {fast, job, running, listed, stopped, again: ws.curl.stop(id), result: ws.curl.result(id), after: ws.curl.list({})};`, f.upstream.URL)
			var out struct {
				Fast, Job, Running, Result curlE2EResult
				Listed, After              curlE2EResult
				Stopped, Again             wsagent.CurlJobMetadata
			}
			curlE2EDecode(t, c.script(code), &out)
			if out.Fast.State != wsagent.CurlJobCompleted || out.Fast.Status != 200 || out.Fast.Body != f.upstream.body() || out.Fast.JobID != "" {
				t.Fatalf("fast answer: %+v", out.Fast)
			}
			id := curlE2ERunning(t, out.Job)
			if curlE2ERunning(t, out.Running) != id || len(out.Listed.Jobs) != 1 || out.Listed.Jobs[0].JobID != id || out.Listed.Jobs[0].State != wsagent.CurlJobRunning {
				t.Fatalf("running views: %+v %+v", out.Running, out.Listed)
			}
			if out.Stopped.JobID != id || out.Stopped.State != wsagent.CurlJobStopped || out.Again != out.Stopped {
				t.Fatalf("stop: %+v then %+v", out.Stopped, out.Again)
			}
			if out.Result.State != wsagent.CurlJobStopped || out.Result.JobID != id || out.Result.Body != "" || len(out.After.Jobs) != 1 || out.After.Jobs[0] != out.Stopped {
				t.Fatalf("after stop: %+v %+v", out.Result, out.After)
			}
			c.notice(t, id)
			if _, result := f.audit.pair(t, id); result.Meta["state"] != wsagent.CurlJobStopped || result.Meta["ok"] != false {
				t.Fatalf("stop audit: %+v", result.Meta)
			}
		})
	}
}

// A request slower than the default window detaches by itself. Its later end
// is told once, as metadata, while the response stays readable.
func TestCurlE2EDefaultWaitPromotesSlowRequest(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		path := "/hold/slow-" + via
		header, query, body := curlSyntheticSlot(t, "header"), curlSyntheticSlot(t, "query"), curlSyntheticSlot(t, "body")
		call := lead.begin(via, curlTool, map[string]any{
			"url": f.upstream.URL + path + "?q=" + query, "method": "POST", "body": body,
			"headers": map[string]any{"X-Caller": header},
		})
		f.upstream.wait(t, "request arrival", f.upstream.arrived, path)
		f.clock.fire(t, curlDefaultWait)
		resp := receiveMCPResearch(t, "detached answer", call)
		var res curlE2EResult
		curlE2EDecode(t, resp, &res)
		id := curlE2ERunning(t, res)
		for _, ev := range f.audit.curl() {
			if ev.Meta["curl_job_id"] == id {
				t.Fatalf("audited before the request ended: %+v", ev)
			}
		}

		f.upstream.releases <- struct{}{}
		notice := lead.notice(t, id)
		secrets := []string{header, query, body, f.upstream.token}
		curlE2ENoLeak(t, "notice", notice, append(secrets, f.upstream.URL, path, "X-Reply-Mark", "access_token")...)
		var meta map[string]any
		_, raw, _ := strings.Cut(notice, "[ws curl] ")
		if err := json.NewDecoder(strings.NewReader(raw)).Decode(&meta); err != nil {
			t.Fatalf("notice %q: %v", notice, err)
		}
		if meta["curl_job_id"] != id || meta["state"] != wsagent.CurlJobCompleted || meta["status"] != float64(201) || meta["bytes"] != float64(len(f.upstream.body())) {
			t.Fatalf("notice metadata: %v", meta)
		}
		for key := range meta {
			if !slices.Contains([]string{"curl_job_id", "state", "status", "bytes", "duration_ms"}, key) {
				t.Fatalf("unexpected notice field %q", key)
			}
		}

		got := lead.ok(t, via, curlResultTool, map[string]any{"curl_job_id": id})
		if got.State != wsagent.CurlJobCompleted || got.JobID != id || got.Status != 201 || got.Body != f.upstream.body() || got.Headers["X-Reply-Mark"] != f.upstream.token {
			t.Fatalf("retained response: %+v", got)
		}
		if n := f.upstream.count(path); n != 1 {
			t.Fatalf("request sent %d times", n)
		}
		call1, result := f.audit.pair(t, id)
		for _, ev := range []wsaudit.Envelope{call1, result} {
			if ev.Meta["method"] != "POST" || ev.Meta["path"] != path || ev.Meta["status"] != 201 || ev.Meta["state"] != wsagent.CurlJobCompleted ||
				ev.Meta["ok"] != true || ev.Meta["resp_bytes"] != int64(len(f.upstream.body())) || ev.In != "" || ev.Out != "" {
				t.Fatalf("audit row: %+v", ev)
			}
		}
		// Neither the script's trace, the inner accessor rows nor the debug
		// ring repeat what was sent or received.
		_, trace, traced := strings.Cut(doResponseText(resp), "--- trace (")
		if traced != (via == curlE2EDo) {
			t.Fatalf("traced = %v: %s", traced, doResponseText(resp))
		}
		curlE2ENoLeak(t, "trace", trace, secrets...)
		curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), secrets...)
		curlE2ENoLeak(t, "debug ring", curlE2EJSON(t, lead.s.debug.recent(maxDebugEvents)), secrets...)
	})
}

// A zero window detaches at once, and a script whose budget cannot hold the
// default window detaches rather than ending the request.
func TestCurlE2EExplicitAndBudgetDetach(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		path := "/hold/zero-" + via
		id := curlE2ERunning(t, lead.ok(t, via, curlTool, map[string]any{"url": f.upstream.URL + path, "wait_sec": 0}))
		f.upstream.wait(t, "request arrival", f.upstream.arrived, path)
		f.upstream.releases <- struct{}{}
		lead.notice(t, id)
		if got := lead.ok(t, via, curlResultTool, map[string]any{"curl_job_id": id}); got.State != wsagent.CurlJobCompleted || got.Body != f.upstream.body() {
			t.Fatalf("result: %+v", got)
		}
	})
	t.Run("script budget", func(t *testing.T) {
		limits := lead.s.doLimits
		t.Cleanup(func() { lead.s.doLimits = limits })
		lead.s.doLimits.SoftDeadline, lead.s.doLimits.HardDeadline = curlDoResponseMargin, 2*curlDoResponseMargin
		id := curlE2ERunning(t, lead.ok(t, curlE2EDo, curlTool, map[string]any{"url": f.upstream.URL + "/hold/budget"}))
		f.upstream.wait(t, "request arrival", f.upstream.arrived, "/hold/budget")
		f.upstream.releases <- struct{}{}
		lead.notice(t, id)
	})
}

// A raw upload puts exactly the chosen bytes on the wire, beside the caller's
// own Content-Range. An empty slice is a known-empty body.
func TestCurlE2ERawRanges(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	data := make([]byte, 256) // every byte value, so not UTF-8
	for i := range data {
		data[i] = byte(i)
	}
	file := filepath.Join(f.root, "chunk.bin")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for name, tc := range map[string]struct {
			keys         map[string]any
			contentRange string
			want         []byte
		}{
			"whole":  {nil, "bytes 0-255/256", data},
			"middle": {map[string]any{"offset": 100, "length": 50}, "bytes 100-149/256", data[100:150]},
			"tail":   {map[string]any{"offset": 200}, "bytes 200-255/256", data[200:]},
			"empty":  {map[string]any{"offset": 10, "length": 0}, "bytes */256", nil},
			"at end": {map[string]any{"offset": 256}, "bytes */256", nil},
		} {
			t.Run(name, func(t *testing.T) {
				path := "/raw/" + via + "/" + strings.ReplaceAll(name, " ", "-")
				entry := map[string]any{"path": file, "as": "raw", "mime": "video/mp4"}
				maps.Copy(entry, tc.keys)
				res := lead.ok(t, via, curlTool, map[string]any{"url": f.upstream.URL + path, "method": "PUT",
					"headers": map[string]any{"Content-Range": tc.contentRange}, "files": []any{entry}})
				if res.State != wsagent.CurlJobCompleted || res.Status != 200 || f.upstream.count(path) != 1 {
					t.Fatalf("sent %d times: %+v", f.upstream.count(path), res)
				}
				got := f.upstream.received(path)
				if got.method != "PUT" || !bytes.Equal(got.body, tc.want) || got.length != int64(len(tc.want)) || len(got.encoding) != 0 {
					t.Fatalf("received %s of %d bytes, encoding %v: %x, want %x", got.method, got.length, got.encoding, got.body, tc.want)
				}
				if cr, ct := got.header.Get("Content-Range"), got.header.Get("Content-Type"); cr != tc.contentRange || ct != "video/mp4" {
					t.Fatalf("received range %q and type %q", cr, ct)
				}
			})
		}
	})
}

// A range the file cannot fill, a range or a zero beside another mode, and a
// raw upload with a second body or its own framing are refused unsent.
func TestCurlE2ERawRefusalsSendNothing(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	file := filepath.Join(f.root, "chunk.bin")
	if err := os.WriteFile(file, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Each mode's plain request is accepted, so only the change is refused.
	modes := map[string]struct{ entry, args map[string]any }{
		"raw":       {},
		"multipart": {entry: map[string]any{"field": "upload"}},
		"base64":    {map[string]any{"placeholder": "TOKEN"}, map[string]any{"body": "TOKEN"}},
		"data_url":  {map[string]any{"placeholder": "TOKEN"}, map[string]any{"body": "TOKEN"}},
	}
	request := func(as string, entry, args map[string]any) map[string]any {
		item := map[string]any{"path": file, "as": as}
		maps.Copy(item, modes[as].entry)
		maps.Copy(item, entry)
		out := map[string]any{"url": f.upstream.URL + "/raw/refusals", "method": "POST", "files": []any{item}}
		maps.Copy(out, modes[as].args)
		maps.Copy(out, args)
		return out
	}
	refused := []map[string]any{
		request("raw", map[string]any{"offset": 11}, nil),
		request("raw", map[string]any{"offset": 11, "length": 0}, nil),
		request("raw", map[string]any{"length": 11}, nil),
		request("raw", map[string]any{"offset": 4, "length": 7}, nil),
		request("raw", map[string]any{"field": ""}, nil),
		request("raw", map[string]any{"placeholder": ""}, nil),
		request("raw", nil, map[string]any{"body": ""}),
		request("raw", nil, map[string]any{"files": []any{map[string]any{"path": file, "as": "raw"}, map[string]any{"path": file, "as": "raw"}}}),
	}
	for _, header := range []string{"Content-Length", "Transfer-Encoding", "Host"} {
		refused = append(refused, request("raw", nil, map[string]any{"headers": map[string]any{header: "10"}}))
	}
	for as := range modes {
		if as != "raw" {
			refused = append(refused, request(as, map[string]any{"offset": 0}, nil), request(as, map[string]any{"length": 0}, nil))
		}
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for as := range modes {
			if got := lead.ok(t, via, curlTool, request(as, nil, nil)); got.Status != 200 {
				t.Fatalf("plain %s: %+v", as, got)
			}
		}
		sent := f.upstream.total()
		for _, args := range refused {
			lead.refused(t, via, curlTool, args, "")
			if n := f.upstream.total(); n != sent {
				t.Fatalf("%v was sent", args)
			}
		}
	})
}

// Every way a request can end keeps its own state, waited for or detached.
func TestCurlE2ETerminalStates(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	gone := httptest.NewServer(http.NotFoundHandler())
	refusedURL := gone.URL + "/refused"
	gone.Close()
	cases := map[string]struct {
		args   map[string]any
		state  string
		status int
		reason string // what the notice and the audit may say
	}{
		"http error": {args: map[string]any{"url": f.upstream.URL + "/error"}, state: wsagent.CurlJobCompleted, status: 500},
		"transport":  {args: map[string]any{"url": refusedURL}, state: wsagent.CurlJobFailed, reason: "the HTTP request failed"},
		"deadline":   {args: map[string]any{"url": f.upstream.URL + "/hold/deadline", "timeout_sec": 0.05}, state: wsagent.CurlJobTimedOut, reason: "the HTTP request timed out"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			curlE2EBothPaths(t, func(t *testing.T, via string) {
				before := len(f.audit.curl())
				resp := lead.invoke(via, curlTool, tc.args)
				if responseIsError(resp) != (tc.reason != "") {
					t.Fatalf("waited answer: %s", doResponseText(resp))
				}
				if !strings.Contains(doResponseText(resp), `"state":"`+tc.state+`"`) {
					t.Fatalf("waited answer lacks state %s: %s", tc.state, doResponseText(resp))
				}
				if rows := f.audit.curl()[before:]; len(rows) != 2 || rows[1].Meta["state"] != tc.state || rows[1].Meta["status"] != tc.status {
					t.Fatalf("waited audit: %+v", rows)
				}

				id := lead.launch(t, via, tc.args)
				notice := lead.notice(t, id)
				if !strings.Contains(notice, `"state":"`+tc.state+`"`) || !strings.Contains(notice, tc.reason) {
					t.Fatalf("notice: %s", notice)
				}
				curlE2ENoLeak(t, "notice", notice, "127.0.0.1", f.upstream.token)
				got := lead.ok(t, via, curlResultTool, map[string]any{"curl_job_id": id})
				if got.State != tc.state || got.Status != tc.status || (got.Error != "") != (tc.reason != "") {
					t.Fatalf("result: %+v", got)
				}
				_, result := f.audit.pair(t, id)
				reason, _ := result.Meta["error"].(string)
				if result.Meta["ok"] != (tc.reason == "") || reason != tc.reason || result.Meta["state"] != tc.state {
					t.Fatalf("audit: %+v", result.Meta)
				}
				// A finished job is not rewritten by a late stop.
				var stopped wsagent.CurlJobMetadata
				curlE2EDecode(t, lead.invoke(via, curlStopTool, map[string]any{"curl_job_id": id}), &stopped)
				if stopped.State != tc.state {
					t.Fatalf("late stop: %+v", stopped)
				}
			})
		})
	}
}

// A stop or a revocation in the middle of a download removes the staged file
// and leaves the file it was to replace as it was.
func TestCurlE2EDownloadCleanup(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for name, end := range map[string]func(*testing.T, *curlE2EConn, string){
			"stop": func(t *testing.T, c *curlE2EConn, id string) {
				var stopped wsagent.CurlJobMetadata
				curlE2EDecode(t, c.invoke(via, curlStopTool, map[string]any{"curl_job_id": id}), &stopped)
				if stopped.State != wsagent.CurlJobStopped {
					t.Fatalf("stop: %+v", stopped)
				}
			},
			"revoke": func(t *testing.T, c *curlE2EConn, _ string) {
				if _, err := f.runner.SetPermissionLevel(c.id, wsagent.PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				f.clock.fire(t, curlE2EWatchTick)
			},
		} {
			t.Run(name, func(t *testing.T) {
				c := f.child(t, lead, wsagent.PermissionWorkdirWrite)
				dir := filepath.Join(f.root, "download-"+via+"-"+name)
				target := filepath.Join(dir, "out.bin")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
				path := "/stream/" + via + "-" + name
				id := c.launch(t, via, map[string]any{"url": f.upstream.URL + path, "output_path": target})
				f.upstream.wait(t, "download start", f.upstream.arrived, path)
				names := func() (out []string) {
					entries, err := os.ReadDir(dir)
					if err != nil {
						t.Fatal(err)
					}
					for _, entry := range entries {
						out = append(out, entry.Name())
					}
					return out
				}
				wstestutil.Wait(t, "staged download", func() (bool, string) {
					got := names()
					return len(got) == 2, fmt.Sprint(got)
				})
				end(t, c, id)
				f.upstream.wait(t, "download abandoned", f.upstream.left, path)
				if name == "revoke" {
					// The narrowed level needs a new process, which gets the notice.
					c.proc = receiveMCPResearch(t, "relaunch for the notice", f.backend.started).proc
				}
				notice := c.notice(t, id)
				curlE2ENoLeak(t, "notice", notice, "out.bin", f.upstream.URL)
				if got := names(); !slices.Equal(got, []string{"out.bin"}) {
					t.Fatalf("left behind: %v", got)
				}
				if raw, err := os.ReadFile(target); err != nil || string(raw) != "original" {
					t.Fatalf("target = %q, %v", raw, err)
				}
				_, result := f.audit.pair(t, id)
				want := map[string]string{"stop": wsagent.CurlJobStopped, "revoke": wsagent.CurlJobFailed}[name]
				if result.Meta["state"] != want || result.Meta["ok"] != false {
					t.Fatalf("audit: %+v", result.Meta)
				}
				if name == "revoke" {
					// The surface that was listed before is stale now.
					for _, tool := range []string{curlTool, curlResultTool, curlListTool, curlStopTool} {
						if listToolNames(t, c.s)[tool] {
							t.Fatalf("%s still listed", tool)
						}
					}
					c.refused(t, via, curlResultTool, map[string]any{"curl_job_id": id}, "permission denied")
				}
			})
		}
	})
}

// Whatever makes an ID unreadable, the answer is the same and nothing is sent
// again.
func TestCurlE2EOwnerIsolationAndLostJobs(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.fullLead(t)
	child := f.child(t, lead, wsagent.PermissionFull)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		path := "/hold/owned-" + via
		id := lead.launch(t, via, map[string]any{"url": f.upstream.URL + path})
		f.upstream.wait(t, "request arrival", f.upstream.arrived, path)
		if jobs := child.ok(t, via, curlListTool, nil).Jobs; len(jobs) != 0 {
			t.Fatalf("child lists %+v", jobs)
		}
		lost := wsagent.ErrCurlJobLost.Error()
		check := func(c *curlE2EConn, id string) {
			t.Helper()
			for _, tool := range []string{curlResultTool, curlStopTool} {
				c.refused(t, via, tool, map[string]any{"curl_job_id": id}, lost)
			}
		}
		check(child, id)
		check(child, "curl_unknown")
		check(lead, "curl_unknown")
		// The foreign stop did not reach the request.
		if got := lead.ok(t, via, curlResultTool, map[string]any{"curl_job_id": id}); got.State != wsagent.CurlJobRunning {
			t.Fatalf("owner sees %+v", got)
		}
		f.upstream.releases <- struct{}{}
		lead.notice(t, id)
		check(child, id)
		f.clock.fire(t, curlE2ERetention)
		wstestutil.Wait(t, "result expiry", func() (bool, string) {
			_, err := f.runner.CurlResult(lead.id, 0, id)
			jobs := lead.ok(t, via, curlListTool, nil).Jobs
			return err != nil && len(jobs) == 0, fmt.Sprintf("%v %+v", err, jobs)
		})
		check(lead, id)
		if n := f.upstream.count(path); n != 1 {
			t.Fatalf("request sent %d times", n)
		}
	})
}

// Closing a subagent ends its request without a notice, and its connection may
// not read anything afterwards.
func TestCurlE2ECloseEndsRequest(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	child := f.child(t, lead, wsagent.PermissionWorkdirWrite)
	id := child.launch(t, curlE2EDirect, map[string]any{"url": f.upstream.URL + "/hold/close"})
	f.upstream.wait(t, "request arrival", f.upstream.arrived, "/hold/close")
	if _, err := f.runner.CloseConversation(child.id); err != nil {
		t.Fatal(err)
	}
	f.upstream.wait(t, "request abandoned", f.upstream.left, "/hold/close")
	wstestutil.Wait(t, "stop audited", func() (bool, string) {
		rows := f.audit.curl()
		return len(rows) == 2, fmt.Sprintf("%d rows", len(rows))
	})
	if _, result := f.audit.pair(t, id); result.Meta["state"] != wsagent.CurlJobStopped {
		t.Fatalf("audit: %+v", result.Meta)
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		curlAssertRefused(t, child.invoke(via, curlResultTool, map[string]any{"curl_job_id": id}))
		lead.refused(t, via, curlResultTool, map[string]any{"curl_job_id": id}, wsagent.ErrCurlJobLost.Error())
	})
	for _, text := range slices.Concat(child.proc.sent(), lead.proc.sent()) {
		if strings.Contains(text, id) {
			t.Fatalf("closed conversation's job was announced: %s", text)
		}
	}
}

// Discovery and dispatch agree for every kind of conversation, on the live
// permission rather than on what the connection was opened with.
func TestCurlE2EAuthorityMatrix(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	curlTools := []string{curlTool, curlResultTool, curlListTool, curlStopTool}
	check := func(t *testing.T, c *curlE2EConn, allowed bool) {
		t.Helper()
		listed := listToolNames(t, c.s)
		for _, tool := range curlTools {
			assertDocVisibility(t, c.s, c.key, tool, allowed)
			if !allowed && listed[tool] {
				t.Fatalf("%s listed", tool)
			}
		}
		before := f.upstream.total()
		for _, via := range []string{curlE2EDirect, curlE2EDo} {
			if allowed {
				if got := c.ok(t, via, curlTool, map[string]any{"url": f.upstream.URL + "/fast"}); got.Status != 200 {
					t.Fatalf("%s: %+v", via, got)
				}
				c.ok(t, via, curlListTool, nil)
				continue
			}
			curlAssertRefused(t, c.invoke(via, curlTool, map[string]any{"url": f.upstream.URL + "/fast"}))
			curlAssertRefused(t, c.invoke(via, curlListTool, nil))
			for _, tool := range []string{curlResultTool, curlStopTool} {
				curlAssertRefused(t, c.invoke(via, tool, map[string]any{"curl_job_id": "curl_x"}))
			}
		}
		want := before
		if allowed {
			want += 2
		}
		if got := f.upstream.total(); got != want {
			t.Fatalf("upstream got %d requests, want %d", got-before, want-before)
		}
	}
	t.Run("lead", func(t *testing.T) { check(t, lead, true) })
	t.Run("full child", func(t *testing.T) { check(t, f.child(t, f.fullLead(t), wsagent.PermissionFull), true) })
	t.Run("read-only child", func(t *testing.T) { check(t, f.child(t, lead, wsagent.PermissionReadOnly), false) })
	t.Run("lowered child", func(t *testing.T) {
		c := f.child(t, lead, wsagent.PermissionWorkdirWrite)
		check(t, c, true)
		if _, err := f.runner.SetPermissionLevel(c.id, wsagent.PermissionReadOnly); err != nil {
			t.Fatal(err)
		}
		check(t, c, false)
	})
	// These conversations get no writable connection of their own, so they are
	// given one here: only the runner's record can refuse them.
	pretend := func(t *testing.T, id string) *curlE2EConn {
		t.Helper()
		rec, ok := f.runner.RecordByReplyID(id)
		if !ok {
			t.Fatalf("no record of %s", id)
		}
		hello := wsdashboard.ProxyHello{Harness: rec.Backend, Conversation: id, FileWrites: lead.files,
			Env: map[string]string{envHostedSession: "1", envHostedSessionKey: rec.WSKey}}
		return &curlE2EConn{f: f, s: f.serve(t, hello), id: id, key: rec.WSKey}
	}
	t.Run("pretend control", func(t *testing.T) { check(t, pretend(t, lead.id), true) })
	t.Run("companion", func(t *testing.T) {
		st, err := f.runner.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{CompanionRole: "companion-work"})
		if err != nil {
			t.Fatal(err)
		}
		check(t, pretend(t, st.ID), false)
	})
	t.Run("web research", func(t *testing.T) {
		st, err := f.runner.Spawn(wsagent.SpawnSpec{Profile: "search-answer-claude", Root: f.root, Prompt: "start", WebResearchOnly: true,
			Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead.id}})
		if err != nil {
			t.Fatal(err)
		}
		check(t, pretend(t, st.ID), false)
	})
}

// A writable subagent reaches loopback services and never the daemon itself. A
// request that needs a stored credential waits for an approval and leaves no job.
func TestCurlE2EChildNetworkAndSlots(t *testing.T) {
	secret := curlSyntheticSlot(t, "stored")
	slotted := newCurlE2EUpstream(t)
	ids := map[string]string{}
	f := newCurlE2EFixture(t, func(store *wshttpauth.Store) {
		for name, visibility := range map[string]string{"shared": wshttpauth.DefaultShared, "explicit": wshttpauth.ExplicitGrant,
			"twin": wshttpauth.DefaultShared, "twin-2": wshttpauth.DefaultShared} {
			target := slotted.URL + "/" + strings.TrimSuffix(name, "-2") + "/"
			slot, err := store.Save(wshttpauth.Slot{Name: name, TargetURL: target, AllowHTTPPlaintext: true,
				Visibility: visibility, Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(secret)})
			if err != nil {
				t.Fatal(err)
			}
			ids[name] = slot.ID
		}
	})
	linked := f.linkOpenRouter(t)
	lead := f.fullLead(t)
	child := f.child(t, lead, wsagent.PermissionFull)
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		if got := child.ok(t, via, curlTool, map[string]any{"url": f.upstream.URL + "/fast"}); got.Status != 200 || got.Body != f.upstream.body() {
			t.Fatalf("loopback: %+v", got)
		}
		for _, host := range []string{"127.0.0.1", "localhost", "[::1]", "0.0.0.0"} {
			args := map[string]any{"url": fmt.Sprintf("http://%s:%d/api/sessions", host, f.daemon.Endpoint().Port)}
			for _, c := range []*curlE2EConn{lead, child} {
				c.refused(t, via, curlTool, args, "daemon port is forbidden")
			}
		}

		// Each request that needs one stored slot waits for an approval. A
		// repeat of the same request joins the one already waiting.
		rows, asked := len(f.audit.curl()), 0
		approvals := map[string]string{}
		for _, args := range []map[string]any{
			{"url": slotted.URL + "/shared/x"},
			{"url": slotted.URL + "/shared/x", "slot": ids["shared"]},
			{"url": slotted.URL + "/explicit/x"},
			{"url": slotted.URL + "/explicit/x", "slot": "explicit"},
			{"url": "https://openrouter.ai/api/v1/models"},
			{"domain": "openrouter", "path": "/api/v1/models"},
		} {
			target, _ := args["url"].(string)
			if args["domain"] != nil {
				target = "https://openrouter.ai/api/v1/models"
			}
			for _, async := range []bool{false, true} {
				args := maps.Clone(args)
				args["async"] = async
				got := child.ok(t, via, curlTool, args)
				if got.State != wsagent.CurlJobPending || got.ApprovalID == "" || got.JobID != "" || got.Status != 0 || got.Body != "" || got.Error != "" {
					t.Fatalf("%v: %+v", args, got)
				}
				if first := approvals[target]; first != "" && first != got.ApprovalID {
					t.Fatalf("%v opened a second approval %s beside %s", args, got.ApprovalID, first)
				}
				approvals[target] = got.ApprovalID
				asked++
			}
		}
		if distinct := slices.Compact(slices.Sorted(maps.Values(approvals))); len(approvals) != 3 || len(distinct) != 3 {
			t.Fatalf("approvals: %v", approvals)
		}
		if jobs := child.ok(t, via, curlListTool, nil).Jobs; len(jobs) != 0 {
			t.Fatalf("pending requests left jobs: %+v", jobs)
		}
		pending := f.audit.curl()[rows:]
		if len(pending) != 2*asked {
			t.Fatalf("%d pending rows, want %d", len(pending), 2*asked)
		}
		for _, ev := range pending {
			if ev.Meta["state"] != wsagent.CurlJobPending || ev.Meta["approval_id"] == nil || ev.Meta["curl_job_id"] != nil {
				t.Fatalf("pending audit: %+v", ev.Meta)
			}
		}

		// Without one certain slot there is nothing to approve.
		rows = len(f.audit.curl())
		refusals := []map[string]any{
			{"url": slotted.URL + "/shared/x", "slot": "missing"},
			{"url": slotted.URL + "/twin/x"},
		}
		for _, args := range refusals {
			for _, async := range []bool{false, true} {
				args := maps.Clone(args)
				args["async"] = async
				text := child.refused(t, via, curlTool, args, "no single stored HTTP auth credential can be chosen")
				curlE2ENoLeak(t, "refusal", text, "curl_job_id", "approval_id", secret)
			}
		}
		refused := f.audit.curl()[rows:]
		if len(refused) != 4*len(refusals) {
			t.Fatalf("%d refusal rows, want %d", len(refused), 4*len(refusals))
		}
		for _, ev := range refused {
			if ev.Meta["state"] != "refused" || ev.Meta["curl_job_id"] != nil || ev.Meta["approval_id"] != nil {
				t.Fatalf("refusal audit: %+v", ev.Meta)
			}
		}
		if n := slotted.total(); via == curlE2EDirect && n != 0 {
			t.Fatalf("an unapproved request was sent %d times", n)
		}

		// The same shared slot serves the lead, whose explicit one needs a grant.
		if got := lead.ok(t, via, curlTool, map[string]any{"url": slotted.URL + "/shared/lead"}); got.Status != 200 {
			t.Fatalf("lead: %+v", got)
		}
		slotted.mu.Lock()
		sent := slotted.auth["/shared/lead"]
		slotted.mu.Unlock()
		if sent != "Bearer "+secret {
			t.Fatalf("the lead's request carried authorization %t", sent != "")
		}
		curlAssertRefused(t, lead.invoke(via, curlTool, map[string]any{"url": slotted.URL + "/explicit/x"}))
		for _, args := range curlE2EOpenRouterForms() {
			lead.refused(t, via, curlTool, args, linked.ID)
		}
		if slotted.count("/shared/x")+slotted.count("/explicit/x") != 0 {
			t.Fatal("a pending or refused request was sent")
		}
		curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), secret)
	})
}

// The openrouter alias is not built in. While no slot provides it, a stored
// account key changes nothing: every request for it is refused with a pointer
// to Settings, and leaves neither a job nor an approval.
func TestCurlE2EUnregisteredOpenRouterAlias(t *testing.T) {
	f := newCurlE2EFixture(t)
	f.storeAccountKey(t)
	lead := f.fullLead(t)
	conns := map[string]*curlE2EConn{"lead": lead, "child": f.child(t, lead, wsagent.PermissionFull)}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for name, c := range conns {
			for _, args := range []map[string]any{
				{"domain": "openrouter", "path": "/api/v1/models"},
				{"url": "https://openrouter/api/v1/models"},
				{"url": "http://openrouter/api/v1/models", "async": true},
			} {
				text := c.refused(t, via, curlTool, args, "Settings HTTP Auth")
				curlE2ENoLeak(t, name+" refusal", text, "curl_job_id", "approval_id")
			}
			if jobs := c.ok(t, via, curlListTool, nil).Jobs; len(jobs) != 0 {
				t.Fatalf("%s: refused requests left jobs: %+v", name, jobs)
			}
		}
	})
}

// A script that returns a large result on purpose gets it whole, inline or in
// its spill file. Nothing else repeats it.
func TestCodeModeE2ECurlExplicitReturnAndSpill(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	id := lead.launch(t, curlE2EDirect, map[string]any{"url": f.upstream.URL + "/big"})
	lead.notice(t, id)
	want := f.upstream.big + f.upstream.body()

	resp := lead.script(fmt.Sprintf(`return ws.curl.result({curl_job_id: %q}).body;`, id))
	text := doResponseText(resp)
	if responseIsError(resp) {
		t.Fatal(text)
	}
	_, rest, ok := strings.Cut(text, "written to ")
	path, _, ok2 := strings.Cut(rest, "; filter")
	if !ok || !ok2 {
		t.Fatalf("no spill: %.300s", text)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want {
		t.Fatalf("spill holds %d bytes, want %d", len(raw), len(want))
	}
	curlE2ENoLeak(t, "answer beside the spill", text, f.upstream.token)

	var tail string
	curlE2EDecode(t, lead.script(fmt.Sprintf(`return ws.curl.result({curl_job_id: %q}).body.slice(%d);`, id, len(f.upstream.big))), &tail)
	if tail != f.upstream.body() {
		t.Fatalf("explicit return = %q", tail)
	}

	silent := lead.script(fmt.Sprintf(`const r = ws.curl.result({curl_job_id: %q}); return r.bytes;`, id))
	curlE2ENoLeak(t, "trace", doResponseText(silent), f.upstream.token, "0123456789abcdef")
	curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), f.upstream.token, "0123456789abcdef")
	curlE2ENoLeak(t, "debug ring", curlE2EJSON(t, lead.s.debug.recent(maxDebugEvents)), f.upstream.token, "0123456789abcdef")
}

// curlE2EUsageHost stands for a managed provider, which only answers on its
// own public HTTPS host. The runner and the audit are the real ones.
type curlE2EUsageHost struct {
	release chan struct{}
	usage   wsdashboard.CurlUsage
}

func (h *curlE2EUsageHost) PrepareCurl(session wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
	return wsdashboard.CurlTransfer{Check: session.Authorize, Run: func(ctx context.Context) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		select {
		case <-h.release:
		case <-ctx.Done():
			return wsdashboard.CurlResponse{}, wsdashboard.CurlAudit{}, ctx.Err()
		}
		return wsdashboard.CurlResponse{Status: 200, Body: "{}", Bytes: 2, ManagedProvider: "openrouter", Usage: &h.usage},
			wsdashboard.CurlAudit{Method: "POST", Host: "openrouter.ai", Path: "/api/v1/chat/completions", RespBytes: 2}, nil
	}}, nil
}

// A detached managed request is charged once, when it ends.
func TestCurlE2EDetachedUsageAudit(t *testing.T) {
	f := newCurlE2EFixture(t)
	lead := f.lead(t)
	tokens, cost := int64(42), 0.0125
	host := &curlE2EUsageHost{release: make(chan struct{}, 1), usage: wsdashboard.CurlUsage{TotalTokens: &tokens, Cost: &cost}}
	lead.s.curlHost = host
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		id := lead.launch(t, via, map[string]any{"domain": "openrouter", "path": "/api/v1/chat/completions", "method": "POST"})
		host.release <- struct{}{}
		lead.notice(t, id)
		call, result := f.audit.pair(t, id)
		if _, charged := call.Meta["usage"]; charged {
			t.Fatalf("the call row counts usage too: %+v", call.Meta)
		}
		usage, _ := result.Meta["usage"].(wsdashboard.CurlUsage)
		if usage.Cost == nil || *usage.Cost != cost || usage.TotalTokens == nil || *usage.TotalTokens != tokens || result.Meta["managed_provider"] != "openrouter" {
			t.Fatalf("result row: %+v", result.Meta)
		}
		if got := lead.ok(t, via, curlResultTool, map[string]any{"curl_job_id": id}); got.Usage == nil || got.Usage.Cost == nil || *got.Usage.Cost != cost {
			t.Fatalf("result: %+v", got)
		}
		if _, again := f.audit.pair(t, id); again.ID != result.ID {
			t.Fatal("reading the result audited the request again")
		}
	})
}
