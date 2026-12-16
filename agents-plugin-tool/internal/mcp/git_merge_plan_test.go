package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

type mergePlanFixture struct {
	t    *testing.T
	root string
	base string
}

func newMergePlanFixture(t *testing.T, files map[string]string) mergePlanFixture {
	t.Helper()
	// GIT_CONFIG_GLOBAL / GIT_CONFIG_NOSYSTEM come from TestMain (temp gitconfig
	// holding at most init.defaultBranch, which `init -b develop` overrides), so
	// tests on this fixture may run under t.Parallel().
	f := mergePlanFixture{t: t, root: t.TempDir()}
	f.git("init", "-q", "-b", "develop")
	f.git("config", "user.email", "fixture@example.test")
	f.git("config", "user.name", "Fixture")
	f.commit(files)
	f.base = f.git("rev-parse", "HEAD")
	return f
}

func (f mergePlanFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f mergePlanFixture) write(path, body string) {
	f.t.Helper()
	abs := filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(body), 0644); err != nil {
		f.t.Fatal(err)
	}
}

func (f mergePlanFixture) commit(files map[string]string) {
	f.t.Helper()
	for path, body := range files {
		f.write(path, body)
	}
	f.git("add", "--all")
	f.git("commit", "-qm", "fixture", "--allow-empty")
}

func (f mergePlanFixture) branch(name string, files map[string]string) {
	f.t.Helper()
	f.git("switch", "-qc", name, f.base)
	f.commit(files)
}

func (f mergePlanFixture) plan(req mergePlanRequest) mergePlanResult {
	f.t.Helper()
	result, err := planGitMerges(context.Background(), f.root, os.Environ(), req)
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f mergePlanFixture) snapshot() map[string]string {
	f.t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(f.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		state[path] = fmt.Sprintf("%x %d", sha256.Sum256(data), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

func TestGitMergePlanWaveAndConflictEvidence(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{"left": "base\n", "right": "base\n", "shared": "a\nb\nc\nd\ne\n"})
	f.branch("a", map[string]string{"left": "A\n", "shared": "A\nb\nc\nd\ne\n"})
	f.branch("b", map[string]string{"left": "B\n", "right": "B\n", "shared": "a\nb\nc\nd\nB\n"})
	f.branch("c", map[string]string{"right": "C\n"})
	f.branch("d", map[string]string{"only-d": "D"})
	f.branch("e", map[string]string{"only-e": "E"})
	f.git("branch", "contained", f.base)
	f.git("branch", "impl/other/feature", "a")
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{"left": "target\n", "right": "target\n", "shared": "a\nb\nT\nd\ne\n"})
	f.write("staged", "staged")
	f.git("add", "staged")
	f.write("staged", "dirty too")
	before := f.snapshot()
	req := mergePlanRequest{branches: []string{"e", "c", "b", "a", "d", "contained", "missing", "impl/other/feature"}, overlaps: true}
	result := f.plan(req)
	if after := f.snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("planner changed checkout or Git repository")
	}
	if !slices.Equal(result.Plan.CleanWave, []string{"d", "e"}) {
		t.Fatalf("wave: %+v", result.Plan)
	}
	if len(result.Plan.Clusters) != 1 || !slices.Equal(result.Plan.Clusters[0].Branches, []string{"a", "b", "c"}) ||
		!slices.Equal(result.Plan.Clusters[0].ConflictFiles, []string{"left", "right"}) ||
		!slices.Equal(result.Plan.Clusters[0].RecommendedOrder, []string{"a", "c", "b"}) {
		t.Fatalf("transitive conflicts: %+v", result.Plan.Clusters)
	}
	if len(result.Plan.Skipped) != 3 || result.Plan.Skipped[0].Reason != "already_merged" || result.Plan.Skipped[1].Reason != "missing" || result.Plan.Skipped[2].Reason != "target_mismatch" {
		t.Fatalf("skips: %+v", result.Plan.Skipped)
	}
	if len(result.PairwiseConflicts) != 2 || len(result.PairwiseOverlaps) != 1 ||
		!slices.Equal(result.PairwiseOverlaps[0].Files, []string{"shared"}) ||
		!slices.Equal(result.Branches[3].TargetOverlaps, []string{"shared"}) {
		t.Fatalf("overlaps and conflicts: %+v", result)
	}
	req.overlaps = false
	without := f.plan(req)
	if len(without.PairwiseOverlaps) != 0 || len(without.Branches[3].TargetOverlaps) != 0 ||
		!reflect.DeepEqual(result.Plan, without.Plan) {
		t.Fatalf("overlap suppression changed plan: %+v", without)
	}
}

func TestGitMergePlanMissingNonLocalRefHints(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{"file": "base\n"})
	f.git("update-ref", "refs/remotes/origin/source", f.base)

	for _, tc := range []struct {
		name string
		want string
	}{
		{name: f.base, want: "resolves to a commit"},
		{name: "origin/source", want: "resolves to a remote-tracking ref"},
		{name: "origin/missing", want: "looks like a remote-tracking ref"},
		{name: "deadbeef", want: "looks like a commit SHA"},
	} {
		result := f.plan(mergePlanRequest{branches: []string{tc.name}})
		if len(result.Branches) != 1 || result.Branches[0].TargetStatus != "missing" {
			t.Fatalf("%q status changed: %+v", tc.name, result.Branches)
		}
		if len(result.Plan.Skipped) != 1 {
			t.Fatalf("%q skips: %+v", tc.name, result.Plan.Skipped)
		}
		reason := result.Plan.Skipped[0].Reason
		if !strings.Contains(reason, "git.merge_plan requires local branch names (refs/heads/*)") || !strings.Contains(reason, tc.want) {
			t.Fatalf("%q reason: %q", tc.name, reason)
		}
	}
}

func TestGitMergePlanSerialIntegrationAndBatches(t *testing.T) {
	t.Parallel()

	f := newMergePlanFixture(t, map[string]string{"shared": "start\n", "left": "base\n", "right": "base\n"})
	f.branch("a-left", map[string]string{"left": "source\n"})
	f.branch("b-right", map[string]string{"right": "source\n"})
	f.branch("c-overlap", map[string]string{"shared": "same\n"})
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{"left": "target\n", "right": "target\n", "shared": "same\n"})
	req := mergePlanRequest{branches: []string{"b-right", "c-overlap", "a-left"}, overlaps: true}
	first := f.plan(req)
	if !slices.Equal(first.Plan.CleanWave, []string{"c-overlap"}) || !slices.Equal(first.Branches[1].TargetOverlaps, []string{"shared"}) {
		t.Fatalf("first: %+v", first)
	}
	f.git("merge", "-q", "--no-ff", "c-overlap")
	req.branches = []string{"a-left", "b-right"}
	replan := f.plan(req)
	clusters := replan.Plan.Clusters
	if first.TargetOID == replan.TargetOID || len(replan.Plan.CleanWave) != 0 || len(clusters) != 2 ||
		!slices.Equal(clusters[0].ParallelSafeWith, []string{clusters[1].ID}) ||
		!slices.Equal(clusters[1].ParallelSafeWith, []string{clusters[0].ID}) {
		t.Fatalf("post-wave replan: %+v", replan)
	}
	for _, branch := range req.branches {
		f.git("switch", "-q", branch)
		f.git("merge", "-q", "-X", "ours", "--no-ff", replan.TargetOID)
		check := f.plan(mergePlanRequest{target: "develop", branches: []string{branch}})
		if check.TargetOID != replan.TargetOID || !slices.Equal(check.Plan.CleanWave, []string{branch}) {
			t.Fatalf("repair verification: %+v", check)
		}
	}
	f.git("switch", "-q", "develop")
	f.git("merge", "-q", "--no-ff", "a-left")
	check := f.plan(mergePlanRequest{branches: []string{"b-right"}})
	if check.TargetOID == replan.TargetOID || !slices.Equal(check.Plan.CleanWave, []string{"b-right"}) {
		t.Fatalf("delegate must report the moved target: %+v", check)
	}
	f.git("merge", "-q", "--no-ff", "b-right")
	// Each batch branch adds one independent file to the same base.
	// Import them together without checking out and committing each tree.
	var branches []string
	var stream strings.Builder
	for i := 0; i < 33; i++ {
		name := fmt.Sprintf("batch-%02d", i)
		branches = append(branches, name)
		fmt.Fprintf(&stream, "commit refs/heads/%s\ncommitter Fixture <fixture@example.test> 1700000000 +0000\n", name)
		fmt.Fprintf(&stream, "data 8\nfixture\nfrom %s\nM 100644 inline %s\ndata 7\nchange\n\n", f.base, name)
	}
	cmd := exec.Command("git", "-C", f.root, "fast-import", "--quiet")
	cmd.Stdin = strings.NewReader(stream.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("import batch branches: %v: %s", err, out)
	}
	for _, n := range []int{10, 32} {
		t.Run(fmt.Sprintf("batch-%d", n), func(t *testing.T) {
			if n == 32 && testing.Short() {
				t.Skip("exhaustive pairwise planning and 32 consecutive merges; covered in -short by TestGitMergePlanSerialIntegrationAndBatches/batch-10")
			}
			f := mergePlanFixture{t: t, root: f.root, base: f.base}
			before := f.snapshot()
			plan := f.plan(mergePlanRequest{branches: branches[:n], overlaps: true})
			if after := f.snapshot(); !reflect.DeepEqual(before, after) {
				t.Fatalf("%d branches: planner changed repository files", n)
			}
			wantCalls := n*(n-1)/2 + 2*n - 1
			lines := strings.Count(formatMergePlan(plan), "\n") + 1
			if !slices.Equal(plan.Plan.CleanWave, branches[:n]) || plan.Diagnostics.MergeTreeCalls != wantCalls || lines >= 40 {
				t.Fatalf("%d branches: %+v (%d lines)", n, plan, lines)
			}
			t.Logf("%d branches: %d merge-tree calls, %d ms, %d text lines, 0 changed repository files", n, plan.Diagnostics.MergeTreeCalls, plan.Diagnostics.ElapsedMS, lines)
			if n != 32 {
				return
			}
			for _, branch := range plan.Plan.CleanWave {
				f.git("-c", "merge.directoryRenames=false", "merge", "-q", "--no-ff", branch)
			}
			last := f.plan(mergePlanRequest{branches: branches[n:]})
			if last.TargetOID == plan.TargetOID || last.TargetOID != f.git("rev-parse", "HEAD") ||
				!slices.Equal(last.Plan.CleanWave, branches[n:]) {
				t.Fatalf("last branch planned against wrong target: %+v", last)
			}
		})
	}
}

func TestGitMergePlanAttributeSafety(t *testing.T) {
	t.Parallel()

	template := newMergePlanFixture(t, map[string]string{".gitattributes": "", "file": "base\n"})
	template.branch("b", map[string]string{"file": "B\n"})
	// Caller attributes must not mask target config or introduce a driver.
	template.branch("caller", map[string]string{".gitattributes": "file -merge\n"})
	template.branch("a", map[string]string{"file": "A\n"})
	template.git("switch", "-q", "develop")
	for _, tc := range []struct {
		name, attr, key, want   string
		renormalize, introduced bool
	}{
		{name: "attribute", attr: "file merge=custom\n", key: "merge.custom.driver", want: "merge.custom.driver"},
		{name: "default", key: "merge.custom.driver", want: "merge.default"},
		{name: "override union", attr: "file merge=union\n", key: "merge.union.driver", want: "merge.union.driver"},
		{name: "clean filter", attr: "file filter=custom\n", key: "filter.custom.clean", want: "filter.custom.clean", renormalize: true},
		{name: "smudge filter", attr: "file filter=custom\n", key: "filter.custom.smudge", want: "filter.custom.smudge", renormalize: true},
		{name: "post-wave", attr: "file merge=custom\n", key: "merge.custom.driver", want: "cumulative", introduced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := mergePlanFixture{t: t, root: t.TempDir(), base: template.base}
			copyTestTree(t, template.root, f.root)
			refreshCopiedGitIndex(t, f.root)
			if tc.introduced {
				f.git("branch", "-D", "a")
				f.branch("a", map[string]string{".gitattributes": tc.attr})
			} else {
				f.commit(map[string]string{".gitattributes": tc.attr})
			}
			f.git("switch", "-q", "caller")
			req := mergePlanRequest{target: "develop", branches: []string{"a", "b"}}
			f.plan(req)
			f.git("config", tc.key, "echo external-ran > DRIVER-RAN")
			if tc.name == "default" {
				f.git("config", "merge.default", "custom")
			}
			if tc.renormalize {
				f.git("config", "merge.renormalize", "true")
			}
			before := f.snapshot()
			_, err := planGitMerges(context.Background(), f.root, os.Environ(), req)
			if err == nil || !strings.Contains(err.Error(), tc.key) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected refusal for %s, got %v", tc.key, err)
			}
			if after := f.snapshot(); !reflect.DeepEqual(before, after) {
				t.Fatal("unsafe preview changed repository")
			}
		})
	}
	f := newMergePlanFixture(t, map[string]string{"file": "base\n"})
	f.branch("a", map[string]string{"file": "A\n"})
	f.branch("b", map[string]string{"file": "B\n"})
	f.branch("caller", map[string]string{".gitattributes": "file merge=custom\n"})
	f.git("config", "merge.custom.driver", "false")
	result := f.plan(mergePlanRequest{target: "develop", branches: []string{"a", "b"}})
	if !slices.Equal(result.Plan.CleanWave, []string{"a"}) || len(result.PairwiseConflicts) != 1 {
		t.Fatalf("caller attributes leaked into preview: %+v", result)
	}
}

func TestGitMergePlanMCPScopes(t *testing.T) {
	f := newMergePlanFixture(t, map[string]string{"base": "base\n"})
	f.branch("source", map[string]string{"file": "source\n"})
	other := newMergePlanFixture(t, map[string]string{"other": "other\n"})
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, role := range []toolRole{roleLead, roleDelegate, roleLeaf} {
			t.Run(fmt.Sprintf("%s/%v", namespace, role), func(t *testing.T) {
				t.Setenv("WS_MCP_NAMESPACE", namespace)
				t.Setenv(wsagent.EnvPermissionLevel, string(wsagent.PermissionReadOnly))
				server := NewServer(other.root, "test")
				key, err := server.sessions.mint(f.root, role, "")
				if err != nil {
					t.Fatal(err)
				}
				entry, found := server.lookupSession(key)
				visible := server.callDiscoveryTools(key, entry, found)
				if !slices.ContainsFunc(visible, func(tool map[string]any) bool { return tool["name"] == "git.merge_plan" }) {
					t.Fatal("planner missing from role-aware discovery")
				}
				resp := callToolWithKey(t, server, 1, key, "git.merge_plan", map[string]any{
					"target": "develop", "branches": []string{"source"}, "format": "json",
				})
				if !strings.Contains(resp, f.base) || !strings.Contains(resp, "clean_wave") {
					t.Fatalf("planner not available or not key-bound: %s", resp)
				}
			})
		}
	}
}

func TestGitMergePlanValidationAndStructuredPaths(t *testing.T) {
	t.Parallel()

	var overLimit []any
	for i := 0; i < 33; i++ {
		overLimit = append(overLimit, fmt.Sprint(i))
	}
	for _, args := range []map[string]any{
		{}, {"branches": overLimit}, {"branches": []any{true}}, {"branches": []any{"a", "a"}},
		{"branches": []any{"-"}}, {"branches": []any{"a"}, "target": true},
		{"branches": []any{"a"}, "check_overlaps": "true"}, {"branches": []any{"a"}, "format": "yaml"},
	} {
		if _, err := decodeMergePlan(args); err == nil {
			t.Fatalf("accepted invalid request: %v", args)
		}
	}
	path := "odd path 日本語"
	if filepath.Separator != '\\' {
		path += "\t\nline"
	}
	f := newMergePlanFixture(t, map[string]string{path: "base\n"})
	f.branch("source", map[string]string{path: "source\n"})
	f.git("switch", "-q", "develop")
	f.commit(map[string]string{path: "target\n"})
	f.git("switch", "-q", "--detach")
	req := mergePlanRequest{branches: []string{"source"}}
	if _, err := planGitMerges(context.Background(), f.root, os.Environ(), req); err == nil || !strings.Contains(err.Error(), "detached") {
		t.Fatalf("detached target error: %v", err)
	}
	req.target = "develop"
	result := f.plan(req)
	if !slices.Equal(result.Branches[0].TargetConflicts, []string{path}) {
		t.Fatalf("conflicts: %#v", result.Branches[0].TargetConflicts)
	}
	encoded, err := json.Marshal(result)
	if err != nil || strings.Contains(string(encoded), ":null") {
		t.Fatalf("unexpected JSON response: %s, %v", encoded, err)
	}
	req.branches = []string{"source~1"}
	if _, err := planGitMerges(context.Background(), f.root, os.Environ(), req); err == nil || !strings.Contains(err.Error(), "invalid local branch") {
		t.Fatalf("invalid branch error: %v", err)
	}
	result, err = planGitMerges(context.Background(), f.root, []string{"PATH=" + t.TempDir()}, req)
	if err == nil || result.Target != "" {
		t.Fatalf("unavailable Git: %+v, %v", result, err)
	}
}

// Most Git tools use wantsJSON, but merge_plan has a closed format enum.
// Code Mode fills blank formats before validating the argument.
func TestGitFormatDirectAndCodeMode(t *testing.T) {
	f := newMergePlanFixture(t, map[string]string{"base": "base\n"})
	f.branch("source", map[string]string{"file": "source\n"})
	s := newCallTestServerWithEnv(f.root, parallelMailboxEnv(t))
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(f.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	for _, format := range []string{"json", "text", "JSON", " json ", ""} {
		t.Run(fmt.Sprintf("format=%q", format), func(t *testing.T) {
			text, failed := callExecTool(t, s, key, "git.status", map[string]any{"format": format})
			if failed || json.Valid([]byte(text)) != (format != "" && format != "text") {
				t.Fatalf("direct status: %s", text)
			}
			wantType := "object"
			if format == "text" {
				wantType = "string"
			}
			code := fmt.Sprintf("return typeof ws.git.status({format:%q})", format)
			if got := doValue(t, runDo(t, s, key, code)); got != wantType {
				t.Fatalf("Code Mode status type = %v", got)
			}

			text, failed = callExecTool(t, s, key, "git.merge_plan", map[string]any{
				"target": "develop", "branches": []string{"source"}, "format": format,
			})
			invalid := format != "text" && format != "json"
			if failed != invalid || (failed && !strings.Contains(text, "format")) {
				t.Fatalf("direct merge_plan error=%v: %s", failed, text)
			}
			if !failed && json.Valid([]byte(text)) != (format == "json") {
				t.Fatalf("direct merge_plan: %s", text)
			}
			code = fmt.Sprintf(`return typeof ws.git.merge_plan({target:"develop",branches:["source"],format:%q})`, format)
			resp := runDo(t, s, key, code)
			if invalid && format != "" {
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "expected enum") {
					t.Fatalf("expected preflight rejection, got %s", doResponseText(resp))
				}
			} else if got := doValue(t, resp); got != wantType {
				t.Fatalf("Code Mode merge_plan type = %v", got)
			}
		})
	}
}
