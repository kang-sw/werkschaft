package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func piDegenerationProcess(t *testing.T, f *piTestRig, id string) *pirpcProcess {
	t.Helper()
	var pi *pirpcProcess
	f.runner.conv(id).do(func() { pi, _ = f.runner.conv(id).proc.(*pirpcProcess) })
	if pi == nil {
		t.Fatal("missing Pi process")
	}
	return pi
}
func piDegenerationCommand(t *testing.T, pi *pirpcProcess, req map[string]any) json.RawMessage {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	raw, err := pi.callContext(ctx, "degenerationFixture", req)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func awaitPiDegenerationPhase(t *testing.T, f *piTestRig, id string, phase degenerationPhase) {
	t.Helper()
	wstestutil.Wait(t, "runner degeneration phase", func() (bool, string) {
		var got degenerationPhase
		exists := false
		f.runner.conv(id).do(func() {
			if d := f.runner.conv(id).degeneration; d != nil {
				got = d.phase
				exists = true
			}
		})
		return exists && got == phase, fmt.Sprintf("exists=%v phase=%d", exists, got)
	})
}

func TestPiRPCDegenerationShardFreshRetry(t *testing.T) {
	for _, path := range []string{"success", "second trip", "admission failure"} {
		t.Run(path, func(t *testing.T) {
			timer := fakePiDegenerationTimer(t)
			f := newPiTestRig(t, true)
			original := f.begin("worker")
			// Only another worker shares a worker host.
			sibling := f.begin("worker")
			if original.HostPID != sibling.HostPID || original.HolderID == sibling.HolderID {
				t.Fatal("fixture did not share a real host")
			}
			old := piDegenerationProcess(t, f, original.ReplyID)
			receipt := old.promptSnapshot()
			if !receipt.valid || old.sessionFile == "" {
				t.Fatal("missing authoritative pre-attempt checkpoint/file")
			}
			if path == "admission failure" {
				f.hub.mu.Lock()
				f.hub.rejectDegenerationAdmission = true
				f.hub.mu.Unlock()
			}
			piDegenerationCommand(t, old, map[string]any{"type": "test_degeneration", "mode": "ack"})
			awaitPiDegenerationPhase(t, f, original.ReplyID, degenerationPhaseL1)
			// A healthy sibling continues while the offending child waits for its
			// independent runner grace; the host itself must never be terminated.
			f.finish(sibling)
			timer <- time.Time{}
			if path == "admission failure" {
				wstestutil.Wait(t, "admission refusal settles failed task", func() (bool, string) {
					r := f.record(original.ReplyID)
					return r.LastTurn != nil && !r.TurnOpen && len(f.reportsFrom(original.ReplyID)) == 1, fmt.Sprintf("last=%+v mail=%d", r.LastTurn, len(f.reportsFrom(original.ReplyID)))
				})
				if f.record(original.ReplyID).LastTurn.Result.Status != TurnFailed {
					t.Fatal("admission refusal did not fail")
				}
				assertPiDegenerationOutput(t, f.leadHarness, original.ReplyID, 1)
			} else {
				var fresh Record
				wstestutil.Wait(t, "fresh virtual child admitted for same task", func() (bool, string) {
					fresh = f.record(original.ReplyID)
					return fresh.HolderID != "" && fresh.HolderID != original.HolderID && fresh.TurnOpen && fresh.SessionID == original.SessionID, fmt.Sprintf("holder=%s last=%+v", fresh.HolderID, fresh.LastTurn)
				})
				awaitPiDegenerationPhase(t, f, original.ReplyID, degenerationPhaseIdle)
				next := piDegenerationProcess(t, f, fresh.ReplyID)
				if fresh.HostPID != sibling.HostPID || next == old || next.sessionFile != old.sessionFile || inventoryHasHolder(f.hub.Snapshot(), original.HolderID) {
					t.Fatal("L2 did not dispose exact child and reuse surviving shared host")
				}
				if fresh.TurnMark != original.TurnMark || len(f.reportsFrom(original.ReplyID)) != 0 {
					t.Fatal("replacement reset or settled the logical turn")
				}
				f.hub.mu.Lock()
				resume := f.hub.first[fresh.HolderID].resume
				admissions := len(f.hub.keys)
				f.hub.mu.Unlock()
				if resume != old.sessionFile || admissions != 3 || next.promptSnapshot().text != receipt.text {
					t.Fatalf("retry lost original file/prompt or admitted more than once: resume=%q admissions=%d", resume, admissions)
				}
				raw := piDegenerationCommand(t, next, map[string]any{"type": "test_degeneration_history"})
				var history struct{ History []string }
				if json.Unmarshal(raw, &history) != nil || len(history.History) != 2 || history.History[0] != "earlier-history" || history.History[1] != receipt.text || strings.Contains(string(raw), "runaway-private-sample") {
					t.Fatalf("retry context not restored to pre-attempt boundary: %s", raw)
				}
				if path == "second trip" {
					piDegenerationCommand(t, next, map[string]any{"type": "test_degeneration", "mode": "settle", "deltaKind": "text_delta"})
					wstestutil.Wait(t, "replacement retains one retry budget", func() (bool, string) {
						r := f.record(fresh.ReplyID)
						return r.LastTurn != nil && !r.TurnOpen && len(f.reportsFrom(original.ReplyID)) == 1, fmt.Sprintf("last=%+v", r.LastTurn)
					})
					if f.record(fresh.ReplyID).LastTurn.Result.Status != TurnFailed {
						t.Fatal("second trip did not fail")
					}
					assertPiDegenerationOutput(t, f.leadHarness, fresh.ReplyID, 2)
				} else {
					f.finish(fresh)
					wstestutil.Wait(t, "successful retry parent report", func() (bool, string) { return len(f.reportsFrom(original.ReplyID)) == 1, fmt.Sprintf("mail=%d", len(f.reportsFrom(original.ReplyID))) })
					if f.record(fresh.ReplyID).LastTurn.Result.Status != TurnDone || strings.Contains(f.reportsFrom(original.ReplyID)[0].env.Content, "degeneration") {
						t.Fatal("successful retry retained failed diagnostic")
					}
					assertPiDegenerationOutput(t, f.leadHarness, fresh.ReplyID, 1)
				}
			}
			f.hub.mu.Lock()
			stops := append([]string(nil), f.hub.degenerationStops...)
			drains := len(f.hub.degenerationDrains)
			admissions := len(f.hub.keys)
			f.hub.mu.Unlock()
			if len(stops) != 1 || stops[0] != original.HolderID || drains != 0 || admissions != 3 {
				t.Fatalf("unexpected holder actions: stops=%v drains=%d admissions=%d", stops, drains, admissions)
			}
			if !inventoryHasHolder(f.hub.Snapshot(), sibling.HolderID) || f.state(sibling.ReplyID).Status == "failed" {
				t.Fatal("sibling holder was killed by L2")
			}
			if path != "success" {
				mail := f.reportsFrom(original.ReplyID)[0]
				if len(mail.env.Content) > 1024 || !strings.Contains(mail.env.Content, "sample=") || mail.recipient != original.Parent.ReplyID {
					t.Fatal("missing bounded parent diagnostic")
				}
			}
		})
	}
}
