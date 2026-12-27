package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// shortStartWait bounds a token's wait for its process's start for one
// test.
func shortStartWait(t *testing.T) {
	restore := mcpStartWait
	mcpStartWait = 100 * time.Millisecond
	t.Cleanup(func() { mcpStartWait = restore })
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// TestMCPTokenIssueReissueAndVoid: a start draws a token that resolves,
// once its process reports its start, to that process's hello; the next
// start, the process's end, or the conversation's close voids it; a token
// is one conversation's alone; a rejoin restores the recorded one.
func TestMCPTokenIssueReissueAndVoid(t *testing.T) {
	shortStartWait(t)
	h := newHarness(t, map[string]string{"chat": chatProfile})
	r := h.runner
	if s := r.attachMCP("c1", "", nil, "/w", 0, BackendAgy); s != nil {
		t.Fatalf("with no endpoint there is no HTTP session to give: %+v", s)
	}
	r.SetEndpoint("http://127.0.0.1:7/")
	env := map[string]string{EnvAllowedTools: "tickets.query"}
	s1 := r.attachMCP("c1", "", env, "/w", 0, BackendAgy)
	if s1 == nil || s1.URL != "http://127.0.0.1:7"+wsdashboard.ProxyHTTPPath || len(s1.Token) != 64 {
		t.Fatalf("a start gets the route and a fresh token: %+v", s1)
	}
	if _, _, ok := r.ResolveMCPToken(s1.Token); ok {
		t.Fatalf("a token whose process never reported its start does not resolve")
	}

	// A resolution waits for the start.
	resolved := make(chan wsdashboard.ProxyHello, 1)
	restore := mcpStartWait
	mcpStartWait = 5 * time.Second
	go func() {
		if hello, _, ok := r.ResolveMCPToken(s1.Token); ok {
			resolved <- hello
		}
		close(resolved)
	}()
	time.Sleep(20 * time.Millisecond)
	s1.Started([]string{"PATH=/bin", EnvMCPSessionURL + "=" + s1.URL, EnvMCPSessionToken + "=" + s1.Token}, 4242)
	var hello wsdashboard.ProxyHello
	select {
	case got, ok := <-resolved:
		if !ok {
			t.Fatal("the waiting resolution failed")
		}
		hello = got
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting resolution never returned")
	}
	mcpStartWait = restore
	if hello.OwnerPID != 4242 || hello.Harness != BackendAgy || hello.Env["WS_MCP_HARNESS_PID"] != "4242" || hello.Cwd != "/w" || hello.Env[EnvAllowedTools] != "tickets.query" || hello.Env["PATH"] != "/bin" {
		t.Fatalf("the hello is the started process's: %+v", hello)
	}
	if _, has := hello.Env[EnvMCPSessionToken]; has {
		t.Fatalf("the session's credentials are not its server's: %v", hello.Env)
	}
	s1.Started([]string{"PATH=/other"}, 1)
	again, void1, ok := r.ResolveMCPToken(s1.Token)
	if !ok || again.OwnerPID != 4242 || again.Env["PATH"] != "/bin" {
		t.Fatalf("a second start report changes nothing: %+v %v", again, ok)
	}

	// The next start voids the last one's token.
	s2 := r.attachMCP("c1", "", env, "/w", 0, BackendAgy)
	if s2 == nil || s2.Token == s1.Token {
		t.Fatalf("each start draws its own token: %+v", s2)
	}
	if !isClosed(void1) {
		t.Fatal("a re-issued conversation's old token is void")
	}
	if _, _, ok := r.ResolveMCPToken(s1.Token); ok {
		t.Fatal("a void token does not resolve")
	}
	s1.Started(nil, 9)
	if _, _, ok := r.ResolveMCPToken(s2.Token); ok {
		t.Fatal("the old session's start report is not the new one's")
	}
	s2.Started(nil, 0)
	_, void2, ok := r.ResolveMCPToken(s2.Token)
	if !ok {
		t.Fatal("the new token resolves")
	}

	// Another conversation's token is its own; the process's end voids only
	// its conversation's.
	s3 := r.attachMCP("c2", "", env, "/w2", 0, BackendAgy)
	s3.Started(nil, 0)
	r.revokeToken("c1")
	if !isClosed(void2) {
		t.Fatal("the process's end voids its token")
	}
	if _, _, ok := r.ResolveMCPToken(s3.Token); !ok {
		t.Fatal("another conversation's token is untouched")
	}

	// A rejoin restores the recorded token, even before an endpoint is set;
	// the recorded PID stands in for one the backend cannot report.
	r.SetEndpoint("")
	s4 := r.attachMCP("c3", "recorded-token", env, "/w3", 99, BackendAgy)
	if s4 == nil || s4.Token != "recorded-token" {
		t.Fatalf("a rejoin keeps its process's token: %+v", s4)
	}
	s4.Started([]string{"PATH=/bin"}, 0)
	if hello, _, ok := r.ResolveMCPToken("recorded-token"); !ok || hello.OwnerPID != 99 || hello.Harness != BackendAgy || hello.Env["WS_MCP_HARNESS_PID"] != "99" {
		t.Fatalf("the restored token resolves with the recorded PID: %+v %v", hello, ok)
	}
	for _, token := range []string{"", "unknown"} {
		if _, _, ok := r.ResolveMCPToken(token); ok {
			t.Fatalf("token %q resolves", token)
		}
	}
}

// TestMCPTokenVoidEndsAWaitingResolution: a token voided while a
// resolution waits for its start fails that resolution at once.
func TestMCPTokenVoidEndsAWaitingResolution(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.SetEndpoint("http://127.0.0.1:7")
	s := h.runner.attachMCP("c1", "", nil, "/w", 0, BackendAgy)
	done := make(chan bool, 1)
	go func() {
		_, _, ok := h.runner.ResolveMCPToken(s.Token)
		done <- ok
	}()
	time.Sleep(20 * time.Millisecond)
	h.runner.revokeToken("c1")
	select {
	case ok := <-done:
		if ok {
			t.Fatal("a token voided before its start resolved")
		}
	case <-time.After(time.Second):
		t.Fatal("the void did not end the waiting resolution")
	}
}

// TestMCPHelloIsTheLaunchersHello: the hello a token resolves to is the
// one the stdio launcher would send from the same harness: the harness's
// environment under the entry's, the harness PID, the runtime binary, and
// the project root and harness the entry names.
func TestMCPHelloIsTheLaunchersHello(t *testing.T) {
	t.Parallel()
	harness := []string{"PATH=/bin", "SHARED=harness", "WS_MCP_PROJECT_ROOT=/inherited", "NOEQUALS",
		EnvMCPSessionURL + "=http://x" + wsdashboard.ProxyHTTPPath, EnvMCPSessionToken + "=secret"}
	entry := map[string]string{"SHARED": "entry", "WS_MCP_PROJECT_ROOT": "/project", "WS_MCP_HARNESS": "claude", "BLANK": ""}
	hello := mcpHello(harness, entry, "/cwd", 321, "0.50.2")
	exe, _ := os.Executable()
	want := map[string]string{"PATH": "/bin", "SHARED": "entry", "WS_MCP_PROJECT_ROOT": "/project", "WS_MCP_HARNESS": "claude", "BLANK": "",
		"WS_MCP_HARNESS_PID": "321", "WS_MCP_RUNTIME_BINARY": exe}
	if len(hello.Env) != len(want) {
		t.Fatalf("env = %v, want %v", hello.Env, want)
	}
	for k, v := range want {
		if got, ok := hello.Env[k]; !ok || got != v {
			t.Fatalf("env[%s] = %q (%v), want %q", k, got, ok, v)
		}
	}
	if hello.Protocol != wsdashboard.ProxyProtocol || hello.Mode != wsdashboard.ProxyModeMCP || hello.Cwd != "/cwd" || hello.ProjectRoot != "/project" ||
		hello.Harness != "claude" || hello.OwnerPID != 321 || hello.Version != "0.50.2" || len(hello.Argv) != 0 {
		t.Fatalf("hello = %+v", hello)
	}
}

// TestMCPSessionEnv: a harness with a session gets its credentials; one
// without gets them blank, so none a parent left behind is inherited.
func TestMCPSessionEnv(t *testing.T) {
	t.Parallel()
	parent := []string{"PATH=/bin", EnvMCPSessionURL + "=http://parent", EnvMCPSessionToken + "=parent-token"}
	got := mcpSessionEnv(parent, &MCPSession{URL: "http://x/mcp/session", Token: "mine"})
	slices.Sort(got)
	if want := []string{"PATH=/bin", EnvMCPSessionToken + "=mine", EnvMCPSessionURL + "=http://x/mcp/session"}; !slices.Equal(got, want) {
		t.Fatalf("with a session: %q, want %q", got, want)
	}
	got = mcpSessionEnv(parent, nil)
	slices.Sort(got)
	if want := []string{"PATH=/bin", EnvMCPSessionToken + "=", EnvMCPSessionURL + "="}; !slices.Equal(got, want) {
		t.Fatalf("without a session: %q, want %q", got, want)
	}
}

// TestClaudeWorkerMCPOverHTTP: a Claude worker with an HTTP session gets
// ws as an HTTP server, and the backend reports the started process to the
// session. A new enough claude reads the bearer from a private config file and
// has no session variables; an older one expands it from its environment.
// The token is in neither case in its arguments.
func TestClaudeWorkerMCPOverHTTP(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	for _, tc := range []struct {
		name, version string
		fileCarrier   bool
	}{
		{"file_carrier", "2.1.358 (Claude Code)", true},
		{"env_fallback", "2.1.357 (Claude Code)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake, out, outEnv := standin(t)
			spec := claudeSpec(t, `{"backend":"claude","tools":["Read"],"ws_tools":["tickets.query"],"mcp_servers":{"docs":{"command":"docs-mcp"}}}`)
			spec.Root, spec.Dir = t.TempDir(), t.TempDir()
			// Both cases run one stand-in binary, so each needs its own cache.
			spec.shardVersions = &shardVersionCache{}
			spec.WSMCP = &MCPCommand{Command: "/bin/ws-mcp", Env: map[string]string{EnvAllowedTools: "tickets.query"}}
			const token = "0123456789abcdef-session-token"
			type started struct {
				env []string
				pid int
			}
			reports := make(chan started, 2)
			spec.MCPSession = &MCPSession{URL: "http://127.0.0.1:7" + wsdashboard.ProxyHTTPPath, Token: token,
				Started: func(env []string, pid int) { reports <- started{env, pid} }}
			spec.Env = []string{"PATH=" + os.Getenv("PATH"), EnvMCPSessionToken + "=parent-token", outEnv, standinVersionEnv + "=" + tc.version}

			proc, err := ClaudeBackend{Command: fake}.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = proc.Close() })
			wstestutil.Wait(t, "the stand-in claude's records", func() (bool, string) {
				_, err := os.Stat(filepath.Join(out, "ready"))
				return err == nil, "no ready file"
			})
			read := func(name string) string {
				raw, err := os.ReadFile(filepath.Join(out, name))
				if err != nil {
					t.Fatal(err)
				}
				return string(raw)
			}
			args := strings.Split(read("args"), "\x00")
			if strings.Contains(read("args"), token) {
				t.Fatal("the token is not in the harness's arguments")
			}
			mcp, _ := flagValue(args, "--mcp-config")
			raw, bearer, path := []byte(mcp), "${"+EnvMCPSessionToken+"}", ""
			if tc.fileCarrier {
				path, bearer = mcp, token
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() || !isPrivate(info) {
					t.Fatalf("--mcp-config names a private file: %q %v %v", path, info, err)
				}
				if raw, err = os.ReadFile(path); err != nil {
					t.Fatal(err)
				}
			}
			var cfg struct {
				MCPServers map[string]map[string]any `json:"mcpServers"`
			}
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			ws := cfg.MCPServers[ReservedMCPServer]
			headers, _ := ws["headers"].(map[string]any)
			if ws["type"] != "http" || ws["url"] != spec.MCPSession.URL || headers["Authorization"] != "Bearer "+bearer || ws["command"] != nil {
				t.Fatalf("ws is the HTTP route with the carrier's bearer: %v", ws)
			}
			if cfg.MCPServers["docs"]["command"] != "docs-mcp" || !slices.Contains(args, "--strict-mcp-config") {
				t.Fatalf("the profile's own servers stay, under the strict config: %v", args)
			}

			var report started
			select {
			case report = <-reports:
			default:
				t.Fatal("the backend never reported the start")
			}
			if report.pid <= 0 || len(reports) != 0 {
				t.Fatalf("one start, one report with its PID: pid %d", report.pid)
			}
			for what, env := range map[string][]string{"process": strings.Split(read("env"), "\n"), "start report": report.env} {
				if slices.Contains(env, EnvMCPSessionToken+"=parent-token") {
					t.Fatalf("the %s environment inherited the parent's token", what)
				}
				if tc.fileCarrier {
					for _, kv := range env {
						name, _, _ := strings.Cut(kv, "=")
						if strings.EqualFold(name, EnvMCPSessionToken) || strings.EqualFold(name, EnvMCPSessionURL) {
							t.Fatalf("the %s environment carries %s", what, name)
						}
					}
				} else if !slices.Contains(env, EnvMCPSessionToken+"="+token) || !slices.Contains(env, EnvMCPSessionURL+"="+spec.MCPSession.URL) {
					t.Fatalf("the %s environment carries its own session: %q", what, env)
				}
			}

			proc.Close()
			if path != "" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("Close leaves the config file: %v", err)
				}
			}
		})
	}
}

// TestClaudeWorkerRunsOverHTTP: a runner with an endpoint starts a Claude
// worker's ws-mcp over the HTTP route; its token resolves to the worker's
// allowlist and working directory, and its process's end voids it.
func TestClaudeWorkerRunsOverHTTP(t *testing.T) {
	t.Parallel()
	if suiteBackend != BackendClaude {
		t.Skip("the HTTP session is Claude's")
	}
	h := newHarness(t, map[string]string{"chat": `{"backend":"claude","ws_tools":["tickets.query"]}`})
	h.endpoint = "http://127.0.0.1:1"
	h.runner.SetEndpoint(h.endpoint)
	c := h.create("chat")
	if _, err := h.runner.Send(c.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	spec := h.backend.waitProcStart(t, 0)
	s := spec.MCPSession
	if s == nil || s.URL != h.endpoint+wsdashboard.ProxyHTTPPath || s.Token == "" || spec.WSMCP == nil {
		t.Fatalf("the worker's ws-mcp goes over HTTP: %+v", s)
	}
	s.Started([]string{"PATH=/bin"}, 777)
	hello, void, ok := h.runner.ResolveMCPToken(s.Token)
	if !ok || hello.Env[EnvAllowedTools] != "tickets.query,compact" || hello.Env[EnvNoDashboard] != "1" || hello.OwnerPID != 777 || !sameDir(hello.Cwd, h.root) {
		t.Fatalf("the token resolves to the worker's ws-mcp context: %+v %v", hello, ok)
	}
	if cs, ok := h.runner.ResolveCredentialToken(s.Token); !ok || cs.Lead || cs.Permitted || cs.Conversation != c.ID {
		t.Fatalf("a worker is background use, and its harness gets no provider credential: %+v %v", cs, ok)
	}
	raw, err := readFile(recordPath(wsdashboard.SessionDir(h.dir, c.ID)))
	if err != nil || strings.Contains(string(raw), s.Token) {
		t.Fatalf("a worker's token is never persisted: %v", err)
	}
	h.backend.proc(0).exit()
	if !isClosed(void) {
		t.Fatal("the worker's end voids its token")
	}

	// Without an endpoint the worker keeps its stdio server.
	h.runner.SetEndpoint("")
	if _, err := h.runner.Send(c.ID, "again"); err != nil {
		t.Fatal(err)
	}
	if spec := h.backend.waitProcStart(t, 1); spec.MCPSession != nil || spec.WSMCP == nil || spec.WSMCP.Command != "/bin/ws-mcp" {
		t.Fatalf("no endpoint, the stdio server: %+v", spec)
	}
}

// startAt starts a runner whose daemon serves at endpoint, as a daemon
// start does (the endpoint is set before Start).
func (h *leadHarness) startAt(endpoint string) {
	h.runner = NewRunner(h.opts)
	h.runner.onScanned = h.onScanned
	h.runner.SetEndpoint(endpoint)
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	if h.execJobs != nil {
		h.runner.BindExecJobs(h.execJobs)
	}
	h.t.Cleanup(h.runner.Close)
}

// TestClaudeLeadMCPOverHTTP: a hosted Claude lead loads no bundle; its ws
// server is the daemon's HTTP route, its token lives in its environment
// and its record, a later daemon that rejoins the process restores the
// token, and the process's end voids and forgets it.
func TestClaudeLeadMCPOverHTTP(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "python3", Args: []string{"launcher.py", "serve", "--stdio"},
			Env: map[string]string{"WS_RSRC_ROOT": filepath.Join(bundle, "rsrc"), "WS_MCP_PROJECT_ROOT": root}}, nil
	}
	const endpoint = "http://127.0.0.1:1"
	h.startAt(endpoint)
	id, holder := h.runLead("one")
	spawn := h.holders.spawned(holder)
	if server := leadMCPServer(t, spawn.Argv); server["type"] != "http" || server["url"] != endpoint+wsdashboard.ProxyHTTPPath {
		t.Fatalf("the lead's ws server is the daemon's HTTP route: %v", server)
	}
	if slices.Contains(spawn.Argv, "--plugin-dir") || slices.Contains(spawn.Argv, "--strict-mcp-config") {
		t.Fatalf("a lead loads no bundle and keeps its own MCP servers: %q", spawn.Argv)
	}
	token := spawn.Env[EnvMCPSessionToken]
	if len(token) != 64 || spawn.Env[EnvMCPSessionURL] != endpoint+wsdashboard.ProxyHTTPPath || strings.Contains(strings.Join(spawn.Argv, " "), token) {
		t.Fatalf("the token is in the lead's environment only: %v", spawn.Env)
	}
	rec := h.record(id)
	if rec.MCPToken != token {
		t.Fatalf("a held lead's token is recorded for its rejoin: %q", rec.MCPToken)
	}
	hello, _, ok := h.runner.ResolveMCPToken(token)
	if !ok || hello.OwnerPID != rec.HostPID || hello.Env["WS_MCP_HARNESS_PID"] != strconv.Itoa(rec.HostPID) ||
		hello.Env[EnvHostedSession] != "1" || hello.Env[EnvHostedSessionKey] != rec.WSKey || hello.Env[EnvAllowedTools] != "" ||
		hello.Env["WS_RSRC_ROOT"] != filepath.Join(bundle, "rsrc") || !sameDir(hello.ProjectRoot, h.root) {
		t.Fatalf("the token resolves to the hosted lead's ws-mcp context: %+v %v", hello, ok)
	}
	if cs, ok := h.runner.ResolveCredentialToken(token); !ok || !cs.Lead || cs.Permitted {
		t.Fatalf("a hosted lead is no background use, and its harness gets no provider credential: %+v %v", cs, ok)
	}

	// The next daemon rejoins the process and restores its token.
	h.runner.Close()
	h.holders.restart()
	h.startAt(endpoint)
	eventually(t, "the token to be restored", func() bool {
		hello, _, ok := h.runner.ResolveMCPToken(token)
		return ok && hello.OwnerPID == rec.HostPID && hello.Env[EnvHostedSessionKey] == rec.WSKey
	})
	if h.holders.opCount("spawn") != 1 {
		t.Fatalf("a rejoin starts no process: %v", h.holders.opList())
	}
	_, void, _ := h.runner.ResolveMCPToken(token)

	// The process's end voids the token and forgets it.
	h.holders.exit(holder, 0)
	if !isClosed(void) {
		t.Fatal("the lead's end voids its token")
	}
	eventually(t, "the record to forget the token", func() bool { return h.record(id).MCPToken == "" })
}

// TestClaudeLeadMCPRouteMovedRestarts: a later daemon that serves another
// route (it listens on another port) does not restore the token the
// process sends to the old one; the process restarts at its first idle
// point with a new token on the new route.
func TestClaudeLeadMCPRouteMovedRestarts(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "python3", Args: []string{"launcher.py", "serve", "--stdio"},
			Env: map[string]string{"WS_RSRC_ROOT": filepath.Join(bundle, "rsrc"), "WS_MCP_PROJECT_ROOT": root}}, nil
	}
	const before, after = "http://127.0.0.1:1", "http://127.0.0.1:2"
	h.startAt(before)
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)
	token := h.record(id).MCPToken
	if rec := h.record(id); token == "" || rec.MCPURL != before+wsdashboard.ProxyHTTPPath {
		t.Fatalf("the lead's route is recorded with its token: %+v", rec)
	}

	h.runner.Close()
	h.holders.restart()
	h.startAt(after)
	eventually(t, "the restart", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	eventually(t, "the new process", func() bool { st := h.state(id); return st.Process && h.holder(id) != holder })
	spawn := h.holders.spawned(h.holder(id))
	fresh := spawn.Env[EnvMCPSessionToken]
	if fresh == "" || fresh == token || spawn.Env[EnvMCPSessionURL] != after+wsdashboard.ProxyHTTPPath {
		t.Fatalf("the new process gets a new token on the new route: %v", spawn.Env)
	}
	if rec := h.record(id); rec.MCPToken != fresh || rec.MCPURL != after+wsdashboard.ProxyHTTPPath {
		t.Fatalf("the record holds the new process's: %+v", rec)
	}
	if _, _, ok := h.runner.ResolveMCPToken(token); ok {
		t.Fatal("the old route's token is not restored")
	}
	if _, _, ok := h.runner.ResolveMCPToken(fresh); !ok {
		t.Fatal("the new token resolves")
	}
}

// leadLauncher is a ws-mcp command resolver whose launcher belongs to
// bundle, counting its calls.
func leadLauncher(bundle string, calls *atomic.Int32) func(string) (MCPCommand, error) {
	return func(root string) (MCPCommand, error) {
		calls.Add(1)
		return MCPCommand{Command: "python3", Args: []string{"launcher.py", "serve", "--stdio"}, Plugin: bundle, PluginWarning: "launcher note",
			Env: map[string]string{"WS_RSRC_ROOT": filepath.Join(bundle, "rsrc"), "WS_MCP_PROJECT_ROOT": root}}, nil
	}
}

// editRecord rewrites id's record on disk as another daemon's write would,
// while no runner holds it.
func (h *leadHarness) editRecord(id string, edit func(members map[string]any)) {
	h.t.Helper()
	path := recordPath(wsdashboard.SessionDir(h.dir, id))
	raw, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	var members map[string]any
	if err := json.Unmarshal(raw, &members); err != nil {
		h.t.Fatal(err)
	}
	edit(members)
	if raw, err = json.Marshal(members); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// TestClaudeLeadRecordsTheHelloItsLaunchResolved: a lead attached over
// HTTP runs the ws-mcp its command was resolved for, with that command's
// package note, and loads no bundle selected again at launch; its record
// keeps that hello's environment, and a later daemon rejoining the process
// restores it as recorded without resolving the command again (which may
// fail by then, or select another bundle).
func TestClaudeLeadRecordsTheHelloItsLaunchResolved(t *testing.T) {
	shortStartWait(t)
	leadBundledFixture(t, "wsflow") // the bundle a launch-time resolution selects
	launched := t.TempDir()
	writeLeadPluginFixture(t, filepath.Join(launched, ".claude-plugin", "plugin.json"), `{"name":"ws","version":"`+hostedPluginTestVersion+`"}`)
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(launched, &calls)
	const endpoint = "http://127.0.0.1:1"
	h.startAt(endpoint)
	id, holder := h.runLead("one")
	if argv := h.holders.spawned(holder).Argv; slices.Contains(argv, "--plugin-dir") || leadMCPServer(t, argv)["type"] != "http" {
		t.Fatalf("the lead loads no bundle; its ws server is the HTTP route: %q", argv)
	}
	rec := h.record(id)
	if rec.PluginWarning != "launcher note" || rec.MCPEnv["WS_RSRC_ROOT"] != filepath.Join(launched, "rsrc") || rec.MCPHolder != holder {
		t.Fatalf("the record keeps the launch's bundle note, hello and holder: %+v", rec)
	}
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)

	h.runner.Close()
	h.holders.restart()
	before := calls.Load()
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{}, errors.New("selection unreadable") }
	h.startAt(endpoint)
	eventually(t, "the token to be restored", func() bool {
		hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
		return ok && hello.Env["WS_RSRC_ROOT"] == filepath.Join(launched, "rsrc") && hello.OwnerPID == rec.HostPID
	})
	h.quiesce(id)
	if calls.Load() != before || h.holders.opCount("launch") != 1 || h.holders.opCount("stop") != 0 {
		t.Fatalf("a rejoin resolves nothing and starts nothing: %v", h.holders.opList())
	}
}

// TestClaudeLeadRejoinWithoutItsHelloRestarts: a recorded token whose
// hello the record does not hold is not restored; the process restarts at
// its first idle point with a new token.
func TestClaudeLeadRejoinWithoutItsHelloRestarts(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	const endpoint = "http://127.0.0.1:1"
	h.startAt(endpoint)
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)
	token := h.record(id).MCPToken

	h.runner.Close()
	h.holders.restart()
	h.editRecord(id, func(m map[string]any) { delete(m, "mcp_env") })
	h.startAt(endpoint)
	eventually(t, "the restart", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	eventually(t, "the new process", func() bool { st := h.state(id); return st.Process && h.holder(id) != holder })
	if fresh := h.record(id).MCPToken; fresh == "" || fresh == token {
		t.Fatalf("the new process has a new token: %q", fresh)
	}
	if _, _, ok := h.runner.ResolveMCPToken(token); ok {
		t.Fatal("a token without its hello is not restored")
	}
}

// TestClaudeLeadRejoinForgetsATokenAnotherStartLeft: a daemon that keeps
// the record's ws-mcp members without knowing them started the process
// again over the bundle's stdio server; the token they name was drawn for
// an earlier process, so a rejoin forgets it and restarts nothing.
func TestClaudeLeadRejoinForgetsATokenAnotherStartLeft(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	const endpoint = "http://127.0.0.1:1"
	h.startAt(endpoint)
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)
	token := h.record(id).MCPToken

	h.runner.Close()
	h.holders.restart()
	h.editRecord(id, func(m map[string]any) { m["mcp_holder_id"] = "holder-of-an-earlier-process" })
	h.startAt(endpoint)
	eventually(t, "the record to forget the token", func() bool {
		rec := h.record(id)
		return rec.MCPToken == "" && rec.MCPURL == "" && rec.MCPEnv == nil && rec.MCPHolder == ""
	})
	h.quiesce(id)
	if _, _, ok := h.runner.ResolveMCPToken(token); ok {
		t.Fatal("the earlier process's token is not restored")
	}
	if h.holders.opCount("launch") != 1 || h.holders.opCount("stop") != 0 || !h.state(id).Process {
		t.Fatalf("the process runs on, not restarted: %v", h.holders.opList())
	}
}

// TestClaudeLeadMCPRouteMovedRestartsAfterItsTurn: a stale route found at
// a rejoin while the process runs a turn restarts it once that turn ends,
// not before.
func TestClaudeLeadMCPRouteMovedRestartsAfterItsTurn(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	h.startAt("http://127.0.0.1:1")
	id, holder := h.runLead("one")
	h.holders.out(holder, stateLine(HarnessRunning), mcpInitLine(MCPConnected))
	eventually(t, "the turn", func() bool { return h.state(id).Status == StatusRunning })
	h.quiesce(id)

	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:2")
	eventually(t, "the rejoin", func() bool { st := h.state(id); return st.Process && st.Status == StatusRunning })
	h.quiesce(id)
	if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
		t.Fatalf("a running turn is not cut short: %v", h.holders.opList())
	}
	h.holders.out(holder, replyLine("u1", "ok"), resultLine(), stateLine(HarnessIdle))
	eventually(t, "the restart", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
}

// TestClaudeLeadTokenVoidOnFailedStartAndClose: a start whose process
// never runs voids the token it drew, and so does closing the
// conversation, which also forgets it in the record.
func TestClaudeLeadTokenVoidOnFailedStartAndClose(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	h.startAt("http://127.0.0.1:1")
	tokens := func() int {
		h.runner.mu.Lock()
		defer h.runner.mu.Unlock()
		return len(h.runner.mcpTokens)
	}

	h.holders.set(func() { h.holders.spawnErr = errors.New("no room") })
	failed := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(failed, "one")
	eventually(t, "the failed start", func() bool { return calls.Load() == 1 && h.state(failed).Error != "" })
	h.quiesce(failed)
	if n := tokens(); n != 0 {
		t.Fatalf("a failed start leaves %d live tokens", n)
	}
	h.holders.set(func() { h.holders.spawnErr = nil })

	id, _ := h.runLead("two")
	token := h.record(id).MCPToken
	_, void, ok := h.runner.ResolveMCPToken(token)
	if !ok {
		t.Fatal("the running lead's token resolves")
	}
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the close to void the token", func() bool { return isClosed(void) })
	eventually(t, "the record to forget it", func() bool { return h.record(id).MCPToken == "" })
	if n := tokens(); n != 0 {
		t.Fatalf("a closed lead leaves %d live tokens", n)
	}
}

// TestClaudeLeadStaleRouteFailedRestart: a stale route's restart that
// cannot start a process leaves the session without one, its error shown;
// the next message starts one on the new route.
func TestClaudeLeadStaleRouteFailedRestart(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	h.startAt("http://127.0.0.1:1")
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)

	h.runner.Close()
	h.holders.restart()
	h.holders.set(func() { h.holders.spawnErr = errors.New("no room") })
	const after = "http://127.0.0.1:2"
	h.startAt(after)
	eventually(t, "the failed restart", func() bool {
		st := h.state(id)
		return h.holders.opCount("stop "+holder) == 1 && !st.Process && st.Error != ""
	})
	h.quiesce(id)
	h.holders.set(func() { h.holders.spawnErr = nil })
	h.send(id, "two")
	eventually(t, "the new process", func() bool { st := h.state(id); return st.Process && h.holder(id) != holder })
	if rec := h.record(id); rec.MCPURL != after+wsdashboard.ProxyHTTPPath || rec.MCPToken == "" {
		t.Fatalf("the new process is on the new route: %+v", rec)
	}
}

// TestClaudeLeadRejoinBrokenMCPCurrentRouteWaitsForIdlePoint: a rejoined
// process whose ws-mcp route is still current (mcpStale == false) does not
// restart at replayDone for an existing broken MCP server; it takes held input
// on the rejoined process and restarts at the usual post-turn idle point.
func TestClaudeLeadRejoinBrokenMCPCurrentRouteWaitsForIdlePoint(t *testing.T) {
	shortStartWait(t)
	bundle := leadBundledFixture(t, "wsflow")
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(bundle, &calls)
	const endpoint = "http://127.0.0.1:1"
	h.startAt(endpoint)
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)

	h.runner.Close()
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.startAt(endpoint)
	wait(t, "the gated rejoin scan", entered)

	// Mark an MCP server broken on the rejoining conv before replayDone runs
	// while the ws-mcp route is still current, and hold a user message. Use a
	// server name not reported connected by turn 1's replay so mcpBroken stays
	// set when replayDone runs.
	const brokenServer = "broken-mcp"
	c := h.runner.conv(id)
	var stale bool
	c.do(func() {
		stale = c.mcpStale
		c.setStatus(func() { c.mcpBroken = []string{brokenServer} })
	})
	if stale {
		t.Fatal("same-endpoint rejoin must not mark the ws-mcp route stale")
	}
	h.send(id, "two")
	release()

	// Because the route is current, replayDone must not restart ahead of input:
	// the held message goes to the rejoined holder first.
	eventually(t, "rejoined holder takes held input", func() bool {
		return slices.Equal(h.userInputs(holder), append(h.envelopes("one"), withRejoinPosture(h.envelope("two"))))
	})
	if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 || h.holder(id) != holder {
		t.Fatalf("broken MCP on current route restarted at rejoin instead of waiting for idle: %v", h.holders.opList())
	}

	// Once that turn ends at its usual idle point, the broken MCP server
	// triggers the deferred restart.
	h.holders.out(holder, stateLine(HarnessRunning), replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
	eventually(t, "deferred restart at post-turn idle point", func() bool {
		return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2
	})
	eventually(t, "replacement process running", func() bool {
		st := h.state(id)
		return st.Process && h.holder(id) != holder
	})
}

// Without held input, replay finishing is itself the first idle point.
func TestClaudeLeadRejoinBrokenMCPCurrentRouteIdle(t *testing.T) {
	shortStartWait(t)
	h := newLeadHarness(t)
	var calls atomic.Int32
	h.opts.WSMCP = leadLauncher(leadBundledFixture(t, "wsflow"), &calls)
	h.startAt(initToolsEndpoint)
	id, holder := h.runLead("one")
	h.holders.out(holder, mcpTurn("u1", MCPConnected)...)
	h.idle(id)

	h.runner.Close()
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.startAt(initToolsEndpoint)
	wait(t, "the gated rejoin scan", entered)

	c := h.runner.conv(id)
	var current bool
	c.do(func() {
		current = c.replaying && !c.mcpStale
		c.setStatus(func() { c.mcpBroken = []string{"broken-mcp"} })
	})
	if !current {
		t.Fatal("expected a current route during replay")
	}
	release()
	eventually(t, "idle replacement without another send", func() bool {
		next := c.record().HolderID
		st := h.state(id)
		return next != "" && next != holder && st.Process && st.Status == StatusIdle
	})
	h.quiesce(id)
	if h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("expected one idle replacement: %v", h.holders.opList())
	}
}

type recordingMCPProcess struct {
	Process
	fileCalls int
	execCalls int
	submitted chan<- durableTurnInput
}

func (p *recordingMCPProcess) submitTurn(id, text string, _ []durableSteer, operator bool) error {
	if p.submitted != nil {
		p.submitted <- durableTurnInput{ID: id, Text: text, Operator: operator}
	}
	return p.Send(text)
}

func (p *recordingMCPProcess) recordFileCall(context.Context, wsfs.FileCall) error {
	p.fileCalls++
	return nil
}

func (p *recordingMCPProcess) recordExecLaunch(context.Context, execjob.ModelLaunch) (bool, error) {
	p.execCalls++
	return false, nil
}

func TestDurableMCPExecBindingTracksAuthorityAndRevocation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	r := NewRunner(Options{Dir: t.TempDir(), Backends: map[string]BackendRegistration{
		"fixture": {ProcessKind: ProcessDurable},
	}})
	r.SetEndpoint("http://127.0.0.1:1")
	rec := Record{ReplyID: "child", Backend: "fixture", Root: root}
	proc := &recordingMCPProcess{}
	c := &conv{r: r, rec: rec, proc: proc, workerPermissionLevel: PermissionWorkdirWrite}
	session := r.attachMCP(rec.ReplyID, "", nil, root, 0, rec.Backend)
	c.bindDurableMCP(session, rec, proc, PermissionWorkdirWrite)
	session.Started(nil, 0)
	hello, void, ok := r.ResolveMCPToken(session.Token)
	if !ok || hello.Conversation != rec.ReplyID || hello.RecordExecLaunch == nil {
		t.Fatal("the bearer did not resolve to its exec binding")
	}

	ctx := context.Background()
	launch := execjob.ModelLaunch{ID: "call", Tool: "exec.run", JobID: "job"}
	if _, err := hello.RecordExecLaunch(ctx, launch); err != nil || proc.execCalls != 1 {
		t.Fatalf("admitted launch = %v, recorder called %d times", err, proc.execCalls)
	}
	c.setStatus(func() { c.workerPermissionLevel = PermissionReadOnly })
	if _, err := hello.RecordExecLaunch(ctx, launch); err == nil || proc.execCalls != 1 {
		t.Fatal("the read-only session recorded a launch")
	}
	c.setStatus(func() { c.workerPermissionLevel = PermissionWorkdirWrite })
	r.revokeToken(rec.ReplyID)
	if _, err := hello.RecordExecLaunch(ctx, launch); !isClosed(void) || err == nil || proc.execCalls != 1 {
		t.Fatal("the revoked session recorded a launch")
	}

	// A worker bound at PermissionReadOnly (!LiveAuthority) records
	// daemon-allowlisted read-only exec launches on its durable token,
	// whereas a lead at PermissionReadOnly (LiveAuthority) stays refused.
	roRec := Record{ReplyID: "ro-child", Backend: "fixture", Root: root}
	roProc := &recordingMCPProcess{}
	roConv := &conv{r: r, rec: roRec, proc: roProc, workerPermissionLevel: PermissionReadOnly}
	roSession := r.attachMCP(roRec.ReplyID, "", nil, root, 0, roRec.Backend)
	roConv.bindDurableMCP(roSession, roRec, roProc, PermissionReadOnly)
	roSession.Started(nil, 0)
	roHello, _, ok := r.ResolveMCPToken(roSession.Token)
	if !ok || roHello.RecordExecLaunch == nil {
		t.Fatal("the read-only worker bearer did not resolve to its exec binding")
	}
	if _, err := roHello.RecordExecLaunch(ctx, launch); err != nil || roProc.execCalls != 1 {
		t.Fatalf("read-only worker launch = %v, recorder called %d times", err, roProc.execCalls)
	}

	leadRec := Record{ReplyID: "ro-lead", Backend: "fixture", Root: root, Lead: true, PermissionMode: string(PermissionReadOnly)}
	leadProc := &recordingMCPProcess{}
	leadConv := &conv{r: r, rec: leadRec, proc: leadProc}
	leadSession := r.attachMCP(leadRec.ReplyID, "", nil, root, 0, leadRec.Backend)
	leadConv.bindDurableMCP(leadSession, leadRec, leadProc, PermissionReadOnly)
	leadSession.Started(nil, 0)
	leadHello, _, ok := r.ResolveMCPToken(leadSession.Token)
	if !ok || leadHello.RecordExecLaunch == nil {
		t.Fatal("the read-only lead bearer did not resolve to its exec binding")
	}
	if _, err := leadHello.RecordExecLaunch(ctx, launch); err == nil || leadProc.execCalls != 0 {
		t.Fatalf("read-only lead recorded a launch: err=%v calls=%d", err, leadProc.execCalls)
	}
}

func TestDurableMCPFileBindingTracksLiveAuthorityAndRevocation(t *testing.T) {
	t.Parallel()
	root, cwd := t.TempDir(), t.TempDir()
	r := NewRunner(Options{Dir: t.TempDir(), Backends: map[string]BackendRegistration{
		"fixture": {ProcessKind: ProcessDurable, ProviderCredentials: true, Lifecycle: LifecyclePolicy{FileWriteTools: true}},
	}})
	r.SetEndpoint("http://127.0.0.1:1")
	rec := Record{ReplyID: "child", Backend: "fixture", Root: root, Cwd: cwd}
	proc := &recordingMCPProcess{}
	c := &conv{r: r, rec: rec, proc: proc, workerPermissionLevel: PermissionFull}
	ctx := context.Background()

	previous := r.attachMCP(rec.ReplyID, "", nil, cwd, 0, rec.Backend)
	previous.Started(nil, 0)
	external, _, ok := r.ResolveMCPToken(previous.Token)
	if !ok || external.FileWrites != nil {
		t.Fatal("an ordinary process token gained the durable file binding")
	}

	session := r.attachMCP(rec.ReplyID, "", nil, cwd, 0, rec.Backend)
	c.bindDurableMCP(session, rec, proc, PermissionFull)
	session.Started(nil, 0)
	hello, void, ok := r.ResolveMCPToken(session.Token)
	if !ok || hello.Conversation != rec.ReplyID || hello.FileWrites == nil {
		t.Fatal("the session's bearer did not resolve to its file binding")
	}
	if creds, ok := r.ResolveCredentialToken(session.Token); !ok || creds.Permitted {
		t.Fatal("the in-process model's MCP token grants provider credentials")
	}
	files := hello.FileWrites
	if files.Root != root || files.Cwd != cwd || files.CurrentAuthority() != wsfs.AuthorityFull || files.Record == nil {
		t.Fatal("the binding did not keep the trusted worktree and authority")
	}
	if err := files.Record(ctx, wsfs.FileCall{}); err != nil || proc.fileCalls != 1 {
		t.Fatalf("admitted file call = %v, recorder called %d times", err, proc.fileCalls)
	}

	c.setStatus(func() { c.workerPermissionLevel = PermissionWorkdirWrite })
	if files.CurrentAuthority() != wsfs.AuthorityWorkdirWrite {
		t.Fatal("the binding hid the new authority")
	}
	if err := files.Record(ctx, wsfs.FileCall{}); err == nil || proc.fileCalls != 1 {
		t.Fatal("the old full-authority binding accepted a new file intent")
	}

	r.revokeToken(rec.ReplyID)
	if !isClosed(void) || files.CurrentAuthority() != "" {
		t.Fatal("revocation did not void the binding")
	}
	if err := files.Record(ctx, wsfs.FileCall{}); err == nil || proc.fileCalls != 1 {
		t.Fatal("the revoked binding accepted a new file intent")
	}
}

type durableStartFixture struct {
	*fakeBackend
	submitted chan<- durableTurnInput
}

func (b durableStartFixture) Start(context.Context, StartSpec) (Process, error) {
	return nil, errors.New("the external start was selected")
}

func (b durableStartFixture) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.fakeBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &recordingMCPProcess{Process: p, submitted: b.submitted}, nil
}

func TestDurableWorkerStartsWithAuthenticatedMCPAndNoChild(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{"chat": `{"backend":"claude","ws_tools":["tickets.query"]}`})
	h.runner.Close()
	reg := h.config.Backends[suiteBackend]
	reg.Backend = durableStartFixture{fakeBackend: h.backend}
	reg.ProcessKind = ProcessDurable
	reg.Lifecycle.FileWriteTools = true
	h.config.Backends[suiteBackend] = reg
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	st := h.create("chat")
	if _, err := h.runner.Send(st.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	spec := h.backend.waitProcStart(t, 0)
	if spec.Holder != nil || len(spec.Env) != 0 || spec.MCPSession == nil {
		t.Fatal("start needs a bearer and no child launch context")
	}
	hello, void, ok := h.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok || hello.OwnerPID != 0 || hello.Conversation != st.ID || hello.FileWrites == nil ||
		hello.FileWrites.Record == nil || hello.Env[EnvAllowedTools] != "tickets.query,compact" {
		t.Fatal("durable start did not publish the installed process's MCP binding")
	}
	h.backend.proc(0).exit()
	if !isClosed(void) {
		t.Fatal("the durable process's end left its bearer valid")
	}
}

func TestDurableLeadStartsWithAuthenticatedMCPAndNoChild(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	backend := &fakeBackend{}
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = durableStartFixture{fakeBackend: backend}
	reg.ProcessKind = ProcessDurable
	reg.Lifecycle.FileWriteTools = true
	h.opts.Backends[BackendClaude] = reg
	h.opts.Holders = nil
	h.opts.WSMCP = func(string) (MCPCommand, error) {
		return MCPCommand{}, errors.New("the child launcher was selected")
	}
	h.opts.DaemonMCP = func(string) (MCPCommand, error) {
		return MCPCommand{Env: map[string]string{"FIXTURE_PACKAGE": "active"}}, nil
	}
	h.startAt("http://127.0.0.1:1")
	st := h.lead(BackendClaude, LeadOptions{})
	h.send(st.ID, "hello")
	spec := backend.waitProcStart(t, 0)
	if spec.Lead == nil || spec.MCPSession == nil || spec.Holder != nil || len(spec.Env) != 0 ||
		len(spec.Lead.Env) != 0 || spec.Lead.Spawned != nil || spec.Lead.WSMCP != nil {
		t.Fatal("durable lead should use the MCP binding without a child launcher")
	}
	hello, void, ok := h.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok || hello.Conversation != st.ID || hello.OwnerPID != 0 ||
		hello.Env["FIXTURE_PACKAGE"] != "active" || hello.Env[EnvHostedSessionKey] == "" ||
		hello.FileWrites == nil || hello.FileWrites.Record == nil {
		t.Fatal("durable lead did not publish the installed process's MCP binding")
	}
	if got := hello.FileWrites.CurrentAuthority(); got != wsfs.Authority(spec.PermissionLevel) {
		t.Errorf("MCP authority = %q, launch permission = %q", got, spec.PermissionLevel)
	}
	if rec := h.record(st.ID); rec.HolderID != "" || rec.MCPToken != "" {
		t.Fatal("lead history projection retained child launch state")
	}
	backend.proc(0).exit()
	if !isClosed(void) {
		t.Fatal("the durable lead's end left its bearer valid")
	}
}

func waitValue[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func TestDaemonSwapPendingRecoveryReadiness(t *testing.T) {
	t.Run("waits_for_restored_token_and_rejects_unknown_immediately", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)
		r.started.Store(true)
		r.SetEndpoint("http://127.0.0.1:7")
		const secretToken = "persisted-secret-token-a1b2c3d4"
		r.registerPendingMCPRecovery("c1", secretToken)

		// Unknown token must fail immediately without waiting for pending recovery.
		begin := time.Now()
		_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), "genuinely-unknown-token")
		if reason != "token unknown" || attemptID != "" || transient {
			t.Fatalf("unknown token = (reason=%q attempt=%q transient=%v), want token unknown / empty / false", reason, attemptID, transient)
		}
		if time.Since(begin) > time.Second {
			t.Fatalf("unknown token waited %v instead of failing immediately", time.Since(begin))
		}

		// Pending token enters lock-free wait and resolves once restored.
		entered := make(chan struct{})
		prevHook := mcpAfterMiss
		mcpAfterMiss = func() { close(entered) }
		t.Cleanup(func() { mcpAfterMiss = prevHook })

		type result struct {
			hello     wsdashboard.ProxyHello
			reason    string
			attemptID string
			transient bool
		}
		done := make(chan result, 1)
		go func() {
			hello, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), secretToken)
			done <- result{hello: hello, reason: reason, attemptID: attemptID, transient: transient}
		}()
		wait(t, "pending token recovery wait entry", entered)
		session := r.attachMCP("c1", secretToken, map[string]string{"X": "1"}, "/w", 77, BackendCodex)
		session.Started(nil, 77)

		got := waitValue(t, "pending token waiter after restoration", done)
		if got.reason != "" || got.transient || got.hello.Conversation != "c1" || got.hello.OwnerPID != 77 {
			t.Fatalf("restored token = %+v", got)
		}
		if !strings.HasPrefix(got.attemptID, "rec-") || strings.Contains(got.attemptID, secretToken) {
			t.Fatalf("invalid correlation attemptID = %q", got.attemptID)
		}
	})

	t.Run("failed_recovery_wakes_waiter_with_401", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)
		r.started.Store(true)
		const secretToken = "persisted-failed-token-e5f6"
		r.registerPendingMCPRecovery("c-fail", secretToken)

		entered := make(chan struct{})
		prevHook := mcpAfterMiss
		mcpAfterMiss = func() { close(entered) }
		t.Cleanup(func() { mcpAfterMiss = prevHook })

		type result struct {
			reason    string
			attemptID string
			transient bool
		}
		done := make(chan result, 1)
		go func() {
			_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), secretToken)
			done <- result{reason: reason, attemptID: attemptID, transient: transient}
		}()
		wait(t, "failed pending token recovery wait entry", entered)
		r.clearPendingMCPRecovery("c-fail")
		got := waitValue(t, "failed recovery waiter wakeup", done)
		if got.reason != "token unknown" || got.transient || !strings.HasPrefix(got.attemptID, "rec-") {
			t.Fatalf("failed recovery = %+v, want non-transient token unknown with rec- attempt ID", got)
		}
	})

	t.Run("context_cancellation_and_timeout_exit_cleanly", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)
		r.started.Store(true)
		const cancelToken = "persisted-cancel-token"
		r.registerPendingMCPRecovery("c-cancel", cancelToken)

		entered := make(chan struct{})
		prevHook := mcpAfterMiss
		mcpAfterMiss = func() { close(entered) }
		t.Cleanup(func() { mcpAfterMiss = prevHook })

		ctx, cancel := context.WithCancel(context.Background())
		type result struct {
			reason    string
			attemptID string
			transient bool
		}
		done := make(chan result, 1)
		go func() {
			_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(ctx, cancelToken)
			done <- result{reason: reason, attemptID: attemptID, transient: transient}
		}()
		wait(t, "cancel waiter recovery wait entry", entered)
		cancel()
		got := waitValue(t, "context cancellation recovery waiter wakeup", done)
		if got.reason != "request canceled" || !got.transient || !strings.HasPrefix(got.attemptID, "rec-") {
			t.Fatalf("canceled wait = %+v, want transient request canceled", got)
		}

		// Timeout while still pending returns transient 503 reason ("rejoin wait expired").
		mcpAfterMiss = nil
		prevWait := mcpRejoinWait
		mcpRejoinWait = 15 * time.Millisecond
		t.Cleanup(func() { mcpRejoinWait = prevWait })
		_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), cancelToken)
		if reason != "rejoin wait expired" || !transient || !strings.HasPrefix(attemptID, "rec-") {
			t.Fatalf("timeout wait = (reason=%q attempt=%q transient=%v), want transient rejoin wait expired", reason, attemptID, transient)
		}
		r.finishMCPRejoin()
		// After startup recovery pass cleanup, the token is no longer pending and fails 401 immediately.
		_, _, reason, attemptID, transient = r.ResolveMCPTokenContext(context.Background(), cancelToken)
		if reason != "token unknown" || attemptID != "" || transient {
			t.Fatalf("post-cleanup = (reason=%q attempt=%q transient=%v), want non-transient token unknown", reason, attemptID, transient)
		}
	})

	t.Run("process_start_wait_timeout_and_cancel_while_waiting_ready", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)
		r.started.Store(true)
		r.SetEndpoint("http://127.0.0.1:7")

		// Without recoveryAttemptID, expiring on t.ready returns non-transient
		// "process start wait expired" with empty attemptID.
		prevStartWait := mcpStartWait
		mcpStartWait = 15 * time.Millisecond
		t.Cleanup(func() { mcpStartWait = prevStartWait })

		const normalToken = "unstarted-normal-token"
		if session := r.attachMCP("c-ready-normal", normalToken, nil, "/w", 11, BackendCodex); session == nil {
			t.Fatal("attachMCP normal returned nil")
		}
		_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), normalToken)
		if reason != "process start wait expired" || attemptID != "" || transient {
			t.Fatalf("normal t.ready timeout = (reason=%q attempt=%q transient=%v), want process start wait expired / empty / false", reason, attemptID, transient)
		}

		// When attached through pending recovery before Started() runs, expiring on
		// t.ready keeps recoveryAttemptID and reports transient=true.
		const recoveringToken = "unstarted-recovering-token"
		r.registerPendingMCPRecovery("c-ready-rec", recoveringToken)
		enteredPending := make(chan struct{})
		prevMiss := mcpAfterMiss
		mcpAfterMiss = func() { close(enteredPending) }
		t.Cleanup(func() { mcpAfterMiss = prevMiss })

		type result struct {
			reason    string
			attemptID string
			transient bool
		}
		recDone := make(chan result, 1)
		go func() {
			_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(context.Background(), recoveringToken)
			recDone <- result{reason: reason, attemptID: attemptID, transient: transient}
		}()
		wait(t, "recovering t.ready wait entry into pending", enteredPending)
		mcpAfterMiss = nil
		if session := r.attachMCP("c-ready-rec", recoveringToken, nil, "/w", 12, BackendCodex); session == nil {
			t.Fatal("attachMCP recovering returned nil")
		}
		gotRec := waitValue(t, "recovering t.ready timeout result", recDone)
		if gotRec.reason != "process start wait expired" || !strings.HasPrefix(gotRec.attemptID, "rec-") || !gotRec.transient {
			t.Fatalf("recovering t.ready timeout = %+v, want process start wait expired / rec- / transient=true", gotRec)
		}

		// Request cancellation while blocked waiting on t.ready returns transient request canceled.
		mcpStartWait = 5 * time.Second
		const cancelReadyToken = "unstarted-cancel-ready-token"
		if session := r.attachMCP("c-ready-cancel", cancelReadyToken, nil, "/w", 13, BackendCodex); session == nil {
			t.Fatal("attachMCP cancel returned nil")
		}
		enteredStart := make(chan struct{})
		prevStartHook := mcpAfterStartWait
		mcpAfterStartWait = func() { close(enteredStart) }
		t.Cleanup(func() { mcpAfterStartWait = prevStartHook })

		ctx, cancel := context.WithCancel(context.Background())
		cancelDone := make(chan result, 1)
		go func() {
			_, _, reason, attemptID, transient := r.ResolveMCPTokenContext(ctx, cancelReadyToken)
			cancelDone <- result{reason: reason, attemptID: attemptID, transient: transient}
		}()
		wait(t, "t.ready wait entry", enteredStart)
		cancel()
		gotCancel := waitValue(t, "t.ready context cancel result", cancelDone)
		if gotCancel.reason != "request canceled" || gotCancel.attemptID != "" || !gotCancel.transient {
			t.Fatalf("t.ready cancel = %+v, want request canceled / empty / transient=true", gotCancel)
		}
	})

	t.Run("clears_wait_misses_when_kept_pending_survivors_resolve", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)
		r.started.Store(true)
		r.SetEndpoint("http://127.0.0.1:7")

		prevWait := mcpRejoinWait
		mcpRejoinWait = 10 * time.Millisecond
		t.Cleanup(func() { mcpRejoinWait = prevWait })

		const discardToken = "discard-wait-miss-token"
		const keptToken = "kept-wait-miss-token"
		const restoreKeptToken = "restore-kept-wait-miss-token"
		r.registerPendingMCPRecovery("c-discard", discardToken)
		r.registerPendingMCPRecovery("c-kept-fail", keptToken)
		r.registerPendingMCPRecovery("c-kept-restore", restoreKeptToken)

		for _, tok := range []string{discardToken, keptToken, restoreKeptToken} {
			_, _, reason, _, transient := r.ResolveMCPTokenContext(context.Background(), tok)
			if reason != "rejoin wait expired" || !transient {
				t.Fatalf("timeout miss for %s = (%q, %v), want rejoin wait expired / transient", tok, reason, transient)
			}
		}

		// Keep two conversations alive past startup publication while discarding c-discard.
		r.finishMCPRejoinWithActive(map[string]bool{
			"c-kept-fail":    true,
			"c-kept-restore": true,
		})

		r.mu.Lock()
		missesAfterStartup := len(r.mcpWaitMisses)
		r.mu.Unlock()
		if missesAfterStartup != 2 {
			t.Fatalf("mcpWaitMisses after discarding c-discard = %d, want 2 (c-discard cleared, kept survivors retained)", missesAfterStartup)
		}

		// Restoring c-kept-restore preserves its miss through attachMCP until takeMCPWaitMiss.
		if session := r.attachMCP("c-kept-restore", restoreKeptToken, nil, "/w", 21, BackendCodex); session == nil {
			t.Fatal("attachMCP restoreKeptToken returned nil")
		}
		if !r.takeMCPWaitMiss(restoreKeptToken) {
			t.Fatal("takeMCPWaitMiss(restoreKeptToken) = false after keep survival and attachMCP, want true")
		}

		// Failing the final kept entry clears the last miss entry and compacts the map.
		r.clearPendingMCPRecovery("c-kept-fail")
		r.mu.Lock()
		remainingMisses := len(r.mcpWaitMisses)
		missMapNil := r.mcpWaitMisses == nil
		pendingMapNil := r.mcpPending == nil
		r.mu.Unlock()
		if remainingMisses != 0 || !missMapNil || !pendingMapNil {
			t.Fatalf("post-survivor clear = (misses=%d missNil=%v pendingNil=%v), want 0 / true / true", remainingMisses, missMapNil, pendingMapNil)
		}
	})
}

func TestExternalLeadMCPAuthorityBinding(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"", companionRoleRigStudio} {
		t.Run("role="+role, func(t *testing.T) {
			root := t.TempDir()
			r := NewRunner(Options{Dir: t.TempDir(), Backends: BuiltinBackendRegistrations()})
			r.SetEndpoint("http://127.0.0.1:1")
			rec := Record{ReplyID: "lead", Backend: BackendClaude, Root: root, Lead: true, PermissionMode: "acceptEdits", CompanionRole: role}
			c := &conv{r: r, rec: rec, dir: t.TempDir()}
			session := r.attachMCP(rec.ReplyID, "", nil, root, 0, rec.Backend)
			c.bindExternalLeadMCP(session, rec)
			session.Started(nil, 1)
			hello, _, ok := r.ResolveMCPToken(session.Token)
			if !ok {
				t.Fatal("lead token did not resolve")
			}
			if role == companionRoleRigStudio {
				if hello.FileWrites != nil {
					t.Fatal("Studio lost its nil-binding fallback")
				}
				return
			}
			files := hello.FileWrites
			if files == nil || files.PerCallAuthority == nil || files.AuthorityForCall() != wsfs.AuthorityWorkdirWrite {
				t.Fatalf("pre-process binding = %+v", files)
			}
			if files.Authority != "" || files.CurrentAuthority != nil || files.HoldAuthority != nil || files.LiveAuthority || files.Approve != nil || files.Record != nil {
				t.Fatalf("external lead gained durable hooks: %+v", files)
			}
			level, release := files.PerCallAuthority(true)
			selection := r.permissionSlot(rec.ReplyID, c.dir)
			if level != wsfs.AuthorityWorkdirWrite {
				t.Fatalf("admitted level = %q", level)
			}
			if selection.admission.TryLock() {
				selection.admission.Unlock()
				t.Error("external lead write does not hold the permission admission lock")
			}
			release()
			if !selection.admission.TryLock() {
				t.Fatal("external lead write did not release admission")
			}
			selection.admission.Unlock()
			c.setStatus(func() { c.closed = true })
			if files.AuthorityForCall() != "" {
				t.Fatal("closed lead retained write authority")
			}
			c.setStatus(func() { c.closed = false })
			r.revokeToken(rec.ReplyID)
			if files.AuthorityForCall() != "" {
				t.Fatal("void token retained write authority")
			}
		})
	}
}

func TestCodexFileWritesPreapprovedAtWriteAuthority(t *testing.T) {
	t.Parallel()
	for _, lead := range []bool{false, true} {
		for _, level := range LeadPermissionLevels() {
			spec := StartSpec{PermissionLevel: level, MCPSession: &MCPSession{URL: "http://127.0.0.1:1"}, Profile: builtinProfile(t, AgentWorkerProfile(BackendCodex))}
			if lead {
				spec.Lead = &LeadSpec{}
			}
			cfg := codexThreadConfig(spec)
			server := cfg["mcp_servers"].(map[string]any)["ws"].(map[string]any)
			tools, _ := server["tools"].(map[string]any)
			for _, name := range []string{"fs.write", "fs.edit"} {
				entry, ok := tools[name].(map[string]any)
				if want := level != PermissionReadOnly; ok != want || ok && entry["approval_mode"] != "approve" {
					t.Fatalf("lead=%v level=%s approval %s = %v", lead, level, name, tools[name])
				}
				if slices.Contains(ChildSafeWSTools, name) {
					t.Fatalf("read-only allowlist contains %s", name)
				}
			}
			if _, _, err := codexStartMode(spec); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestExternalLeadFileWriteAdmissionOrdersPermissionLowering(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	h.startAt("http://127.0.0.1:1")
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite})
	h.send(st.ID, "start")
	rec := h.record(st.ID)
	hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || hello.FileWrites == nil {
		t.Fatal("lead has no file binding")
	}
	files := hello.FileWrites
	level, unlock := files.PerCallAuthority(true)
	var once sync.Once
	release := func() { once.Do(unlock) }
	lowered := make(chan struct{})
	var lowerErr error
	go func() {
		_, lowerErr = h.runner.SetPermissionLevel(st.ID, PermissionReadOnly)
		close(lowered)
	}()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "lowering completed before fixture cleanup", lowered) })
	admission := &h.runner.permissionSlot(st.ID, wsdashboard.SessionDir(h.dir, st.ID)).admission
	// TryRLock fails only once the lowering writer is queued, establishing
	// that the setter reached the same admission boundary as this write.
	wstestutil.Wait(t, "lowering queued behind admitted file write", func() (bool, string) {
		if admission.TryRLock() {
			admission.RUnlock()
			return false, "lowering has not reached admission"
		}
		return true, ""
	})
	select {
	case <-lowered:
		t.Fatal("lowering acknowledged before admitted write completed")
	default:
	}
	target := filepath.Join(rec.Root, "admitted.txt")
	raw, _ := json.Marshal(map[string]any{"path": target, "content": "admitted"})
	fs := wsfs.Files{Root: files.Root, Cwd: files.Cwd, Authority: level}
	if _, err := fs.Write(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	release()
	wstestutil.WaitSignal(t, "lowering acknowledged after admitted write", lowered)
	if lowerErr != nil {
		t.Fatal(lowerErr)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "admitted" {
		t.Fatalf("admitted file = %q, %v", data, err)
	}
	if files.AuthorityForCall() != wsfs.AuthorityReadOnly {
		t.Fatal("next file call did not observe lowering")
	}
}

func TestExternalWorkerMCPWriteAuthorityIsLaunchSnapshot(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Dir: t.TempDir()})
	r.SetEndpoint("http://127.0.0.1:1")
	rec := Record{ReplyID: "worker", Root: t.TempDir(), Backend: BackendClaude}
	c := &conv{r: r, rec: rec, dir: t.TempDir(), workerPermissionLevel: PermissionReadOnly}
	session := r.attachMCP(rec.ReplyID, "", map[string]string{EnvPermissionLevel: string(PermissionReadOnly)}, rec.Root, 0, rec.Backend)
	c.bindMCPFileWrites(session, rec, PermissionReadOnly)
	session.Started(nil, 1)
	hello, _, ok := r.ResolveMCPToken(session.Token)
	if !ok || hello.FileWrites == nil {
		t.Fatal("worker has no binding")
	}
	c.setStatus(func() { c.workerPermissionLevel = PermissionWorkdirWrite })
	files := hello.FileWrites
	if files.AuthorityForCall() != wsfs.AuthorityReadOnly || files.PerCallAuthority != nil || files.CurrentAuthority != nil || files.HoldAuthority != nil {
		t.Fatalf("pending elevation changed launch authority: %+v", files)
	}
}
