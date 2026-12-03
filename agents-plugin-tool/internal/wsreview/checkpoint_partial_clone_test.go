package wsreview

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// shortTempDir avoids embedding long subtest names in Git paths so partial-clone
// promisor files stay well below Windows' 260-character MAX_PATH limit.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "wsrev-*")
	if err != nil {
		t.Fatalf("create short temp dir: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				_ = os.Chmod(path, 0o700)
			} else {
				_ = os.Chmod(path, 0o600)
			}
			return nil
		})
		_ = os.RemoveAll(dir)
	})
	return dir
}

func TestCheckpointStatusAtCommitPartialClone(t *testing.T) {
	fileURL := func(dir string) string {
		u := "file://" + filepath.ToSlash(dir)
		if !strings.HasPrefix(u, "file:///") {
			u = "file:///" + strings.TrimPrefix(u, "file://")
		}
		return u
	}
	requirePolicy := ResolveCheckpointPolicy(t.TempDir(), func(string) (string, bool) { return WatermarkRequire, true })

	t.Run("missing ledger blob fails open without lazy fetch", func(t *testing.T) {
		origin := shortTempDir(t)
		reviewTestInitRepoOnBranch(t, origin, "main")
		baseHead := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", "HEAD")))
		if err := Append(origin, Entry{Base: baseHead, Head: baseHead, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed origin ledger: %v", err)
		}
		reviewTestRunGit(t, origin, "add", filepath.ToSlash(filepath.Join("ai-docs", ledgerFileName)))
		reviewTestRunGit(t, origin, "commit", "-m", "commit ledger")
		tip := checkpointTestCommitFiles(t, origin, "large-change", map[string][]byte{
			"payload.txt": checkpointTestLines(defaultLinesThreshold + 50),
		})
		reviewTestRunGit(t, origin, "config", "uploadpack.allowFilter", "true")
		reviewTestRunGit(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")

		cloneDir := filepath.Join(shortTempDir(t), "clone")
		reviewTestRunGit(t, filepath.Dir(cloneDir), "clone", "--no-checkout", "--filter=blob:none", fileURL(origin), cloneDir)

		missingBefore := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if !strings.Contains(missingBefore, "?") {
			t.Fatalf("expected missing promisor blobs in partial clone, got: %q", missingBefore)
		}

		st := CheckpointStatusAtCommit(context.Background(), wsgit.ExecRunner{}, cloneDir, "main", tip, requirePolicy)
		if st.State != CheckpointMissing || st.Mode != WatermarkRequire || st.Nudge {
			t.Fatalf("missing ledger blob status = %+v, want CheckpointMissing in require mode", st)
		}

		missingAfter := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if missingAfter != missingBefore {
			t.Fatalf("CheckpointStatusAtCommit triggered a lazy fetch:\nbefore:\n%s\nafter:\n%s", missingBefore, missingAfter)
		}
	})

	t.Run("missing tree in treeless clone fails open without lazy fetch", func(t *testing.T) {
		origin := shortTempDir(t)
		reviewTestInitRepoOnBranch(t, origin, "main")
		baseHead := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", "HEAD")))
		if err := Append(origin, Entry{Base: baseHead, Head: baseHead, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed origin ledger: %v", err)
		}
		reviewTestRunGit(t, origin, "add", filepath.ToSlash(filepath.Join("ai-docs", ledgerFileName)))
		tip := checkpointTestCommitFiles(t, origin, "tip-with-ledger", map[string][]byte{
			"payload.txt": checkpointTestLines(defaultLinesThreshold + 50),
		})
		reviewTestRunGit(t, origin, "config", "uploadpack.allowFilter", "true")
		reviewTestRunGit(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")

		cloneDir := filepath.Join(shortTempDir(t), "clone")
		reviewTestRunGit(t, filepath.Dir(cloneDir), "clone", "--no-checkout", "--filter=tree:0", fileURL(origin), cloneDir)

		missingBefore := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--no-walk", "--filter=blob:none", "--objects", "--missing=print", "HEAD")))
		if !strings.Contains(missingBefore, "?") {
			t.Fatalf("expected missing tree in treeless partial clone, got: %q", missingBefore)
		}

		// Record every command and confirm the tree probe ran before any tip:path lookup.
		rec := &countingGitRunner{inner: wsgit.ExecRunner{Env: localOnlyGitEnv}}
		st := CheckpointStatusAtCommit(context.Background(), rec, cloneDir, "main", tip, requirePolicy)
		if st.State != CheckpointMissing || st.Mode != WatermarkRequire || st.Nudge {
			t.Fatalf("missing tree status = %+v, want CheckpointMissing in require mode", st)
		}
		for _, args := range rec.calls {
			if slices.Contains(args, tip+":ai-docs/"+ledgerFileName) {
				t.Fatalf("1-tip probe attempted tip:path lookup before tree guard failed: %v", rec.calls)
			}
		}

		missingAfter := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--no-walk", "--filter=blob:none", "--objects", "--missing=print", "HEAD")))
		if missingAfter != missingBefore {
			t.Fatalf("CheckpointStatusAtCommit lazy-fetched tree in treeless clone:\nbefore:\n%s\nafter:\n%s", missingBefore, missingAfter)
		}
	})

	t.Run("unrelated missing old blob preserves require gating when ledger and range blobs are local", func(t *testing.T) {
		origin := shortTempDir(t)
		reviewTestInitRepoOnBranch(t, origin, "main")
		checkpointTestCommitFiles(t, origin, "old-v1", map[string][]byte{"old-unrelated.txt": []byte("v1\n")})
		baseHead := checkpointTestCommitFiles(t, origin, "old-v2", map[string][]byte{"old-unrelated.txt": []byte("v2\n")})
		if err := Append(origin, Entry{Base: baseHead, Head: baseHead, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed origin ledger: %v", err)
		}
		reviewTestRunGit(t, origin, "add", filepath.ToSlash(filepath.Join("ai-docs", ledgerFileName)))
		tip := checkpointTestCommitFiles(t, origin, "tip-with-ledger-and-change", map[string][]byte{
			"changed.txt": checkpointTestLines(defaultLinesThreshold + 50),
		})
		reviewTestRunGit(t, origin, "config", "uploadpack.allowFilter", "true")
		reviewTestRunGit(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")

		ledgerBlob := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", tip+":ai-docs/"+ledgerFileName)))
		changedBlob := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", tip+":changed.txt")))

		cloneDir := filepath.Join(shortTempDir(t), "clone")
		reviewTestRunGit(t, filepath.Dir(cloneDir), "clone", "--no-checkout", "--filter=blob:none", fileURL(origin), cloneDir)
		reviewTestRunGit(t, cloneDir, "fetch", "origin", ledgerBlob, changedBlob)

		missingBefore := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if !strings.Contains(missingBefore, "?") {
			t.Fatalf("expected unrelated historical blobs to stay missing in partial clone, got: %q", missingBefore)
		}

		// Also verify core.abbrev=7 does not abbreviate diff --raw blob OIDs fed to rev-list.
		reviewTestRunGit(t, cloneDir, "config", "core.abbrev", "7")
		rec := &countingGitRunner{inner: wsgit.ExecRunner{Env: localOnlyGitEnv}}
		st := CheckpointStatusAtCommit(context.Background(), rec, cloneDir, "main", tip, requirePolicy)
		if st.State != CheckpointWarn || !st.Nudge || st.Mode != WatermarkRequire || st.LinesBehind != defaultLinesThreshold+50 || st.Frontier.Head != baseHead {
			t.Fatalf("CheckpointStatusAtCommit with local ledger+range = %+v, want CheckpointWarn in require mode with %d lines behind", st, defaultLinesThreshold+50)
		}
		sawNoAbbrevDiff := false
		for _, args := range rec.calls {
			if len(args) > 0 && args[0] == "diff" && slices.Contains(args, "--no-renames") {
				if !slices.Contains(args, "--no-abbrev") {
					t.Fatalf("partial-clone diff --raw call omitted --no-abbrev: %v", args)
				}
				sawNoAbbrevDiff = true
			}
		}
		if !sawNoAbbrevDiff {
			t.Fatalf("expected partial-clone diff --raw --no-abbrev probe call, saw: %v", rec.calls)
		}

		// Working-tree inspection over the same range must also compute and warn.
		if err := Append(cloneDir, Entry{Base: baseHead, Head: baseHead, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed working-tree ledger: %v", err)
		}
		wtStatus := CheckpointStatusWithPolicy(context.Background(), wsgit.ExecRunner{}, cloneDir, requirePolicy)
		if wtStatus.State != CheckpointWarn || !wtStatus.Nudge || wtStatus.LinesBehind != defaultLinesThreshold+50 {
			t.Fatalf("CheckpointStatusWithPolicy with local range = %+v, want CheckpointWarn", wtStatus)
		}

		missingAfter := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if missingAfter != missingBefore {
			t.Fatalf("partial clone fetched unrelated historical blobs:\nbefore:\n%s\nafter:\n%s", missingBefore, missingAfter)
		}
	})

	t.Run("missing old range blob fails open without lazy fetch even when ledger blob is local", func(t *testing.T) {
		origin := shortTempDir(t)
		reviewTestInitRepoOnBranch(t, origin, "main")
		baseHead := checkpointTestCommitFiles(t, origin, "base-tracked", map[string][]byte{"tracked.txt": []byte("v1\n")})
		if err := Append(origin, Entry{Base: baseHead, Head: baseHead, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed origin ledger: %v", err)
		}
		reviewTestRunGit(t, origin, "add", filepath.ToSlash(filepath.Join("ai-docs", ledgerFileName)))
		tip := checkpointTestCommitFiles(t, origin, "tip-tracked", map[string][]byte{
			"tracked.txt": checkpointTestLines(defaultLinesThreshold + 50),
		})
		reviewTestRunGit(t, origin, "config", "uploadpack.allowFilter", "true")
		reviewTestRunGit(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")

		ledgerBlob := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", tip+":ai-docs/"+ledgerFileName)))
		newTrackedBlob := strings.TrimSpace(string(reviewTestRunGitOutput(t, origin, "rev-parse", tip+":tracked.txt")))

		cloneDir := filepath.Join(shortTempDir(t), "clone")
		reviewTestRunGit(t, filepath.Dir(cloneDir), "clone", "--no-checkout", "--filter=blob:none", fileURL(origin), cloneDir)
		reviewTestRunGit(t, cloneDir, "fetch", "origin", ledgerBlob, newTrackedBlob)

		missingBefore := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if !strings.Contains(missingBefore, "?") {
			t.Fatalf("expected missing base blob in partial clone, got: %q", missingBefore)
		}

		st := CheckpointStatusAtCommit(context.Background(), wsgit.ExecRunner{}, cloneDir, "main", tip, requirePolicy)
		if !st.HasLedger || st.Frontier.Head != baseHead || st.State != CheckpointOK || st.Nudge || st.LinesBehind != 0 {
			t.Fatalf("CheckpointStatusAtCommit with missing old range blob = %+v, want HasLedger=true fail-open CheckpointOK", st)
		}

		missingAfter := strings.TrimSpace(string(reviewTestRunGitOutput(t, cloneDir, "rev-list", "--objects", "--missing=print", "HEAD")))
		if missingAfter != missingBefore {
			t.Fatalf("CheckpointStatusAtCommit lazy-fetched missing base blob:\nbefore:\n%s\nafter:\n%s", missingBefore, missingAfter)
		}
	})
}

type deadlineRecordingRunner struct {
	inner       wsgit.Runner
	calls       [][]string
	hasDeadline []bool
	deadlines   []time.Time
}

func (r *deadlineRecordingRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	cp := make([]string, len(args))
	copy(cp, args)
	r.calls = append(r.calls, cp)
	d, ok := ctx.Deadline()
	r.hasDeadline = append(r.hasDeadline, ok)
	r.deadlines = append(r.deadlines, d)
	return r.inner.RunGit(ctx, root, args...)
}

func TestCheckpointObjectsLocalFastPathAndBoundedTimeout(t *testing.T) {
	t.Run("non-partial clone skips rev-list history walk and bounds unbounded context", func(t *testing.T) {
		root := shortTempDir(t)
		reviewTestInitRepoOnBranch(t, root, "main")
		head := strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))
		if err := Append(root, Entry{Base: head, Head: head, Verdict: VerdictPass}); err != nil {
			t.Fatalf("seed ledger: %v", err)
		}
		reviewTestRunGit(t, root, "add", filepath.ToSlash(filepath.Join("ai-docs", ledgerFileName)))
		tip := checkpointTestCommit(t, root, "next")

		rec := &deadlineRecordingRunner{inner: wsgit.ExecRunner{Env: localOnlyGitEnv}}
		if !checkpointObjectsLocal(context.Background(), rec, root, tip) {
			t.Fatalf("checkpointObjectsLocal(1 tip) = false on non-partial clone")
		}
		if !checkpointObjectsLocal(context.Background(), rec, root, head, tip) {
			t.Fatalf("checkpointObjectsLocal(2 tips) = false on non-partial clone")
		}
		if len(rec.calls) != 2 {
			t.Fatalf("probe calls = %d (%v), want 2 fast config checks", len(rec.calls), rec.calls)
		}
		for i, args := range rec.calls {
			if len(args) < 2 || args[0] != "config" || args[1] != "--get-regexp" {
				t.Fatalf("call[%d] = %v, want git config --get-regexp fast path (no rev-list)", i, args)
			}
			if !rec.hasDeadline[i] {
				t.Fatalf("call[%d] had no bounded deadline on unbounded caller context", i)
			}
			if rem := time.Until(rec.deadlines[i]); rem <= 0 || rem > checkpointProbeTimeout+time.Second {
				t.Fatalf("call[%d] remaining deadline = %v, want in (0, %v]", i, rem, checkpointProbeTimeout)
			}
		}

		// A tighter caller deadline must be preserved rather than extended.
		tightCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		tightDeadline, _ := tightCtx.Deadline()
		recTight := &deadlineRecordingRunner{inner: wsgit.ExecRunner{Env: localOnlyGitEnv}}
		if !checkpointObjectsLocal(tightCtx, recTight, root, head, tip) {
			t.Fatalf("checkpointObjectsLocal with tight context = false")
		}
		if !recTight.hasDeadline[0] || !recTight.deadlines[0].Equal(tightDeadline) {
			t.Fatalf("tight deadline = %v, want preserved %v", recTight.deadlines[0], tightDeadline)
		}
	})

	t.Run("parseDiffRawBlobOIDs enforces full hex OIDs and skips gitlinks and zero OIDs", func(t *testing.T) {
		oidA := strings.Repeat("a", 40)
		oidB := strings.Repeat("b", 40)
		oidC := strings.Repeat("c", 64)
		subOld := strings.Repeat("4", 40)
		subNew := strings.Repeat("5", 40)
		zeros := strings.Repeat("0", 40)
		raw := strings.Join([]string{
			":000000 100644 " + zeros + " " + oidA + " A", "added.txt",
			":100644 000000 " + oidB + " " + zeros + " D", "deleted.txt",
			":100644 100755 " + oidA + " " + oidA + " M", "chmod.txt",
			":160000 160000 " + subOld + " " + subNew + " M", "submod",
			":100644 160000 " + oidC + " " + subNew + " T", "typechange",
		}, "\x00") + "\x00"
		got, err := parseDiffRawBlobOIDs([]byte(raw))
		if err != nil {
			t.Fatalf("parseDiffRawBlobOIDs error: %v", err)
		}
		want := []string{oidA, oidB, oidC}
		if !slices.Equal(got, want) {
			t.Fatalf("parseDiffRawBlobOIDs = %v, want %v", got, want)
		}

		abbreviated := ":000000 100644 " + zeros + " abcdef1 A\x00short.txt\x00"
		if _, err := parseDiffRawBlobOIDs([]byte(abbreviated)); err == nil {
			t.Fatalf("parseDiffRawBlobOIDs accepted abbreviated OID")
		}
	})

	t.Run("parseGitConfigBool matches canonical git boolean rules", func(t *testing.T) {
		for _, truthy := range []string{"true", "YES", "On", "1", "2", "-1", "0x2a"} {
			if !parseGitConfigBool(truthy) {
				t.Errorf("parseGitConfigBool(%q) = false, want true", truthy)
			}
		}
		for _, falsy := range []string{"", "   ", "false", "NO", "off", "0", "-0", "invalid"} {
			if parseGitConfigBool(falsy) {
				t.Errorf("parseGitConfigBool(%q) = true, want false", falsy)
			}
		}
	})
}
