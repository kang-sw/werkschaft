package wsdashboard

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type hudIdentityHost struct {
	*stubRecordOnlyAgentHost
	calls []string
}

func (h *hudIdentityHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.calls = append(h.calls, id)
	rec, ok := h.records[id]
	return rec, ok
}

func TestHUDIdentityPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record *AgentRecordSnapshot
		row    HUDNode
		want   [3]string
	}{
		{"playbook worker", &AgentRecordSnapshot{Playbook: "explore", Role: "reviewer", Authority: "read-only"}, HUDNode{Playbook: "old", Role: "old", Authority: "full"}, [3]string{"explore", "reviewer", "read-only"}},
		{"bare stem", &AgentRecordSnapshot{Playbook: "explore:triage:small"}, HUDNode{}, [3]string{"explore", "worker", ""}},
		{"hosted worker", &AgentRecordSnapshot{Authority: "workdir-write"}, HUDNode{Role: "old"}, [3]string{"", "worker", "workdir-write"}},
		{"lead", &AgentRecordSnapshot{Lead: true, Authority: "full"}, HUDNode{}, [3]string{"", "lead", "full"}},
		{"explicit lead role", &AgentRecordSnapshot{Lead: true, Role: "orchestrator"}, HUDNode{}, [3]string{"", "orchestrator", ""}},
		{"legacy hosted record", &AgentRecordSnapshot{}, HUDNode{}, [3]string{"", "worker", ""}},
		{"empty record fields retain row", &AgentRecordSnapshot{}, HUDNode{Playbook: "row-playbook", Role: "row-role", Authority: "read-only"}, [3]string{"row-playbook", "worker", "read-only"}},
		{"row only", nil, HUDNode{Playbook: "row:implement:large", Role: "row-role", Authority: "full"}, [3]string{"row", "row-role", "full"}},
		{"unknown", nil, HUDNode{}, [3]string{}},
		{"native unknown", &AgentRecordSnapshot{Playbook: "wrong", Role: "wrong", Authority: "full"}, HUDNode{Native: true}, [3]string{}},
		{"native row", nil, HUDNode{Native: true, Playbook: "native", Role: "native-role", Authority: "read-only"}, [3]string{"native", "native-role", "read-only"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &hudIdentityHost{stubRecordOnlyAgentHost: &stubRecordOnlyAgentHost{records: map[string]AgentRecordSnapshot{}}}
			if tc.record != nil {
				host.records["child"] = *tc.record
			}
			tc.row.ReplyID = "child"
			// The child exercises recursion through a native parent without a record.
			nodes := []HUDNode{{Native: true, Children: []HUDNode{tc.row}}}
			before := wsstate.FileIOCounters()["file_io_total"]
			projectHUDIdentity(nodes, host)
			if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
				t.Fatalf("HUD identity performed %d file operations", delta)
			}
			got := nodes[0].Children[0]
			if chips := [3]string{got.Playbook, got.Role, got.Authority}; chips != tc.want {
				t.Fatalf("chips = %v, want %v", chips, tc.want)
			}
			if got.Native && len(host.calls) != 0 {
				t.Fatalf("native row queried record host: %v", host.calls)
			}
		})
	}
}

func TestHUDIdentityRowFallbackWithoutHost(t *testing.T) {
	a := wslive.Agent{ID: "pi:child", ReplyID: "child", Status: wslive.StatusRunning, Playbook: "explore", Role: "reviewer", Authority: "workdir-write"}
	raw := &hudRawNode{agent: a}
	before := wsstate.FileIOCounters()["file_io_total"]
	nodes := projectHUDNodes(nil, []*hudRawNode{raw}, 1, "claude", "", "", nil, map[*hudRawNode]bool{raw: true}, &hudFold{}, testNow)
	projectHUDIdentity(nodes, nil)
	if len(nodes) != 1 || nodes[0].Playbook != a.Playbook || nodes[0].Role != a.Role || nodes[0].Authority != a.Authority {
		t.Fatalf("row fallback = %+v", nodes)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("HUD row projection performed %d file operations", delta)
	}
}

func TestHUDIdentityPageReaderResidentOnly(t *testing.T) {
	dir := t.TempDir()
	pages := newPageFake()
	pages.setPage("owner", PageContent{})
	writeTestReg(t, dir, Registration{ReplyID: "owner", Project: dir, Harness: "claude", Hosted: true, Agent: true, RegisteredAt: stampFor(testNow)})
	idx := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: func() time.Time { return testNow }})
	t.Cleanup(idx.Close)
	idx.Refresh()
	idx.Settle()
	host := &hudIdentityHost{stubRecordOnlyAgentHost: &stubRecordOnlyAgentHost{records: map[string]AgentRecordSnapshot{
		"owner": {Lead: true}, "child": {Playbook: "explore", Role: "reviewer", Authority: "read-only"},
	}}}
	cache := &SnapshotCache{load: func(string) (parsedSnapshot, error) {
		t.Fatal("HUD read a session snapshot from disk")
		return parsedSnapshot{}, nil
	}}
	// A hosted writer has already folded model evidence into its RAM snapshot.
	cache.setLive(dir, "owner", *liveSnap(testNow, wslive.Lead{}, wslive.Agent{ID: "pi:child", ReplyID: "child", AgentKind: wslive.AgentKindPi, Status: wslive.StatusRunning}), true)
	r := pageReader{dir: dir, index: idx, agents: host, snapshots: cache, now: func() time.Time { return testNow }}
	// Reuse settled page/ring/inbox inputs: only resident projection remains.
	prev := &sessionReads{conversation: true}
	beforeCounts := wsstate.FileIOCounters()
	before := beforeCounts["file_io_total"]
	view, _, _, ok, err := r.readSessionWith("owner", prev, false, false)
	if !ok || err != nil || len(view.Tree.HUD.Roots) != 1 {
		t.Fatalf("view = %+v, ok=%v err=%v", view.Tree.HUD, ok, err)
	}
	n := view.Tree.HUD.Roots[0]
	if got := [3]string{n.Playbook, n.Role, n.Authority}; got != [3]string{"explore", "reviewer", "read-only"} {
		t.Fatalf("reader lost identity: %v", got)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		for site, count := range wsstate.FileIOCounters() {
			if count != beforeCounts[site] {
				t.Logf("%s: +%d", site, count-beforeCounts[site])
			}
		}
		t.Fatalf("resident HUD page performed %d file operations", delta)
	}
	// A new render sees changed RAM permission state without mutating cached rows.
	host.records["child"] = AgentRecordSnapshot{Authority: "workdir-write"}
	view, _, _, ok, err = r.readSessionWith("owner", prev, false, false)
	if !ok || err != nil || view.Tree.HUD.Roots[0].Authority != "workdir-write" || view.Tree.HUD.Roots[0].Role != "worker" {
		t.Fatalf("updated identity = %+v, ok=%v err=%v", view.Tree.HUD, ok, err)
	}
	if snap := cache.lastKnown(dir, "owner"); snap.Agents[0].Playbook != "" || snap.Agents[0].Authority != "" {
		t.Fatal("projection mutated the shared snapshot")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("updated resident HUD page performed %d file operations", delta)
	}
}
