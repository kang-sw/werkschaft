package wsagent

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func routerReadDenied(t *testing.T, r *Runner, id, key string) {
	t.Helper()
	for _, tool := range []string{"whiteboard.query", "agenda.list", "agent.list"} {
		if target, children, ok := r.RouterExploreRead(id, key, tool); ok || target != "" || children != nil {
			t.Fatalf("%s retained owning-Lead read authority", tool)
		}
	}
}

func routerReadChange(t *testing.T, c *conv, change func()) {
	t.Helper()
	if !c.doLoop(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		change()
	}) {
		t.Fatal("fixture loop ended before mutation")
	}
}

func TestRouterExploreReadLive(t *testing.T) {
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		t.Run(string(mode), func(t *testing.T) {
			f := newSilentFixture(t)
			stampLeadModeForRouterTest(t, f.runner, f.lead.ReplyID, mode)
			w := f.explore(t)
			id, key := w.c.id, w.hello.Env[EnvAgentSessionKey]
			before := mustJSON(t, w.c.record())
			for _, tool := range []string{"whiteboard.query", "agenda.list", "agent.list"} {
				target, children, ok := f.runner.RouterExploreRead(id, key, tool)
				if !ok || target != f.lead.WSKey {
					t.Fatalf("%s did not resolve the live owner", tool)
				}
				if tool == "agent.list" {
					if children == nil || len(children) != 0 {
						t.Fatalf("silent-only children = %+v, want []", children)
					}
				} else if children != nil {
					t.Fatalf("%s fetched children", tool)
				}
			}
			if after := mustJSON(t, w.c.record()); string(before) != string(after) || strings.Contains(string(after), f.lead.WSKey) {
				t.Fatal("read changed the worker record or persisted the owner key")
			}
			w.p.reply("done")
			silentReceipt(t, w.receipt, id, TurnDone, "done")
			if _, children, ok := f.runner.RouterExploreRead(id, key, "agent.list"); !ok || children == nil || len(children) != 0 {
				t.Fatal("idle explorer lost its read binding or appeared as a delegated child")
			}
			f.runner.revokeToken(id)
			wstestutil.WaitSignal(t, "token revocation", w.void)
			routerReadDenied(t, f.runner, id, key)
		})
	}
}

func TestRouterExploreReadCredentials(t *testing.T) {
	f := newSilentFixture(t)
	w := f.explore(t)
	r, id, key := f.runner, w.c.id, w.hello.Env[EnvAgentSessionKey]
	for _, cred := range []struct{ id, key string }{
		{id, ""}, {id, "wrong-key"}, {id, f.lead.WSKey},
		{f.lead.ReplyID, key}, {"unrelated", key}, {f.lead.ReplyID, f.lead.WSKey},
	} {
		routerReadDenied(t, r, cred.id, cred.key)
	}
	routerReadDenied(t, nil, id, key)
	for _, tool := range []string{
		"", "whiteboard.update", "whiteboard.execute", "whiteboard.explore", "whiteboard.load", "compact",
		"agenda.set", "agenda.clear", "agent.spawn", "agent.spawn_playbook", "agent.interrupt", "agent.list.extra",
		"mailbox.history", "mailbox.read", "note.query", "transcript.read", "transcript.search", "git.log", "tickets.query",
	} {
		if target, children, ok := r.RouterExploreRead(id, key, tool); ok || target != "" || children != nil {
			t.Fatalf("accepted implicit owner targeting for %q", tool)
		}
	}
}

func TestRouterExploreReadLiveProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *silentFixture, silentWorker)
	}{
		{"revoked worker", func(_ *testing.T, _ *silentFixture, w silentWorker) { w.c.silent.revoked.Store(true) }},
		{"disconnected token", func(_ *testing.T, f *silentFixture, w silentWorker) {
			f.runner.mu.Lock()
			f.runner.mcpTokens[w.token].connected = make(chan struct{})
			f.runner.mu.Unlock()
		}},
		{"token restriction", func(_ *testing.T, f *silentFixture, w silentWorker) {
			f.runner.mu.Lock()
			f.runner.mcpTokens[w.token].hello.RouterExplore = false
			f.runner.mu.Unlock()
		}},
		{"generation", func(t *testing.T, f *silentFixture, _ silentWorker) {
			c := f.runner.resident(f.lead.ReplyID)
			routerReadChange(t, c, func() { c.rec.OpenGen++ })
		}},
		{"workflow rotation", func(t *testing.T, f *silentFixture, _ silentWorker) {
			stampLeadModeForRouterTest(t, f.runner, f.lead.ReplyID, wsflowmode.ModeVanilla)
		}},
		{"foreign parent", func(t *testing.T, _ *silentFixture, w silentWorker) {
			routerReadChange(t, w.c, func() { w.c.rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: "foreign"} })
		}},
		{"missing runtime marker", func(t *testing.T, _ *silentFixture, w silentWorker) {
			routerReadChange(t, w.c, func() { w.c.rec.silent = nil })
		}},
		{"wrong permission", func(t *testing.T, _ *silentFixture, w silentWorker) {
			routerReadChange(t, w.c, func() { w.c.workerPermissionLevel = PermissionWorkdirWrite })
		}},
		{"closed lead", func(t *testing.T, f *silentFixture, _ silentWorker) {
			if _, err := f.runner.CloseConversation(f.lead.ReplyID); err != nil {
				t.Fatal(err)
			}
		}},
		{"retired worker", func(t *testing.T, f *silentFixture, w silentWorker) {
			f.runner.closeRouterExplore(w.c.id)
			wstestutil.WaitSignal(t, "worker retirement", w.c.done)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSilentFixture(t)
			stampLeadModeForRouterTest(t, f.runner, f.lead.ReplyID, wsflowmode.ModeWSFlow)
			w := f.explore(t)
			if _, _, ok := f.runner.RouterExploreRead(w.c.id, w.hello.Env[EnvAgentSessionKey], "agenda.list"); !ok {
				t.Fatal("fixture lacks a live read binding")
			}
			tc.mutate(t, f, w)
			routerReadDenied(t, f.runner, w.c.id, w.hello.Env[EnvAgentSessionKey])
		})
	}
}

func TestRouterExploreReadRejectsBoardExecutor(t *testing.T) {
	f := newBoardRunner(t)
	_, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
	w := f.launch(t, route)
	routerReadDenied(t, f.runner, w.c.id, w.hello.Env[EnvAgentSessionKey])
}

func TestRouterExploreReadAgentList(t *testing.T) {
	f := newSilentFixture(t)
	// Ordinary children in this fixture use the normal worker discovery path.
	f.runner.opts.WorkerDirectTools = nil
	active := f.explore(t)
	idle := f.explore(t)
	idle.p.reply("done")
	silentReceipt(t, idle.receipt, idle.c.id, TurnDone, "done")
	key := active.hello.Env[EnvAgentSessionKey]
	caller := LeadCaller(f.lead.ReplyID, f.lead.Root, f.lead.Backend, f.config.Config)
	ordinary := f.runner.AgentList(caller)
	if len(ordinary) != 2 {
		t.Fatalf("ordinary listing lost silent children: %+v", ordinary)
	}
	if _, children, ok := f.runner.RouterExploreRead(active.c.id, key, "agent.list"); !ok || children == nil || len(children) != 0 {
		t.Fatal("active and idle silent workers appeared as delegated children")
	}
	resident, _ := f.agentRunning(caller, AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only", Label: "delegated"})
	for _, id := range []string{"retained-closed", "retained-parked"} {
		rec := Record{ReplyID: id, Parent: &caller.Parent, Root: f.root, Backend: BackendClaude,
			CreatedAt: "2026-01-01T00:00:00Z", Label: id, Model: "claude-small", Tier: "small"}
		f.runner.mu.Lock()
		if id == "retained-closed" {
			rec.ClosedAt = "2026-01-02T00:00:00Z"
			f.runner.storeClosedLocked(rec, f.runner.memoryClosedState(rec))
		} else {
			f.runner.registerParkedLocked(rec)
		}
		f.runner.indexChildLocked(rec)
		f.runner.mu.Unlock()
	}
	before := f.runner.AgentList(caller)
	_, children, ok := f.runner.RouterExploreRead(active.c.id, key, "agent.list")
	if !ok || len(children) != 3 {
		t.Fatalf("delegated listing = %+v", children)
	}
	want := slices.DeleteFunc(slices.Clone(before), func(child AgentChild) bool {
		return child.Address == AgentAddress(active.c.id) || child.Address == AgentAddress(idle.c.id)
	})
	if !reflect.DeepEqual(children, want) {
		t.Fatalf("redirected projection differs: got %+v, want %+v", children, want)
	}
	for _, id := range []string{resident, "retained-closed", "retained-parked"} {
		findAgent(t, children, id)
	}
	if after := f.runner.AgentList(caller); !reflect.DeepEqual(before, after) || len(after) != 5 {
		t.Fatal("redirected read changed ordinary Lead listing")
	}
	if f.runner.residentConv("retained-closed") || f.runner.residentConv("retained-parked") || !f.runner.isParked("retained-parked") {
		t.Fatal("listing hydrated retained children")
	}
	wire, err := json.Marshal(children)
	if err != nil || strings.Contains(string(wire), `"ws_key"`) || strings.Contains(string(wire), f.lead.WSKey) {
		t.Fatal("child list leaked an owner credential")
	}
}

func TestRouterExploreReadDisappearingState(t *testing.T) {
	f := newSilentFixture(t)
	w := f.explore(t)
	// Snapshot before teardown, then project after removal: the private marker
	// is no longer available, so even the stale state must be excluded.
	states := f.runner.Children(ParentRef{Kind: ParentLead, ReplyID: f.lead.ReplyID})
	if len(states) != 1 {
		t.Fatal("missing silent child snapshot")
	}
	f.runner.closeRouterExplore(w.c.id)
	wstestutil.WaitSignal(t, "silent worker removed", w.c.done)
	if children := f.runner.agentList(states, true); children == nil || len(children) != 0 {
		t.Fatalf("disappeared silent state leaked: %+v", children)
	}
}
