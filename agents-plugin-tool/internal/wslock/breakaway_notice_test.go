package wslock

import (
	"strings"
	"testing"
)

func TestBreakawayPayloadNotice(t *testing.T) {
	for _, exe := range []string{"bash", "bash.exe", "sh", "sh.exe", `C:\Program Files\Git\bin\bash.exe`, "C:/msys64/usr/bin/SH.EXE"} {
		t.Run(exe, func(t *testing.T) {
			got := BreakawayPayloadNotice("windows", true, []string{exe})
			for _, want := range []string{"job_breakaway enabled", "outside JobObject Empty() accounting", "CREATE_BREAKAWAY_FROM_JOB", "ws/exec.stop", "P-core affinity/EcoQoS", "job_breakaway: false", "direct exe:"} {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q: %s", want, got)
				}
			}
		})
	}
	for _, tc := range []struct {
		os      string
		enabled bool
		payload []string
	}{
		{"linux", true, []string{"bash"}}, {"windows", false, []string{"bash.exe"}}, {"windows", true, []string{"MSBuild.exe"}}, {"windows", true, nil},
	} {
		if got := BreakawayPayloadNotice(tc.os, tc.enabled, tc.payload); got != "" {
			t.Fatal(got)
		}
	}
}
