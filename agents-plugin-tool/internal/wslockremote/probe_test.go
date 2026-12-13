package wslockremote

import (
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

func TestProbeValidateStart(t *testing.T) {
	base := Control{Type: ControlStart, Mode: ModeProbe, Domain: uuid.NewString(), Project: "project", WorktreeKey: "key", RemoteRoot: t.TempDir(), Argv: []string{"status"}}
	for _, sec := range []int{0, 1, 3601, 604801, 9223372036} {
		s := base
		s.TimeoutSec = sec
		if err := ValidateStart(&s); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*Control){
		"sync":      func(s *Control) { s.Sync = []string{"src"} },
		"fetch":     func(s *Control) { s.Fetch = []string{"out"} },
		"sync-mode": func(s *Control) { s.SyncMode = SyncModeIncremental },
		"breakaway": func(s *Control) { s.JobBreakaway = true },
		"exclusive": func(s *Control) { s.Exclusive = true },
		"user":      func(s *Control) { s.Priority = wslock.PriorityUser },
		"negative":  func(s *Control) { s.TimeoutSec = -1 },
		"large":     func(s *Control) { s.TimeoutSec = 9223372037 },
		"payload":   func(s *Control) { s.Argv = nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := base
			change(&s)
			if err := ValidateStart(&s); err == nil {
				t.Fatal("invalid probe accepted")
			}
		})
	}
}

func TestProbeResultRoundTrip(t *testing.T) {
	accounting := ProbeResult{Outcome: wslock.OutcomeFenced, Code: 1, CircuitBreaker: CircuitBreakerCPUAccounting}
	if got, ok := ParseProbeResult([]byte(FormatProbeResult("accounting", accounting)), "accounting", 1); !ok || got != accounting {
		t.Fatalf("accounting failure telemetry: %+v %v", got, ok)
	}
	want := ProbeResult{Outcome: wslock.OutcomeFenced, Code: 1, CircuitBreaker: CircuitBreakerCPUBudget, CPUPercent: 173.4, WindowSec: 10, ElapsedMs: 10001}
	tail := []byte("payload without newline" + FormatProbeResult("probe-id", want) + "late payload\n")
	got, ok := ParseProbeResult(tail, "probe-id", 1)
	if !ok || got != want {
		t.Fatalf("%+v %v", got, ok)
	}
	for _, args := range []struct {
		id   string
		exit int
	}{{"", 1}, {"other", 1}, {"probe-id", 0}} {
		if _, ok := ParseProbeResult(tail, args.id, args.exit); ok {
			t.Fatal("invalid result accepted")
		}
	}
	if _, ok := ParseProbeResult(append(tail, []byte(FormatProbeResult("probe-id", ProbeResult{Outcome: "new-outcome", Code: 1}))...), "probe-id", 1); ok {
		t.Fatal("unknown outcome accepted")
	}

	blocked := ProbeResult{Outcome: wslock.OutcomeFail, Code: wslock.GuardBlockedExitCode, GuardReason: wslock.GuardReasonBlocked, GuardProcess: "render.exe"}
	if got, ok := ParseProbeResult([]byte(FormatProbeResult("guard-blocked", blocked)), "guard-blocked", wslock.GuardBlockedExitCode); !ok || got != blocked {
		t.Fatalf("guard blocked round trip = %+v %v", got, ok)
	}
	terminated := ProbeResult{Outcome: wslock.OutcomeFenced, Code: wslock.GuardTerminatedExitCode, GuardReason: wslock.GuardReasonTerminated, GuardProcess: "render.exe"}
	if got, ok := ParseProbeResult([]byte(FormatProbeResult("guard-term", terminated)), "guard-term", wslock.GuardTerminatedExitCode); !ok || got != terminated {
		t.Fatalf("guard terminated round trip = %+v %v", got, ok)
	}
}

func TestStartTimeoutModeBoundary(t *testing.T) {
	for _, mode := range []string{ModeProbe, ModeRun, ModeHold} {
		t.Run(mode, func(t *testing.T) {
			s := Control{Type: ControlStart, Mode: mode, Domain: uuid.NewString(), Project: "project", WorktreeKey: "key", RemoteRoot: t.TempDir(), Argv: []string{"status"}, TimeoutSec: 604801}
			err := ValidateStart(&s)
			if (err == nil) != (mode == ModeProbe) {
				t.Fatalf("mode %s: %v", mode, err)
			}
		})
	}
}
