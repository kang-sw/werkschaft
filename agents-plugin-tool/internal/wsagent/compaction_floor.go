package wsagent

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// Floor checks are loop-owned and independent of the monotonic warning count.
// A rendered restore is not yet delivered; only acceptance advances the check.
type compactionFloorCheck uint8

const (
	compactionFloorOff compactionFloorCheck = iota
	compactionFloorAwaitDelivery
	compactionFloorAwaitUsage
)

const compactionWarningEvery = 5

// observeCompactionFloor consumes the first positive input-context sample
// after restore acceptance, even when the window is unknown or usage is healthy.
func (c *conv) observeCompactionFloor(tokens, window int64) {
	if c.compactFloorCheck != compactionFloorAwaitUsage || tokens <= 0 {
		return
	}
	c.compactFloorCheck = compactionFloorOff
	if window <= 0 || tokens*100 < window*55 {
		return
	}
	var warnings, compactions int
	c.setStatus(func() {
		c.cmpWarn++
		warnings, compactions = c.cmpWarn, c.cmpCount
	})
	percent := tokens * 100 / window
	c.recordCompactionFloor("compaction_floor_high", tokens, window, percent, compactions, warnings)
	fmt.Fprintf(c.r.opts.Log, "agent %s: post-rotation context %d%% of window (warning %d)\n", c.rec.ReplyID, percent, warnings)
	c.watched()
	c.changed(false)
	if warnings%compactionWarningEvery != 0 {
		return
	}
	c.recordCompactionFloor("compaction_floor_warning", tokens, window, percent, compactions, warnings)
	fmt.Fprintf(c.r.opts.Log, "agent %s: compaction floor warning %d after %d compactions; latest context %d%% of window\n", c.rec.ReplyID, warnings, compactions, percent)
	if !c.rec.Lead && c.rec.Parent != nil {
		parent, runner := *c.rec.Parent, c.r
		name := c.rec.Label
		if name == "" {
			name = c.rec.ReplyID
		}
		text := fmt.Sprintf("Compaction advisory: worker %q (id:%s) has %d high post-rotation context warnings after %d total compactions; latest context is %d%% of its window. The worker keeps running; nothing was sent to it. Check whether the task or agenda carries too much state, or whether to split the work.", name, c.rec.ReplyID, warnings, compactions, percent)
		// A hosted parent's route enters its conversation loop. Never wait on it
		// from the worker loop; the parent may itself be waiting on this worker.
		go runner.deliverSupervisorAlert(parent, text)
	}
}

func (c *conv) recordCompactionFloor(subkind string, tokens, window, percent int64, compactions, warnings int) {
	recorder, ok := c.proc.(auditSyntheticRecorder)
	if !ok {
		return
	}
	ev, err := wsaudit.NewEnvelope(c.rec.ReplyID, c.rec.Backend, c.r.opts.Now(), wsaudit.KindSystem)
	if err != nil {
		return
	}
	ev.Subkind = subkind
	ev.Meta = map[string]any{
		"tokens":              tokens,
		"window":              window,
		"ratio_percent":       percent,
		"compactions":         compactions,
		"compaction_warnings": warnings,
	}
	recorder.recordAuditEvent("", ev)
}
