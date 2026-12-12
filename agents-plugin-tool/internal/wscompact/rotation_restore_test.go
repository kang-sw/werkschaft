package wscompact

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRingDialogExcludesPriorRecoveryMessages(t *testing.T) {
	restore := "  <ws-restore cause=\"compaction\">old scaffolding 261001-feat-stale</ws-restore>"
	records := []wslive.RingRecord{
		{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "real earlier request"}},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: restore}},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingCompact}},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: restore + "\nreal latest request"}},
		{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "<ws-restore>truncated scaffolding"}},
	}
	for name, build := range map[string]func([]wslive.RingRecord, string, ...string) RingDialogResult{
		"rolling":  BuildRingDialog,
		"post_cut": BuildPostCutRingDialog,
	} {
		t.Run(name, func(t *testing.T) {
			got := build(records, "")
			if strings.Contains(got.Dialog, "scaffolding") || strings.Contains(got.Dialog, "ws-restore") || got.Ticket != "" {
				t.Fatalf("prior recovery leaked into checkpoint: %+v", got)
			}
			if !strings.Contains(got.Dialog, "real latest request") {
				t.Fatalf("real input following recovery was lost: %s", got.Dialog)
			}
			if name == "rolling" && !strings.Contains(got.Dialog, "real earlier request") {
				t.Fatalf("earlier real input was lost: %s", got.Dialog)
			}
		})
	}
	if !HasPostCutDelta(records) {
		t.Fatal("real latest request must count as delta")
	}
	if HasPostCutDelta([]wslive.RingRecord{{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: restore}}}) {
		t.Fatal("recovery scaffolding alone must not count as delta")
	}
}
