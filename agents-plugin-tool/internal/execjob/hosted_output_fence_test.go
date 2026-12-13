package execjob

import (
	"bytes"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// coldCommittedCombined is the combined-stream end of the committed chunks.
func coldCommittedCombined(t *testing.T, cold *SQLiteColdOutputStore, id string) int64 {
	t.Helper()
	metas, err := cold.ChunkMetas(id)
	coldCheck(t, err)
	var end int64
	for _, m := range metas {
		end = max(end, m.End[StreamCombined])
	}
	return end
}

// A late output accepted after the job ended must be sealed before any
// snapshot can count it: HolderGoneDurable acknowledges the holder only once
// every counted byte is committed, including bytes beyond the preview tail.
// outputHook runs HolderGoneDurable exactly inside the window between the
// append releasing outputMu and its re-acquisition of h.mu.
func TestHostedLateOutputCommittedBeforeHolderAck(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	row := hostedStoreRunningRow("late", now.UnixMilli())
	coldE2ESeed(t, dir, row)
	h, cold := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
	if cold == nil {
		t.Fatal("cold store unavailable")
	}
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("early\n")})
	code := 0
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "exit", ExitCode: &code})
	j := h.jobs[row.ID]
	h.mu.Lock()
	terminal := j.row.Terminal()
	h.mu.Unlock()
	if !terminal {
		t.Fatal("exit event left the job running")
	}

	late := bytes.Repeat([]byte("late-output-line\n"), 3*HostedPreviewBytes/17+1)
	want := int64(len("early\n") + len(late))
	var acked bool
	var committed, counted int64
	h.outputHook = func() {
		if acked {
			return
		}
		acked = true
		coldE2EExit(t, h, row)
		committed = coldCommittedCombined(t, cold, row.ID)
		counted = j.out.Written(StreamCombined)
	}
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: late})
	if !acked {
		t.Fatal("late output did not reach the append window")
	}
	if counted != want || committed != want {
		t.Fatalf("at holder ack: counted=%d committed=%d want=%d", counted, committed, want)
	}
}

// Every Seal of a hosted job happens inside its outputMu fence, so an
// accepted in-flight append can never reopen a chunk after the job's
// terminal seal and before its row snapshot (exit-before-Ack ordering).
func TestHostedTerminalSealHoldsOutputFence(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	row := hostedStoreRunningRow("fence", now.UnixMilli())
	coldE2ESeed(t, dir, row)
	h, _ := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
	j := h.jobs[row.ID]
	seals := 0
	h.rings.sealHook = func(out *JobOutput) {
		if out != j.out {
			return
		}
		seals++
		if j.outputMu.TryLock() {
			j.outputMu.Unlock()
			t.Error("terminal seal outside the outputMu fence")
		}
	}
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("before exit\n")})
	code := 0
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "exit", ExitCode: &code})
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("late\n")})
	coldE2EExit(t, h, row)
	if seals < 2 {
		t.Fatalf("seals=%d, want end and late-output seals", seals)
	}
}
