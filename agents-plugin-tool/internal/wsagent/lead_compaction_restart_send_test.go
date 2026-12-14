package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLeadCompactionRestartHeldSend(t *testing.T) {
	t.Parallel()

	t.Run("held_send_refreshes_watermark_and_dispatches", func(t *testing.T) {
		t.Parallel()
		h := compactionHarness(t)
		id, h1 := h.runLead("initial turn")
		h.holders.out(h1, stateLine(HarnessRunning), initLine("sess-1", "auto"))
		wstestutil.Wait(t, "initial turn running and applied", func() (bool, string) {
			st := h.state(id)
			return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
		})
		waitHolderSeqApplied(t, h, id, h1)
		c1 := h.runner.conv(id)
		if c1 == nil {
			t.Fatal("missing initial conversation")
		}

		key := h.record(id).WSKey
		const hint = "keep held send across restart"
		if res := h.runner.CompactWithHint(key, "", nil, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}

		beforeRec := h.record(id)
		if beforeRec.PendingCompaction == nil || beforeRec.PendingCompaction.Stage != compactStageQueued || beforeRec.PendingCompaction.RotatedAfterSends == nil {
			t.Fatalf("expected queued PendingCompaction with RotatedAfterSends, got %+v", beforeRec.PendingCompaction)
		}
		initialWatermark := *beforeRec.PendingCompaction.RotatedAfterSends
		if initialWatermark != beforeRec.Sends {
			t.Fatalf("initial RotatedAfterSends = %d, want %d", initialWatermark, beforeRec.Sends)
		}

		var memPC *PendingCompaction
		c1.do(func() { memPC = c1.rec.PendingCompaction })

		// Admit a follow-up Send while mid-turn: it stays held in the inbox
		// and advances rec.Sends without starting a new turn.
		h.send(id, "held follow-up input")
		if got := h.userInputs(h1); len(got) != 1 {
			t.Fatalf("held Send dispatched while mid-turn: %q", got)
		}

		h.runner.Close()

		// Closing flushes recordDirty via writeRecord: the persisted record
		// must advance RotatedAfterSends to rec.Sends without mutating c1's
		// in-memory PendingCompaction pointer.
		if memPC == nil || memPC.RotatedAfterSends == nil || *memPC.RotatedAfterSends != initialWatermark {
			t.Fatalf("writeRecord mutated in-memory PendingCompaction watermark: got %+v, want %d", memPC, initialWatermark)
		}
		diskRec, err := readRecord(wsdashboard.SessionDir(h.dir, id))
		if err != nil {
			t.Fatalf("readRecord after Close: %v", err)
		}
		if diskRec.Sends != beforeRec.Sends+1 {
			t.Fatalf("disk Sends = %d, want %d", diskRec.Sends, beforeRec.Sends+1)
		}
		if diskRec.PendingCompaction == nil || diskRec.PendingCompaction.Stage != compactStageQueued || diskRec.PendingCompaction.RotatedAfterSends == nil {
			t.Fatalf("disk PendingCompaction missing after Close: %+v", diskRec.PendingCompaction)
		}
		if *diskRec.PendingCompaction.RotatedAfterSends != diskRec.Sends {
			t.Fatalf("disk RotatedAfterSends = %d, want %d", *diskRec.PendingCompaction.RotatedAfterSends, diskRec.Sends)
		}

		h.holders.restart()
		h.start()
		c2 := waitReplaySettled(t, h, id)

		var pending *PendingCompaction
		var memPending *compactRequest
		c2.do(func() {
			memPending = c2.compactPending
			pending = clonePendingCompaction(c2.rec.PendingCompaction)
		})
		if memPending == nil || memPending.hint != hint || !memPending.resume {
			t.Fatalf("restarted compactPending = %+v, want resume=true hint=%q", memPending, hint)
		}
		if pending == nil || pending.Stage != compactStageQueued || pending.RotatedAfterSends == nil || *pending.RotatedAfterSends != diskRec.Sends {
			t.Fatalf("restarted PendingCompaction = %+v, want stage=queued watermark=%d", pending, diskRec.Sends)
		}
		if got := h.userInputs(h1); len(got) != 1 {
			t.Fatalf("held Send dispatched before turn ended: %q", got)
		}

		// Finish the pre-restart turn on h1; queued compaction must now run
		// before the held follow-up input is delivered on the replacement holder.
		h.holders.out(h1, turnLines("sess-1", "u1", "first turn reply")...)

		var h2 string
		wstestutil.Wait(t, "queued compaction rotated after turn end", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && rec.HostPID != 0, fmt.Sprintf("holder=%q pid=%d", h2, rec.HostPID)
		})
		if got := h.userInputs(h1); len(got) > 1 || slices.ContainsFunc(got, func(in string) bool { return strings.Contains(in, "held follow-up input") }) {
			t.Fatalf("old holder received unexpected input after turn end: %q", got)
		}

		wstestutil.Wait(t, "compaction continuation delivered on replacement holder", func() (bool, string) {
			inputs := h.userInputs(h2)
			return len(inputs) == 1, fmt.Sprintf("inputs=%d", len(inputs))
		})
		cont := h.userInputs(h2)[0]
		if !strings.Contains(cont, "Context was compacted") || !strings.Contains(cont, hint) {
			t.Fatalf("replacement holder continuation missing compaction note or hint %q: %q", hint, cont)
		}

		// Finish the continuation turn on h2; the held follow-up input must then dispatch.
		h.holders.out(h2, turnLines("sess-2", "u2", "resumed")...)
		wstestutil.Wait(t, "held send delivered after continuation turn", func() (bool, string) {
			inputs := h.userInputs(h2)
			return len(inputs) == 2 && strings.Contains(inputs[1], "held follow-up input"), fmt.Sprintf("inputs=%q", inputs)
		})
	})

	t.Run("old_daemon_sends_ahead_of_watermark_drops_stale", func(t *testing.T) {
		t.Parallel()
		h := compactionHarness(t)
		id, h1 := h.runLead("initial turn")
		h.holders.out(h1, stateLine(HarnessRunning), initLine("sess-1", "auto"))
		wstestutil.Wait(t, "initial turn running and applied", func() (bool, string) {
			st := h.state(id)
			return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
		})
		waitHolderSeqApplied(t, h, id, h1)
		key := h.record(id).WSKey
		if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
			t.Fatalf("Compact = %+v, want queued", res)
		}
		h.quiesce(id)
		h.runner.Close()
		h.holders.restart()

		// Simulate an older daemon preserving PendingCompaction as unknown
		// JSON while advancing rec.Sends past RotatedAfterSends.
		rec, err := readRecord(wsdashboard.SessionDir(h.dir, id))
		if err != nil {
			t.Fatalf("readRecord: %v", err)
		}
		if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageQueued || rec.PendingCompaction.RotatedAfterSends == nil {
			t.Fatalf("expected queued PendingCompaction, got %+v", rec.PendingCompaction)
		}
		rec.Sends++
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatalf("writeRecord: %v", err)
		}

		h.start()
		c2 := waitReplaySettled(t, h, id)

		var memPending *compactRequest
		var diskPending *PendingCompaction
		c2.do(func() {
			memPending = c2.compactPending
			diskPending = clonePendingCompaction(c2.rec.PendingCompaction)
		})
		if memPending != nil || diskPending != nil {
			t.Fatalf("stale queued compaction survived boot: mem=%+v disk=%+v", memPending, diskPending)
		}
		if persisted := h.record(id).PendingCompaction; persisted != nil {
			t.Fatalf("stale PendingCompaction remained persisted: %+v", persisted)
		}

		h.holders.out(h1, turnLines("sess-1", "u1", "first turn reply")...)
		h.idle(id)
		if got := h.holder(id); got != h1 {
			t.Fatalf("stale queued compaction rotated holder from %q to %q", h1, got)
		}
		h.send(id, "fresh turn after stale drop")
		wstestutil.Wait(t, "fresh turn delivered on existing holder", func() (bool, string) {
			inputs := h.userInputs(h1)
			return len(inputs) == 2 && strings.Contains(inputs[1], "fresh turn after stale drop"), fmt.Sprintf("inputs=%q", inputs)
		})
	})
}
