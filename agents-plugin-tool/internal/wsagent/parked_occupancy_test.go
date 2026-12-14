package wsagent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func evalSymlinksCount() int64 {
	return wsstate.FileIOCounters()["file_io_eval_symlinks"]
}

func totalFileIOCount() int64 {
	return wsstate.FileIOCounters()["file_io_total"]
}

func mustMkdirAll(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

func parkedTestRecord(id, root, cwd string, created time.Time) Record {
	return Record{
		ReplyID:         id,
		Root:            root,
		Cwd:             cwd,
		Parent:          &leadParent,
		Backend:         BackendClaude,
		CreatedAt:       created.UTC().Format(time.RFC3339),
		CreatedUnixNano: created.UnixNano(),
	}
}

// TestParkedOccupancyRepeatedQueriesEvalSymlinksO1 pins that repeated
// occupancy queries against parked records pay O(1) eval_symlinks calls
// independent of the number of parked records, both for non-matching scans and
// when matching unparks only the matching subset.
func TestParkedOccupancyRepeatedQueriesEvalSymlinksO1(t *testing.T) {
	for _, n := range []int{5, 40} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			base := t.TempDir()
			real0 := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real0")))
			real1 := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real1")))
			real2 := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real2")))
			mustMkdirAll(t, filepath.Join(real1, "sub"))
			unrelated := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "unrelated")))

			alias0 := filepath.Join(base, "alias0")
			alias1 := filepath.Join(base, "alias1")
			mustSymlinkOrSkip(t, real0, alias0)
			mustSymlinkOrSkip(t, real1, alias1)

			r := NewRunner(Options{Dir: t.TempDir()})
			t.Cleanup(r.Close)

			now := time.Unix(1700000100, 0).UTC()
			// Put exactly one parked record under real0 (via alias0) and spread
			// the remaining N-1 across real1/alias1 and real2.
			matchID := "park-match"
			r.loadParked(parkedTestRecord(matchID, alias0, "", now))
			otherIDs := make([]string, 0, n-1)
			for i := 0; i < n-1; i++ {
				id := fmt.Sprintf("park-%03d", i)
				otherIDs = append(otherIDs, id)
				switch i % 3 {
				case 0:
					r.loadParked(parkedTestRecord(id, alias1, filepath.Join(alias1, "sub"), now))
				case 1:
					r.loadParked(parkedTestRecord(id, real1, "", now))
				default:
					r.loadParked(parkedTestRecord(id, real2, "", now))
				}
			}

			r.mu.Lock()
			if len(r.parked) != n {
				r.mu.Unlock()
				t.Fatalf("len(r.parked)=%d want %d", len(r.parked), n)
			}
			for id := range r.parked {
				s, ok := r.closedIndex[id]
				if !ok || s.worktreeRoot == "" || s.worktreeCwd == "" {
					r.mu.Unlock()
					t.Fatalf("closedIndex[%s] did not retain canonical paths: ok=%v root=%q cwd=%q", id, ok, s.worktreeRoot, s.worktreeCwd)
				}
			}
			r.mu.Unlock()

			const queries = 5
			beforeBound := evalSymlinksCount()
			for range queries {
				if got := r.boundParkedConvs(unrelated); len(got) != 0 {
					t.Fatalf("boundParkedConvs(unrelated) = %d, want 0", len(got))
				}
			}
			if delta := evalSymlinksCount() - beforeBound; delta != 0 {
				t.Fatalf("boundParkedConvs(unrelated) x%d eval_symlinks delta=%d want 0 (N=%d)", queries, delta, n)
			}

			beforeActive := evalSymlinksCount()
			for range queries {
				if got := r.ActiveChildrenInWorktree(unrelated); len(got) != 0 {
					t.Fatalf("ActiveChildrenInWorktree(unrelated) = %+v, want empty", got)
				}
			}
			if delta := evalSymlinksCount() - beforeActive; delta != queries {
				t.Fatalf("ActiveChildrenInWorktree(unrelated) x%d eval_symlinks delta=%d want %d (N=%d)", queries, delta, queries, n)
			}

			for _, id := range append([]string{matchID}, otherIDs...) {
				if !r.isParked(id) || r.residentConv(id) {
					t.Fatalf("non-matching queries altered park state of %s", id)
				}
			}

			// A matching query unparks only the matching record (1 target + 2
			// resolveBindingPaths calls in startConvWithCursor = 3 eval_symlinks),
			// never touching the remaining N-1 parked records.
			beforeMatch := evalSymlinksCount()
			got := r.ActiveChildrenInWorktree(real0)
			matchDelta := evalSymlinksCount() - beforeMatch
			if len(got) != 1 || got[0].Address != AgentAddress(matchID) {
				t.Fatalf("ActiveChildrenInWorktree(real0) = %+v, want [%s]", got, AgentAddress(matchID))
			}
			if matchDelta != 3 {
				t.Fatalf("ActiveChildrenInWorktree(real0) eval_symlinks delta=%d want 3 (N=%d)", matchDelta, n)
			}
			if r.isParked(matchID) || !r.residentConv(matchID) {
				t.Fatalf("matched record %s was not unparked", matchID)
			}
			for _, id := range otherIDs {
				if !r.isParked(id) || r.residentConv(id) {
					t.Fatalf("unrelated record %s was unparked", id)
				}
			}
		})
	}
}

// TestParkedOccupancyLoadParkedAndRuntimeMaybePark covers occupancy correctness
// for both startup loadParked records (by Root and by Cwd through symlink
// aliases) and runtime maybePark records spawned through agentHarness.
func TestParkedOccupancyLoadParkedAndRuntimeMaybePark(t *testing.T) {
	t.Run("loadParked", func(t *testing.T) {
		base := t.TempDir()
		realA := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "realA")))
		realB := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "realB")))
		subB := mustMkdirAll(t, filepath.Join(realB, "sub"))
		_ = subB
		unrelated := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "unrelated")))
		mustMkdirAll(t, filepath.Join(realA, ".git"))

		aliasA := filepath.Join(base, "aliasA")
		aliasB := filepath.Join(base, "aliasB")
		mustSymlinkOrSkip(t, realA, aliasA)
		mustSymlinkOrSkip(t, realB, aliasB)

		r := NewRunner(Options{Dir: t.TempDir()})
		t.Cleanup(r.Close)

		created := time.Unix(1700000200, 0).UTC()
		r.loadParked(parkedTestRecord("load-root", aliasA, "", created))
		r.loadParked(parkedTestRecord("load-cwd", unrelated, filepath.Join(aliasB, "sub"), created))

		if got := r.ActiveChildrenInWorktree(realB); len(got) != 1 || got[0].Address != AgentAddress("load-cwd") {
			t.Fatalf("ActiveChildrenInWorktree(realB) = %+v, want [load-cwd]", got)
		}
		if !r.isParked("load-root") {
			t.Fatal("load-cwd query unparked load-root")
		}

		// CheckoutReleased reaches boundParkedConvs for load-root via canonical target.
		releasedAt := created.Add(time.Minute)
		rel := r.CheckoutReleased(realA, releasedAt, false)
		if len(rel) != 1 || rel[0].Address != AgentAddress("load-root") || rel[0].State != AgentClosed {
			t.Fatalf("CheckoutReleased(realA) = %+v, want closed load-root", rel)
		}
		if r.isParked("load-root") {
			t.Fatal("CheckoutReleased left load-root parked")
		}
	})

	t.Run("runtimeMaybePark", func(t *testing.T) {
		clk := newTestClock()
		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.Now = clk.Now
		})

		base := t.TempDir()
		realWt := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real-wt")))
		initGitRepo(t, realWt)
		unrelatedWt := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "unrelated-wt")))
		initGitRepo(t, unrelatedWt)

		aliasWt := filepath.Join(base, "alias-wt")
		mustSymlinkOrSkip(t, realWt, aliasWt)

		spawnAndPark := func(prompt string) string {
			t.Helper()
			id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{
				Prompt:    prompt,
				Tier:      "small",
				Authority: "read-only",
				Worktree:  aliasWt,
			})
			proc.reply("done")
			wstestutil.Wait(t, "child settled", func() (bool, string) {
				rec := h.record(id)
				return rec.LastTurn != nil && !rec.TurnOpen, "waiting for final turn record"
			})
			h.asleep(id)
			wstestutil.Wait(t, "child parked", func() (bool, string) {
				return h.runner.isParked(id) && !h.runner.residentConv(id), "waiting for loop retirement"
			})
			return id
		}

		id1 := spawnAndPark("finish-one")

		h.runner.mu.Lock()
		s1 := h.runner.closedIndex[id1]
		h.runner.mu.Unlock()
		if s1.worktreeRoot != realWt || s1.worktreeCwd != realWt {
			t.Fatalf("runtime maybePark retained root=%q cwd=%q, want %q", s1.worktreeRoot, s1.worktreeCwd, realWt)
		}

		beforeUnrelated := evalSymlinksCount()
		if got := h.runner.ActiveChildrenInWorktree(unrelatedWt); len(got) != 0 {
			t.Fatalf("ActiveChildrenInWorktree(unrelatedWt) = %+v, want empty", got)
		}
		if delta := evalSymlinksCount() - beforeUnrelated; delta != 1 {
			t.Fatalf("ActiveChildrenInWorktree(unrelatedWt) eval_symlinks delta=%d want 1", delta)
		}
		if !h.runner.isParked(id1) {
			t.Fatalf("unrelated query unparked %s", id1)
		}

		if got := h.runner.ActiveChildrenInWorktree(realWt); len(got) != 1 || got[0].Address != AgentAddress(id1) {
			t.Fatalf("ActiveChildrenInWorktree(realWt) = %+v, want [%s]", got, AgentAddress(id1))
		}
		if h.runner.isParked(id1) || !h.runner.residentConv(id1) {
			t.Fatalf("matching ActiveChildrenInWorktree did not unpark %s", id1)
		}

		// Second child checks CheckoutReleased on a runtime-parked child.
		id2 := spawnAndPark("finish-two")
		clk.advance(2 * time.Second)
		releasedAt := clk.Now()
		if err := wsgit.RecordWorktreeRelease(realWt, releasedAt); err != nil {
			t.Fatal(err)
		}
		rel := h.runner.CheckoutReleased(realWt, releasedAt, false)
		if len(rel) != 2 {
			t.Fatalf("CheckoutReleased(realWt) = %+v, want 2 closed children (%s, %s)", rel, AgentAddress(id1), AgentAddress(id2))
		}
		foundID2 := false
		for _, entry := range rel {
			if entry.State != AgentClosed {
				t.Fatalf("CheckoutReleased(realWt) entry = %+v, want closed", entry)
			}
			if entry.Address == AgentAddress(id2) {
				foundID2 = true
			}
		}
		if !foundID2 {
			t.Fatalf("CheckoutReleased(realWt) = %+v did not include %s", rel, AgentAddress(id2))
		}
		if h.runner.isParked(id2) {
			t.Fatalf("CheckoutReleased left %s parked", id2)
		}
	})
}

// TestParkedOccupancyAbsentPathCreatedLater verifies decision (01): an
// unresolved binding path at loadParked retains "" in closedIndex and is
// re-resolved on later occupancy queries once created under a symlinked
// ancestor.
func TestParkedOccupancyAbsentPathCreatedLater(t *testing.T) {
	base := t.TempDir()
	realDir := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real")))
	alias := filepath.Join(base, "alias")
	mustSymlinkOrSkip(t, realDir, alias)

	missingAlias := filepath.Join(alias, "missing-wt")
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	created := time.Unix(1700000300, 0).UTC()
	r.loadParked(parkedTestRecord("absent-parked", missingAlias, "", created))

	r.mu.Lock()
	s := r.closedIndex["absent-parked"]
	r.mu.Unlock()
	if s.worktreeRoot != "" || s.worktreeCwd != "" {
		t.Fatalf("absent path retained root=%q cwd=%q, want empty", s.worktreeRoot, s.worktreeCwd)
	}

	// Before the directory exists, EvalSymlinks fails (not memoized) and
	// the cleaned alias spelling does not match canonical realDir.
	beforeAbsent := evalSymlinksCount()
	if got := r.boundParkedConvs(realDir); len(got) != 0 {
		t.Fatalf("boundParkedConvs(realDir) before mkdir = %d, want 0", len(got))
	}
	if delta := evalSymlinksCount() - beforeAbsent; delta != 2 {
		t.Fatalf("absent slot boundParkedConvs eval_symlinks delta=%d want 2", delta)
	}
	if !r.isParked("absent-parked") {
		t.Fatal("absent-parked was unparked before directory existed")
	}

	// Create the directory under the symlink target; the next occupancy query
	// re-resolves the "" slot to realDir/missing-wt and matches realDir.
	mustMkdirAll(t, filepath.Join(realDir, "missing-wt"))
	got := r.ActiveChildrenInWorktree(realDir)
	if len(got) != 1 || got[0].Address != AgentAddress("absent-parked") {
		t.Fatalf("ActiveChildrenInWorktree(realDir) after mkdir = %+v, want [absent-parked]", got)
	}
	if r.isParked("absent-parked") || !r.residentConv("absent-parked") {
		t.Fatal("absent-parked did not unpark after directory creation")
	}
}

// TestParkedOccupancyRetargetedSymlinkKeepsRetainedTargetUntilUnpark verifies
// decision (02): a resolved parked binding keeps its load-time symlink target
// across symlink retargeting until unpark refreshes it, matching
// WorktreeChildrenSnapshot.
func TestParkedOccupancyRetargetedSymlinkKeepsRetainedTargetUntilUnpark(t *testing.T) {
	base := t.TempDir()
	targetA := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "targetA")))
	targetB := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "targetB")))
	alias := filepath.Join(base, "alias")
	mustSymlinkOrSkip(t, targetA, alias)

	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	created := time.Unix(1700000400, 0).UTC()
	r.loadParked(parkedTestRecord("retarget", alias, "", created))

	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetB, alias); err != nil {
		t.Fatal(err)
	}

	if snapB := r.WorktreeChildrenSnapshot(targetB); len(snapB) != 0 {
		t.Fatalf("WorktreeChildrenSnapshot(targetB) = %+v, want empty", snapB)
	}
	if snapA := r.WorktreeChildrenSnapshot(targetA); len(snapA) != 1 || snapA[0].Address != AgentAddress("retarget") {
		t.Fatalf("WorktreeChildrenSnapshot(targetA) = %+v, want [retarget]", snapA)
	}

	if gotB := r.ActiveChildrenInWorktree(targetB); len(gotB) != 0 {
		t.Fatalf("ActiveChildrenInWorktree(targetB) = %+v, want empty", gotB)
	}
	if !r.isParked("retarget") || r.residentConv("retarget") {
		t.Fatal("retargeted targetB query unparked retarget")
	}
	if snapA := r.WorktreeChildrenSnapshot(targetA); len(snapA) != 1 || snapA[0].Address != AgentAddress("retarget") {
		t.Fatalf("WorktreeChildrenSnapshot(targetA) after B query = %+v, want [retarget]", snapA)
	}

	gotA := r.ActiveChildrenInWorktree(targetA)
	if len(gotA) != 1 || gotA[0].Address != AgentAddress("retarget") {
		t.Fatalf("ActiveChildrenInWorktree(targetA) = %+v, want [retarget]", gotA)
	}
	if r.isParked("retarget") || !r.residentConv("retarget") {
		t.Fatal("targetA query did not unpark retarget")
	}

	// Unparking re-resolved alias -> targetB on the now-resident conversation.
	if gotA2 := r.ActiveChildrenInWorktree(targetA); len(gotA2) != 0 {
		t.Fatalf("ActiveChildrenInWorktree(targetA) after unpark = %+v, want empty", gotA2)
	}
	if gotB2 := r.ActiveChildrenInWorktree(targetB); len(gotB2) != 1 || gotB2[0].Address != AgentAddress("retarget") {
		t.Fatalf("ActiveChildrenInWorktree(targetB) after unpark = %+v, want [retarget]", gotB2)
	}
}

// TestParkedOccupancySnapshotUnchangedForUnresolvedBinding verifies decision
// (03): WorktreeChildrenSnapshot still matches unresolved parked bindings using
// their trimmed+cleaned record spelling, preserves Cwd output, and performs zero
// file I/O.
func TestParkedOccupancySnapshotUnchangedForUnresolvedBinding(t *testing.T) {
	base := t.TempDir()
	sep := string(filepath.Separator)
	missingRoot := base + sep + "missing-dir" + sep + ".." + sep + "missing-wt"
	cleanedRoot := filepath.Clean(missingRoot)
	missingCwd := base + sep + "other-dir" + sep + ".." + sep + "missing-wt-cwd" + sep + "sub" + sep + ".." + sep + "work"
	cleanedCwd := filepath.Clean(missingCwd)
	unrelated := filepath.Join(base, "unrelated-missing")

	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	created := time.Unix(1700000500, 0).UTC()
	recByRoot := parkedTestRecord("pad-root", "  "+missingRoot+" \t ", "", created)
	recByCwd := parkedTestRecord("pad-cwd", "  "+unrelated+"  ", "\t "+missingCwd+"  ", created.Add(time.Second))
	r.loadParked(recByRoot)
	r.loadParked(recByCwd)

	r.mu.Lock()
	sRoot := r.closedIndex["pad-root"]
	sCwd := r.closedIndex["pad-cwd"]
	r.mu.Unlock()
	if sRoot.worktreeRoot != "" || sRoot.worktreeCwd != "" || sCwd.worktreeRoot != "" || sCwd.worktreeCwd != "" {
		t.Fatalf("unresolved bindings retained paths: root=%+v cwd=%+v", sRoot, sCwd)
	}

	before := totalFileIOCount()
	snapRoot := r.WorktreeChildrenSnapshot(" " + cleanedRoot + " ")
	snapCwd := r.WorktreeChildrenSnapshot(cleanedCwd)
	snapNone := r.WorktreeChildrenSnapshot(filepath.Join(base, "nowhere"))
	delta := totalFileIOCount() - before

	if delta != 0 {
		t.Fatalf("WorktreeChildrenSnapshot performed %d file operations, want 0", delta)
	}
	if len(snapRoot) != 1 || snapRoot[0].Address != AgentAddress("pad-root") || snapRoot[0].State != AgentWaiting || snapRoot[0].Cwd != "" {
		t.Fatalf("snapRoot = %+v, want [pad-root waiting empty Cwd]", snapRoot)
	}
	if len(snapCwd) != 1 || snapCwd[0].Address != AgentAddress("pad-cwd") || snapCwd[0].State != AgentWaiting || snapCwd[0].Cwd != recByCwd.Cwd {
		t.Fatalf("snapCwd = %+v, want [pad-cwd waiting Cwd=%q]", snapCwd, recByCwd.Cwd)
	}
	if len(snapNone) != 0 {
		t.Fatalf("snapNone = %+v, want empty", snapNone)
	}
}

// TestParkedOccupancyFallbackWithoutClosedIndex verifies that a parked ID
// inserted into r.closed + r.parked without a closedIndex entry still resolves
// via the per-query memoized fallback in boundParkedConvs.
func TestParkedOccupancyFallbackWithoutClosedIndex(t *testing.T) {
	base := t.TempDir()
	realRoot := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "real")))
	otherRoot := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "other")))
	unrelated := canonicalWorktreePath(mustMkdirAll(t, filepath.Join(base, "unrelated")))
	alias := filepath.Join(base, "alias")
	otherAlias := filepath.Join(base, "other-alias")
	mustSymlinkOrSkip(t, realRoot, alias)
	mustSymlinkOrSkip(t, otherRoot, otherAlias)

	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)

	now := time.Unix(1700000600, 0).UTC()
	recMatch := parkedTestRecord("no-index-match", alias, "", now)
	recOther1 := parkedTestRecord("no-index-other1", otherAlias, "", now)
	recOther2 := parkedTestRecord("no-index-other2", otherAlias, "", now)

	r.mu.Lock()
	r.parked = map[string]bool{}
	for _, rec := range []Record{recMatch, recOther1, recOther2} {
		r.closed[rec.ReplyID] = rec
		r.parked[rec.ReplyID] = true
		if _, ok := r.closedIndex[rec.ReplyID]; ok {
			r.mu.Unlock()
			t.Fatalf("unexpected closedIndex entry for %s", rec.ReplyID)
		}
	}
	r.mu.Unlock()

	// Three fallback records spanning two distinct alias strings (alias and
	// otherAlias) memoize to 2 EvalSymlinks calls for one non-matching scan.
	beforeNonMatch := evalSymlinksCount()
	if got := r.boundParkedConvs(unrelated); len(got) != 0 {
		t.Fatalf("boundParkedConvs(unrelated) = %d, want 0", len(got))
	}
	if delta := evalSymlinksCount() - beforeNonMatch; delta != 2 {
		t.Fatalf("fallback boundParkedConvs(unrelated) eval_symlinks delta=%d want 2", delta)
	}
	for _, id := range []string{"no-index-match", "no-index-other1", "no-index-other2"} {
		if !r.isParked(id) {
			t.Fatalf("non-matching fallback scan unparked %s", id)
		}
	}

	got := r.ActiveChildrenInWorktree(realRoot)
	if len(got) != 1 || got[0].Address != AgentAddress("no-index-match") {
		t.Fatalf("ActiveChildrenInWorktree(realRoot) = %+v, want [no-index-match]", got)
	}
	if r.isParked("no-index-match") || !r.residentConv("no-index-match") {
		t.Fatal("no-index-match was not unparked by matching occupancy query")
	}
	if !r.isParked("no-index-other1") || !r.isParked("no-index-other2") {
		t.Fatal("other fallback records were unexpectedly unparked")
	}
}
