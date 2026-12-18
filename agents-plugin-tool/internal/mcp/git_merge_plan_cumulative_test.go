package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGitMergePlanCumulativeConflictAndReadmission(t *testing.T) {
	t.Parallel()

	// The first branch introduces binary merging. The next two edit
	// different lines, so their pair preview against the original target
	// is clean, yet the third branch conflicts against the accumulated tree.
	f := newMergePlanFixture(t, map[string]string{".gitattributes": "", "file": "a\nb\nc\nd\ne\n"})
	f.branch("a-binary", map[string]string{".gitattributes": "file -merge\n"})
	f.branch("b-first-edit", map[string]string{"file": "A\nb\nc\nd\ne\n"})
	f.branch("c-last-edit", map[string]string{"file": "a\nb\nc\nd\nE\n"})
	f.git("switch", "-q", "a-binary")
	f.git("switch", "-qc", "d-restore-text")
	f.commit(map[string]string{".gitattributes": "", "extra": "last\n"})
	f.git("switch", "-q", "develop")
	branches := []string{"a-binary", "b-first-edit", "c-last-edit"}
	initial := f.plan(mergePlanRequest{branches: branches})
	if len(initial.PairwiseConflicts) != 0 ||
		!slices.Equal(initial.Plan.CleanWave, branches[:2]) ||
		initial.Branches[2].TargetStatus != "clean" ||
		len(initial.Plan.Clusters) != 1 ||
		!slices.Equal(initial.Plan.Clusters[0].Branches, branches[2:]) ||
		!slices.Equal(initial.Plan.Clusters[0].ConflictFiles, []string{"file"}) {
		t.Fatalf("cumulative-only conflict: %+v", initial)
	}
	// A later admission restores text merging, so the earlier exclusion
	// must be retried against the new cumulative commit.
	withRestore := f.plan(mergePlanRequest{branches: append(branches, "d-restore-text")})
	if !slices.Equal(withRestore.Plan.CleanWave, []string{"a-binary", "b-first-edit", "d-restore-text", "c-last-edit"}) ||
		len(withRestore.Plan.Clusters) != 0 {
		t.Fatalf("stable re-admission: %+v", withRestore)
	}
	for _, branch := range initial.Plan.CleanWave {
		f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", branch)
	}
	cmd := exec.Command("git", "-C", f.root, "-c", "merge.directoryRenames=false", "merge", "--no-commit", "--no-ff", "c-last-edit")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("real cumulative conflict: %v, %s", err, out)
	}
	if got := f.git("diff", "--name-only", "--diff-filter=U"); got != "file" {
		t.Fatalf("real conflicting paths: %q", got)
	}
	f.git("merge", "--abort")
	for _, branch := range withRestore.Plan.CleanWave[2:] {
		f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", branch)
	}
	if got := f.git("show", "HEAD:file"); got != "A\nb\nc\nd\nE" {
		t.Fatalf("serial tree: %q", got)
	}
}

func TestGitMergePlanPairwiseExclusionThatMergesAfterWave(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{".gitattributes": "", "file": "base\n"})
	f.branch("a", map[string]string{".gitattributes": "file merge=union\n", "file": "from a\n"})
	f.branch("b", map[string]string{"file": "from b\n", "extra1": "one", "extra2": "two"})
	f.git("switch", "-q", "develop")
	plan := f.plan(mergePlanRequest{branches: []string{"b", "a"}})
	if !slices.Equal(plan.Plan.CleanWave, []string{"a"}) || len(plan.Plan.Clusters) != 1 ||
		!slices.Equal(plan.Plan.Clusters[0].Branches, []string{"b"}) ||
		!slices.Equal(plan.Plan.Clusters[0].ConflictFiles, []string{"file"}) {
		t.Fatalf("pair-only exclusion: %+v", plan)
	}
	f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", "a")
	replan := f.plan(mergePlanRequest{branches: []string{"b"}})
	if !slices.Equal(replan.Plan.CleanWave, []string{"b"}) {
		t.Fatalf("real target replan: %+v", replan)
	}
	f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", "b")
	if got := f.git("show", "HEAD:file"); got != "from a\nfrom b" {
		t.Fatalf("serial tree: %q", got)
	}
}

func TestGitMergePlanIgnoresStatusDirectoryRenames(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{"ready/one": "old\n", "ready/two": "old\n"})
	f.git("switch", "-qc", "close", f.base)
	f.git("mv", "ready", "done")
	f.git("commit", "-qm", "close tickets")
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{"ready/new": "new\n"})
	plan := f.plan(mergePlanRequest{branches: []string{"close"}})
	if !slices.Equal(plan.Plan.CleanWave, []string{"close"}) {
		t.Fatalf("status directory move: %+v", plan)
	}
	f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", "close")
	for _, path := range []string{"ready/new", "done/one", "done/two"} {
		if _, err := os.Stat(filepath.Join(f.root, path)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGitMergePlanUnsupportedGitAndScratchCleanup(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("requires a POSIX executable fixture")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := newMergePlanFixture(t, map[string]string{"base": "base"})
	f.branch("source", map[string]string{"new": "source"})
	f.git("switch", "-q", "develop")
	scratchRoot := t.TempDir()
	t.Setenv("TMPDIR", scratchRoot)
	shim := t.TempDir()
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WS_MERGE_TEST_REAL_GIT", real)
	for _, tc := range []struct{ name, guard, diagnostic string }{
		{"attribute source", `case " $* " in *" --attr-source="*) echo "unsupported" >&2; exit 129;; esac`, "explicit Git attribute sources"},
		{"failed probe", `case " $* " in *" merge-tree "*) echo "merge failure" >&2; exit 1;; esac`, "invalid structured Git merge-tree output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "#!/bin/sh\n" + tc.guard + "\nexec \"$WS_MERGE_TEST_REAL_GIT\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(shim, "git"), []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
			req := mergePlanRequest{branches: []string{"source"}}
			_, err := planGitMerges(context.Background(), f.root, os.Environ(), req)
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("expected %s: %v", tc.diagnostic, err)
			}
			if entries, err := os.ReadDir(scratchRoot); err != nil || len(entries) != 0 {
				t.Fatalf("retained scratch: %v, %v", entries, err)
			}
		})
	}
}
