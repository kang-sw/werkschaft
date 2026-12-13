package wsreview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// ledgerStateRepo seeds a repository on main and returns its root and seed commit.
func ledgerStateRepo(t *testing.T) (root, seed string) {
	t.Helper()
	root = t.TempDir()
	reviewTestInitRepoOnBranch(t, root, "main")
	return root, strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))
}

func ledgerStateMerge(t *testing.T, root, name string) string {
	t.Helper()
	return checkpointTestMergeBranch(t, root, "main", name, map[string][]byte{name + ".go": []byte("package p\n")})
}

func ledgerStateStamp(t *testing.T, root string, e Entry) {
	t.Helper()
	duplicate, err := StampChecked(context.Background(), wsgit.ExecRunner{}, root, e)
	if err != nil || duplicate {
		t.Fatalf("stamp %+v: duplicate=%v err=%v", e, duplicate, err)
	}
}

func ledgerStateRefuse(t *testing.T, root string, e Entry, shape string) {
	t.Helper()
	before := stampLockBytes(t, root)
	duplicate, err := StampChecked(context.Background(), wsgit.ExecRunner{}, root, e)
	if duplicate || err == nil || !strings.Contains(err.Error(), "review.stamp refused: "+shape+" (") || !strings.Contains(err.Error(), "nothing written") {
		t.Fatalf("stamp %+v: duplicate=%v err=%v, want refused %s", e, duplicate, err, shape)
	}
	if stampLockBytes(t, root) != before {
		t.Fatalf("refused stamp %+v changed the ledger", e)
	}
}

func ledgerStateAt(t *testing.T, root, tip string) LedgerState {
	t.Helper()
	st, err := ReadLedgerState(context.Background(), wsgit.ExecRunner{}, root, tip)
	if err != nil {
		t.Fatalf("ReadLedgerState: %v", err)
	}
	return st
}

func ledgerStateWrite(t *testing.T, root string, entries ...Entry) string {
	t.Helper()
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(formatEntry(e))
	}
	if err := os.MkdirAll(filepath.Dir(LedgerPath(root)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LedgerPath(root), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

type failingRecordRunner struct{ calls [][]string }

func (r *failingRecordRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string(nil), args...))
	return nil, fmt.Errorf("unexpected git %v", args)
}

func TestResolveLedgerStateLegacyMatchesParseFrontierWithoutGit(t *testing.T) {
	a, b, c, d := "abcdef0", "abcdef1", "abcdef2", "abcdef3"
	cases := map[string]string{
		"empty":            "",
		"banner only":      "# banner\n",
		"trailing block":   formatEntry(Entry{Base: a, Head: b, Verdict: VerdictPass}) + formatEntry(Entry{Base: b, Head: c, Verdict: VerdictBlock, Ref: "stem"}),
		"trailing routed":  formatEntry(Entry{Base: a, Head: b, Verdict: VerdictConcern, Ref: "stem"}) + formatEntry(Entry{Base: a, Head: b, Verdict: VerdictRouted, Ref: "stem"}),
		"bootstrap epoch":  formatEntry(Entry{Base: a, Head: b, Verdict: VerdictPass}) + formatEntry(Entry{Base: c, Head: c, Verdict: VerdictBootstrap, Ref: "debt-reset"}) + formatEntry(Entry{Base: c, Head: d, Verdict: VerdictPass}),
		"legacy path ref":  "abcdef0..abcdef1: pass -> /Users/x/cache/findings.md\n",
		"claims pre-reset": formatEntry(Entry{Base: a, Head: b, Verdict: VerdictClaimed}) + formatEntry(Entry{Base: b, Head: c, Verdict: VerdictPass, Ref: "fix:" + strings.Repeat("e", 40)}) + formatEntry(Entry{Base: d, Head: d, Verdict: VerdictBootstrap}),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &failingRecordRunner{}
			got, err := ResolveLedgerState(context.Background(), runner, t.TempDir(), content, "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			entry, found := ParseFrontier(content)
			want := LedgerState{EffectiveFrontier: entry, Found: found}
			if found {
				want.ClaimedHead = entry.Head
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("state = %+v, want %+v", got, want)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("claim-free ledger spent git: %v", runner.calls)
			}
		})
	}
}

func TestLedgerStateDisjointParallelClaimsTile(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	ledgerStateStamp(t, root, Entry{Base: a, Head: b, Verdict: VerdictPass})
	o1 := ledgerStateMerge(t, root, "o1")
	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed})
	o2 := ledgerStateMerge(t, root, "o2")
	ledgerStateStamp(t, root, Entry{Base: o1, Head: o2, Verdict: VerdictClaimed})
	// Re-stamping an identical claim (stall re-dispatch) is an idempotent duplicate.
	if duplicate, err := StampChecked(context.Background(), wsgit.ExecRunner{}, root, Entry{Base: o1, Head: o2, Verdict: VerdictClaimed}); !duplicate || err != nil {
		t.Fatalf("re-claim duplicate=%v err=%v", duplicate, err)
	}

	st := ledgerStateAt(t, root, "main")
	want := LedgerState{
		EffectiveFrontier: Entry{Base: a, Head: b, Verdict: VerdictPass},
		Found:             true,
		ClaimedHead:       o2,
		OpenClaims:        []Entry{{Base: b, Head: o1, Verdict: VerdictClaimed}, {Base: o1, Head: o2, Verdict: VerdictClaimed}},
	}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("state = %+v, want %+v", st, want)
	}
	// Claims are eligible only at tips containing their head.
	if st := ledgerStateAt(t, root, o1); st.ClaimedHead != o1 || len(st.OpenClaims) != 1 {
		t.Fatalf("state at o1 = %+v, want only the first claim", st)
	}
	ledgerStateRefuse(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed, Ref: "retry"}, "superseded")
	ledgerStateRefuse(t, root, Entry{Base: o2, Head: o2, Verdict: VerdictClaimed}, "invalid-range")
}

func TestLedgerStateOutOfOrderPassFoldsFrontier(t *testing.T) {
	for _, withFix := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "fix-witness"}[withFix], func(t *testing.T) {
			root, a := ledgerStateRepo(t)
			b := ledgerStateMerge(t, root, "b")
			ledgerStateStamp(t, root, Entry{Base: a, Head: b, Verdict: VerdictPass})
			o1 := ledgerStateMerge(t, root, "o1")
			ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed})
			o2 := ledgerStateMerge(t, root, "o2")
			ledgerStateStamp(t, root, Entry{Base: o1, Head: o2, Verdict: VerdictClaimed})

			ledgerStateStamp(t, root, Entry{Base: o1, Head: o2, Verdict: VerdictPass})
			st := ledgerStateAt(t, root, "main")
			if st.EffectiveFrontier.Head != b || st.ClaimedHead != o2 || !reflect.DeepEqual(st.OpenClaims, []Entry{{Base: b, Head: o1, Verdict: VerdictClaimed}}) {
				t.Fatalf("after out-of-order pass: %+v", st)
			}

			prefix := Entry{Base: b, Head: o1, Verdict: VerdictPass}
			var m string
			if withFix {
				m = ledgerStateMerge(t, root, "repair")
				prefix.Ref = "fix:" + m
			}
			ledgerStateStamp(t, root, prefix)
			st = ledgerStateAt(t, root, "main")
			if !st.Found || st.EffectiveFrontier != (Entry{Base: o1, Head: o2, Verdict: VerdictPass}) || st.ClaimedHead != o2 || len(st.OpenClaims) != 0 {
				t.Fatalf("after prefix pass: %+v", st)
			}
			if !withFix {
				if len(st.PendingFixHeads) != 0 {
					t.Fatalf("pending = %v", st.PendingFixHeads)
				}
				return
			}
			if !reflect.DeepEqual(st.PendingFixHeads, []string{m}) {
				t.Fatalf("pending = %v, want [%s]", st.PendingFixHeads, m)
			}
			ledgerStateStamp(t, root, Entry{Base: o2, Head: m, Verdict: VerdictPass})
			st = ledgerStateAt(t, root, "main")
			if st.EffectiveFrontier.Head != m || len(st.PendingFixHeads) != 0 {
				t.Fatalf("after pass reaching M: %+v", st)
			}
		})
	}
}

func TestLedgerStateFixWitnessEligibility(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	o1 := ledgerStateMerge(t, root, "o1")
	m := ledgerStateMerge(t, root, "repair")
	content := ledgerStateWrite(t, root,
		Entry{Base: a, Head: b, Verdict: VerdictPass},
		Entry{Base: b, Head: o1, Verdict: VerdictPass, Ref: "fix:" + m},
	)
	resolve := func(tip string) LedgerState {
		t.Helper()
		st, err := ResolveLedgerState(context.Background(), wsgit.ExecRunner{}, root, content, tip)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := resolve(o1); st.EffectiveFrontier.Head != b || len(st.PendingFixHeads) != 0 {
		t.Fatalf("tip before M: %+v, want frontier %s", st, b)
	}
	if st := resolve(m); st.EffectiveFrontier.Head != o1 || !reflect.DeepEqual(st.PendingFixHeads, []string{m}) {
		t.Fatalf("tip at M: %+v, want frontier %s pending [%s]", st, o1, m)
	}
}

func TestLedgerStateBlockClosesClaim(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	ledgerStateStamp(t, root, Entry{Base: a, Head: b, Verdict: VerdictPass})
	o1 := ledgerStateMerge(t, root, "o1")
	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed})
	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictBlock, Ref: "261214-bug-example"})

	st := ledgerStateAt(t, root, "main")
	if st.EffectiveFrontier.Head != b || st.ClaimedHead != o1 || len(st.OpenClaims) != 0 {
		t.Fatalf("blocked state = %+v, want frontier %s, claimed head %s, no open claims", st, b, o1)
	}
	// A blocked slice is never re-claimed: the claimed head already covers it.
	ledgerStateRefuse(t, root, Entry{Base: a, Head: o1, Verdict: VerdictClaimed}, "superseded")
}

func TestLedgerStateBootstrapDropsEarlierClaims(t *testing.T) {
	root, a := ledgerStateRepo(t)
	b := ledgerStateMerge(t, root, "b")
	ledgerStateStamp(t, root, Entry{Base: a, Head: b, Verdict: VerdictPass})
	o1 := ledgerStateMerge(t, root, "o1")
	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed})
	o2 := ledgerStateMerge(t, root, "o2")
	reset := Entry{Base: b, Head: o2, Verdict: VerdictBootstrap, Ref: "debt-reset"}
	ledgerStateStamp(t, root, reset)

	content := stampLockBytes(t, root)
	counter := &countingGitRunner{inner: wsgit.ExecRunner{}}
	st, err := ResolveLedgerState(context.Background(), counter, root, content, "main")
	if err != nil {
		t.Fatal(err)
	}
	if want := (LedgerState{EffectiveFrontier: reset, Found: true, ClaimedHead: o2}); !reflect.DeepEqual(st, want) {
		t.Fatalf("state = %+v, want %+v", st, want)
	}
	if len(counter.calls) != 0 {
		t.Fatalf("reset epoch spent git: %v", counter.calls)
	}
}

// TestLedgerStateOutOfOrderPassNeverSeeds pins (2885): without a seed, the
// origin is the first eligible entry's base, so a pass above an open claim
// cannot establish the frontier.
func TestLedgerStateOutOfOrderPassNeverSeeds(t *testing.T) {
	root, b := ledgerStateRepo(t)
	o1 := ledgerStateMerge(t, root, "o1")
	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictClaimed})
	o2 := ledgerStateMerge(t, root, "o2")
	ledgerStateStamp(t, root, Entry{Base: o1, Head: o2, Verdict: VerdictPass})

	st := ledgerStateAt(t, root, "main")
	if st.Found || st.EffectiveFrontier != (Entry{}) || st.ClaimedHead != o2 || !reflect.DeepEqual(st.OpenClaims, []Entry{{Base: b, Head: o1, Verdict: VerdictClaimed}}) {
		t.Fatalf("state = %+v, want no frontier, claimed head %s, one open claim", st, o2)
	}
	if status := statusOf(t, root); status.State != CheckpointMissing {
		t.Fatalf("status = %+v, want missing without a folded frontier", status)
	}

	ledgerStateStamp(t, root, Entry{Base: b, Head: o1, Verdict: VerdictPass})
	st = ledgerStateAt(t, root, "main")
	if !st.Found || st.EffectiveFrontier.Head != o2 || len(st.OpenClaims) != 0 {
		t.Fatalf("state = %+v, want frontier %s", st, o2)
	}
}

func TestLedgerStateRewrittenHistoryKeepsLastClearingLine(t *testing.T) {
	root, a := ledgerStateRepo(t)
	ghost := strings.Repeat("ab", 20)
	content := ledgerStateWrite(t, root,
		Entry{Base: a, Head: ghost, Verdict: VerdictClaimed},
		Entry{Base: a, Head: ghost, Verdict: VerdictPass},
	)
	st, err := ResolveLedgerState(context.Background(), wsgit.ExecRunner{}, root, content, "main")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Found || st.EffectiveFrontier.Head != ghost || len(st.OpenClaims) != 0 {
		t.Fatalf("state = %+v, want the last clearing line as a diverged frontier", st)
	}
	if _, err := ResolveLedgerState(context.Background(), wsgit.ExecRunner{}, root, content, "no-such-tip"); err == nil {
		t.Fatal("unresolvable tip accepted")
	}
}

// TestLedgerStateSubprocessCountIsBounded: a long claimed/pass suffix resolves
// from one commit-graph read, not one ancestry subprocess per entry pair.
func TestLedgerStateSubprocessCountIsBounded(t *testing.T) {
	root, a := ledgerStateRepo(t)
	entries := []Entry{{Base: a, Head: a, Verdict: VerdictBootstrap}}
	var passes []Entry
	prev := a
	for i := 0; i < 22; i++ {
		head := ledgerStateMerge(t, root, fmt.Sprintf("o%02d", i))
		entries = append(entries, Entry{Base: prev, Head: head, Verdict: VerdictClaimed})
		passes = append(passes, Entry{Base: prev, Head: head, Verdict: VerdictPass})
		prev = head
	}
	// Passes land in reverse (worst case for the fixed point).
	for i := len(passes) - 1; i >= 0; i-- {
		entries = append(entries, passes[i])
	}
	content := ledgerStateWrite(t, root, entries...)

	counter := &countingGitRunner{inner: wsgit.ExecRunner{}}
	st, err := ResolveLedgerState(context.Background(), counter, root, content, "main")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Found || st.EffectiveFrontier != passes[len(passes)-1] || st.ClaimedHead != prev || len(st.OpenClaims) != 0 {
		t.Fatalf("state = %+v, want frontier %s", st, prev)
	}
	if len(counter.calls) > 3 {
		t.Fatalf("resolve spent %d git subprocesses for %d entries, want <= 3 (tip, lower bound, graph): %v", len(counter.calls), len(entries), counter.calls)
	}

	next := ledgerStateMerge(t, root, "next")
	counter.calls = nil
	if duplicate, err := StampChecked(context.Background(), counter, root, Entry{Base: prev, Head: next, Verdict: VerdictClaimed}); duplicate || err != nil {
		t.Fatalf("claim: duplicate=%v err=%v", duplicate, err)
	}
	if len(counter.calls) > 3 {
		t.Fatalf("stamp check spent %d git subprocesses, want <= 3: %v", len(counter.calls), counter.calls)
	}
}

type foldErrorRunner struct {
	inner wsgit.Runner
	err   error
}

func (r foldErrorRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) > 0 && (args[0] == "rev-list" || args[0] == "merge-base") {
		return nil, r.err
	}
	return r.inner.RunGit(ctx, root, args...)
}

func TestResolveLedgerStateErrorFallsBackToConservativePrefix(t *testing.T) {
	root, b := ledgerStateRepo(t)
	o1 := ledgerStateMerge(t, root, "o1")
	o2 := ledgerStateMerge(t, root, "o2")

	boot := Entry{Base: b, Head: b, Verdict: VerdictBootstrap}
	outOfOrder := ledgerStateWrite(t, root,
		boot,
		Entry{Base: b, Head: o1, Verdict: VerdictClaimed},
		Entry{Base: o1, Head: o2, Verdict: VerdictPass},
	)
	reviewTestRunGit(t, root, "add", "ai-docs/.review-ledger.md")
	reviewTestRunGit(t, root, "commit", "-m", "out-of-order ledger")
	tip := strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))

	wantSeed := LedgerState{EffectiveFrontier: boot, Found: true, ClaimedHead: b}
	sentinel := errors.New("git inspection failed")

	for _, tc := range []struct {
		name   string
		runner wsgit.Runner
	}{
		{"tip-failure", &failingRecordRunner{}},
		{"oracle-failure", foldErrorRunner{inner: wsgit.ExecRunner{}, err: sentinel}},
	} {
		t.Run("with-bootstrap/"+tc.name, func(t *testing.T) {
			got, err := ResolveLedgerState(context.Background(), tc.runner, root, outOfOrder, "main")
			if err == nil {
				t.Fatal("expected error on git inspection failure")
			}
			if !reflect.DeepEqual(got, wantSeed) {
				t.Fatalf("state = %+v, want conservative prefix seed %+v", got, wantSeed)
			}
		})
		t.Run("no-prefix/"+tc.name, func(t *testing.T) {
			noPrefix := formatEntry(Entry{Base: b, Head: o1, Verdict: VerdictClaimed}) +
				formatEntry(Entry{Base: o1, Head: o2, Verdict: VerdictPass})
			got, err := ResolveLedgerState(context.Background(), tc.runner, root, noPrefix, "main")
			if err == nil {
				t.Fatal("expected error on git inspection failure")
			}
			if !reflect.DeepEqual(got, LedgerState{}) {
				t.Fatalf("state = %+v, want empty conservative state", got)
			}
		})
	}

	// Fail-open status callers receive the conservative prefix seed rather than O2.
	st := CheckpointStatusAtCommit(context.Background(), foldErrorRunner{inner: wsgit.ExecRunner{}, err: sentinel}, root, "main", tip, ResolveCheckpointPolicy(root, nil))
	if st.State != CheckpointOK || st.Frontier.Head != b || st.ClaimedHead != "" || st.OpenClaimCount != 0 {
		t.Fatalf("checkpoint status = %+v, want conservative prefix head %s", st, b)
	}
}
