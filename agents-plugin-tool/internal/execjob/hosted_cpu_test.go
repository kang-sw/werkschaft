package execjob

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedCPUSpawnEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		lock       *LockSpec
		probe      *ProbeSpec
		origin     string
		want       bool
	}{
		{name: "shell", tool: "exec.shell", want: true},
		{name: "run", tool: "exec.run", want: true},
		{name: "agent", tool: "exec.run", origin: OriginAgent, want: true},
		{name: "user", tool: "exec.run", origin: OriginUser},
		{name: "locked", tool: "exec.locked", lock: &LockSpec{}},
		{name: "shell_with_lock", tool: "exec.shell", lock: &LockSpec{}},
		{name: "remote_run", tool: "exec.run", probe: &ProbeSpec{Profile: "builder", Project: "project"}},
		{name: "remote_shell", tool: "exec.shell", probe: &ProbeSpec{Profile: "builder", Project: "project", Shell: true}},
		{name: "probe_tool", tool: "exec.probe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			fx.h.opts.LockBinary = "/native/ws-mcp"
			fx.h.opts.LockRoot = t.TempDir()
			v, err := fx.launch(context.Background(), nil, HostedLaunch{Tool: tc.tool, Async: true, Lock: tc.lock, Probe: tc.probe, Origin: tc.origin})
			if err != nil {
				t.Fatal(err)
			}
			if got := fx.holders.spawnOf(v.HolderID).MonitorCPU; got != tc.want {
				t.Fatalf("holder monitor = %v, want %v", got, tc.want)
			}
			if v.ExecLockedAvailable {
				t.Fatal("monitoring must not require exec.locked eligibility")
			}
		})
	}
}

func TestHostedCPUHolderMetadataAndAtomicNotice(t *testing.T) {
	for _, source := range []string{"live", "exit"} {
		for _, available := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/locked_%v", source, available), func(t *testing.T) {
				fx := newHostedFixture(t, time.Hour)
				defer fx.h.Close()
				v, err := fx.launch(context.Background(), nil, HostedLaunch{Tool: "exec.shell", Async: true, Command: "first\nsecond", ExecLockedAvailable: available})
				if err != nil {
					t.Fatal(err)
				}
				advisory := cpubudget.Advisory{CPUTime: 23500 * time.Millisecond, Demoted: true}
				if source == "live" {
					fx.holders.emit(v.HolderID, wsholder.Event{Event: "cpu_advisory", CPUAdvisory: &advisory})
					// A replayed or stale advisory cannot overwrite the first latch.
					other := cpubudget.Advisory{CPUTime: 40 * time.Second}
					fx.holders.emit(v.HolderID, wsholder.Event{Event: "cpu_advisory", CPUAdvisory: &other})
				}
				fx.holders.out(v.HolderID, "stdout", "result\n")
				zero := 0
				fx.holders.emit(v.HolderID, wsholder.Event{Event: "exit", ExitCode: &zero, CPUAdvisory: &advisory})
				wstestutil.Wait(t, "one completion notice", func() (bool, string) { n := len(fx.sessions.noticeList()); return n == 1, fmt.Sprint(n) })
				got, err := fx.h.Get("lead", v.ID)
				if err != nil || got.CPUAdvisory != advisory || got.LockDomain != "" || got.LockNotice != "" {
					t.Fatalf("unlocked view=%+v err=%v", got, err)
				}
				text := fx.sessions.noticeList()[0].text
				if strings.Count(text, "cpu_advisory: ") != 1 || strings.Contains(text, "exec.locked") != available {
					t.Fatalf("notice eligibility or latch: %s", text)
				}
				if strings.Index(text, "cpu_advisory: ") > strings.Index(text, "command: ") || !strings.Contains(text, "command: first\nsecond\n") {
					t.Fatalf("metadata precedes intact command: %s", text)
				}
				for i := 0; i < 2; i++ {
					tailView, tail, err := fx.h.Tail("lead", v.ID, 4096)
					if err != nil || tailView.CPUAdvisory != advisory || string(tail.Data) != "result\n" {
						t.Fatalf("tail %d: %+v %+v %v", i, tailView, tail, err)
					}
				}
				wstestutil.Wait(t, "durable terminal metadata", func() (bool, string) {
					row, ok := fx.store.row(v.ID)
					return ok && row.Terminal() && row.CPUAdvisory == advisory, fmt.Sprintf("%+v", row)
				})
			})
		}
	}
}

func TestHostedCPUTextEligibilityAndDemotion(t *testing.T) {
	for _, demoted := range []bool{false, true} {
		for _, available := range []bool{false, true} {
			t.Run(fmt.Sprintf("demoted_%v/locked_%v", demoted, available), func(t *testing.T) {
				row := HostedJobRow{CPUAdvisory: cpubudget.Advisory{CPUTime: 25250 * time.Millisecond, Demoted: demoted}}
				text := row.CPUAdvisoryText(available)
				if !strings.Contains(text, "25.2") || strings.Contains(text, "exec.locked") != available {
					t.Fatalf("advisory=%q", text)
				}
				if row.CPUAdvisoryText(false) == (HostedJobRow{CPUAdvisory: cpubudget.Advisory{CPUTime: row.CPUAdvisory.CPUTime, Demoted: !demoted}}).CPUAdvisoryText(false) {
					t.Fatal("demotion outcome absent")
				}
			})
		}
	}
	if got := (HostedJobRow{}).CPUAdvisoryText(true); got != "" {
		t.Fatalf("no measurement: %q", got)
	}
}
