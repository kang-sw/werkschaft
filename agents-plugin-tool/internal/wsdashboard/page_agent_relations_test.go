package wsdashboard

import (
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type relationPageFake struct {
	*pageFake
	badgeMu  sync.Mutex
	status   string
	snapshot func(string) *wslive.Snapshot
}

func (s *relationPageFake) SetBoardAgentSources(_ any, snapshot func(string) *wslive.Snapshot) {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	s.snapshot = snapshot
}
func (s *relationPageFake) BoardAgentStamp(string, []string) string {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	return s.status
}
func (s *relationPageFake) setStatus(status string) {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	s.status = status
}
func (s *relationPageFake) ReadPage(reg Registration) (PageContent, bool, error) {
	page, ok, err := s.pageFake.ReadPage(reg)
	if reg.ReplyID == "livesession" {
		page.BoardAgents = []string{"related", "unavailable"}
		page.BoardAgentStamp = s.BoardAgentStamp(reg.ReplyID, page.BoardAgents)
		badge := wswhiteboard.AgentBadge{ReplyID: "boardsession", Role: "review", Label: "Reviewer", Status: page.BoardAgentStamp, Model: "model-1", Tier: "large"}
		if badge.Status == "idle" {
			badge.Status, badge.Holding, badge.Alive = "done", true, true
		}
		page.Board, err = wswhiteboard.RenderRegions(wswhiteboard.View{Layout: wswhiteboard.LayoutFull, ReplyID: reg.ReplyID, Topics: []wswhiteboard.TopicView{{Name: "work", Label: "Work", Anchor: "topic-work", Agents: []wswhiteboard.AgentBadge{badge}}}})
	}
	return page, ok, err
}

func TestBoardAgentBindingUsesOnlyResidentSnapshots(t *testing.T) {
	source := &relationPageFake{pageFake: newPageFake()}
	cache := &SnapshotCache{load: func(string) (parsedSnapshot, error) {
		t.Fatal("badge lookup performed a filesystem read")
		return parsedSnapshot{}, nil
	}}
	r := pageReader{dir: t.TempDir(), snapshots: cache, source: agentSessions{inner: source}}
	r.bindBoardAgents()
	if source.snapshot == nil {
		t.Fatal("wrapper lost badge source binding")
	}
	if source.snapshot("missing") != nil {
		t.Fatal("fabricated missing snapshot")
	}
	cache.SetLive(r.dir, "owner", wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:related", Status: "running"}}})
	if snap := source.snapshot("owner"); snap == nil || len(snap.Agents) != 1 {
		t.Fatal("resident live evidence unavailable")
	}
}

func TestBoardAgentSourcesBoundBeforeFirstPage(t *testing.T) {
	var source *relationPageFake
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &relationPageFake{pageFake: o.Sessions.(*pageFake), status: "running"}
		o.Sessions = source
	})
	source.badgeMu.Lock()
	snapshot := source.snapshot
	source.badgeMu.Unlock()
	if snapshot == nil {
		t.Fatal("direct history requests have no badge sources before the first page")
	}
	f.d.snapshots.SetLive(f.d.dir, "owner", wslive.Snapshot{Agents: []wslive.Agent{{ReplyID: "related", Status: "running"}}})
	if snap := snapshot("owner"); snap == nil || len(snap.Agents) != 1 {
		t.Fatal("startup binding lost resident snapshot evidence")
	}
}

func TestBoardAgentLiveRenderInvalidation(t *testing.T) {
	var source *relationPageFake
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &relationPageFake{pageFake: o.Sessions.(*pageFake), status: "running"}
		o.Sessions = source
	})
	src := f.d.sessionPageSource("livesession", "en", "")
	page := f.d.cache.acquire(src.key)
	defer f.d.cache.release(src.key, page)
	first, _ := f.d.cache.get(page, src, false)
	for _, id := range []string{"related", "unavailable"} {
		if !slices.Contains(first.deps, liveDep(id)) || !slices.Contains(first.deps, id) {
			t.Fatalf("relation %s missing from %v", id, first.deps)
		}
	}
	readCount := source.readCount("livesession")
	// An unrelated agent does not wake this shared page at all.
	f.d.broker.wake(liveDep("unrelated"))
	unchanged, _ := f.d.cache.get(page, src, false)
	if source.readCount("livesession") != readCount || unchanged.reads != first.reads {
		t.Fatal("unrelated agent invalidated page")
	}
	// Related activity wakes the page, but unchanged badge fields reuse page.
	f.d.broker.wake(liveDep("related"))
	activity, _ := f.d.cache.get(page, src, false)
	if source.readCount("livesession") != readCount || activity.reads.(*sessionReads).page.BoardAgentStamp != "running" {
		t.Fatal("activity-only wake reread board")
	}
	for _, status := range []string{"idle", "failed", "closed"} {
		source.setStatus(status)
		f.d.broker.wake(liveDep("related"))
		changed, _ := f.d.cache.get(page, src, false)
		readCount++
		if source.readCount("livesession") != readCount || changed.reads.(*sessionReads).page.BoardAgentStamp != status {
			t.Fatalf("live-only %s reused stale prev.page", status)
		}
		if first.reads.(*sessionReads).page.BoardAgentStamp != "running" {
			t.Fatal("previous immutable read mutated")
		}
	}
	// A closure or a missing row becoming available also moves refresh stamps
	// when no stream wake was observed; no snapshot store read is necessary.
	reader := f.d.pagesIn("en")
	a, ok := reader.sessionStamp("livesession", first.inputs)
	if !ok {
		t.Fatal("stamp unavailable")
	}
	source.setStatus("available")
	b, ok := reader.sessionStamp("livesession", first.inputs)
	if !ok || a == b {
		t.Fatal("badge-only change missing from refresh stamp")
	}
	if (refreshInputs{boardAgents: []string{"related"}}).equal(refreshInputs{boardAgents: []string{"other"}}) {
		t.Fatal("dependency change kept refresh stamp valid")
	}
}
