package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

type watermarkTemplate struct {
	root     string
	frontier string
}

func watermarkFixture(t *testing.T, target string) (root, branch, frontier string) {
	t.Helper()
	branch = "impl/" + target + "/watermark"
	if envKey, ok := testGitEnvKey("watermarkFixture:" + target); ok {
		tpl := cachedTestFixture(t, envKey, func(t *testing.T) watermarkTemplate {
			tplRoot := newTestTemplateDir(t, "ws-mcp-watermark-tpl-")
			initGitRepoAt(t, tplRoot)
			tplFrontier := seedWatermarkFixtureRepo(t, tplRoot, target, branch)
			return watermarkTemplate{root: tplRoot, frontier: tplFrontier}
		})
		root = t.TempDir()
		copyTestTree(t, tpl.root, root)
		refreshCopiedGitIndex(t, root)
		return root, branch, tpl.frontier
	}
	root = initGitRepo(t)
	frontier = seedWatermarkFixtureRepo(t, root, target, branch)
	return root, branch, frontier
}

func seedWatermarkFixtureRepo(t *testing.T, root, target, branch string) (frontier string) {
	t.Helper()
	runGit(t, root, "switch", "-C", target)
	mustWrite(t, root, "AGENTS.md", "### Review Policy\nreview-track: "+target+"\n")
	mustWrite(t, root, "base.txt", "base\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	frontier = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "ai-docs/.review-ledger.md")
	runGit(t, root, "commit", "-m", "ledger baseline")
	reviewNudgeMergeCommit(t, root, target, "landed-feature", "feature.txt", "one\ntwo\n")
	runGit(t, root, "switch", "-c", branch)
	mustWrite(t, root, "candidate.txt", "candidate\n")
	runGit(t, root, "add", "candidate.txt")
	runGit(t, root, "commit", "-m", "candidate")
	mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 1\nlines: 5000\n")
	return frontier
}

func watermarkLookup(mode string) wsreview.PolicyLookup {
	return func(key string) (string, bool) { return mode, key == wsconfig.ItemReviewWatermarkMode }
}

func watermarkMerge(t *testing.T, root, branch string, ack implMergeAcknowledgement, lookup wsreview.PolicyLookup) (implMergeResult, error) {
	t.Helper()
	return mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", mergeMessage(), ack, nil, mergeSizeGuard{}, lookup)
}

func TestWatermarkMergeBoundariesAndModes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mode, file string
		blocked          bool
	}{
		{"merge exact", "require", "merges: 1\nlines: 5000\n", true},
		{"merge below", "require", "merges: 2\nlines: 5000\n", false},
		{"line exact", "require", "merges: 10\nlines: 2\n", true},
		{"line below", "require", "merges: 10\nlines: 3\n", false},
		{"legacy exact", "require", "staleness: 1 commits\n", true},
		{"nudge", "nudge", "merges: 1\n", false},
		{"off", "off", "merges: 1\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, branch, frontier := watermarkFixture(t, "develop")
			mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\n"+tc.file)
			source := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", branch)))
			target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "develop")))
			r, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{}, watermarkLookup(tc.mode))
			if err != nil {
				t.Fatal(err)
			}
			if tc.blocked {
				if r.Status != "policy_blocked" || r.SourceOID != source || r.TargetOID != target {
					t.Fatalf("result=%+v", r)
				}
				d := requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
				for _, want := range []string{frontier, "threshold", "develop", "debt-reset", "unreviewed"} {
					if !strings.Contains(d.Reason+d.Resolution, want) {
						t.Fatalf("diagnostic missing %s: %+v", want, d)
					}
				}
				for _, ref := range []string{"HEAD", branch, "develop"} {
					want := source
					if ref == "develop" {
						want = target
					}
					if got := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", ref))); got != want {
						t.Fatalf("%s moved: %s", ref, got)
					}
				}
			} else if r.Status != "merged" {
				t.Fatalf("result=%+v", r)
			}
		})
	}
}

func TestWatermarkMergeUsesCommittedTargetLedger(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"stale checkout", "uncommitted stamp", "missing target ledger", "non-track"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			root, branch, _ := watermarkFixture(t, "develop")
			target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "develop")))
			switch state {
			case "stale checkout":
				runGit(t, root, "switch", "develop")
				if err := wsreview.Append(root, wsreview.Entry{Base: target, Head: target, Verdict: wsreview.VerdictPass}); err != nil {
					t.Fatal(err)
				}
				runGit(t, root, "add", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "sweep stamp")
				runGit(t, root, "switch", branch)
			case "uncommitted stamp":
				if err := wsreview.Append(root, wsreview.Entry{Base: target, Head: target, Verdict: wsreview.VerdictPass}); err != nil {
					t.Fatal(err)
				}
			case "missing target ledger":
				runGit(t, root, "switch", "develop")
				runGit(t, root, "rm", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "remove ledger")
				runGit(t, root, "switch", branch)
			case "non-track":
				mustWrite(t, root, "AGENTS.md", "### Review Policy\nreview-track: other\n")
			}
			r, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{}, watermarkLookup("require"))
			if err != nil {
				t.Fatal(err)
			}
			if state == "uncommitted stamp" {
				if r.Status != "policy_blocked" {
					t.Fatalf("uncommitted stamp cleared gate: %+v", r)
				}
				requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
			} else if r.Status != "merged" {
				t.Fatalf("result=%+v", r)
			}
		})
	}
}

func TestWatermarkOverrideStrictValidation(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"require", "nudge", "non-track"} {
		for _, kind := range []string{"missing reason", "blank reason", "missing pins", "source moved", "target moved"} {
			t.Run(mode+"/"+kind, func(t *testing.T) {
				t.Parallel()
				root, branch, _ := watermarkFixture(t, "develop")
				source := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", branch)))
				target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "develop")))
				ack := implMergeAcknowledgement{WatermarkOverride: true, Reason: "approved hotfix", ExpectedSourceOID: source, ExpectedTargetOID: target}
				want := "watermark_reason_required"
				switch kind {
				case "missing reason":
					ack.Reason = ""
				case "blank reason":
					ack.Reason = " \t "
				case "missing pins":
					ack.ExpectedSourceOID = ""
					want = "expected_oids_required"
				case "source moved":
					ack.ExpectedSourceOID = target
					want = "source_changed"
				case "target moved":
					ack.ExpectedTargetOID = source
					want = "target_changed"
				}
				if mode == "non-track" {
					mustWrite(t, root, "AGENTS.md", "### Review Policy\nreview-track: other\n")
				}
				r, err := watermarkMerge(t, root, branch, ack, watermarkLookup(mode))
				if err != nil || r.Status != "policy_blocked" || r.SourceOID != source || r.TargetOID != target {
					t.Fatalf("result=%+v err=%v", r, err)
				}
				requireMergeDiagnostic(t, r, want, "must_resolve")
			})
		}
	}
}

func TestWatermarkOverrideAuditAndUnused(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"require", "nudge"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			root, branch, _ := watermarkFixture(t, "develop")
			source := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", branch)))
			target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "develop")))
			before, _ := os.ReadFile(wsreview.LedgerPath(root))
			r, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{WatermarkOverride: true, Reason: "  approved hotfix  ", ExpectedSourceOID: source, ExpectedTargetOID: target}, watermarkLookup(mode))
			if err != nil || r.Status != "merged" {
				t.Fatalf("result=%+v err=%v", r, err)
			}
			code := "watermark_override_unused"
			if mode == "require" {
				code = "review_watermark_override"
			}
			d := requireMergeDiagnostic(t, r, code, "advisory")
			message := string(runGitOutput(t, root, "log", "-1", "--format=%B"))
			if mode == "require" && (!strings.Contains(message, "review watermark override: approved hotfix (1 merges, 2 net lines behind develop)") || !strings.Contains(d.Reason, "approved hotfix")) {
				t.Fatalf("missing audit: %s %+v", message, d)
			}
			after, _ := os.ReadFile(wsreview.LedgerPath(root))
			if string(after) != string(before) {
				t.Fatal("override wrote ledger")
			}
		})
	}
}

func TestWatermarkAndReleaseOverridesAreIndependent(t *testing.T) {
	t.Parallel()
	root, branch, _ := watermarkFixture(t, "main")
	source := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", branch)))
	target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "main")))
	for _, ack := range []implMergeAcknowledgement{
		{ReleaseTargetOverride: true, ExpectedSourceOID: source, ExpectedTargetOID: target},
		{WatermarkOverride: true, Reason: "approved", ExpectedSourceOID: source, ExpectedTargetOID: target},
	} {
		r, err := watermarkMerge(t, root, branch, ack, watermarkLookup("require"))
		if err != nil || r.Status != "policy_blocked" {
			t.Fatalf("result=%+v err=%v", r, err)
		}
		if ack.ReleaseTargetOverride {
			requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
		} else {
			requireMergeDiagnostic(t, r, "release_target", "overrideable")
		}
	}
}

func TestWatermarkMCPMergeStructuredRefusal(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root, branch, _ := watermarkFixture(t, "develop")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	args := map[string]any{"branch": branch, "title": "merge(test): gated", "ai_context": []string{"Exercise explicit require."}, "format": "json"}
	// Root-aware calls retain their mandatory authentication boundary.
	keyless := callToolOnce(t, s, 1, "git.merge", args)
	if !toolIsError(t, keyless) || !strings.Contains(toolText(t, keyless), "mandatory_session_key") {
		t.Fatalf("keyless merge must not bypass authentication: %s", keyless)
	}
	key, _ := parseLoginResponse(t, callLogin(t, s, 2, root, nil))
	args["session_key"] = key
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemReviewWatermarkMode, "require", wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	resp := callToolOnce(t, s, 3, "git.merge", args)
	if toolIsError(t, resp) {
		t.Fatalf("expected structured non-error refusal: %s", resp)
	}
	var r implMergeResult
	if err := json.Unmarshal([]byte(toolText(t, resp)), &r); err != nil {
		t.Fatal(err)
	}
	if r.Status != "policy_blocked" || !validMergeOID(r.SourceOID) || !validMergeOID(r.TargetOID) {
		t.Fatalf("result=%+v", r)
	}
	requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
}

// Explicit require retains the pre-merge refusal independently of the default.
func TestWatermarkExplicitPolicyRequiresReview(t *testing.T) {
	t.Parallel()
	root, branch, _ := watermarkFixture(t, "develop")
	r, err := watermarkMerge(t, root, branch, implMergeAcknowledgement{}, watermarkLookup("require"))
	if err != nil || r.Status != "policy_blocked" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
}

func TestWatermarkLandedMergeHandoffMatrix(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, mode, setup, want string
	}{
		{"below", "merges: 3\nlines: 5000\n", "", "", ""},
		{"exact landed crossing", "merges: 2\nlines: 5000\n", "", "", "review_watermark_sweep"},
		{"already due", "merges: 1\nlines: 5000\n", "", "", "review_watermark_sweep"},
		{"line OR crossing", "merges: 99\nlines: 3\n", "", "", "review_watermark_sweep"},
		{"legacy crossing", "staleness: 5 commits\n", "", "", "review_watermark_sweep"},
		{"exclusions", "merges: 1\nlines: 1\nexclude: feature.txt\nexclude: candidate.txt\n", "", "", ""},
		{"missing baseline", "merges: 1\nlines: 1\n", "", "missing", ""},
		{"off", "merges: 1\nlines: 1\n", "off", "", ""},
		{"non-track", "merges: 1\nlines: 1\n", "", "non-track", ""},
		{"release", "merges: 1\nlines: 1\n", "", "release", ""},
		{"generic promotion", "merges: 2\nlines: 5000\n", "", "generic", "review_watermark_sweep"},
		{"conflicted", "merges: 1\nlines: 1\n", "", "conflict", ""},
		{"diverged frontier", "merges: 1\nlines: 1\n", "", "diverged", "review_watermark_diverged"},
		{"ancestry inspection error", "merges: 1\nlines: 1\n", "", "ancestry-error", "review_watermark_diverged"},
		{"explicit nudge", "merges: 2\nlines: 5000\n", "nudge", "", "review_watermark_sweep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			track := "develop"
			if tc.setup == "release" {
				track = "main"
			}
			root, branch, frontier := watermarkFixture(t, track)
			mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\n"+tc.config)
			switch tc.setup {
			case "missing":
				runGit(t, root, "rm", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "remove baseline")
			case "non-track":
				mustWrite(t, root, "AGENTS.md", "### Review Policy\nreview-track: other\n")
			case "generic":
				runGit(t, root, "branch", "-m", branch, "feature/promotion")
				branch = "feature/promotion"
			case "conflict":
				mustWrite(t, root, "base.txt", "source change\n")
				runGit(t, root, "commit", "-am", "source conflict")
				runGit(t, root, "switch", track)
				mustWrite(t, root, "base.txt", "target change\n")
				runGit(t, root, "commit", "-am", "target conflict")
				runGit(t, root, "switch", branch)
			case "diverged":
				// Related rewritten history must still produce warn; an unrelated root
				// would fail open during merge-base inspection before the ancestry guard.
				runGit(t, root, "switch", "-c", "rewritten-frontier", frontier)
				mustWrite(t, root, "rewritten.txt", "rewritten\n")
				runGit(t, root, "add", "rewritten.txt")
				runGit(t, root, "commit", "-m", "rewritten review head")
				frontier = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
				runGit(t, root, "switch", branch)
				if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
					t.Fatal(err)
				}
				runGit(t, root, "add", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "retain rewritten frontier")
			}
			before := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", track)))
			ack := implMergeAcknowledgement{}
			if tc.setup == "release" {
				ack.ReleaseTargetOverride = true
				ack.ExpectedSourceOID = strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", branch)))
				ack.ExpectedTargetOID = before
			}
			var lookup wsreview.PolicyLookup
			if tc.mode != "" {
				lookup = watermarkLookup(tc.mode)
			}
			var runner wsgit.Runner = wsgit.ExecRunner{}
			if tc.setup == "ancestry-error" {
				runner = watermarkAncestryErrorRunner{}
			}
			r, err := mergeImplBranch(context.Background(), root, runner, branch, track, mergeMessage(), ack, nil, mergeSizeGuard{}, lookup)
			wantStatus := "merged"
			if tc.setup == "conflict" {
				wantStatus = "conflict"
			}
			if err != nil || r.Status != wantStatus {
				t.Fatalf("result=%+v err=%v", r, err)
			}
			handoffs := 0
			for _, d := range r.Diagnostics {
				if d.Code != "review_watermark_sweep" && d.Code != "review_watermark_diverged" {
					continue
				}
				handoffs++
				if d.Code != tc.want || d.Classification != "advisory" {
					t.Fatalf("unexpected handoff: %+v", d)
				}
				if !validMergeOID(frontier) || !validMergeOID(r.Commit) {
					t.Fatalf("range must use full SHAs: %s..%s", frontier, r.Commit)
				}
				if tc.want == "review_watermark_sweep" {
					for _, want := range []string{frontier + ".." + r.Commit, "Serial:", "Parallel route or parallel-worktree mode:", "Stamp: return", "First record review.stamp(base: " + frontier + ", head: " + r.Commit + `, verdict: "claimed") on ` + track + " and commit it", "even while earlier claimed sweeps run"} {
						if !strings.Contains(d.Resolution, want) {
							t.Fatalf("missing %q: %+v", want, d)
						}
					}
					if strings.Contains(d.Resolution, frontier+".."+track) {
						t.Fatalf("moving range: %+v", d)
					}
				} else {
					if strings.Contains(d.Reason+d.Resolution, "..") {
						t.Fatalf("diverged frontier named a sweep range: %+v", d)
					}
					for _, want := range []string{"Stop and ask the user", "approval", "debt-reset", "unreviewed"} {
						if !strings.Contains(d.Resolution, want) {
							t.Fatalf("missing %q: %+v", want, d)
						}
					}
					status := wsreview.CheckpointStatusAtCommit(context.Background(), wsgit.ExecRunner{}, root, track, r.Commit, wsreview.ResolveCheckpointPolicy(root, lookup))
					if status.State != wsreview.CheckpointWarn {
						t.Fatalf("diverged fixture did not reach warn: %+v", status)
					}
				}
			}
			wantCount := 0
			if tc.want != "" {
				wantCount = 1
			}
			if handoffs != wantCount {
				t.Fatalf("want %d handoffs, got %+v", wantCount, r.Diagnostics)
			}
			tip := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", track)))
			if wantStatus == "merged" {
				if tip != r.Commit || tip == before {
					t.Fatalf("handoff must follow landing: before=%s tip=%s result=%+v", before, tip, r)
				}
			} else if tip != before {
				t.Fatalf("conflict moved target: %s", tip)
			}
		})
	}
}

// Fault only the post-landing ancestry inspection; metric calculation and
// landing still run against real Git objects.
type watermarkAncestryErrorRunner struct{}

func (watermarkAncestryErrorRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) >= 2 && args[0] == "merge-base" && args[1] == "--is-ancestor" {
		return nil, errors.New("ancestry inspection unavailable")
	}
	return (wsgit.ExecRunner{}).RunGit(ctx, root, args...)
}
