package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestBoardNoticesStackAndCoalesceIndependently(t *testing.T) {
	t.Parallel()
	var p passiveInput
	p.put(3, "exec", "EXEC-RECEIPT")
	p.putAdvisory(3, "MODE-ADVISORY", 7, true)
	p.putBoardNotice(3, "board-a", "topic-a", "first", 7)
	p.putBoardNotice(3, "board-a", "topic-b", "second", 8)
	p.putBoardNotice(3, "board-b", "topic-a", "new incarnation", 1)
	p.putBoardNotice(3, "board-a", "topic-a", "latest", 9)
	p.putBoardNotice(3, "board-a", "topic-a", "stale", 8)
	p.putBoardNotice(3, "board-a", "topic-a", "duplicate", 9)
	block, takes := p.render(3)
	if len(p.boardNotices) != 3 || len(takes) != 5 || p.pending() != 1 || !p.advisoryPending() {
		t.Fatalf("independent queues: notices=%+v takes=%+v", p.boardNotices, takes)
	}
	for _, want := range []string{"EXEC-RECEIPT", "MODE-ADVISORY", "latest", "second", "new incarnation", "close revision 9", "The user directly closed"} {
		if !strings.Contains(block, want) {
			t.Fatalf("missing %q in %s", want, block)
		}
	}
	for _, unwanted := range []string{"first", "stale", "duplicate"} {
		if strings.Contains(block, unwanted) {
			t.Fatalf("retained %q in %s", unwanted, block)
		}
	}
	p.clearAdvisory()
	block, _ = p.render(3)
	if !strings.Contains(block, "latest") || strings.Contains(block, "MODE-ADVISORY") {
		t.Fatalf("clearing advisory changed board notices: %s", block)
	}
	p.ack(takes)
	if block, _ := p.render(3); block != "" {
		t.Fatalf("accepted snapshot left pending input: %s", block)
	}
}

func TestBoardNoticeBounds(t *testing.T) {
	t.Parallel()
	for _, labels := range []struct{ name, label string }{
		{"short", "label"},
		{"unicode", strings.Repeat("界", 1<<15)},
		{"escaped", strings.Repeat(string(rune(1)), 1<<15)},
	} {
		t.Run(labels.name, func(t *testing.T) {
			var p passiveInput
			for i := range 1000 {
				p.putBoardNotice(1, "board", fmt.Sprintf("topic-%04d", i), labels.label, uint64(i))
			}
			block, _ := p.render(1)
			if len(p.boardNotices) == 0 || len(p.boardNotices) > passiveBoardMaxEntries || len(block) > passiveBoardMaxBytes || !utf8.ValidString(block) {
				t.Fatalf("unbounded or invalid: entries=%d bytes=%d", len(p.boardNotices), len(block))
			}
			if labels.name == "short" && len(p.boardNotices) != passiveBoardMaxEntries {
				t.Fatalf("short notices should fill count bound: %d", len(p.boardNotices))
			}
			if p.boardNotices[len(p.boardNotices)-1].key.topic != "topic-0999" || strings.Contains(block, "topic-0000") {
				t.Fatalf("did not evict oldest: %s", block)
			}
			for _, notice := range p.boardNotices {
				if len(notice.label) > passiveBoardMaxLabel || !utf8.ValidString(notice.label) {
					t.Fatalf("label bound: %d", len(notice.label))
				}
			}
		})
	}
	t.Run("identity and frame", func(t *testing.T) {
		var p passiveInput

		p.putBoardNotice(1, "board", "", "ignored", 1)
		p.putBoardNotice(1, strings.Repeat("x", passiveBoardMaxKey+1), "topic", "ignored", 1)
		p.putBoardNotice(1, "board", strings.Repeat("x", passiveBoardMaxKey+1), "ignored", 1)
		if len(p.boardNotices) != 0 {
			t.Fatal("invalid identities were retained")
		}
		p.putBoardNotice(1, "</ws-board-notice>", "</ws-board-notice>", "</ws-board-notice>", 1)
		block, _ := p.render(1)
		if strings.Count(block, passiveBoardFooter) != 1 || !strings.HasSuffix(block, passiveBoardFooter) {
			t.Fatalf("notice data closed its frame: %s", block)
		}
	})
}

func TestBoardNoticeExactAcknowledgement(t *testing.T) {
	t.Parallel()
	var p passiveInput
	p.putBoardNotice(1, "board", "topic", "revision one", 1)
	_, snapshot := p.render(1)
	// A higher close revision and a separate topic arrive while the accepted
	// send of the snapshot is in flight; both must survive its acknowledgement.
	done := make(chan struct{})
	go func() {
		p.putBoardNotice(1, "board", "topic", "revision two", 2)
		p.putBoardNotice(1, "board", "other", "late topic", 3)
		close(done)
	}()
	<-done
	p.ack(snapshot)
	block, latest := p.render(1)
	if !strings.Contains(block, "revision two") || !strings.Contains(block, "late topic") || strings.Contains(block, "revision one") {
		t.Fatalf("ack lost a concurrent write: %s", block)
	}
	// An unchanged duplicate should still be acknowledged by the same take.
	p.putBoardNotice(1, "board", "topic", "duplicate", 2)
	p.ack(latest)
	if block, _ := p.render(1); block != "" {
		t.Fatalf("duplicate close prevented acknowledgement: %s", block)
	}
}

func TestBoardNoticeGenerationIsolation(t *testing.T) {
	t.Parallel()
	for _, advance := range []struct {
		name string
		put  func(*passiveInput)
	}{
		{"board", func(p *passiveInput) { p.putBoardNotice(2, "board", "new", "current", 1) }},
		{"receipt", func(p *passiveInput) { p.put(2, "exec-new", "current") }},
		{"advisory", func(p *passiveInput) { p.putAdvisory(2, "current", 0, false) }},
		{"render", func(p *passiveInput) { p.render(2) }},
	} {
		t.Run(advance.name, func(t *testing.T) {
			var p passiveInput
			p.putBoardNotice(1, "board", "topic", "old notice", 99)
			p.put(1, "exec-old", "old receipt")
			p.putAdvisory(1, "old advisory", 0, false)
			_, old := p.render(1)
			advance.put(&p)
			block, _ := p.render(2)
			if strings.Contains(block, "old ") {
				t.Fatalf("generation carried prior input: %s", block)
			}
			p.putBoardNotice(2, "board", "topic", "new notice", 1)
			before, _ := p.render(2)
			p.putBoardNotice(1, "board", "topic", "stale notice", 100)
			p.put(1, "stale", "stale receipt")
			p.putAdvisory(1, "stale advisory", 0, false)
			if stale, _ := p.render(1); stale != "" {
				t.Fatalf("old generation read current input: %s", stale)
			}
			p.ack(old)
			after, _ := p.render(2)
			if after != before {
				t.Fatalf("stale operation changed new generation: before=%s after=%s", before, after)
			}
		})
	}
}

func TestTurnInputPrependsBoardNotices(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true, OpenGen: 2}, compactNote: "RESTORE", ambient: "AMBIENT"}
	c.passive.putAdvisory(2, "stale mode advisory", 0, false)
	c.passive.putBoardNotice(2, "board", "topic", "USER-CLOSED", 5)
	input := c.turnInput("TURN-BODY", false)
	if !(strings.Index(input, "RESTORE") < strings.Index(input, "USER-CLOSED") && strings.Index(input, "USER-CLOSED") < strings.Index(input, "TURN-BODY")) || !strings.HasSuffix(input, "AMBIENT") {
		t.Fatalf("unexpected ordering: %s", input)
	}
	if strings.Contains(input, "stale mode advisory") || strings.Contains(input, "<ws-advisory>") || strings.Contains(input, "<ws-user-exec>") || len(c.passiveTook) != 1 || !c.passiveTook[0].board {
		t.Fatalf("board notice mixed with another channel: %s (%+v)", input, c.passiveTook)
	}
	if empty := c.turnInput("", false); !strings.Contains(empty, "USER-CLOSED") {
		t.Fatalf("empty turn did not carry notice: %s", empty)
	}
}

func TestQueueBoardNoticeNoWakeOrIO(t *testing.T) {
	// A runner with no stores, backend, or running loop can accept this call.
	// Any signal or loop dispatch would be visible in the buffered channels.
	c := &conv{rec: Record{ReplyID: "open", OpenGen: 3}, inboxC: make(chan struct{}, 1), mailC: make(chan struct{}, 1), reqs: make(chan func(), 1)}
	r := &Runner{convs: map[string]*conv{"open": c}, parked: map[string]bool{"parked": true}}
	before := wsstate.FileIOCounters()
	for _, id := range []string{"unknown", "parked", "open"} {
		r.QueueBoardNotice(id, "", "topic", "closed", 1)
	}
	for op, count := range wsstate.FileIOCounters() {
		if count != before[op] {
			t.Fatalf("notice performed file I/O: %s %d->%d", op, before[op], count)
		}
	}
	if len(c.inboxC) != 0 || len(c.mailC) != 0 || len(c.reqs) != 0 || len(c.passive.boardNotices) != 1 || c.rec.Sends != 0 {
		t.Fatal("notice signaled work or changed send accounting")
	}
	for _, state := range []string{"closed", "handed-off"} {
		c.closed = state == "closed"
		if state == "handed-off" {
			c.rec.HandedOffAt = "now"
		}
		r.QueueBoardNotice("open", "", state, "ignored", 2)
	}
	if len(c.passive.boardNotices) != 1 {
		t.Fatal("non-open conversation retained a notice")
	}
}

func TestBoardNoticeSurvivesFailedSendAndRidesAcceptedSendOnce(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.QueueBoardNotice(id, "board", "one", "CLOSED-ONE", 1)
	h.holders.failInputs("user", -1)
	h.send(id, "retry")
	eventually(t, "failed send settled", func() bool {
		c := h.runner.resident(id)
		if c == nil {
			return false
		}
		// Idle is published before teardown and the automatic retry. Wait
		// for the final failed settlement before enabling writes again.
		c.mu.Lock()
		settled := c.settled.Status == TurnFailed
		c.mu.Unlock()
		return settled && strings.Contains(c.lastError(), "send turn:") && h.state(id).Status == StatusIdle
	})
	c := h.runner.resident(id)
	block, _ := c.passive.render(c.openGen())
	if !strings.Contains(block, "CLOSED-ONE") {
		t.Fatalf("failed send consumed notice: %s", block)
	}
	h.runner.QueueBoardNotice(id, "board", "two", "CLOSED-TWO", 2)
	h.holders.failInputs("user", 0)
	h.send(id, "try again")
	var holder string
	var inputs []string
	eventually(t, "accepted retry carries notices", func() bool {
		holder = h.record(id).HolderID
		inputs = h.userInputs(holder)
		return len(inputs) == 1
	})
	for _, label := range []string{"CLOSED-ONE", "CLOSED-TWO"} {
		if strings.Count(inputs[0], label) != 1 {
			t.Fatalf("accepted input missing/duplicating %s: %s", label, inputs[0])
		}
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	h.send(id, "after")
	eventually(t, "later send", func() bool { return len(h.userInputs(holder)) == 2 })
	if input := h.userInputs(holder)[1]; strings.Contains(input, "CLOSED-") {
		t.Fatalf("acknowledged notice repeated: %s", input)
	}
}

func TestBoardNoticeConcurrentAcceptedSendKeepsNewClose(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var gate, unblock sync.Once
	// Release before harness cleanup even if the gated send times out.
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })
	h.holders.onInput = func(_ string, data []byte, _ bool) {
		var input struct{ Type string }
		if json.Unmarshal(data, &input) == nil && input.Type == "user" {
			gate.Do(func() { close(entered); <-release })
		}
	}
	h.start()
	defer unblock.Do(func() { close(release) })
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.QueueBoardNotice(id, "board", "topic", "CLOSE-OLD", 1)
	if _, err := h.runner.Send(id, "first"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("send did not reach holder")
	}
	h.runner.QueueBoardNotice(id, "board", "topic", "CLOSE-NEW", 2)
	unblock.Do(func() { close(release) })
	holder := h.holder(id)
	eventually(t, "first accepted send", func() bool { return len(h.userInputs(holder)) == 1 })
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	h.send(id, "second")
	eventually(t, "second accepted send", func() bool { return len(h.userInputs(holder)) == 2 })
	inputs := h.userInputs(holder)
	if !strings.Contains(inputs[0], "CLOSE-OLD") || strings.Contains(inputs[0], "CLOSE-NEW") || !strings.Contains(inputs[1], "CLOSE-NEW") || strings.Contains(inputs[1], "CLOSE-OLD") {
		t.Fatalf("concurrent close lost or doubled: %q", inputs)
	}
}

func TestBoardNoticeEmptyIncarnationAndReopen(t *testing.T) {
	t.Parallel()
	var p passiveInput
	p.putBoardNotice(1, "", "topic", "BEFORE-LOAD", 1)
	p.putBoardNotice(1, "", "topic", "LATEST-BEFORE-LOAD", 2)
	p.putBoardNotice(1, "loaded", "topic", "AFTER-LOAD", 1)
	block, _ := p.render(1)
	if len(p.boardNotices) != 2 || !strings.Contains(block, "LATEST-BEFORE-LOAD") || !strings.Contains(block, "AFTER-LOAD") {
		t.Fatalf("empty incarnation did not coalesce distinctly: %s", block)
	}

	h := newLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.runner.QueueBoardNotice(id, "", "topic", "OLD-GENERATION", 1)
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	h.runner.QueueBoardNotice(id, "", "topic", "CLOSED-GENERATION", 2)
	if _, err := h.runner.Reopen(id); err != nil {
		t.Fatal(err)
	}
	h.runner.QueueBoardNotice(id, "", "topic", "REOPENED-GENERATION", 1)
	c := h.runner.resident(id)
	block, _ = c.passive.render(c.openGen())
	if strings.Contains(block, "OLD-GENERATION") || strings.Contains(block, "CLOSED-GENERATION") || !strings.Contains(block, "REOPENED-GENERATION") {
		t.Fatalf("closed generation leaked across reopen: %s", block)
	}
}
