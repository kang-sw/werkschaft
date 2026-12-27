package holderhub

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// cutoverStopAuditLog collects the audit records of one targeted stop.
// The drain is synchronous, so no locking is needed.
type cutoverStopAuditLog struct {
	events []wsproctree.CutoverAuditEvent
}

func (l *cutoverStopAuditLog) add(ev wsproctree.CutoverAuditEvent) { l.events = append(l.events, ev) }

// requireOnly asserts exactly one complete record naming holder with the
// given signal and outcome, and that no token or argv reaches the line.
func (l *cutoverStopAuditLog) requireOnly(t *testing.T, record core.Record, signal, outcome string) {
	t.Helper()
	if len(l.events) != 1 {
		t.Fatalf("audit events = %+v, want exactly one", l.events)
	}
	line := wsproctree.FormatCutoverAuditEvent(l.events[0])
	if strings.Contains(line, record.Token) || strings.ContainsAny(line, "\r\n") {
		t.Fatalf("audit line leaks the holder token or spans lines: %q", line)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("audit line %q: %v", line, err)
	}
	for field, want := range map[string]any{
		"pid":            float64(record.PID),
		"image":          "ws-mcp",
		"birth":          record.StartedAt + "#1",
		"match_reason":   "targeted-holder",
		"cache_evidence": "holder-record:" + record.Kind,
		"signal":         signal,
		"outcome":        outcome,
		"action":         "cutover",
		"scope":          "cache-isolated",
	} {
		if got[field] != want {
			t.Errorf("audit %s = %v, want %v (line %s)", field, got[field], want, line)
		}
	}
	if ts, _ := got["ts"].(string); ts == "" {
		t.Errorf("audit line has no timestamp: %s", line)
	}
	for field := range got {
		if strings.Contains(field, "token") || strings.Contains(field, "cmd") || strings.Contains(field, "argv") {
			t.Errorf("audit line carries a forbidden field %q", field)
		}
	}
}

func TestCutoverStopAuditVerifiedTermination(t *testing.T) {
	refused := errors.New("synthetic termination refusal")
	for _, tc := range []struct {
		name    string
		err     error
		outcome string
	}{
		{"terminated", nil, "terminated"},
		{"error", refused, "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			holder := startHolderPreflightService(t, state, "c", "d", "core")
			spawnCutoverRunningOrphan(t, holder, holderPreflightDial(t, holder.svc))
			stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
			stubCutoverAckWait(t, 250*time.Millisecond)
			stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error {
				if tc.err != nil {
					return tc.err
				}
				return os.Remove(holder.recordPath)
			})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			log := &cutoverStopAuditLog{}
			err := StopPriorMinorHoldersForDeadOwner(WithCutoverAudit(ctx, "cutover", log.add), state, cutoverForceProof("d"))
			if tc.err == nil && err != nil {
				t.Fatalf("force fallback stop: %v", err)
			}
			if tc.err != nil {
				holderPreflightRequireError(t, err, tc.err.Error())
			}
			log.requireOnly(t, holder.record, "verified-terminate", tc.outcome)
		})
	}
}

// A guard refusal never reaches the termination seam and is audited as
// "nothing was signalled".
func TestCutoverStopAuditGuardRefusal(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	spawnCutoverRunningOrphan(t, holder, holderPreflightDial(t, holder.svc))
	// Dead at admission; reused by the time the fallback re-proves it.
	var queries atomic.Int32
	stubCutoverProcessExited(t, func(int) (bool, error) { return queries.Add(1) == 1, nil })
	stubCutoverAckWait(t, 250*time.Millisecond)
	terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	log := &cutoverStopAuditLog{}
	err := StopPriorMinorHoldersForDeadOwner(WithCutoverAudit(ctx, "cutover", log.add), state, cutoverForceProof("d"))
	holderPreflightRequireError(t, err, "verified termination refused")
	if got := terminated(); got != 0 {
		t.Fatalf("termination calls = %d after a guard refusal, want 0", got)
	}
	log.requireOnly(t, holder.record, "none", "refused")
}

func TestCutoverStopAuditIdleShutdown(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	log := &cutoverStopAuditLog{}
	if err := StopPriorMinorHolders(WithCutoverAudit(ctx, "cutover", log.add), state); err != nil {
		t.Fatalf("idle stop: %v", err)
	}
	log.requireOnly(t, holder.record, "rpc-shutdown", "shutdown")
}

func TestCutoverStopAuditShutdownError(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	client := holderPreflightDial(t, holder.svc)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	log := &cutoverStopAuditLog{}
	entry := core.Discovered{Name: filepath.Base(holder.recordPath), Record: holder.record, Authenticated: true}
	err := shutdownCutoverHolder(WithCutoverAudit(ctx, "cutover", log.add), client, filepath.Dir(holder.recordPath), "core", entry)
	holderPreflightRequireError(t, err, "shutdown failed")
	log.requireOnly(t, holder.record, "rpc-shutdown", "error")
}
