package wsagent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestCollectionQuotaRetryKeepsMemberPending(t *testing.T) {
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
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 60)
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
	first := b.latest()
	first.events <- Event{TurnStart: true}
	first.events <- Event{Alert: &wslive.Notice{
		Kind: wslive.NoticeUsageLimit, Text: "quota", ResetsAt: time.Now().Add(time.Hour).UnixMilli(),
	}}
	first.events <- Event{TurnEnd: true, TurnError: "quota"}
	waitWSCompact(t, "collected worker continues on another account", func() bool {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 || starts[1].AccountSlotID != "alternate" {
			return false
		}
		sent, _ := b.latest().sent()
		return len(sent) == 1
	})
	if got := r.CollectionRestoreState(leadParent.ReplyID); !strings.Contains(got, st.ID+": pending") || len(reported.lead()) != 0 {
		t.Fatalf("quota failure settled the collected generation: %s, %v", got, reported.lead())
	}
	b.latest().events <- Event{TurnStart: true}
	b.latest().events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "retry completed", Final: true}}
	b.latest().events <- Event{TurnEnd: true}
	eventually(t, "retry's report released the group", func() bool {
		got := reported.lead()
		return len(got) == 1 && got[0].Result.Status == TurnDone && r.CollectionRestoreState(leadParent.ReplyID) == ""
	})
}
