package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// idle waits for the conversation to run no turn, retaining delivery and
// holder diagnostics when the fixture fails to finish it.
func (h *leadHarness) idle(id string) {
	h.t.Helper()
	wstestutil.WaitFor(h.t, 15*time.Second, "the turn to end", func() (bool, string) {
		st := h.state(id)
		c := h.runner.resident(id)
		lastError, holderID := "", ""
		if c != nil {
			lastError = c.lastError()
			holderID = c.record().HolderID
		}
		h.holders.mu.Lock()
		holder := h.holders.holders[holderID]
		detail := fmt.Sprintf("holder=%s missing", holderID)
		if holder != nil {
			detail = fmt.Sprintf("holder=%s attached=%v exited=%v records=%d inputs=%d", holder.id, holder.attached, holder.exited, len(holder.ring), len(holder.inputs))
			if holder.stream != nil {
				holder.stream.mu.Lock()
				detail += fmt.Sprintf(" stream_dead=%v queued=%d", holder.stream.dead, len(holder.stream.q))
				holder.stream.mu.Unlock()
			}
		}
		h.holders.mu.Unlock()
		return st.Status == StatusIdle, fmt.Sprintf("status=%s error=%q %s ops=%v", st.Status, lastError, detail, h.holders.opList())
	})
	h.quiesce(id)
}
