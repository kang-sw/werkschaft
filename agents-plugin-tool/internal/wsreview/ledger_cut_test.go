package wsreview

import (
	"container/list"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// lowerGraphCap shrinks the commit-graph read so a small fixture exercises the
// truncated (out-of-graph) path that a >20000-commit epoch hits in production.
func lowerGraphCap(t *testing.T, n int) {
	t.Helper()
	prev := ancestryGraphCap
	ancestryGraphCap = n
	t.Cleanup(func() { ancestryGraphCap = prev })
}

func countVerb(calls [][]string, verb string) int {
	n := 0
	for _, c := range calls {
		if len(c) > 0 && c[0] == verb {
			n++
		}
	}
	return n
}

// graphLowerBound returns the ^<lower> argument of the last rev-list graph
// read: the fold that produced the result (a refused settled cut is attempted
// first, then the full fold reads its own graph).
func graphLowerBound(calls [][]string) string {
	lower := ""
	for _, c := range calls {
		if len(c) == 0 || c[0] != "rev-list" {
			continue
		}
		for _, a := range c {
			if len(a) > 1 && a[0] == '^' {
				lower = a[1:]
			}
		}
	}
	return lower
}

// closedClaimHistory builds a bootstrap followed by n closed sweeps
// (claimed X..H, then pass X..H; every third sweep closes as pass -> fix:M with
// M merged after H and discharged by the next sweep). It returns the entries and
// the last settled head.
func closedClaimHistory(t *testing.T, root, boot string, n int) ([]Entry, string) {
	t.Helper()
	entries := []Entry{{Base: boot, Head: boot, Verdict: VerdictBootstrap}}
	prev := boot
	for i := 0; i < n; i++ {
		head := ledgerStateMerge(t, root, fmt.Sprintf("s%02d", i))
		entries = append(entries, Entry{Base: prev, Head: head, Verdict: VerdictClaimed})
		pass := Entry{Base: prev, Head: head, Verdict: VerdictPass}
		if i%3 == 1 && i != n-1 {
			pass.Ref = "fix:" + ledgerStateMerge(t, root, fmt.Sprintf("fix%02d", i))
		}
		entries = append(entries, pass)
		prev = head
	}
	return entries, prev
}

// TestLedgerStateClosedClaimsDoNotPinGraphLowerBound measures the per-call Git
// cost of a long claim-bearing epoch (performance.md rule 7). Historical closed
// sweeps must not pin the commit-graph lower bound to the epoch's first claim:
// once one call has verified the settled prefix, later calls read only the
// graph above the latest settled head and spend no per-entry subprocesses,
// however many closed claims precede it.
func TestLedgerStateClosedClaimsDoNotPinGraphLowerBound(t *testing.T) {
	const sweeps = 12
	lowerGraphCap(t, 8)
	root, boot := ledgerStateRepo(t)
	entries, settled := closedClaimHistory(t, root, boot, sweeps)
	lastPass := entries[len(entries)-1]

	cold := &countingGitRunner{inner: wsgit.ExecRunner{}}
	st, err := ResolveLedgerState(context.Background(), cold, root, ledgerStateWrite(t, root, entries...), "main")
	if err != nil {
		t.Fatal(err)
	}
	if want := (LedgerState{EffectiveFrontier: lastPass, Found: true, ClaimedHead: settled}); !reflect.DeepEqual(st, want) {
		t.Fatalf("settled state = %+v, want %+v", st, want)
	}
	t.Logf("first call over %d closed sweeps: %d git subprocesses (%d merge-base), graph lower bound %s",
		sweeps, len(cold.calls), countVerb(cold.calls, "merge-base"), graphLowerBound(cold.calls))

	// A new sweep claims past the settled head.
	next := ledgerStateMerge(t, root, "next")
	open := Entry{Base: settled, Head: next, Verdict: VerdictClaimed}
	content := ledgerStateWrite(t, root, append(slices.Clone(entries), open)...)

	warm := &countingGitRunner{inner: wsgit.ExecRunner{}}
	st, err = ResolveLedgerState(context.Background(), warm, root, content, "main")
	if err != nil {
		t.Fatal(err)
	}
	want := LedgerState{EffectiveFrontier: lastPass, Found: true, ClaimedHead: next, OpenClaims: []Entry{open}}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("state = %+v, want %+v", st, want)
	}
	t.Logf("next call: %d git subprocesses (%d merge-base), graph lower bound %s",
		len(warm.calls), countVerb(warm.calls, "merge-base"), graphLowerBound(warm.calls))
	if got := graphLowerBound(warm.calls); got != settled {
		t.Errorf("graph lower bound = %s, want the latest settled head %s (closed claims pinned it): %v", got, settled, warm.calls)
	}
	if len(warm.calls) > 3 || countVerb(warm.calls, "merge-base") != 0 {
		t.Errorf("resolve spent %d git subprocesses (%d merge-base) for %d closed sweeps, want <= 3 and no per-entry checks: %v",
			len(warm.calls), countVerb(warm.calls, "merge-base"), sweeps, warm.calls)
	}

	// The stamp writer's order check (held under the ledger lock) is bounded too.
	stamp := &countingGitRunner{inner: wsgit.ExecRunner{}}
	if duplicate, err := StampChecked(context.Background(), stamp, root, Entry{Base: settled, Head: next, Verdict: VerdictPass}); duplicate || err != nil {
		t.Fatalf("pass: duplicate=%v err=%v", duplicate, err)
	}
	t.Logf("review.stamp order check: %d git subprocesses (%d merge-base)", len(stamp.calls), countVerb(stamp.calls, "merge-base"))
	if len(stamp.calls) > 3 || countVerb(stamp.calls, "merge-base") != 0 {
		t.Errorf("stamp check spent %d git subprocesses (%d merge-base), want <= 3: %v", len(stamp.calls), countVerb(stamp.calls, "merge-base"), stamp.calls)
	}
}

type foldView struct {
	state             LedgerState
	frontier, claimed string
	err               string
}

func foldViewOf(t *testing.T, runner wsgit.Runner, root, content, tip string) foldView {
	t.Helper()
	fold, err := resolveLedgerFold(context.Background(), runner, root, content, tip)
	v := foldView{state: fold.state, frontier: fold.frontier, claimed: fold.claimed}
	if err != nil {
		v.err = err.Error()
	}
	return v
}

func formatEntries(entries []Entry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(formatEntry(e))
	}
	return b.String()
}

// settledCutScenario is one epoch exercising out-of-order passes, a fix
// witness, a blocked claim, a re-sweep over the blocked slice and an open
// claim, over commits a < o1 < ... < o8 on main (m3 lands between o3 and o4).
func settledCutScenario(t *testing.T) (root string, entries []Entry, c map[string]string) {
	t.Helper()
	root, a := ledgerStateRepo(t)
	c = map[string]string{"a": a}
	for _, name := range []string{"o1", "o2", "o3", "m3", "o4", "o5", "o6", "o7", "o8"} {
		c[name] = ledgerStateMerge(t, root, name)
	}
	e := func(base, head, verdict, ref string) Entry {
		return Entry{Base: c[base], Head: c[head], Verdict: verdict, Ref: ref}
	}
	entries = []Entry{
		e("a", "a", VerdictBootstrap, ""),
		e("a", "o1", VerdictClaimed, ""),
		e("o1", "o2", VerdictClaimed, ""),
		e("o1", "o2", VerdictPass, ""), // out of order: needs a second pass
		e("a", "o1", VerdictPass, ""),
		e("o2", "o3", VerdictClaimed, ""),
		e("o2", "o3", VerdictPass, "fix:"+c["m3"]),
		e("o3", "o4", VerdictClaimed, ""),
		e("o3", "o4", VerdictPass, ""), // discharges m3: settled at o4
		e("o4", "o5", VerdictClaimed, ""),
		e("o4", "o5", VerdictBlock, "261214-bug-example"),
		e("o5", "o6", VerdictClaimed, ""),
		e("o4", "o6", VerdictPass, ""), // re-sweep over the blocked slice
		e("o6", "o7", VerdictClaimed, ""),
		e("o6", "o7", VerdictConcern, "findings.md"),
		e("o7", "o8", VerdictClaimed, ""),
	}
	return root, entries, c
}

// TestLedgerStateSettledCutIsResultNeutral pins the settled-cut memo as a pure
// optimization: for every cut the memo can hold (primed from each ledger
// prefix) and at tips before, inside and past the cut, resolving with the cut
// equals the full fold, including variants the cut must refuse (a later pass
// starting below the cut, a tip that does not contain the cut head).
func TestLedgerStateSettledCutIsResultNeutral(t *testing.T) {
	root, entries, c := settledCutScenario(t)
	below := Entry{Base: c["a"], Head: c["o7"], Verdict: VerdictPass, Ref: "re-review"}
	variants := map[string][]Entry{
		"scenario":   entries,
		"base-below": append(slices.Clone(entries), below),
	}
	runner := wsgit.ExecRunner{}
	usedCut := false
	for name, ledger := range variants {
		full := formatEntries(ledger)
		for p := 1; p <= len(ledger); p++ {
			if v := ledger[p-1].Verdict; p > 1 && v != VerdictPass && v != VerdictConcern {
				continue // primes the same cut as the previous clearing prefix
			}
			for _, tip := range []string{"main", c["o5"], c["o3"]} {
				settledCuts.forget(root)
				_ = foldViewOf(t, runner, root, formatEntries(ledger[:p]), "main")
				cut, primed := settledCuts.lookup(root, ledgerEpoch(ledger))
				counter := &countingGitRunner{inner: runner}
				warm := foldViewOf(t, counter, root, full, tip)
				settledCuts.forget(root)
				cold := foldViewOf(t, runner, root, full, tip)
				if !reflect.DeepEqual(warm, cold) {
					t.Fatalf("%s prefix %d tip %s: with cut %+v (primed %v)\n got %+v\nwant %+v", name, p, tip, cut, primed, warm, cold)
				}
				if primed && countVerb(counter.calls, "rev-list") == 1 && graphLowerBound(counter.calls) == cut.head {
					usedCut = true
				}
			}
		}
	}
	if !usedCut {
		t.Fatal("no resolve took the settled-cut path; the differential is vacuous")
	}

	// Through the m3 witness the scenario settles at o4; the whole scenario
	// settles at o7 once the re-sweep closes the blocked slice. A pass starting
	// below the cut must fall back to the full fold.
	for _, want := range []struct {
		n    int
		head string
	}{{9, c["o4"]}, {15, c["o7"]}} {
		settledCuts.forget(root)
		_ = foldViewOf(t, runner, root, formatEntries(entries[:want.n]), "main")
		if cut, ok := settledCuts.lookup(root, ledgerEpoch(entries)); !ok || cut.head != want.head || cut.n != want.n {
			t.Fatalf("settled cut = %+v (ok %v), want n %d head %s", cut, ok, want.n, want.head)
		}
	}
	cut, _ := settledCuts.lookup(root, ledgerEpoch(entries))
	counter := &countingGitRunner{inner: runner}
	_ = foldViewOf(t, counter, root, formatEntries(variants["base-below"]), "main")
	if got := graphLowerBound(counter.calls); got == cut.head {
		t.Fatalf("pass based below the cut resolved from the cut (lower bound %s)", got)
	}
}

// TestCheckStampOrderSettledCutIsResultNeutral: stamp order verdicts match the
// full fold when the fold starts from a settled cut (fold.clearing then omits
// the settled history).
func TestCheckStampOrderSettledCutIsResultNeutral(t *testing.T) {
	root, entries, c := settledCutScenario(t)
	content := ledgerStateWrite(t, root, entries...)
	runner := wsgit.ExecRunner{}
	check := func(e Entry) string {
		dup, err := CheckStampOrder(context.Background(), runner, root, e)
		return fmt.Sprintf("dup=%v err=%v", dup, err)
	}
	names := []string{"a", "o2", "o4", "o5", "o6", "o7", "o8"}
	for i, bn := range names {
		for _, hn := range names[i+1:] {
			for _, probe := range []Entry{
				{Base: c[bn], Head: c[hn], Verdict: VerdictClaimed, Ref: "probe"},
				{Base: c[bn], Head: c[hn], Verdict: VerdictPass, Ref: "probe"},
			} {
				settledCuts.forget(root)
				_ = foldViewOf(t, runner, root, content, "HEAD")
				if _, ok := settledCuts.lookup(root, ledgerEpoch(entries)); !ok {
					t.Fatal("scenario did not prime a settled cut")
				}
				warm := check(probe)
				settledCuts.forget(root)
				if cold := check(probe); warm != cold {
					t.Fatalf("%s %s..%s: with cut %s, full fold %s", probe.Verdict, bn, hn, warm, cold)
				}
			}
		}
	}
}

func TestSettledCutCacheIsBounded(t *testing.T) {
	cache := &settledCutCache{lru: list.New(), roots: map[string]*list.Element{}}
	epoch := make([]Entry, 12)
	for i := range epoch {
		epoch[i] = Entry{Base: fmt.Sprintf("%040x", i), Head: fmt.Sprintf("%040x", i+1), Verdict: VerdictPass}
	}
	cutAt := func(entries []Entry, n int) settledCut {
		return settledCut{n: n, digest: epochDigest(entries[:n]), head: entries[n-1].Head, front: entries[n-1]}
	}

	// A longer cut of the same epoch replaces its prefix cuts.
	for n := 1; n <= len(epoch); n++ {
		cache.store("r", epoch, cutAt(epoch, n))
	}
	if cuts := cache.roots["r"].Value.(*settledCutRoot).cuts; len(cuts) != 1 || cuts[0].n != len(epoch) {
		t.Fatalf("cuts = %+v, want only the longest", cuts)
	}
	if got, ok := cache.lookup("r", epoch[:5]); ok {
		t.Fatalf("lookup of a shorter epoch returned %+v", got)
	}
	// Distinct epochs share a root up to settledCutsPerRoot.
	for k := 0; k < settledCutsPerRoot+3; k++ {
		other := slices.Clone(epoch)
		other[0].Ref = fmt.Sprintf("epoch-%d", k)
		cache.store("r", other, cutAt(other, 3))
	}
	if cuts := cache.roots["r"].Value.(*settledCutRoot).cuts; len(cuts) != settledCutsPerRoot {
		t.Fatalf("root holds %d cuts, want %d", len(cuts), settledCutsPerRoot)
	}
	for i := 0; i < settledCutRoots+5; i++ {
		cache.store(fmt.Sprintf("root-%d", i), epoch, cutAt(epoch, 2))
	}
	if cache.lru.Len() != settledCutRoots || len(cache.roots) != settledCutRoots {
		t.Fatalf("cache holds %d/%d roots, want %d", cache.lru.Len(), len(cache.roots), settledCutRoots)
	}
	if _, ok := cache.lookup("root-0", epoch); ok {
		t.Fatal("least recently used root was not evicted")
	}
	if got, ok := cache.lookup(fmt.Sprintf("root-%d", settledCutRoots+4), epoch); !ok || got.n != 2 {
		t.Fatalf("recent root lookup = %+v, %v", got, ok)
	}
}
