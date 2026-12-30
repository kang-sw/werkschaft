package mcp

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardRelatableConversationLineage(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	host := newFakePiAgents()
	f.s.agents = host
	lead := wsmailbox.ReplyID(f.key)
	host.states["child"] = wsagent.State{ID: "child", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead}}
	host.states["nested"] = wsagent.State{ID: "nested", Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: "child"}}
	host.states["foreign"] = wsagent.State{ID: "foreign", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "other"}}
	host.states["card"] = wsagent.State{ID: "card"}
	for _, id := range []string{"child", "nested"} {
		f.update(t, `<wb:topic name="work"><wb:relate agent="id:`+id+`" role="builder"/></wb:topic>`)
	}
	for _, id := range []string{"foreign", "card", "missing"} {
		response := f.call(t, "whiteboard.update", map[string]any{"commands": `<wb:topic name="work"><wb:relate agent="id:` + id + `"/></wb:topic>`})
		if !isToolError(response) {
			t.Fatalf("accepted non-descendant %s: %s", id, response)
		}
	}
	delete(host.states, "child")
	f.update(t, `<wb:topic name="work"><wb:relate agent="id:child" action="remove"/></wb:topic>`)
}

func TestWhiteboardAgentLifecycleRoutingReplayAndQueueDrain(t *testing.T) {
	f := newWhiteboardFixture(t)
	host := newFakePiAgents()
	f.s.agents = host
	lead := wsmailbox.ReplyID(f.key)
	host.states["child"] = wsagent.State{ID: "child", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead}}
	f.update(t, `<wb:topic name="work"><wb:relate agent="id:child" role="builder"/></wb:topic>`)
	stores := f.s.sessions.boards
	if len(stores.relatedAgentBoards(lead, "child")) != 1 || len(stores.relatedAgentBoards("foreign", "child")) != 0 {
		t.Fatal("lineage routing lost")
	}
	before := wsstate.FileIOCounters()
	if len(stores.relatedAgentBoards(lead, "unrelated")) != 0 || stores.agentRelated(f.root, f.key, "unrelated") {
		t.Fatal("unrelated agent indexed")
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatal("unrelated event did file I/O")
	}
	// Dashboard reads use an anonymous key; they must retain the board owner.
	if err := stores.useDirectory(stores.boardDirForKey(f.key), f.root, "", nil, false, func(*whiteboardSlot) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if target := stores.relatedAgentBoards(lead, "child"); len(target) != 1 || target[0].key != f.key {
		t.Fatalf("anonymous read lost owner: %+v", target)
	}
	q := newWhiteboardAgentQueue(f.s)
	f.s.whiteboardAgentQueue = q
	st := host.states["child"]
	transition := wsagent.LifecycleTransition{Kind: "started", HolderID: "holder", TurnStartSeq: 7, At: time.Now()}
	st.Transition = &transition
	f.s.workerRowChanged(st)
	f.s.workerRowChanged(st)
	transition.Kind = "completed" // queued events must have copied identity.
	f.s.workerRowChanged(st)
	q.close()
	f.s.whiteboardAgentQueue = nil
	record, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, doc := range record.Whiteboard.Topics {
		for _, entry := range doc.Entries {
			var event wswhiteboard.AgentEvent
			if json.Unmarshal(entry.AgentEvent, &event) == nil && event.Kind != "add" {
				kinds = append(kinds, event.Kind)
			}
		}
	}
	if !reflect.DeepEqual(kinds, []string{"started", "completed"}) {
		t.Fatalf("queued lifecycle=%v", kinds)
	}
	// Replay via a fresh observer keeps no process-local dedupe state.
	rev := stores.Revision(f.root, f.key)
	f.s.applyWhiteboardAgent(whiteboardAgentDelta{root: f.root, key: f.key, event: wswhiteboard.AgentEvent{
		ReplyID: "child", Kind: "completed", HolderID: "holder", TurnStartSeq: 7}, at: time.Now()})
	if stores.Revision(f.root, f.key) != rev {
		t.Fatal("replayed lifecycle appended twice")
	}
}

// A server may observe workers for live rows without owning any whiteboards.
// This is the exact transition path that crashed the daemon's catalog server.
func TestWhiteboardWorkerTransitionWithoutBoardOwner(t *testing.T) {
	t.Parallel()

	host := newFakePiAgents()
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Env: []string{}, Agents: host})
	defer s.Close()
	st := wsagent.State{ID: "child", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "lead"},
		Transition: &wsagent.LifecycleTransition{Kind: "completed", At: time.Now()}}
	if host.watcherCount() != 1 {
		t.Fatal("worker observer not installed")
	}
	host.emit(st)
	s.applyWhiteboardAgent(whiteboardAgentDelta{})
	var absent *Server
	absent.queueWhiteboardAgent(st, "lead")
	absent.applyWhiteboardAgent(whiteboardAgentDelta{})
	if absent.agentBoardKey("lead") != "" || absent.relatableAgent("", nil)("child") {
		t.Fatal("nil server routed agent")
	}
	var stores *WhiteboardStores
	if stores.relatedAgentBoards("lead", "child") != nil || stores.agentRelated("", "", "child") {
		t.Fatal("nil store routed agent")
	}
	stores.indexRelatedAgents("", "", "", nil)
}
