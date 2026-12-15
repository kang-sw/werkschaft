package wsagent

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCollectionQuotaReportRoutesPastExhaustedParent(t *testing.T) {
	env := newHopTestEnv(t, false, nil)
	parent, pp, _ := env.spawnDirectWorker(t, leadParent, BackendClaude, "parent", "medium")
	before := env.h.backend.startCount()
	out, err := env.h.runner.AgentSpawnBatch(env.h.holderOf(parent.ID), AgentBatchRequest{
		Collect: true, Agents: []AgentBatchItem{collectionItem("leaf")},
	}, nil)
	if err != nil || out.Collection == nil {
		t.Fatalf("batch = %+v, %v", out, err)
	}
	member := out.Collection.Members[0]
	leaf := env.h.backend.waitProc(t, before)
	leaf.nextSent(t)
	resetsAt := env.currentNow().Add(10 * time.Minute).UnixMilli()
	env.failWithUsageLimit(pp, "parent quota", resetsAt)
	eventually(t, "parent quota exhausted", func() bool {
		return len(env.reportsForChild(leadParent.ReplyID, parent.ID)) == 1
	})
	env.failWithUsageLimit(leaf, "member quota", resetsAt)
	eventually(t, "handoff past parent and collection release", func() bool {
		return len(env.reportsForChild(leadParent.ReplyID, member)) == 1 &&
			env.h.runner.CollectionRestoreState(parent.ID) == ""
	})
	if reports := env.record(t, parent.ID).Reports; len(reports) != 0 {
		t.Fatalf("the exhausted collecting parent received a report: %v", reports)
	}
	if pending := env.record(t, member).PendingReports; len(pending) != 0 {
		t.Fatalf("the routed report stayed pending: %v", pending)
	}
}

func TestCollectionQuotaAfterManualReleaseKeepsLegacyPark(t *testing.T) {
	env := newHopTestEnv(t, false, map[string]string{
		wsconfig.ItemAgentQuotaContinuation + "." + BackendClaude: "auto",
	})
	env.h.runner.Close()
	reg := env.h.config.Backends[BackendClaude]
	reg.PermissionLevels = BuiltinBackendRegistrations()[BackendClaude].PermissionLevels
	env.h.config.Backends[BackendClaude] = reg
	routing, proceed := make(chan struct{}), make(chan struct{})
	var startOnce, proceedOnce sync.Once
	unblock := func() { proceedOnce.Do(func() { close(proceed) }) }
	t.Cleanup(unblock)
	env.h.config.WorktreeNudge = func(_, _ string) string {
		startOnce.Do(func() { close(routing) })
		<-proceed
		return ""
	}

	env.h.start()
	r := env.h.runner

	// The conversation-parent path uses the recorded permission selection.
	lead, err := r.CreateLead(BackendClaude, env.h.root, LeadOptions{
		Model: "claude-large", PermissionLevel: PermissionReadOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(lead.ID, "work"); err != nil {
		t.Fatal(err)
	}
	leadProc := env.h.backend.waitProc(t, 0)
	leadProc.nextSent(t)
	resetsAt := env.currentNow().Add(10 * time.Minute).UnixMilli()
	env.failWithUsageLimit(leadProc, "lead quota", resetsAt)
	eventually(t, "lead scheduled quota continuation", func() bool {
		qc := env.h.state(lead.ID).QuotaContinuation
		return qc != nil && qc.Status == QuotaContinuationScheduled
	})

	caller := LeadCaller(lead.ID, env.h.root, BackendClaude, env.h.config.Config)
	caller.Parent.Kind = ParentConversation
	out, err := r.AgentSpawnBatch(caller, AgentBatchRequest{
		Collect: true, Agents: []AgentBatchItem{collectionItem("leaf")},
	}, nil)
	if err != nil || out.Collection == nil {
		t.Fatalf("batch = %+v, %v", out, err)
	}
	member := out.Collection.Members[0]
	childProc := env.h.backend.waitProc(t, 1)
	childProc.nextSent(t)
	env.failWithUsageLimit(childProc, "member quota", resetsAt)
	select {
	case <-routing:
	case <-time.After(5 * time.Second):
		t.Fatal("exhaustion report did not reach its routing step")
	}
	pending := env.record(t, member).PendingReports
	if len(pending) != 1 || pending[0].Result.collectionMember == nil {
		t.Fatalf("expected a live collected exhaustion report before release: %+v", pending)
	}
	if err := r.AgentCollectionRelease(caller, out.Collection.ID); err != nil {
		t.Fatal(err)
	}
	unblock()
	parent := r.conv(lead.ID)
	eventually(t, "legacy quota handoff parks the report", func() bool {
		var parked bool
		parent.do(func() {
			parked = parent.reportsParked() && len(parent.rec.Reports) == 1 &&
				strings.Contains(parent.rec.Reports[0], "ALL ANCESTORS QUOTA-EXHAUSTED") &&
				strings.Contains(parent.rec.Reports[0], AgentAddress(member))
		})
		return parked
	})
	if len(env.record(t, member).PendingReports) != 0 || r.CollectionRestoreState(lead.ID) != "" {
		t.Fatal("the released report remained queued on the child or in the collection")
	}
	for _, report := range env.reportsFor(lead.ID) {
		if report.Parent.Kind == ParentLead {
			t.Fatal("the parked report produced an immediate lead notification")
		}
	}
	noSend(t, leadProc, "parked report must wait for the scheduled continuation")
}

func TestCollectionQuotaFailureReleasesMemberWithoutRetry(t *testing.T) {
	root, home, alternate := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestAgyAuth(t, alternate, "ya29.alternate")
	slots := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(slots.Close)
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "alternate", Harness: BackendAgy, ConfigDir: alternate}); err != nil {
		t.Fatal(err)
	}
	b := &wsCompactBackend{}
	reported := &reports{}
	r, _ := newMultiHarnessSlotRunner(t, root, slots, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
		opts.Report = func(rep TurnReport) {
			if hold := rep.CollectionHold(); hold != nil {
				hold.Enqueued()
			}
			reported.add(rep)
		}
	})
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 0)
	st, err := r.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendAgy), Root: root, Prompt: "work", Parent: &leadParent,
		Tier: "small", PermissionLevel: PermissionReadOnly, delegatedAuthority: true, spawnerBackend: BackendAgy,
		collectionMember: &collectionMember{group: g},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.seal()
	waitWSCompact(t, "collected worker starts", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sent, _ := p.sent()
		return len(sent) == 1
	})
	if state := r.CollectionRestoreState(leadParent.ReplyID); !strings.Contains(state, st.ID+": pending") {
		t.Fatalf("worker missing from collection before quota failure: %s", state)
	}
	first := b.latest()
	first.events <- Event{TurnStart: true}
	first.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota"}}
	first.events <- Event{TurnEnd: true, TurnError: "quota"}
	child := r.conv(st.ID)
	eventually(t, "collected worker acknowledged its report", func() bool {
		rec := child.record()
		return rec.ReportID != "" && rec.LastReportedTurn == rec.ReportID
	})
	child.do(child.reportLast)
	got := reported.list()
	if len(got) != 1 || got[0].Parent != leadParent || got[0].Child.ID != st.ID || got[0].Result.Status != TurnFailed ||
		!strings.HasPrefix(got[0].Text, "QUOTA EXHAUSTED:") || got[0].CollectionHold() == nil {
		t.Fatalf("expected one collected exhaustion report, got %+v", got)
	}
	if state := r.CollectionRestoreState(leadParent.ReplyID); state != "" {
		t.Fatalf("collection still active after exhaustion report: %s", state)
	}
	starts, _, _ := b.snapshot()
	sent, _ := first.sent()
	if len(starts) != 1 || starts[0].AccountSlotID != wscred.DefaultAccountSlotID || len(sent) != 1 {
		t.Fatalf("expected one launch and one prompt on default, got %d starts and %d prompts", len(starts), len(sent))
	}
}
