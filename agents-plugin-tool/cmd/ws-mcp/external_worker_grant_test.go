package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// directExecHolders runs real subprocesses in-process for execjob.Hosted so
// cmd/ws-mcp grant tests execute real commands across platforms without
// spawning external Python holders or polling with sleeps.
type directExecHolders struct {
	mu     sync.Mutex
	nextID atomic.Int64
	link   *hostedExecLink
	onExit func(wsholder.Descriptor, wsholder.Exit) error
	live   map[string]*directExecEntry
	wg     sync.WaitGroup
}

type directExecEntry struct {
	session json.RawMessage
	cmd     *exec.Cmd
}

func newDirectExecHolders(link *hostedExecLink) *directExecHolders {
	return &directExecHolders{
		link:   link,
		onExit: link.onExit(func(wsholder.Descriptor, wsholder.Exit) error { return nil }),
		live:   map[string]*directExecEntry{},
	}
}

func (h *directExecHolders) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	id := fmt.Sprintf("h-ext-%d", h.nextID.Add(1))
	h.mu.Lock()
	h.live[id] = &directExecEntry{session: slices.Clone(spec.Session)}
	h.mu.Unlock()
	return id, nil
}

func (h *directExecHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	if len(spec.Argv) == 0 {
		return wsholder.ChildStatus{}, errors.New("empty argv")
	}
	h.mu.Lock()
	entry := h.live[id]
	h.mu.Unlock()
	if entry == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		env := make([]string, 0, len(keys))
		for _, k := range keys {
			env = append(env, k+"="+spec.Env[k])
		}
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if len(spec.Input) > 0 {
		cmd.Stdin = bytes.NewReader(spec.Input)
	}
	if err := cmd.Start(); err != nil {
		return wsholder.ChildStatus{}, err
	}

	h.mu.Lock()
	if cur := h.live[id]; cur != nil {
		cur.cmd = cmd
	}
	session := slices.Clone(entry.session)
	h.mu.Unlock()

	pid := cmd.Process.Pid
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		waitErr := cmd.Wait()
		code := 0
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = 1
			}
		}
		var seq uint64
		if out := stdout.Bytes(); len(out) > 0 {
			seq++
			h.link.HolderEvent(id, wsholder.Event{Event: "output", Stream: "stdout", Seq: seq, Data: slices.Clone(out)})
		}
		if errOut := stderr.Bytes(); len(errOut) > 0 {
			seq++
			h.link.HolderEvent(id, wsholder.Event{Event: "output", Stream: "stderr", Seq: seq, Data: slices.Clone(errOut)})
		}
		seq++
		h.link.HolderEvent(id, wsholder.Event{Event: "exit", Seq: seq, ExitCode: &code})
		h.mu.Lock()
		delete(h.live, id)
		h.mu.Unlock()
		_ = h.onExit(wsholder.Descriptor{ID: id, Session: session}, wsholder.Exit{ExitCode: &code, Reason: "exit"})
	}()

	return wsholder.ChildStatus{State: "running", PID: pid}, nil
}

func (h *directExecHolders) Input(string, []byte, bool) error { return nil }
func (h *directExecHolders) Scan()                            {}
func (h *directExecHolders) Replay(string) error              { return nil }

func (h *directExecHolders) Stop(id string) error {
	h.mu.Lock()
	entry := h.live[id]
	delete(h.live, id)
	h.mu.Unlock()
	if entry != nil && entry.cmd != nil && entry.cmd.Process != nil {
		_ = entry.cmd.Process.Kill()
	}
	return nil
}

func (h *directExecHolders) List() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]wsholder.Info, 0, len(h.live))
	for id, entry := range h.live {
		out = append(out, wsholder.Info{ID: id, Attached: true, Session: slices.Clone(entry.session)})
	}
	return wsholder.Listing{Holders: out}
}

func (h *directExecHolders) Close() {
	h.mu.Lock()
	cmds := make([]*exec.Cmd, 0, len(h.live))
	for id, entry := range h.live {
		if entry.cmd != nil && entry.cmd.Process != nil {
			cmds = append(cmds, entry.cmd)
		}
		delete(h.live, id)
	}
	h.mu.Unlock()
	for _, cmd := range cmds {
		_ = cmd.Process.Kill()
	}
	h.wg.Wait()
}

// externalHTTPBackend is a ProcessExternal backend that calls MCPSession.Started
// during Start (matching real external harnesses that connect to the daemon's
// HTTP MCP endpoint during startup handshake before Start returns).
type externalHTTPBackend struct {
	starts      chan wsagent.StartSpec
	pid         int
	onHandshake func(wsagent.StartSpec)
}

// The lead fixture publishes events through Process.Events directly. Its
// holder host only satisfies runner startup/stop bookkeeping; it spawns no
// harness child and has no replay or attach stream to forward to sinks.
type externalLeadFSHolders struct{ *directExecHolders }

func (*externalLeadFSHolders) AddSink(wsholder.Sink) {}
func (*externalLeadFSHolders) Status(string) (wsholder.AttachInfo, error) {
	return wsholder.AttachInfo{}, wsholder.ErrUnknownHolder
}

var _ wsagent.HolderHost = (*externalLeadFSHolders)(nil)

type externalLeadFSProcess struct {
	*cliTokenProcess
	pid int
}

func (p *externalLeadFSProcess) HolderInfo() (string, int, bool) {
	return "external-lead-fixture", p.pid, true
}
func (*externalLeadFSProcess) HolderKilled() bool         { return false }
func (*externalLeadFSProcess) ReplayUntil(uint64, uint64) {}
func (*externalLeadFSProcess) StopError() error           { return nil }
func (*externalLeadFSProcess) Detach() bool               { return true }

func (b *externalHTTPBackend) Start(_ context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	if spec.Lead != nil && spec.Lead.Spawned != nil {
		spec.Lead.Spawned("external-lead-fixture", b.pid)
	}
	if spec.MCPSession != nil && spec.MCPSession.Started != nil {
		spec.MCPSession.Started(os.Environ(), b.pid)
	}
	if b.onHandshake != nil {
		b.onHandshake(spec)
	}
	b.starts <- spec
	p := &cliTokenProcess{events: make(chan wsagent.Event)}
	if spec.Lead != nil {
		return &externalLeadFSProcess{cliTokenProcess: p, pid: b.pid}, nil
	}
	return p, nil
}

type externalWorkerMCPClient struct {
	t      *testing.T
	url    string
	token  string
	client *http.Client
	nextID atomic.Int64
}

type externalMCPToolReply struct {
	Text    string
	IsError bool
	RPCErr  string
}

func newExternalWorkerMCPClient(t *testing.T, url, token string) *externalWorkerMCPClient {
	t.Helper()
	return &externalWorkerMCPClient{
		t:      t,
		url:    url,
		token:  token,
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}},
	}
}

func (c *externalWorkerMCPClient) post(body string) (int, string) {
	c.t.Helper()
	req, err := http.NewRequest(http.MethodPost, c.url, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func (c *externalWorkerMCPClient) initialize() {
	c.t.Helper()
	id := c.nextID.Add(1)
	code, raw := c.post(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.330"}}}`, id))
	if code != http.StatusOK || !strings.Contains(raw, `"ws-mcp"`) {
		c.t.Fatalf("initialize = %d %s", code, raw)
	}
	if code, raw := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		c.t.Fatalf("notifications/initialized = %d %s", code, raw)
	}
}

func (c *externalWorkerMCPClient) listTools() []string {
	c.t.Helper()
	id := c.nextID.Add(1)
	code, raw := c.post(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list","params":{}}`, id))
	if code != http.StatusOK {
		c.t.Fatalf("tools/list = %d %s", code, raw)
	}
	var env struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		c.t.Fatalf("tools/list unmarshal: %v\n%s", err, raw)
	}
	if env.Error != nil {
		c.t.Fatalf("tools/list RPC error: %s", env.Error.Message)
	}
	names := make([]string, 0, len(env.Result.Tools))
	for _, tool := range env.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func (c *externalWorkerMCPClient) callTool(name string, args map[string]any) externalMCPToolReply {
	c.t.Helper()
	id := c.nextID.Add(1)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		c.t.Fatal(err)
	}
	code, raw := c.post(string(payload))
	if code != http.StatusOK {
		c.t.Fatalf("tools/call %s = %d %s", name, code, raw)
	}
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		c.t.Fatalf("tools/call %s unmarshal: %v\n%s", name, err, raw)
	}
	if env.Error != nil {
		return externalMCPToolReply{IsError: true, RPCErr: env.Error.Message}
	}
	var text strings.Builder
	for _, part := range env.Result.Content {
		text.WriteString(part.Text)
	}
	return externalMCPToolReply{Text: text.String(), IsError: env.Result.IsError}
}

type externalGrantFixture struct {
	t       *testing.T
	root    string
	runner  *wsagent.Runner
	daemon  *wsdashboard.Daemon
	jobs    *execjob.Hosted
	holders *directExecHolders
	backend *externalHTTPBackend
	parent  wsagent.AgentCaller
}

func newExternalGrantFixture(t *testing.T, backendName string, enableCutover bool, onHandshake func(wsagent.StartSpec), leadHolders ...bool) *externalGrantFixture {
	t.Helper()
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	t.Setenv("WS_CONFIG_HOME", configHome)
	t.Setenv("WS_MCP_NO_AGENT", "")
	t.Setenv("WS_MCP_NO_DASHBOARD", "")
	t.Setenv(wsagent.EnvPermissionLevel, "")

	root := wstestutil.CanonicalTempDir(t)
	runGit(t, root, "init")

	cfg := wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", "provider/small", backendName, "low"); err != nil {
		t.Fatalf("SetGlobalAgentsTierForHarness: %v", err)
	}

	builtin := wsagent.BuiltinBackendRegistrations()
	reg, ok := builtin[backendName]
	if !ok {
		t.Fatalf("missing builtin backend registration for %s", backendName)
	}
	if reg.ProcessKind != wsagent.ProcessExternal {
		t.Fatalf("backend %s ProcessKind = %v, want ProcessExternal", backendName, reg.ProcessKind)
	}
	if !reg.WorkerHTTPMCP {
		t.Fatalf("backend %s WorkerHTTPMCP = false, want true", backendName)
	}
	if !reg.Lifecycle.FileWriteTools {
		t.Fatalf("backend %s FileWriteTools = false, want true", backendName)
	}

	backend := &externalHTTPBackend{starts: make(chan wsagent.StartSpec, 4), pid: os.Getpid(), onHandshake: onHandshake}
	reg.Backend = backend
	if enableCutover {
		// Keep ProcessExternal + WorkerHTTPMCP + real Lifecycle policy while
		// removing external binary version discovery so no real CLI is needed.
		reg.ExecCutover = &wsagent.ExecCutoverSupport{}
	} else {
		reg.ExecCutover = nil
	}
	regs := map[string]wsagent.BackendRegistration{backendName: reg}

	link := &hostedExecLink{}
	holders := newDirectExecHolders(link)
	var agentHolders wsagent.HolderHost
	if len(leadHolders) > 0 && leadHolders[0] {
		agentHolders = &externalLeadFSHolders{directExecHolders: holders}
	}
	keys := mcp.NewAgentKeyStore()
	runner := wsagent.NewRunner(wsagent.Options{
		Dir:           stateDir,
		Config:        cfg,
		Keys:          keys,
		LeadKeys:      keys,
		Holders:       agentHolders,
		DaemonVersion: version,
		Backends:      regs,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{
				Command: "unused",
				Env: map[string]string{
					"WS_CACHE_HOME":       cacheHome,
					"WS_CONFIG_HOME":      configHome,
					"WS_MCP_NO_AGENT":     "0",
					"WS_MCP_PROJECT_ROOT": root,
				},
			}, nil
		},
		Log: io.Discard,
	})
	runner.ExpectExecJobs()

	host := runnerProxyHost(t, runner)
	host.dir = stateDir

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:      stateDir,
		Home:     configHome,
		Port:     0,
		Version:  version,
		LockWait: 200 * time.Millisecond,
		Proxy:    host,
		Agents:   runner,
		Log:      io.Discard,
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	host.live.Store(d)

	jobs := openHostedExecWithHolders(stateDir, holders, runner, link, io.Discard, runner.ExecJobsChanged)
	if jobs == nil {
		d.Close()
		t.Fatal("openHostedExecWithHolders returned nil")
	}
	host.exec.Store(jobs)
	runner.BindExecJobs(jobs)

	t.Cleanup(func() {
		d.Close()
		holders.Close()
		if err := jobs.Close(); err != nil {
			t.Errorf("close hosted exec jobs: %v", err)
		}
	})

	return &externalGrantFixture{
		t:       t,
		root:    root,
		runner:  runner,
		daemon:  d,
		jobs:    jobs,
		holders: holders,
		backend: backend,
		parent:  wsagent.LeadCaller("extgrantlead", root, backendName, cfg),
	}
}

func (f *externalGrantFixture) waitStart() wsagent.StartSpec {
	f.t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(f.t, 0)))
	defer timer.Stop()
	select {
	case spec := <-f.backend.starts:
		return spec
	case <-timer.C:
		f.t.Fatal("timed out waiting for external worker backend Start")
		return wsagent.StartSpec{}
	}
}

func (f *externalGrantFixture) mcpURL() string {
	return "http://127.0.0.1:" + strconv.Itoa(f.daemon.Endpoint().Port) + wsdashboard.ProxyHTTPPath
}

func assertExternalWorkerWriteBinding(t *testing.T, hello wsdashboard.ProxyHello) {
	t.Helper()
	if hello.FileWrites == nil {
		t.Fatal("ResolveMCPToken hello.FileWrites = nil, want non-nil external write binding")
	}
	fw := hello.FileWrites
	if fw.Grants == nil {
		t.Fatal("external FileWrites.Grants = nil, want live grant reader")
	}
	if !filepath.IsAbs(fw.Root) || fw.Cwd != hello.Cwd || string(fw.Authority) != hello.Env[wsagent.EnvPermissionLevel] ||
		fw.CurrentAuthority != nil || fw.HoldAuthority != nil || fw.PerCallAuthority != nil ||
		fw.Record != nil || fw.Approve != nil || fw.LiveAuthority ||
		hello.RecordExecLaunch != nil {
		t.Fatalf("external worker binding must preserve launch authority without durable hooks: FileWrites=%+v RecordExecLaunch=%v",
			fw, hello.RecordExecLaunch != nil)
	}
}

func grantableProbeCommand(t *testing.T) string {
	t.Helper()
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"sw_vers"}
	case "windows":
		candidates = []string{"hostname"}
	default:
		candidates = []string{"uname", "hostname"}
	}
	for _, name := range candidates {
		if bin, err := exec.LookPath(name); err == nil && filepath.IsAbs(bin) {
			if execjob.ReadOnlyProgramAllowed(name) {
				t.Fatalf("probe command %q must not already be on read-only allowlist", name)
			}
			return name
		}
	}
	t.Skipf("no grantable probe command found on PATH among %v", candidates)
	return ""
}

func outsideReadProbe(t *testing.T) (outside, exe string, args []string, shellCmd, wantSubstr string) {
	t.Helper()
	outside = wstestutil.CanonicalTempDir(t)
	if bin, err := exec.LookPath("cat"); err == nil && filepath.IsAbs(bin) {
		const content = "external-grant-outside-read-ok"
		if err := os.WriteFile(filepath.Join(outside, "probe.txt"), []byte(content+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return outside, "cat", []string{"probe.txt"}, "cat probe.txt", content
	}
	// Portable fallback when cat is absent from PATH (for example minimal Windows):
	// git is on the read-only allowlist and reads status in the granted cwd.
	runGit(t, outside, "init")
	if err := os.WriteFile(filepath.Join(outside, "probe.txt"), []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return outside, "git", []string{"status", "--short"}, "git status --short", "probe.txt"
}

// assertReadOnlyWritesConfinedToScratch verifies the scratch-confined write
// contract of a read-only external worker: fs.write/fs.edit are listed iff
// the binding's read-only scratch WriteRoot is non-empty; worktree writes
// stay refused without leaving files; admitted writes land only strictly
// inside the session's own scratch child dir, never into the shared session
// scratch dir or the worktree.
func assertReadOnlyWritesConfinedToScratch(t *testing.T, client *externalWorkerMCPClient, tools []string, workerKey, root string, binding *wsfs.FileWriteSession) {
	t.Helper()
	if binding == nil {
		t.Fatal("read-only worker has no file-write binding")
	}
	writeRoot := binding.Scratch.WriteRoot(wsfs.AuthorityReadOnly)
	for _, tool := range []string{"fs.write", "fs.edit"} {
		if listed, want := slices.Contains(tools, tool), writeRoot != ""; listed != want {
			t.Fatalf("read-only worker tools/list %s = %v, want %v (scratch WriteRoot %q): %v", tool, listed, want, writeRoot, tools)
		}
	}
	if writeRoot == "" {
		t.Fatal("read-only worker scratch WriteRoot empty: scratch-confined listing not exercised")
	}
	sessionDir := binding.Scratch.SessionDir()
	if sessionDir == "" {
		t.Fatal("read-only worker scratch SessionDir empty")
	}
	target := filepath.Join(root, "should-not-write.txt")
	if reply := client.callTool("fs.write", map[string]any{
		"session_key": workerKey,
		"path":        target,
		"content":     "blocked",
	}); !reply.IsError {
		t.Fatalf("external worker fs.write unexpectedly succeeded: %+v", reply)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("refused fs.write left file behind: %v", err)
	}
	if reply := client.callTool("fs.edit", map[string]any{
		"session_key": workerKey,
		"path":        target,
		"edits":       []map[string]string{{"oldText": "a", "newText": "b"}},
	}); !reply.IsError {
		t.Fatalf("external worker fs.edit unexpectedly succeeded: %+v", reply)
	}
	probe := filepath.Join(writeRoot, "probe.txt")
	if reply := client.callTool("fs.write", map[string]any{
		"session_key": workerKey,
		"path":        probe,
		"content":     "scratch-confined",
	}); reply.IsError {
		t.Fatalf("scratch child-dir write unexpectedly refused: %+v", reply)
	}
	if data, err := os.ReadFile(probe); err != nil || string(data) != "scratch-confined" {
		t.Fatalf("scratch probe = %q, %v", data, err)
	}
	sibling := filepath.Join(sessionDir, "sibling.txt")
	if reply := client.callTool("fs.write", map[string]any{
		"session_key": workerKey,
		"path":        sibling,
		"content":     "sibling",
	}); !reply.IsError {
		t.Fatalf("sibling scratch-dir write unexpectedly succeeded: %+v", reply)
	}
	if _, err := os.Stat(sibling); !os.IsNotExist(err) {
		t.Fatalf("refused sibling scratch write left file behind: %v", err)
	}
}

// TestExternalWorkerHTTPMCPLiveGrantsAndRevoke verifies the full production path
// for a ProcessExternal + WorkerHTTPMCP read-only worker through the real proxy
// HTTP MCP server with no manual FileWrites injection:
//   - bindMCPFileWrites installs non-nil FileWrites before Started readiness,
//     with live Grants and immutable launch authority, without durable recording;
//   - the same HTTP MCP server connection observes live agent.grant and
//     agent.revoke transitions for both extra_commands (sw_vers on macOS,
//     portable command elsewhere) and extra_paths read/cwd reach across both
//     exec.run and exec.shell;
//   - read-only workers list fs.write/fs.edit confined to their own scratch
//     child dir; worktree writes stay refused.
func TestExternalWorkerHTTPMCPLiveGrantsAndRevoke(t *testing.T) {
	probeCmd := grantableProbeCommand(t)
	outside, readExe, readArgs, readShell, readWant := outsideReadProbe(t)

	handshakeChecked := make(chan wsdashboard.ProxyHello, 1)
	var fx *externalGrantFixture
	fx = newExternalGrantFixture(t, wsagent.BackendClaude, true, func(spec wsagent.StartSpec) {
		if spec.MCPSession == nil {
			return
		}
		hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok {
			return
		}
		handshakeChecked <- hello
	})

	spawned, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
		Tier:      wsagent.BackendClaude + ".small",
		Prompt:    "inspect with grants",
		Authority: string(wsagent.PermissionReadOnly),
	})
	if err != nil {
		t.Fatalf("AgentSpawn: %v", err)
	}
	spec := fx.waitStart()
	if spec.MCPSession == nil || spec.MCPSession.Token == "" {
		t.Fatalf("external worker missing MCPSession: %+v", spec.MCPSession)
	}
	workerKey := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
	if workerKey == "" {
		t.Fatal("external worker missing WS_MCP_AGENT_SESSION_KEY")
	}

	// Verify the binding observed during the backend handshake (before Start
	// returned and before c.proc was installed).
	var handshakeHello wsdashboard.ProxyHello
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	select {
	case handshakeHello = <-handshakeChecked:
		timer.Stop()
	case <-timer.C:
		t.Fatal("backend handshake did not resolve MCP token before Start returned")
	}
	if handshakeHello.ExecCutover != wsagent.BackendClaude {
		t.Fatalf("handshake ExecCutover = %q, want %q", handshakeHello.ExecCutover, wsagent.BackendClaude)
	}
	assertExternalWorkerWriteBinding(t, handshakeHello)

	// Re-check token binding after Start completed.
	resolvedHello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok {
		t.Fatal("ResolveMCPToken failed after Start")
	}
	assertExternalWorkerWriteBinding(t, resolvedHello)

	// Open ONE persistent real proxy HTTP MCP server session and reuse it
	// through every denial -> grant -> success -> revoke -> denial step.
	client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
	client.initialize()
	tools := client.listTools()
	for _, want := range []string{"exec.run", "exec.shell"} {
		if !slices.Contains(tools, want) {
			t.Fatalf("cutover external worker tools/list missing %s: %v", want, tools)
		}
	}
	assertReadOnlyWritesConfinedToScratch(t, client, tools, workerKey, fx.root, resolvedHello.FileWrites)

	runProbe := func() externalMCPToolReply {
		return client.callTool("exec.run", map[string]any{
			"session_key": workerKey,
			"exe":         probeCmd,
		})
	}
	shellProbe := func() externalMCPToolReply {
		return client.callTool("exec.shell", map[string]any{
			"session_key": workerKey,
			"cmd":         probeCmd,
		})
	}

	// 1. extra_commands: deny -> grant -> immediate success -> revoke -> deny.
	if reply := runProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("ungranted exec.run(%s) = %+v, want read-only denial", probeCmd, reply)
	}
	if reply := shellProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("ungranted exec.shell(%s) = %+v, want read-only denial", probeCmd, reply)
	}

	cmdGrant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
		Address:       spawned.Address,
		ExtraCommands: []string{probeCmd},
		Note:          "allow live external probe command",
	})
	if err != nil {
		t.Fatalf("AgentGrant(extra_commands=%s): %v", probeCmd, err)
	}
	if cmdGrant.Grant.ID == "" {
		t.Fatalf("AgentGrant returned empty grant ID: %+v", cmdGrant)
	}

	if reply := runProbe(); reply.IsError || !strings.Contains(reply.Text, "status: exited 0") || strings.Contains(reply.Text, "no output yet.") || (probeCmd == "sw_vers" && !strings.Contains(reply.Text, "ProductName:")) {
		t.Fatalf("granted exec.run(%s) failed on same MCP session: %+v", probeCmd, reply)
	}
	if reply := shellProbe(); reply.IsError || !strings.Contains(reply.Text, "status: exited 0") || strings.Contains(reply.Text, "no output yet.") || (probeCmd == "sw_vers" && !strings.Contains(reply.Text, "ProductName:")) {
		t.Fatalf("granted exec.shell(%s) failed on same MCP session: %+v", probeCmd, reply)
	}

	if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{
		Address: spawned.Address,
		GrantID: cmdGrant.Grant.ID,
	}); err != nil {
		t.Fatalf("AgentRevoke(%s): %v", cmdGrant.Grant.ID, err)
	}

	if reply := runProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("revoked exec.run(%s) = %+v, want denial on same MCP session", probeCmd, reply)
	}
	if reply := shellProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("revoked exec.shell(%s) = %+v, want denial on same MCP session", probeCmd, reply)
	}

	// 2. extra_paths (access: read): cwd/read reach deny -> grant -> immediate success -> revoke -> deny.
	runOutside := func() externalMCPToolReply {
		return client.callTool("exec.run", map[string]any{
			"session_key": workerKey,
			"exe":         readExe,
			"args":        readArgs,
			"cwd":         outside,
		})
	}
	shellOutside := func() externalMCPToolReply {
		return client.callTool("exec.shell", map[string]any{
			"session_key": workerKey,
			"cmd":         readShell,
			"cwd":         outside,
		})
	}

	if reply := runOutside(); !reply.IsError {
		t.Fatalf("ungranted outside exec.run(%s) unexpectedly succeeded: %+v", outside, reply)
	}
	if reply := shellOutside(); !reply.IsError {
		t.Fatalf("ungranted outside exec.shell(%s) unexpectedly succeeded: %+v", outside, reply)
	}

	pathGrant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
		Address: spawned.Address,
		ExtraPaths: []wsagent.GrantPath{
			{Path: outside, Access: wsagent.GrantAccessRead},
		},
		Note: "allow reading outside directory",
	})
	if err != nil {
		t.Fatalf("AgentGrant(extra_paths=%s): %v", outside, err)
	}

	if reply := runOutside(); reply.IsError || !strings.Contains(reply.Text, "status: exited 0") || !strings.Contains(reply.Text, readWant) {
		t.Fatalf("granted outside exec.run failed on same MCP session: %+v", reply)
	}
	if reply := shellOutside(); reply.IsError || !strings.Contains(reply.Text, "status: exited 0") || !strings.Contains(reply.Text, readWant) {
		t.Fatalf("granted outside exec.shell failed on same MCP session: %+v", reply)
	}

	if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{
		Address: spawned.Address,
		GrantID: pathGrant.Grant.ID,
	}); err != nil {
		t.Fatalf("AgentRevoke(%s): %v", pathGrant.Grant.ID, err)
	}

	if reply := runOutside(); !reply.IsError {
		t.Fatalf("revoked outside exec.run unexpectedly succeeded on same MCP session: %+v", reply)
	}
	if reply := shellOutside(); !reply.IsError {
		t.Fatalf("revoked outside exec.shell unexpectedly succeeded on same MCP session: %+v", reply)
	}

	// Verify only one proxy MCP session was opened for the worker connection.
	if got := fx.daemon.ProxySessions(); got != 1 {
		t.Fatalf("ProxySessions = %d, want 1 (same MCP server connection reused)", got)
	}
}

// TestExternalWorkerWorkdirWriteAndNoCutoverParity checks two regressions tied
// to binding live grants on external workers:
//  1. A workdir-write external worker has valid startup write authority during
//     backend handshake, sees live extra_paths grants on its proxy MCP session,
//     and admits fs.write/fs.edit without durable recorders.
//  2. A read-only external Codex worker without exec cutover keeps
//     fs.read/fs.grep/fs.list hidden and refused, while fs.write/fs.edit
//     stay listed but confined to the session scratch child dir and
//     worktree writes remain refused, preserving no-cutover external
//     discovery parity.
func TestExternalWorkerWorkdirWriteAndNoCutoverParity(t *testing.T) {
	t.Run("workdir-write_admits_fs_write_with_startup_authority", func(t *testing.T) {
		outside, readExe, readArgs, _, readWant := outsideReadProbe(t)

		handshakeCh := make(chan wsagent.StartSpec, 1)
		releaseHandshake := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseHandshake) }) }
		var fx *externalGrantFixture
		fx = newExternalGrantFixture(t, wsagent.BackendClaude, true, func(spec wsagent.StartSpec) {
			if spec.MCPSession == nil {
				return
			}
			_, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
			if !ok {
				return
			}
			handshakeCh <- spec
			<-releaseHandshake
		})
		t.Cleanup(release)

		workerRoot := filepath.Join(fx.root, "worker")
		if err := os.Mkdir(workerRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, workerRoot, "init")
		writeOutside := filepath.Join(fx.root, "extra-write")
		if err := os.Mkdir(writeOutside, 0o755); err != nil {
			t.Fatal(err)
		}
		spawned, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
			Tier:      wsagent.BackendClaude + ".small",
			Prompt:    "workdir-write external check",
			Worktree:  workerRoot,
			Authority: string(wsagent.PermissionWorkdirWrite),
		})
		if err != nil {
			t.Fatalf("AgentSpawn: %v", err)
		}
		var handshakeSpec wsagent.StartSpec
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		select {
		case handshakeSpec = <-handshakeCh:
			timer.Stop()
		case <-timer.C:
			t.Fatal("backend handshake did not publish its token")
		}
		// Keep Start at the handshake boundary while the test goroutine performs
		// discovery. Request failures then report through the test's own goroutine.
		client := newExternalWorkerMCPClient(t, fx.mcpURL(), handshakeSpec.MCPSession.Token)
		client.initialize()
		tools := client.listTools()
		release()
		spec := fx.waitStart()
		workerKey := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
		hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok {
			t.Fatal("handshake token no longer resolves")
		}
		assertExternalWorkerWriteBinding(t, hello)
		for _, want := range []string{"exec.run", "exec.shell"} {
			if !slices.Contains(tools, want) {
				t.Fatalf("handshake tools/list missing %s: %v", want, tools)
			}
		}

		for _, tool := range []string{"fs.write", "fs.edit"} {
			if !slices.Contains(tools, tool) {
				t.Fatalf("write-capable worker missing %s: %v", tool, tools)
			}
		}
		write := func(path string) externalMCPToolReply {
			return client.callTool("fs.write", map[string]any{"session_key": workerKey, "path": path, "content": "written"})
		}
		inside := filepath.Join(workerRoot, "written.txt")
		if reply := write(inside); reply.IsError {
			t.Fatalf("write without a model call id: %+v", reply)
		}
		if reply := client.callTool("fs.edit", map[string]any{"session_key": workerKey, "path": inside,
			"edits": []map[string]string{{"oldText": "written", "newText": "edited"}}}); reply.IsError {
			t.Fatalf("edit without a model call id: %+v", reply)
		}
		if data, err := os.ReadFile(inside); err != nil || string(data) != "edited" {
			t.Fatalf("edited contents = %q, %v", data, err)
		}
		outsideTarget := filepath.Join(writeOutside, "granted-write.txt")
		if reply := write(outsideTarget); !reply.IsError {
			t.Fatalf("ungranted outside write succeeded: %+v", reply)
		}
		writeGrant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
			Address: spawned.Address, ExtraPaths: []wsagent.GrantPath{{Path: writeOutside, Access: wsagent.GrantAccessWrite}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if reply := write(outsideTarget); reply.IsError {
			t.Fatalf("granted write failed: %+v", reply)
		}
		if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{Address: spawned.Address, GrantID: writeGrant.Grant.ID}); err != nil {
			t.Fatal(err)
		}
		if reply := write(outsideTarget); !reply.IsError {
			t.Fatalf("revoked write succeeded: %+v", reply)
		}

		// Live extra_paths read grant also reaches a workdir-write external worker.
		runOutside := func() externalMCPToolReply {
			return client.callTool("exec.run", map[string]any{
				"session_key": workerKey,
				"exe":         readExe,
				"args":        readArgs,
				"cwd":         outside,
			})
		}
		if reply := runOutside(); !reply.IsError {
			t.Fatalf("ungranted outside exec.run on workdir-write worker succeeded: %+v", reply)
		}
		grant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
			Address:    spawned.Address,
			ExtraPaths: []wsagent.GrantPath{{Path: outside, Access: wsagent.GrantAccessRead}},
		})
		if err != nil {
			t.Fatalf("AgentGrant: %v", err)
		}
		if reply := runOutside(); reply.IsError || !strings.Contains(reply.Text, readWant) {
			t.Fatalf("granted outside exec.run on workdir-write worker failed: %+v", reply)
		}
		if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{
			Address: spawned.Address,
			GrantID: grant.Grant.ID,
		}); err != nil {
			t.Fatalf("AgentRevoke: %v", err)
		}
		if reply := runOutside(); !reply.IsError {
			t.Fatalf("revoked outside exec.run on workdir-write worker succeeded: %+v", reply)
		}
	})

	t.Run("no_cutover_codex_hides_fs_read_and_confines_fs_write", func(t *testing.T) {
		handshakeHelloCh := make(chan wsdashboard.ProxyHello, 1)
		var fx *externalGrantFixture
		fx = newExternalGrantFixture(t, wsagent.BackendCodex, false, func(spec wsagent.StartSpec) {
			if spec.MCPSession == nil {
				return
			}
			if hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token); ok {
				handshakeHelloCh <- hello
			}
		})

		_, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
			Tier:      wsagent.BackendCodex + ".small",
			Prompt:    "no-cutover codex discovery parity",
			Authority: string(wsagent.PermissionReadOnly),
		})
		if err != nil {
			t.Fatalf("AgentSpawn(codex): %v", err)
		}
		spec := fx.waitStart()
		workerKey := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]

		var hsHello wsdashboard.ProxyHello
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		select {
		case hsHello = <-handshakeHelloCh:
			timer.Stop()
		case <-timer.C:
			t.Fatal("codex handshake did not resolve MCP token")
		}
		if hsHello.ExecCutover != "" {
			t.Fatalf("no-cutover codex ExecCutover = %q, want empty", hsHello.ExecCutover)
		}
		assertExternalWorkerWriteBinding(t, hsHello)

		client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
		client.initialize()
		tools := client.listTools()
		for _, hidden := range []string{"fs.read", "fs.grep", "fs.list"} {
			if slices.Contains(tools, hidden) {
				t.Fatalf("no-cutover external codex tools/list unexpectedly exposed %s: %v", hidden, tools)
			}
		}
		if reply := client.callTool("fs.read", map[string]any{
			"session_key": workerKey,
			"path":        filepath.Join(fx.root, "README.md"),
		}); !reply.IsError {
			t.Fatalf("no-cutover external codex fs.read unexpectedly succeeded: %+v", reply)
		}
		resolved, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok {
			t.Fatal("ResolveMCPToken failed after Start")
		}
		assertReadOnlyWritesConfinedToScratch(t, client, tools, workerKey, fx.root, resolved.FileWrites)
	})

	t.Run("pending_mid_turn_elevation_keeps_running_read_only_immutable", func(t *testing.T) {
		probeCmd := grantableProbeCommand(t)
		fx := newExternalGrantFixture(t, wsagent.BackendClaude, true, nil)

		spawned, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
			Tier:      wsagent.BackendClaude + ".small",
			Prompt:    "active read-only turn",
			Authority: string(wsagent.PermissionReadOnly),
		})
		if err != nil {
			t.Fatalf("AgentSpawn: %v", err)
		}
		spec := fx.waitStart()
		workerKey := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]

		client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
		client.initialize()

		// While the worker's turn is still open, authority elevation stays
		// pending until its next idle restart; the running process remains
		// immutable read-only.
		elev, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
			Address:   spawned.Address,
			Authority: string(wsagent.PermissionWorkdirWrite),
			Note:      "elevate on next idle restart",
		})
		if err != nil {
			t.Fatalf("AgentGrant(authority=workdir-write): %v", err)
		}
		if elev.Native != "pending-idle-restart" {
			t.Fatalf("mid-turn elevation Native = %q, want %q", elev.Native, "pending-idle-restart")
		}

		// Ungranted read-only exec commands stay denied on the live connection.
		if reply := client.callTool("exec.run", map[string]any{
			"session_key": workerKey,
			"exe":         probeCmd,
		}); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
			t.Fatalf("mid-turn pending elevation bypassed read-only exec.run(%s): %+v", probeCmd, reply)
		}
		if reply := client.callTool("exec.shell", map[string]any{
			"session_key": workerKey,
			"cmd":         probeCmd,
		}); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
			t.Fatalf("mid-turn pending elevation bypassed read-only exec.shell(%s): %+v", probeCmd, reply)
		}
		// Read-only ws mutation tools stay refused as well.
		if reply := client.callTool("git.commit", map[string]any{
			"session_key":     workerKey,
			"paths":           []string{"README.md"},
			"title":           "blocked",
			"ai_context":      []string{"blocked"},
			"expected_branch": "main",
		}); !reply.IsError || !strings.Contains(reply.Text, "permission denied") {
			t.Fatalf("mid-turn pending elevation bypassed read-only git.commit: %+v", reply)
		}
		resolved, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok {
			t.Fatal("ResolveMCPToken failed after Start")
		}
		assertReadOnlyWritesConfinedToScratch(t, client, client.listTools(), workerKey, fx.root, resolved.FileWrites)
	})

	t.Run("missing_pid_grants_only_proxy_refused", func(t *testing.T) {
		fx := newExternalGrantFixture(t, wsagent.BackendClaude, true, nil)
		// Simulate an external harness that reports no PID (0): an external
		// FileWrites binding (CurrentAuthority == nil) must NOT satisfy the
		// in-daemon OwnerPID exemption in wsdashboard.acceptProxy.
		fx.backend.pid = 0

		_, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
			Tier:      wsagent.BackendClaude + ".small",
			Prompt:    "missing pid check",
			Authority: string(wsagent.PermissionReadOnly),
		})
		if err != nil {
			t.Fatalf("AgentSpawn: %v", err)
		}
		spec := fx.waitStart()
		hello, _, ok := fx.runner.ResolveMCPToken(spec.MCPSession.Token)
		if !ok {
			t.Fatal("ResolveMCPToken failed for zero-PID external worker")
		}
		if hello.OwnerPID != 0 {
			t.Fatalf("hello.OwnerPID = %d, want 0", hello.OwnerPID)
		}
		assertExternalWorkerWriteBinding(t, hello)

		client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
		code, raw := client.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.330"}}}`)
		if code != http.StatusForbidden || !strings.Contains(raw, "hello carries no owner pid") {
			t.Fatalf("missing-PID grants-only HTTP MCP initialize = %d %s, want 403 with owner pid refusal", code, raw)
		}
		if got := fx.daemon.ProxySessions(); got != 0 {
			t.Fatalf("ProxySessions = %d, want 0 after missing-PID refusal", got)
		}
	})
}
