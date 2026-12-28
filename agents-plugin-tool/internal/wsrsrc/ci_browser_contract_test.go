package wsrsrc

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ciStripComments drops whole-line comments, so assertions see configuration only.
func ciStripComments(text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// ciEval evaluates a GitHub Actions expression against vars, which maps dotted
// context names to values. The supported syntax is also Go syntax apart from the
// quotes, and both languages give ==, && and || the same relative precedence.
func ciEval(t *testing.T, expression string, vars map[string]string) any {
	t.Helper()
	parsed, err := parser.ParseExpr(strings.ReplaceAll(expression, "'", `"`))
	if err != nil {
		t.Fatalf("expression %q: %v", expression, err)
	}
	truthy := func(v any) bool { return v != "" && v != false }
	var eval func(ast.Expr) any
	eval = func(e ast.Expr) any {
		switch e := e.(type) {
		case *ast.ParenExpr:
			return eval(e.X)
		case *ast.BasicLit:
			if value, err := strconv.Unquote(e.Value); err == nil {
				return value
			}
		case *ast.SelectorExpr:
			name := e.Sel.Name
			x := e.X
			for {
				next, ok := x.(*ast.SelectorExpr)
				if !ok {
					break
				}
				name, x = next.Sel.Name+"."+name, next.X
			}
			if context, ok := x.(*ast.Ident); ok {
				if value, ok := vars[context.Name+"."+name]; ok {
					return value
				}
			}
		case *ast.UnaryExpr:
			if e.Op == token.NOT {
				return !truthy(eval(e.X))
			}
		case *ast.BinaryExpr:
			x := eval(e.X)
			switch e.Op {
			case token.LAND:
				if !truthy(x) {
					return x
				}
				return eval(e.Y)
			case token.LOR:
				if truthy(x) {
					return x
				}
				return eval(e.Y)
			case token.EQL:
				y := eval(e.Y)
				xs, xok := x.(string)
				ys, yok := y.(string)
				if xok && yok {
					return strings.EqualFold(xs, ys)
				}
			}
		case *ast.CallExpr:
			name, _ := e.Fun.(*ast.Ident)
			if name != nil && name.Name == "cancelled" && len(e.Args) == 0 {
				return vars["cancelled"] == "true"
			}
			if name != nil && name.Name == "startsWith" && len(e.Args) == 2 {
				s, sok := eval(e.Args[0]).(string)
				prefix, pok := eval(e.Args[1]).(string)
				if sok && pok {
					return strings.HasPrefix(strings.ToLower(s), strings.ToLower(prefix))
				}
			}
		}
		t.Fatalf("expression %q: unknown name or unsupported syntax", expression)
		return nil
	}
	return eval(parsed)
}

var ciTemplate = regexp.MustCompile(`\$\{\{(.*?)\}\}`)

// ciInterpolate replaces every ${{ }} in the value of a one-line YAML entry.
func ciInterpolate(t *testing.T, entry string, vars map[string]string) string {
	t.Helper()
	_, value, ok := strings.Cut(strings.TrimSpace(entry), ": ")
	if !ok || strings.Contains(value, "\n") {
		t.Fatalf("not a one-line entry: %q", entry)
	}
	return ciTemplate.ReplaceAllStringFunc(value, func(m string) string {
		return fmt.Sprint(ciEval(t, strings.TrimSpace(ciTemplate.FindStringSubmatch(m)[1]), vars))
	})
}

// ciListEntries returns the quoted or bare items of a YAML block list.
func ciListEntries(entry string) []string {
	var items []string
	for _, line := range strings.Split(entry, "\n") {
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
			items = append(items, strings.Trim(item, `"`))
		}
	}
	return items
}

// ciFilterMatch applies GitHub's branch and path filter globs: `**` crosses
// slashes, `*` does not, and `**/` also matches no directory at all.
func ciFilterMatch(t *testing.T, patterns []string, name string) bool {
	t.Helper()
	for _, pattern := range patterns {
		if strings.ContainsAny(pattern, "!?+[]") {
			t.Fatalf("filter %q uses syntax this matcher does not model", pattern)
		}
		re := strings.NewReplacer(`\*\*/`, `(?:.*/)?`, `\*\*`, `.*`, `\*`, `[^/]*`).Replace(regexp.QuoteMeta(pattern))
		if regexp.MustCompile("^" + re + "$").MatchString(name) {
			return true
		}
	}
	return false
}

func TestCIBrowserTriggers(t *testing.T) {
	on := ciMappingEntry(t, ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml")), 0, "on")
	var events []string
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z_]+):`).FindAllStringSubmatch(on, -1) {
		events = append(events, m[1])
	}
	sort.Strings(events)
	if want := []string{"pull_request", "push", "schedule", "workflow_dispatch"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	if !regexp.MustCompile(`(?m)^    - cron: "\d+ \d+ \* \* \*"$`).MatchString(ciMappingEntry(t, on, 2, "schedule")) {
		t.Error("the schedule must run once a day")
	}

	push := ciMappingEntry(t, on, 2, "push")
	if strings.Contains(push, "tags:") || strings.Contains(push, "paths") {
		t.Error("push must filter by branch only")
	}
	branches := ciListEntries(ciMappingEntry(t, push, 4, "branches"))
	for branch, want := range map[string]bool{
		"main": true, "release/0.57.0": true, "develop": false, "impl/develop/some-ticket": false,
	} {
		if got := ciFilterMatch(t, branches, branch); got != want {
			t.Errorf("push to %s triggers = %t, want %t", branch, got, want)
		}
	}
}

// Each path stands for a pull request that changes only that file.
func TestCIBrowserPullRequestPaths(t *testing.T) {
	paths := func(workflow string) []string {
		on := ciMappingEntry(t, ciStripComments(ciReadWorkflow(t, workflow)), 0, "on")
		pr := ciMappingEntry(t, on, 2, "pull_request")
		if strings.Contains(pr, "paths-ignore") || strings.Contains(pr, "branches") {
			t.Fatalf("%s must filter pull requests by paths only", workflow)
		}
		return ciListEntries(ciMappingEntry(t, pr, 4, "paths"))
	}
	browser, regular := paths("ws-mcp-browser-ci.yml"), paths("ws-mcp-ci.yml")
	repo := filepath.Join("..", "..", "..")
	const tool = "agents-plugin-tool/"
	covered := []string{
		".github/workflows/ws-mcp-browser-ci.yml",
		tool + "frontend/build.mjs",
		tool + "frontend/package-lock.json",
		tool + "internal/wsdashboard/daemon.go",
		tool + "internal/wsdashboard/testdata/auto-permission-ui.browser.cjs",
		tool + "internal/wswhiteboard/acceptance.go",
		// The shared helper alone, without any of its callers.
		tool + "internal/wstestutil/playwright.go",
		tool + "scripts/ci-test-shard.sh",
		tool + "scripts/ci_retry.py",
		tool + "scripts/ci_go_retry.py",
		tool + "scripts/ci_browser_allow_list.py",
		tool + "scripts/ci_browser_preflight.cjs",
		tool + "scripts/ci_browser_skips.py",
		tool + "scripts/browser-allow-list.txt",
	}

	// The other lane packages are filtered by file name, so a browser test or
	// fixture named differently would escape. Find both by content instead.
	tags := map[string]bool{"heavy": true, "browser": true, "linux": true, "unix": true, "amd64": true}
	for _, pkg := range []string{"cmd/ws-mcp", "internal/mcp", "internal/wsagent"} {
		dir := filepath.Join("..", "..", filepath.FromSlash(pkg))
		files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, file := range files {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(strings.ReplaceAll(string(source), "\r", ""), "\n") {
				if strings.HasPrefix(line, "package ") {
					break
				}
				if !constraint.IsGoBuild(line) {
					continue
				}
				expr, err := constraint.Parse(line)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				if expr.Eval(func(tag string) bool { return tags[tag] }) &&
					!expr.Eval(func(tag string) bool { return tag != "browser" && tags[tag] }) {
					found++
					covered = append(covered, tool+pkg+"/"+filepath.Base(file))
					for _, m := range regexp.MustCompile(`[\w.-]+\.browser\.cjs`).FindAllString(string(source), -1) {
						covered = append(covered, tool+pkg+"/testdata/"+m)
					}
				}
			}
		}
		if found == 0 {
			t.Errorf("%s has no browser test, so its filter covers nothing", pkg)
		}
	}

	for _, path := range covered {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(path))); err != nil {
			t.Errorf("stale example: %v", err)
		}
		if !ciFilterMatch(t, browser, path) {
			t.Errorf("a pull request changing only %s must start the browser CI", path)
		}
		if !ciFilterMatch(t, regular, path) {
			t.Errorf("a pull request changing only %s must start the regular CI", path)
		}
	}
	for _, path := range []string{
		"README.md", "ai-docs/manuals/testing.md", ".github/workflows/ws-mcp-ci.yml", "agents-plugin-wsflow/runtime.json",
		tool + "cmd/ws-mcp/main.go", tool + "internal/mcp/server_dispatch.go", tool + "internal/wsagent/agy.go",
		tool + "internal/wsrsrc/ci_contract_test.go", tool + "scripts/bump-ws-version.sh",
	} {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(path))); err != nil && strings.HasPrefix(path, tool) {
			t.Errorf("stale example: %v", err)
		}
		if ciFilterMatch(t, browser, path) {
			t.Errorf("%s must not start the browser CI", path)
		}
	}
}

// Two runs share a group only when they are the same pull request or the same
// release branch, and only there does the newer run cancel the older one.
func TestCIBrowserConcurrency(t *testing.T) {
	text := ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml"))
	if strings.Count(text, "concurrency:") != 1 {
		t.Fatal("only the workflow may set concurrency")
	}
	entry := ciMappingEntry(t, text, 0, "concurrency")
	group, cancel := ciMappingEntry(t, entry, 2, "group"), ciMappingEntry(t, entry, 2, "cancel-in-progress")

	type run struct{ name, event, ref, shares, group string }
	runs := []run{
		{name: "PR 7, first push", event: "pull_request", ref: "refs/pull/7/merge", shares: "pr7"},
		{name: "PR 7, second push", event: "pull_request", ref: "refs/pull/7/merge", shares: "pr7"},
		{name: "PR 8", event: "pull_request", ref: "refs/pull/8/merge", shares: "pr8"},
		{name: "release A, first push", event: "push", ref: "refs/heads/release/0.57.0", shares: "relA"},
		{name: "release A, second push", event: "push", ref: "refs/heads/release/0.57.0", shares: "relA"},
		{name: "release B push", event: "push", ref: "refs/heads/release/0.57.1", shares: "relB"},
		{name: "release A, first dispatch", event: "workflow_dispatch", ref: "refs/heads/release/0.57.0"},
		{name: "release A, second dispatch", event: "workflow_dispatch", ref: "refs/heads/release/0.57.0"},
		{name: "main, first push", event: "push", ref: "refs/heads/main"},
		{name: "main, second push", event: "push", ref: "refs/heads/main"},
		{name: "main dispatch", event: "workflow_dispatch", ref: "refs/heads/main"},
		{name: "first nightly", event: "schedule", ref: "refs/heads/main"},
		{name: "second nightly", event: "schedule", ref: "refs/heads/main"},
	}
	for i := range runs {
		r := &runs[i]
		vars := map[string]string{
			"github.workflow": "ws-mcp Browser CI", "github.event_name": r.event,
			"github.ref": r.ref, "github.run_id": strconv.Itoa(9000 + i),
		}
		r.group = ciInterpolate(t, group, vars)
		// Groups are repository-wide, so another workflow must not collide.
		if !strings.HasPrefix(r.group, vars["github.workflow"]+"-") {
			t.Errorf("%s: group %q must start with the workflow name", r.name, r.group)
		}
		if got, want := ciInterpolate(t, cancel, vars), strconv.FormatBool(r.shares != ""); got != want {
			t.Errorf("%s: cancel-in-progress = %s, want %s", r.name, got, want)
		}
		for _, older := range runs[:i] {
			want := r.shares != "" && r.shares == older.shares
			if got := r.group == older.group; got != want {
				t.Errorf("%s and %s share a group = %t, want %t", older.name, r.name, got, want)
			}
		}
	}
}

// Prep fixes the tested commit. A push to develop between prep and a queued leg
// must not change what the leg checks out.
func TestCIBrowserPinnedRevision(t *testing.T) {
	jobs := ciWorkflowJobs(t, ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml")))
	prep, browser := jobs["prep"], jobs["browser"]
	ref := func(job string, vars map[string]string) string {
		t.Helper()
		if strings.Count(job, "uses: actions/checkout@") != 1 {
			t.Fatal("each job must check out exactly once")
		}
		with := ciMappingEntry(t, ciStepBlock(t, job, "Check out repository"), 8, "with")
		return ciInterpolate(t, ciMappingEntry(t, with, 10, "ref"), vars)
	}
	for event, want := range map[string]string{
		"schedule": "refs/heads/develop", "push": "event-sha", "pull_request": "event-sha", "workflow_dispatch": "event-sha",
	} {
		if got := ref(prep, map[string]string{"github.event_name": event, "github.sha": "event-sha"}); got != want {
			t.Errorf("%s: prep checks out %q, want %q", event, got, want)
		}
	}

	// The legs know only prep's outputs. Any other context fails the evaluation.
	if got := ref(browser, map[string]string{"needs.prep.outputs.checkout_sha": "pinned"}); got != "pinned" {
		t.Errorf("legs check out %q, want prep's commit", got)
	}
	for _, moving := range []string{"develop", "github.sha", "github.ref", "git fetch", "git checkout"} {
		if strings.Contains(browser, moving) {
			t.Errorf("legs must not resolve a revision again through %q", moving)
		}
	}

	wantOutputs := `    outputs:
      checkout_sha: ${{ steps.revision.outputs.checkout_sha }}
      run_started_at: ${{ steps.run-start.outputs.started }}
      retry_deadline: ${{ steps.retry.outputs.retry_deadline }}
`
	if got := ciMappingEntry(t, prep, 4, "outputs"); got != wantOutputs {
		t.Errorf("prep outputs = %q, want %q", got, wantOutputs)
	}
	for step, id := range map[string]string{
		"Export checkout SHA": "revision", "Read originating run start": "run-start", "Set retry deadline": "retry",
	} {
		if got := ciMappingEntry(t, ciStepBlock(t, prep, step), 8, "id"); got != "        id: "+id+"\n" {
			t.Errorf("prep step %q has %q, want id %s", step, got, id)
		}
	}

	// The exported value is the checked-out commit, not the moving branch.
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	tmp := t.TempDir()
	repo, output := filepath.Join(tmp, "repo"), filepath.Join(tmp, "output")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "HOME="+tmp, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GITHUB_OUTPUT="+output)
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Env = repo, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(message string) string {
		t.Helper()
		run(git, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", message)
		return run(git, "rev-parse", "HEAD")
	}
	run(git, "init", "-q")
	run(git, "checkout", "-q", "-b", "develop")
	pinned := commit("nightly")
	if moved := commit("later push"); moved == pinned {
		t.Fatal("fixture did not advance develop")
	}
	run(git, "checkout", "-q", "--detach", pinned)
	run(bash, "-e", "-o", "pipefail", "-c", ciStepScript(t, prep, "Export checkout SHA"))
	if got := strings.TrimSpace(ciReadOptional(t, output)); got != "checkout_sha="+pinned {
		t.Fatalf("exported %q, want %s", got, pinned)
	}
}

// Runs the deadline command of prep and of legs that waited for a slot. The
// Python suites cover what follows: a leg past the cutoff gets one attempt.
func TestCIBrowserQueuedLegCutoff(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		if python, err = exec.LookPath("python3"); err != nil {
			t.Skip("python unavailable")
		}
	}
	jobs := ciWorkflowJobs(t, ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml")))
	started := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	deadline := func(t *testing.T, job string, delay time.Duration, extra []string, vars map[string]string) (exported, output string) {
		t.Helper()
		step := ciStepBlock(t, job, "Set retry deadline")
		_, minutes, ok := strings.Cut(ciMappingEntry(t, step, 8, "run"), `ci_retry.py" deadline --job-minutes `)
		if !ok {
			t.Fatal("deadline command missing")
		}
		dir := t.TempDir()
		envFile, outFile := filepath.Join(dir, "env"), filepath.Join(dir, "output")
		cmd := exec.Command(python, filepath.Join("..", "..", "scripts", "ci_retry.py"), "deadline", "--job-minutes", strings.TrimSpace(minutes))
		cmd.Env = append(os.Environ(), "WS_RUN_STARTED_AT=", "WS_RETRY_INPUT=", "GITHUB_ENV="+envFile, "GITHUB_OUTPUT="+outFile,
			fmt.Sprintf("WS_JOB_STARTED_AT=%d", started.Add(delay).Unix()))
		cmd.Env = append(cmd.Env, extra...)
		if strings.Contains(step, "\n        env:\n") {
			for _, line := range strings.Split(strings.TrimSpace(ciMappingEntry(t, step, 8, "env")), "\n")[1:] {
				key, _, _ := strings.Cut(strings.TrimSpace(line), ":")
				cmd.Env = append(cmd.Env, key+"="+ciInterpolate(t, line, vars))
			}
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("deadline: %v\n%s", err, out)
		}
		value := func(path, key string) string {
			got, ok := strings.CutPrefix(strings.TrimSpace(ciReadOptional(t, path)), key+"=")
			if !ok {
				t.Fatalf("%s not written", key)
			}
			return got
		}
		return value(envFile, "WS_TEST_RETRY_DEADLINE"), value(outFile, "retry_deadline")
	}

	cutoff := strconv.FormatInt(started.Add(30*time.Minute).Unix(), 10)
	_, forwarded := deadline(t, jobs["prep"], time.Minute, []string{"WS_RUN_STARTED_AT=" + started.Format(time.RFC3339)}, nil)
	if forwarded != cutoff {
		t.Fatalf("prep forwards %s, want %s", forwarded, cutoff)
	}
	needs := map[string]string{
		"needs.prep.outputs.run_started_at": started.Format(time.RFC3339),
		"needs.prep.outputs.retry_deadline": forwarded,
	}
	// The last leg starts after the cutoff.
	for _, delay := range []time.Duration{10 * time.Minute, 25 * time.Minute, 90 * time.Minute} {
		t.Run(delay.String(), func(t *testing.T) {
			if got, _ := deadline(t, jobs["browser"], delay, nil, needs); got != cutoff {
				t.Errorf("leg started after %s stops retrying at %s, want %s", delay, got, cutoff)
			}
		})
	}
}

// The workflow stands alone: it builds its own assets and takes nothing from the
// regular CI, and neither the release nor the canary reads it.
func TestCIBrowserPrep(t *testing.T) {
	text := ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml"))
	jobs := ciWorkflowJobs(t, text)
	if len(jobs) != 2 || jobs["prep"] == "" || jobs["browser"] == "" {
		t.Fatal("the workflow must hold exactly prep and browser")
	}
	prep, browser := jobs["prep"], jobs["browser"]
	if strings.Contains(prep, "\n    needs:") || strings.Contains(prep, "\n    if:") {
		t.Error("prep must run first and unconditionally")
	}
	if strings.Contains(text, "inputs.") {
		t.Error("no event of this workflow declares inputs")
	}
	// Prep reads the run's start time through the API.
	if !strings.Contains(ciMappingEntry(t, text, 0, "permissions"), "  actions: read\n") {
		t.Error("the workflow must be able to read its own run")
	}
	for _, name := range []string{"ws-mcp-release.yml", "ws-canary.yml"} {
		if strings.Contains(ciStripComments(ciReadWorkflow(t, name)), "ws-mcp-browser-ci.yml") {
			t.Errorf("%s must not depend on the browser CI", name)
		}
	}

	const artifact = "          name: ws-mcp-browser-ci-generated-assets\n"
	upload := ciStepBlock(t, prep, "Upload generated assets")
	for _, want := range []string{
		"uses: actions/upload-artifact@", artifact,
		"            agents-plugin-tool/internal/wsdashboard/assets/generated/\n",
		"            agents-plugin-tool/internal/wspackage/generated/\n",
		"include-hidden-files: true\n", "if-no-files-found: error\n",
	} {
		if !strings.Contains(upload, want) {
			t.Errorf("asset upload missing %q", want)
		}
	}
	download := ciStepBlock(t, browser, "Download generated assets")
	for _, want := range []string{"uses: actions/download-artifact@", artifact, "          path: agents-plugin-tool/internal\n"} {
		if !strings.Contains(download, want) {
			t.Errorf("asset download missing %q", want)
		}
	}
	for _, build := range []string{
		"node frontend/build.mjs --install\n",
		"python scripts/generate-package-assets.py\n",
		"python scripts/generate-package-assets.py --check\n",
	} {
		at := strings.Index(prep, build)
		if at < 0 || at > strings.Index(prep, upload) {
			t.Errorf("prep must run %q before the upload", build)
		}
		if strings.Contains(browser, strings.TrimSpace(build)) {
			t.Errorf("legs must consume prep's assets without %q", build)
		}
	}
}

// The browser job's shard list, inputs and budgets. Lane selection and allow-list
// behavior are covered by the Python suites.
func TestCIBrowserJob(t *testing.T) {
	job := ciWorkflowJobs(t, ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml")))["browser"]
	if strings.Contains(job, "\n    if:") || !reflect.DeepEqual(ciJobNeeds(t, job), []string{"prep"}) {
		t.Fatal("browser must run unconditionally after prep")
	}
	if ciMappingEntry(t, job, 4, "runs-on") != "    runs-on: ubuntu-24.04\n" {
		t.Error("browser must run on Ubuntu only")
	}

	// The exact argument list: a gap or a duplicate would drop or repeat tests.
	// The cap leaves hosted runners to the regular CI.
	want := "    strategy:\n      fail-fast: false\n      max-parallel: 4\n      matrix:\n        args:\n"
	for _, split := range []struct {
		pkg   string
		count int
	}{{"wsdashboard", 15}, {"wswhiteboard", 2}} {
		for i := range split.count {
			want += fmt.Sprintf("          - \"%s %d %d\"\n", split.pkg, i, split.count)
		}
	}
	for _, pkg := range []string{"ws-mcp", "mcp", "wsagent"} {
		want += fmt.Sprintf("          - %q\n", pkg)
	}
	if got := ciMappingEntry(t, job, 4, "strategy"); got != want {
		t.Errorf("browser strategy = %q, want %q", got, want)
	}

	for step, wants := range map[string][]string{
		"Check out repository": {"fetch-depth: ${{ matrix.args == 'ws-mcp' && '0' || '1' }}\n"},
		"Set Playwright paths": {
			`prefix="$RUNNER_TEMP/playwright"`,
			`echo "PLAYWRIGHT_PREFIX=$prefix"`,
			`echo "NODE_PATH=$prefix/node_modules"`,
			`echo "WS_PLAYWRIGHT_MODULE=$prefix/node_modules/playwright"`,
			`echo "PLAYWRIGHT_BROWSERS_PATH=$RUNNER_TEMP/playwright-browsers"`,
			`echo "npm_config_cache=$RUNNER_TEMP/playwright-npm-cache"`,
			`} >> "$GITHUB_ENV"`,
		},
		"Restore Playwright cache": {
			"uses: actions/cache/restore@", "${{ runner.temp }}/playwright-npm-cache\n", "${{ runner.temp }}/playwright-browsers\n",
			"key: playwright-${{ runner.os }}-${{ runner.arch }}-${{ env.PLAYWRIGHT_VERSION }}\n",
		},
		// The full Chromium build, not --only-shell, with its system packages.
		"Install Playwright and Chromium": {
			"        timeout-minutes: 8\n",
			`-- npm install --prefix "$PLAYWRIGHT_PREFIX" --no-save --no-audit --no-fund "playwright@$PLAYWRIGHT_VERSION"` + "\n",
			`-- node "$WS_PLAYWRIGHT_MODULE/cli.js" install --with-deps chromium` + "\n",
		},
		"Save Playwright cache": {
			"if: strategy.job-index == 0 && steps.playwright-cache.outputs.cache-hit != 'true'\n",
			"uses: actions/cache/save@", "key: ${{ steps.playwright-cache.outputs.cache-primary-key }}\n",
		},
		// esbuild for the dashboard tests that bundle TypeScript.
		"Install frontend packages": {
			"if: startsWith(matrix.args, 'wsdashboard ')\n",
			"-- npm ci --prefix frontend --no-audit --no-fund\n",
		},
		"Upload retry logs": {
			"name: ws-mcp-ci-browser-${{ strategy.job-index }}\n",
		},
	} {
		block := ciStepBlock(t, job, step)
		for _, want := range wants {
			if !strings.Contains(block, want) {
				t.Errorf("browser step %q missing %q", step, want)
			}
		}
	}
	if !strings.Contains(ciMappingEntry(t, job, 4, "env"), "PLAYWRIGHT_VERSION: \"1.65.2\"\n") {
		t.Error("browser must pin Playwright")
	}
	if strings.Contains(job, "npm run") {
		t.Error("browser must not rebuild the frontend")
	}

	// CI overrides the lane's local budgets: the Go timeout and its 60s watchdog
	// slack fit the shard deadline, which fits the step and job timeouts.
	run := ciStepBlock(t, job, "Run tests")
	for key, want := range map[string]string{
		"timeout-minutes": "        timeout-minutes: 30\n",
		"run":             "        run: bash scripts/ci-test-shard.sh browser ${{ matrix.args }} -timeout 24m\n",
		"env": `        env:
          WS_SHARD_LOG_DIR: ${{ runner.temp }}/ci-shard-logs
          WS_SHARD_DEADLINE_SEC: "1500"
          GOTRACEBACK: all
          WS_TEST_EMBEDDED_PACKAGES: "1"
          WS_REQUIRE_FRONTEND_BUILD: "1"
          WS_ALLOW_PLAYWRIGHT_SKIP: "0"
          CI_TEST_SHARD_PREPARED_ASSETS: "1"
`,
	} {
		if got := ciMappingEntry(t, run, 8, key); got != want {
			t.Errorf("browser Run tests %s = %q, want %q", key, got, want)
		}
	}
}

// The canary still calls the regular CI on request, and a failed call blocks its
// builds. TestCIRetryDeadlinePropagationAndLogs covers the forwarded cutoff.
func TestCICanaryCallsRegularCI(t *testing.T) {
	canary := ciWorkflowJobs(t, ciStripComments(ciReadWorkflow(t, "ws-canary.yml")))
	ci := canary["ci"]
	if !strings.Contains(ci, "    uses: ./.github/workflows/ws-mcp-ci.yml\n") {
		t.Fatal("canary must call the regular CI")
	}
	condition := func(job string) string {
		t.Helper()
		_, value, _ := strings.Cut(strings.TrimSpace(ciMappingEntry(t, job, 4, "if")), ": ")
		return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "${{"), "}}"))
	}
	for requested, want := range map[string]bool{"true": true, "false": false} {
		if got := ciEval(t, condition(ci), map[string]string{"needs.plan.outputs.run_ci": requested}); got != want {
			t.Errorf("run_ci=%s calls the CI = %v, want %t", requested, got, want)
		}
	}

	call := ciMappingEntry(t, ciMappingEntry(t, ciStripComments(ciReadWorkflow(t, "ws-mcp-ci.yml")), 0, "on"), 2, "workflow_call")
	with := ciMappingEntry(t, ci, 4, "with")
	for _, line := range strings.Split(strings.TrimSpace(with), "\n")[1:] {
		input, _, _ := strings.Cut(strings.TrimSpace(line), ":")
		// Fails when the called workflow does not declare the input.
		ciMappingEntry(t, call, 6, input)
	}
	if !strings.Contains(ciMappingEntry(t, with, 6, "long_tests"), "${{ inputs.long_tests || false }}") {
		t.Error("canary must forward long_tests")
	}

	for _, id := range []string{"build", "windows-smoke"} {
		if !reflect.DeepEqual(ciJobNeeds(t, canary[id]), []string{"ci", "plan"}) {
			t.Errorf("%s must wait for plan and ci", id)
		}
		for result, want := range map[string]bool{"success": true, "skipped": true, "failure": false, "cancelled": false} {
			vars := map[string]string{"needs.plan.result": "success", "needs.ci.result": result}
			if got := ciEval(t, condition(canary[id]), vars); got != want {
				t.Errorf("%s runs after CI %s = %v, want %t", id, result, got, want)
			}
		}
	}
}
