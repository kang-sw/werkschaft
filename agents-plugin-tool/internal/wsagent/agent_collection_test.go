package wsagent

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func collectionItem(prompt string) AgentBatchItem {
	return AgentBatchItem{Spawn: &AgentSpawnRequest{Prompt: prompt, Tier: "small", Authority: "read-only"}}
}

func collectionKey(g *spawnCollection, key string) *collectionMember {
	m := &collectionMember{group: g}
	m.enroll(Record{ReplyID: wsmailbox.ReplyID(key), WSKey: key})
	return m
}

func TestCollectionSealsBeforeStartingItsTimeout(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := NewRunner(Options{Now: func() time.Time { return now }})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 1)
	var wakes atomic.Int64
	g.wakeMailbox = func() { wakes.Add(1) }
	m := collectionKey(g, "first-key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	now = now.Add(2 * time.Second)
	if wakes.Load() != 0 {
		t.Fatalf("unexpected mailbox wake before expiry: %d", wakes.Load())
	}
	if !hold.Held() || !g.deadline.IsZero() {
		t.Fatal("collection timed out or set a deadline during enrollment")
	}
	collectionKey(g, "second-key")
	sealed := now
	out := g.seal()
	if out == nil || len(out.Members) != 2 || out.TimeoutSec != 1 || !g.deadline.Equal(sealed.Add(time.Second)) {
		t.Fatalf("sealed result %+v, deadline %v", out, g.deadline)
	}
	g.timer.Stop()
	g.expire()
	if wakes.Load() != 1 {
		t.Fatalf("expiration sent %d wakes, want 1", wakes.Load())
	}
	if hold.Held() {
		t.Fatal("expiration failed to release mail")
	}
	if wakes.Load() != 1 {
		t.Fatalf("unexpected extra mailbox wake after expiry: %d", wakes.Load())
	}
	if got := r.CollectionRestoreState(leadParent.ReplyID); got != "" {
		t.Fatalf("expired collection stayed in workflow state: %s", got)
	}
}

func TestCollectionAnyMailAndExplicitPull(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionAnyMail, 0)
	var wakes atomic.Int64
	g.wakeMailbox = func() { wakes.Add(1) }
	a, b := collectionKey(g, "first"), collectionKey(g, "second")
	receipt := g.seal()
	for _, key := range []string{"unrelated", "a-render-minted-second-key"} {
		if got := r.CollectionMail(key, leadParent.ReplyID); got != nil {
			t.Fatal("a non-spawn key entered the collection")
		}
	}
	if got := r.CollectionMail(a.key, "unrelated-recipient"); got != nil {
		t.Fatal("mail to a non-parent entered the collection")
	}
	first := r.CollectionMail(a.key, leadParent.ReplyID)
	first.Enqueued()
	second := r.CollectionMail(a.key, leadParent.ReplyID)
	second.Enqueued()
	if wakes.Load() != 0 {
		t.Fatalf("unexpected mailbox wake: %d", wakes.Load())
	}
	first.Removed()
	second.Removed()
	state := r.CollectionRestoreState(leadParent.ReplyID)
	for _, want := range []string{receipt.ID, "any_mail", "0 held entries", a.id + ": satisfied", b.id + ": pending"} {
		if !strings.Contains(state, want) {
			t.Fatalf("state missing %q: %s", want, state)
		}
	}
	b.terminalTurn()
	b.noReport()
	if wakes.Load() != 0 {
		t.Fatalf("unexpected mailbox wake: %d", wakes.Load())
	}
	if first.Held() || second.Held() || r.CollectionMail(b.key, leadParent.ReplyID) != nil {
		t.Fatal("released member mail was still captured")
	}
}

func TestCollectionSameReleaseWinsOnce(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	var wakes atomic.Int64
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 60)
	g.wakeMailbox = func() { wakes.Add(1) }
	m := collectionKey(g, "key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	receipt := g.seal()
	foreign := AgentCaller{Parent: ParentRef{Kind: ParentLead, ReplyID: "foreign"}}
	unknown := r.AgentCollectionRelease(foreign, "unknown")
	if err := r.AgentCollectionRelease(foreign, receipt.ID); err == nil || err.Error() != unknown.Error() {
		t.Fatalf("foreign release=%v, unknown=%v", err, unknown)
	}
	m.terminalTurn()
	var wg sync.WaitGroup
	wg.Add(3)
	start := make(chan struct{})
	go func() { defer wg.Done(); <-start; m.noReport() }()
	go func() {
		defer wg.Done()
		<-start
		_ = r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, receipt.ID)
	}()
	go func() { defer wg.Done(); <-start; g.expire() }()
	close(start)
	wg.Wait()
	if got := wakes.Load(); got != 1 || hold.Held() {
		t.Fatalf("release sent %d wakes, held=%v", got, hold.Held())
	}
	if got := r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, receipt.ID); got == nil || got.Error() != unknown.Error() {
		t.Fatalf("already released=%v, unknown=%v", got, unknown)
	}
}

func TestCollectionConversationReportsDeliveredTogether(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "organize work", Tier: "medium", Authority: "workdir-write"})
	code, body := h.tokenCall(h.token(0), AgentSpawnBatchTool, AgentBatchRequest{
		Collect: true,
		Agents:  []AgentBatchItem{collectionItem("alpha"), {Spawn: &AgentSpawnRequest{Prompt: "bad", Tier: "small", Authority: "full"}}, collectionItem("beta")},
	})
	var out AgentBatchResult
	if err := json.Unmarshal([]byte(body), &out); err != nil || code != http.StatusCreated || len(out.Results) != 3 || out.Collection == nil {
		t.Fatalf("token batch = %d %s (%v)", code, body, err)
	}
	a, b := out.Results[0], out.Results[2]
	if !a.OK || out.Results[1].OK || !strings.Contains(out.Results[1].Error, "authority") || !b.OK ||
		!slices.Equal(out.Collection.Members, []string{a.ID, b.ID}) {
		t.Fatalf("ordered partial results = %+v", out)
	}
	var alpha, beta *fakeProc
	for i := 1; i <= 2; i++ {
		p := h.backend.waitProc(t, i)
		switch prompt := p.nextSent(t); {
		case strings.Contains(prompt, "alpha"):
			alpha = p
		case strings.Contains(prompt, "beta"):
			beta = p
		default:
			t.Fatalf("unexpected prompt %q", prompt)
		}
	}
	if alpha == nil || beta == nil {
		t.Fatal("the batch did not start both children")
	}
	alpha.reply("alpha output")
	eventually(t, "alpha queued", func() bool {
		return strings.Contains(h.runner.CollectionRestoreState(parent), "1 held entries")
	})
	h.runner.deliverPending()
	if got, _ := pp.steered(); len(got) != 0 {
		t.Fatalf("alpha reached the parent before beta: %v", got)
	}
	beta.reply("beta output")
	eventually(t, "one combined report", func() bool {
		steered, _ := pp.steered()
		return len(steered) == 1 && strings.Contains(steered[0], "alpha output") && strings.Contains(steered[0], "beta output")
	})
	if len(h.record(a.ID).PendingReports)+len(h.record(b.ID).PendingReports) != 0 || h.runner.CollectionRestoreState(parent) != "" {
		t.Fatal("released reports remained pending")
	}
}

func TestCollectionConversationExplicitWaitConsumesPendingReport(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	res, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
		Collect: true, Agents: []AgentBatchItem{collectionItem("pull me"), collectionItem("close me")},
	}, nil)
	if err != nil || res.Collection == nil {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	var pulled *fakeProc
	for i := 1; i <= 2; i++ {
		p := h.backend.waitProc(t, i)
		if strings.Contains(p.nextSent(t), "pull me") {
			pulled = p
		}
	}
	if pulled == nil {
		t.Fatal("missing child process")
	}
	pulled.reply("child report")
	eventually(t, "pending collected report", func() bool { return strings.Contains(h.runner.CollectionRestoreState(parent), "1 held entries") })
	code, body := h.parentWait(res.Results[0].ID, time.Second)
	if code != http.StatusOK || !strings.Contains(body, "child report") || len(h.record(res.Results[0].ID).PendingReports) != 0 {
		t.Fatalf("explicit wait = %d %s", code, body)
	}
	if _, err := h.runner.CloseConversation(res.Results[1].ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "empty collection removed", func() bool { return h.runner.CollectionRestoreState(parent) == "" })
	if got, _ := pp.steered(); len(got) != 0 {
		t.Fatalf("explicitly consumed report was redelivered: %v", got)
	}
}

type blockingCollectionKeys struct {
	KeyStore
	mints            atomic.Int64
	blocked, proceed chan struct{}
}

func (k *blockingCollectionKeys) Mint(root string) (string, error) {
	if k.mints.Add(1) == 3 {
		close(k.blocked)
		<-k.proceed
	}
	return k.KeyStore.Mint(root)
}

func TestCollectionEarlyReportSurvivesSlowEnrollmentAndClose(t *testing.T) {
	t.Parallel()
	keys := &blockingCollectionKeys{blocked: make(chan struct{}), proceed: make(chan struct{})}
	var closeOnce sync.Once
	proceed := func() { closeOnce.Do(func() { close(keys.proceed) }) }
	h, _ := agentHarness(t, func(opts *Options) {
		keys.KeyStore = opts.Keys
		opts.Keys = keys
	})
	t.Cleanup(proceed)
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	caller := h.holderOf(parent)
	type batch struct {
		out AgentBatchResult
		err error
	}
	returned := make(chan batch, 1)
	go func() {
		out, err := h.runner.AgentSpawnBatch(caller, AgentBatchRequest{
			// Real-clock expiry would release the held report before the close
			// assertion on a slow runner; only the closed members satisfy this group.
			Collect: true, TimeoutSec: 60,
			Agents: []AgentBatchItem{collectionItem("first"), collectionItem("last")},
		}, nil)
		returned <- batch{out, err}
	}()
	wstestutil.WaitSignal(t, "last admission blocked", keys.blocked)
	first := h.backend.waitProc(t, 1)
	first.nextSent(t)
	first.reply("published during enrollment")
	eventually(t, "early held report", func() bool {
		return strings.Contains(h.runner.CollectionRestoreState(parent), "1 held entries")
	})
	// The held report and blocked admission establish the unsealed state.
	if got, _ := pp.steered(); len(got) != 0 {
		t.Fatalf("early report escaped the unsealed group: %v", got)
	}
	proceed()
	got := <-returned
	if got.err != nil || got.out.Collection == nil || len(got.out.Collection.Members) != 2 {
		t.Fatalf("sealing real children: %+v", got)
	}
	a, b := got.out.Collection.Members[0], got.out.Collection.Members[1]
	if _, err := h.runner.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if still := h.runner.CollectionRestoreState(parent); !strings.Contains(still, "1 held entries") {
		t.Fatalf("closing removed the published report: %s", still)
	}
	if _, err := h.runner.CloseConversation(b); err != nil {
		t.Fatal(err)
	}
	eventually(t, "closed child's report reached parent", func() bool {
		steered, _ := pp.steered()
		return len(steered) == 1 && strings.Contains(steered[0], "published during enrollment")
	})
	if rec, ok := h.runner.recordOf(a); !ok || len(rec.PendingReports) != 0 {
		t.Fatalf("closed child retained the consumed report: %+v", rec.PendingReports)
	}
}

func TestCollectionRestoreAndDeferredCompletion(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, func(opts *Options) {
		opts.RestoreBundle = func(string, string, string, RestoreCause, []AgentChild) (string, error) {
			return "<ws-restore>\nrestored state\n</ws-restore>", nil
		}
	})
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
		Collect: true, TimeoutSec: 60, Agents: []AgentBatchItem{collectionItem("member")},
	}, nil)
	if err != nil || out.Collection == nil {
		t.Fatalf("collection = %+v, %v", out, err)
	}
	member := out.Collection.Members[0]
	mp := h.backend.waitProc(t, 1)
	mp.nextSent(t)
	h.agentRunning(h.holderOf(member), AgentSpawnRequest{Prompt: "nested", Tier: "small", Authority: "read-only"})
	mp.reply("deferred result")
	eventually(t, "terminal member waiting on its report", func() bool {
		return strings.Contains(h.runner.CollectionRestoreState(parent), member+": terminal")
	})
	var note string
	c := h.runner.conv(parent)
	c.do(func() { note = c.renderPendingNote(compactionRestoreMarker) })
	for _, want := range []string{out.Collection.ID, "turn_done", "deadline", member + ": terminal", "0 held entries", "</ws-restore>"} {
		if !strings.Contains(note, want) {
			t.Fatalf("restored collection missing %q: %s", want, note)
		}
	}
	if got, _ := pp.steered(); len(got) != 0 {
		t.Fatalf("terminal member woke parent before its own child finished: %v", got)
	}
	h.backend.proc(2).reply("inner report")
	// Admitting a child's report continues the collected orchestrator. Its
	// held interim note must not satisfy the barrier before this final turn.
	mp.nextSent(t)
	c = h.runner.conv(member)
	c.do(func() {})
	if got := h.runner.CollectionRestoreState(parent); !strings.Contains(got, member+": terminal") {
		t.Fatalf("report admission prematurely released the member: %s", got)
	}
	mp.reply("final orchestrator report")
	eventually(t, "deferred report delivered", func() bool {
		steered, _ := pp.steered()
		return len(steered) == 1 && strings.Contains(steered[0], "final orchestrator report") && !strings.Contains(steered[0], "deferred result")
	})
}

func TestCollectionPostTerminalMailAndReleaseRace(t *testing.T) {
	t.Parallel()
	for _, releaseFirst := range []bool{false, true} {
		r := NewRunner(Options{})
		g := r.newSpawnCollection(leadParent, CollectionTurnDone, 0)
		var wakes atomic.Int64
		g.wakeMailbox = func() { wakes.Add(1) }
		a, b := collectionKey(g, "a"), collectionKey(g, "b")
		g.seal()
		a.terminalTurn()
		a.noReport()
		h := r.CollectionMail(a.key, leadParent.ReplyID)
		if h == nil {
			t.Fatal("settled member bypassed hold")
		}
		if releaseFirst {
			b.terminalTurn()
			b.noReport()
		}
		h.Enqueued()
		if !releaseFirst {
			if !h.Held() || !h.Captured() || wakes.Load() != 0 {
				t.Fatal("follow-up leaked")
			}
			b.terminalTurn()
			b.noReport()
		}
		if h.Held() {
			t.Fatal("release stranded follow-up")
		}
		if releaseFirst && h.Captured() {
			t.Fatal("late enqueue must fail open")
		}
		r.Close()
	}
}

func TestCollectionReleaseClockAndSweep(t *testing.T) {
	t.Parallel()
	sent := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := sent
	r := NewRunner(Options{Now: func() time.Time { return now }})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 0)
	m := collectionKey(g, "sender")
	g.seal()
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	if hold == nil || !hold.ReleasedAt().IsZero() {
		t.Fatal("unreleased hold has a release clock")
	}
	p := wsmailbox.Paths{
		Config: wsconfig.Options{ConfigHome: filepath.Join(t.TempDir(), "config")},
		State:  wsstate.Options{CacheHome: filepath.Join(t.TempDir(), "cache")},
	}
	if _, err := wsmailbox.OpenPersistent(p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	if err := p.Store().Update("test", func(tx *wsmailbox.Tx) error {
		return tx.Enqueue("", leadParent.ReplyID, wsmailbox.Envelope{
			From: "id:sender", Content: "held", SentAt: sent.Format(time.RFC3339),
		}, hold)
	}); err != nil {
		t.Fatal(err)
	}
	now = sent.Add(time.Hour)
	if n, err := p.SweepUndelivered(now, 3*time.Minute); err != nil || n != 0 {
		t.Fatalf("held sweep = %d, %v", n, err)
	}
	if err := r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, g.id); err != nil {
		t.Fatal(err)
	}
	released := now
	if hold.Held() || !hold.ReleasedAt().Equal(released) {
		t.Fatalf("release clock = %v, held = %v", hold.ReleasedAt(), hold.Held())
	}
	now = now.Add(time.Minute)
	if !g.markReady() || !hold.ReleasedAt().Equal(released) {
		t.Fatalf("repeated readiness changed release clock: %v", hold.ReleasedAt())
	}
	for _, age := range []time.Duration{0, 2 * time.Minute, 3 * time.Minute} {
		want := 0
		if age == 3*time.Minute {
			want = 1
		}
		if n, err := p.SweepUndelivered(released.Add(age), 3*time.Minute); err != nil || n != want {
			t.Fatalf("released age %v: sweep = %d, %v; want %d", age, n, err, want)
		}
	}
}
