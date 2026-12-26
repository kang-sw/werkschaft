package wsagent

import "testing"

// The marker clear reaches the stored record with the cursor write that
// follows turn/started, which touches only the cursor in the SQLite store.
func TestWorkerReplayCodexMarkerClearIsDurable(t *testing.T) {
	t.Parallel()
	for _, store := range []string{"file", "sqlite"} {
		t.Run(store, func(t *testing.T) {
			h, _ := newWorkerRecoveryHarness(t, BackendCodex, true)
			withholdSecondCodexStart(h)
			if store == "sqlite" {
				meta, snap := openCutoverTestMeta(t, h.dir)
				h.runner = NewRunner(h.opts)
				h.runner.SetMeta(meta, snap)
				h.runner.SetEndpoint(replayTestEndpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			} else {
				h.startAt(replayTestEndpoint)
			}
			id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
			if marker := h.record(id).CodexPromptSeq; marker != boundary {
				t.Fatalf("stored marker = %d, want %d", marker, boundary)
			}
			h.holders.out(holder, codexStarted("t2"))
			waitHolderSeqApplied(t, h, id, holder)
			start := ringSeq(t, h, holder, "turn/started")
			c := h.runner.conv(id)
			c.doT(t, func(failf func(string, ...any)) {
				c.persistSeq()
				if c.rec.CodexPromptSeq != 0 {
					failf("turn/started left marker %d in memory", c.rec.CodexPromptSeq)
				}
			})
			if rec := h.record(id); rec.HolderSeq < start || rec.CodexPromptSeq != 0 {
				t.Fatalf("stored cursor=%d marker=%d after turn start %d, want the marker cleared", rec.HolderSeq, rec.CodexPromptSeq, start)
			}
		})
	}
}
