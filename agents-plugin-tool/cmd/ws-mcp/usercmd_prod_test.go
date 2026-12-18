package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// TestUserCommandsOnTheProductionRunnerNeverReadTheKeyRecord drives the user
// command binding over the real runner and the production key store: with the
// lead's key record deleted from sessions.db, the list, a page's revision read, a
// cold-cache list and a click's lookup still answer from the runner's memory,
// (the production store would answer from that row, or not at all).
func TestUserCommandsOnTheProductionRunnerNeverReadTheKeyRecord(t *testing.T) {
	f := newCallerBindingFixture(t)
	root := f.hello.Cwd
	u, err := openUserCommands(t.TempDir(), f.runner, nil, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	in := wsusercmd.Input{ID: "build", Label: "Build", Line: "make"}
	cmd, _, err := u.Register(f.lead, in)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// Remove only the lead's key row from the fixture's SQLite-backed key
	// store, after proving it is present and bound to this fixture's root.
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(os.Getenv("WS_CACHE_HOME"), "sessions.db")))
	if err != nil {
		t.Fatalf("open sessions.db: %v", err)
	}
	defer db.Close()
	var storedRoot string
	if err := db.QueryRow(`SELECT root FROM sessions WHERE key = ?`, f.leadKey).Scan(&storedRoot); err != nil {
		t.Fatalf("query lead key record: %v", err)
	}
	canonicalRoot := wstestutil.CanonicalPath(root)
	if storedRoot != canonicalRoot {
		t.Fatalf("lead key root = %q, want canonical %q", storedRoot, canonicalRoot)
	}
	result, err := db.Exec(`DELETE FROM sessions WHERE key = ?`, f.leadKey)
	if err != nil {
		t.Fatalf("remove lead key record: %v", err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		t.Fatalf("count removed lead key records: %v", err)
	} else if affected != 1 {
		t.Fatalf("removed %d lead key records, want 1", affected)
	}
	if gotRoot, ok := mcp.NewAgentKeyStore().Root(f.leadKey); ok {
		t.Fatalf("the key record is still readable (%q)", gotRoot)
	}
	for range 25 {
		cmds, rev, err := u.List(f.lead)
		if err != nil || len(cmds) != 1 || cmds[0] != cmd || rev == "" {
			t.Fatalf("list: %+v %q %v", cmds, rev, err)
		}
		if u.Revision(f.lead) != rev {
			t.Fatalf("the stream revision %q is not the list's %q", u.Revision(f.lead), rev)
		}
		got, gotRoot, found, err := u.Get(f.lead, wsusercmd.SourceAgent, "build")
		if err != nil || !found || got != cmd || !sameRoot(gotRoot, root) {
			t.Fatalf("get: %+v %q %v %v (root %q)", got, gotRoot, found, err, root)
		}
	}
	if _, _, err := u.List("someone-else"); err == nil {
		t.Fatal("a conversation that is not an open lead was listed")
	}
	if err := u.RemoveIf(f.lead, wsusercmd.SourceAgent, "build", cmd.Revision+1); !errors.Is(err, wsusercmd.ErrStale) {
		t.Fatalf("stale removal: %v", err)
	}
}

// tokenAgents answers the daemon's HTTP MCP route with a fixed hello per token
// over the fixture's real runner (whose own lifecycle the fixture owns).
type tokenAgents struct {
	*wsagent.Runner
	hellos map[string]wsdashboard.ProxyHello
}

// Override lifecycle and host-binding methods: f.runner is already started
// and closed by the fixture, so StartDaemon must not rebind or tear down its
// endpoint, live host, audit sink, or SQLite metadata store.
func (a *tokenAgents) Start(func(string, string))                                {}
func (a *tokenAgents) StartForPublication(func(string, string), <-chan struct{}) {}
func (a *tokenAgents) Close()                                                    {}
func (a *tokenAgents) SetEndpoint(string)                                        {}
func (a *tokenAgents) SetLiveHost(wsdashboard.LiveHost)                          {}
func (a *tokenAgents) SetAuditSink(wsaudit.Sink)                                 {}
func (a *tokenAgents) SetMeta(*wsmeta.Store, *wsmeta.Snapshot)                   {}
func (a *tokenAgents) ResolveMCPToken(token string) (wsdashboard.ProxyHello, <-chan struct{}, bool) {
	h, ok := a.hellos[token]
	return h, nil, ok
}

// Override the diagnostic and context resolvers too: embedding Runner would
// otherwise promote its real-token lookup past this fixture's synthetic token map.
func (a *tokenAgents) ResolveMCPTokenWithReason(token string) (wsdashboard.ProxyHello, <-chan struct{}, string) {
	h, void, ok := a.ResolveMCPToken(token)
	if !ok {
		return h, void, "token unknown"
	}
	return h, void, ""
}

func (a *tokenAgents) ResolveMCPTokenContext(_ context.Context, token string) (wsdashboard.ProxyHello, <-chan struct{}, string, string, bool) {
	h, void, reason := a.ResolveMCPTokenWithReason(token)
	return h, void, reason, "", false
}

// TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone: while the daemon's
// user commands are not settled, a hosted lead's first tool list waits (bounded)
// and then names the user command tools (only discovery waits; a registration
// refuses at once while the store is not open); no other session waits for it: not a
// worker's establishment or tool list, not a second lead's establishment, not a
// request on a session that is already open, and not the first lead's own
// establishment (the HTTP route builds a session under a daemon-wide lock).
func TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone(t *testing.T) {
	f := newCallerBindingFixture(t)
	ordinaryCLIInventory(t, f.hello.Env["WS_CONFIG_HOME"])
	ready := make(chan struct{})
	f.host.userCmdsReady = ready
	holdUserCommandsWaitPastBudget(t)
	// A lead's discovery checks the lead (ComposerOpen, its only caller through
	// the host's agents) right before it waits on the user commands: a causal
	// barrier for "the first lead's tool list is waiting".
	discovering := make(chan struct{}, 1)
	f.host.agents = bindingAgents{Runner: f.runner, bind: func() {
		select {
		case discovering <- struct{}{}:
		default:
		}
	}}
	hello := func(conversation string) wsdashboard.ProxyHello {
		h := f.hello
		h.Conversation, h.Version = conversation, "0.50.2"
		return h
	}
	agents := &tokenAgents{Runner: f.runner, hellos: map[string]wsdashboard.ProxyHello{
		"tok-lead1": hello(f.lead), "tok-lead2": hello(f.lead), "tok-worker": hello(f.worker),
	}}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "0.50.2", LockWait: 200 * time.Millisecond, Proxy: f.host, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	url := "http://127.0.0.1:" + strconv.Itoa(d.Endpoint().Port) + wsdashboard.ProxyHTTPPath
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}
	var seq atomic.Int64
	var callParams func(token, method, params string) (map[string]any, error)
	const initParams = `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.326"}}`
	call := func(token, method string) (map[string]any, error) { return callParams(token, method, initParams) }
	callParams = func(token, method, params string) (map[string]any, error) {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, seq.Add(1), method, params)
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil || out["error"] != nil {
			return nil, fmt.Errorf("%s %s = %d %s", token, method, resp.StatusCode, raw)
		}
		return out, nil
	}
	names := func(r map[string]any) []string {
		var out []string
		tools, _ := r["result"].(map[string]any)["tools"].([]any)
		for _, tool := range tools {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return out
	}
	// The user commands never settle until ready closes and a lead's discovery
	// budget outlasts the wait budget, so a call that waited for them would
	// block until the global wait budget fails it.
	within := func(what string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		case <-timer.C:
			t.Fatalf("%s waited for another session's user commands", what)
		}
	}
	// A worker session is open before the first lead lists.
	within("the worker's initialize", func() error { _, err := call("tok-worker", "initialize"); return err })

	type listed struct {
		names []string
		err   error
	}
	first := make(chan listed, 1)
	within("the first lead's establishment", func() error { _, err := call("tok-lead1", "initialize"); return err })
	go func() {
		r, err := call("tok-lead1", "tools/list")
		first <- listed{names(r), err}
	}()
	wstestutil.WaitSignal(t, "the first lead's tool list reaches the user commands wait", discovering)
	select {
	case l := <-first:
		t.Fatalf("the first lead listed before the user commands settled: %+v", l)
	default:
	}
	// While it waits: another worker call on its open session, the worker's own
	// list, and a second lead's establishment all go through at once.
	within("a request on the worker's open session", func() error { _, err := call("tok-worker", "tools/list"); return err })
	within("the second lead's establishment", func() error { _, err := call("tok-lead2", "initialize"); return err })
	// A registration never waits for the store: before it is open it refuses at
	// once, while the first lead's tool list is still waiting.
	within("a registration before the store is open", func() error {
		r, err := callParams("tok-lead2", "tools/call", `{"name":"session.register_user_command","arguments":{"id":"x","label":"X","command":"echo x"}}`)
		if err != nil {
			return err
		}
		res, _ := r["result"].(map[string]any)
		text, _ := json.Marshal(res)
		if res["isError"] != true || !strings.Contains(string(text), "has not opened their store") {
			return fmt.Errorf("the registration was not refused as not ready: %s", text)
		}
		return nil
	})
	select {
	case l := <-first:
		t.Fatalf("the first lead listed before the user commands settled: %+v", l)
	default:
	}

	u, err := openUserCommands(t.TempDir(), f.runner, nil, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	f.host.userCmds.Store(u)
	close(ready)
	resumed := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer resumed.Stop()
	select {
	case l := <-first:
		if l.err != nil || (!slices.Contains(l.names, "session.register_user_command") || !slices.Contains(l.names, "session.list_user_commands")) {
			t.Fatalf("the first lead's list after the settle: %+v", l)
		}
	case <-resumed.C:
		t.Fatal("the first lead's tool list never resumed")
	}
	listedCommands, listErr := callParams("tok-lead1", "tools/call", `{"name":"session.list_user_commands","arguments":{"format":"json"}}`)
	if listErr != nil {
		t.Fatal(listErr)
	}
	listResult, _ := listedCommands["result"].(map[string]any)
	if listResult == nil || listResult["isError"] == true {
		t.Fatalf("list commands: %v", listedCommands)
	}
	// The worker never lists them.
	r, err := call("tok-worker", "tools/list")
	if err != nil || (slices.Contains(names(r), "session.register_user_command") || slices.Contains(names(r), "session.list_user_commands")) {
		t.Fatalf("the worker's list: %v %v", names(r), err)
	}
}

// TestHostedConnectionsNeverWaitInAccept: building a session is instant
// whatever the user commands' readiness is; only the lookup of a lead waits, so
// a connection with no conversation or a worker never does either.
func TestHostedConnectionsNeverWaitInAccept(t *testing.T) {
	f := newCallerBindingFixture(t)
	f.host.userCmdsReady = make(chan struct{})
	holdUserCommandsWaitPastBudget(t)
	for name, conversation := range map[string]string{"lead": f.lead, "worker": f.worker, "none": ""} {
		hello := f.hello
		hello.Conversation = conversation
		done := make(chan struct{})
		go func() {
			defer close(done)
			if session, err := f.host.Accept(hello); err == nil {
				if s, ok := session.(*proxyMCPSession); ok {
					s.server.Close()
				}
			}
		}()
		// The user commands never settle here and a lead's discovery budget
		// outlasts the wait budget, so an Accept that waited for them would
		// block until the global wait budget fails it.
		wstestutil.WaitSignal(t, "Accept for "+name+" without waiting for the user commands", done)
	}
	// A worker's and a plain connection's lookup never waits either.
	for _, conversation := range []string{f.worker, ""} {
		start := time.Now()
		if host := f.host.userCommandsFor(conversation)(); host != nil || time.Since(start) > time.Second {
			t.Fatalf("conversation %q: lookup %v after %v", conversation, host, time.Since(start))
		}
	}
}

// holdUserCommandsWaitPastBudget makes a hosted lead's discovery wait on the
// unsettled user commands for longer than the global wait budget, so a call
// that wrongly waits for them fails its positive wait instead of returning
// once the production budget ends. Set it before any connection is built.
func holdUserCommandsWaitPastBudget(t *testing.T) {
	t.Helper()
	old := userCommandsReadyWait
	userCommandsReadyWait = 2 * time.Until(wstestutil.WaitDeadline(t))
	t.Cleanup(func() { userCommandsReadyWait = old })
}

// bindingAgents is the fixture's runner whose lead check binds the user commands
// as a side effect, as the daemon's start does at any instant.
type bindingAgents struct {
	*wsagent.Runner
	bind func()
}

func (a bindingAgents) ComposerOpen(id string) (uint64, error) {
	gen, err := a.Runner.ComposerOpen(id)
	a.bind()
	return gen, err
}

// TestUserCommandsLookupReportsACommandsBoundWhileTheBudgetExpires: a lead's
// discovery whose wait budget is already spent still reports the user commands
// the daemon bound while it checked the lead, instead of an unavailable answer.
func TestUserCommandsLookupReportsACommandsBoundWhileTheBudgetExpires(t *testing.T) {
	f := newCallerBindingFixture(t)
	u, err := openUserCommands(t.TempDir(), f.runner, nil, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	f.host.userCmdsReady = make(chan struct{})
	f.host.agents = bindingAgents{Runner: f.runner, bind: func() { f.host.userCmds.Store(u) }}
	old := userCommandsReadyWait
	userCommandsReadyWait = time.Nanosecond
	t.Cleanup(func() { userCommandsReadyWait = old })
	lookup := f.host.userCommandsFor(f.lead)
	// The lookup's budget ends userCommandsReadyWait after its creation, which
	// precedes created; wait until the clock has provably passed it.
	created := time.Now()
	wstestutil.Wait(t, "the lookup's wait budget is spent", func() (bool, string) {
		elapsed := time.Since(created)
		return elapsed > userCommandsReadyWait, "elapsed " + elapsed.String()
	})
	if host := lookup(); host == nil {
		t.Fatal("a store bound during the lead check was not reported once the budget was spent")
	}
}
