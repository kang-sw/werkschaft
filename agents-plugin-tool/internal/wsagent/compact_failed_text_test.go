package wsagent

import (
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func readCompactRingEntries(t *testing.T, dir string) []wslive.RingRecord {
	t.Helper()
	page, err := wslive.ReadRingPage(wslive.RingDir(dir), "", wslive.RingHistoryCap)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	var out []wslive.RingRecord
	for _, r := range page.Records {
		if r.Kind == wslive.RingCompact {
			out = append(out, r)
		}
	}
	return out
}

func readCompactFailedRingTexts(dir string) ([]string, error) {
	page, err := wslive.ReadRingPage(wslive.RingDir(dir), "", wslive.RingHistoryCap)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range page.Records {
		if r.Kind == wslive.RingCompact && r.CompactFailed {
			out = append(out, r.Text)
		}
	}
	return out, nil
}

func newMinimalApplyConv(t *testing.T) (*conv, string) {
	t.Helper()
	dir := t.TempDir()
	r := NewRunner(Options{Dir: t.TempDir(), Log: io.Discard})
	c := &conv{
		r:    r,
		rec:  Record{ReplyID: "c1", Backend: BackendClaude},
		dir:  dir,
		live: newLiveWriter(dir, "c1", BackendClaude, r.opts.Now, io.Discard),
	}
	return c, dir
}

func TestCompactFailedTextStandalonePromptFailure(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeNative, nil)
	if _, err := runner.Send(id, "warm turn"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "warm turn sent", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process yet"
		}
		sends, _ := p.sent()
		return len(sends) == 1, "waiting for warm turn send"
	})
	p := b.latest()
	p.events <- Event{TurnStart: true}
	p.events <- Event{TurnEnd: true}

	c := runner.conv(id)
	wstestutil.Wait(t, "conv idle after warm turn", func() (bool, string) {
		var idle bool
		c.do(func() { idle = !c.turn && c.proc != nil })
		return idle, "waiting for idle"
	})

	p.mu.Lock()
	p.failCommand = true
	p.mu.Unlock()

	resume := false
	if out := runner.Compact(c.record().WSKey, "", &resume); out.Status != "error" || out.Reason != "simulated command failure" {
		t.Fatalf("Compact() = %+v, want error 'simulated command failure'", out)
	}

	texts, err := readCompactFailedRingTexts(c.dir)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	if len(texts) != 1 || texts[0] != "simulated command failure" {
		t.Fatalf("CompactFailed ring texts = %q, want [%q]", texts, "simulated command failure")
	}
}

func TestCompactFailedTextQueuedCommandSendFailure(t *testing.T) {
	runner, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeNative, nil)
	if _, err := runner.Send(id, "warm turn"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "warm turn sent", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process yet"
		}
		sends, _ := p.sent()
		return len(sends) == 1, "waiting for warm turn send"
	})
	p := b.latest()
	p.events <- Event{TurnStart: true}
	p.events <- Event{TurnEnd: true}

	c := runner.conv(id)
	wstestutil.Wait(t, "conv idle after warm turn", func() (bool, string) {
		var idle bool
		c.do(func() { idle = !c.turn && c.proc != nil })
		return idle, "waiting for idle"
	})

	p.mu.Lock()
	p.failCommand = true
	p.mu.Unlock()

	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()

	var texts []string
	wstestutil.Wait(t, "queued compact command failure recorded in ring", func() (bool, string) {
		var err error
		texts, err = readCompactFailedRingTexts(c.dir)
		if err != nil {
			return false, err.Error()
		}
		return len(texts) == 1, "waiting for CompactFailed ring entry"
	})
	if texts[0] != "simulated command failure" {
		t.Fatalf("CompactFailed ring text = %q, want %q", texts[0], "simulated command failure")
	}
	_, cmds := p.sent()
	if len(cmds) != 1 || cmds[0].Name != "compact" {
		t.Fatalf("sent commands = %+v, want single compact command", cmds)
	}
}

func TestCompactFailedTextProcessExitedWhileCompacting(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)

	resume := false
	if out := h.runner.Compact(h.record(id).WSKey, "", &resume); out.Status != "queued" {
		t.Fatal(out)
	}
	wstestutil.Wait(t, "compact dispatched", func() (bool, string) {
		n := countCompactInputs(h.userInputs(holder))
		return n == 1, fmt.Sprintf("compact inputs=%d, want 1", n)
	})
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`)
	c := h.runner.conv(id)
	wstestutil.Wait(t, "compacting active", func() (bool, string) {
		var active bool
		c.do(func() { active = c.compacting })
		return active, fmt.Sprintf("compacting=%v", active)
	})

	c.do(func() { c.processExitedWithoutRecovery() })

	texts, err := readCompactFailedRingTexts(c.dir)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	if len(texts) != 1 || texts[0] != "agent process exited during compaction" {
		t.Fatalf("CompactFailed ring texts = %q, want [%q]", texts, "agent process exited during compaction")
	}
}

func TestCompactFailedTextStopProcessWhileCompacting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		reason   string
		wantText string
	}{
		{
			name:     "with_reason",
			reason:   "idle_timeout",
			wantText: "agent process stopped during compaction (idle_timeout)",
		},
		{
			name:     "empty_reason",
			reason:   "",
			wantText: "agent process stopped during compaction",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := nativeCompactionHarness(t)
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
			h.idle(id)

			resume := false
			if out := h.runner.Compact(h.record(id).WSKey, "", &resume); out.Status != "queued" {
				t.Fatal(out)
			}
			wstestutil.Wait(t, "compact dispatched", func() (bool, string) {
				n := countCompactInputs(h.userInputs(holder))
				return n == 1, fmt.Sprintf("compact inputs=%d, want 1", n)
			})
			h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`)
			c := h.runner.conv(id)
			wstestutil.Wait(t, "compacting active", func() (bool, string) {
				var active bool
				c.do(func() { active = c.compacting })
				return active, fmt.Sprintf("compacting=%v", active)
			})

			c.do(func() { c.stopProcess(tc.reason) })

			texts, err := readCompactFailedRingTexts(c.dir)
			if err != nil {
				t.Fatalf("read ring: %v", err)
			}
			if len(texts) != 1 || texts[0] != tc.wantText {
				t.Fatalf("CompactFailed ring texts = %q, want [%q]", texts, tc.wantText)
			}
		})
	}
}

func TestCompactFailedTextPiRPCHandleCompactionEnd(t *testing.T) {
	t.Parallel()
	m := newPiRPCMapper("sess-1", "", false)
	replies := &captureLineReplies{}

	t.Run("error_message_propagated", func(t *testing.T) {
		evs := m.mapLine([]byte(`{"type":"compaction_end","reason":"manual","errorMessage":"  context window exceeded  "}`), replies)
		if len(evs) != 1 || evs[0].Live == nil {
			t.Fatalf("events = %+v, want single live event", evs)
		}
		if evs[0].Live.Phase != wslive.CompactFailed || evs[0].Live.Text != "context window exceeded" {
			t.Fatalf("live = %+v, want CompactFailed with trimmed ErrorMessage", evs[0].Live)
		}
		c, dir := newMinimalApplyConv(t)
		c.apply(*evs[0].Live)
		entries := readCompactRingEntries(t, dir)
		if len(entries) != 1 || !entries[0].CompactFailed || entries[0].Text != "context window exceeded" {
			t.Fatalf("ring entries = %+v, want CompactFailed with ErrorMessage", entries)
		}
	})

	t.Run("aborted_without_error_message_falls_back_in_applyMode", func(t *testing.T) {
		evs := m.mapLine([]byte(`{"type":"compaction_end","reason":"manual","aborted":true}`), replies)
		if len(evs) != 1 || evs[0].Live == nil {
			t.Fatalf("events = %+v, want single live event", evs)
		}
		if evs[0].Live.Phase != wslive.CompactFailed || evs[0].Live.Text != "" {
			t.Fatalf("live = %+v, want CompactFailed with empty mapper Text", evs[0].Live)
		}
		c, dir := newMinimalApplyConv(t)
		c.apply(*evs[0].Live)
		entries := readCompactRingEntries(t, dir)
		if len(entries) != 1 || !entries[0].CompactFailed || entries[0].Text != "compaction failed without a reported reason" {
			t.Fatalf("ring entries = %+v, want CompactFailed with fallback %q", entries, "compaction failed without a reported reason")
		}
	})

	t.Run("compact_end_untouched", func(t *testing.T) {
		evs := m.mapLine([]byte(`{"type":"compaction_end","reason":"manual"}`), replies)
		if len(evs) != 1 || evs[0].Live == nil {
			t.Fatalf("events = %+v, want single live event", evs)
		}
		if evs[0].Live.Phase != wslive.CompactEnd || evs[0].Live.Text != "" {
			t.Fatalf("live = %+v, want CompactEnd with empty Text", evs[0].Live)
		}
		c, dir := newMinimalApplyConv(t)
		c.apply(*evs[0].Live)
		entries := readCompactRingEntries(t, dir)
		if len(entries) != 1 || entries[0].CompactFailed || entries[0].Text != "" {
			t.Fatalf("ring entries = %+v, want CompactEnd with empty Text", entries)
		}
	})
}

func TestCompactFailedTextApplyModeFallback(t *testing.T) {
	t.Parallel()
	c, dir := newMinimalApplyConv(t)

	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: " \t\n "})
	c.applyCoalesced(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed}, false)
	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "explicit apply failure"})
	c.applyCoalesced(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "explicit coalesced failure"}, false)
	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	c.apply(wslive.Event{Kind: wslive.KindReply, Text: "hello", Final: true})

	page, err := wslive.ReadRingPage(wslive.RingDir(dir), "", wslive.RingHistoryCap)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	if len(page.Records) != 7 {
		t.Fatalf("ring count = %d, want 7: %+v", len(page.Records), page.Records)
	}

	wantCompact := []struct {
		failed bool
		text   string
	}{
		{true, "compaction failed without a reported reason"},
		{true, "compaction failed without a reported reason"},
		{true, "compaction failed without a reported reason"},
		{true, "explicit apply failure"},
		{true, "explicit coalesced failure"},
		{false, ""},
	}
	for i, w := range wantCompact {
		r := page.Records[i]
		if r.Kind != wslive.RingCompact || r.CompactFailed != w.failed || r.Text != w.text {
			t.Fatalf("record[%d] = %+v, want RingCompact failed=%v text=%q", i, r, w.failed, w.text)
		}
	}
	reply := page.Records[6]
	if reply.Kind != wslive.RingReply || reply.Text != "hello" {
		t.Fatalf("record[6] = %+v, want RingReply text=%q", reply, "hello")
	}
}
