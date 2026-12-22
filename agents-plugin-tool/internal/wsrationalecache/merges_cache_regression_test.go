package wsrationalecache

import (
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// mergeIncompleteSource mimics an incomplete cache: it never serves, so
// wsrationale.Query must fall back to the bounded git scan.
type mergeIncompleteSource struct{}

func (mergeIncompleteSource) Commits(context.Context, string, wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	return wsrationale.CommitSet{}, false, nil
}

// TestMergePolicyColdFallbackEqualsWarmV3 pins cold/incomplete behavior for
// the merge policy: with a source that cannot serve (the git fallback), a
// fully warm v3 cache source, and no source at all, Query must produce
// identical text and JSON for paths-default, explicit-true, explicit-false,
// query-default, and paths+query options. It also pins the v3 parent counts
// the policy reads (root 0, linear 1, merge 2, octopus 3) and that the
// paths-mode default really drops merge records from the warm result.
func TestMergePolicyColdFallbackEqualsWarmV3(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := buildParityRepo(t)
	m := newTestManager(t, "", Options{DeltaLimit: 1000})

	truePtr, falsePtr := true, false
	type caseOpts struct {
		name string
		opts wsrationale.Options
	}
	cases := []caseOpts{
		{"paths_default", wsrationale.Options{Paths: []string{"**/*.go"}}},
		{"paths_true", wsrationale.Options{Paths: []string{"**/*.go"}, IncludeMerges: &truePtr}},
		{"paths_false", wsrationale.Options{Paths: []string{"**/*.go"}, IncludeMerges: &falsePtr}},
		{"query_default", wsrationale.Options{Query: "cache"}},
		{"query_false", wsrationale.Options{Query: "cache", IncludeMerges: &falsePtr}},
		{"paths_query_default", wsrationale.Options{Paths: []string{"**/*.go"}, Query: "cache"}},
		{"paths_query_true", wsrationale.Options{Paths: []string{"**/*.go"}, Query: "cache", IncludeMerges: &truePtr}},
		{"unscoped", wsrationale.Options{}},
	}

	// Cold pass: the incomplete source falls back to bounded git scans and
	// never touches the cache.
	type snapshot struct {
		text, json string
		scanned    int
		truncated  bool
	}
	cold := make([]snapshot, len(cases))
	for i, tc := range cases {
		opts := tc.opts
		opts.CommitSource = mergeIncompleteSource{}
		res := runQuery(t, root, opts)
		cold[i] = snapshot{wsrationale.FormatText(res), wsrationale.FormatJSON(res), res.ScannedCommits, res.Truncated}
	}

	// Fully warm the v3 cache, then require the served commit set to be the
	// exact uncached truth (this deep-equality includes ParentCount).
	trimWarm(t, m, &countingRunner{}, root)
	want := expectedCommits(t, root)
	mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{}, want)

	src := m.Source(nil)
	for i, tc := range cases {
		for _, pass := range []struct {
			name string
			src  wsrationale.CommitSource
		}{{"warm", src}, {"plain_git", nil}} {
			opts := tc.opts
			opts.CommitSource = pass.src
			res := runQuery(t, root, opts)
			if text := wsrationale.FormatText(res); text != cold[i].text {
				t.Fatalf("case %s (%s) text differs from cold fallback:\ncold:\n%s\n%s:\n%s", tc.name, pass.name, cold[i].text, pass.name, text)
			}
			if js := wsrationale.FormatJSON(res); js != cold[i].json {
				t.Fatalf("case %s (%s) JSON differs from cold fallback:\ncold: %s\n%s: %s", tc.name, pass.name, cold[i].json, pass.name, js)
			}
			if res.ScannedCommits != cold[i].scanned || res.Truncated != cold[i].truncated {
				t.Fatalf("case %s (%s) scan stats = %d/%v, cold fallback %d/%v",
					tc.name, pass.name, res.ScannedCommits, res.Truncated, cold[i].scanned, cold[i].truncated)
			}
			switch tc.name {
			case "paths_default", "paths_query_default":
				for _, th := range res.Threads {
					for _, rec := range th.Records {
						if rec.ParentCount >= 2 {
							t.Fatalf("case %s (%s): merge record survived paths-default exclusion: %+v", tc.name, pass.name, rec)
						}
					}
				}
				if !strings.Contains(cold[i].text, "merge commits excluded") {
					t.Fatalf("case %s: cold text missing the exclusion hint:\n%s", tc.name, cold[i].text)
				}
			case "paths_true", "paths_query_true":
				foundMerge := false
				for _, th := range res.Threads {
					for _, rec := range th.Records {
						if rec.ParentCount >= 2 {
							foundMerge = true
						}
					}
				}
				if !foundMerge {
					t.Fatalf("case %s (%s): explicit include_merges:true lost every merge record", tc.name, pass.name)
				}
				if strings.Contains(cold[i].text, "merge commits excluded") {
					t.Fatalf("case %s: hint emitted despite include_merges:true:\n%s", tc.name, cold[i].text)
				}
			}
		}
	}

	// Parent counts the policy classifies by, read back from the warm v3
	// source whose commit set mustServe already matched the git truth.
	set, ok, err := src.Commits(ctx, root, wsrationale.CommitQuery{})
	if err != nil || !ok {
		t.Fatalf("warm Commits: ok=%v err=%v", ok, err)
	}
	counts := map[string]int{}
	for _, c := range set.Commits {
		counts[c.Subject] = c.ParentCount
	}
	for subject, wantCount := range map[string]int{
		"init alpha":        0, // root
		"side: cache layer": 1, // linear branch commit
		"main: ranking":     1, // linear main commit
		"Merge side":        2, // two-parent merge
		"Octopus":           3, // octopus merge
	} {
		got, present := counts[subject]
		if !present || got != wantCount {
			t.Fatalf("subject %q parent count = %d (present=%v), want %d (all: %v)", subject, got, present, wantCount, counts)
		}
	}
}
