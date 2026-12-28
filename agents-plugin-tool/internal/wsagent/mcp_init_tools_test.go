package wsagent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestClaudeMCPInitTools(t *testing.T) {
	t.Parallel()
	worker := StartSpec{WSMCP: &MCPCommand{}, Profile: Profile{WSTools: []string{"x"}}}
	direct := worker
	direct.workerDirectTools = []string{}
	lead := StartSpec{Lead: &LeadSpec{}, MCPSession: &MCPSession{}}
	stdio := StartSpec{Lead: &LeadSpec{}, WSMCP: &MCPCommand{}}
	ws := MCPServer{Name: "ws", Status: MCPConnected}
	other := MCPServer{Name: "other", Status: MCPConnected}
	connected := []MCPServer{ws}
	failed := []MCPServer{{Name: "ws", Status: MCPFailed}}
	pending := []MCPServer{{Name: "ws", Status: "pending"}}
	missing := Event{MCPCheck: true, MCPRefresh: "ws", MCPToolsMissing: "ws"}
	present := Event{MCPInitToolsPresent: "ws"}
	unchanged := []Event{{MCPServers: connected}}
	listed := []Event{present, {MCPServers: connected}}
	for _, tc := range []struct {
		name    string
		spec    StartSpec
		tools   []string
		servers []MCPServer
		replay  bool
		want    []Event
	}{
		{"worker empty", worker, []string{}, connected, false, []Event{missing}},
		{"lead empty", lead, []string{}, []MCPServer{ws, other}, false, []Event{{MCPServers: []MCPServer{other}}, missing}},
		{"stdio lead native only", stdio, []string{"Read"}, connected, false, []Event{missing}},
		{"worker present", worker, []string{"mcp__ws__x"}, connected, false, listed},
		{"lead present", lead, []string{"mcp__ws__x"}, connected, false, listed},
		{"failed", worker, []string{}, failed, false, []Event{{MCPServers: failed}}},
		{"pending", worker, []string{}, pending, false, []Event{{MCPServers: pending}}},
		{"unlisted", worker, []string{}, nil, false, nil},
		{"worker replay", worker, []string{}, connected, true, unchanged},
		{"lead replay", lead, []string{}, connected, true, unchanged},
		{"listed on replay", worker, []string{"mcp__ws__x"}, connected, true, unchanged},
		{"omitted", worker, nil, connected, false, unchanged},
		{"legacy ws", lead, []string{"mcp__plugin_ws_ws__x"}, connected, false, unchanged},
		{"legacy wsflow", lead, []string{"mcp__plugin_wsflow_wsflow__x"}, connected, false, unchanged},
		{"no direct tools", direct, []string{}, connected, false, unchanged},
		{"empty profile", StartSpec{WSMCP: &MCPCommand{}}, []string{}, connected, false, unchanged},
		{"unattached lead", StartSpec{Lead: &LeadSpec{}}, []string{}, connected, false, unchanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := map[string]any{"type": "system", "subtype": "init", "permissionMode": "dontAsk", "mcp_servers": tc.servers}
			if tc.tools != nil {
				line["tools"] = tc.tools
			}
			var got []Event
			for _, ev := range newClaudeMapper(tc.spec).mapEvents([]byte(jsonLine(line)), &recordedReplies{}, false, tc.replay) {
				if ev.Fatal != nil {
					t.Fatal(ev.Fatal)
				}
				if ev.MCPServers != nil || ev.MCPCheck || ev.MCPRefresh != "" || ev.MCPToolsMissing != "" || ev.MCPInitToolsPresent != "" || ev.MCPToolsAvailable != "" {
					got = append(got, ev)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("MCP events = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// ClaudeBackend.Start strips the ws attachment before building these mappers.
// Exercise the expectation gate separately since the worker authority check
// would reject a reported ws server on an unattached process.
func TestClaudeMCPInitRestrictedWorker(t *testing.T) {
	t.Parallel()
	var init claudeInit
	if err := json.Unmarshal([]byte(`{"tools":[],"mcp_servers":[{"name":"ws","status":"connected"}]}`), &init); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []StartSpec{
		{WebResearchOnly: true, Profile: Profile{WSTools: []string{"x"}}},
		{Ephemeral: true},
	} {
		if got := newClaudeMapper(spec).initWSTools(init, false); got != initWSToolsUnknown {
			t.Fatalf("web=%v ephemeral=%v: ws tools state=%v", spec.WebResearchOnly, spec.Ephemeral, got)
		}
	}
}

// A fresh process already cleared its predecessor's missing flag. Exercise
// the presence event with the flag set so a no-op handler cannot pass.
func TestClaudeMCPInitPresenceOnlyClearsMissing(t *testing.T) {
	t.Parallel()
	c := &conv{
		r:                   &Runner{},
		mcpInitToolsMissing: map[string]bool{"ws": true},
		mcpToolBroken:       map[string]bool{"ws": true},
		mcpToolRestarted:    map[string]bool{"ws": true},
		mcpBroken:           []string{"ws"},
	}
	c.handle(Event{MCPInitToolsPresent: "ws", Replay: true})
	if !c.mcpInitToolsMissing["ws"] {
		t.Fatal("replay cleared live missing tools")
	}
	c.handle(Event{MCPInitToolsPresent: "ws"})
	if c.mcpInitToolsMissing["ws"] || !c.mcpToolBroken["ws"] || !c.mcpToolRestarted["ws"] || !slices.Equal(c.mcpBroken, []string{"ws"}) || c.mcpSeen["ws"] {
		t.Fatalf("listed tools changed recovery state: missing=%v toolBroken=%v restarted=%v broken=%v seen=%v", c.mcpInitToolsMissing, c.mcpToolBroken, c.mcpToolRestarted, c.mcpBroken, c.mcpSeen)
	}
}

func TestClaudeMCPInitLegacyLeadSeen(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("legacy")
	h.holders.out(holder, stateLine(HarnessRunning), `{"type":"system","subtype":"init","session_id":"sess-1","permissionMode":"auto","tools":["mcp__plugin_ws_ws__do"],"mcp_servers":[{"name":"plugin:ws:ws","status":"connected"}]}`)
	h.sync(id, holder)
	c := h.runner.conv(id)
	var seen []string
	c.do(func() {
		for name := range c.mcpSeen {
			seen = append(seen, name)
		}
	})
	if !slices.Equal(seen, []string{wsServer}) {
		t.Fatalf("legacy lead saw %v, want only %s", seen, wsServer)
	}
}

const initToolsEndpoint = "http://127.0.0.1:1"

func startMCPToolsTurn(t *testing.T, role string) (*leadHarness, string, string) {
	t.Helper()
	h, _, id, holder := startReportedMCPToolsTurn(t, role)
	return h, id, holder
}

// startReportedMCPToolsTurn also returns the parent mail; a lead sends none.
func startReportedMCPToolsTurn(t *testing.T, role string) (*leadHarness, *reports, string, string) {
	t.Helper()
	h, got := &leadHarness{}, &reports{}
	var id, holder string
	if role == "lead" {
		h = newLeadHarness(t)
		h.startAt(initToolsEndpoint)
		id, holder = h.runLead("one")
		h.holders.out(holder, stateLine(HarnessRunning), initLine("claude-s1", "auto"))
		h.sync(id, holder)
	} else {
		h, got = workerRecoveryHarness(t, BackendClaude)
		id, holder = spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	}
	h.holders.setControl("mcp_reconnect", "", "")
	h.holders.setControl("mcp_status", "", `{"mcpServers":[{"name":"ws","status":"connected"}]}`)
	return h, got, id, holder
}

func wsToolsInit(role string, tools []string) string {
	return wsServerInit(role, MCPConnected, tools)
}

func wsServerInit(role, status string, tools []string) string {
	mode := "dontAsk"
	if role == "lead" {
		mode = "auto"
	}
	return jsonLine(map[string]any{
		"type": "system", "subtype": "init", "session_id": "claude-s1", "permissionMode": mode,
		"tools": tools, "mcp_servers": []MCPServer{{Name: "ws", Status: status}},
	})
}

func wsToolCall(h *leadHarness, holder, call string, fail bool) {
	if fail {
		wsToolResult(h, holder, call, true, "No such tool available: mcp__ws__do")
		return
	}
	wsToolResult(h, holder, call, false, "hi")
}

func wsToolResult(h *leadHarness, holder, call string, isError bool, content string) {
	result := jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": call, "is_error": isError, "content": content}}}})
	h.holders.out(holder, fmt.Sprintf(`{"type":"assistant","uuid":%q,"message":{"id":%q,"content":[{"type":"tool_use","id":%q,"name":"mcp__ws__do","input":{}}]}}`, call, call, call), result)
}

func waitForWSRefresh(t *testing.T, c *conv, h *leadHarness, holder string) {
	t.Helper()
	waitForWSCheck(t, c)
	assertOneWSRefresh(t, h, holder)
}

func waitForWSCheck(t *testing.T, c *conv) {
	t.Helper()
	eventually(t, "ws reconnect and status check completed", func() bool {
		var done bool
		c.do(func() { done = c.mcpReconnectAttempted["ws"] && !c.mcpChecking && !c.replaying })
		return done
	})
}

func assertOneWSRefresh(t *testing.T, h *leadHarness, holder string) {
	t.Helper()
	assertWSControls(t, h, holder, []string{"reconnect ws", "status"})
}

func assertWSControls(t *testing.T, h *leadHarness, holder string, want []string) {
	t.Helper()
	var got []string
	for _, v := range h.controls(holder) {
		req := v.(map[string]any)
		switch req["subtype"] {
		case "mcp_reconnect":
			got = append(got, "reconnect "+fmt.Sprint(req["serverName"]))
		case "mcp_status":
			got = append(got, "status")
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("MCP controls = %v, want %v", got, want)
	}
}

func waitForWSBroken(t *testing.T, c *conv) {
	t.Helper()
	eventually(t, "ws tool table broken after repeated failure", func() bool {
		var broken bool
		c.do(func() { broken = !c.mcpChecking && c.mcpToolBroken["ws"] && slices.Equal(c.mcpBroken, []string{"ws"}) })
		return broken
	})
}

// finishForWSRestart ends a turn that lost its ws tools and returns the
// replacement holder, on which the one automatic continuation now runs as
// input.
func finishForWSRestart(t *testing.T, h *leadHarness, id, holder, input string) string {
	t.Helper()
	if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
		t.Fatalf("restart before idle: %v", h.holders.opList())
	}
	completeRecoveryWorker(t, h, BackendClaude, holder)
	c := h.runner.conv(id)
	next := waitForWSContinuationInput(t, h, id, holder, input)
	var bounded bool
	c.do(func() { bounded = c.mcpToolRestarted["ws"] })
	if !bounded || h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("expected one bounded restart, bounded=%v ops=%v", bounded, h.holders.opList())
	}
	return next
}

// waitForWSContinuation waits until the automatic continuation runs on the
// process that replaced holder, and returns that process's holder. No other
// input may have reached it.
func waitForWSContinuation(t *testing.T, h *leadHarness, id, holder string) string {
	t.Helper()
	return waitForWSContinuationInput(t, h, id, holder, wsToolLossContinuePrompt(!h.record(id).Lead))
}

// waitForWSContinuationInput is waitForWSContinuation for a continuation sent
// as input.
func waitForWSContinuationInput(t *testing.T, h *leadHarness, id, holder, input string) string {
	t.Helper()
	var next string
	wstestutil.Wait(t, "automatic continuation running on the replacement", func() (bool, string) {
		rec := h.record(id)
		next = rec.HolderID
		ready := next != "" && next != holder && h.state(id).Status == StatusRunning &&
			rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing
		return ready, fmt.Sprintf("holder=%q entry=%+v state=%+v ops=%v", next, rec.WSToolLoss, h.state(id), h.holders.opList())
	})
	if in := h.userInputs(next); len(in) != 1 || in[0] != input {
		t.Fatalf("inputs on the replacement = %q, want one automatic continuation", in)
	}
	return next
}

func TestClaudeMCPInitToolsRecovery(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"worker", "lead"} {
		for _, outcome := range []string{"zero calls", "successful call"} {
			t.Run(role+"/"+outcome, func(t *testing.T) {
				h, got, id, holder := startReportedMCPToolsTurn(t, role)
				c := h.runner.conv(id)
				h.holders.out(holder, wsToolsInit(role, []string{}))
				waitForWSRefresh(t, c, h, holder)
				var broken bool
				c.do(func() {
					broken = c.mcpInitToolsMissing["ws"] && c.mcpToolBroken["ws"] && !c.mcpSeen["ws"] && slices.Equal(c.mcpBroken, []string{"ws"})
				})
				if !broken || !strings.Contains(h.log.String(), "mcp server ws reconnected without its tools") {
					t.Fatal("connected status did not leave ws broken after the successful reconnect")
				}

				if outcome == "successful call" {
					wsToolCall(h, holder, "restored", false)
					eventually(t, "working tool cancels the idle restart", func() bool {
						var cleared bool
						c.do(func() {
							cleared = c.mcpSeen["ws"] && !c.mcpInitToolsMissing["ws"] && !c.mcpToolBroken["ws"] && len(c.mcpBroken) == 0
						})
						return cleared
					})
					completeRecoveryWorker(t, h, BackendClaude, holder)
					h.idle(id)
					h.quiesce(id)
					if h.holders.opCount("launch") != 1 || h.holders.opCount("stop") != 0 {
						t.Fatalf("restarted after successful call: %v", h.holders.opList())
					}
					return
				}

				second := finishForWSRestart(t, h, id, holder, wsToolLossContinuePrompt(role != "lead"))
				if mails := got.list(); len(mails) != 0 {
					t.Fatalf("parent mail before the continued turn settled: %+v", mails)
				}
				h.holders.out(second, stateLine(HarnessRunning), wsToolsInit(role, []string{"mcp__ws__do"}))
				h.sync(id, second)
				var bounded bool
				c.do(func() {
					bounded = c.mcpSeen["ws"] && !c.mcpInitToolsMissing["ws"] && c.mcpToolRestarted["ws"] && len(c.mcpBroken) == 0
				})
				if !bounded {
					t.Fatal("healthy init failed to preserve the tool restart limit")
				}
				h.holders.out(second, replyLine("u2", "complete report"), resultLine(), stateLine(HarnessIdle))
				h.idle(id)
				h.quiesce(id)
				mails := got.list()
				if role == "lead" && len(mails) != 0 || role == "worker" && (len(mails) != 1 || mails[0].env.Content != "complete report") {
					t.Fatalf("parent mail after the continued turn = %+v", mails)
				}
				if in := h.userInputs(second); len(in) != 1 || h.record(id).WSToolLoss != nil {
					t.Fatalf("continued more than once: inputs=%q entry=%+v", in, h.record(id).WSToolLoss)
				}

				// A later turn that loses its tools again meets the restart limit.
				h.send(id, "two")
				h.holders.out(second, stateLine(HarnessRunning))
				wsToolCall(h, second, "first", true)
				waitForWSRefresh(t, c, h, second)
				c.do(func() { broken = len(c.mcpBroken) != 0 })
				if broken {
					t.Fatal("first failed call on the replacement skipped its reconnect grace")
				}
				wsToolCall(h, second, "second", true)
				waitForWSBroken(t, c)
				assertOneWSRefresh(t, h, second)
				completeRecoveryWorker(t, h, BackendClaude, second)
				h.idle(id)
				h.quiesce(id)
				if h.holders.opCount("launch") != 2 || h.holders.opCount("stop") != 1 {
					t.Fatalf("restart loop: %v", h.holders.opList())
				}
				if in := h.userInputs(second); len(in) != 2 {
					t.Fatalf("continued although the restart was barred: %q", in)
				}
				mails = got.list()
				if role == "lead" && len(mails) != 0 || role == "worker" && (len(mails) != 2 || !strings.Contains(mails[1].env.Content, wsToolLossWarningHeader)) {
					t.Fatalf("parent mail after the barred restart = %+v", mails)
				}
			})
		}
	}
}

// Gate the request before the fake holder queues its answer. Blocking the
// output stream itself would also block the intervening live tool results.
type mcpStatusInputGate struct {
	HolderHost
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (g *mcpStatusInputGate) Input(id string, data []byte, eof bool) error {
	var line struct{ Request struct{ Subtype string } }
	if json.Unmarshal(data, &line) == nil && line.Request.Subtype == "mcp_status" {
		g.once.Do(func() {
			close(g.entered)
			<-g.release
		})
	}
	return g.HolderHost.Input(id, data, eof)
}

func TestClaudeMCPInitLiveSuccessDuringCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                              string
		statusError, before, after, probe bool
	}{
		{name: "late status error", statusError: true},
		{name: "late connected"},
		{name: "queued failures superseded", before: true},
		{name: "later failure still counts", statusError: true, before: true, after: true},
		{name: "untargeted probe preserved", before: true, probe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLeadHarness(t)
			entered, gate := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			h.opts.Holders = &mcpStatusInputGate{HolderHost: h.holders, entered: entered, release: gate}
			h.startAt(initToolsEndpoint)
			id, holder := h.runLead("one")
			c := h.runner.conv(id)
			h.holders.setControl("mcp_reconnect", "", "")
			if tc.statusError {
				h.holders.setControl("mcp_status", "status unavailable", "")
			} else {
				h.holders.setControl("mcp_status", "", `{"mcpServers":[{"name":"ws","status":"connected"}]}`)
			}
			h.holders.out(holder, stateLine(HarnessRunning), wsToolsInit("lead", []string{}))
			wait(t, "status pending after reconnect", entered)
			if tc.before {
				wsToolCall(h, holder, "before", true)
				h.holders.out(holder, wsServerInit("lead", MCPFailed, []string{}))
				eventually(t, "both kinds of ws failure queued", func() bool {
					var queued bool
					c.do(func() { queued = slices.Contains(c.mcpAgainRefresh, "ws") && slices.Contains(c.mcpAgainNames, "ws") })
					return queued
				})
			}
			wsToolCall(h, holder, "restored", false)
			eventually(t, "working tool while status is pending", func() bool {
				var seen bool
				c.do(func() { seen = c.mcpChecking && c.mcpSeen["ws"] && !c.mcpInitToolsMissing["ws"] })
				return seen
			})
			if tc.probe {
				workerMCPFailure(h, holder)
				eventually(t, "untargeted check queued", func() bool {
					var queued bool
					c.do(func() { queued = c.mcpAgain })
					return queued
				})
			}
			if tc.after {
				wsToolCall(h, holder, "after", true)
				eventually(t, "new failure queued after success", func() bool {
					var queued bool
					c.do(func() { queued = c.mcpToolBroken["ws"] && slices.Contains(c.mcpAgainRefresh, "ws") })
					return queued
				})
			}
			release()
			waitForWSCheck(t, c)
			if tc.probe {
				assertWSControls(t, h, holder, []string{"reconnect ws", "status", "status"})
			} else {
				assertOneWSRefresh(t, h, holder)
			}
			if tc.after {
				waitForWSBroken(t, c)
				finishForWSRestart(t, h, id, holder, wsToolLossContinuePrompt(false))
				return
			}
			if strings.Contains(h.log.String(), "mcp server ws did not reconnect") {
				t.Fatal("reported failure after a successful live call")
			}
			finishHealthyWSTurn(t, h, id, holder)
		})
	}
}

func finishHealthyWSTurn(t *testing.T, h *leadHarness, id, holder string) {
	t.Helper()
	completeRecoveryWorker(t, h, BackendClaude, holder)
	h.idle(id)
	h.quiesce(id)
	c := h.runner.conv(id)
	var healthy bool
	c.do(func() {
		healthy = !c.mcpChecking && len(c.mcpBroken) == 0 && !c.mcpToolBroken["ws"] && !c.mcpInitToolsMissing["ws"]
	})
	if !healthy || h.holders.opCount("launch") != 1 || h.holders.opCount("stop") != 0 {
		t.Fatalf("expected healthy holder at idle, healthy=%v ops=%v", healthy, h.holders.opList())
	}
}

func TestClaudeMCPRejoinWaitMissRefresh(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		role       string
		failedInit bool
	}{
		{"worker", false}, {"lead", false},
		{"worker", true}, {"lead", true},
	} {
		t.Run(fmt.Sprintf("%s/failed-init=%t", tc.role, tc.failedInit), func(t *testing.T) {
			h, id, holder := startMCPToolsTurn(t, tc.role)
			token := h.record(id).MCPToken
			if token == "" {
				t.Fatal("no saved bearer")
			}
			h.runner.Close()
			h.holders.restart()
			if tc.failedInit {
				// Appended after Close, so this init is above the saved cursor.
				h.holders.out(holder, wsServerInit(tc.role, MCPFailed, []string{}))
			}
			entered, gate := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			h.opts.Holders = &replayStatusGate{HolderHost: h.holders, entered: entered, release: gate}
			// Lead attachment precedes the first scan. Seed the timeout outcome
			// before Start so both paths see the same miss without a global timer.
			h.runner = NewRunner(h.opts)
			h.runner.SetEndpoint(initToolsEndpoint)
			h.runner.mu.Lock()
			h.runner.recordMCPWaitMissLocked(token)
			h.runner.mu.Unlock()
			h.runner.Start(func(string, string) { h.notes.Add(1) })
			t.Cleanup(h.runner.Close)
			t.Cleanup(h.holders.drain)
			wait(t, "holder status held after route restoration", entered)
			c := h.runner.conv(id)
			if tc.failedInit {
				eventually(t, "replayed failed init recovered before ReplayDone", func() bool {
					var done bool
					c.do(func() { done = c.mcpReconnectAttempted["ws"] && !c.mcpChecking && c.mcpSeen["ws"] })
					return done
				})
				assertOneWSRefresh(t, h, holder)
			}
			var pending bool
			c.do(func() {
				pending = c.replaying && c.rejoinMCPCheck && !c.mcpChecking && c.mcpReconnectAttempted["ws"] == tc.failedInit
			})
			if !pending || !tc.failedInit && slices.Contains(h.controlSubtypes(holder), "mcp_reconnect") {
				t.Fatal("wait-miss probe did not wait for ReplayDone")
			}
			release()
			wait(t, "rejoined", h.runner.rejoined)
			waitForWSCheck(t, c)
			want := []string{"reconnect ws", "status"}
			if tc.failedInit {
				want = append(want, "reconnect ws", "status")
			}
			assertWSControls(t, h, holder, want)
			var healthy bool
			c.do(func() {
				healthy = !c.rejoinMCPCheck && c.turn && c.mcpSeen["ws"] && !c.mcpToolBroken["ws"] && len(c.mcpBroken) == 0
			})
			if !healthy || h.holders.opCount("launch") != 1 || h.holders.opCount("stop") != 0 {
				t.Fatalf("healthy rejoin did not keep the open turn: %v", h.holders.opList())
			}
			if log := h.log.String(); !strings.Contains(log, "missed wait before restoration") || strings.Contains(log, token) {
				t.Fatal("missing or unsafe wait-miss diagnostic")
			}

			if tc.failedInit {
				finishHealthyWSTurn(t, h, id, holder)
				return
			}
			// The replay refresh used this process's first reconnect attempt.
			wsToolCall(h, holder, "after-rejoin", true)
			waitForWSBroken(t, c)
			assertOneWSRefresh(t, h, holder)
			finishForWSRestart(t, h, id, holder, restartedContinuationInput(tc.role))
		})
	}
}
func TestClaudeMCPInitTwoTurnsWithBackgroundTasks(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"worker", "lead"} {
		for _, recovery := range []string{"omitted", "live success", "listed"} {
			t.Run(role+"/"+recovery, func(t *testing.T) {
				h, id, holder := startMCPToolsTurn(t, role)
				c := h.runner.conv(id)
				h.holders.out(holder, tasksLine(1), wsToolsInit(role, []string{}))
				waitForWSRefresh(t, c, h, holder)
				completeRecoveryWorker(t, h, BackendClaude, holder)
				wstestutil.Wait(t, "first turn ended with task and restart due", func() (bool, string) {
					var ready bool
					c.do(func() { ready = !c.turn && c.bgTasks == 1 && c.mcpInitToolsMissing["ws"] && c.mcpRestartDue() })
					return ready, "waiting for deferred recovery"
				})
				h.quiesce(id)
				if h.holders.opCount("stop") != 0 || h.holder(id) != holder {
					t.Fatal("background task did not preserve the first holder")
				}

				h.send(id, "two")
				// Omit the key entirely: wsToolsInit(nil) would encode null.
				var init map[string]any
				if err := json.Unmarshal([]byte(wsToolsInit(role, []string{})), &init); err != nil {
					t.Fatal(err)
				}
				delete(init, "tools")
				if recovery == "listed" {
					init["tools"] = []string{"mcp__ws__do"}
					// A prior tool restart remains bounded even when transport recovers.
					c.do(func() { c.mcpToolRestarted = map[string]bool{"ws": true} })
				}
				h.holders.out(holder, stateLine(HarnessRunning), jsonLine(init))
				// sync drains its synthetic tasks; keep the second turn open
				// until the real background task count has been restored.
				h.sync(id, holder)
				h.holders.out(holder, tasksLine(1))
				wstestutil.Wait(t, "second turn retains background task", func() (bool, string) {
					var ready bool
					c.do(func() { ready = c.turn && c.bgTasks == 1 })
					return ready, "waiting for second turn"
				})

				var missing, seen, toolBroken, restarted, restartDue bool
				var broken []string
				c.do(func() {
					missing, seen = c.mcpInitToolsMissing["ws"], c.mcpSeen["ws"]
					toolBroken, restarted = c.mcpToolBroken["ws"], c.mcpToolRestarted["ws"]
					broken, restartDue = slices.Clone(c.mcpBroken), c.mcpRestartDue()
				})
				if recovery == "listed" {
					if missing || !seen || len(broken) != 0 || !restarted || restartDue {
						t.Error("listed tools did not clear connection recovery while preserving tool restart bound")
					}
				} else if !missing || !toolBroken || !slices.Equal(broken, []string{"ws"}) || !restartDue {
					t.Error("omitted tools cancelled deferred restart")
				}
				if recovery == "live success" {
					wsToolCall(h, holder, "second-turn-restored", false)
					h.sync(id, holder)
					h.holders.out(holder, tasksLine(1))
					wstestutil.Wait(t, "live success clears missing tools and restart", func() (bool, string) {
						var ready bool
						c.do(func() {
							ready = c.bgTasks == 1 && c.mcpSeen["ws"] && !c.mcpInitToolsMissing["ws"] && !c.mcpToolBroken["ws"] && len(c.mcpBroken) == 0 && !c.mcpRestartDue()
						})
						return ready, "waiting for live recovery"
					})
				}
				h.holders.out(holder, replyLine("second-turn", "done"), resultLine(), stateLine(HarnessIdle))
				wstestutil.Wait(t, "second turn ended before task drain", func() (bool, string) {
					var ready bool
					c.do(func() { ready = !c.turn && c.bgTasks == 1 })
					return ready, "waiting for second result"
				})
				h.quiesce(id)
				if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 || h.holder(id) != holder {
					t.Fatal("restarted before background tasks drained")
				}
				h.holders.out(holder, tasksLine(0))
				if recovery != "omitted" {
					h.sync(id, holder)
					h.quiesce(id)
					if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
						t.Fatal("healthy second turn restarted at task drain")
					}
					return
				}
				wstestutil.Wait(t, "one bounded restart after task drain", func() (bool, string) {
					var bounded bool
					c.do(func() { bounded = c.mcpToolRestarted["ws"] && !c.mcpRestartDue() })
					ready := bounded && h.holder(id) != holder && h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2
					return ready, fmt.Sprint(h.holders.opList())
				})
				h.quiesce(id)
				if h.holders.opCount("stop") != 1 || h.holders.opCount("launch") != 2 {
					t.Fatal("task drain caused a restart loop")
				}
			})
		}
	}
}
