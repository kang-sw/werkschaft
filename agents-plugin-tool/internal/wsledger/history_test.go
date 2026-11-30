package wsledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

type historyRecorder struct {
	inner                 wsgit.Runner
	graph, patches, total int
	failPatch             bool
}

func (r *historyRecorder) RunGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	r.total++
	switch {
	case slices.Contains(args, "--no-walk=unsorted"):
		r.patches++
		if r.failPatch {
			return nil, errors.New("injected patch history failure")
		}
	case args[0] == "rev-list":
		r.graph++
	}
	return r.inner.RunGit(ctx, dir, args...)
}

func historyCommit(t *testing.T, l *Ledger, tree, message string, parents ...string) string {
	t.Helper()
	args := []string{"-c", "user.name=Test", "-c", "user.email=test@example.org", "commit-tree", tree, "-m", message}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	out, err := l.git.run(context.Background(), args...)
	if err != nil {
		t.Fatal(err)
	}
	oid, err := lastOID(out)
	if err != nil {
		t.Fatal(err)
	}
	return oid
}

func oldHistoryLog(t *testing.T, l *Ledger, tip, old string) []rawCommit {
	t.Helper()
	n := "test-history"
	args := append(historyLogArgs(n), tip)
	if old != "" {
		args = append(args, "^"+old)
	}
	out, err := l.git.run(context.Background(), append(args, "--")...)
	if err != nil {
		t.Fatal(err)
	}
	records := parseHistoryLog(out, n)
	slices.Reverse(records)
	return records
}

func TestBatchHistoryPreservesFirstParentRanges(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	ctx := context.Background()
	root := refTip(t, l, l.ownRef())
	tree, err := l.git.treeOf(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	a := historyCommit(t, l, tree, "first branch", root)
	b := historyCommit(t, l, tree, "second branch", root)
	c := historyCommit(t, l, tree, "first branch advances", a)
	merged := historyCommit(t, l, tree, "merge b through second parent", c, b)
	d := historyCommit(t, l, tree, "divergent from a", root)

	snapshots := []map[string]string{
		{memberRef("x", "c1"): b, memberRef("x", "c2"): a, claimRef("x"): b},
		{memberRef("x", "c1"): merged, memberRef("x", "c2"): c, memberRef("y", "c1"): merged, claimRef("x"): merged},
		{memberRef("x", "c1"): root, memberRef("x", "c2"): d, claimRef("x"): a},
	}
	expected := make(map[string]*refState)
	recorder := &historyRecorder{inner: l.git.runner}
	l.git.runner = recorder
	// Use isolated history caches so the fixture measures a cold load.
	clear(l.refs)
	clear(l.claims)
	clear(l.historyParents)
	for i, snapshot := range snapshots {
		for ref, tip := range snapshot {
			m, c, ok := parseMemberRef(ref)
			if !ok {
				continue
			}
			st := expected[ref]
			var old string
			if st != nil && l.git.isAncestor(ctx, st.tip, tip) {
				old = st.tip
			} else {
				st = &refState{owner: streamKey(m, c)}
			}
			for _, raw := range oldHistoryLog(t, l, tip, old) {
				st.absorb(raw)
			}
			st.tip = tip
			expected[ref] = st
		}
		maps.DeleteFunc(expected, func(ref string, _ *refState) bool { return snapshot[ref] == "" })

		if i == 1 {
			beforeRef := l.refs[memberRef("x", "c1")].tip
			beforeClaim := l.claims["x"].OID
			recorder.failPatch = true
			if err := l.refreshHistory(ctx, snapshot); err == nil || !strings.Contains(err.Error(), "injected patch history failure") {
				t.Fatalf("failed patch batch returned %v", err)
			}
			recorder.failPatch = false
			if l.refs[memberRef("x", "c1")].tip != beforeRef || l.claims["x"].OID != beforeClaim {
				t.Fatal("batch failure advanced a cached tip")
			}
		}

		before := recorder.total
		if err := l.refreshHistory(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		if got := recorder.total - before; got != 2 {
			t.Fatalf("snapshot %d ran %d Git commands, want 2", i, got)
		}
		if !reflect.DeepEqual(l.refs, expected) {
			for ref, state := range l.refs {
				if want := expected[ref]; !reflect.DeepEqual(want, state) {
					t.Errorf("snapshot %d, ref %s: tip %s, commits %d, old walk tip %s, commits %d", i, ref, state.tip, len(state.commits), want.tip, len(want.commits))
				}
			}
			t.Fatal("batched stream history differs from the old walk")
		}
		for ref, tip := range snapshot {
			member, ok := parseClaimRef(ref)
			if !ok {
				continue
			}
			n := "test-claim"
			out, err := l.git.run(ctx, append(historyLogArgs(n), "--max-count=1", tip, "--")...)
			if err != nil {
				t.Fatal(err)
			}
			raw := parseHistoryLog(out, n)[0]
			want := parseCommit(raw)
			if want.Bad == "" {
				want.Bad = raw.PatchBad
			}
			if got := l.claims[member]; !reflect.DeepEqual(got, want) {
				t.Fatalf("claim %s parsed differently: %+v, want %+v", ref, got, want)
			}
		}
		before = recorder.total
		if err := l.refreshHistory(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		if recorder.total != before {
			t.Fatal("unchanged history launched Git")
		}
	}
}

func TestBatchHistoryInvocationCounts(t *testing.T) {
	for _, size := range []int{8, historyBatchSize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			w := newWorld(t)
			l := w.create("ada", "c1")
			defer l.Close()
			ctx := context.Background()
			root := refTip(t, l, l.ownRef())
			tree, err := l.git.treeOf(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			refs := make(map[string]string)
			for i := range size {
				member := fmt.Sprintf("m%d", i)
				tip := historyCommit(t, l, tree, member, root)
				refs[memberRef(member, "c1")] = tip
				refs[claimRef(member)] = tip
			}
			r := &historyRecorder{inner: l.git.runner}
			l.git.runner = r
			if err := l.refreshHistory(ctx, refs); err != nil {
				t.Fatal(err)
			}
			batches := (size + historyBatchSize - 1) / historyBatchSize
			patchBatches := (size + 1 + historyBatchSize - 1) / historyBatchSize
			if r.graph != batches || r.patches != patchBatches || r.total != batches+patchBatches {
				t.Fatalf("%d streams and claims: Git total %d, graph %d, patch %d; want %d total", size, r.total, r.graph, r.patches, batches+patchBatches)
			}
			ref := memberRef("m0", "c1")
			refs[ref] = historyCommit(t, l, tree, "one append", refs[ref])
			before := r.total
			if err := l.refreshHistory(ctx, refs); err != nil {
				t.Fatal(err)
			}
			if r.total-before != 2 {
				t.Fatalf("warm one-ref update ran %d Git commands", r.total-before)
			}
		})
	}
}
