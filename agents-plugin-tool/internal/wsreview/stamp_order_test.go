package wsreview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseEntriesAndValidateEntry(t *testing.T) {
	entries := []Entry{{Base: "abcdef0", Head: "abcdef1", Verdict: "pass"}, {Base: "abcdef0", Head: "abcdef2", Verdict: "block", Ref: "ticket"}}
	content := "# banner\nmalformed\n" + formatEntry(entries[0]) + formatEntry(entries[1])
	if got := ParseEntries(content); !reflect.DeepEqual(got, entries) {
		t.Fatalf("entries=%+v", got)
	}
	for _, e := range entries {
		if err := ValidateEntry(e); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []Entry{{Base: "bad", Head: "abcdef1", Verdict: "pass"}, {Base: "abcdef0", Head: "abcdef1", Verdict: "block"}, {Base: "abcdef0", Head: "abcdef1", Verdict: "pass", Ref: "two words"}} {
		if err := ValidateEntry(e); err == nil {
			t.Fatalf("accepted %+v", e)
		}
	}
}

type stampInspectionFailureRunner struct{}

func (stampInspectionFailureRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "rev-parse" {
		return []byte(strings.Repeat("a", 40)), nil
	}
	return nil, fmt.Errorf("inspection failed")
}

func TestCheckStampOrderInspectionFailureAndDuplicate(t *testing.T) {
	root := t.TempDir()
	e := Entry{Base: "abcdef0", Head: "abcdef1", Verdict: "pass"}
	if duplicate, err := CheckStampOrder(context.Background(), stampInspectionFailureRunner{}, root, e); duplicate || err == nil || !strings.Contains(err.Error(), "unresolvable object") {
		t.Fatalf("duplicate=%v err=%v", duplicate, err)
	}
	if err := os.MkdirAll(filepath.Dir(LedgerPath(root)), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LedgerPath(root), []byte(formatEntry(e)+formatEntry(Entry{Base: "abcdef1", Head: "abcdef2", Verdict: "block", Ref: "ticket"})), 0644); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := CheckStampOrder(context.Background(), stampInspectionFailureRunner{}, root, e); !duplicate || err != nil {
		t.Fatalf("duplicate=%v err=%v", duplicate, err)
	}
}

func TestCheckStampOrderFixWitnessAndGaps(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	ledgerStateStamp(t, root, Entry{Base: a, Head: b, Verdict: VerdictPass})
	reviewTestRunGit(t, root, "checkout", "-b", "side", a)
	side := checkpointTestCommit(t, root, "side")
	reviewTestRunGit(t, root, "checkout", "main")
	d1 := ledgerStateMerge(t, root, "d1")
	d2 := ledgerStateMerge(t, root, "d2")

	// Unclaimed gap: nothing claims b..d1.
	ledgerStateRefuse(t, root, Entry{Base: d1, Head: d2, Verdict: VerdictPass}, "gap")
	// A fix witness must contain the slice head and sit on the track.
	ledgerStateRefuse(t, root, Entry{Base: b, Head: d1, Verdict: VerdictPass, Ref: "fix:" + b}, "fix-witness-order")
	ledgerStateRefuse(t, root, Entry{Base: b, Head: d1, Verdict: VerdictPass, Ref: "fix:" + side}, "off-track")
	ledgerStateRefuse(t, root, Entry{Base: b, Head: d1, Verdict: VerdictPass, Ref: "fix:" + strings.Repeat("e", 40)}, "unresolvable object")
	// Claims: off-track head and a base that is not an ancestor of head.
	ledgerStateRefuse(t, root, Entry{Base: a, Head: side, Verdict: VerdictClaimed}, "off-track")
	ledgerStateRefuse(t, root, Entry{Base: side, Head: d1, Verdict: VerdictClaimed}, "invalid-range")
	// A claim must start at or below the claimed cursor.
	ledgerStateRefuse(t, root, Entry{Base: d1, Head: d2, Verdict: VerdictClaimed}, "gap")
	ledgerStateStamp(t, root, Entry{Base: b, Head: d1, Verdict: VerdictClaimed})
	// A clearing slice may start inside the claimed range.
	ledgerStateStamp(t, root, Entry{Base: d1, Head: d2, Verdict: VerdictPass, Ref: "fix:" + d2})
	// An existing eligible clearing entry covering the range supersedes it.
	ledgerStateRefuse(t, root, Entry{Base: d1, Head: d2, Verdict: VerdictConcern}, "superseded")
	if st := ledgerStateAt(t, root, "main"); st.EffectiveFrontier.Head != b || st.ClaimedHead != d2 {
		t.Fatalf("state = %+v", st)
	}
}

func TestCheckStampOrderDuplicateOnlyWithinEpoch(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	old := Entry{Base: a, Head: b, Verdict: VerdictPass}
	ledgerStateStamp(t, root, old)
	c := ledgerStateMerge(t, root, "c")
	ledgerStateStamp(t, root, Entry{Base: b, Head: c, Verdict: VerdictBootstrap, Ref: "debt-reset"})
	// The pre-reset line is no longer an idempotent duplicate: it is checked,
	// and the reset frontier supersedes it.
	ledgerStateRefuse(t, root, old, "superseded")
}
