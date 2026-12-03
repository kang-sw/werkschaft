package wsdashboard

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneStagedBinAgeCountGraceAndDuplicates(t *testing.T) {
	for _, tc := range []struct {
		name           string
		count, removed int
		age            func(int) time.Duration
	}{
		{"count", 10, 10, func(i int) time.Duration { return gcDays(2) + time.Duration(i)*10*time.Hour }},
		{"age", 3, 6, func(i int) time.Duration { return gcDays(8 + i) }},
		{"grace", 10, 0, func(i int) time.Duration { return time.Duration(i+1) * time.Hour }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var paths []string
			for i := 0; i < tc.count; i++ {
				p := gcFile(t, filepath.Join(dir, stagedBinDir, buildName(i+1)+".exe"), "x", tc.age(i))
				gcFile(t, p+stagedMetadataSuffix, "{}", tc.age(i))
				paths = append(paths, p)
			}
			n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil)
			if err != nil || n != tc.removed {
				t.Fatalf("removed=%d err=%v, want %d", n, err, tc.removed)
			}
			for i, p := range paths {
				want := tc.name == "grace" || (tc.name == "count" && i < 5)
				for _, p := range []string{p, p + stagedMetadataSuffix} {
					if gcPresent(p) != want {
						t.Errorf("%s present=%v want=%v", p, gcPresent(p), want)
					}
				}
			}
		})
	}
	t.Run("duplicate", func(t *testing.T) {
		dir := t.TempDir()
		newest := gcFile(t, filepath.Join(dir, stagedBinDir, buildName(1)+".exe"), "x", gcDays(2))
		duplicate := gcFile(t, filepath.Join(dir, stagedBinDir, buildName(1)), "x", gcDays(3))
		gcFile(t, duplicate+stagedMetadataSuffix, "{}", gcDays(3))
		n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil)
		if err != nil || n != 2 || !gcPresent(newest) || gcPresent(duplicate) || gcPresent(duplicate+stagedMetadataSuffix) {
			t.Fatalf("duplicate pruning: n=%d err=%v", n, err)
		}
	})
}

func TestRunCacheGCPinFailuresWarnAndContinue(t *testing.T) {
	for _, kind := range []string{"corrupt", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, dirName)
			var builds []string
			for i := 0; i < 8; i++ {
				p := gcFile(t, filepath.Join(dir, stagedBinDir, buildName(i+1)+".exe"), "x", gcDays(10+i))
				gcFile(t, p+stagedMetadataSuffix, "{}", gcDays(10+i))
				builds = append(builds, p, p+stagedMetadataSuffix)
			}
			record := filepath.Join(dir, RunningExecutableFile)
			if kind == "corrupt" {
				gcFile(t, record, "{not json", gcDays(1))
			} else {
				// A directory fails ReadFile on every platform, including privileged runners.
				if err := os.Mkdir(record, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			n, err := pruneStagedExecutables(dir, "", "", gcTestConfig(), nil)
			verb := "parse "
			if kind == "unreadable" {
				verb = "read "
			}
			if n != 0 || err == nil || !strings.Contains(err.Error(), verb+RunningExecutableFile) {
				t.Fatalf("n=%d err=%v", n, err)
			}
			rollback := gcFile(t, filepath.Join(dir, rollbackDirName, "old"), "x", gcDays(30))
			review := gcFile(t, filepath.Join(root, "proj", "0123abcd", "review-paths", "old.md"), "x", gcDays(30))
			var log bytes.Buffer
			d := &Daemon{dir: dir, stop: make(chan struct{}), log: &log}
			d.runCacheGC(gcTestConfig())
			if !strings.Contains(log.String(), "cache gc skipped staged bin pruning") || !strings.Contains(log.String(), RunningExecutableFile) {
				t.Fatalf("warning missing: %s", log.String())
			}
			for _, p := range builds {
				if !gcPresent(p) {
					t.Errorf("fail-closed removed %s", p)
				}
			}
			if gcPresent(rollback) || gcPresent(review) {
				t.Fatal("other cache areas were not collected")
			}
		})
	}
}
