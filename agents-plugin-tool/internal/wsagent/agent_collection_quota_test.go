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
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	wstestutil.Wait(t, "parent quota exhausted", func() (bool, string) {
		return len(env.mailsForChild(leadParent.ReplyID, parent.ID)) == 1, "waiting for parent exhaustion mail"
	})
	env.failWithUsageLimit(leaf, "member quota", resetsAt)
	wstestutil.Wait(t, "handoff past parent and collection release", func() (bool, string) {
		return len(env.mailsForChild(leadParent.ReplyID, member)) == 1 &&
			env.h.runner.CollectionRestoreState(parent.ID) == "", "waiting for hopped child mail and collection release"
	})
	leadMails := env.mailsForChild(leadParent.ReplyID, member)
	if len(leadMails) != 1 || leadMails[0].recipient != leadParent.ReplyID ||
		leadMails[0].env.From != "" || leadMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+member ||
		!strings.Contains(leadMails[0].env.Content, "ALL ANCESTORS QUOTA-EXHAUSTED: leaf ("+AgentAddress(member)+")") ||
		!strings.Contains(leadMails[0].env.Content, "skipped_ancestors: "+AgentAddress(parent.ID)) ||
		leadMails[0].hold != nil {
		t.Fatalf("unexpected hopped child mail: %+v", leadMails)
	}
	env.h.runner.conv(parent.ID).do(func() {})
	if mails := env.mailsFor(parent.ID); len(mails) != 0 {
		t.Fatalf("the exhausted collecting parent received child mail: %+v", mails)
	}
	if reports := env.record(t, parent.ID).Reports; len(reports) != 0 {
		t.Fatalf("the exhausted collecting parent received a report: %v", reports)
	}
	if rec := env.record(t, member); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("the routed member did not settle cleanly: %+v", rec)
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
	defer unblock()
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
	wstestutil.Wait(t, "lead scheduled quota continuation", func() (bool, string) {
		qc := env.h.state(lead.ID).QuotaContinuation
		return qc != nil && qc.Status == QuotaContinuationScheduled, "waiting for scheduled continuation"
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
	wstestutil.WaitSignal(t, "exhaustion report did not reach its routing step", routing)
	if rec, ok := r.recordOf(member); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("expected settled failed member before release: %+v (ok=%v)", rec, ok)
	}
	if state := r.CollectionRestoreState(lead.ID); !strings.Contains(state, member+": terminal, pending report") {
		t.Fatalf("expected terminal collected member before release: %s", state)
	}
	if err := r.AgentCollectionRelease(caller, out.Collection.ID); err != nil {
		t.Fatal(err)
	}
	unblock()
	parent := r.conv(lead.ID)
	wstestutil.Wait(t, "legacy quota handoff parks the report", func() (bool, string) {
		var parked bool
		parent.do(func() {
			parked = parent.reportsParked() && len(parent.rec.Reports) == 1 &&
				strings.Contains(parent.rec.Reports[0], "ALL ANCESTORS QUOTA-EXHAUSTED") &&
				strings.Contains(parent.rec.Reports[0], AgentAddress(member))
		})
		return parked, "waiting for parked exhaustion report"
	})
	if r.CollectionRestoreState(lead.ID) != "" {
		t.Fatal("the released collection remained queued")
	}
	if mails := env.mailsFor(lead.ID); len(mails) != 0 {
		t.Fatalf("the parked report produced immediate child mail: %+v", mails)
	}
	requireNoProcSend(t, env.h, lead.ID, leadProc, "parked report must wait for the scheduled continuation")
}

func TestCollectionQuotaDelayedParkAcrossNextTurn(t *testing.T) {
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
	defer unblock()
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
	wstestutil.Wait(t, "lead scheduled quota continuation", func() (bool, string) {
		qc := env.h.state(lead.ID).QuotaContinuation
		return qc != nil && qc.Status == QuotaContinuationScheduled, "waiting for scheduled continuation"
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
	wstestutil.WaitSignal(t, "exhaustion report did not reach its routing step", routing)
	if rec, ok := r.recordOf(member); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("expected settled failed member before release: %+v (ok=%v)", rec, ok)
	}
	if state := r.CollectionRestoreState(lead.ID); !strings.Contains(state, member+": terminal, pending report") {
		t.Fatalf("expected terminal collected member before release: %s", state)
	}
	parent := r.conv(lead.ID)
	parkEntered, parkProceed, parkDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var parkOnce sync.Once
	releasePark := func() { parkOnce.Do(func() { close(parkProceed) }) }
	defer releasePark()
	go func() {
		defer close(parkDone)
		parent.do(func() { close(parkEntered); <-parkProceed })
	}()
	wstestutil.WaitSignal(t, "parent loop holds delayed park", parkEntered)
	unblock()
	child := r.conv(member)
	child.do(func() {}) // Quota routing has scheduled the off-loop handoff.
	if _, err := r.Send(member, "next turn while quota report is delayed"); err != nil {
		t.Fatal(err)
	}
	childProc.nextSent(t)
	childProc.events <- Event{TurnStart: true}
	child.do(func() {})
	releasePark()
	wstestutil.WaitSignal(t, "parent loop released", parkDone)
	wstestutil.Wait(t, "legacy quota handoff parks the report", func() (bool, string) {
		var parked bool
		parent.do(func() {
			parked = parent.reportsParked() && len(parent.rec.Reports) == 1 &&
				strings.Contains(parent.rec.Reports[0], "ALL ANCESTORS QUOTA-EXHAUSTED") &&
				strings.Contains(parent.rec.Reports[0], AgentAddress(member))
		})
		return parked && r.CollectionRestoreState(lead.ID) == "", "waiting for parked exhaustion report and collection release"
	})
	if r.CollectionRestoreState(lead.ID) != "" {
		t.Fatal("the parked collection remained queued")
	}
	if mails := env.mailsFor(lead.ID); len(mails) != 0 {
		t.Fatalf("the parked report produced immediate child mail: %+v", mails)
	}
	requireNoProcSend(t, env.h, lead.ID, leadProc, "parked report must wait for the scheduled continuation")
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
		opts.ChildMail = reported.add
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
	wstestutil.Wait(t, "collected worker starts", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "waiting for process"
		}
		sent, _ := p.sent()
		return len(sent) == 1, "waiting for first prompt"
	})
	if state := r.CollectionRestoreState(leadParent.ReplyID); !strings.Contains(state, st.ID+": pending") {
		t.Fatalf("worker missing from collection before quota failure: %s", state)
	}
	first := b.latest()
	first.events <- Event{TurnStart: true}
	first.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota"}}
	first.events <- Event{TurnEnd: true, TurnError: "quota"}
	child := r.conv(st.ID)
	wstestutil.Wait(t, "worker exhaustion mail", func() (bool, string) {
		return len(reported.list()) != 0, "waiting for exhaustion mail"
	})
	child.do(func() {})
	if rec := child.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("unexpected worker settlement: %+v", rec)
	}
	got := reported.list()
	if len(got) != 1 || got[0].recipient != leadParent.ReplyID || got[0].env.From != "" ||
		got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+st.ID || !strings.HasPrefix(got[0].env.Content, "QUOTA EXHAUSTED:") ||
		got[0].hold == nil || got[0].hold.Held() {
		t.Fatalf("expected one released exhaustion mail, got %+v", got)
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
