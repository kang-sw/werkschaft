package wsrationale

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// mergeRegressionHasBullet reports whether any record bullet mentions token.
func mergeRegressionHasBullet(res Result, token string) bool {
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			if strings.Contains(rec.Text, token) {
				return true
			}
		}
	}
	return false
}

// mergeRegressionHasMergeHint reports whether any omitted note is a merge
// exclusion hint (any count).
func mergeRegressionHasMergeHint(res Result) bool {
	for _, note := range res.Omitted {
		if strings.Contains(note, "merge commits excluded") {
			return true
		}
	}
	return false
}

// buildMergeRegressionRepo builds a bounded real-git history whose merge is a
// conflict resolution: the merged line ("target vmerged") exists in neither
// parent, so the merge appears in the `git log -L` site chain as well as in a
// first-parent pickaxe for "vmerged". Every commit bullet carries the shared
// token mergefixturecommon plus a commit-specific token.
func buildMergeRegressionRepo(t *testing.T) (root, mergeHash string) {
	t.Helper()
	root = initRepo(t)
	page := func(target string) string {
		return "package a\n// target " + target + "\n// tail\n"
	}
	commitFixture(t, root, "2026-01-01", map[string]string{"src/a.go": page("v1")},
		"root\n\n## AI Context\n- rootbullet mergefixturecommon\n")
	runGit(t, root, "checkout", "-q", "-b", "sidebranch")
	commitFixture(t, root, "2026-01-02", map[string]string{"src/a.go": page("vside")},
		"side\n\n## AI Context\n- sidebullet mergefixturecommon\n")
	runGit(t, root, "checkout", "-q", "-")
	commitFixture(t, root, "2026-01-03", map[string]string{"src/a.go": page("vmain")},
		"mainline\n\n## AI Context\n- mainbullet mergefixturecommon\n")

	mergeMsg := "merge sidebranch\n\n## AI Context\n- mergebullet mergefixturecommon\n"
	mergeEnv := append(os.Environ(),
		"GIT_AUTHOR_DATE=2026-01-04T12:00:00", "GIT_COMMITTER_DATE=2026-01-04T12:00:00")
	merge := exec.Command("git", "merge", "--no-ff", "-m", mergeMsg, "sidebranch")
	merge.Dir = root
	merge.Env = mergeEnv
	if out, err := merge.CombinedOutput(); err == nil {
		t.Fatalf("expected a content conflict at src/a.go, merge succeeded:\n%s", string(out))
	} else if !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("merge failed for an unexpected reason: %v\n%s", err, string(out))
	}
	writeFile(t, root, "src/a.go", page("vmerged"))
	runGit(t, root, "add", "-A")
	commit := exec.Command("git", "commit", "--cleanup=verbatim", "-m", mergeMsg)
	commit.Dir = root
	commit.Env = mergeEnv
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("merge commit failed: %v\n%s", err, string(out))
	}
	return root, strings.TrimSpace(gitOutput(t, root, nil, "rev-parse", "HEAD"))
}

// TestMergePolicyRealGitModeOverrideMatrix drives the real git scans (not
// hand-built records) through every ticket mode with nil/true/false
// include_merges: paths alone, paths+since/kinds, paths+query, query-only,
// site, pickaxe, and unscoped. The nil default excludes merges exactly for
// the paths-bearing modes and includes them elsewhere; explicit overrides
// win in every mode.
func TestMergePolicyRealGitModeOverrideMatrix(t *testing.T) {
	root, mergeHash := buildMergeRegressionRepo(t)
	nonMerge := []string{"rootbullet", "sidebullet", "mainbullet"}

	type mode struct {
		name           string
		opts           Options
		defaultInclude bool
		anchors        []string
	}
	modes := []mode{
		{"paths", Options{Paths: []string{"src"}}, false, nonMerge},
		{"paths_since_kinds", Options{Paths: []string{"src"}, Since: "2026-01-02", Kinds: []string{"commit"}}, false, nonMerge[1:]},
		{"paths_query", Options{Paths: []string{"src"}, Query: "mergefixturecommon"}, false, nonMerge},
		{"query_only", Options{Query: "mergefixturecommon"}, true, nonMerge},
		{"site", Options{Site: "src/a.go#L2-L2"}, true, nonMerge},
		{"pickaxe", Options{Pickaxe: "vmerged"}, true, nil},
		{"unscoped", Options{}, true, nonMerge},
	}
	overrides := []struct {
		name string
		ptr  *bool
	}{
		{"nil", nil},
		{"true", mergeBoolPtr(true)},
		{"false", mergeBoolPtr(false)},
	}

	for _, m := range modes {
		for _, ov := range overrides {
			t.Run(m.name+"/"+ov.name, func(t *testing.T) {
				wantInclude := m.defaultInclude
				if ov.ptr != nil {
					wantInclude = *ov.ptr
				}
				opts := m.opts
				opts.IncludeMerges = ov.ptr
				res := query(t, root, opts)

				if got := mergeRegressionHasBullet(res, "mergebullet"); got != wantInclude {
					t.Fatalf("merge present = %v, want %v (mode %s override %s)\nomitted=%v",
						got, wantInclude, m.name, ov.name, res.Omitted)
				}
				if wantInclude && mergeRegressionHasMergeHint(res) {
					t.Fatalf("included merges still emitted an exclusion hint: %v", res.Omitted)
				}
				if !wantInclude && !containsOmit(res.Omitted, mergeExcludedNote(1)) {
					t.Fatalf("excluded merge missing hint %q: %v", mergeExcludedNote(1), res.Omitted)
				}
				for _, tok := range m.anchors {
					if !mergeRegressionHasBullet(res, tok) {
						t.Fatalf("non-merge anchor %q missing (mode %s override %s)", tok, m.name, ov.name)
					}
				}
				if m.name == "paths_since_kinds" && mergeRegressionHasBullet(res, "rootbullet") {
					t.Fatal("root commit before the since bound survived the date filter")
				}
				if m.name == "pickaxe" {
					if wantInclude {
						page := pageRecords(res)
						if len(page) != 1 || page[0].Hash != mergeHash || page[0].ParentCount != 2 {
							t.Fatalf("pickaxe page = %+v, want only the merge %s with ParentCount 2", page, mergeHash)
						}
					} else if totalRecords(res) != 0 {
						t.Fatalf("pickaxe with merges excluded kept %d records, want zero survivors", totalRecords(res))
					}
				}
			})
		}
	}
}

// mergeRegressionAssertExcludedOne requires: no merge record on the page, the
// named survivor present, and exactly one distinct excluded merge hash in
// the hint (two bullets of that hash must not inflate the count, and merges
// rejected by another candidate filter must not be counted at all).
func mergeRegressionAssertExcludedOne(t *testing.T, res Result, survivorHash string) {
	t.Helper()
	found := false
	for _, rec := range pageRecords(res) {
		if isMergeRecord(rec) {
			t.Fatalf("merge survived explicit exclusion: %+v", rec)
		}
		if rec.Hash == survivorHash {
			found = true
		}
	}
	if survivorHash != "" && !found {
		t.Fatalf("survivor %s missing from page %v", survivorHash, containedHashes(pageRecords(res)))
	}
	if !containsOmit(res.Omitted, mergeExcludedNote(1)) {
		t.Fatalf("omitted = %v, want exactly %q", res.Omitted, mergeExcludedNote(1))
	}
	if containsOmit(res.Omitted, mergeExcludedNote(2)) || containsOmit(res.Omitted, mergeExcludedNote(3)) {
		t.Fatalf("omitted = %v, distinct-hash count inflated", res.Omitted)
	}
}

// TestMergeExcludedDistinctCountAfterEachCandidateFilter pins decision
// (6541) filter by filter: a merge counts once, after kinds, date bounds,
// before (date-only and composite cursor), stems, and exclude_stem have all
// passed. (Paths and zero-score query rejection are already pinned by
// TestMergePolicyDefaultExcludesWithPaths.) A counting implementation that
// runs before any of these filters — or counts bullets / all scanned merges —
// fails the exact hint assertion in the corresponding subtest.
func TestMergeExcludedDistinctCountAfterEachCandidateFilter(t *testing.T) {
	const stem = "260101-feat-filter"
	const otherStem = "260199-feat-other"
	paths := []string{"src/a.go"}
	mk := func(i, parents int, recStem, date, text string) Record {
		return mergeCommitRecord(i, parents, recStem, date, text, paths)
	}
	// matchingMerge is one merge hash carrying two bullets: it must count once.
	matchingMerge := func(date string) []Record {
		return []Record{
			mk(1, 2, stem, date, "alpha merge match one"),
			mk(1, 2, stem, date, "alpha merge match two"),
		}
	}
	exclude := Options{IncludeMerges: mergeBoolPtr(false)}

	t.Run("kinds", func(t *testing.T) {
		records := []Record{
			mk(0, 1, stem, "2026-03-04", "alpha survivor"),
		}
		records = append(records, matchingMerge("2026-03-03")...)
		// A ticket-kind record carrying a merge parent count (hand-built only:
		// real ticket records have none) must be rejected by kinds before
		// the merge counter ever sees it.
		records = append(records, Record{
			Kind: "ticket", ParentCount: 2, Stem: stem, Section: "Decisions",
			Date: "2026-03-03", Text: "alpha ticket merge impostor", Paths: paths, Stems: []string{stem},
		})
		opts := exclude
		opts.Kinds = []string{"commit"}
		mergeRegressionAssertExcludedOne(t, testAssemble(records, opts, "", ""), fixtureHash(0))
	})

	t.Run("date_bounds", func(t *testing.T) {
		records := []Record{
			mk(0, 1, stem, "2026-03-03", "alpha survivor"),
			mk(2, 2, stem, "2026-03-01", "alpha merge before since"),
			mk(3, 2, stem, "2026-03-05", "alpha merge after until"),
		}
		records = append(records, matchingMerge("2026-03-02")...)
		mergeRegressionAssertExcludedOne(t, testAssemble(records, exclude, "2026-03-02", "2026-03-04"), fixtureHash(0))
	})

	t.Run("before_date_only", func(t *testing.T) {
		records := []Record{
			mk(0, 1, stem, "2026-03-03", "alpha survivor"),
			mk(2, 2, stem, "2026-03-04", "alpha merge at cursor date"),
			mk(3, 2, stem, "2026-03-05", "alpha merge newer than cursor"),
		}
		records = append(records, matchingMerge("2026-03-03")...)
		opts := exclude
		opts.Before = "2026-03-04" // keeps Date < 2026-03-04 only
		mergeRegressionAssertExcludedOne(t, testAssemble(records, opts, "", ""), fixtureHash(0))
	})

	t.Run("before_composite_cursor", func(t *testing.T) {
		// Same date and timestamp for every record: the composite cursor
		// keeps only pointers strictly greater than fixtureHash(5).
		records := []Record{
			mk(9, 1, stem, "2026-03-03", "alpha survivor"),
			mk(2, 2, stem, "2026-03-03", "alpha merge at or before cursor"),
			mk(8, 2, stem, "2026-03-03", "alpha merge match one"),
			mk(8, 2, stem, "2026-03-03", "alpha merge match two"),
		}
		opts := exclude
		opts.Before = "2026-03-03|0|" + fixtureHash(5)
		mergeRegressionAssertExcludedOne(t, testAssemble(records, opts, "", ""), fixtureHash(9))
	})

	t.Run("stems", func(t *testing.T) {
		records := []Record{
			mk(0, 1, stem, "2026-03-04", "alpha survivor"),
			mk(2, 2, otherStem, "2026-03-03", "alpha merge other stem"),
		}
		records = append(records, matchingMerge("2026-03-03")...)
		opts := exclude
		opts.Stems = []string{stem}
		mergeRegressionAssertExcludedOne(t, testAssemble(records, opts, "", ""), fixtureHash(0))
	})

	t.Run("exclude_stem", func(t *testing.T) {
		records := []Record{
			mk(0, 1, stem, "2026-03-04", "alpha survivor"),
			mk(2, 2, otherStem, "2026-03-03", "alpha merge excluded stem"),
		}
		records = append(records, matchingMerge("2026-03-03")...)
		opts := exclude
		opts.ExcludeStem = otherStem
		mergeRegressionAssertExcludedOne(t, testAssemble(records, opts, "", ""), fixtureHash(0))
	})

	t.Run("zero_survivors_before_cursor", func(t *testing.T) {
		// No survivor at all: the matching merge is excluded by policy, the
		// other merge is rejected by the before cursor, and the hint must
		// still report the one excluded hash with an empty page.
		records := []Record{
			mk(2, 2, stem, "2026-03-03", "alpha merge at or before cursor"),
			mk(8, 2, stem, "2026-03-03", "alpha merge match one"),
			mk(8, 2, stem, "2026-03-03", "alpha merge match two"),
		}
		opts := exclude
		opts.Before = "2026-03-03|0|" + fixtureHash(5)
		res := testAssemble(records, opts, "", "")
		mergeRegressionAssertExcludedOne(t, res, "")
		if totalRecords(res) != 0 || res.NextBefore != "" {
			t.Fatalf("zero-survivor result = %+v next_before=%q, want empty page and no cursor", res.Threads, res.NextBefore)
		}
		if text := FormatText(res); !strings.Contains(text, mergeExcludedNote(1)) {
			t.Fatalf("zero-survivor text missing hint:\n%s", text)
		}
		if js := FormatJSON(res); !strings.Contains(js, mergeExcludedNote(1)) {
			t.Fatalf("zero-survivor JSON missing hint: %s", js)
		}
	})
}
