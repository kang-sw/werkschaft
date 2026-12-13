package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestWorkerCompletedCheckpointSurvivesIdleStopAndReload(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	resume := false
	if out := r.Compact(c.record().WSKey, "", &resume); out.Status != "queued" {
		t.Fatal(out)
	}
	c.do(func() {
		c.compactPending.auto = true
		c.handle(Event{TurnEnd: true})
	})
	waitWSCompact(t, "completed rotation without resume", func() bool {
		rec := c.record()
		return rec.PendingCompaction != nil && strings.Contains(rec.PendingCompaction.Note, "<compaction-checkpoint")
	})
	c.doT(t, func(failf func(string, ...any)) {
		pc := c.rec.PendingCompaction
		if pc.Stage != compactStageCompleted || pc.Resume {
			failf("checkpoint stage/resume: %+v", pc)
		}
		c.stopProcess("idle_timeout")
		if c.rec.PendingCompaction == nil {
			failf("idle stop discarded undelivered checkpoint")
		}
	})
	id := c.record().ReplyID
	opts := r.opts
	r.Close()
	reopened := NewRunner(opts)
	reopened.Start(nil)
	t.Cleanup(reopened.Close)
	restored := reopened.conv(id)
	restored.doT(t, func(failf func(string, ...any)) {
		if restored.rec.PendingCompaction == nil {
			failf("reload discarded completed checkpoint")
		}
	})
	if _, err := reopened.Deliver(id, Delivery{From: c.record().Parent.ReplyID, Text: "parent follow-up: finish retained work"}); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "checkpoint delivered after reload", func() bool {
		sends, _ := b.latest().sent()
		return len(sends) > 0 && strings.Contains(sends[0], "<ws-restore cause=\"compaction\">") && strings.Contains(sends[0], "<compaction-checkpoint")
	})
	restored.doT(t, func(failf func(string, ...any)) {
		if restored.rec.PendingCompaction != nil {
			failf("accepted prompt retained delivery receipt")
		}
		restored.handle(Event{TurnEnd: true})
	})
}
