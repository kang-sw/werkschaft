package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the real runner, admission, OwnedTurn, and report delivery. The existing
// research backend controls only process events; no external harness runs.
type exploreTestHost struct {
	*wsagent.Runner
	spawned chan exploreTestSpawn
	refuse  error
}

type exploreTestSpawn struct {
	caller wsagent.AgentCaller
	req    wsagent.AgentPlaybookSpawnRequest
	res    wsagent.AgentSpawnResult
	err    error
}

func (h *exploreTestHost) AgentSpawnPlaybook(c wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	var res wsagent.AgentSpawnResult
	err := h.refuse
	if err == nil {
		res, err = h.Runner.AgentSpawnPlaybook(c, req, render)
	}
	h.spawned <- exploreTestSpawn{c, req, res, err}
	return res, err
}

type exploreChildMail struct {
	recipient string
	env       wsmailbox.Envelope
	hold      *wsagent.CollectionMailHold
}

type exploreTestFixture struct {
	piFixture
	host    *exploreTestHost
	backend *mcpResearchBackend
	clock   *mcpResearchClock
	mu      sync.Mutex
	mails   []exploreChildMail
}

func newExploreTestFixture(t *testing.T) *exploreTestFixture {
	t.Helper()
	f := &exploreTestFixture{piFixture: agentLeadFixture(t, wsManifests(), nil)}
	useResourceFixture(t, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	f.backend = &mcpResearchBackend{started: make(chan mcpResearchStart, 8)}
	f.clock = &mcpResearchClock{registered: make(chan *mcpResearchTimer, 8)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend, reg.WorkerHTTPMCP = f.backend, false
	keys := NewAgentKeyStore()
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: t.TempDir(), ExplicitHome: t.TempDir(), Keys: keys,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		Config:   wsconfig.Options{RepoRoot: f.root},
		TierRoles: func() ([]wsconfig.TierRole, error) {
			root, err := f.server.rsrcRoot()
			if err != nil {
				return nil, err
			}
			return packagedTierRoles(root)
		},
		SlotAuthPreflight: func(string, string) error { return nil },
		WSMCP:             func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *wsagent.CollectionMailHold) error {
			if err := PostChildMail(recipient, env, hold); err != nil {
				return err
			}
			f.mu.Lock()
			f.mails = append(f.mails, exploreChildMail{recipient: recipient, env: env, hold: hold})
			f.mu.Unlock()
			return nil
		},
	})
	runner.SetEndpoint("http://127.0.0.1:1")
	runner.Start(nil)
	t.Cleanup(runner.Close)
	f.host = &exploreTestHost{Runner: runner, spawned: make(chan exploreTestSpawn, 8)}
	f.server.agents, f.server.callerBinding = f.host, runner
	f.server.whiteboardExploreTimer = f.clock.timer
	return f
}

func (f *exploreTestFixture) call(ctx context.Context, args map[string]any) response {
	copied := map[string]any{"session_key": f.key, "prompt": "Reconstruct the decisions."}
	for key, value := range args {
		copied[key] = value
	}
	params, _ := json.Marshal(map[string]any{"name": whiteboardExploreTool, "arguments": copied})
	return f.server.handle(ctx, request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
}

func (f *exploreTestFixture) start(t *testing.T, ctx context.Context, args map[string]any) *mcpResearchCall {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	call := &mcpResearchCall{done: make(chan struct{})}
	t.Cleanup(func() { cancel(); call.await(t) })
	go func() { call.result = f.call(ctx, args); close(call.done) }()
	return call
}

func (f *exploreTestFixture) process(t *testing.T) mcpResearchStart {
	t.Helper()
	start := receiveMCPResearch(t, "explorer process started", f.backend.started)
	wstestutil.WaitSignal(t, "explorer received prompt", start.proc.inputSent)
	return start
}

func (f *exploreTestFixture) closed(t *testing.T, spawn exploreTestSpawn, mails int) []wsagent.ClaimedMail {
	t.Helper()
	id := strings.TrimPrefix(spawn.res.Address, "id:")
	wstestutil.Wait(t, "explorer closed and child mail path finished", func() (bool, string) {
		st, err := f.host.Get(id)
		return err == nil && st.Status == wsagent.StatusClosed && !st.Process && !st.Holding, fmt.Sprintf("%+v, %v", st, err)
	})
	f.host.Runner.Close() // Join all child-mail/close work before negative assertions.
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	mail, err := NewLeadMailbox(dir).Drain(f.root, f.key, nil)
	if err != nil || len(mail) != mails {
		t.Fatalf("mailbox reports = %+v, %v; want %d", mail, err, mails)
	}
	f.mu.Lock()
	gotMails := append([]exploreChildMail(nil), f.mails...)
	f.mu.Unlock()
	if len(gotMails) != mails {
		t.Fatalf("ChildMail calls = %d, want %d", len(gotMails), mails)
	}
	parentID := f.server.mailboxReplyID(f.key)
	for _, m := range gotMails {
		if m.recipient != parentID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.hold != nil {
			t.Fatalf("ChildMail envelope = %+v, want recipient=%s replyTo=%s", m, parentID, wsmailbox.ReplyIDPrefix+id)
		}
	}
	return mail
}

func exploreResult(t *testing.T, res response) whiteboardExploreResult {
	t.Helper()
	var got whiteboardExploreResult
	if err := json.Unmarshal([]byte(mcpResearchText(t, res, false)), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestWhiteboardExploreInlineAndFailure(t *testing.T) {
	for _, mode := range []string{"completed text", "completed json", "failed"} {
		t.Run(mode, func(t *testing.T) {
			f := newExploreTestFixture(t)
			args := map[string]any{"topic": "scope"}
			if mode != "completed text" {
				args["format"] = "json"
			}
			call := f.start(t, context.Background(), args)
			spawn := receiveMCPResearch(t, "explorer admitted", f.host.spawned)
			proc := f.process(t)
			timer := receiveMCPResearch(t, "sync timer registered", f.clock.registered)
			if timer.duration != 30*time.Second {
				t.Fatal(timer.duration)
			}
			wantRoot := canonicalRootForTest(t, f.root)
			if spawn.req.Authority != "read-only" || spawn.req.Label != whiteboardExplorePlaybook || spawn.req.Owned == nil ||
				spawn.caller.PolicyKey != f.key || spawn.caller.Root != wantRoot ||
				spawn.caller.Parent.ReplyID != f.server.mailboxReplyID(f.key) ||
				!strings.Contains(spawn.req.Prompt, "Topic hint: scope") {
				t.Fatalf("spawn = %+v, caller = %+v", spawn.req, spawn.caller)
			}
			childKey := proc.spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
			board, ok := f.server.sessions.boardExplorerBoardKey(childKey)
			if !ok || board != f.key {
				t.Fatalf("child board = %q, %v", board, ok)
			}
			// Reload from a cold store too: the authority is durable, not prompt text.
			if board, ok := newSessionStore().boardExplorerBoardKey(childKey); !ok || board != f.key {
				t.Fatal("marker not persisted")
			}
			instructions, err := os.ReadFile(proc.spec.Instructions)
			if err != nil || !strings.Contains(string(instructions), wsagent.PlaybookBoardExplorerMarker+"\n") {
				t.Fatalf("explorer prompt marker missing: %v, %s", err, instructions)
			}
			if mode == "failed" {
				proc.proc.mu.Lock()
				proc.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "exploration failed"}
				proc.proc.mu.Unlock()
			} else {
				proc.proc.reply("Summary\nExact report.\n")
			}
			res := call.await(t)
			if mode == "completed text" {
				want := "status: completed\nagent_id: " + spawn.res.Address + "\n\nSummary\nExact report.\n"
				if text := mcpResearchText(t, res, false); text != want {
					t.Fatalf("%q, want %q", text, want)
				}
			} else {
				got := exploreResult(t, res)
				if mode == "completed json" {
					if got.Status != "completed" || got.Report != "Summary\nExact report.\n" {
						t.Fatalf("%+v", got)
					}
				} else if got.Status != "failed" || got.Error == "" {
					t.Fatalf("%+v", got)
				}
			}
			f.closed(t, spawn, 0)
			id := strings.TrimPrefix(spawn.res.Address, "id:")
			wantStatus := wsagent.TurnDone
			if mode == "failed" {
				wantStatus = wsagent.TurnFailed
			}
			if rec, ok := f.host.RecordByReplyID(id); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wantStatus {
				t.Fatalf("explorer record = %+v (ok=%v), want %s", rec, ok, wantStatus)
			}
			f.clock.mu.Lock()
			stopped := timer.stopped
			f.clock.mu.Unlock()
			if !stopped {
				t.Fatal("sync timer not stopped")
			}
		})
	}
}

func TestWhiteboardExploreAsyncOwnership(t *testing.T) {
	for _, mode := range []string{"async", "zero", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			f := newExploreTestFixture(t)
			args := map[string]any{"format": "json"}
			switch mode {
			case "async":
				args["async"] = true
			case "zero":
				args["wait_sec"] = 0
			case "expiry":
				args["wait_sec"] = 60
			}
			call := f.start(t, context.Background(), args)
			spawn := receiveMCPResearch(t, "explorer admitted", f.host.spawned)
			proc := f.process(t)
			if mode == "expiry" {
				f.clock.fire(t, 60*time.Second)
			}
			got := exploreResult(t, call.await(t))
			if got.Status != "async" || got.AgentID != spawn.res.Address || got.Note != whiteboardExploreAsyncNote {
				t.Fatalf("%+v", got)
			}
			if !spawn.req.Owned.Detach() {
				t.Fatal("async turn did not detach")
			}
			if mode != "expiry" {
				select {
				case <-f.clock.registered:
					t.Fatal("immediate async started a timer")
				default:
				}
			}
			proc.proc.reply("Summary\nMailbox report.")
			mail := f.closed(t, spawn, 1)
			id := strings.TrimPrefix(spawn.res.Address, "id:")
			if mail[0].Sender != id || !strings.Contains(mail[0].Text, "Summary\nMailbox report.") {
				t.Fatalf("drained mailbox = %+v, want sender=%s", mail, id)
			}
			if rec, ok := f.host.RecordByReplyID(id); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wsagent.TurnDone {
				t.Fatalf("explorer record = %+v (ok=%v)", rec, ok)
			}
			select {
			case <-spawn.req.Owned.Done():
				t.Fatal("async report also delivered inline")
			default:
			}
		})
	}
}

func TestWhiteboardExploreSettleWinsExpiry(t *testing.T) {
	f := newExploreTestFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	f.server.whiteboardExploreTimer = func(d time.Duration) (<-chan time.Time, func()) {
		expired, stop := f.clock.timer(d)
		close(entered)
		<-release // Hold the waiter until the real runner has claimed and closed.
		return expired, stop
	}
	call := f.start(t, context.Background(), map[string]any{"format": "json"})
	spawn := receiveMCPResearch(t, "explorer admitted", f.host.spawned)
	proc := f.process(t)
	wstestutil.WaitSignal(t, "waiter entered timer seam", entered)
	proc.proc.reply("settled before expiry")
	f.closed(t, spawn, 0)
	f.clock.fire(t, 30*time.Second)
	unblock()
	got := exploreResult(t, call.await(t))
	if got.Status != "completed" || got.Report != "settled before expiry" {
		t.Fatalf("%+v", got)
	}
}

func TestWhiteboardExploreCancellationAndDrain(t *testing.T) {
	for _, drain := range []bool{false, true} {
		t.Run(fmt.Sprint("drain=", drain), func(t *testing.T) {
			f := newExploreTestFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			call := f.start(t, ctx, nil)
			spawn := receiveMCPResearch(t, "explorer admitted", f.host.spawned)
			f.process(t)
			timer := receiveMCPResearch(t, "waiter registered timer", f.clock.registered)
			if drain {
				if !f.server.Drain(context.Background()) {
					t.Fatal("drain failed")
				}
			} else {
				cancel()
			}
			if text := mcpResearchText(t, call.await(t), true); !strings.Contains(text, "context canceled") {
				t.Fatal(text)
			}
			f.closed(t, spawn, 0)
			if spawn.req.Owned.Detach() {
				t.Fatal("cancelled turn detached")
			}
			f.clock.mu.Lock()
			stopped := timer.stopped
			f.clock.mu.Unlock()
			if !stopped {
				t.Fatal("cancelled wait retained timer")
			}
		})
	}
}

func TestWhiteboardExploreValidationAndAdmission(t *testing.T) {
	f := newExploreTestFixture(t)
	for _, args := range []map[string]any{
		{"prompt": ""}, {"prompt": " \n "}, {"prompt": false}, {"prompt": nil},
		{"topic": false}, {"async": "true"}, {"format": "xml"}, {"format": false},
		{"wait_sec": -1}, {"wait_sec": 61}, {"wait_sec": 1.5}, {"wait_sec": "30"},
	} {
		if text := mcpResearchText(t, f.call(context.Background(), args), true); text == "" {
			t.Fatal(args)
		}
	}
	// No validation refusal entered the runner.
	select {
	case spawn := <-f.host.spawned:
		t.Fatalf("validation spawned %+v", spawn)
	default:
	}
	child, err := f.server.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	sub := mintSublead(t, f.server, f.root, f.key, "test")
	for _, key := range []string{child, sub} {
		if res := f.call(context.Background(), map[string]any{"session_key": key}); !responseIsError(res) {
			t.Fatal("spawned key admitted whiteboard.explore")
		}
		entry, _ := f.server.lookupSession(key)
		if names := discoveryToolNames(f.server.codeModeDiscoveryTools(key, entry, true)); names[whiteboardExploreTool] {
			t.Fatal("child sees explore")
		}
	}
	lead, _ := f.server.lookupSession(f.key)
	if names := discoveryToolNames(f.server.codeModeDiscoveryTools(f.key, lead, true)); !names[whiteboardExploreTool] {
		t.Fatal("lead with runner cannot discover explore")
	}
	f.server.agents = nil
	if text := mcpResearchText(t, f.call(context.Background(), nil), true); !strings.Contains(text, "in-process agent runner") {
		t.Fatal(text)
	}
	if names := discoveryToolNames(f.server.codeModeDiscoveryTools(f.key, lead, true)); names[whiteboardExploreTool] {
		t.Fatal("no-runner catalog retained explore")
	}
}

func TestWhiteboardExploreLaunchAndMarkerFailures(t *testing.T) {
	for _, mode := range []string{"refused", "tier", "marker"} {
		t.Run(mode, func(t *testing.T) {
			f := newExploreTestFixture(t)
			switch mode {
			case "refused":
				f.host.refuse = errors.New("spawn refused")
			case "tier":
				resolver := f.server.sessionResolver(f.key, nil)
				if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"explore":{"small":"codex.small"}}}`), wsconfig.ScopeGlobal); err != nil {
					t.Fatal(err)
				}
			case "marker":
				sessionTestExec(t, f.server.sessions, f.key, `CREATE TRIGGER test_fail_board_explorer BEFORE UPDATE OF board_explorer ON sessions WHEN NEW.board_explorer IS NOT NULL BEGIN SELECT RAISE(ABORT, 'marker write refused'); END`)
				defer sessionTestExec(t, f.server.sessions, f.key, `DROP TRIGGER IF EXISTS test_fail_board_explorer`)
			}
			text := mcpResearchText(t, f.call(context.Background(), map[string]any{"async": true}), true)
			spawn := receiveMCPResearch(t, "explorer spawn returned", f.host.spawned)
			if mode == "marker" {
				if !strings.Contains(text, "marker write refused") {
					t.Fatal(text)
				}
				if spawn.res.Address == "" {
					t.Fatal("missing child address after marker failure")
				}
				children, err := f.server.sessions.children(f.key, 1)
				if err != nil || len(children) != 1 {
					t.Fatalf("children = %v, %v; want 1 minted child", children, err)
				}
				if row := sessionTestRow(t, f.server.sessions, children[0].key); row.boardExplorer.Valid {
					t.Fatalf("failed marker write persisted %+v", row.boardExplorer)
				}
				if _, ok := f.server.sessions.boardExplorerBoardKey(children[0].key); ok {
					t.Fatal("failed marker write still granted board explorer authority")
				}
				f.closed(t, spawn, 0)
			} else if spawn.res.Address != "" {
				t.Fatal("failed admission left child")
			}
			if spawn.req.Owned.Detach() {
				t.Fatal("launch failure did not cancel owned turn")
			}
		})
	}
}

func TestWhiteboardExploreDirectPlaybookRefused(t *testing.T) {
	f := newExploreTestFixture(t)
	for _, spec := range []string{whiteboardExplorePlaybook, whiteboardExplorePlaybook + ":small", whiteboardExplorePlaybook + ":explore:small"} {
		args := map[string]any{"session_key": f.key, "playbook": spec, "prompt": "sweep"}
		text := mcpResearchText(t, f.server.handleAgentTool(context.Background(), json.RawMessage("2"), spawnPlaybookTool, args), true)
		if !strings.Contains(text, "use whiteboard.explore") {
			t.Fatal(text)
		}
		item := parseAgentBatchItem(map[string]any{"playbook": spec, "prompt": "sweep"}, nil)
		if !strings.Contains(item.Error, "use whiteboard.explore") {
			t.Fatal(item)
		}
	}
	// Token-route renders bypass the MCP request parser; guard those too.
	caller := wsagent.LeadCaller(f.server.mailboxReplyID(f.key), f.root, "claude", f.server.sessionConfigOptions(f.key))
	caller.PolicyKey = f.key
	_, err := f.server.renderAgentPlaybook(caller, wsagent.AgentPlaybookRef{Stem: whiteboardExplorePlaybook}, func(string) (string, error) { return "claude", nil })
	if err == nil || !strings.Contains(err.Error(), "use whiteboard.explore") {
		t.Fatal(err)
	}
}

func TestWhiteboardExploreForwarderRefused(t *testing.T) {
	f := newExploreTestFixture(t)
	f.server.agents = nil
	f.server.env = newProcEnv(append(os.Environ(), wsagent.EnvPiToken+"=fixture", wsagent.EnvPiEndpoint+"=http://127.0.0.1:1"))
	if !f.server.workerForwards() {
		t.Fatal("fixture is not a forwarder")
	}
	mcpResearchText(t, f.call(context.Background(), nil), true)
	entry, _ := f.server.lookupSession(f.key)
	if names := discoveryToolNames(f.server.codeModeDiscoveryTools(f.key, entry, true)); names[whiteboardExploreTool] {
		t.Fatal("forwarder lists explore")
	}
	if names := discoveryToolNames(f.server.filteredTools()); names[whiteboardExploreTool] {
		t.Fatal("forwarder wire catalog lists explore")
	}
}

func TestWhiteboardExploreResultShapes(t *testing.T) {
	t.Parallel()

	for i, result := range []whiteboardExploreResult{
		{Status: "completed", AgentID: "id:fixture", Report: ""},
		{Status: "async", AgentID: "id:fixture", Note: whiteboardExploreAsyncNote},
		{Status: "failed", AgentID: "id:fixture", Error: "turn interrupted"},
	} {
		t.Run(result.Status, func(t *testing.T) {
			samples := &returnShapeSamples{t: t, seen: map[string]map[int]bool{}}
			samples.response(whiteboardExploreTool, whiteboardExploreResponse(json.RawMessage("1"), map[string]any{"format": "json"}, result), i)
			text := mcpResearchText(t, whiteboardExploreResponse(json.RawMessage("1"), nil, result), false)
			if !strings.HasPrefix(text, "status: "+result.Status+"\nagent_id: id:fixture") {
				t.Fatal(text)
			}
			if result.Status == "failed" && !strings.Contains(text, "\nerror: turn interrupted") {
				t.Fatal(text)
			}
			if result.Status == "async" && !strings.Contains(text, whiteboardExploreAsyncNote) {
				t.Fatal(text)
			}
		})
	}
}
