package wsagent

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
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

func noCollectionWake(t *testing.T, sub *wswake.Sub) {
	t.Helper()
	select {
	case <-sub.Hard():
		t.Fatal("unexpected mailbox wake")
	default:
	}
}

func TestCollectionSealsBeforeStartingItsTimeout(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 1)
	m := collectionKey(g, "first-key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	<-time.After(1100 * time.Millisecond)
	noCollectionWake(t, sub)
	if !hold.Held() || !g.deadline.IsZero() {
		t.Fatal("collection timed out or set a deadline during enrollment")
	}
	collectionKey(g, "second-key")
	sealed := time.Now()
	out := g.seal()
	if out == nil || len(out.Members) != 2 || out.TimeoutSec != 1 || g.deadline.Before(sealed.Add(time.Second)) {
		t.Fatalf("sealed result %+v, deadline %v", out, g.deadline)
	}
	select {
	case <-sub.Hard():
		if time.Since(sealed) < time.Second || hold.Held() {
			t.Fatal("timeout fired before the sealed deadline or failed to release mail")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout did not wake the parent")
	}
	noCollectionWake(t, sub)
	if got := r.CollectionRestoreState(leadParent.ReplyID); got != "" {
		t.Fatalf("expired collection stayed in workflow state: %s", got)
	}
}

func TestCollectionAnyMailAndExplicitPull(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	g := r.newSpawnCollection(leadParent, CollectionAnyMail, 0)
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
	noCollectionWake(t, sub)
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
	noCollectionWake(t, sub)
	if first.Held() || second.Held() || r.CollectionMail(b.key, leadParent.ReplyID) != nil {
		t.Fatal("released member mail was still captured")
	}
}

func TestCollectionSameReleaseWinsOnce(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 0)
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
	done := make(chan struct{})
	go func() { defer wg.Done(); <-done; m.noReport() }()
	go func() {
		defer wg.Done()
		<-done
		_ = r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, receipt.ID)
	}()
	go func() {
		defer wg.Done()
		<-done
		_ = r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, receipt.ID)
	}()
	close(done)
	wg.Wait()
	select {
	case <-sub.Hard():
	default:
		t.Fatal("held mail did not wake the parent")
	}
	noCollectionWake(t, sub)
	if got := r.AgentCollectionRelease(AgentCaller{Parent: leadParent}, receipt.ID); got == nil || got.Error() != unknown.Error() {
		t.Fatalf("already released=%v, unknown=%v", got, unknown)
	}
}

func TestCollectionConversationReportsDeliveredTogether(t *testing.T) {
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
