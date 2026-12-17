package mcp

import (
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type badgeAgentHost struct {
	records map[string]wsagent.Record
}

func (h *badgeAgentHost) RecordByReplyID(id string) (wsagent.Record, bool) {
	r, ok := h.records[id]
	return r, ok
}
func (h *badgeAgentHost) Lineage(id string) (wsagent.State, error) {
	if rec, ok := h.records[id]; ok {
		// Runner.Lineage projects identity through closedState even when the
		// record is open. Only the persisted closure fields prove closure.
		return wsagent.State{ID: id, Status: wsagent.StatusClosed, ClosedAt: rec.ClosedAt, HandedOffAt: rec.HandedOffAt}, nil
	}
	return wsagent.State{}, errors.New("not found")
}

func TestDashboardAgentBadgeProjection(t *testing.T) {
	t.Parallel()

	host := &badgeAgentHost{records: map[string]wsagent.Record{"child": {Label: "worker", Model: "record-model", Tier: "large"}}}
	if st, err := host.Lineage("child"); err != nil || st.Status != wsagent.StatusClosed || st.ClosedAt != "" {
		t.Fatal("test host must match the runner's identity-only Lineage contract")
	}
	snap := &wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:child", Status: "running", Label: "reviewer", Model: "live-model", Alive: true}}}
	src := &DashboardSessionSource{}
	src.SetBoardAgentSources(host, func(id string) *wslive.Snapshot {
		if id != "owner" {
			t.Fatalf("snapshot looked up %q", id)
		}
		return snap
	})
	project := func() wswhiteboard.AgentBadge { b, _ := src.boardAgents("owner").AgentStatus("child"); return b }
	if b := project(); b.Status != "running" || b.Label != "reviewer" || b.Model != "live-model" || b.Tier != "large" || !b.Alive {
		t.Fatalf("running projection: %+v", b)
	}
	for _, tc := range []struct {
		status         string
		holding, alive bool
		label          string
	}{
		{"done", false, false, "done"}, {"done", true, true, "idle"}, {"done", false, true, "done · alive"}, {"failed", false, false, "failed"},
	} {
		snap.Agents[0].Status, snap.Agents[0].Holding, snap.Agents[0].Alive = tc.status, tc.holding, tc.alive
		if b := project(); b.StateLabel() != tc.label {
			t.Fatalf("%+v => %+v", tc, b)
		}
	}
	// A stale running row cannot revive a conversation closed in the runner.
	snap.Agents[0].Status = "running"
	host.records["child"] = wsagent.Record{ClosedAt: "2026-12-01T00:00:00Z", Label: "retained", Model: "record-model", Tier: "large"}
	if b := project(); b.Status != "closed" || b.Alive || b.Holding || b.Label != "retained" {
		t.Fatalf("closure precedence: %+v", b)
	}
	host.records["child"] = wsagent.Record{Label: "retained", HandedOffAt: "2026-12-01T00:00:00Z"}
	if b := project(); b.Status != "closed" {
		t.Fatalf("handoff closure: %+v", b)
	}
	host.records["child"] = wsagent.Record{Label: "held", HolderID: "holder", HandedOffAt: "2026-12-01T00:00:00Z"}
	snap.Agents = []wslive.Agent{{ID: "pi:child", Status: "running", Alive: true}}
	if b := project(); b.Status != "running" || !b.Alive || b.Label != "held" {
		t.Fatalf("held worker downgrade fence: %+v", b)
	}
	host.records["child"] = wsagent.Record{Label: "retained"}
	snap.Agents = nil
	if b := project(); b.StateLabel() != "unavailable" || b.Label != "retained" {
		t.Fatalf("missing snapshot: %+v", b)
	}
	resolver := src.boardAgents("owner")
	resolver.AgentStatus("missing")
	ids, _ := resolver.captured()
	if !reflect.DeepEqual(ids, []string{"missing"}) {
		t.Fatalf("missing relation dependency lost: %v", ids)
	}
}

func TestDashboardAgentBadgeMemoDeltas(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.boards.topicRenders = map[string]int{}
	f.update(t, `<wb:topic name="alpha"><wb:body>work</wb:body></wb:topic><wb:topic name="beta"><wb:body>independent</wb:body></wb:topic>`)
	update := func(kind string) {
		t.Helper()
		if err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
			return slot.board.Update(func(s *wswhiteboard.State) error {
				raw, _ := json.Marshal(wswhiteboard.AgentEvent{V: 1, ReplyID: "child", Kind: kind, Role: "review"})
				s.EntrySeq++
				s.Topics[0].Entries = append(s.Topics[0].Entries, wswhiteboard.Entry{ID: "e" + strconv.Itoa(s.EntrySeq), Kind: wswhiteboard.EntrySystem, AgentEvent: raw})
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
	}
	update("add")
	host := &badgeAgentHost{records: map[string]wsagent.Record{"child": {Tier: "large"}}}
	snap := &wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:child", Status: "running", Model: "model"}, {ID: "pi:other", Status: "running"}}}
	src.SetBoardAgentSources(host, func(string) *wslive.Snapshot { return snap })
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	// The first render discovers its external watch list; a second read
	// establishes the stamp before testing live-only invalidation.
	readPageOK(t, src, reg)
	first := readPageOK(t, src, reg)
	before, topics := boardRenders(src), topicRenderCounts(src)
	if !reflect.DeepEqual(first.BoardAgents, []string{"child"}) || !strings.Contains(string(pageBoardHTML(first)), `href="/s/child"`) {
		t.Fatalf("badge or relation dependency absent: %v", first.BoardAgents)
	}
	snap.Agents[0].OutputTps++
	snap.Agents[1].Status = "failed"
	unchanged := readPageOK(t, src, reg)
	if boardRenders(src) != before || unchanged.BoardUnits != first.BoardUnits {
		t.Fatal("activity or unrelated status rendered board")
	}
	snap.Agents[0].Status, snap.Agents[0].Holding, snap.Agents[0].Alive = "done", true, true
	changed := readPageOK(t, src, reg)
	if changed.BoardAgentStamp == first.BoardAgentStamp || !strings.Contains(string(pageBoardHTML(changed)), ">idle</span>") || boardRenders(src) != before+1 {
		t.Fatal("related status did not refresh board")
	}
	after := topicRenderCounts(src)
	if after["alpha"] != topics["alpha"]+1 || after["beta"] != topics["beta"] {
		t.Fatalf("status rendered unrelated topic: %v -> %v", topics, after)
	}
	host.records["child"] = wsagent.Record{ClosedAt: "closed", Tier: "large"}
	closed := readPageOK(t, src, reg)
	if !strings.Contains(string(pageBoardHTML(closed)), `data-agent-status="closed"`) || len(closed.BoardAgents) != 1 {
		t.Fatal("closed relation not retained")
	}
	update("remove")
	removed := readPageOK(t, src, reg)
	if len(removed.BoardAgents) != 0 || strings.Contains(string(pageBoardHTML(removed)), `class="wb-agent"`) {
		t.Fatal("removed relation retained")
	}
}

func TestBoardAgentTopicRelationsResidentOnly(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	boards := f.s.sessions.boards
	src := dashboardPageSource(t, nil, boards)
	f.update(t, `<wb:topic name="alpha"><wb:body>work</wb:body></wb:topic>`)
	if err := boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(state *wswhiteboard.State) error {
			raw, _ := json.Marshal(wswhiteboard.AgentEvent{V: 1, ReplyID: "child", Role: "review", Kind: "add"})
			state.EntrySeq++
			state.Topics[0].Entries = append(state.Topics[0].Entries, wswhiteboard.Entry{ID: "e" + strconv.Itoa(state.EntrySeq), Kind: wswhiteboard.EntrySystem, AgentEvent: raw})
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	host := &badgeAgentHost{records: map[string]wsagent.Record{"child": {Label: "worker"}}}
	src.SetBoardAgentSources(host, func(string) *wslive.Snapshot {
		return &wslive.Snapshot{Agents: []wslive.Agent{{ReplyID: "child", Status: "running"}}}
	})
	stamp := src.BoardAgentStamp(f.replyID(), []string{"child"})
	boards.mu.Lock()
	slot := boards.slots[boards.boardDirForReplyID(f.replyID())]
	due := slot.due
	boards.mu.Unlock()
	// Bind and close src's shared sessions.db handle so any session-key/DB
	// lookup fails, proving BoardTopicAgents reads only resident board state
	// with zero I/O.
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	src.ShareSessionRecords(caches)
	if err := caches.Close(); err != nil {
		t.Fatalf("caches.Close: %v", err)
	}
	drainMCPBackground(t)
	before := wsstate.FileIOCounters()
	got := src.BoardTopicAgents(f.replyID())
	want := map[string][]wswhiteboard.TopicAgentLink{"alpha": {{ReplyID: "child", Role: "review"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links=%v", got)
	}
	if got := src.BoardTopicAgents("unheld"); len(got) != 0 {
		t.Fatalf("unheld=%v", got)
	}
	after := wsstate.FileIOCounters()
	var fileIODelta int64
	for site, n := range after {
		if !strings.HasPrefix(site, "file_io_site:") || strings.Contains(site, "wsdirwatch/") {
			continue
		}
		fileIODelta += n - before[site]
	}
	if fileIODelta != 0 {
		t.Fatalf("file operations=%d", fileIODelta)
	}
	if stamp != src.BoardAgentStamp(f.replyID(), []string{"child"}) {
		t.Fatal("badge stamp changed")
	}
	boards.mu.Lock()
	if slot.due != due {
		t.Error("passive lookup renewed idle lease")
	}
	boards.mu.Unlock()
	if _, err := os.Stat(boards.boardDirForReplyID("unheld")); !os.IsNotExist(err) {
		t.Fatalf("unheld board opened: %v", err)
	}
}
