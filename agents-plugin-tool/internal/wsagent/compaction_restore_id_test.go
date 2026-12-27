package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// restoreIDProbe records, from inside the restore renderer and so on the
// conversation's own loop, the identity a ledger reset would use.
type restoreIDProbe struct {
	mu  sync.Mutex
	ids []string
	h   *leadHarness
}

func (p *restoreIDProbe) render(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
	id := p.h.runner.PendingCompactionRestoreID(key)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ids = append(p.ids, string(cause)+":"+id)
	return fmt.Sprintf("<ws-restore cause=%q>\nSTATE\n</ws-restore>\n", cause), nil
}

func (p *restoreIDProbe) snapshot() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.ids)
}

// rotatedLead returns a lead whose compaction restore awaits its next input.
func rotatedLead(t *testing.T) (*leadHarness, *restoreIDProbe, string, string) {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	probe := &restoreIDProbe{h: h}
	h.opts.RestoreBundle = probe.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	if got := h.record(id).PendingRestoreID; got != "" {
		t.Fatalf("idle lead has restore id %q", got)
	}
	resume := false
	if got := h.runner.Compact(h.record(id).WSKey, "", &resume); got.Status != "queued" {
		t.Fatal(got)
	}
	eventually(t, "lead rotated", func() bool {
		next := h.holder(id)
		return next != "" && next != holder && !h.state(id).Compacting
	})
	restoreID := h.record(id).PendingRestoreID
	if restoreID == "" {
		t.Fatal("rotation armed no restore id")
	}
	if disk, err := readRecord(wsdashboard.SessionDir(h.dir, id)); err != nil || disk.PendingRestoreID != restoreID {
		t.Fatalf("persisted restore id = %q, %v; want %q", disk.PendingRestoreID, err, restoreID)
	}
	return h, probe, id, restoreID
}

func waitRestoreIDCleared(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	eventually(t, "restore id cleared by delivery", func() bool { return h.record(id).PendingRestoreID == "" })
	eventually(t, "cleared restore id persisted", func() bool {
		disk, err := readRecord(wsdashboard.SessionDir(h.dir, id))
		return err == nil && disk.PendingRestoreID == ""
	})
	if got := h.runner.PendingCompactionRestoreID(h.record(id).WSKey); got != "" {
		t.Fatalf("runner still reports %q", got)
	}
}

func TestPendingRestoreIDReusedAcrossSendRetry(t *testing.T) {
	t.Parallel()
	h, probe, id, restoreID := rotatedLead(t)
	h.holders.failInputs("user", 1)
	h.send(id, "work after compact")
	eventually(t, "retried send rendered again", func() bool { return len(probe.snapshot()) >= 2 })
	waitRestoreIDCleared(t, h, id)
	for _, got := range probe.snapshot() {
		if got != "compaction:"+restoreID {
			t.Fatalf("renders = %q, want every one for %q", probe.snapshot(), restoreID)
		}
	}
}

func TestPendingRestoreIDSurvivesDaemonRestart(t *testing.T) {
	t.Parallel()
	h, probe, id, restoreID := rotatedLead(t)
	h.runner.Close()
	h.holders.restart()
	h.start()
	waitReplaySettled(t, h, id)
	h.send(id, "work after restart")
	eventually(t, "restore rendered", func() bool { return len(probe.snapshot()) > 0 })
	waitRestoreIDCleared(t, h, id)
	if got := probe.snapshot(); len(got) != 1 || got[0] != "compaction:"+restoreID {
		t.Fatalf("renders = %q, want one for %q", got, restoreID)
	}
}

// A native compaction keeps its note only in memory, so the next daemon owes a
// plain restart restore. Its delivery must retire the recorded identity, or a
// later compaction restore could not tell the two handoffs apart.
func TestPendingRestoreIDRetiredByRestartRestore(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	probe := &restoreIDProbe{h: h}
	h.opts.RestoreBundle = probe.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	c := h.runner.conv(id)
	c.do(func() { c.queueRestore(RestoreCompaction) })
	first := h.record(id).PendingRestoreID
	c.do(func() { c.queueRestore(RestoreCompaction) })
	second := h.record(id).PendingRestoreID
	if first == "" || second == "" || first == second {
		t.Fatalf("restore ids = %q, %q; want a fresh one per compaction", first, second)
	}
	h.runner.Close()
	h.holders.restart()
	h.start()
	waitReplaySettled(t, h, id)
	h.send(id, "work after restart")
	waitRestoreIDCleared(t, h, id)
	if got := probe.snapshot(); len(got) != 1 || !strings.HasPrefix(got[0], string(RestoreRestart)+":") {
		t.Fatalf("renders = %q, want one restart restore", got)
	}
}

func TestPendingRestoreIDDurableContinuation(t *testing.T) {
	c, fp := compactionDeliveryDurableConv(t)
	if c.rec.PendingRestoreID == "" {
		t.Fatal("durable compaction armed no restore id")
	}
	c.compactDurableContinue()
	if text := fp.nextSend(t).Text; !strings.Contains(text, "DURABLE STATE") {
		t.Fatalf("continuation = %q", text)
	}
	if c.rec.PendingRestoreID != "" {
		t.Fatalf("delivered restore id kept: %q", c.rec.PendingRestoreID)
	}
}

func TestPendingRestoreIDDroppedWithHandoff(t *testing.T) {
	for name, drop := range map[string]func(*Record){
		"queues": clearTransientQueues,
		"closed": func(rec *Record) { stampClosed(rec, time.Unix(1, 0)) },
	} {
		rec := Record{PendingRestoreID: "x"}
		if drop(&rec); rec.PendingRestoreID != "" {
			t.Errorf("%s kept restore id %q", name, rec.PendingRestoreID)
		}
	}
}
