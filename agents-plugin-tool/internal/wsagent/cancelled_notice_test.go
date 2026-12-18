package wsagent

import (
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCancelledNoticeWatermark(t *testing.T) {
	h, got := childHarness(t)
	w, wp, _, gc, gp := workerWithChild(t, h)
	c := h.runner.conv(gc.ID)
	if c == nil {
		t.Fatal("child conversation missing")
	}

	// Settle the child's initial turn so both cancellation windows start from
	// an idle child with no open turn.
	gp.reply("first done")
	var steered []string
	wstestutil.Wait(t, "first child steer", func() (bool, string) {
		steered, _ = wp.steered()
		return len(steered) == 1, fmt.Sprintf("steered=%q", steered)
	})
	wp.events <- Event{SteerAnswer: &SteerAnswer{}}
	wp.events <- Event{UserTaken: steered[0]}
	wstestutil.Wait(t, "child settled idle", func() (bool, string) {
		rec, err := readRecord(c.dir)
		if err != nil {
			return false, err.Error()
		}
		state := h.state(gc.ID)
		return state.Status == StatusIdle && !rec.TurnOpen, fmt.Sprintf("status=%s open=%v", state.Status, rec.TurnOpen)
	})

	notices := func() []capturedChildMail {
		var out []capturedChildMail
		for _, m := range got.forRecipient(w.ID) {
			if m.env.From == "" && m.env.ReplyTo == "" && m.env.Label == wsmailbox.SystemLabel {
				out = append(out, m)
			}
		}
		return out
	}
	requireNotice := func(what, want string, wantCount int) {
		t.Helper()
		ns := notices()
		if len(ns) != wantCount {
			t.Fatalf("%s: notices = %d, want %d: %+v", what, len(ns), wantCount, ns)
		}
		if ns[wantCount-1].env.Content != want {
			t.Fatalf("%s: notice text = %q, want %q", what, ns[wantCount-1].env.Content, want)
		}
	}
	addr := AgentAddress(gc.ID)
	wantCancelled := fmt.Sprintf("child sub task (%s) exited before normal settlement (cancelled)", addr)
	wantClosed := fmt.Sprintf("child sub task (%s) exited before normal settlement (closed)", addr)

	cancelWhileHeld := func(text string) {
		t.Helper()
		if _, err := h.runner.Send(gc.ID, text); err != nil {
			t.Fatal(err)
		}
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, gc.ID))
		held, err := wsinbox.Held(inbox)
		if err != nil || len(held) != 1 {
			t.Fatalf("held inbox for %q: %v %v", text, held, err)
		}
		if _, err := wsinbox.Cancel(inbox, held[0].Name); err != nil {
			t.Fatal(err)
		}
		h.runner.InboxChanged(gc.ID)
	}

	// First genuine cancellation window: suppress only the automatic notice so
	// duplicate prepared closures can share the same eligible watermark before
	// either is delivered.
	g1 := newGate(t, func() {})
	go c.do(g1.wait)
	g1.awaitEntered(t)
	cancelWhileHeld("cancel window one")
	c.mu.Lock()
	c.abnormalCloseNotified = true
	c.mu.Unlock()
	g1.release()

	var voided, deliveredMark uint64
	var first, second, stale func()
	if !c.do(func() {
		c.mu.Lock()
		voided, deliveredMark = c.voided, c.cancelledNoticeMark
		c.abnormalCloseNotified = false
		c.mu.Unlock()
		first = c.prepareAbnormalExit("cancelled")
		second = c.prepareAbnormalExit("cancelled")
		stale = c.prepareAbnormalExit("cancelled")
		if first != nil {
			first()
		}
		if second != nil {
			second()
		}
	}) {
		t.Fatal("child loop ended before first cancellation window")
	}
	if voided != 2 || deliveredMark != 0 {
		t.Fatalf("first window voided=%d cancelledNoticeMark=%d, want 2 and 0", voided, deliveredMark)
	}
	if first == nil || second == nil || stale == nil {
		t.Fatalf("first window prepared closures: first=%v second=%v stale=%v", first != nil, second != nil, stale != nil)
	}
	requireNotice("duplicate prepared closures at first mark", wantCancelled, 1)

	// Repeated idle kicks at the same send count stay on the first watermark.
	for i := 0; i < 2; i++ {
		h.runner.InboxChanged(gc.ID)
		if !c.do(func() { c.kickInput() }) {
			t.Fatal("child loop ended during repeated idle kicks")
		}
	}
	requireNotice("repeated idle kicks after first window", wantCancelled, 1)

	// Second genuine cancellation window at a higher watermark.
	g2 := newGate(t, func() {})
	go c.do(g2.wait)
	g2.awaitEntered(t)
	cancelWhileHeld("cancel window two")
	g2.release()
	wstestutil.Wait(t, "second cancelled notice", func() (bool, string) {
		c.mu.Lock()
		voided, deliveredMark = c.voided, c.cancelledNoticeMark
		c.mu.Unlock()
		ns := notices()
		return len(ns) == 2 && voided == 3 && deliveredMark == 3,
			fmt.Sprintf("notices=%d voided=%d mark=%d", len(ns), voided, deliveredMark)
	})
	requireNotice("second genuine cancellation window", wantCancelled, 2)

	// A closure prepared for the earlier mark is stale after the later mark
	// delivered, and duplicate deliveries at the later mark stay suppressed.
	if !c.do(func() {
		if stale != nil {
			stale()
		}
		dupA := c.prepareAbnormalExit("cancelled")
		dupB := c.prepareAbnormalExit("cancelled")
		if dupA != nil {
			dupA()
		}
		if dupB != nil {
			dupB()
		}
	}) {
		t.Fatal("child loop ended before stale closure check")
	}
	requireNotice("stale and duplicate closures after second window", wantCancelled, 2)

	// An independently eligible abnormal close still notifies once, with the
	// existing exact text, after the cancellation windows.
	if _, err := h.runner.Send(gc.ID, "close before settlement"); err != nil {
		t.Fatal(err)
	}
	if turn := gp.nextSent(t); turn == "" {
		t.Fatal("child did not start the close turn")
	}
	if _, err := h.runner.CloseConversation(gc.ID); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "abnormal close notice", func() (bool, string) {
		return len(notices()) == 3, fmt.Sprintf("notices=%+v", notices())
	})
	requireNotice("eligible abnormal close", wantClosed, 3)
	if ns := notices(); ns[0].env.Content != wantCancelled || ns[1].env.Content != wantCancelled {
		t.Fatalf("cancelled notices after close = %+v", ns[:2])
	}
}
