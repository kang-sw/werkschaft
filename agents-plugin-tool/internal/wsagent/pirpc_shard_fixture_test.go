package wsagent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/pishard"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The test image plays three separate subprocess roles. Dispatch before
// TestMain scrubs the holder bootstrap. Never print a bad private frame.
func init() {
	if os.Getenv("WSAGENT_PI_SHARD_FIXTURE") != "1" {
		return
	}
	switch {
	case len(os.Args) > 3 && os.Args[1] == "holder" && os.Args[2] == "serve":
		if err := servePiTestHolder(); err != nil {
			os.Exit(2)
		}
	case (len(os.Args) == 3 && os.Args[2] != "--mux" ||
		len(os.Args) == 4 && os.Args[2] == "--mux" && (os.Args[3] == shardRoleLead || os.Args[3] == shardRoleWorker)) &&
		filepath.Base(os.Args[1]) == "pi-mux-host.mjs" && filepath.IsAbs(os.Args[1]):
		if !servePiTestHost(os.Args[2]) {
			os.Exit(3)
		}
	case len(os.Args) == 2 && os.Args[1] == "--pi-test-tool":
		piFixtureEnv()
		cwd, err := os.Getwd()
		if err != nil || !piTestToolEnv(cwd) {
			os.Exit(4)
		}
		fmt.Print(cwd)
	default:
		return
	}
	os.Exit(0)
}

func servePiTestHolder() error {
	var opts core.ServeOptions
	fs := flag.NewFlagSet("holder", flag.ContinueOnError)
	fs.StringVar(&opts.Kind, "kind", "", "")
	fs.StringVar(&opts.CacheDir, "cache-dir", "", "")
	fs.StringVar(&opts.InstanceID, "instance-id", "", "")
	fs.DurationVar(&opts.IdleGrace, "idle-grace", 0, "")
	fs.DurationVar(&opts.UnconsumedGrace, "unconsumed-grace", 0, "")
	if err := fs.Parse(os.Args[3:]); err != nil {
		return err
	}
	opts.Bootstrap = core.BootstrapFromEnvironment()
	if opts.Bootstrap == nil || core.VerifyBootstrapIdentity(opts.Bootstrap) != nil {
		return errors.New("invalid bootstrap")
	}
	core.ScrubServiceEnvironment()
	safe, err := core.PrepareServiceProcess()
	if err != nil {
		return err
	}
	opts.RestartSafe = &safe
	if opts.Kind != "core" || opts.InstanceID != "" {
		return errors.New("unexpected holder kind or instance")
	}
	opts.Starter = core.NativeStarter()
	opts.ShardDiagnostics = io.Discard
	var dirOnce sync.Once
	var dirErr error
	opts.ShardAdapters = func(adapter, neutralDir string, diagnostics io.Writer) (core.ShardStarter, error) {
		if adapter != core.ShardAdapterFramed {
			return nil, fmt.Errorf("unexpected shard adapter %q", adapter)
		}
		dirOnce.Do(func() { dirErr = os.MkdirAll(neutralDir, 0o700) })
		if dirErr != nil {
			return nil, dirErr
		}
		return pishard.New(core.NativeStarter(), neutralDir, diagnostics), nil
	}
	return core.ServeHolder(context.Background(), opts)
}

func piTestToolEnv(cwd string) bool {
	want := ""
	if base := filepath.Base(cwd); strings.HasPrefix(base, "custom-") {
		want = base
	}
	return os.Getenv("PI_TEST_OVERRIDE") == want && os.Getenv("ANTHROPIC_API_KEY") == "kept-for-provider-auth"
}

type piTestSession struct {
	open         piFixtureOpen
	id           string
	turns        int
	streaming    bool
	degeneration *piDegenerationSDK
	abortMode    string
}

// The fake checks both OS environments and runs a tool with the virtual
// cwd. The only client of the private open in the child is the MCP call.
func piTestOpen(raw string, mux bool) *piTestSession {
	var o piFixtureOpen
	if json.Unmarshal([]byte(raw), &o) != nil || !o.valid(os.Getenv("PI_CODING_AGENT_DIR")) || o.MCP == nil || !piTestToolEnv(o.Cwd) {
		return nil
	}
	dir, ok := flagValue(o.Args, "--session-dir")
	if !ok || filepath.Base(dir) != "pi-sessions" {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil || mux && (filepath.Base(cwd) != "shards" || cwd == o.Cwd) || !mux && cwd != o.Cwd {
		return nil
	}
	for _, kv := range os.Environ() {
		if strings.Contains(kv, o.MCP.Token) || strings.Contains(kv, o.MCP.URL) {
			return nil
		}
	}
	tool := exec.Command(os.Args[0], "--pi-test-tool")
	tool.Dir = o.Cwd
	out, err := tool.Output()
	if err != nil || string(out) != o.Cwd {
		return nil
	}
	s := &piTestSession{open: o, id: filepath.Base(filepath.Dir(dir))}
	if os.Getenv("WSAGENT_PI_DEGENERATION_FIXTURE") == "true" {
		s.degeneration = openPiDegenerationSDK(dir, s.id)
		if s.degeneration == nil {
			return nil
		}
	}
	return s
}

func servePiTestHost(mode string) bool {
	piFixtureEnv()
	mux := mode == "--mux"
	if !mux && mode != "--stdio" {
		return false
	}
	sessions := map[string]*piTestSession{}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 6*pirpcMaxLine+4096)
	out := json.NewEncoder(os.Stdout)
	dispose := func(child string) bool {
		delete(sessions, child)
		return out.Encode(map[string]any{"vchild": child, "stream": "exit", "code": 0}) == nil
	}
	// Hold one exact virtual child without blocking the host's frame loop.
	var gated, failResume string
	var closing bool
	for in.Scan() {
		var frame struct{ VChild, Stream, Line string }
		if mux {
			if json.Unmarshal(in.Bytes(), &frame) != nil || frame.VChild == "" || strings.ContainsAny(frame.Line, "\r\n") {
				return false
			}
			if frame.Stream == "close" {
				if frame.VChild == gated {
					closing = true
					continue
				}
				if !dispose(frame.VChild) {
					return false
				}
				continue
			}
		} else {
			frame.Line = in.Text()
		}
		s := sessions[frame.VChild]
		if s == nil {
			if mux && frame.Stream != "open" {
				return false
			}
			sessions[frame.VChild] = piTestOpen(frame.Line, mux)
			if sessions[frame.VChild] == nil {
				return false
			}
			continue
		}
		if mux && frame.Stream != "stdin" {
			return false
		}
		emit := func(v any) {
			if mux {
				v = map[string]any{"vchild": frame.VChild, "stream": "stdout", "line": jsonLine(v)}
			}
			if out.Encode(v) != nil {
				os.Exit(5)
			}
		}
		var req struct {
			ID, Type, Session, Message, Mode, DeltaKind string
			Checkpoint                                  json.RawMessage
		}
		if json.Unmarshal([]byte(frame.Line), &req) != nil || req.Type == "open" {
			return false
		}
		data := map[string]any{}
		if s.degeneration != nil {
			handled, ok := s.handleDegeneration(req.Type, req.Mode, req.DeltaKind, req.Message, req.Checkpoint, data, emit)
			if !ok {
				return false
			}
			if handled {
				continue
			}
		}
		switch req.Type {
		case "test_fail_resume":
			failResume = req.Session
		case "test_hold_disposal":
			gated = frame.VChild
		case "test_release_disposal":
			// Only acknowledge a real close. Early test cleanup can disarm
			// the gate before close arrives.
			child := gated
			gated, failResume = "", ""
			if !closing {
				continue
			}
			closing = false
			if !dispose(child) {
				return false
			}
		case "get_state":
			// Fail only the requested resume, after piTestOpen accepted the
			// private setup. Keep reading frames while disposal is pending.
			if resume, _ := flagValue(s.open.Args, "--session"); failResume != "" && resume == failResume {
				gated, failResume = frame.VChild, ""
				emit(map[string]any{"id": req.ID, "command": req.Type, "type": "response", "success": false, "error": "fixture SDK bind failed"})
				continue
			}
			data["sessionId"], data["isStreaming"] = "sdk-"+s.id, s.streaming
			if s.degeneration != nil {
				data["sessionFile"] = s.degeneration.file
			}
			data["wsManagedCompaction"], data["autoCompactionEnabled"] = s.open.WSManagedCompaction, !s.open.WSManagedCompaction
		case "get_available_models":
			data["models"] = []any{}
		case "get_available_thinking_levels":
			data["levels"] = []any{}
		case "get_session_stats":
			data["tokens"] = map[string]int{"total": 10}
		}
		emit(map[string]any{"id": req.ID, "command": req.Type, "type": "response", "success": true, "data": data})
		switch req.Type {
		case "prompt":
			if s.streaming {
				return false
			}
			s.streaming = true
			s.turns++
			emit(map[string]string{"type": "agent_start"})
			emit(map[string]string{"type": "turn_start"})
			if s.turns == 1 || s.degeneration != nil {
				continue
			}
		case "steer", "test_finish":
			if !s.streaming {
				return false
			}
		default:
			continue
		}
		// After restart the original child must authenticate with its original
		// bearer. A missing, crossed or rejected route cannot produce a reply.
		code, id := piTestMCP(context.Background(), s.open.MCP.URL, s.open.MCP.Token)
		if code != http.StatusOK || id != s.id {
			return false
		}
		s.streaming = false
		emit(map[string]any{"type": "message_start", "message": map[string]string{"role": "assistant"}})
		emit(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "text", "text": fmt.Sprintf("reply-%s-%d", id, s.turns)}}}})
		emit(map[string]any{"type": "agent_settled", "aborted": false})
	}
	return in.Err() == nil
}

func piTestMCP(ctx context.Context, url, token string) (int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		return 0, ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	var reply struct{ Result string }
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&reply)
	}
	return resp.StatusCode, reply.Result
}

// Only the server behind the real dashboard HTTP proxy is stubbed. A
// tools/list on a new connection must first receive the daemon's replayed
// initialize for the registered Pi bridge.
type piTestProxy struct{ id string }

func (piTestProxy) Accept(h wsdashboard.ProxyHello) (wsdashboard.ProxySession, error) {
	if h.Harness != BackendPiRPC || h.Conversation == "" || h.OwnerPID <= 0 {
		return nil, errors.New("missing Pi binding")
	}
	return piTestProxy{id: h.Conversation}, nil
}

func (piTestProxy) Drain(context.Context) bool { return true }

func (p piTestProxy) Serve(_ context.Context, stream io.ReadWriteCloser) {
	in, out := json.NewDecoder(stream), json.NewEncoder(stream)
	ready := false
	for {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ ClientInfo struct{ Name string } }
		}
		if in.Decode(&req) != nil {
			return
		}
		if req.Method == "initialize" {
			ready = req.Params.ClientInfo.Name == "ws-pi-rpc-bridge"
		}
		if req.ID != nil && (!ready || out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": p.id}) != nil) {
			return
		}
	}
}

// LeadOptions has no arbitrary environment hook. Supply overrides at the
// backend boundary only, leaving runner admission and rejoin intact.
type piTestBackend struct{ PiRPCBackend }

func (b piTestBackend) Start(ctx context.Context, s StartSpec) (Process, error) {
	if name := filepath.Base(s.workDir()); s.Lead != nil && strings.HasPrefix(name, "custom-") {
		s.Lead.Env["PI_TEST_OVERRIDE"] = name
		s.Lead.Env["Ws_Mcp_session_token"] = "must-not-leak"
		s.Lead.Env["PI_OFFLINE"] = "1"
	}
	return b.PiRPCBackend.Start(ctx, s)
}

type piTestHub struct {
	*holderhub.Hub
	mu                          sync.Mutex
	keys                        []wsholder.ShardKey
	first                       map[string]piTestFirst
	spawn                       map[string]wsholder.SpawnSpec
	output                      map[string]string
	signIn                      func()
	afterStop                   func(string, error)
	rejectDegenerationAdmission bool
	degenerationStops           []string
	degenerationDrains          []shardDrainCall
}

// Observe the first real stop result before the runner rolls back the launch.
func (h *piTestHub) Stop(id string) error {
	err := h.Hub.Stop(id)
	h.mu.Lock()
	observe := h.afterStop
	h.afterStop = nil
	h.mu.Unlock()
	if observe != nil {
		observe(id, err)
	}
	return err
}

func (h *piTestHub) LaunchShard(s wsholder.LaunchSpec, k wsholder.ShardKey) (string, error) {
	h.mu.Lock()
	h.keys = append(h.keys, k)
	if h.rejectDegenerationAdmission {
		h.mu.Unlock()
		return "", errors.New("fixture fresh admission denied")
	}
	signIn := h.signIn
	h.signIn = nil
	h.mu.Unlock()
	if signIn != nil {
		signIn()
		return "", &core.Error{Code: "draining", PreAdmission: true}
	}
	return h.Hub.LaunchShard(s, k)
}

func (h *piTestHub) Spawn(id string, s wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.mu.Lock()
	h.spawn[id] = s
	h.mu.Unlock()
	return h.Hub.Spawn(id, s)
}

type piTestFirst struct {
	auth           [sha256.Size]byte
	cwd, dir, next string
	resume         string
}

func (h *piTestHub) Input(id string, data []byte, eof bool) error {
	h.mu.Lock()
	first, seen := h.first[id]
	if _, fresh := h.spawn[id]; fresh && len(data) != 0 && first.next == "" {
		var frame piFixtureOpen
		if json.Unmarshal(data, &frame) == nil {
			if !seen && frame.MCP != nil && frame.Type == "open" {
				first.cwd = frame.Cwd
				first.dir, _ = flagValue(frame.Args, "--session-dir")
				first.resume, _ = flagValue(frame.Args, "--session")
				first.auth = piFixtureAuth(frame.MCP.URL, frame.MCP.Token)
			} else {
				first.next = frame.Type
			}
			h.first[id] = first
		}
	}
	h.mu.Unlock()
	return h.Hub.Input(id, data, eof)
}

func (h *piTestHub) HolderEvent(id string, e wsholder.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.output[id] += string(e.Data)
}

func (h *piTestHub) capture(id string) (wsholder.SpawnSpec, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.spawn[id], h.output[id]
}

type piTestRig struct {
	*leadHarness
	daemon     *wsdashboard.Daemon
	hub        *piTestHub
	manager    *core.Manager
	runtime    wspiruntime.RuntimeStatus
	executable core.ExecutableIdentity
	home       string
	got        *reports
}

func newPiTestRig(t *testing.T, degeneration ...bool) *piTestRig {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	h := newLeadHarness(t)
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TEMP", "TMP", "WS_SHARD_LOG_DIR"} {
		t.Setenv(key, home)
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("WSAGENT_PI_SHARD_FIXTURE", "1")
	exe, err := core.CurrentExecutableIdentity(nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr := wspiruntime.NewManager(wspiruntime.Options{
		CacheRoot: home,
		LookPath:  func(string) (string, error) { return exe.Path, nil },
		Probe:     func(context.Context, string, bool) (string, error) { return "v22.19.0", nil },
	})
	st, err := mgr.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := core.NewManager(core.EnsureOptions{CacheDir: home, Executable: exe})
	if err != nil {
		t.Fatal(err)
	}
	f := &piTestRig{leadHarness: h, manager: manager, home: home, runtime: st, executable: exe, got: &reports{}}
	h.opts.ExplicitHome = home
	h.opts.Alive = nil
	h.opts.ChildMail = h.recordChildMail(f.got)
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}
	h.opts.environ = func() []string {
		return []string{"HOME=" + home, "USERPROFILE=" + home, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TMPDIR=" + home, "TEMP=" + home, "TMP=" + home,
			"WSAGENT_PI_SHARD_FIXTURE=1", "WS_HOSTED_SESSION=1", "WS_HOSTED_SESSION_KEY=must-not-leak", "wS_Hosted_Session_other=must-not-leak", "Ws_McP_Secret=must-not-leak",
			"PI_OFFLINE=1", "NODE_OPTIONS=must-not-leak", "ANTHROPIC_API_KEY=kept-for-provider-auth",
			fmt.Sprintf("WSAGENT_PI_DEGENERATION_FIXTURE=%t", len(degeneration) > 0 && degeneration[0])}
	}
	_, reg := PiRPCBackend{Runtime: mgr}.registration()
	reg.Backend = piTestBackend{reg.Backend.(PiRPCBackend)}
	h.opts.Backends[BackendPiRPC] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, func() error {
		if f.daemon != nil {
			f.daemon.Close()
		}
		// The last child stop/ack can race asynchronous drained-tenant retirement
		// with the final Core inventory correlation. Retry until the holder stop,
		// acknowledgement and physical owner release all complete together.
		wstestutil.Wait(t, "Pi test holders stopped and Core owner released", func() (bool, string) {
			cleaner := f.newHub()
			result, release := cleaner.StopAllFenced()
			release()
			cleaner.Close()
			if len(result.Remaining) == 0 {
				return true, ""
			}
			details := make([]string, 0, len(result.Remaining))
			for _, remaining := range result.Remaining {
				details = append(details, fmt.Sprintf("holder=%s pid=%d err=%s", remaining.Info.ID, remaining.Info.PID, remaining.Error))
			}
			return false, fmt.Sprintf("%d Pi test holders still running: %s", len(result.Remaining), strings.Join(details, "; "))
		})
		lock := flock.New(filepath.Join(home, "holders-go", f.executable.Generation()+".owner.lock"))
		defer lock.Close()
		wstestutil.Wait(t, "Pi Core owner and discovery released", func() (bool, string) {
			coreDir := filepath.Join(home, "holders-go")
			files, err := os.ReadDir(coreDir)
			if err != nil {
				return false, err.Error()
			}
			for _, file := range files {
				if !file.IsDir() && strings.HasSuffix(file.Name(), ".json") {
					return false, "Core discovery record " + file.Name()
				}
			}
			shardFiles, err := os.ReadDir(filepath.Join(coreDir, "shards"))
			if err != nil && !os.IsNotExist(err) {
				return false, err.Error()
			}
			for _, file := range shardFiles {
				name := file.Name()
				if !file.IsDir() && (strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".owner.lock") || strings.HasSuffix(name, ".start.lock")) {
					return false, "standalone shard artifact " + name
				}
			}
			ok, err := lock.TryLock()
			if err != nil {
				return false, err.Error()
			}
			return ok, "Core owner lock still held"
		})
		return nil
	})
	f.boot(0)
	return f
}

func (f *piTestRig) newHub() *holderhub.Hub {
	return holderhub.New(holderhub.Options{Core: f.manager, Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(f.home, "holders")}),
		RequireCoreShards: true,
		OnExit: func(wsholder.Descriptor, wsholder.Exit) error { return nil }, Log: f.log})
}

func (f *piTestRig) boot(port int, pending ...Record) {
	f.t.Helper()
	f.hub = &piTestHub{Hub: f.newHub(), first: map[string]piTestFirst{}, spawn: map[string]wsholder.SpawnSpec{}, output: map[string]string{}}
	f.hub.AddSink(f.hub)
	opts := f.opts
	opts.Holders = f.hub
	var observed sync.Once
	if port != 0 {
		// Both workers and leads build their StartSpec before binding MCP.
		// At the first such call the entire eligible set must be pending.
		opts.environ = func() []string {
			observed.Do(func() {
				r := f.runner
				r.mu.Lock()
				defer r.mu.Unlock()
				if len(r.mcpPending) != len(pending) {
					f.t.Errorf("got %d pending Pi tokens, want %d", len(r.mcpPending), len(pending))
				}
				for _, rec := range pending {
					entry := r.mcpPending[rec.MCPToken]
					if entry == nil || entry.replyID != rec.ReplyID || entry.attemptID == "" {
						f.t.Errorf("missing Pi recovery attempt for %s", rec.ReplyID)
					}
				}
			})
			return f.opts.environ()
		}
	}
	f.runner = NewRunner(opts)
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.dir, Home: f.home, ScratchCapture: true, Port: port, Version: f.opts.DaemonVersion, Agents: f.runner, Holders: f.hub, Proxy: piTestProxy{}, Harnesses: f.runner.DashboardHarnesses(), Log: f.log})
	if err != nil {
		f.hub.Close()
		f.t.Fatal(err)
	}
	f.daemon = d
	if port != 0 {
		observed.Do(func() { f.t.Error("no Pi reattach attempted") })
	}
	if f.runner.meta == nil || port != 0 && d.Endpoint().Port != port {
		f.t.Fatal("missing private metadata store or changed ephemeral port")
	}
}

func (f *piTestRig) begin(role string) Record {
	f.t.Helper()
	var id string
	if role == "worker" {
		caller := LeadCaller(leadParent.ReplyID, f.root, BackendClaude, f.opts.Config)
		worker, err := f.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "worker task", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
		if err != nil {
			f.t.Fatal(err)
		}
		id = agentID(worker.Address)
	} else {
		root := filepath.Join(f.home, role)
		if err := os.MkdirAll(root, 0700); err != nil {
			f.t.Fatal(err)
		}
		lead, err := f.runner.CreateLead(BackendPiRPC, root, LeadOptions{})
		if err != nil {
			f.t.Fatal(err)
		}
		id = lead.ID
		f.send(id, "begin")
	}
	var rec Record
	wstestutil.Wait(f.t, "held Pi "+role+" started", func() (bool, string) {
		var err error
		rec, err = f.readRecord(id)
		_, out := f.hub.capture(rec.HolderID)
		return err == nil && rec.HostPID > 0 && rec.MCPToken != "" && rec.SessionID == "sdk-"+id && strings.Contains(out, "turn_start") && (rec.Lead || rec.TurnOpen), fmt.Sprintf("holder=%s pid=%d session=%s status=%s", rec.HolderID, rec.HostPID, rec.SessionID, f.state(id).Status)
	})
	f.quiesce(id)
	return f.record(id)
}

func (h *piTestHub) StopShardSession(id string) error {
	h.mu.Lock()
	h.degenerationStops = append(h.degenerationStops, id)
	h.mu.Unlock()
	return h.Hub.StopShardSession(id)
}
func (h *piTestHub) DrainShards(harness, slot string, generation uint64) {
	h.mu.Lock()
	h.degenerationDrains = append(h.degenerationDrains, shardDrainCall{harness: harness, slot: slot, credGen: generation})
	h.mu.Unlock()
	h.Hub.DrainShards(harness, slot, generation)
}
