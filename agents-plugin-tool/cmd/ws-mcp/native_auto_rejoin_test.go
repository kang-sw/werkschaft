package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This holder speaks Claude's stream protocol without executing a harness.
// One ordered delivery goroutine models the holder client's reader; in
// particular replay may wait on the production ownership admission barrier.
type nativeAutoPublicationHolders struct {
	mu      sync.Mutex
	sink    wsholder.Sink
	holders map[string]*nativeAutoPublicationHolder
	next    int
	queue   chan func()
	done    chan struct{}
	scan    func()
	stops   int
}

type nativeAutoPublicationHolder struct {
	session json.RawMessage
	spec    wsholder.SpawnSpec
	pid     int
	ring    []wsholder.Event
	exited  bool
}

func newNativeAutoPublicationHolders(t *testing.T) *nativeAutoPublicationHolders {
	t.Helper()
	h := &nativeAutoPublicationHolders{
		holders: make(map[string]*nativeAutoPublicationHolder),
		queue:   make(chan func(), 256), done: make(chan struct{}),
	}
	go func() {
		defer close(h.done)
		for fn := range h.queue {
			fn()
		}
	}()
	t.Cleanup(func() {
		close(h.queue)
		wstestutil.WaitSignal(t, "holder delivery joined", h.done)
	})
	return h
}

func (h *nativeAutoPublicationHolders) AddSink(sink wsholder.Sink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A predecessor is closed and its delivery drained before the new runner.
	h.sink = sink
}

func (h *nativeAutoPublicationHolders) enqueueLocked(id string, ev wsholder.Event) {
	sink := h.sink
	h.queue <- func() { sink.HolderEvent(id, ev) }
}

func (h *nativeAutoPublicationHolders) outputLocked(id string, value any) {
	raw, _ := json.Marshal(value)
	child := h.holders[id]
	ev := wsholder.Event{Event: "output", Stream: "stdout", Seq: uint64(len(child.ring) + 1), Data: append(raw, '\n')}
	child.ring = append(child.ring, ev)
	h.enqueueLocked(id, ev)
}

func (h *nativeAutoPublicationHolders) drain(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	h.queue <- func() { close(done) }
	wstestutil.WaitSignal(t, "holder deliveries drained", done)
}

func (h *nativeAutoPublicationHolders) Scan() {
	h.mu.Lock()
	scan := h.scan
	h.mu.Unlock()
	if scan != nil {
		scan()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, child := range h.holders {
		for _, ev := range child.ring {
			h.enqueueLocked(id, ev)
		}
	}
}

func (h *nativeAutoPublicationHolders) List() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := wsholder.Listing{}
	for id, child := range h.holders {
		out.Holders = append(out.Holders, wsholder.Info{
			ID: id, PID: child.pid + 1000, Session: slices.Clone(child.session), Attached: true,
			Child: &wsholder.ChildStatus{State: "running", PID: child.pid},
		})
	}
	return out
}

func (h *nativeAutoPublicationHolders) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	id := fmt.Sprintf("publication-%d", h.next) // Deliberately non-shard.
	h.holders[id] = &nativeAutoPublicationHolder{session: slices.Clone(spec.Session), pid: os.Getpid()}
	return id, nil
}

func (h *nativeAutoPublicationHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	child := h.holders[id]
	child.spec = spec
	return wsholder.ChildStatus{State: "running", PID: child.pid, Mode: spec.Mode}, nil
}

func (h *nativeAutoPublicationHolders) Input(id string, data []byte, eof bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	child := h.holders[id]
	if child == nil {
		return wsholder.ErrDetached
	}
	for _, raw := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var msg struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "control_request":
			h.outputLocked(id, map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": msg.RequestID,
			}})
		case "user":
			mode := "default"
			for i, arg := range child.spec.Argv {
				if arg == "--permission-mode" && i+1 < len(child.spec.Argv) {
					mode = child.spec.Argv[i+1]
				}
			}
			h.outputLocked(id, map[string]any{
				"type": "system", "subtype": "init", "session_id": "session-" + id,
				"model": "claude-opus-4-5", "permissionMode": mode,
				"claude_code_version": "2.1.337",
			})
		}
	}
	if eof && !child.exited {
		child.exited = true
		code := 0
		ev := wsholder.Event{Event: "exit", Seq: uint64(len(child.ring) + 1), ExitCode: &code}
		child.ring = append(child.ring, ev)
		h.enqueueLocked(id, ev)
	}
	return nil
}

func (h *nativeAutoPublicationHolders) Status(id string) (wsholder.AttachInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	child := h.holders[id]
	if child == nil {
		return wsholder.AttachInfo{}, wsholder.ErrDetached
	}
	return wsholder.AttachInfo{
		Protocol: 1, FirstSeq: 1, NextSeq: uint64(len(child.ring) + 1),
		Child: wsholder.ChildStatus{State: "running", PID: child.pid},
	}, nil
}

func (h *nativeAutoPublicationHolders) Stop(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stops++
	delete(h.holders, id)
	return nil
}

func (h *nativeAutoPublicationHolders) Replay(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ev := range h.holders[id].ring {
		h.enqueueLocked(id, ev)
	}
	return nil
}

type nativeAutoPublication struct {
	t                             *testing.T
	dir                           string
	root                          string
	holders                       *nativeAutoPublicationHolders
	boards                        *mcp.WhiteboardStores
	runner                        *wsagent.Runner
	host                          *proxyHost
	cron                          *cronHost
	exec                          *execjob.Hosted
	user                          *userCommands
	execReady, userReady, serving chan struct{}
	bindOnce, serveOnce           sync.Once
	resolutions                   atomic.Int64
}

func newNativeAutoPublication(t *testing.T) *nativeAutoPublication {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(base, "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(base, "config"))
	// Lookup only: the fake holder never executes this deliberately invalid
	// binary. Use an .exe suffix on Windows so PATH resolution is portable.
	bin := filepath.Join(base, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte("fixture lookup only\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wsagent.InvalidateHarnessBinaries()
	t.Cleanup(wsagent.InvalidateHarnessBinaries)
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	for key, value := range map[string]string{
		wsconfig.ItemMCPCodeMode + ".all": "off",
		"prepare.mode":                    "off",
		"hosted.plugin_package":           "wsflow",
	} {
		if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	f := &nativeAutoPublication{
		t: t, dir: filepath.Join(base, "dashboard"), root: base,
		holders: newNativeAutoPublicationHolders(t),
		boards:  mcp.NewWhiteboardStores(filepath.Join(base, "dashboard"), io.Discard),
	}
	t.Cleanup(func() {
		f.finishBinding()
		f.publish()
		if f.runner != nil {
			f.runner.Close()
			f.holders.drain(t)
		}
		f.closeHosts()
		if err := f.boards.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *nativeAutoPublication) newRunner() {
	f.cron = newCronHost()
	f.execReady, f.userReady, f.serving = make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.bindOnce, f.serveOnce = sync.Once{}, sync.Once{}
	f.resolutions.Store(0)
	f.host = &proxyHost{dir: f.dir, boards: f.boards, logw: io.Discard, execReady: f.execReady, userCmdsReady: f.userReady}
	f.runner = newAgentRunnerWithHooks(
		f.dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		companionRunnerHooks{
			nativeAutoHostsReady: f.cron.ready,
			nativeAutoOptions: func(hello wsdashboard.ProxyHello) mcp.ServerOptions {
				f.resolutions.Add(1)
				return f.host.mcpOptions(hello)
			},
		}, f.holders, f.boards, nil, nil, nil, nil, nil,
	)
	f.host.agents = f.runner
	// No listener is needed: this endpoint only stamps the real HTTP MCP
	// launch snapshot. No harness or launcher performs a network request.
	f.runner.SetEndpoint("http://127.0.0.1:1")
}

func (f *nativeAutoPublication) publish() {
	f.serveOnce.Do(func() { close(f.serving) })
}

func (f *nativeAutoPublication) finishBinding() {
	f.bindOnce.Do(func() {
		close(f.execReady)
		close(f.userReady)
		f.cron.markReady()
	})
}

func (f *nativeAutoPublication) bind(execEnabled, userEnabled, cronEnabled bool) {
	t := f.t
	if execEnabled {
		store, err := execjob.OpenHostedStore(filepath.Join(f.dir, hostedExecStoreName))
		if err != nil {
			t.Fatal(err)
		}
		f.exec, err = execjob.NewHosted(execjob.HostedOptions{
			Store: store, Holders: f.holders, Sessions: execSessions{r: f.runner},
			ExitDir: filepath.Join(f.dir, hostedExecExitsName),
		})
		if err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		f.host.exec.Store(f.exec)
	}
	if userEnabled {
		var err error
		f.user, err = openUserCommands(f.dir, f.runner, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		f.host.userCmds.Store(f.user)
	}
	f.runner.BindExecJobs(f.exec)
	if cronEnabled {
		sched := openCron(f.dir, f.runner, io.Discard)
		if sched == nil {
			t.Fatal("fixture cron store did not open")
		}
		f.cron.sched.Store(sched)
		f.host.cron.Store(sched)
		f.runner.BindCron(sched)
	}
	f.finishBinding()
}

func (f *nativeAutoPublication) closeHosts() {
	if f.exec != nil {
		if err := f.exec.Close(); err != nil {
			f.t.Error(err)
		}
		f.exec = nil
	}
	if f.user != nil {
		if err := f.user.Close(); err != nil {
			f.t.Error(err)
		}
		f.user = nil
	}
	if f.cron != nil {
		f.cron.close(io.Discard)
	}
}

func (f *nativeAutoPublication) launch(auto bool) wsagent.Record {
	t := f.t
	mode := "default"
	if auto {
		mode = "auto"
	}
	state, err := f.runner.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{PermissionMode: mode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Send(state.ID, "keep this fixture turn active"); err != nil {
		t.Fatal(err)
	}
	var rec wsagent.Record
	wstestutil.Wait(t, "fresh lead initialized", func() (bool, string) {
		rec, _ = f.runner.RecordByReplyID(state.ID)
		st, err := f.runner.Get(state.ID)
		return err == nil && st.Process && st.Status == wsagent.StatusRunning && rec.SessionID != "", fmt.Sprintf("status=%s process=%v error=%v", st.Status, st.Process, err)
	})
	return rec
}

func nativeAutoPublicationManual(t *testing.T, runner *wsagent.Runner, id string) {
	t.Helper()
	immediate, err := runner.ExecImmediate(id)
	if err != nil || immediate {
		t.Fatalf("pending rejoin protected exec: immediate=%v error=%v", immediate, err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	finished := make(chan struct{})
	defer func() {
		cancel()
		wstestutil.WaitSignal(t, "exec approval caller joined", finished)
	}()
	type result struct {
		grant wsagent.ExecGrant
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer close(finished)
		grant, err := runner.ApproveExec(ctx, id, wsagent.ExecApproval{Tool: "exec.shell", Command: "fixture command, never executed"})
		done <- result{grant, err}
	}()
	var approval string
	wstestutil.Wait(t, "manual exec publishes approval before host readiness", func() (bool, string) {
		state, err := runner.Get(id)
		for _, pending := range state.Approvals {
			if pending.Tool == "exec.shell" {
				approval = pending.ID
			}
		}
		return err == nil && approval != "", fmt.Sprintf("approvals=%d error=%v", len(state.Approvals), err)
	})
	if _, err := runner.AnswerApproval(id, approval, true, ""); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "manual exec answer completes without readiness", func() (bool, string) {
		select {
		case res := <-done:
			if res.err != nil || res.grant != wsagent.ExecGrantAnswer {
				t.Fatalf("manual exec grant=%v error=%v", res.grant, res.err)
			}
			return true, "answered"
		default:
			return false, "waiting for answer"
		}
	})
}

func TestNativeAutoPublicationRejoinAfterHostBinding(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hosts    bool
		dropUser bool
	}{
		{name: "enabled", hosts: true},
		{name: "disabled-or-unavailable"},
		{name: "user-command-inventory-drift", hosts: true, dropUser: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNativeAutoPublication(t)
			f.newRunner()
			f.runner.Start(func(string, string) {})
			f.bind(tc.hosts, tc.hosts, tc.hosts)
			// A real protocol report warms the version gate; do not recreate
			// the private binary fingerprint or mutate launch proof in tests.
			warm := f.launch(false)
			if _, err := f.runner.CloseConversation(warm.ReplyID); err != nil {
				t.Fatal(err)
			}
			rec := f.launch(true)
			if rec.HolderID == "" || rec.HolderNativeAutoID != rec.HolderID || rec.HolderNativeAutoAttestation == "" ||
				rec.MCPHolder != rec.HolderID || rec.MCPToken == "" || rec.WorkflowModeBinding == nil {
				t.Fatal("fresh launch did not persist holder proof and launch snapshots")
			}
			if tc.hosts && rec.ExecCutoverHolder != rec.HolderID {
				t.Fatal("fixture did not exercise hosted exec cutover")
			}
			f.holders.mu.Lock()
			args := slices.Clone(f.holders.holders[rec.HolderID].spec.Argv)
			f.holders.mu.Unlock()
			rules := nativeAutoPublicationRules(args)
			nativeAutoPublicationInventory(t, rules, tc.hosts)
			f.runner.Close()
			f.holders.drain(t)
			f.closeHosts()
			saved, err := wsagent.ReadRecord(f.dir, rec.ReplyID)
			if err != nil || saved.HolderNativeAutoAttestation != rec.HolderNativeAutoAttestation {
				t.Fatalf("saved fresh launch proof: %v", err)
			}

			f.holders.mu.Lock()
			spawns, stops := f.holders.next, f.holders.stops
			f.holders.mu.Unlock()
			f.newRunner()
			scanning, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			f.holders.mu.Lock()
			f.holders.scan = func() { close(scanning); <-release }
			f.holders.mu.Unlock()
			published := make(chan struct{})
			go func() {
				f.runner.StartForPublication(func(string, string) {}, f.serving)
				close(published)
			}()
			t.Cleanup(func() {
				unblock()
				f.finishBinding()
				f.publish()
				wstestutil.WaitSignal(t, "publication startup caller joined", published)
			})
			wstestutil.WaitSignal(t, "non-shard holder scan reached", scanning)
			// Scan is causally blocked: StartForPublication must retain its
			// non-shard barrier, even though no optional host can bind yet.
			select {
			case <-published:
				t.Fatal("publication escaped the non-shard holder scan")
			default:
			}
			unblock()
			wstestutil.WaitSignal(t, "publication rejoin returns before host binding", published)
			f.holders.mu.Lock()
			f.holders.scan = nil
			f.holders.mu.Unlock()
			// Publication's completed ownership scan is the causal witness:
			// the production resolver must not have run before host binding.
			if n := f.resolutions.Load(); n != 0 {
				t.Fatalf("resolver invoked before host readiness: %d", n)
			}
			f.publish()
			nativeAutoPublicationManual(t, f.runner, rec.ReplyID)
			if n := f.resolutions.Load(); n != 0 {
				t.Fatalf("exec path invoked pending resolver: %d", n)
			}
			f.bind(tc.hosts, tc.hosts && !tc.dropUser, tc.hosts)
			wstestutil.Wait(t, "post-bind policy verification", func() (bool, string) {
				n := f.resolutions.Load()
				state, err := f.runner.Get(rec.ReplyID)
				if tc.dropUser {
					return n == 1, fmt.Sprintf("resolver calls=%d", n)
				}
				return n == 1 && err == nil && state.ApprovalStrategyEffective == wsagent.ApprovalStrategyNativeAuto,
					fmt.Sprintf("resolver calls=%d strategy=%s error=%v", n, state.ApprovalStrategyEffective, err)
			})
			if tc.dropUser {
				// Approval publication is a loop action after verification, a
				// causal completion witness even when the posture stays Manual.
				nativeAutoPublicationManual(t, f.runner, rec.ReplyID)
			}
			hello, _, ok := f.runner.ResolveMCPToken(rec.MCPToken)
			if !ok || hello.ApprovalStrategy == nil {
				t.Fatal("rejoined token lost trusted approval callback")
			}
			opts := f.host.mcpOptions(hello)
			nativeAutoPublicationHostCalls(t, opts, rec.WSKey, tc.hosts, tc.hosts && !tc.dropUser)
			currentRules, err := mcp.ClaudeNativeAutoAllowedTools(opts, wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude], rec.WSKey)
			if err != nil {
				t.Fatal(err)
			}
			if tc.dropUser {
				if slices.Equal(rules, currentRules) || slices.Contains(currentRules, "mcp__ws__session_register_user_command") {
					t.Fatal("real inventory drift did not remove user-command rules")
				}
				if hello.ApprovalStrategy() != string(wsagent.ApprovalStrategyManual) {
					t.Fatal("drifted static launch policy restored native auto")
				}
			} else {
				if !slices.Equal(rules, currentRules) || hello.ApprovalStrategy() != string(wsagent.ApprovalStrategyNativeAuto) {
					t.Fatal("unchanged live inventory failed to restore launch proof")
				}
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				grant, err := f.runner.ApproveExec(ctx, rec.ReplyID, wsagent.ExecApproval{Tool: "exec.shell", Command: "never executed"})
				if err != nil || grant != wsagent.ExecGrantPosture {
					t.Fatalf("restored protected exec grant=%v error=%v", grant, err)
				}
				state, err := f.runner.Get(rec.ReplyID)
				if err != nil || len(state.Approvals) != 0 {
					t.Fatalf("restored proof published daemon approval: count=%d error=%v", len(state.Approvals), err)
				}
			}
			state, err := f.runner.Get(rec.ReplyID)
			after, _ := f.runner.RecordByReplyID(rec.ReplyID)
			if err != nil || !state.Process || state.Status != wsagent.StatusRunning || after.HolderID != rec.HolderID {
				t.Fatal("verification interrupted the active held turn")
			}
			if n := f.resolutions.Load(); n != 1 {
				t.Fatalf("verification resolver calls=%d, want exactly one", n)
			}
			f.holders.mu.Lock()
			gotSpawns, gotStops := f.holders.next, f.holders.stops
			f.holders.mu.Unlock()
			if gotSpawns != spawns || gotStops != stops {
				t.Fatalf("rejoin changed held processes: launches=%d/%d stops=%d/%d", gotSpawns, spawns, gotStops, stops)
			}
		})
	}
}

// Exercise each actual host through the same token-resolved proxy options.
// These are read-only calls; no command, schedule, or subprocess is created.
func nativeAutoPublicationHostCalls(t *testing.T, opts mcp.ServerOptions, key string, execAndCron, user bool) {
	t.Helper()
	for _, call := range []struct {
		tool      string
		available bool
	}{
		{tool: "exec.list", available: execAndCron},
		{tool: "session.list_user_commands", available: user},
		{tool: "cron", available: execAndCron},
	} {
		server := mcp.NewServerWithOptions(opts)
		request, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": call.tool, "arguments": map[string]any{"session_key": key}},
		})
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		var output bytes.Buffer
		ctx, cancel := wstestutil.WaitContext(t)
		err = server.ServeStdio(ctx, bytes.NewReader(append(request, '\n')), &output)
		cancel()
		server.Close()
		if err != nil {
			t.Fatalf("%s transport: %v", call.tool, err)
		}
		decoder := json.NewDecoder(&output)
		answered := false
		for decoder.More() {
			var response struct {
				ID     json.RawMessage `json:"id"`
				Error  json.RawMessage `json:"error"`
				Result *struct {
					IsError bool `json:"isError"`
				} `json:"result"`
			}
			if err := decoder.Decode(&response); err != nil {
				t.Fatal(err)
			}
			if string(response.ID) != "1" {
				continue
			}
			answered = true
			if len(response.Error) != 0 || response.Result == nil || response.Result.IsError == call.available {
				t.Fatalf("%s availability=%v: protocolError=%v result=%+v", call.tool, call.available, len(response.Error) != 0, response.Result)
			}
		}
		if !answered {
			t.Fatalf("%s returned no response", call.tool)
		}
	}
}
func nativeAutoPublicationRules(args []string) []string {
	var rules []string
	for i, arg := range args {
		if arg != "--allowedTools" {
			continue
		}
		for _, rule := range args[i+1:] {
			if strings.HasPrefix(rule, "--") {
				break
			}
			rules = append(rules, rule)
		}
		break
	}
	slices.Sort(rules)
	return rules
}

func nativeAutoPublicationInventory(t *testing.T, rules []string, hosts bool) {
	t.Helper()
	if len(rules) == 0 || !slices.Contains(rules, "mcp__ws__cron") {
		t.Fatal("fresh launch omitted the real cron inventory")
	}
	for _, rule := range []string{"mcp__ws__exec_list", "mcp__ws__exec_tail", "mcp__ws__exec_stop", "mcp__ws__session_register_user_command"} {
		if slices.Contains(rules, rule) != hosts {
			t.Fatalf("host inventory %s present=%v, want %v", rule, slices.Contains(rules, rule), hosts)
		}
	}
	for _, rule := range []string{"mcp__ws__exec_shell", "mcp__ws__exec_run", "mcp__ws__exec_locked", "mcp__ws__exec_write", "mcp__ws__exec_spawn"} {
		if slices.Contains(rules, rule) {
			t.Fatalf("protected or indirect exec was preapproved: %s", rule)
		}
	}
}
