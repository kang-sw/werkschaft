package wsagent

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Exercise the post-drain boundary directly; the earlier start gate normally
// prevents a drain while exec is unbound.
func TestExecUnboundAfterDrainPreservesInput(t *testing.T) {
	t.Parallel()
	h, id, _ := sleptCutoverLead(t)
	c := h.runner.conv(id)
	var recs []wsinbox.Record
	var prepared bool
	var writes int
	c.do(func() {
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"keep this answer"}}, time.UnixMilli(123)); err != nil {
			t.Error(err)
			return
		}
		c.beginInboxDrain()
		defer c.endInboxDrain()
		recs, _ = c.drainUnconfirmedInbox(false, nil)
		queue := queuedFromRecords(recs, 0, true, false)
		previous := c.onPersistRecord
		c.onPersistRecord = func(rec Record) error {
			writes++
			if previous != nil {
				return previous(rec)
			}
			return nil
		}
		defer func() { c.onPersistRecord = previous }()
		prepared = c.prepareDrainedInput(false, queue, nil)
	})
	if prepared || len(recs) != 1 {
		t.Fatalf("prepared=%v drained=%d", prepared, len(recs))
	}
	rec := c.record()
	if len(rec.Queued) != 1 || !strings.Contains(rec.Queued[0].Text, "keep this answer") {
		t.Fatalf("lost drained input: %+v", rec.Queued)
	}
	if writes != 0 {
		t.Fatalf("record writes=%d, want zero added writes", writes)
	}
	state := h.runner.QueuedInboxState(id)
	if !state.HasQueued || len(state.IDs) != 1 || state.IDs[0] != recs[0].ID() {
		t.Fatalf("lost queued identity: %+v", state)
	}
	h.runner.BindExecJobs(h.execJobs)
	eventually(t, "retained input delivered after bind", func() bool { return len(h.record(id).Queued) == 0 && h.record(id).HolderID != "" })
}
