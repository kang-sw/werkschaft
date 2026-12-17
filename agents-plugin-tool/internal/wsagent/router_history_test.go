package wsagent

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func routerTestCard(n int) wsdashboard.RouterCard {
	record := wsinbox.Record{Name: fmt.Sprintf("20261217T010203.%09dZ-abcdef01.json", n)}
	return wsdashboard.RouterCard{ID: record.ID(), Route: "explore_new", Query: fmt.Sprintf("query %d?", n), SentAt: 123}
}

func dispatchRouterCard(t *testing.T, c *conv, card wsdashboard.RouterCard) {
	t.Helper()
	gen := c.openGen()
	if !c.reserveRouter(gen, card) || !c.startRouter(gen, card.ID, "reader") {
		t.Fatalf("could not dispatch %s", card.ID)
	}
}

func TestRouterHistoryCountPressure(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	gen := c.openGen()
	// The oldest card is still running after its T1 was accepted.
	dispatchRouterCard(t, c, routerTestCard(0))
	_, first := c.passive.render(gen)
	c.passive.ack(first)
	for i := 1; i < routerHistoryMaxCards; i++ {
		card := routerTestCard(i)
		dispatchRouterCard(t, c, card)
		if !c.finishRouter(gen, card.ID, "done", "short", nil) {
			t.Fatalf("finish %d", i)
		}
	}
	next := routerTestCard(routerHistoryMaxCards)
	full := c.r.RouterHistory(c.rec.ReplyID)
	block, pending := c.passive.render(gen)
	if len(full.Cards) != routerHistoryMaxCards || len(pending) != 2*(routerHistoryMaxCards-1) ||
		strings.Count(block, "T2 [") != routerHistoryMaxCards-1 || strings.Contains(block, routerTestCard(0).ID) {
		t.Fatalf("cards=%d takes=%d, lost or repeated passive stages", len(full.Cards), len(pending))
	}
	// Accept only the first completion's T1, leaving its T2 reference pinned.
	c.passive.ack(pending[:1])
	if c.reserveRouter(gen, next) || c.startRouter(gen, next.ID, "reader") ||
		!reflect.DeepEqual(c.r.RouterHistory(c.rec.ReplyID), full) {
		t.Fatal("count exhaustion must refuse admission before dispatch without changing history")
	}
	// Accept 3 before 2. Eligibility order must not override inbox order.
	c.passive.ack(pending[4:6])
	c.passive.ack(pending[2:4])
	if !c.reserveRouter(gen, next) {
		t.Fatal("acknowledged card did not free capacity")
	}
	c.cancelRouter(gen, next.ID)
	if !reflect.DeepEqual(c.r.RouterHistory(c.rec.ReplyID), full) {
		t.Fatal("abandoned admission evicted a card or changed the snapshot")
	}
	dispatchRouterCard(t, c, next)
	got := c.r.RouterHistory(c.rec.ReplyID).Cards
	if len(got) != routerHistoryMaxCards || got[0].ID != routerTestCard(0).ID ||
		got[1].ID != routerTestCard(1).ID || got[2].ID != routerTestCard(3).ID || got[len(got)-1].ID != next.ID {
		t.Fatal("expected eviction of card 2, preserving the running card and pending report")
	}
	c.passive.ack(pending[1:2])
	dispatchRouterCard(t, c, routerTestCard(routerHistoryMaxCards+1))
	got = c.r.RouterHistory(c.rec.ReplyID).Cards
	if len(got) != routerHistoryMaxCards || got[0].ID != routerTestCard(0).ID || got[1].ID != routerTestCard(3).ID {
		t.Fatal("late T2 acceptance did not make card 1 the oldest eviction candidate")
	}
}

func TestRouterHistoryBytePressure(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	gen := c.openGen()
	// These full answers and citations leave no room for another dispatch,
	// even though the number of cards is well below the count limit.
	const capacity = routerHistoryMaxBytes / (routerAnswerMaxBytes + routerCitationMaxBytes)
	for i := range capacity {
		dispatchRouterCard(t, c, routerTestCard(i))
	}
	next := routerTestCard(capacity)
	if c.reserveRouter(gen, next) {
		t.Fatal("admitted work without reserving room for all in-flight answers")
	}
	answer := strings.Repeat("x", routerAnswerMaxBytes)
	cite := strings.Repeat("c", routerCitationMaxBytes)
	for i := range capacity {
		if !c.finishRouter(gen, routerTestCard(i).ID, "done", answer, []string{cite, "over"}) {
			t.Fatalf("reserved completion %d failed", i)
		}
	}
	full := c.r.RouterHistory(c.rec.ReplyID)
	if len(full.Cards) != capacity || len(full.Cards) >= routerHistoryMaxCards || c.reserveRouter(gen, next) {
		t.Fatalf("byte pressure failed to protect %d completed cards", len(full.Cards))
	}
	for _, card := range full.Cards {
		if card.Answer != answer || !slices.Equal(card.Citations, []string{cite}) {
			t.Fatalf("incorrect retained answer or citation budget for %s", card.ID)
		}
	}
	_, pending := c.passive.render(gen)
	if len(pending) != 2*capacity {
		t.Fatalf("got %d pending stages", len(pending))
	}
	// Card zero has only a T2 reference left. Accept the next two in reverse.
	c.passive.ack(pending[:3])
	c.passive.ack(pending[capacity+2 : capacity+3])
	c.passive.ack(pending[capacity+1 : capacity+2])
	dispatchRouterCard(t, c, next)
	got := c.r.RouterHistory(c.rec.ReplyID).Cards
	if len(got) != capacity || got[0].ID != full.Cards[0].ID || got[1].ID != full.Cards[2].ID || got[capacity-1].ID != next.ID {
		t.Fatal("byte pressure should evict only the oldest acknowledged card")
	}
}

func TestRouterHistorySnapshotAndMutations(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	r, id, gen := c.r, c.rec.ReplyID, c.openGen()
	a, b := routerTestCard(1), routerTestCard(2)
	initial := r.RouterHistory(id)
	if initial.Generation == "" || len(initial.Cards) != 0 || !c.reserveRouter(gen, b) ||
		c.reserveRouter(gen, b) || c.finishRouter(gen, b.ID, "done", "", nil) ||
		r.SetRouterDismissed(id, initial.Generation, b.ID, true) || !reflect.DeepEqual(initial, r.RouterHistory(id)) {
		t.Fatal("tentative reservation must be private and unique")
	}
	if !c.startRouter(gen, b.ID, "second") || c.startRouter(gen, b.ID, "again") {
		t.Fatal("expected a single T1")
	}
	dispatchRouterCard(t, c, a)
	c.cancelRouter(gen, a.ID)
	running := r.RouterHistory(id)
	if len(running.Cards) != 2 || running.Cards[0].ID != a.ID || running.Cards[1].ID != b.ID ||
		running.Cards[0].Status != "running" || running.Cards[1].Agent != "second" || running.Revision <= initial.Revision {
		t.Fatalf("incorrect T1 slots in send order: %+v", running)
	}
	if !r.SetRouterDismissed(id, running.Generation, b.ID, true) {
		t.Fatal("dismiss running card")
	}
	cites := []string{"a.go:4"}
	if !c.finishRouter(gen, b.ID, "done", "result", cites) || c.finishRouter(gen, b.ID, "failed", "late", nil) ||
		c.finishRouter(gen, a.ID, "bogus", "", nil) || !c.finishRouter(gen, a.ID, "interrupted", "partial", nil) {
		t.Fatal("invalid terminal transition")
	}
	cites[0] = "caller mutation"
	done := r.RouterHistory(id)
	if len(done.Cards) != 2 || done.Cards[0].ID != a.ID || done.Cards[0].Status != "interrupted" ||
		done.Cards[1].ID != b.ID || !done.Cards[1].Dismissed || done.Cards[1].Answer != "result" ||
		!slices.Equal(done.Cards[1].Citations, []string{"a.go:4"}) || done.Revision <= running.Revision {
		t.Fatalf("T2 changed position, dismissal or answer: %+v", done)
	}
	if !r.SetRouterDismissed(id, done.Generation, b.ID, true) || r.SetRouterDismissed(id, done.Generation, "unknown", true) ||
		r.SetRouterDismissed(id, "", b.ID, false) || !reflect.DeepEqual(done, r.RouterHistory(id)) {
		t.Fatal("reconnect or no-op dismissal changed the snapshot")
	}
	done.Cards[1].Citations[0], done.Cards[1].Answer = "changed", "changed"
	if !r.SetRouterDismissed(id, done.Generation, b.ID, false) {
		t.Fatal("restore dismissed card")
	}
	restored := r.RouterHistory(id)
	if len(restored.Cards) != 2 || restored.Revision <= done.Revision || restored.Cards[1].Dismissed || restored.Cards[1].Answer != "result" ||
		!slices.Equal(restored.Cards[1].Citations, []string{"a.go:4"}) || !done.Cards[1].Dismissed {
		t.Fatalf("snapshot aliases live history or restoration failed: %+v", restored)
	}
}

func TestRouterHistoryOpenGeneration(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	r, id, gen := c.r, c.rec.ReplyID, c.openGen()
	card := routerTestCard(1)
	dispatchRouterCard(t, c, card)
	old := r.RouterHistory(id)
	_, stale := c.passive.render(gen)
	c.rec.OpenGen++
	fresh := r.RouterHistory(id)
	if fresh.Generation == "" || fresh.Generation == old.Generation || len(fresh.Cards) != 0 {
		t.Fatalf("stale history after reopen: %+v", fresh)
	}
	if block, _ := c.passive.render(gen + 1); block != "" {
		t.Fatalf("stale passive context: %s", block)
	}
	if c.reserveRouter(gen, card) || !c.reserveRouter(gen+1, card) || c.startRouter(gen, card.ID, "old") {
		t.Fatal("stale admission or dispatch crossed generations")
	}
	c.cancelRouter(gen, card.ID)
	if !c.startRouter(gen+1, card.ID, "fresh") || c.finishRouter(gen, card.ID, "done", "old result", nil) ||
		r.SetRouterDismissed(id, old.Generation, card.ID, true) {
		t.Fatal("old generation could change a reused ID")
	}
	c.passive.ack(stale)
	if staleBlock, _ := c.passive.render(gen); staleBlock != "" {
		t.Fatal("stale generation read current context")
	}
	if block, _ := c.passive.render(gen + 1); !strings.Contains(block, "fresh") || strings.Contains(block, "old result") {
		t.Fatalf("stale acknowledgement or render changed current context: %s", block)
	}
}

func TestRouterHistoryLeadIsolationAndDaemonRestart(t *testing.T) {
	h := newLeadHarness(t).start()
	id, _ := h.runLead("active")
	other := h.lead(BackendClaude, LeadOptions{}).ID
	card := routerTestCard(1)
	for _, lead := range []string{id, other} {
		c := h.runner.resident(lead)
		dispatchRouterCard(t, c, card)
		if !c.finishRouter(c.openGen(), card.ID, "done", "private "+lead, nil) {
			t.Fatal("could not complete", lead)
		}
	}
	before := h.runner.RouterHistory(id)
	if !h.runner.SetRouterDismissed(id, before.Generation, card.ID, true) ||
		h.runner.SetRouterDismissed(other, before.Generation, card.ID, true) {
		t.Fatal("dismissal must belong to exactly one lead")
	}
	peer := h.runner.RouterHistory(other)
	if len(peer.Cards) != 1 || peer.Cards[0].Dismissed || peer.Cards[0].Answer != "private "+other {
		t.Fatalf("cross-lead snapshot: %+v", peer)
	}
	c := h.runner.resident(id)
	gen := c.openGen()
	if block, _ := c.passive.render(gen); !strings.Contains(block, "private "+id) || strings.Contains(block, "private "+other) {
		t.Fatalf("cross-lead passive input: %s", block)
	}
	h.restart()
	eventually(t, "lead rejoined after daemon restart", func() bool {
		return h.runner.resident(id) != nil && h.state(id).Process
	})
	fresh := h.runner.resident(id)
	snapshot := h.runner.RouterHistory(id)
	if fresh.openGen() != gen || snapshot.Generation == "" || snapshot.Generation == before.Generation || len(snapshot.Cards) != 0 {
		t.Fatalf("expected fresh router history on the same open lead: %+v", snapshot)
	}
	if block, _ := fresh.passive.render(gen); block != "" {
		t.Fatalf("daemon restart retained references: %s", block)
	}
	dispatchRouterCard(t, fresh, card)
	if h.runner.SetRouterDismissed(id, before.Generation, card.ID, true) {
		t.Fatal("pre-restart page dismissed a new request")
	}
}

func TestRouterPassiveNoWakeAndUTF8Excerpt(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	c.inboxC, c.mailC, c.reqs = make(chan struct{}, 1), make(chan struct{}, 1), make(chan func(), 1)
	r, id, gen := c.r, c.rec.ReplyID, c.openGen()
	r.parked = map[string]bool{"parked": true}
	card := routerTestCard(1)
	for _, absent := range []string{"unknown", "parked"} {
		if r.RouterHistory(absent).Generation != "" || r.SetRouterDismissed(absent, "stale", card.ID, true) || r.resident(absent) != nil {
			t.Fatal("history access promoted", absent)
		}
	}
	card.Query = strings.Repeat("q", routerQueryMaxBytes)
	tooLong := card
	tooLong.Query += "!"
	if c.reserveRouter(gen, tooLong) {
		t.Fatal("oversized query admitted")
	}
	dispatchRouterCard(t, c, card)
	// Split a rune at both excerpt and retained answer cutoffs.
	prefix := strings.Repeat("x", routerPassiveExcerptBytes-1)
	answer := prefix + "界retained" + strings.Repeat("界", routerAnswerMaxBytes)
	cites := make([]string, routerMaxCitations+1)
	for i := range cites {
		cites[i] = fmt.Sprintf("file.go:%d", i+1)
	}
	if !c.finishRouter(gen, card.ID, "done", answer, cites) {
		t.Fatal("finish")
	}
	got := r.RouterHistory(id).Cards
	if len(got) != 1 || !utf8.ValidString(got[0].Answer) || len(got[0].Answer) > routerAnswerMaxBytes ||
		!strings.HasPrefix(got[0].Answer, prefix+"界retained") || !slices.Equal(got[0].Citations, cites[:routerMaxCitations]) {
		t.Fatal("history did not retain a bounded valid answer and citations")
	}
	if len(c.inboxC)+len(c.mailC)+len(c.reqs) != 0 || c.turn || c.rec.Sends != 0 || c.proc != nil {
		t.Fatal("passive publication woke the idle lead")
	}
	input := c.turnInput("follow-up", false)
	if !utf8.ValidString(input) || !strings.Contains(input, prefix+"\n") || strings.Contains(input, "界retained") ||
		!strings.Contains(input, "history ID "+card.ID) || strings.Count(input, card.Query) != 2 ||
		!strings.Contains(input, cites[routerMaxCitations-1]) || len(c.passiveTook) != 2 {
		t.Fatal("expected both stages with an intact query, UTF-8 excerpt, history ID and citations")
	}
	if c.turnInput("follow-up", false) != input {
		t.Fatal("composition consumed unaccepted context")
	}
	c.passive.ack(c.passiveTook)
	if strings.Contains(c.turnInput("later", false), "<ws-router>") {
		t.Fatal("accepted context repeated")
	}
}
