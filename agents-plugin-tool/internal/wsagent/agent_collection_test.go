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
	"github.com/kang-sw/devenv/internal/wswake"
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
	// Not parallel: subscribes to the process-wide wswake.Mailbox hub for negative wake assertions.
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := NewRunner(Options{Now: func() time.Time { return now }})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 1)
	var wakes atomic.Int64
	g.wakeMailbox = func() { wakes.Add(1) }
	m := collectionKey(g, "first-key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	hold.FinishPost()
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
	// Not parallel: subscribes to the process-wide wswake.Mailbox hub for negative wake assertions.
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
	first.FinishPost()
	second := r.CollectionMail(a.key, leadParent.ReplyID)
	second.Enqueued()
	second.FinishPost()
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
	hold.FinishPost()
	second := collectionKey(g, "pending")
	receipt := g.seal()
	if !hold.Held() || wakes.Load() != 0 {
		t.Fatal("collection released before race")
	}
	foreign := AgentCaller{Parent: ParentRef{Kind: ParentLead, ReplyID: "foreign"}}
	unknown := r.AgentCollectionRelease(foreign, "unknown")
	if err := r.AgentCollectionRelease(foreign, receipt.ID); err == nil || err.Error() != unknown.Error() {
		t.Fatalf("foreign release=%v, unknown=%v", err, unknown)
	}
	second.terminalTurn()
	var wg sync.WaitGroup
	wg.Add(3)
	start := make(chan struct{})
	go func() { defer wg.Done(); <-start; second.noReport() }()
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
	h, got := agentHarness(t, nil)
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
	wstestutil.Wait(t, "alpha held in collection", func() (bool, string) {
		state := h.runner.CollectionRestoreState(parent)
		return strings.Contains(state, "1 held entries") && len(got.forRecipient(parent)) == 1, state
	})
	if rep := got.forRecipient(parent)[0]; rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a.ID || rep.env.Content != "alpha output" || rep.hold == nil || !rep.hold.Held() {
		t.Fatalf("held alpha mail = %+v", rep)
	}
	h.runner.conv(parent).do(func() {})
	if steered, _ := pp.steered(); len(steered) != 0 {
		t.Fatalf("alpha reached the parent before beta: %v", steered)
	}
	beta.reply("beta output")
	wstestutil.Wait(t, "both child mails delivered together", func() (bool, string) {
		steered, _ := pp.steered()
		if len(steered) != 2 {
			return false, "waiting for two steered child mails"
		}
		return strings.Contains(steered[0], "alpha output") && strings.Contains(steered[1], "beta output"), "unexpected steered mail"
	})
	for _, rep := range got.forRecipient(parent) {
		if rep.hold == nil || rep.hold.Held() {
			t.Fatalf("released child mail remained held: %+v", rep)
		}
	}
	for _, id := range []string{a.ID, b.ID} {
		if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("settled record %s = %+v", id, rec)
		}
	}
	if h.runner.CollectionRestoreState(parent) != "" || len(h.config.Mail.(*heldFakeMail).waiting(h.record(parent).WSKey)) != 0 {
		t.Fatal("released collection or mail remained pending")
	}
}

func TestCollectionConversationExplicitWaitLeavesMailHeldUntilRelease(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, nil)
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
	wstestutil.Wait(t, "pending collected child mail", func() (bool, string) {
		state := h.runner.CollectionRestoreState(parent)
		return strings.Contains(state, "1 held entries") && len(got.forRecipient(parent)) == 1, state
	})
	code, body := h.parentWait(res.Results[0].ID, time.Until(wstestutil.WaitDeadline(t)))
	var waitRes TurnResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &waitRes) != nil || waitRes.Status != TurnDone || waitRes.Message != "child report" {
		t.Fatalf("explicit wait = %d %s", code, body)
	}
	// Explicit Wait observes the settled turn without releasing or consuming the held mail.
	h.runner.conv(parent).do(func() {})
	if steered, _ := pp.steered(); len(steered) != 0 {
		t.Fatalf("explicit wait released held collection mail: %v", steered)
	}
	if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].hold == nil || !mails[0].hold.Held() {
		t.Fatalf("held mail after explicit wait = %+v", mails)
	}
	if _, err := h.runner.CloseConversation(res.Results[1].ID); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "empty collection removed and held mail delivered", func() (bool, string) {
		steered, _ := pp.steered()
		return h.runner.CollectionRestoreState(parent) == "" && len(steered) == 2, "waiting for collection release delivery"
	})
	steered, _ := pp.steered()
	if !slices.ContainsFunc(steered, func(s string) bool { return strings.Contains(s, "child report") }) ||
		!slices.ContainsFunc(steered, func(s string) bool { return strings.Contains(s, res.Results[1].ID) }) {
		t.Fatalf("delivered steers after sibling close = %v", steered)
	}
	if mails := got.forRecipient(parent); len(mails) != 2 || mails[0].hold.Held() || mails[1].env.Label != wsmailbox.SystemLabel {
		t.Fatalf("parent mail after sibling close = %+v", mails)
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
	h, gotMail := agentHarness(t, func(opts *Options) {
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
	wstestutil.Wait(t, "early held mail", func() (bool, string) {
		state := h.runner.CollectionRestoreState(parent)
		return strings.Contains(state, "1 held entries") && len(gotMail.forRecipient(parent)) == 1, state
	})
	// The held mail and blocked admission establish the unsealed state.
	h.runner.conv(parent).do(func() {})
	if steered, _ := pp.steered(); len(steered) != 0 {
		t.Fatalf("early mail escaped the unsealed group: %v", steered)
	}
	proceed()
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	var got batch
	select {
	case got = <-returned:
	case <-waitCtx.Done():
		t.Fatal("timed out waiting for batch return")
	}
	if got.err != nil || got.out.Collection == nil || len(got.out.Collection.Members) != 2 {
		t.Fatalf("sealing real children: %+v", got)
	}
	a, b := got.out.Collection.Members[0], got.out.Collection.Members[1]
	if _, err := h.runner.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if still := h.runner.CollectionRestoreState(parent); !strings.Contains(still, "1 held entries") {
		t.Fatalf("closing removed the held mail: %s", still)
	}
	if _, err := h.runner.CloseConversation(b); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "closed child's held mail reached parent", func() (bool, string) {
		steered, _ := pp.steered()
		return len(steered) == 2 && slices.ContainsFunc(steered, func(s string) bool {
			return strings.Contains(s, "published during enrollment")
		}), "waiting for parent delivery after member close"
	})
	if mails := gotMail.forRecipient(parent); len(mails) != 2 || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+a || mails[0].hold == nil || mails[0].hold.Held() || mails[1].env.Label != wsmailbox.SystemLabel {
		t.Fatalf("parent mail = %+v", mails)
	}
	if rec, ok := h.runner.recordOf(a); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("closed child record = %+v (ok=%v)", rec, ok)
	}
}

func TestCollectionRestoreAndDeferredCompletion(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, func(opts *Options) {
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
	wstestutil.Wait(t, "terminal member holding on open child", func() (bool, string) {
		state := h.runner.CollectionRestoreState(parent)
		return strings.Contains(state, member+": terminal") && h.state(member).Holding, state
	})
	var note string
	c := h.runner.conv(parent)
	c.do(func() { note = c.renderPendingNote(compactionRestoreMarker) })
	for _, want := range []string{out.Collection.ID, "turn_done", "deadline", member + ": terminal", "0 held entries", "</ws-restore>"} {
		if !strings.Contains(note, want) {
			t.Fatalf("restored collection missing %q: %s", want, note)
		}
	}
	c.do(func() {})
	if steered, _ := pp.steered(); len(steered) != 0 || len(got.forRecipient(parent)) != 0 {
		t.Fatalf("terminal member woke parent before its own child finished: steered=%v mail=%+v", steered, got.forRecipient(parent))
	}
	h.backend.proc(2).reply("inner report")
	// Admitting a child's mail continues the collected orchestrator. Its
	// suppressed interim reply must not satisfy the barrier before this final turn.
	mp.nextSent(t)
	c = h.runner.conv(member)
	c.do(func() {})
	if state := h.runner.CollectionRestoreState(parent); !strings.Contains(state, member+": terminal") {
		t.Fatalf("child mail admission prematurely released the member: %s", state)
	}
	if inner := got.forRecipient(member); len(inner) != 1 || inner[0].env.Content != "inner report" {
		t.Fatalf("nested child mail = %+v", inner)
	}
	mp.reply("final orchestrator report")
	wstestutil.Wait(t, "deferred child mail delivered", func() (bool, string) {
		steered, _ := pp.steered()
		return len(steered) == 1 && strings.Contains(steered[0], "final orchestrator report") && !strings.Contains(steered[0], "deferred result"), "waiting for final orchestrator mail"
	})
	if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+member || mails[0].env.Content != "final orchestrator report" || mails[0].hold == nil || mails[0].hold.Held() {
		t.Fatalf("parent child mail = %+v", mails)
	}
	if h.runner.CollectionRestoreState(parent) != "" {
		t.Fatal("released collection remained active")
	}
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
		h.FinishPost()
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
	// Not parallel: OpenPersistent registers into the process-wide wsmailbox store registry.
	sent := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := sent
	r := NewRunner(Options{Now: func() time.Time { return now }})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 0)
	m := collectionKey(g, "sender")
	// A single-member collection auto-releases on the first Enqueued mail;
	// keep a second pending member so sender's mail stays held until release.
	collectionKey(g, "pending")
	g.seal()
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	if hold == nil || !hold.ReleasedAt().IsZero() {
		t.Fatal("unreleased hold has a release clock")
	}
	p := wsmailbox.Paths{
		Config: wsconfig.Options{ConfigHome: filepath.Join(t.TempDir(), "config")},
		State:  wsstate.Options{CacheHome: filepath.Join(t.TempDir(), "cache")},
	}
	persistent, err := wsmailbox.OpenPersistent(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistent.Close() })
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

func TestCollectionModesTurnDoneAndAnyMail(t *testing.T) {
	t.Parallel()
	for _, mode := range []CollectionMode{CollectionTurnDone, CollectionAnyMail} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			h, got := agentHarness(t, nil)
			parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
				Collect: true,
				Mode:    mode,
				Agents:  []AgentBatchItem{collectionItem("alpha"), collectionItem("beta")},
			}, nil)
			if err != nil || out.Collection == nil || out.Collection.Mode != mode || len(out.Collection.Members) != 2 {
				t.Fatalf("batch = %+v, %v", out, err)
			}
			a, b := out.Collection.Members[0], out.Collection.Members[1]
			var alpha, beta *fakeProc
			for i := 1; i <= 2; i++ {
				p := h.backend.waitProc(t, i)
				if strings.Contains(p.nextSent(t), "alpha") {
					alpha = p
				} else {
					beta = p
				}
			}
			if alpha == nil || beta == nil {
				t.Fatal("missing batch child process")
			}

			// Child a sends explicit mid-turn mail before finishing.
			holdA := h.runner.CollectionMail(h.record(a).WSKey, parent)
			if holdA == nil {
				t.Fatal("missing CollectionMailHold for active member")
			}
			h.config.Mail.(*heldFakeMail).deliverEnvelope(h.record(parent).WSKey, a, "a mid-turn mail", holdA)
			wstestutil.Wait(t, "mid-turn mail held in collection", func() (bool, string) {
				state := h.runner.CollectionRestoreState(parent)
				return strings.Contains(state, string(mode)) &&
					strings.Contains(state, "1 held entries") &&
					strings.Contains(state, a+": satisfied") &&
					strings.Contains(state, b+": pending"), state
			})
			h.runner.conv(parent).do(func() {})
			if steered, _ := pp.steered(); len(steered) != 0 || !holdA.Held() {
				t.Fatalf("mid-turn mail escaped before beta: steered=%v held=%v", steered, holdA.Held())
			}

			if mode == CollectionTurnDone {
				alpha.reply("a final")
				wstestutil.Wait(t, "a turn-end mail held beside mid-turn mail", func() (bool, string) {
					state := h.runner.CollectionRestoreState(parent)
					return strings.Contains(state, "2 held entries") && len(got.forRecipient(parent)) == 1, state
				})
				h.runner.conv(parent).do(func() {})
				if steered, _ := pp.steered(); len(steered) != 0 {
					t.Fatalf("alpha final mail escaped before beta failed: %v", steered)
				}
				beta.events <- Event{TurnEnd: true, TurnError: "boom"}
				wstestutil.Wait(t, "collection released on beta failure", func() (bool, string) {
					steered, _ := pp.steered()
					return h.runner.CollectionRestoreState(parent) == "" && len(steered) == 3, "waiting for 3 steered mails"
				})
				steered, _ := pp.steered()
				if !strings.Contains(steered[0], "a mid-turn mail") ||
					!strings.Contains(steered[1], "a final") ||
					!strings.Contains(steered[2], "turn failed: boom") {
					t.Fatalf("delivered mails = %v", steered)
				}
				if recB := h.record(b); recB.TurnOpen || recB.LastTurn == nil || recB.LastTurn.Result.Status != TurnFailed {
					t.Fatalf("failed member record = %+v", recB)
				}
				if holdA.Held() {
					t.Fatal("alpha mid-turn hold remained held")
				}
				return
			}

			// CollectionAnyMail releases once beta posts empty TurnDone auto-mail, even while alpha is still running.
			beta.reply("   ")
			wstestutil.Wait(t, "any_mail collection released on beta empty TurnDone", func() (bool, string) {
				steered, _ := pp.steered()
				return h.runner.CollectionRestoreState(parent) == "" && len(steered) == 2, "waiting for 2 steered mails"
			})
			steered, _ := pp.steered()
			if !strings.Contains(steered[0], "a mid-turn mail") || !strings.Contains(steered[1], "(no final message)") {
				t.Fatalf("any_mail delivered = %v", steered)
			}
			if holdA.Held() {
				t.Fatal("alpha mid-turn hold remained held after release")
			}
			alpha.reply("a late final")
			wstestutil.Wait(t, "late alpha TurnDone delivered unheld", func() (bool, string) {
				steered, _ := pp.steered()
				return len(steered) == 3 && strings.Contains(steered[2], "a late final"), "waiting for late alpha mail"
			})
			if mails := got.forRecipient(parent); len(mails) != 2 || mails[1].hold != nil {
				t.Fatalf("late alpha mail = %+v", mails)
			}
		})
	}
}

func TestCollectionTimeoutBothParentKinds(t *testing.T) {
	for _, kind := range []string{ParentLead, ParentConversation} {
		t.Run(kind, func(t *testing.T) {
			h, got := agentHarness(t, nil)
			var caller AgentCaller
			var parentID string
			var pp *fakeProc
			procOffset := 0
			if kind == ParentConversation {
				var convID string
				convID, pp = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
				caller = h.holderOf(convID)
				parentID = convID
				procOffset = 1
			} else {
				caller = h.leadCaller()
				parentID = leadParent.ReplyID
			}
			out, err := h.runner.AgentSpawnBatch(caller, AgentBatchRequest{
				Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("alpha"), collectionItem("beta")},
			}, nil)
			if err != nil || out.Collection == nil || len(out.Collection.Members) != 2 {
				t.Fatalf("batch = %+v, %v", out, err)
			}
			alphaID, betaID := out.Collection.Members[0], out.Collection.Members[1]
			var alpha, beta *fakeProc
			for i := 1; i <= 2; i++ {
				p := h.backend.waitProc(t, procOffset+i-1)
				if strings.Contains(p.nextSent(t), "alpha") {
					alpha = p
				} else {
					beta = p
				}
			}
			alpha.reply("alpha done")
			wstestutil.Wait(t, "alpha held before timeout", func() (bool, string) {
				state := h.runner.CollectionRestoreState(parentID)
				return strings.Contains(state, "1 held entries") && len(got.forRecipient(parentID)) == 1, state
			})
			if !got.forRecipient(parentID)[0].hold.Held() {
				t.Fatal("alpha mail was not held")
			}

			h.runner.collectionMu.Lock()
			group := h.runner.collections[out.Collection.ID]
			group.timer.Stop()
			h.runner.collectionMu.Unlock()

			sub := wswake.Mailbox.Subscribe()
			t.Cleanup(sub.Close)
			var extra atomic.Int64
			group.wakeMailbox = func() { extra.Add(1) }
			group.expire()

			wstestutil.WaitSignal(t, "mailbox wake on timeout", sub.Hard())
			if extra.Load() != 0 {
				t.Fatal("successful timeout notice injected another wake")
			}
			select {
			case <-sub.Hard():
				t.Fatal("duplicate timeout wake")
			default:
			}
			if state := h.runner.CollectionRestoreState(parentID); state != "" {
				t.Fatalf("expired collection stayed active: %s", state)
			}
			wstestutil.Wait(t, "timeout notice posted to parent", func() (bool, string) {
				return len(got.forRecipient(parentID)) == 2, "waiting for timeout notice"
			})
			mails := got.forRecipient(parentID)
			if mails[0].hold.Held() || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+alphaID || mails[0].env.Content != "alpha done" {
				t.Fatalf("released alpha mail = %+v", mails[0])
			}
			notice := mails[1]
			if notice.env.Label != wsmailbox.SystemLabel || notice.env.From != "" || notice.env.ReplyTo != "" ||
				!strings.Contains(notice.env.Content, out.Collection.ID) ||
				!strings.Contains(notice.env.Content, betaID) ||
				strings.Contains(notice.env.Content[strings.Index(notice.env.Content, "Outstanding unreported members:"):], alphaID) {
				t.Fatalf("timeout notice = %+v", notice)
			}
			if kind == ParentConversation {
				wstestutil.Wait(t, "conversation parent steered released mail and timeout notice", func() (bool, string) {
					steered, _ := pp.steered()
					return len(steered) == 2 && strings.Contains(steered[0], "alpha done") && strings.Contains(steered[1], out.Collection.ID), "waiting for steered notice"
				})
			}

			beta.reply("beta late")
			wstestutil.Wait(t, "late beta mail delivered after timeout", func() (bool, string) {
				return len(got.forRecipient(parentID)) == 3, "waiting for late beta mail"
			})
			if late := got.forRecipient(parentID)[2]; late.hold != nil || late.env.ReplyTo != wsmailbox.ReplyIDPrefix+betaID || late.env.Content != "beta late" {
				t.Fatalf("late beta mail = %+v", late)
			}
			if kind == ParentConversation {
				wstestutil.Wait(t, "conversation parent steered late beta mail", func() (bool, string) {
					steered, _ := pp.steered()
					return len(steered) == 3 && strings.Contains(steered[2], "beta late"), "waiting for steered late beta"
				})
			}
		})
	}
}

func TestCollectionManualReleaseBothParentKinds(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{ParentLead, ParentConversation} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			h, got := agentHarness(t, nil)
			var caller AgentCaller
			var parentID string
			var pp *fakeProc
			procOffset := 0
			if kind == ParentConversation {
				var convID string
				convID, pp = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
				caller = h.holderOf(convID)
				parentID = convID
				procOffset = 1
			} else {
				caller = h.leadCaller()
				parentID = leadParent.ReplyID
			}
			out, err := h.runner.AgentSpawnBatch(caller, AgentBatchRequest{
				Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("alpha"), collectionItem("beta")},
			}, nil)
			if err != nil || out.Collection == nil || len(out.Collection.Members) != 2 {
				t.Fatalf("batch = %+v, %v", out, err)
			}
			var alpha, beta *fakeProc
			for i := 1; i <= 2; i++ {
				p := h.backend.waitProc(t, procOffset+i-1)
				if strings.Contains(p.nextSent(t), "alpha") {
					alpha = p
				} else {
					beta = p
				}
			}
			alpha.reply("alpha done")
			wstestutil.Wait(t, "alpha held before manual release", func() (bool, string) {
				state := h.runner.CollectionRestoreState(parentID)
				return strings.Contains(state, "1 held entries") && len(got.forRecipient(parentID)) == 1, state
			})

			if err := h.runner.AgentCollectionRelease(caller, out.Collection.ID); err != nil {
				t.Fatalf("manual release: %v", err)
			}
			if state := h.runner.CollectionRestoreState(parentID); state != "" {
				t.Fatalf("manually released collection stayed active: %s", state)
			}
			if mails := got.forRecipient(parentID); len(mails) != 1 || mails[0].hold.Held() || mails[0].env.Label == wsmailbox.SystemLabel {
				t.Fatalf("manual release emitted unexpected mail: %+v", mails)
			}
			if kind == ParentConversation {
				wstestutil.Wait(t, "conversation parent steered alpha without timeout notice", func() (bool, string) {
					steered, _ := pp.steered()
					return len(steered) == 1 && strings.Contains(steered[0], "alpha done"), "waiting for steered alpha"
				})
			}

			beta.reply("beta after release")
			wstestutil.Wait(t, "beta mail delivered after manual release", func() (bool, string) {
				return len(got.forRecipient(parentID)) == 2, "waiting for beta mail"
			})
			if mails := got.forRecipient(parentID); mails[1].hold != nil || mails[1].env.Label == wsmailbox.SystemLabel || mails[1].env.Content != "beta after release" {
				t.Fatalf("post-release beta mail = %+v", mails[1])
			}
			if kind == ParentConversation {
				wstestutil.Wait(t, "conversation parent steered beta after release", func() (bool, string) {
					steered, _ := pp.steered()
					return len(steered) == 2 && strings.Contains(steered[1], "beta after release"), "waiting for steered beta"
				})
			}
		})
	}
}

type peekingHeldFakeMail struct {
	*heldFakeMail
}

func newPeekingHeldFakeMail() *peekingHeldFakeMail {
	return &peekingHeldFakeMail{heldFakeMail: newHeldFakeMail()}
}

func (m *peekingHeldFakeMail) PeekMailSenders(_, key string) ([]string, error) {
	m.fakeMail.mu.Lock()
	var senders []string
	for _, cm := range m.fakeMail.queued[key] {
		senders = append(senders, cm.Sender)
	}
	m.fakeMail.mu.Unlock()
	m.holdMu.Lock()
	for _, s := range m.holds[key] {
		if s.hold == nil || !s.hold.Held() {
			senders = append(senders, s.cm.Sender)
		}
	}
	m.holdMu.Unlock()
	return senders, nil
}

func TestCollectionHeldMailDoesNotFlushUnrelatedParentDebounce(t *testing.T) {
	t.Parallel()
	pm := newPeekingHeldFakeMail()
	timers := &debounceTimers{}
	mail := &childMailRecorder{}
	var h *harness
	h, _ = agentHarness(t, func(o *Options) {
		o.Mail = pm
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
		o.ChildMail = func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			_ = mail.add(recipient, env, hold)
			if h == nil || h.runner == nil {
				if hold != nil {
					hold.Enqueued()
				}
				return nil
			}
			rec, ok := h.runner.memoryRecordOf(recipient)
			if !ok || rec.WSKey == "" {
				if hold != nil {
					hold.Enqueued()
				}
				return nil
			}
			sender, _ := strings.CutPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
			if sender == "" {
				sender, _ = strings.CutPrefix(env.From, wsmailbox.ReplyIDPrefix)
			}
			pm.deliverEnvelope(rec.WSKey, sender, env.Content, hold)
			return nil
		}
	})
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	parentKey := h.record(parent).WSKey
	wstestutil.Wait(t, "parent mailbox watched", func() (bool, string) {
		return pm.watched(parentKey), "parent mailbox not watched"
	})
	unrelated, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "unrelated", Tier: "small", Authority: "read-only"})
	pm.deliverFrom(parentKey, unrelated, "unrelated progress")
	wstestutil.Wait(t, "unrelated child mail armed debounce", func() (bool, string) {
		started, _ := timers.counts()
		return started == 1, "debounce timer not started"
	})
	c := h.runner.conv(parent)
	c.do(func() {})
	if !c.mailDebounce.armed.Load() {
		t.Fatal("expected parent child-mail debounce to stay armed")
	}
	if steered, _ := pp.steered(); len(steered) != 0 {
		t.Fatalf("unrelated child mail bypassed debounce: %v", steered)
	}

	out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
		Collect: true, Agents: []AgentBatchItem{collectionItem("alpha"), collectionItem("beta")},
	}, nil)
	if err != nil || out.Collection == nil || len(out.Collection.Members) != 2 {
		t.Fatalf("batch = %+v, %v", out, err)
	}
	var alpha, beta *fakeProc
	for i := 2; i <= 3; i++ {
		p := h.backend.waitProc(t, i)
		if strings.Contains(p.nextSent(t), "alpha") {
			alpha = p
		} else {
			beta = p
		}
	}
	alpha.reply("alpha held")
	wstestutil.Wait(t, "alpha held in collection", func() (bool, string) {
		state := h.runner.CollectionRestoreState(parent)
		return strings.Contains(state, "1 held entries") && len(mail.list()) == 1, state
	})
	h.settledLoop(out.Collection.Members[0])
	c.do(func() {})
	started, stopped := timers.counts()
	if !c.mailDebounce.armed.Load() || c.mailDebounce.flush.Load() || started != 1 || stopped != 0 {
		t.Fatalf("held batch child flushed unrelated parent debounce: armed=%v flush=%v started=%d stopped=%d",
			c.mailDebounce.armed.Load(), c.mailDebounce.flush.Load(), started, stopped)
	}
	if steered, _ := pp.steered(); len(steered) != 0 {
		t.Fatalf("unrelated or held mail reached parent early: %v", steered)
	}

	beta.reply("beta completes")
	wstestutil.Wait(t, "collection release flushes parent debounce with all three mails", func() (bool, string) {
		steered, _ := pp.steered()
		return h.runner.CollectionRestoreState(parent) == "" && len(steered) == 3, "waiting for flushed batch + unrelated mail"
	})
	steered, _ := pp.steered()
	if !strings.Contains(steered[0], "unrelated progress") ||
		!strings.Contains(steered[1], "alpha held") ||
		!strings.Contains(steered[2], "beta completes") ||
		c.mailDebounce.armed.Load() {
		t.Fatalf("post-release flush = steered=%v armed=%v", steered, c.mailDebounce.armed.Load())
	}
	pm.deliverFrom(parentKey, unrelated, "later progress")
	wstestutil.Wait(t, "later sibling debounce armed", func() (bool, string) {
		started, _ := timers.counts()
		return started == 2, "waiting for second debounce"
	})
	h.settledLoop(parent)
	for _, entry := range mail.list() {
		if entry.hold != nil && !entry.hold.FinishPost() {
			t.Fatal("captured late finalization bypassed collection")
		}
	}
	h.settledLoop(parent)
	_, stopped = timers.counts()
	if stopped != 1 || !c.mailDebounce.armed.Load() {
		t.Fatal("repeated finalization flushed later sibling mail")
	}
}

// Enqueued runs under the store lock; only its owner may finish the release
// after that lock is dropped. Repeated finalization must suppress normal wakes.
func TestCollectionFinishPostOwner(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	g := r.newSpawnCollection(leadParent, CollectionAnyMail, 0)
	a, b := collectionKey(g, "a"), collectionKey(g, "b")
	g.seal()
	first := r.CollectionMail(a.key, leadParent.ReplyID)
	owner := r.CollectionMail(b.key, leadParent.ReplyID)
	late := r.CollectionMail(b.key, leadParent.ReplyID)
	var store sync.Mutex
	var wakes atomic.Int64
	g.wakeMailbox = func() {
		if !store.TryLock() {
			t.Error("wake under mailbox lock")
			return
		}
		store.Unlock()
		wakes.Add(1)
	}
	store.Lock()
	first.Enqueued()
	store.Unlock()
	if !first.FinishPost() || wakes.Load() != 0 || !first.Held() {
		t.Fatal("captured nonowner released collection")
	}
	store.Lock()
	owner.Enqueued()
	if wakes.Load() != 0 {
		t.Fatal("enqueue woke under lock")
	}
	store.Unlock()
	if !owner.FinishPost() || wakes.Load() != 1 || owner.Held() {
		t.Fatal("owner failed to release exactly once")
	}
	if !first.FinishPost() || !owner.FinishPost() || wakes.Load() != 1 {
		t.Fatal("captured finalization bypassed or repeated wake")
	}
	store.Lock()
	late.Enqueued()
	store.Unlock()
	if late.FinishPost() || late.Captured() {
		t.Fatal("uncaptured late enqueue suppressed ordinary wake")
	}
	r.Close()
	if !owner.FinishPost() || wakes.Load() != 1 {
		t.Fatal("shutdown repeated release")
	}
}
