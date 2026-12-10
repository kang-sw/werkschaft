package wsrsrc

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

// Exercise selection with a fake Go command so these guards never run suites.
func TestCITestShardSelection(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "ci-test-shard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "scripts", "ci-test-shard.sh")
	if err := os.WriteFile(path, script, 0644); err != nil {
		t.Fatal(err)
	}
	// Use Bash as the explicit interpreter for a controlled generator fixture.
	// Keep its trace separate from stdout, which carries shard-selection results.
	t.Setenv("PYTHON_BIN", bash)
	logPath := filepath.Join(root, "calls")
	t.Setenv("CALL_LOG", logPath)
	generator := `printf 'generate' >> "$CALL_LOG"
printf ' <%s>' "$0" "$@" >> "$CALL_LOG"
printf '\n' >> "$CALL_LOG"
if [[ "${FAIL_GENERATOR:-}" == generate && $# == 0 ]] ||
   [[ "${FAIL_GENERATOR:-}" == check && "${1:-}" == --check ]]; then
  exit 43
fi
`
	if err := os.WriteFile(filepath.Join(root, "scripts", "generate-package-assets.py"), []byte(generator), 0644); err != nil {
		t.Fatal(err)
	}
	fakeGo := `#!/usr/bin/env bash
set -eu
printf 'go <%s>\n' "$*" >> "$CALL_LOG"
if [[ "$1" == list ]]; then
  if [[ "${FAIL_LIST:-}" == 1 ]]; then exit 42; fi
  printf '%s\n' \
    example/cmd/ws-mcp \
    example/internal/mcp \
    example/internal/wsagent \
    example/internal/wsdashboard \
    example/internal/wsfuture \
    example/internal/wsledger \
    example/internal/wsledger/child \
    example/internal/wstrackerhost \
    example/internal/wswhiteboard
elif [[ "$1" == env ]]; then
  echo
elif [[ "$2" == -list || "${3:-}" == -list && "$2" == -tags=heavy ]]; then
  printf '%s\n' TestD TestB TestA TestC ExampleZ FuzzX
  if [[ "$2" == -tags=heavy ]]; then
    printf '%s\n' TestZZHeavy
  fi
elif [[ "$2" == -c ]]; then
  # A fake test binary: print where it runs and what it was passed.
  printf '#!/usr/bin/env bash\nprintf "%%s\\n" "bin:${PWD##*/}" "$@"\n' > "$4"
  chmod +x "$4"
  printf 'build:%s\n' "${@:5}"
else
  printf '%s\n' "$@"
fi
`
	if err := os.WriteFile(filepath.Join(root, "go"), []byte(fakeGo), 0755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) []string {
		t.Helper()
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		if err := os.WriteFile(logPath, nil, 0600); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		calls, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
		if len(lines) < 3 || lines[0] != "generate <scripts/generate-package-assets.py>" ||
			lines[1] != "generate <scripts/generate-package-assets.py> <--check>" ||
			!strings.HasPrefix(lines[2], "go <") || !strings.Contains(string(calls), "go <test ") {
			t.Fatalf("generation must finish before Go: %s", calls)
		}
		return strings.Split(strings.TrimSpace(string(out)), "\n")
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{
			[]string{"all"},
			[]string{
				"example/cmd/ws-mcp",
				"example/internal/mcp",
				"example/internal/wsagent",
				"example/internal/wsdashboard",
				"example/internal/wsfuture",
				"example/internal/wsledger/child",
				"example/internal/wswhiteboard",
			},
		},
		{
			[]string{"rest"},
			[]string{
				"example/internal/wsfuture",
				"example/internal/wsledger/child",
				"example/internal/wswhiteboard",
			},
		},
		{
			[]string{"long"},
			[]string{"./internal/wsledger", "./internal/wstrackerhost"},
		},
		{
			[]string{"mcp"},
			[]string{"./internal/mcp"},
		},
		{
			[]string{"wsdashboard"},
			[]string{"./internal/wsdashboard"},
		},
	} {
		t.Run(strings.Join(tt.args, "_"), func(t *testing.T) {
			want := append([]string{"test", "-count=1", "-timeout", "20m", "-tags=heavy", "-list", "."}, tt.want...)
			if got := run(append(tt.args, "-list", ".")...); !reflect.DeepEqual(got, want) {
				t.Fatalf("selection = %q, want %q", got, want)
			}
		})
	}

	// Lite composes with package selectors, preserving package membership and
	// forwarding build/test flags. Bare selectors retain the full argument list.
	for _, selector := range [][]string{
		{"all"}, {"rest"}, {"rest", "0", "3"}, {"rest", "1", "3"}, {"rest", "2", "3"},
		{"long"}, {"mcp"}, {"wsdashboard"}, {"ws-mcp"}, {"wsagent"}, {"mcp", "0", "4"}, {"wsdashboard", "1", "2"},
	} {
		args := append(append([]string{}, selector...), "-race", "-v", "-parallel", "3")
		full := run(args...)
		if len(full) < 5 || full[4] != "-tags=heavy" {
			t.Fatalf("full %v did not set heavy tag: %q", selector, full)
		}
		want := append([]string{}, full...)
		want[4] = "-short"
		if got := run(append([]string{"lite"}, args...)...); !reflect.DeepEqual(got, want) {
			t.Fatalf("lite %v = %q, want %q", selector, got, want)
		}
	}
	for _, args := range [][]string{{"lite", "verify"}, {"lite"}, {"lite", "unknown"}, {"lite", "lite", "all"}} {
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "invalid lite selector:") {
			t.Fatalf("%v = %v, %s; want invalid selector exit 2", args, err, out)
		}
	}

	for _, args := range [][]string{
		{"all", "-tags", "custom"},
		{"wsdashboard", "1", "2", "-tags=custom"},
		{"lite", "wsdashboard", "1", "2", "--tags=heavy"},
	} {
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "build tags are set by the full or lite selector") {
			t.Fatalf("%v = %v, %s; want build tag rejection exit 2", args, err, out)
		}
	}

	// 3-way rest shards pin heavy packages to distinct buckets and cover every
	// remaining (including future) package with zero gaps and zero duplicates.
	restSeen := map[string]int{}
	var restUnion []string
	for i := 0; i < 3; i++ {
		got := run("rest", string(rune('0'+i)), "3", "-list", ".")
		pkgs := got[7:] // strip: test -count=1 -timeout 20m -tags=heavy -list .
		if len(pkgs) == 0 {
			t.Fatalf("rest %d 3 selected no packages", i)
		}
		for _, pkg := range pkgs {
			restSeen[pkg]++
			restUnion = append(restUnion, pkg)
		}
	}
	sort.Strings(restUnion)
	wantRest := []string{
		"example/internal/wsfuture",
		"example/internal/wsledger/child",
		"example/internal/wswhiteboard",
	}
	if !reflect.DeepEqual(restUnion, wantRest) {
		t.Fatalf("rest 0..2 union = %q, want %q", restUnion, wantRest)
	}
	for pkg, n := range restSeen {
		if n != 1 {
			t.Fatalf("rest package %q appeared %d times, want 1", pkg, n)
		}
	}

	// Sorted top-level tests partition without overlap, including examples/fuzz.
	for i, pattern := range []string{"^(ExampleZ|TestC)$", "^(FuzzX|TestD)$", "^(TestA|TestZZHeavy)$", "^(TestB)$"} {
		index := string(rune('0' + i))
		want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy", "-run", pattern, "-list", ".", "./internal/mcp"}
		if got := run("mcp", index, "4", "-list", "."); !reflect.DeepEqual(got, want) {
			t.Fatalf("mcp %s = %q, want %q", index, got, want)
		}
	}
	for i, pattern := range []string{"^(ExampleZ|TestA|TestC|TestZZHeavy)$", "^(FuzzX|TestB|TestD)$"} {
		index := string(rune('0' + i))
		want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy", "-run", pattern, "-list", ".", "./internal/wsdashboard"}
		if got := run("wsdashboard", index, "2", "-list", "."); !reflect.DeepEqual(got, want) {
			t.Fatalf("wsdashboard %s = %q, want %q", index, got, want)
		}
	}
	for _, pkg := range []string{"./cmd/ws-mcp", "./internal/wsagent"} {
		for i, pattern := range []string{"^(ExampleZ|TestA|TestC|TestZZHeavy)$", "^(FuzzX|TestB|TestD)$"} {
			index := string(rune('0' + i))
			want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy", "-run", pattern, "-list", ".", pkg}
			selector := map[string]string{"./cmd/ws-mcp": "ws-mcp", "./internal/wsagent": "wsagent"}[pkg]
			if got := run(selector, index, "2", "-list", "."); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s %s = %q, want %q", selector, index, got, want)
			}
		}
	}

	// A regex over CI_TEST_SHARD_MAX_RUN_BYTES compiles once and runs the
	// binary from the package directory in batches that each fit the cap,
	// with build flags kept for the compile and test flags translated.
	if err := os.MkdirAll(filepath.Join(root, "internal", "wsdashboard"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CI_TEST_SHARD_MAX_RUN_BYTES", "20") // the whole ^(FuzzX|TestB|TestD)$ is 22 B
	got := run("wsdashboard", "1", "2", "-race", "-v", "-parallel", "3", "-short=true")
	wantBatched := []string{
		"build:-count=1", "build:-timeout", "build:20m", "build:-tags=heavy", "build:-race", "build:-v", "build:-parallel", "build:3", "build:-short=true", "build:./internal/wsdashboard",
		"ci-test-shard: ./internal/wsdashboard batch 1 (15 B regex)",
		"bin:wsdashboard", "-test.paniconexit0", "-test.count=1", "-test.timeout=20m", "-test.v", "-test.parallel=3", "-test.short=true", "-test.run=^(FuzzX|TestB)$",
		"ci-test-shard: ./internal/wsdashboard batch 2 (9 B regex)",
		"bin:wsdashboard", "-test.paniconexit0", "-test.count=1", "-test.timeout=20m", "-test.v", "-test.parallel=3", "-test.short=true", "-test.run=^(TestD)$",
	}
	if !reflect.DeepEqual(got, wantBatched) {
		t.Fatalf("batched wsdashboard 1 2 = %q, want %q", got, wantBatched)
	}
	// The lane supplies short itself in lite batches; full batches must not
	// acquire it. Both compile once and retain race, timeout and bounded runs.
	for _, lite := range []bool{false, true} {
		args := []string{"wsdashboard", "1", "2", "-race", "-v", "-parallel", "3"}
		var want []string
		for _, line := range wantBatched {
			if line == "build:-short=true" || line == "-test.short=true" || lite && line == "build:-tags=heavy" {
				continue
			}
			want = append(want, line)
			if lite && line == "build:20m" {
				want = append(want, "build:-short")
			}
			if lite && line == "-test.timeout=20m" {
				want = append(want, "-test.short")
			}
		}
		if lite {
			args = append([]string{"lite"}, args...)
		}
		if got := run(args...); !reflect.DeepEqual(got, want) {
			t.Fatalf("batch %v = %q, want %q", args, got, want)
		}
	}

	t.Setenv("CI_TEST_SHARD_MAX_RUN_BYTES", "")

	// Self-check verify mode must pass on the synthetic module.
	if out := run("verify"); len(out) != 2 || !strings.HasPrefix(out[0], "OK: full:") || !strings.HasPrefix(out[1], "OK: lite:") {
		t.Fatalf("verify output = %q, want full and lite OK summaries", out)
	}

	// Verify ws-mcp-ci.yml defines the expected sharded matrix for both OSes.
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// The test-matrix job selects from a JSON array in full_matrix='[...]'.
	_, matrixText, ok := strings.Cut(string(workflow), "full_matrix='")
	if matrixText, _, ok = strings.Cut(matrixText, "'"); !ok {
		t.Fatal("ws-mcp-ci.yml has no full_matrix='[...]' JSON array")
	}
	type matrixEntry struct{ OS, Shard, Args string }
	var gotMatrix []matrixEntry
	if err := json.Unmarshal([]byte(matrixText), &gotMatrix); err != nil {
		t.Fatalf("ws-mcp-ci.yml full_matrix is not JSON: %v\n%s", err, matrixText)
	}
	var wantMatrix []matrixEntry
	for _, runner := range []string{"ubuntu-latest", "windows-latest"} {
		mcpShards := []string{"mcp"}
		if runner == "windows-latest" {
			mcpShards = []string{"mcp 0 4", "mcp 1 4", "mcp 2 4", "mcp 3 4"}
		}
		shards := append([]string{}, mcpShards...)
		if runner == "windows-latest" {
			shards = append(shards, "ws-mcp 0 2", "ws-mcp 1 2", "wsagent 0 2", "wsagent 1 2", "wsdashboard 0 4", "wsdashboard 1 4", "wsdashboard 2 4", "wsdashboard 3 4")
		} else {
			shards = append(shards, "ws-mcp", "wsagent", "wsdashboard 0 2", "wsdashboard 1 2")
		}
		shards = append(shards, "rest 0 3", "rest 1 3", "rest 2 3")
		for _, args := range shards {
			f := strings.Fields(args)
			shard := f[0]
			if len(f) == 3 {
				shard += "-" + f[1]
			}
			wantMatrix = append(wantMatrix, matrixEntry{runner, shard, args})
		}
	}
	if !reflect.DeepEqual(gotMatrix, wantMatrix) {
		t.Fatalf("ws-mcp-ci.yml full_matrix = %+v, want %+v", gotMatrix, wantMatrix)
	}

	_, jobs, _ := strings.Cut(string(workflow), "\n  lite:\n")
	liteJob, _, ok := strings.Cut(jobs, "\n  desktop-changes:")
	if !ok || strings.Contains(liteJob, "\n    if:") || strings.Contains(liteJob, "\n    needs:") {
		t.Fatal("lite must be an unconditional CI job")
	}
	for _, want := range []string{
		"name: go test (ubuntu-latest, lite)",
		"runs-on: ubuntu-latest",
		"WS_TEST_EMBEDDED_PACKAGES:",
		"WS_REQUIRE_FRONTEND_BUILD:",
		"node frontend/build.mjs --install",
		"python scripts/generate-package-assets.py --check",
		"run: bash scripts/ci-test-shard.sh lite all",
		"go test -short -race",
	} {
		if !strings.Contains(liteJob, want) {
			t.Errorf("lite job is missing %q", want)
		}
	}
	if !strings.Contains(string(workflow), "fetch-depth: ${{ startsWith(matrix.shard, 'ws-mcp') && '0' || '1' }}") {
		t.Error("the heavy cmd/ws-mcp shard needs the pinned Git history")
	}
	if strings.Count(string(workflow), "inputs.windows_shard") != 1 {
		t.Error("windows_shard must only filter the heavy matrix")
	}

	for _, stage := range []string{"generate", "check"} {
		t.Run("failed_"+stage, func(t *testing.T) {
			t.Setenv("FAIL_GENERATOR", stage)
			if err := os.WriteFile(logPath, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, path, "mcp")
			cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 43 {
				t.Fatalf("generator failure = %v, want exit 43: %s", err, out)
			}
			calls, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			want := "generate <scripts/generate-package-assets.py>\n"
			if stage == "check" {
				want += "generate <scripts/generate-package-assets.py> <--check>\n"
			}
			if string(calls) != want {
				t.Fatalf("failed generator calls = %q, want %q (no Go calls)", calls, want)
			}
		})
	}

	t.Setenv("FAIL_LIST", "1")
	cmd := exec.Command(bash, path, "all", "-list", ".")
	cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := cmd.Run(); err == nil {
		t.Fatal("failed package inventory must fail selection, not report a partial pass")
	}
}

func TestCIReleaseLongSkipGate(t *testing.T) {
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq unavailable")
	}
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-release.yml"))
	if err != nil {
		t.Fatal(err)
	}

	_, tail, ok := strings.Cut(string(workflow), "          predicate='\n")
	if !ok {
		t.Fatal("release job predicate missing")
	}
	predicate, _, ok := strings.Cut(tail, "\n          '")
	if !ok {
		t.Fatal("release job predicate unterminated")
	}
	type job struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	}
	ci, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, matrixTail, _ := strings.Cut(string(ci), "full_matrix='")
	matrixJSON, _, _ := strings.Cut(matrixTail, "'")
	var matrix []struct {
		OS    string `json:"os"`
		Shard string `json:"shard"`
	}
	if err := json.Unmarshal([]byte(matrixJSON), &matrix); err != nil {
		t.Fatal(err)
	}
	base := []job{{"select test matrix", "success"}, {"desktop change detection", "success"}, {"go test (ubuntu-latest, lite)", "success"}}
	for _, entry := range matrix {
		base = append(base, job{"go test (" + entry.OS + ", " + entry.Shard + ")", "success"})
	}
	base = append(base, job{"desktop tests (macos-15-intel)", "success"}, job{"desktop tests (windows-latest)", "success"}, job{"desktop tests (ubuntu-latest)", "success"})
	check := func(t *testing.T, jobs []job, want string) {
		t.Helper()
		if jobs == nil {
			jobs = []job{}
		}
		input, err := json.Marshal(map[string]any{"jobs": jobs})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(jq, "-r", predicate)
		cmd.Stdin = strings.NewReader(string(input))
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("gate = %s (%v), want %s", out, err, want)
		}
	}
	t.Run("empty", func(t *testing.T) { check(t, nil, "false") })
	t.Run("full", func(t *testing.T) { check(t, base, "true") })
	t.Run("legacy macOS label", func(t *testing.T) {
		jobs := append([]job{}, base...)
		for i := range jobs {
			if jobs[i].Name == "desktop tests (macos-15-intel)" {
				jobs[i].Name = "desktop tests (macos-latest)"
			}
		}
		check(t, jobs, "true")
	})
	for i, j := range base {
		t.Run("missing/"+j.Name, func(t *testing.T) {
			jobs := append([]job{}, base[:i]...)
			jobs = append(jobs, base[i+1:]...)
			check(t, jobs, "false")
		})
		for _, state := range []string{"failure", "cancelled", "skipped", "timed_out", ""} {
			t.Run(state+"/"+j.Name, func(t *testing.T) {
				jobs := append([]job{}, base...)
				jobs[i].Conclusion = state
				check(t, jobs, "false")
			})
		}
	}
	for _, name := range []string{"desktop tests", "desktop tests (" + "$" + "{{ matrix.os }})"} {
		t.Run("desktop omitted/"+name, func(t *testing.T) {
			jobs := append([]job{}, base[:len(base)-3]...)
			jobs = append(jobs, job{name, "skipped"})
			check(t, jobs, "true")
			jobs[1].Conclusion = "failure"
			check(t, jobs, "false")
		})
	}
	t.Run("all desktop skipped", func(t *testing.T) {
		jobs := append([]job{}, base...)
		for i := len(jobs) - 3; i < len(jobs); i++ {
			jobs[i].Conclusion = "skipped"
		}
		check(t, jobs, "true")
	})
	for _, name := range []string{"go test (ubuntu-latest, long)", "go test (windows-latest, long)", "unknown"} {
		for _, state := range []string{"success", "skipped", "failure", "cancelled", ""} {
			t.Run(name+"/"+state, func(t *testing.T) {
				jobs := append(append([]job{}, base...), job{name, state})
				want := "false"
				if state == "success" || (state == "skipped" && name != "unknown") {
					want = "true"
				}
				check(t, jobs, want)
			})
		}
	}
}

func TestCIReleaseElectronVersion(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, step, ok := strings.Cut(string(workflow), "      - name: Select the Electron build version\n")
	if !ok {
		t.Fatal("desktop version selector missing")
	}
	step, _, ok = strings.Cut(step, "\n\n")
	if !ok {
		t.Fatal("desktop version selector boundary missing")
	}
	_, body, ok := strings.Cut(step, "        run: |\n")
	if !ok {
		t.Fatal("desktop version selector shell missing")
	}
	for _, tt := range []struct {
		name, ref, refName, dryRun, dispatch, version string
		invalid                                       bool
	}{
		{name: "stable tag", ref: "refs/tags/v0.52.0", refName: "v0.52.0", version: "0.52.0"},
		{name: "canary tag", ref: "refs/tags/v0.52.0-canary.0", refName: "v0.52.0-canary.0", version: "0.52.0-canary.0"},
		{name: "other tag", ref: "refs/tags/v0.52.0-rc.1", refName: "v0.52.0-rc.1"},
		{name: "normal dispatch", ref: "refs/heads/develop", refName: "develop", dryRun: "false", dispatch: "0.52.0"},
		{name: "pull request", ref: "refs/pull/1/merge"},
		{name: "dry run stable", dryRun: "true", dispatch: "0.52.0", version: "0.52.0"},
		{name: "dry run canary", dryRun: "true", dispatch: "v0.52.0-canary.19", version: "0.52.0-canary.19"},
		{name: "dry run default", dryRun: "true", dispatch: "0.52.0-dev", invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			if err := os.WriteFile(output, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, "-c", body)
			cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output, "GITHUB_REF="+tt.ref,
				"GITHUB_REF_NAME="+tt.refName, "TAURI_DRY_RUN="+tt.dryRun, "DISPATCH_VERSION="+tt.dispatch)
			log, err := cmd.CombinedOutput()
			if tt.invalid {
				if err == nil || !strings.Contains(string(log), "::error::Set version") {
					t.Fatalf("selector accepted invalid dry-run version or failed unexpectedly: %v\n%s", err, log)
				}
			} else if err != nil {
				t.Fatalf("selector failed: %v\n%s", err, log)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tt.version != "" {
				want = "tauri_version=" + tt.version + "\n"
			}
			if string(data) != want {
				t.Fatalf("selector output = %q, want %q", data, want)
			}
		})
	}
}

func TestCIReleasePublication(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(workflow)
	_, publication, ok := strings.Cut(text, "      - name: Publish GitHub release assets\n")
	if !ok {
		t.Fatal("native publication step missing")
	}
	publication, _, ok = strings.Cut(publication, "\n  windows-smoke:")
	if !ok || !strings.Contains(publication, "if: startsWith(github.ref, 'refs/tags/') && !inputs.tauri_dry_run && (steps.route.outputs.tauri_version == '' || contains(steps.route.outputs.tauri_version, '-canary.'))") {
		t.Fatal("native publication must handle other prerelease and canary tags outside dry runs")
	}
	_, body, ok := strings.Cut(publication, "        run: |\n")
	if !ok {
		t.Fatal("native publication shell missing")
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if !strings.HasPrefix(line, "          ") {
			t.Fatalf("unexpected native publication indentation: %q", line)
		}
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dist"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dist", "native.bin"), []byte("fixture"), 0644); err != nil {
		t.Fatal(err)
	}
	gh := "#!/bin/sh\nif [ \"$2\" = view ]; then exit 1; fi\nprintf '<%s>\\n' \"$@\" >> \"$CALL_LOG\"\nprintf '<end>\\n' >> \"$CALL_LOG\"\n"
	if err := os.WriteFile(filepath.Join(root, "gh"), []byte(gh), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		tag    string
		canary bool
	}{
		{"v0.50.8", false},
		{"v0.50.9-canary.0", true},
		{"v12.3.4-canary.19", true},
		{"v0.50.9-canary.1-extra", false},
		{"v0.50.9-canary.x", false},
		{"v0.50.9-canary.1.2", false},
		{"v0.50.9-rc.1", false},
	} {
		t.Run(tt.tag, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "calls")
			cmd := exec.Command(bash, "-c", strings.Join(lines, "\n"))
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"), "GITHUB_REF_NAME="+tt.tag, "CALL_LOG="+log)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("publication failed: %v\n%s", err, out)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			want := "<release>\n<create>\n<" + tt.tag + ">\n<--title>\n<" + tt.tag + ">\n<--notes>\n<Automated ws-mcp release assets for " + tt.tag + ". " + electronCutoverWarning + ">\n"
			if tt.canary {
				want += "<--prerelease>\n<--latest=false>\n"
			}
			want += "<end>\n<release>\n<upload>\n<" + tt.tag + ">\n<dist/native.bin>\n<--clobber>\n<end>\n"
			if string(calls) != want {
				t.Fatalf("calls = %q, want %q", calls, want)
			}
		})
	}
	for _, removed := range []string{"desktop_dry_run", "desktop-build:", "desktop-release:", "tauri_route", "WERKSCHAFT_TAURI_RELEASE"} {
		if strings.Contains(text, removed) {
			t.Fatalf("retired desktop release contract still contains %q", removed)
		}
	}
	_, desktop, ok := strings.Cut(text, "\n  tauri-desktop:")
	if !ok {
		t.Fatal("legacy desktop release job ID missing")
	}
	for _, required := range []string{
		"needs: build",
		"if: needs.build.outputs.tauri_version != ''",
		"uses: ./.github/workflows/werkschaft-tauri-build.yml",
		"version: ${{ needs.build.outputs.tauri_version }}",
		"dry_run: ${{ inputs.tauri_dry_run || false }}",
	} {
		if !strings.Contains(desktop, required) {
			t.Fatalf("desktop release contract missing %q", required)
		}
	}
	tauri, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "werkschaft-tauri-build.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		"node scripts/assemble-daemon-input.cjs",
		"node scripts/package.cjs --release",
		"node scripts/verify-mac-archive.cjs",
		"node native/speech/build.cjs --platform ${{ matrix.platform }} --arch ${{ matrix.arch }}",
		"--speech-addon \"native/speech/dist/${{ matrix.platform }}-${{ matrix.arch }}/werkschaft-speech.node\"",
		"name: werkschaft-tauri-assets",
		"if: ${{ !inputs.dry_run && github.ref == format('refs/tags/v{0}', inputs.version) }}",
		"feed=\"$RUNNER_TEMP/tauri-release/werkschaft-tauri-update.json\"",
		"files=( \"$RUNNER_TEMP/ws-mcp-assets/\"* \"${desktop[@]}\" \"$feed\" \"${runtime[@]}\" )",
		"gh release upload \"$GITHUB_REF_NAME\" \"${desktop[@]}\" --repo \"$GITHUB_REPOSITORY\" --clobber",
		"gh release upload \"$GITHUB_REF_NAME\" \"$feed\" --repo \"$GITHUB_REPOSITORY\" --clobber",
		"gh release upload \"$GITHUB_REF_NAME\" \"${runtime[@]}\" --repo \"$GITHUB_REPOSITORY\" --clobber",
	} {
		if !strings.Contains(string(tauri), required) {
			t.Fatalf("Electron workflow contract missing %q", required)
		}
	}
	// Packaging copies the Electron runtime the electron package's installer
	// downloads; the package has no install script, so npm ci alone leaves none.
	if !strings.Contains(string(tauri), "npm ci --no-audit --no-fund\n          node node_modules/electron/install.js\n") {
		t.Fatal("Electron packaging must install the pinned Electron runtime")
	}
	for _, retired := range []string{"cargo test", "tauri-cli", "--features custom-protocol"} {
		if strings.Contains(string(tauri), retired) {
			t.Fatalf("Electron packaging workflow still contains %q", retired)
		}
	}
}

// The runtime feed the release workflows sign and publish must be the one
// `ws-mcp runtime fetch` reads, verified by the key every release build embeds.
func TestCIRuntimeFeedContract(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(parts...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	workflows := filepath.Join("..", "..", "..", ".github", "workflows")
	tauri := read(workflows, "werkschaft-tauri-build.yml")
	release := read(workflows, "ws-mcp-release.yml")
	canary := read(workflows, "ws-canary.yml")
	build := read("..", "..", "scripts", "build-release-assets.sh")

	// Feed URLs: stable is the latest release's asset, canary the moving
	// runtime-canary release's asset, both in the repository that publishes.
	const releases = "https://github.com/kang-sw/werkschaft/releases/"
	if got := wsruntimeupdate.DefaultManifestURL("stable"); got != releases+"latest/download/ws-mcp-runtime.json" {
		t.Fatalf("stable feed URL = %q", got)
	}
	if got := wsruntimeupdate.DefaultManifestURL("canary"); got != releases+"download/runtime-canary/ws-mcp-runtime.json" {
		t.Fatalf("canary feed URL = %q", got)
	}
	upload := "gh release upload runtime-canary \"$RUNNER_TEMP/runtime-release/ws-mcp-runtime.json\" \\\n" +
		"                \"$RUNNER_TEMP/runtime-release/ws-mcp-runtime.json.sig\""
	if !strings.Contains(tauri, upload) {
		t.Fatal("canary tag publish must refresh the runtime-canary feed")
	}
	if !strings.Contains(canary, "gh release upload runtime-canary \"$runtime/ws-mcp-runtime.json\" \"$runtime/ws-mcp-runtime.json.sig\"") {
		t.Fatal("ws-canary prerelease publish must refresh the runtime-canary feed")
	}
	for _, flags := range []string{"--prerelease --latest=false", "sort -V"} {
		_, tail, _ := strings.Cut(tauri, "# The canary runtime feed: the moving runtime-canary prerelease.")
		_, canaryTail, _ := strings.Cut(canary, "name: Point the runtime-canary feed")
		if !strings.Contains(tail, flags) || !strings.Contains(canaryTail, flags) {
			t.Fatalf("runtime-canary publishers must use %q", flags)
		}
	}
	for _, required := range []string{
		"node scripts/runtime-manifest.cjs pack",
		"--platform \"${{ matrix.runtime }}\"",
		"runtime: darwin-arm64",
		"runtime: windows-amd64",
		"runtime: linux-amd64",
		"node \"$manifest\" generate --version \"$RELEASE_VERSION\" --channel \"$channel\"",
		"--url-base \"https://github.com/$GITHUB_REPOSITORY/releases/download/v$RELEASE_VERSION/\"",
		"node \"$manifest\" verify --dir \"$out\"",
		"name: ws-mcp-runtime-assets",
		"TAURI_SIGNING_PRIVATE_KEY: ${{ secrets.signing_key }}",
	} {
		if !strings.Contains(tauri, required) {
			t.Fatalf("runtime feed contract missing %q", required)
		}
	}
	if !strings.Contains(canary, "name: ws-mcp-runtime-assets") || !strings.Contains(canary, "\"$RUNNER_TEMP/runtime-release/\"* )") {
		t.Fatal("ws-canary publish must attach the runtime feed assets")
	}

	// Every ws-mcp build embeds the runtime update key through the same ldflag.
	if !strings.Contains(build, "-X "+wsruntimeupdate.DefaultPubkeyLDFlag+"=$runtime_pubkey") ||
		!strings.Contains(build, "-ldflags \"$ldflags\"") {
		t.Fatal("build-release-assets.sh must merge the DefaultPubkey ldflag into its ldflags")
	}
	for name, text := range map[string]string{"ws-mcp-release.yml": release, "ws-canary.yml": canary} {
		if n := strings.Count(text, "WS_RUNTIME_DEFAULT_PUBKEY: ${{"); n != 2 {
			t.Fatalf("%s sets WS_RUNTIME_DEFAULT_PUBKEY on %d builds, want 2 (assets, Windows smoke)", name, n)
		}
		if !strings.Contains(text, "-X "+wsruntimeupdate.DefaultPubkeyLDFlag+"=$($env:WS_RUNTIME_DEFAULT_PUBKEY)") {
			t.Fatalf("%s Windows smoke build does not embed DefaultPubkey", name)
		}
	}
}

const electronCutoverWarning = "Electron 0.55 upgrade: unsent drafts and browser-local UI state do not transfer from Tauri. Send or save drafts before updating. Runtime, daemon, session and ticket data are retained; Tauri browser profiles remain untouched for rollback."

func TestCIElectronCutoverContracts(t *testing.T) {
	workflows := filepath.Join("..", "..", "..", ".github", "workflows")
	for _, name := range []string{"ws-mcp-release.yml", "ws-canary.yml", "werkschaft-tauri-build.yml"} {
		raw, err := os.ReadFile(filepath.Join(workflows, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if !strings.Contains(text, electronCutoverWarning) {
			t.Errorf("%s must warn release users before the shell switch", name)
		}
		if strings.Contains(text, "agents-plugin-ws/") || strings.Contains(text, "0.54.2-dev") {
			t.Errorf("%s must use the unified checkout version authority", name)
		}
	}
	raw, err := os.ReadFile(filepath.Join(workflows, "werkschaft-tauri-build.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "--platform \"${{ matrix.platform }}\" --package wsflow") {
		t.Fatal("Electron releases must assemble the canonical wsflow package")
	}
	ci, err := os.ReadFile(filepath.Join(workflows, "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, desktop, ok := strings.Cut(string(ci), "\n  desktop:\n")
	if !ok {
		t.Fatal("desktop test job missing")
	}
	desktop, _, _ = strings.Cut(desktop, "\n  # Explicit job names")
	for _, required := range []string{
		"run: npm test",
		"working-directory: agents-plugin-tool/desktop/native/speech",
		"cargo test --locked",
		"cargo clippy --locked --all-targets -- -D warnings",
	} {
		if !strings.Contains(desktop, required) {
			t.Errorf("desktop CI contract missing %q", required)
		}
	}
	for _, retired := range []string{"custom-protocol", "tauri-cli", "cargo test --locked --features"} {
		if strings.Contains(desktop, retired) {
			t.Errorf("desktop CI still builds the retired shell: %q", retired)
		}
	}
}

func TestReleaseAssetsDefaultVersionUsesWSFlow(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node unavailable")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-release-assets.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(raw), "source_commit=")
	if !ok {
		t.Fatal("release version selection boundary missing")
	}
	root := t.TempDir()
	scriptDir := filepath.Join(root, "agents-plugin-tool", "scripts")
	if err := os.MkdirAll(scriptDir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, version := range map[string]string{"agents-plugin-wsflow": "0.55.7", "agents-plugin-ws": "0.53.0"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(`{"plugin_version":"`+version+`"}`), 0644); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(scriptDir, "build-release-assets.sh")
	if err := os.WriteFile(script, []byte(prefix+"printf '%s\\n' \"$version\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	resolver, err := os.ReadFile(filepath.Join("..", "..", "scripts", "resolve-release-version.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "resolve-release-version.cjs"), resolver, 0644); err != nil {
		t.Fatal(err)
	}
	// Native Windows Node cannot execute an extensionless shell git stub.
	// Use real tags so Bash and the resolver exercise the same Git executable.
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("init", "--quiet")
	gitRun("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "fixture")
	for _, tt := range []struct {
		name, argument, tag, want string
	}{
		{"untagged checkout", "", "", "0.55.7-dev"},
		{"stable tag", "", "v0.55.7", "0.55.7"},
		{"canary tag", "", "v0.55.7-canary.1", "0.55.7-canary.1"},
		{"explicit dispatch", "v0.55.8-dev", "v0.55.7", "0.55.8-dev"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.tag != "" {
				gitRun("-c", "tag.gpgsign=false", "tag", tt.tag)
				defer gitRun("tag", "-d", tt.tag)
			}
			cmd := exec.Command(bash, script, tt.argument)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != tt.want {
				t.Fatalf("version = %q (%v), want %q", out, err, tt.want)
			}
		})
	}
}

func TestBumpWSVersionWritesLF(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "bump-ws-version.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if !strings.Contains(script, `newline="\n"`) {
		t.Fatal(`bump-ws-version.sh must open files with newline="\n" so Windows runs do not emit CRLF`)
	}
	for _, line := range strings.Split(script, "\n") {
		if strings.Contains(line, ".write_text(") && !strings.Contains(line, `newline="\n"`) {
			t.Fatalf("bump-ws-version.sh has write_text call without explicit LF newline: %s", strings.TrimSpace(line))
		}
	}
}

func readDesktopDetectionScript(t *testing.T) (string, string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(workflow), "      - name: Detect desktop changes")
	if !ok {
		t.Fatal("detection step missing")
	}
	_, tail, ok = strings.Cut(tail, "        run: |\n")
	if !ok {
		t.Fatal("detection script missing")
	}
	script, _, _ := strings.Cut(tail, "\n  desktop:")
	return bash, script
}

func TestCIDesktopChangeDetection(t *testing.T) {
	bash, script := readDesktopDetectionScript(t)
	dir := t.TempDir()
	git := `#!/bin/bash
quotepath=true
while [ "${1:-}" = -c ]; do
  if [ "${2:-}" = core.quotePath=false ]; then quotepath=false; fi
  shift 2
done
case "$1" in
fetch) exit "$FETCH_STATUS";;
merge-base) exit "$MERGE_STATUS";;
diff)
  shift
  nul=false
  for arg in "$@"; do
    if [ "$arg" = -z ]; then nul=true; fi
  done
  if [ "$DIFF_STATUS" -ne 0 ]; then
    exit "$DIFF_STATUS"
  fi
  if [ -n "$CHANGED" ]; then
    while IFS= read -r item; do
      if [ "$nul" = true ]; then
        printf '%s\0' "$item"
      elif [ "$quotepath" = true ] && printf '%s' "$item" | LC_ALL=C grep -q '[^ -~]'; then
        printf '"quoted-%s"\n' "$item"
      elif printf '%s' "$item" | grep -q '["\	\\]'; then
        printf '"quoted-%s"\n' "$item"
      else
        printf '%s\n' "$item"
      fi
    done <<< "$CHANGED"
  fi
  exit 0;;
*) exit 99;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, event, force, changed, fetch, merge, diff, want string }{
		{"manual unchanged", "workflow_dispatch", "false", "", "0", "0", "0", "false"},
		{"manual go only", "workflow_dispatch", "false", "agents-plugin-tool/internal/foo.go", "0", "0", "0", "false"},
		{"manual go quoted only", "workflow_dispatch", "false", "agents-plugin-tool/internal/a\t\"b.go", "0", "0", "0", "false"},
		{"manual desktop", "workflow_dispatch", "false", "agents-plugin-tool/desktop/native/speech/src/lib.rs", "0", "0", "0", "true"},
		{"manual non-ascii desktop", "workflow_dispatch", "false", "agents-plugin-tool/desktop/한글.txt", "0", "0", "0", "true"},
		{"manual quote desktop", "workflow_dispatch", "false", "agents-plugin-tool/desktop/a\"b.txt", "0", "0", "0", "true"},
		{"manual tab desktop", "workflow_dispatch", "false", "agents-plugin-tool/desktop/a\tb.txt", "0", "0", "0", "true"},
		{"manual mixed second desktop", "workflow_dispatch", "false", "agents-plugin-tool/internal/foo.go\nagents-plugin-tool/desktop/a\"b.txt", "0", "0", "0", "true"},
		{"manual workflow", "workflow_dispatch", "false", ".github/workflows/ws-mcp-ci.yml", "0", "0", "0", "true"},
		{"manual electron build", "workflow_dispatch", "false", ".github/workflows/werkschaft-tauri-build.yml", "0", "0", "0", "true"},
		{"forced", "workflow_dispatch", "true", "", "0", "0", "0", "true"},
		{"fetch unavailable", "workflow_dispatch", "false", "", "1", "0", "0", "true"},
		{"no merge base", "workflow_dispatch", "false", "", "0", "1", "0", "true"},
		{"diff failed", "workflow_dispatch", "false", "", "0", "0", "1", "true"},
		{"pr unchanged", "pull_request", "", "", "0", "0", "0", "false"},
		{"pr desktop", "pull_request", "", "agents-plugin-tool/desktop/electron/main.cjs", "0", "0", "0", "true"},
		{"pr diff failed", "pull_request", "", "", "0", "0", "1", "true"},
		{"reusable", "workflow_call", "", "", "0", "0", "0", "true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"EVENT="+tt.event, "FORCE_DESKTOP="+tt.force, "CHANGED="+tt.changed,
				"FETCH_STATUS="+tt.fetch, "MERGE_STATUS="+tt.merge, "DIFF_STATUS="+tt.diff,
				"BASE=base", "HEAD=head", "GITHUB_OUTPUT="+output)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			out, err := os.ReadFile(output)
			if err != nil || strings.TrimSpace(string(out)) != "desktop="+tt.want {
				t.Fatalf("output = %s (%v), want %s", out, err, tt.want)
			}
		})
	}
}
