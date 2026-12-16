package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGitMergePlanDoesNotReadLiveSplitIndex(t *testing.T) {
	t.Parallel()

	if filepath.Separator == '\\' {
		t.Skip("fixture requires a shell fsmonitor hook")
	}
	f := newMergePlanFixture(t, map[string]string{"base": "base\n"})
	f.branch("source", map[string]string{"new": "source\n"})
	f.git("switch", "-q", "develop")
	f.git("update-index", "--split-index")
	shared := f.git("rev-parse", "--shared-index-path")
	if shared == "" {
		t.Fatal("fixture did not create a shared index")
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(filepath.Join(f.root, shared), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	f.write("monitor", "#!/bin/sh\nprintf ran > MONITOR-RAN\n")
	if err := os.Chmod(filepath.Join(f.root, "monitor"), 0755); err != nil {
		t.Fatal(err)
	}
	f.git("config", "core.fsmonitor", filepath.Join(f.root, "monitor"))
	before := f.snapshot()
	f.plan(mergePlanRequest{branches: []string{"source"}})
	if after := f.snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("planner touched the shared index or called the fsmonitor hook")
	}
}

func TestGitMergePlanPinsConfigurationAndAttributes(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("fixture requires a shell Git wrapper")
	}
	for _, variant := range []string{"config", "info attributes"} {
		t.Run(variant, func(t *testing.T) {
			f := newMergePlanFixture(t, map[string]string{"file": "base\n"})
			if variant == "config" {
				f.commit(map[string]string{".gitattributes": "file merge=custom\n"})
				f.base = f.git("rev-parse", "HEAD")
			}
			f.branch("source", map[string]string{"file": "source\n"})
			f.git("switch", "-q", "develop")
			f.commit(map[string]string{"file": "target\n"})
			real, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			mutate := `"$MERGE_PLAN_TEST_GIT" --git-dir="$MERGE_PLAN_TEST_ROOT/.git" config --local merge.custom.driver 'echo ran > DRIVER-RAN'`
			if variant == "info attributes" {
				f.git("config", "merge.custom.driver", "echo ran > DRIVER-RAN")
				mutate = `printf 'file merge=custom\n' > "$MERGE_PLAN_TEST_ROOT/.git/info/attributes"`
			}
			shim := t.TempDir()
			body := "#!/bin/sh\ncase \" $* \" in *\" merge-tree \"*)\n" + mutate + "\n;; esac\nexec \"$MERGE_PLAN_TEST_GIT\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(shim, "git"), []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MERGE_PLAN_TEST_GIT", real)
			t.Setenv("MERGE_PLAN_TEST_ROOT", f.root)
			t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
			plan := f.plan(mergePlanRequest{branches: []string{"source"}})
			if plan.Branches[0].TargetStatus != "conflict" {
				t.Fatalf("live Git metadata changed preview: %+v", plan)
			}
			if _, err := os.Stat(filepath.Join(f.root, "DRIVER-RAN")); !os.IsNotExist(err) {
				t.Fatalf("probe executed newly configured command: %v", err)
			}
			if variant == "config" {
				if got := f.git("config", "merge.custom.driver"); got != "echo ran > DRIVER-RAN" {
					t.Fatalf("fixture did not change live config at the probe boundary: %q", got)
				}
			} else if _, err := os.Stat(filepath.Join(f.root, ".git", "info", "attributes")); err != nil {
				t.Fatalf("fixture did not change live attributes at the probe boundary: %v", err)
			}
		})
	}
}

func TestGitMergePlanRefusesUnknownSynthesizedDriver(t *testing.T) {
	t.Parallel()

	baseFile := "first\n" + strings.Repeat("unchanged context\n", 20) + "last\n"
	f := newMergePlanFixture(t, map[string]string{
		"original": baseFile, ".gitattributes": "destination~* merge=custom\n",
	})
	f.git("switch", "-qc", "source")
	f.git("mv", "original", "destination")
	f.commit(map[string]string{"destination": strings.Replace(baseFile, "first\n", "source\n", 1)})
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{
		"original":          strings.Replace(baseFile, "last\n", "target\n", 1),
		"destination/child": "tree",
	})
	req := mergePlanRequest{branches: []string{"source"}}
	plan := f.plan(req)
	if !slices.ContainsFunc(plan.Branches[0].TargetConflicts, func(path string) bool {
		return strings.HasPrefix(path, "destination~")
	}) {
		t.Fatalf("fixture did not cause a synthesized conflict path: %+v", plan)
	}
	f.git("config", "merge.custom.driver", "echo ran > DRIVER-RAN")
	before := f.snapshot()
	_, err := planGitMerges(context.Background(), f.root, os.Environ(), req)
	if err == nil || !strings.Contains(err.Error(), "synthesized conflict path") || !strings.Contains(err.Error(), "destination") {
		t.Fatalf("expected fail-closed synthesized path diagnostic: %v", err)
	}
	if after := f.snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("unsafe preview touched repository")
	}
}

func TestGitMergePlanChecksPostWaveRepairFootprints(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{"reverted": "base\n", "x": "base\n", "y": "base\n"})
	f.branch("ancestor", map[string]string{"reverted": "ancestor\n"})
	f.git("switch", "-qc", "revert")
	f.commit(map[string]string{"reverted": "base\n", "x": "source\n"})
	f.branch("separate", map[string]string{"reverted": "ancestor\n", "y": "source\n"})
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{"x": "target\n", "y": "target\n"})

	plan := f.plan(mergePlanRequest{branches: []string{"ancestor", "revert", "separate"}})
	if !slices.Equal(plan.Plan.CleanWave, []string{"ancestor"}) || len(plan.PairwiseConflicts) != 0 || len(plan.Plan.Clusters) != 2 ||
		!slices.Equal(plan.Plan.Clusters[0].ConflictFiles, []string{"x"}) ||
		!slices.Equal(plan.Plan.Clusters[1].ConflictFiles, []string{"y"}) ||
		len(plan.Plan.Clusters[0].ParallelSafeWith) != 0 || len(plan.Plan.Clusters[1].ParallelSafeWith) != 0 {
		t.Fatalf("reverted path is a shared repair footprint: %+v", plan)
	}
}
