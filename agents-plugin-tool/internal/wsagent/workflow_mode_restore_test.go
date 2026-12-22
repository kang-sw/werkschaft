package wsagent

import (
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// installWorkflowRestoreProbe swaps in a RestoreBundle provider on the
// conv loop that records every cause it renders and returns a bundle
// carrying sentinel. It returns a getter for the cause log.
func installWorkflowRestoreProbe(c *conv, sentinel string) func() []RestoreCause {
	var mu sync.Mutex
	var causes []RestoreCause
	c.do(func() {
		c.r.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
			mu.Lock()
			causes = append(causes, cause)
			mu.Unlock()
			return "<ws-restore cause=\"compaction\">\n" + sentinel + "\n</ws-restore>\n", nil
		}
	})
	return func() []RestoreCause {
		mu.Lock()
		defer mu.Unlock()
		return append([]RestoreCause(nil), causes...)
	}
}

// An external rotation that reuses a completed checkpoint note must
// install a fresh lazy compaction restore marker (when a RestoreBundle
// provider exists) so the first genuine input renders the fresh bundle
// — catalog included — with the reused checkpoint prose as its tail,
// exactly once, and without the stale static manual that rode the
// completed note.
func TestWorkflowModeExternalReusedNoteInstallsFreshRestoreBundle(t *testing.T) {
	runner, b, c, id := workflowModeLead(t)
	const bodySentinel = "WORKFLOW-EXT-REUSED-BODY-41"
	const staleSentinel = "WORKFLOW-EXT-STALE-MANUAL-42"
	const freshSentinel = "WORKFLOW-EXT-FRESH-BUNDLE-43"
	causes := installWorkflowRestoreProbe(c, freshSentinel)
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note:          "checkpoint " + bodySentinel + "\n" + staleSentinel,
				RestoreBundle: true,
				Stage:         compactStageCompleted,
				Resume:        true,
				Origin:        "manual",
			}
		})
		c.compactNoteStatic = staleSentinel
	})
	setModeGlobal(t, runner, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "external reused-note rotation", func() bool {
		starts, _, _ := b.snapshot()
		return len(starts) == 2 && appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	rec := c.record()
	if rec.PendingCompaction == nil || !rec.PendingCompaction.RestoreBundle {
		t.Fatalf("reused mirror lost its restore-bundle flag: %+v", rec.PendingCompaction)
	}
	if strings.Count(rec.PendingCompaction.Note, bodySentinel) != 1 || strings.Contains(rec.PendingCompaction.Note, staleSentinel) {
		t.Fatalf("reused mirror note = %q, want body exactly once and no stale manual", rec.PendingCompaction.Note)
	}
	var note string
	c.do(func() { note = c.compactNote })
	if strings.Count(note, compactionRestoreMarker) != 1 || !strings.HasPrefix(note, compactionRestoreMarker) {
		t.Fatalf("compactNote = %q, want exactly one leading compaction restore marker", note)
	}

	// The first genuine input must actually render the fresh bundle:
	// provider cause compaction, fresh catalog sentinel present, reused
	// prose as tail exactly once, stale manual absent.
	if _, err := runner.Send(id, "next genuine input ext"); err != nil {
		t.Fatal(err)
	}
	p2 := b.latest()
	waitWSCompact(t, "first send after reused-note rotation", func() bool {
		sends, _ := p2.sent()
		for _, s := range sends {
			if strings.Contains(s, "next genuine input ext") {
				return true
			}
		}
		return false
	})
	sends, _ := p2.sent()
	var first string
	for _, s := range sends {
		if strings.Contains(s, "next genuine input ext") {
			first = s
			break
		}
	}
	if !strings.Contains(first, freshSentinel) {
		t.Fatalf("first send lacks the fresh restore bundle: %q", first)
	}
	if strings.Count(first, bodySentinel) != 1 {
		t.Fatalf("first send carries reused prose %d times, want exactly once: %q", strings.Count(first, bodySentinel), first)
	}
	if strings.Contains(first, staleSentinel) {
		t.Fatalf("first send kept the stale manual: %q", first)
	}
	sawCompaction := false
	for _, cause := range causes() {
		if cause == RestoreCompaction {
			sawCompaction = true
		}
	}
	if !sawCompaction {
		t.Fatalf("restore provider causes = %v, want a compaction render", causes())
	}
}

// The durable reusable-note arm must install the same fresh lazy
// marker (and strip the stale static span from the mirror) instead of
// delivering the bare completed note to the restarted process.
func TestWorkflowModeDurableReusedNoteInstallsFreshRestoreBundle(t *testing.T) {
	runner, fb, c, id, _, cfgOpts := durableWorkflowLead(t)
	const bodySentinel = "WORKFLOW-DUR-REUSED-BODY-51"
	const staleSentinel = "WORKFLOW-DUR-STALE-MANUAL-52"
	const freshSentinel = "WORKFLOW-DUR-FRESH-BUNDLE-53"
	causes := installWorkflowRestoreProbe(c, freshSentinel)
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note:   "checkpoint " + bodySentinel + "\n" + staleSentinel,
				Stage:  compactStageCompleted,
				Resume: true,
				Origin: "manual",
			}
		})
		c.compactNoteStatic = staleSentinel
	})
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	waitWSCompact(t, "durable reused-note restart", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return len(fb.starts) == 2 && appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	rec := c.record()
	if rec.PendingCompaction == nil || !rec.PendingCompaction.RestoreBundle {
		t.Fatalf("durable reused mirror lacks restore-bundle flag: %+v", rec.PendingCompaction)
	}
	if strings.Count(rec.PendingCompaction.Note, bodySentinel) != 1 || strings.Contains(rec.PendingCompaction.Note, staleSentinel) {
		t.Fatalf("durable reused mirror note = %q, want body exactly once and no stale manual", rec.PendingCompaction.Note)
	}
	var note string
	c.do(func() { note = c.compactNote })
	if strings.Count(note, compactionRestoreMarker) != 1 || !strings.HasPrefix(note, compactionRestoreMarker) {
		t.Fatalf("durable compactNote = %q, want exactly one leading compaction restore marker", note)
	}

	if _, err := runner.Send(id, "next genuine input dur"); err != nil {
		t.Fatal(err)
	}
	fb.mu.Lock()
	p2 := fb.procs[1]
	fb.mu.Unlock()
	waitWSCompact(t, "first durable send after reused-note restart", func() bool {
		p2.mu.Lock()
		defer p2.mu.Unlock()
		for _, s := range p2.sends {
			if strings.Contains(s, "next genuine input dur") {
				return true
			}
		}
		return false
	})
	p2.mu.Lock()
	var first string
	for _, s := range p2.sends {
		if strings.Contains(s, "next genuine input dur") {
			first = s
			break
		}
	}
	p2.mu.Unlock()
	if !strings.Contains(first, freshSentinel) {
		t.Fatalf("first durable send lacks the fresh restore bundle: %q", first)
	}
	if strings.Count(first, bodySentinel) != 1 {
		t.Fatalf("first durable send carries reused prose %d times, want exactly once: %q", strings.Count(first, bodySentinel), first)
	}
	if strings.Contains(first, staleSentinel) {
		t.Fatalf("first durable send kept the stale manual: %q", first)
	}
	sawCompaction := false
	for _, cause := range causes() {
		if cause == RestoreCompaction {
			sawCompaction = true
		}
	}
	if !sawCompaction {
		t.Fatalf("durable restore provider causes = %v, want a compaction render", causes())
	}
}
