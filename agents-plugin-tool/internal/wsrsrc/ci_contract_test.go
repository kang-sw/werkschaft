package wsrsrc

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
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
	t.Setenv("CI_TEST_SHARD_PREPARED_ASSETS", "")
	// This fixture tests legacy selection/flag forwarding, not retry evidence.
	t.Setenv("WS_TEST_MAX_RETRIES", "0")
	// Model an outer CI shard's log directory. Nested shard commands must use
	// their own temporary logs and leave the outer writer's files untouched.
	outerLogs := t.TempDir()
	t.Setenv("WS_SHARD_LOG_DIR", outerLogs)
	t.Setenv("CI_TEST_SHARD_MAX_RUN_BYTES", "")
	t.Cleanup(func() {
		entries, err := os.ReadDir(outerLogs)
		if err != nil || len(entries) != 0 {
			t.Errorf("nested shards touched outer log directory: entries=%v, err=%v", entries, err)
		}
	})
	shardEnv := func() []string {
		var env []string
		for _, entry := range os.Environ() {
			key := strings.ToUpper(strings.SplitN(entry, "=", 2)[0])
			if !strings.HasPrefix(key, "WS_SHARD_") && !strings.HasPrefix(key, "WS_TEST_RETRY_") {
				env = append(env, entry)
			}
		}
		return env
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
    example/internal/execjob \
    example/internal/holderhub \
    example/internal/wsauditstore \
    example/internal/wsdoc \
    example/internal/wsext \
    example/internal/wsfuture \
    example/internal/wsgit \
    example/internal/wsholdergo \
    example/internal/wsi18n \
    example/internal/wsindex \
    example/internal/wsledger \
    example/internal/wsledger/child \
    example/internal/wslive \
    example/internal/wslock \
    example/internal/wslockhistory \
    example/internal/wsmeta \
    example/internal/wsrationale \
    example/internal/wsrationalecache \
    example/internal/wsremote \
    example/internal/wsremoterelay \
    example/internal/wsreview \
    example/internal/wsrsrc \
    example/internal/wstracker \
    example/internal/wstrackerhost \
    example/internal/wswhiteboard
elif [[ "$1" == env ]]; then
  echo
elif [[ "$2" == -tags=heavy && "$3" == -list ]]; then
  # Without the browser tag: ExampleZ, TestB and TestD are browser-only.
  if [[ "${FAIL_HEAVY_LIST:-}" == 1 ]]; then exit 42; fi
  printf '%s\n' TestZZHeavy TestF TestC TestE TestA FuzzX TestG TestH TestI TestJ
elif [[ "$2" == -list || "${3:-}" == -list ]]; then
  # Twelve ordinary names: mcp's 12-way split must select a test in every shard.
  printf '%s\n' TestD TestF TestB TestA TestE TestC ExampleZ FuzzX TestG TestH TestI TestJ
  if [[ "$2" == -tags=heavy,browser ]]; then
    printf '%s\n' TestZZHeavy
    if [[ "${WITH_COMPOSITE:-}" == 1 ]]; then echo TestCompositeAccumulationBudgetBrowser; fi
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
	runWithEnv := func(extraEnv []string, args ...string) []string {
		t.Helper()
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		cmd.Env = append(cmd.Env, extraEnv...)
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
		// Pin tags on package discovery, test discovery, execution and compilation.
		wantTag := "-tags=heavy,browser"
		if args[0] == "lite" {
			wantTag = "-tags=browser"
		}
		for _, call := range lines {
			if !strings.HasPrefix(call, "go <list ") && !strings.HasPrefix(call, "go <test ") {
				continue
			}
			if args[0] == "verify" {
				if !strings.Contains(call, " -tags=heavy,browser ") && !strings.Contains(call, " -tags=browser ") {
					t.Fatalf("verify discovery lost browser tag: %s", call)
				}
			} else if args[0] == "browser" && strings.HasPrefix(call, "go <test -tags=heavy -list . ") {
				continue // the inventory the browser lane subtracts
			} else if !strings.Contains(call, " "+wantTag+" ") {
				t.Fatalf("%v: discovery/execution requires %s: %s", args, wantTag, call)
			}
		}
		var linesOut []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if !strings.HasPrefix(line, "[ci-test-shard]") {
				linesOut = append(linesOut, line)
			}
		}
		return linesOut
	}
	run := func(args ...string) []string {
		t.Helper()
		return runWithEnv(nil, args...)
	}

	wantRest := []string{
		"example/internal/execjob", "example/internal/holderhub", "example/internal/wsauditstore",
		"example/internal/wsdoc", "example/internal/wsext", "example/internal/wsfuture",
		"example/internal/wsgit", "example/internal/wsholdergo", "example/internal/wsi18n",
		"example/internal/wsindex", "example/internal/wsledger/child", "example/internal/wslive",
		"example/internal/wslock", "example/internal/wslockhistory", "example/internal/wsmeta",
		"example/internal/wsrationale", "example/internal/wsrationalecache", "example/internal/wsremote",
		"example/internal/wsremoterelay", "example/internal/wsreview", "example/internal/wsrsrc",
		"example/internal/wstracker", "example/internal/wswhiteboard",
	}
	wantAll := append([]string{"example/cmd/ws-mcp", "example/internal/mcp", "example/internal/wsagent", "example/internal/wsdashboard"}, wantRest...)
	sort.Strings(wantAll)
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"all"}, wantAll},
		{[]string{"rest"}, wantRest},
		{[]string{"mcp+wsagent+rest"}, append([]string{"./internal/mcp", "./internal/wsagent"}, wantRest...)},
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
		{
			[]string{"wswhiteboard"},
			[]string{"./internal/wswhiteboard"},
		},
	} {
		t.Run(strings.Join(tt.args, "_"), func(t *testing.T) {
			want := append([]string{"test", "-count=1", "-timeout", "20m", "-tags=heavy,browser", "-list", "."}, tt.want...)
			if got := run(append(tt.args, "-list", ".")...); !reflect.DeepEqual(got, want) {
				t.Fatalf("selection = %q, want %q", got, want)
			}
		})
	}

	// Lite composes with package selectors, preserving package membership and
	// forwarding build/test flags. Bare selectors retain the full argument list.
	// Indexed test shards here avoid TestZZHeavy, which only the full lane has.
	for _, selector := range [][]string{
		{"all"}, {"rest"}, {"rest", "0", "2"}, {"rest", "1", "2"}, {"mcp+wsagent+rest"},
		{"rest", "0", "3"}, {"rest", "1", "3"}, {"rest", "2", "3"},
		{"rest", "0", "4"}, {"rest", "1", "4"}, {"rest", "2", "4"}, {"rest", "3", "4"},
		{"long"}, {"mcp"}, {"wsdashboard"}, {"ws-mcp"}, {"wsagent"}, {"mcp", "1", "4"}, {"wsagent", "0", "7"}, {"wsdashboard", "1", "2"},
		{"wswhiteboard"}, {"wswhiteboard", "1", "2"},
	} {
		args := append(append([]string{}, selector...), "-race", "-v", "-parallel", "3")
		full := run(args...)
		if len(full) < 5 || full[4] != "-tags=heavy,browser" {
			t.Fatalf("full %v did not set heavy tag: %q", selector, full)
		}
		want := append([]string{}, full...)
		want[4] = "-tags=browser"
		want = append(want[:5], append([]string{"-short"}, want[5:]...)...)
		if got := run(append([]string{"lite"}, args...)...); !reflect.DeepEqual(got, want) {
			t.Fatalf("lite %v = %q, want %q", selector, got, want)
		}
	}
	for _, args := range [][]string{{"lite", "verify"}, {"lite"}, {"lite", "unknown"}, {"lite", "lite", "all"}} {
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "invalid lite selector:") {
			t.Fatalf("%v = %v, %s; want invalid selector exit 2", args, err, out)
		}
	}

	for _, args := range [][]string{
		{"all", "-tags", "custom"},
		{"wsdashboard", "1", "2", "-tags=custom"},
		{"lite", "wsdashboard", "1", "2", "--tags=heavy,browser"},
	} {
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "build tags are set by the full or lite selector") {
			t.Fatalf("%v = %v, %s; want build tag rejection exit 2", args, err, out)
		}
	}

	// Every rest map covers each package once, including the unpinned (future)
	// ones that follow the sorted round robin. The buckets are exact: CI runs the
	// 4-way map, and the 3-way and legacy 2-way maps keep their own pins.
	for _, buckets := range [][]string{
		{
			"wsauditstore wsgit wsindex wslive" + " execjob wsdoc wsfuture wsledger/child wslockhistory wsrationale wsremoterelay wstracker",
			"wsholdergo wsremote wsreview wswhiteboard" + " holderhub wsext wsi18n wslock wsmeta wsrationalecache wsrsrc",
		},
		{
			"holderhub wsholdergo wsi18n wsmeta wsrationalecache wswhiteboard" + " wsfuture",
			"wsdoc wsgit wslock wslockhistory wsrationale wsremote wsreview" + " wsledger/child",
			"execjob wsauditstore wsext wsindex wsremoterelay wsrsrc wstracker" + " wslive",
		},
		{
			"wsext wsholdergo wsmeta wswhiteboard" + " wsfuture",
			"wslock wsremoterelay wsreview wsrsrc wstracker" + " wsledger/child",
			"holderhub wsauditstore wsdoc wslockhistory wsrationalecache wsremote" + " wslive",
			"execjob wsgit wsi18n wsindex wsrationale",
		},
	} {
		count := strconv.Itoa(len(buckets))
		var union []string
		for i, bucket := range buckets {
			var want []string
			for _, name := range strings.Fields(bucket) {
				want = append(want, "example/internal/"+name)
			}
			sort.Strings(want)
			got := run("rest", strconv.Itoa(i), count, "-list", ".")[7:] // strip: test -count=1 -timeout 20m -tags=heavy,browser -list .
			if !reflect.DeepEqual(got, want) {
				t.Errorf("rest %d %s = %q, want %q", i, count, got, want)
			}
			union = append(union, got...)
		}
		sort.Strings(union)
		if !reflect.DeepEqual(union, wantRest) {
			t.Fatalf("rest %s-way union = %q, want each once: %q", count, union, wantRest)
		}
	}

	// Sorted top-level tests partition without overlap, including examples/fuzz.
	for i, pattern := range []string{"^(ExampleZ|TestC|TestG|TestZZHeavy)$", "^(FuzzX|TestD|TestH)$", "^(TestA|TestE|TestI)$", "^(TestB|TestF|TestJ)$"} {
		index := string(rune('0' + i))
		want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy,browser", "-run", pattern, "-list", ".", "./internal/mcp"}
		if got := run("mcp", index, "4", "-list", "."); !reflect.DeepEqual(got, want) {
			t.Fatalf("mcp %s = %q, want %q", index, got, want)
		}
	}
	for i, pattern := range []string{"^(ExampleZ|TestA|TestC|TestE|TestG|TestI|TestZZHeavy)$", "^(FuzzX|TestB|TestD|TestF|TestH|TestJ)$"} {
		index := string(rune('0' + i))
		want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy,browser", "-run", pattern, "-list", ".", "./internal/wsdashboard"}
		if got := run("wsdashboard", index, "2", "-list", "."); !reflect.DeepEqual(got, want) {
			t.Fatalf("wsdashboard %s = %q, want %q", index, got, want)
		}
	}
	for _, pkg := range []string{"./cmd/ws-mcp", "./internal/wsagent"} {
		for i, pattern := range []string{"^(ExampleZ|TestA|TestC|TestE|TestG|TestI|TestZZHeavy)$", "^(FuzzX|TestB|TestD|TestF|TestH|TestJ)$"} {
			index := string(rune('0' + i))
			want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy,browser", "-run", pattern, "-list", ".", pkg}
			selector := map[string]string{"./cmd/ws-mcp": "ws-mcp", "./internal/wsagent": "wsagent"}[pkg]
			if got := run(selector, index, "2", "-list", "."); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s %s = %q, want %q", selector, index, got, want)
			}
		}
	}

	t.Run("browser_lane", func(t *testing.T) {
		selection := func(env []string, args ...string) string {
			t.Helper()
			got := runWithEnv(env, append(append([]string{"browser"}, args...), "-list", ".")...)
			pkg := map[string]string{"ws-mcp": "./cmd/ws-mcp"}[args[0]]
			if pkg == "" {
				pkg = "./internal/" + args[0]
			}
			if len(got) != 10 {
				t.Fatalf("browser %v = %q", args, got)
			}
			want := []string{"test", "-count=1", "-timeout", "20m", "-tags=heavy,browser", "-run", got[6], "-list", ".", pkg}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("browser %v = %q, want %q", args, got, want)
			}
			return got[6]
		}
		const all = "^(ExampleZ|TestB|TestD)$"
		for _, pkg := range []string{"wsdashboard", "wswhiteboard", "ws-mcp", "mcp", "wsagent"} {
			if got := selection(nil, pkg); got != all {
				t.Errorf("browser %s selected %s, want %s", pkg, got, all)
			}
		}
		if got := selection([]string{"WITH_COMPOSITE=1"}, "wsdashboard"); got != all {
			t.Errorf("browser lane kept the composite gate: %s", got)
		}
		for _, n := range []int{2, 3} {
			var union []string
			for i := 0; i < n; i++ {
				pattern := selection(nil, "wsdashboard", strconv.Itoa(i), strconv.Itoa(n))
				union = append(union, strings.Split(strings.TrimSuffix(strings.TrimPrefix(pattern, "^("), ")$"), "|")...)
			}
			sort.Strings(union)
			if want := []string{"ExampleZ", "TestB", "TestD"}; !reflect.DeepEqual(union, want) {
				t.Errorf("browser wsdashboard /%d = %q, want each of %q once", n, union, want)
			}
		}

		reject := func(env []string, code int, message string, args ...string) {
			t.Helper()
			if err := os.WriteFile(logPath, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, append([]string{path, "browser"}, args...)...)
			cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
			cmd.Env = append(cmd.Env, env...)
			out, err := cmd.CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != code || !strings.Contains(string(out), message) {
				t.Errorf("browser %v = %v, %s; want exit %d with %q", args, err, out, code, message)
			}
			calls, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(calls), " -run ") {
				t.Errorf("browser %v reached a test run: %s", args, calls)
			}
		}
		for _, args := range [][]string{
			{}, {"all"}, {"rest"}, {"long"}, {"verify"}, {"lite"}, {"lite", "mcp"}, {"mcp+wsagent"}, {"wspiruntime"},
		} {
			reject(nil, 2, "invalid browser selector:", args...)
		}
		for _, flag := range []string{"-tags=browser", "-short", "-run=TestB", "--run", "-skip", "-test.skip=TestB"} {
			reject(nil, 2, "", "wsdashboard", "0", "2", flag)
		}
		reject(nil, 1, "selected no tests", "wsdashboard", "3", "4", "-list", ".")
		reject([]string{"FAIL_HEAVY_LIST=1"}, 42, "", "wsdashboard", "-list", ".")
	})

	for _, args := range [][]string{
		{"wswhiteboard+rest"}, {"lite", "mcp+wswhiteboard"},
		{"mcp+unknown"}, {"mcp+mcp"}, {"mcp+"}, {"+mcp"}, {"mcp++rest"}, {"mcp+rest", "0", "2"},
		{"lite", "mcp+unknown"}, {"lite", "mcp+rest", "0", "2"},
	} {
		cmd := exec.Command(bash, append([]string{path}, args...)...)
		cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "selector") {
			t.Fatalf("%v = %v, %s; want joined selector exit 2", args, err, out)
		}
	}
	// A union is one test invocation so go test can overlap independent packages.
	run("mcp+wsagent+rest", "-race", "-v")
	calls, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(calls), "go <test "); n != 1 {
		t.Fatalf("joined selector made %d go test calls: %s", n, calls)
	}
	t.Run("prepared_assets", func(t *testing.T) {
		t.Setenv("CI_TEST_SHARD_PREPARED_ASSETS", "1")
		assets := []string{"internal/wspackage/generated/wsflow/runtime.json", "internal/wsdashboard/assets/generated/ws-view.mjs"}
		for _, asset := range assets {
			target := filepath.Join(root, filepath.FromSlash(asset))
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("prepared"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		check := func(wantOK bool) {
			t.Helper()
			if err := os.WriteFile(logPath, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, path, "mcp")
			cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			calls, readErr := os.ReadFile(logPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if (err == nil) != wantOK {
				t.Fatalf("prepared assets success=%t: %v: %s", wantOK, err, out)
			}
			if strings.Contains(string(calls), "generate") || !wantOK && strings.Contains(string(calls), "go <") {
				t.Fatalf("unexpected prepared asset calls: %s", calls)
			}
			if wantOK && !strings.Contains(string(calls), "go <test ") {
				t.Fatalf("prepared assets never reached go test: %s", calls)
			}
		}
		check(true)
		for _, asset := range assets {
			target := filepath.Join(root, filepath.FromSlash(asset))
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			check(false)
			if err := os.WriteFile(target, nil, 0644); err != nil {
				t.Fatal(err)
			}
			check(false)
			if err := os.WriteFile(target, []byte("prepared"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	})

	// A regex over CI_TEST_SHARD_MAX_RUN_BYTES compiles once and runs the
	// binary from the package directory in batches that each fit the cap,
	// with build flags kept for the compile and test flags translated.
	if err := os.MkdirAll(filepath.Join(root, "internal", "wsdashboard"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CI_TEST_SHARD_MAX_RUN_BYTES", "20") // the whole ^(FuzzX|TestB|TestD|TestF|TestH|TestJ)$ is 39 B
	got := run("wsdashboard", "1", "2", "-race", "-v", "-parallel", "3", "-short=true")
	wantBatched := []string{
		"build:-count=1", "build:-timeout", "build:8m", "build:-tags=heavy,browser", "build:-race", "build:-v", "build:-parallel", "build:3", "build:-short=true", "build:./internal/wsdashboard",
		"ci-test-shard: ./internal/wsdashboard batch 1 (15 B regex)",
		"bin:wsdashboard", "-test.paniconexit0", "-test.count=1", "-test.timeout=8m", "-test.v", "-test.parallel=3", "-test.short=true", "-test.run=^(FuzzX|TestB)$",
		"ci-test-shard: ./internal/wsdashboard batch 2 (15 B regex)",
		"bin:wsdashboard", "-test.paniconexit0", "-test.count=1", "-test.timeout=8m", "-test.v", "-test.parallel=3", "-test.short=true", "-test.run=^(TestD|TestF)$",
		"ci-test-shard: ./internal/wsdashboard batch 3 (15 B regex)",
		"bin:wsdashboard", "-test.paniconexit0", "-test.count=1", "-test.timeout=8m", "-test.v", "-test.parallel=3", "-test.short=true", "-test.run=^(TestH|TestJ)$",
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
			if line == "build:-short=true" || line == "-test.short=true" {
				continue
			}
			if lite && line == "build:-tags=heavy,browser" {
				line = "build:-tags=browser"
			}
			want = append(want, line)
			if lite && line == "build:-tags=browser" {
				want = append(want, "build:-short")
			}
			if lite && line == "-test.timeout=8m" {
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

	t.Run("deadline_override_timeout", func(t *testing.T) {
		timeoutRe := regexp.MustCompile(`^-timeout ([0-9]+)s$`)
		extractTimeout := func(t *testing.T, got []string) (string, int) {
			t.Helper()
			for i := 0; i+1 < len(got); i++ {
				if got[i] == "-timeout" {
					flag := got[i] + " " + got[i+1]
					m := timeoutRe.FindStringSubmatch(flag)
					if m == nil {
						t.Fatalf("emitted timeout %q does not match %s in %q", flag, timeoutRe, got)
					}
					secs, err := strconv.Atoi(m[1])
					if err != nil {
						t.Fatalf("parse timeout %q: %v", flag, err)
					}
					return flag, secs
				}
			}
			t.Fatalf("missing -timeout flag in %q", got)
			return "", 0
		}
		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "whole_package", args: []string{"lite", "mcp"}},
			{name: "single_batch_shard", args: []string{"mcp", "0", "4"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := runWithEnv([]string{"WS_SHARD_DEADLINE_SEC=2400"}, tc.args...)
				flag, secs := extractTimeout(t, got)
				if secs < 60 || secs > 2340 {
					t.Fatalf("%v emitted %q (%ds), want 60 <= v <= 2340", tc.args, flag, secs)
				}
				gotClamped := runWithEnv([]string{"WS_SHARD_DEADLINE_SEC=30"}, tc.args...)
				if flagClamped, _ := extractTimeout(t, gotClamped); flagClamped != "-timeout 60s" {
					t.Fatalf("%v with WS_SHARD_DEADLINE_SEC=30 emitted %q, want -timeout 60s", tc.args, flagClamped)
				}
			})
		}
	})

	// Self-check verify mode must pass on the synthetic module.
	if out := run("verify"); len(out) != 2 || !strings.HasPrefix(out[0], "OK: full:") || !strings.HasPrefix(out[1], "OK: lite:") {
		t.Fatalf("verify output = %q, want full and lite OK summaries", out)
	} else {
		for _, line := range out {
			for _, want := range []string{"rest[5,6,7,5]", "rest/4, rest/3 and legacy rest/2 package partitions", "mcp/2+12", "wsdashboard/3+6", "ws-mcp/3", "wsagent/7"} {
				if !strings.Contains(line, want) {
					t.Errorf("verify output missing %q: %s", want, line)
				}
			}
		}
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
		shards := []string{"mcp 0 2", "mcp 1 2", "wsagent", "rest", "ws-mcp", "wsdashboard 0 3", "wsdashboard 1 3", "wsdashboard 2 3"}
		if runner == "windows-latest" {
			shards = []string{
				"mcp 0 12", "mcp 1 12", "mcp 2 12", "mcp 3 12", "mcp 4 12", "mcp 5 12",
				"mcp 6 12", "mcp 7 12", "mcp 8 12", "mcp 9 12", "mcp 10 12", "mcp 11 12",
				"ws-mcp 0 3", "ws-mcp 1 3", "ws-mcp 2 3",
				"wsagent 0 7", "wsagent 1 7", "wsagent 2 7", "wsagent 3 7", "wsagent 4 7", "wsagent 5 7", "wsagent 6 7",
				"wsdashboard 0 6", "wsdashboard 1 6", "wsdashboard 2 6", "wsdashboard 3 6", "wsdashboard 4 6", "wsdashboard 5 6",
				"rest 0 4", "rest 1 4", "rest 2 4", "rest 3 4",
			}
		}
		for _, args := range shards {
			f := strings.Fields(args)
			shard := strings.ReplaceAll(f[0], "+", "-")
			if len(f) == 3 {
				shard += "-" + f[1]
			}
			wantMatrix = append(wantMatrix, matrixEntry{runner, shard, args})
		}
	}
	if !reflect.DeepEqual(gotMatrix, wantMatrix) {
		t.Fatalf("ws-mcp-ci.yml full_matrix = %+v, want %+v", gotMatrix, wantMatrix)
	}
	// The debug input offers exactly `all` and every Windows leg.
	wantOptions := []string{"all"}
	for _, entry := range wantMatrix {
		if entry.OS == "windows-latest" {
			wantOptions = append(wantOptions, entry.Shard)
		}
	}
	dispatch := ciMappingEntry(t, string(workflow), 2, "workflow_dispatch")
	var gotOptions []string
	for _, m := range regexp.MustCompile(`(?m)^          - "([^"]+)"$`).FindAllStringSubmatch(ciMappingEntry(t, dispatch, 6, "windows_shard"), -1) {
		gotOptions = append(gotOptions, m[1])
	}
	if !reflect.DeepEqual(gotOptions, wantOptions) {
		t.Errorf("windows_shard options = %q, want %q", gotOptions, wantOptions)
	}

	// Expand whole packages and test-level selections into the same units as all.
	// Counting units catches duplicated packages and overlapping -run selections;
	// comparing inventories catches a package or test dropped by either OS.
	names := []string{"ExampleZ", "FuzzX", "TestA", "TestB", "TestC", "TestD", "TestE", "TestF", "TestG", "TestH", "TestI", "TestJ"}
	heavyNames := append(append([]string{}, names...), "TestZZHeavy")
	units := func(argv []string) map[string]int {
		t.Helper()
		pattern := "."
		inventory := heavyNames
		for i, arg := range argv {
			if arg == "-run" {
				pattern = argv[i+1]
			}
			if arg == "-tags=browser" {
				inventory = names
			}
		}
		re := regexp.MustCompile(pattern)
		counts := map[string]int{}
		for _, pkg := range argv {
			if !strings.HasPrefix(pkg, "example/") && !strings.HasPrefix(pkg, "./") {
				continue
			}
			pkg = strings.Replace(pkg, "./", "example/", 1)
			for _, name := range inventory {
				if re.MatchString(name) {
					counts[pkg+":"+name]++
				}
			}
		}
		return counts
	}
	allUnits := units(run("all", "-list", "."))
	for _, runner := range []string{"ubuntu-latest", "windows-latest"} {
		seen := map[string]int{}
		for _, entry := range gotMatrix {
			if entry.OS != runner {
				continue
			}
			for unit, n := range units(run(append(strings.Fields(entry.Args), "-list", ".")...)) {
				seen[unit] += n
			}
		}
		if !reflect.DeepEqual(seen, allUnits) {
			t.Fatalf("%s coverage = %v, want all exactly once: %v", runner, seen, allUnits)
		}
	}

	// The lite legs cover `lite all` exactly once between them.
	liteSeen := map[string]int{}
	for _, leg := range ciLiteLegs(t, ciWorkflowJobs(t, string(workflow))["lite"]) {
		for unit, n := range units(run(append(append([]string{"lite"}, strings.Fields(leg[1])...), "-list", ".")...)) {
			liteSeen[unit] += n
		}
	}
	if want := units(run("lite", "all", "-list", ".")); !reflect.DeepEqual(liteSeen, want) {
		t.Fatalf("lite coverage = %v, want lite all exactly once: %v", liteSeen, want)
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
			cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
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
	cmd.Env = append(shardEnv(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := cmd.Run(); err == nil {
		t.Fatal("failed package inventory must fail selection, not report a partial pass")
	}
}

// ciLiteLegs returns each lite matrix entry as {lite, args}.
func ciLiteLegs(t *testing.T, job string) [][2]string {
	t.Helper()
	_, include, ok := strings.Cut(ciMappingEntry(t, job, 4, "strategy"), "        include:\n")
	if !ok {
		t.Fatal("lite has no matrix include list")
	}
	entry := regexp.MustCompile(`^          - \{ lite: "([^"]+)", args: "([^"]+)" \}$`)
	var legs [][2]string
	for _, line := range strings.Split(strings.TrimRight(include, "\n"), "\n") {
		m := entry.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("unexpected lite matrix line %q", line)
		}
		legs = append(legs, [2]string{m[1], m[2]})
	}
	return legs
}

// The verdict and release read the lite job by id, so its legs stay one
// unconditional job; only the non-shard checks are limited to a single leg.
func TestCILiteMatrixWiring(t *testing.T) {
	job := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-ci.yml"))["lite"]
	if strings.Contains(job, "\n    if:") || !reflect.DeepEqual(ciJobNeeds(t, job), []string{"prep", "test-matrix"}) {
		t.Fatal("lite must run unconditionally after prep")
	}
	want := [][2]string{{"mcp-0", "mcp 0 2"}, {"mcp-1", "mcp 1 2"}, {"wsagent", "wsagent"}, {"wsdashboard", "wsdashboard"}, {"rest", "ws-mcp+rest"}}
	if got := ciLiteLegs(t, job); !reflect.DeepEqual(got, want) {
		t.Errorf("lite legs = %q, want %q", got, want)
	}
	for _, want := range []string{
		"name: go test (ubuntu-latest, lite-${{ matrix.lite }})\n", "runs-on: ubuntu-latest\n", "      fail-fast: false\n",
		"WS_TEST_EMBEDDED_PACKAGES:", "WS_REQUIRE_FRONTEND_BUILD:",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("lite job is missing %q", want)
		}
	}
	shard := ciStepBlock(t, job, "Run lite tests")
	for _, want := range []string{"run: bash scripts/ci-test-shard.sh lite ${{ matrix.args }}\n", "WS_SHARD_DEADLINE_SEC: \"840\"\n"} {
		if !strings.Contains(shard, want) {
			t.Errorf("lite shard step is missing %q", want)
		}
	}
	const gate = "        if: matrix.lite == 'rest'\n"
	extras := []string{
		"Vet and test dev-tagged (wsdev) code", "Test wsflow package and release version contracts",
		"Test daemon rebuild helper contracts", "Test CI retry runner fixtures", "Race-check in-memory routing and serialization",
	}
	for _, step := range extras {
		if !strings.Contains(ciStepBlock(t, job, step), gate) {
			t.Errorf("lite step %q must run on the rest leg only", step)
		}
	}
	if n := strings.Count(job, gate); n != len(extras) {
		t.Errorf("lite gates %d steps on the rest leg, want %d", n, len(extras))
	}
	// Legs share one run, so a fixed artifact name would overwrite logs.
	if !strings.Contains(ciStepBlock(t, job, "Upload retry logs"), "          name: ws-mcp-ci-lite-${{ matrix.lite }}\n") {
		t.Error("each lite leg needs its own retry artifact name")
	}
}

// Derive the complete job set so new jobs must also be wired into the verdict.
func ciWorkflowJobs(t *testing.T, workflow string) map[string]string {
	t.Helper()
	_, workflow, ok := strings.Cut(workflow, "\njobs:\n")
	if !ok {
		t.Fatal("workflow jobs section missing")
	}
	re := regexp.MustCompile("(?m)^  ([A-Za-z_][A-Za-z0-9_-]*):\\n")
	matches := re.FindAllStringSubmatchIndex(workflow, -1)
	if len(matches) == 0 {
		t.Fatal("workflow has no job ids")
	}
	jobs := map[string]string{}
	for i, m := range matches {
		end := len(workflow)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		jobs[workflow[m[2]:m[3]]] = workflow[m[1]:end]
	}
	return jobs
}

func ciJobNeeds(t *testing.T, job string) []string {
	t.Helper()
	_, tail, ok := strings.Cut(job, "\n    needs:")
	if !ok {
		t.Fatal("job has no needs")
	}
	line, _, _ := strings.Cut(tail, "\n")
	line = strings.Trim(strings.TrimSpace(line), "[]")
	var needs []string
	for _, id := range strings.Split(line, ",") {
		needs = append(needs, strings.TrimSpace(id))
	}
	sort.Strings(needs)
	return needs
}

func ciStepScript(t *testing.T, job, step string) string {
	t.Helper()
	_, tail, ok := strings.Cut(job, "      - name: "+step+"\n")
	if !ok {
		t.Fatalf("step %q missing", step)
	}
	tail, _, _ = strings.Cut(tail, "\n      - name:")
	_, body, ok := strings.Cut(tail, "        run: |\n")
	if !ok {
		t.Fatalf("step %q has no literal script", step)
	}
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			lines = append(lines, "")
			continue
		}
		if !strings.HasPrefix(line, "          ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	return strings.Join(lines, "\n")
}

// The 3m CI wstestutil wait budget (clamped to t.Deadline()-5s) needs room for
// two serial stalls inside each batched binary and the lite race step, while
// the batch watchdog (Go timeout + 60s) must still fit the 840s shard budget.
// The lite race step uses 7m (owner decision 3910=b): setup + 840s shard +
// python + race compile + 7m stays within the lite job's 25 minutes.
func TestCIWaitBudgetTimeoutAlignment(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "ci-test-shard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nshard_budget=840\n",
		"local arg name timeout=8m verbose=0",
		"-- -count=1 -timeout 8m ",
		"$(( (timeout_s > 0 ? timeout_s : 360) + 60 ))",
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("ci-test-shard.sh is missing %q", want)
		}
	}
	if strings.Contains(string(script), "timeout 6m") || strings.Contains(string(script), "timeout=6m") {
		t.Error("ci-test-shard.sh still carries the pre-unification 6m batch timeout")
	}
	budgetMatch := regexp.MustCompile(`\nshard_budget=(\d+)\n`).FindSubmatch(script)
	timeoutMatch := regexp.MustCompile(`local arg name timeout=(\d+)m verbose=0`).FindSubmatch(script)
	if budgetMatch == nil || timeoutMatch == nil {
		t.Fatal("ci-test-shard.sh shard budget or batch timeout default is not parseable")
	}
	shardBudget, _ := strconv.Atoi(string(budgetMatch[1]))
	batchMinutes, _ := strconv.Atoi(string(timeoutMatch[1]))
	batchTimeout := batchMinutes * 60
	const watchdogSlack, ciWait = 60, 3 * 60
	if batchTimeout+watchdogSlack > shardBudget || batchTimeout < 2*ciWait {
		t.Fatalf("batch timeout %ds (+%ds watchdog) must fit the %ds shard and cover two %ds CI waits", batchTimeout, watchdogSlack, shardBudget, ciWait)
	}

	// The browser lane's defaults: an unlisted batch and its watchdog fit the
	// lane's shard budget, and a listed test's watchdog is 60s past its own
	// Go timeout.
	for _, want := range []string{
		"\nbrowser_shard_budget=2400\n",
		"\nbrowser_go_timeout=30m\n",
		"\nbrowser_listed_go_timeout=10m\n",
		"\nbrowser_max_retries=1\n",
		"\ndefault_max_retries=5\n",
		`-count=1 -timeout "$browser_go_timeout" `,
		"$(( listed_timeout_s + 60 ))",
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("ci-test-shard.sh is missing %q", want)
		}
	}
	const browserBudget, browserTimeout = 2400, 30 * 60
	if browserTimeout+watchdogSlack > browserBudget {
		t.Fatalf("browser batch timeout %ds (+%ds watchdog) must fit the %ds shard", browserTimeout, watchdogSlack, browserBudget)
	}

	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	jobs := ciWorkflowJobs(t, string(workflow))
	matrix := jobs["test"]
	run := ciStepBlock(t, matrix, "Run tests")
	runEnv := ciMappingEntry(t, run, 8, "env")
	for _, want := range []string{
		"          WS_SHARD_DEADLINE_SEC: \"960\"\n",
		"          WS_SHARD_DISCOVERY_TIMEOUT_SEC: \"360\"\n",
		"          GOTRACEBACK: all\n",
		"          WS_SHARD_LOG_DIR: ${{ runner.temp }}/ci-shard-logs\n",
	} {
		if !strings.Contains(runEnv, want) {
			t.Errorf("matrix Run tests env missing %q", want)
		}
	}
	if ciMappingEntry(t, run, 8, "timeout-minutes") != "        timeout-minutes: 18\n" {
		t.Error("matrix Run tests must keep its 18-minute timeout")
	}
	for id, shardStep := range map[string]string{"test": "Run tests", "lite": "Run lite tests"} {
		download := ciStepBlock(t, jobs[id], "Download Go modules")
		if ciMappingEntry(t, download, 8, "timeout-minutes") != "        timeout-minutes: 5\n" {
			t.Errorf("%s module download must keep its 5-minute timeout", id)
		}
		setup := strings.Index(jobs[id], "      - name: Set up Go\n")
		at := strings.Index(jobs[id], "      - name: Download Go modules\n")
		if setup < 0 || at < setup || at > strings.Index(jobs[id], "      - name: "+shardStep+"\n") {
			t.Errorf("%s must download Go modules after Go setup and before its shard", id)
		}
	}
	dump := ciStepBlock(t, matrix, "Dump shard watchdog logs on failure")
	if ciMappingEntry(t, dump, 8, "if") != "        if: failure() || cancelled()\n" ||
		ciMappingEntry(t, dump, 8, "timeout-minutes") != "        timeout-minutes: 2\n" {
		t.Error("matrix diagnostic dump must remain failure/cancellation-only with a 2-minute timeout")
	}
	upload := ciStepBlock(t, matrix, "Upload shard logs")
	if ciMappingEntry(t, upload, 8, "if") != "        if: always()\n" {
		t.Error("matrix shard log upload must always run")
	}
	if !strings.Contains(ciMappingEntry(t, upload, 8, "uses"), "actions/upload-artifact@") {
		t.Error("matrix shard logs must use upload-artifact")
	}
	uploadWith := ciMappingEntry(t, upload, 8, "with")
	if ciMappingEntry(t, uploadWith, 10, "path") != "          path: ${{ runner.temp }}/ci-shard-logs/*.log\n" {
		t.Error("matrix upload must retain package, shard, and batch logs")
	}
	liteJob := jobs["lite"]
	if !strings.Contains(liteJob, "timeout-minutes: 25") {
		t.Error("lite job must keep its 25-minute job timeout")
	}
	if !strings.Contains(liteJob, "go test -json -short -race -count=1 -timeout 7m") {
		t.Error("lite race step must use the 7m Go test timeout that fits the 25m lite job")
	}
}

func TestCIPrepWiring(t *testing.T) {
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	jobs := ciWorkflowJobs(t, string(workflow))
	prep := jobs["prep"]
	for _, want := range []string{
		"node frontend/build.mjs --install", "npm run --prefix frontend verify",
		"python scripts/generate-package-assets.py\n", "python scripts/generate-package-assets.py --check",
		"python -m unittest discover -s scripts -p test_generate_package_assets.py -v",
		"uses: actions/upload-artifact@", "name: ws-mcp-ci-generated-assets",
		"agents-plugin-tool/internal/wsdashboard/assets/generated/",
		"agents-plugin-tool/internal/wspackage/generated/",
		"include-hidden-files: true", "if-no-files-found: error",
	} {
		if !strings.Contains(prep, want) {
			t.Errorf("prep missing %q", want)
		}
	}
	var consumers []string
	for id, job := range jobs {
		if !strings.Contains(job, "bash scripts/ci-test-shard.sh") {
			continue
		}
		consumers = append(consumers, id)
		if !strings.Contains(" "+strings.Join(ciJobNeeds(t, job), " ")+" ", " prep ") {
			t.Errorf("%s must need prep", id)
		}
		for _, want := range []string{
			"uses: actions/download-artifact@", "name: ws-mcp-ci-generated-assets",
			"path: agents-plugin-tool/internal", "CI_TEST_SHARD_PREPARED_ASSETS: \"1\"",
			"uses: actions/setup-node@", "node-version: \"24\"",
		} {
			if !strings.Contains(job, want) {
				t.Errorf("%s missing %q", id, want)
			}
		}
		for _, forbidden := range []string{"cache:", "run: npm ", "\n          npm ", "node frontend/build.mjs", "generate-package-assets.py"} {
			if strings.Contains(job, forbidden) {
				t.Errorf("%s must consume prep without %q", id, forbidden)
			}
		}
	}
	sort.Strings(consumers)
	if want := []string{"lite", "long-ubuntu", "long-windows", "test"}; !reflect.DeepEqual(consumers, want) {
		t.Fatalf("prep consumers = %v, want %v", consumers, want)
	}
}

func TestCIPlaywrightSkipWiring(t *testing.T) {
	jobs := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-ci.yml"))
	for _, id := range []string{"test", "lite", "long-ubuntu", "long-windows"} {
		job, ok := jobs[id]
		if !ok {
			t.Fatalf("ws-mcp-ci.yml missing job %q", id)
		}
		if !strings.Contains(job, `WS_ALLOW_PLAYWRIGHT_SKIP: "1"`) {
			t.Errorf("%s job missing WS_ALLOW_PLAYWRIGHT_SKIP: \"1\"", id)
		}
	}

	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "ci-test-shard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"`) {
		t.Error(`ci-test-shard.sh missing WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"`)
	}

	// Only those four opt in.
	for id, job := range jobs {
		optedIn := id == "test" || id == "lite" || id == "long-ubuntu" || id == "long-windows"
		if !optedIn && strings.Contains(job, "WS_ALLOW_PLAYWRIGHT_SKIP") {
			t.Errorf("%s job must not set WS_ALLOW_PLAYWRIGHT_SKIP", id)
		}
	}
	// The browser legs require Playwright: the workflow says so and the lane
	// forces it over the CI default.
	if !strings.Contains(string(script), "export WS_ALLOW_PLAYWRIGHT_SKIP=0 WS_REQUIRE_FRONTEND_BUILD=1\n") {
		t.Error("the browser lane must force Playwright to be required")
	}
	browser := ciStripComments(ciReadWorkflow(t, "ws-mcp-browser-ci.yml"))
	if strings.Count(browser, "WS_ALLOW_PLAYWRIGHT_SKIP") != 1 ||
		!strings.Contains(ciStepBlock(t, ciWorkflowJobs(t, browser)["browser"], "Run tests"), "          WS_ALLOW_PLAYWRIGHT_SKIP: \"0\"\n") {
		t.Error("only the browser legs may set WS_ALLOW_PLAYWRIGHT_SKIP, and only to 0")
	}
}

func TestCIVerdict(t *testing.T) {
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ws-mcp-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	jobs := ciWorkflowJobs(t, string(workflow))
	verdict := jobs["verdict"]
	if !strings.Contains(verdict, "\n    if: always()") {
		t.Fatal("verdict must always run")
	}
	var required []string
	for id := range jobs {
		if id != "verdict" {
			required = append(required, id)
		}
	}
	sort.Strings(required)
	if got := ciJobNeeds(t, verdict); !reflect.DeepEqual(got, required) {
		t.Fatalf("verdict needs %v, want all other jobs %v", got, required)
	}
	// Since every job feeds the verdict, a browser leg here would gate releases.
	for id, job := range jobs {
		if strings.Contains(job, "ci-test-shard.sh browser") {
			t.Errorf("%s runs the browser lane, which belongs to ws-mcp-browser-ci.yml", id)
		}
	}
	for _, want := range []string{
		"name: ws-mcp CI verdict", "NEEDS: ${{ toJSON(needs) }}",
		"FULL_MATRIX: ${{ needs.test-matrix.outputs.full }}",
		"DESKTOP_REQUESTED: ${{ needs.desktop-changes.outputs.desktop }}",
		"LONG_REQUESTED: ${{ inputs.long_tests }}",
	} {
		if !strings.Contains(verdict, want) {
			t.Errorf("verdict missing %q", want)
		}
	}
	script := ciStepScript(t, verdict, "Require every job of a full run")
	// The wiring above needs no tools; only running the script does.
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}
	success := func() map[string]map[string]string {
		needs := map[string]map[string]string{}
		for _, id := range required {
			needs[id] = map[string]string{"result": "success"}
		}
		return needs
	}
	check := func(t *testing.T, needs map[string]map[string]string, full, desktop, long string, want bool) {
		t.Helper()
		data, err := json.Marshal(needs)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
		cmd.Env = append(os.Environ(), "NEEDS="+string(data), "FULL_MATRIX="+full, "DESKTOP_REQUESTED="+desktop, "LONG_REQUESTED="+long)
		out, err := cmd.CombinedOutput()
		if (err == nil) != want {
			t.Fatalf("verdict success=%t, want %t: %v\n%s", err == nil, want, err, out)
		}
	}
	t.Run("full", func(t *testing.T) { check(t, success(), "true", "true", "true", true) })
	t.Run("partial dispatch", func(t *testing.T) { check(t, success(), "false", "true", "true", false) })
	t.Run("empty", func(t *testing.T) { check(t, map[string]map[string]string{}, "true", "", "", false) })
	for _, id := range required {
		for _, result := range []string{"failure", "cancelled", "skipped"} {
			t.Run(id+"/"+result, func(t *testing.T) {
				needs := success()
				needs[id]["result"] = result
				check(t, needs, "true", "true", "true", false)
			})
		}
	}
	for _, id := range []string{"desktop", "long-ubuntu", "long-windows"} {
		for _, requested := range []string{"", "false", "true"} {
			t.Run(id+"/skipped/requested="+requested, func(t *testing.T) {
				needs := success()
				needs[id]["result"] = "skipped"
				desktop, long := "true", "true"
				if id == "desktop" {
					desktop = requested
				} else {
					long = requested
				}
				check(t, needs, "true", desktop, long, requested != "true")
			})
		}
	}
	t.Run("all optional skipped", func(t *testing.T) {
		needs := success()
		for _, id := range []string{"desktop", "long-ubuntu", "long-windows"} {
			needs[id]["result"] = "skipped"
		}
		check(t, needs, "true", "false", "false", true)
	})
}

func TestCISelectorVerdictReleaseGate(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq unavailable")
	}
	readWorkflow := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	jobs := ciWorkflowJobs(t, readWorkflow("ws-mcp-ci.yml"))
	for _, want := range []string{"id: select", "full: ${{ steps.select.outputs.full }}", "value: ${{ steps.select.outputs.value }}", "EVENT: ${{ github.event_name }}", "WIN_SHARD: ${{ inputs.windows_shard }}"} {
		if !strings.Contains(jobs["test-matrix"], want) {
			t.Fatalf("selector wiring missing %q", want)
		}
	}
	if !strings.Contains(jobs["verdict"], "FULL_MATRIX: ${{ needs.test-matrix.outputs.full }}") {
		t.Fatal("verdict must consume selector full output")
	}
	selector := ciStepScript(t, jobs["test-matrix"], "Select matrix entries")
	verdict := ciStepScript(t, jobs["verdict"], "Require every job of a full run")
	release := readWorkflow("ws-mcp-release.yml")
	_, tail, ok := strings.Cut(release, "          predicate='\n")
	if !ok {
		t.Fatal("release predicate missing")
	}
	predicate, _, ok := strings.Cut(tail, "\n          '")
	if !ok {
		t.Fatal("release predicate unterminated")
	}
	for _, tt := range []struct {
		name, event, shard string
		full               bool
	}{
		{"partial dispatch", "workflow_dispatch", "mcp-0", false},
		{"all dispatch", "workflow_dispatch", "all", true},
		{"empty dispatch", "workflow_dispatch", "", true},
		{"push", "push", "mcp-0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", selector)
			cmd.Env = append(os.Environ(), "EVENT="+tt.event, "WIN_SHARD="+tt.shard, "GITHUB_OUTPUT="+output)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("selector: %v\n%s", err, out)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			outputs := map[string]string{}
			// Native Windows jq emits CRLF; GITHUB_OUTPUT values are line oriented.
			for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n") {
				if key, value, ok := strings.Cut(line, "="); ok {
					outputs[key] = value
				}
			}
			if outputs["full"] != "true" && outputs["full"] != "false" {
				t.Fatalf("invalid full output: %q", outputs["full"])
			}
			if (outputs["full"] == "true") != tt.full {
				t.Fatalf("selector full=%q, want %t", outputs["full"], tt.full)
			}
			var matrix struct {
				Include []struct{ OS, Shard, Args string }
			}
			if err := json.Unmarshal([]byte(outputs["value"]), &matrix); err != nil {
				t.Fatal(err)
			}
			if tt.full {
				platforms := map[string]bool{}
				for _, entry := range matrix.Include {
					platforms[entry.OS] = true
				}
				if !platforms["ubuntu-latest"] || !platforms["windows-latest"] {
					t.Fatalf("full matrix missing platforms: %+v", matrix)
				}
			} else if len(matrix.Include) != 1 || matrix.Include[0].OS != "windows-latest" || matrix.Include[0].Shard != tt.shard {
				t.Fatalf("partial matrix = %+v", matrix)
			}
			needs := map[string]map[string]string{}
			for _, id := range ciJobNeeds(t, jobs["verdict"]) {
				needs[id] = map[string]string{"result": "success"}
			}
			input, err := json.Marshal(needs)
			if err != nil {
				t.Fatal(err)
			}
			cmd = exec.Command(bash, "-e", "-o", "pipefail", "-c", verdict)
			cmd.Env = append(os.Environ(), "NEEDS="+string(input), "FULL_MATRIX="+outputs["full"], "DESKTOP_REQUESTED=true", "LONG_REQUESTED=true")
			out, verdictErr := cmd.CombinedOutput()
			if (verdictErr == nil) != tt.full {
				t.Fatalf("verdict: %v\n%s", verdictErr, out)
			}
			conclusion := "success"
			if verdictErr != nil {
				if _, ok := verdictErr.(*exec.ExitError); !ok {
					t.Fatal(verdictErr)
				}
				conclusion = "failure"
			}
			input, err = json.Marshal(map[string]any{"jobs": []map[string]string{{"name": "ws-mcp CI verdict", "conclusion": conclusion}, {"name": "selected shards", "conclusion": "success"}}})
			if err != nil {
				t.Fatal(err)
			}
			cmd = exec.Command(jq, "-r", predicate)
			cmd.Stdin = strings.NewReader(string(input))
			out, err = cmd.CombinedOutput()
			want := "false"
			if tt.full {
				want = "true"
			}
			if err != nil || strings.TrimSpace(string(out)) != want {
				t.Fatalf("release gate=%s (%v), want %s", out, err, want)
			}
		})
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
	for _, forbidden := range []string{"matrix", "shard", "ubuntu", "windows", "desktop", "long", "go test"} {
		if strings.Contains(predicate, forbidden) {
			t.Errorf("release predicate must not couple to %q", forbidden)
		}
	}
	type job struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	}
	base := []job{{"ws-mcp CI verdict", "success"}, {"arbitrary shard", "success"}, {"optional leg", "skipped"}}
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
	t.Run("full with optional skip", func(t *testing.T) { check(t, base, "true") })
	t.Run("missing verdict", func(t *testing.T) { check(t, base[1:], "false") })
	t.Run("all success", func(t *testing.T) {
		jobs := append([]job{}, base...)
		jobs[2].Conclusion = "success"
		check(t, jobs, "true")
	})
	for i, j := range base {
		for _, state := range []string{"failure", "cancelled", "timed_out", ""} {
			t.Run(j.Name+"/"+state, func(t *testing.T) {
				jobs := append([]job{}, base...)
				jobs[i].Conclusion = state
				check(t, jobs, "false")
			})
		}
	}
	t.Run("skipped verdict", func(t *testing.T) {
		jobs := append([]job{}, base...)
		jobs[0].Conclusion = "skipped"
		check(t, jobs, "false")
	})
	t.Run("partial dispatch with successful shards", func(t *testing.T) {
		check(t, []job{{"ws-mcp CI verdict", "failure"}, {"arbitrary shard", "success"}}, "false")
	})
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
	// The selector reads the resolved publish tag, never the event ref: a `tag`
	// dispatch runs on main while publishing an existing tag.
	if !strings.Contains(step, "          PUBLISH_TAG: ${{ steps.target.outputs.publish_tag }}\n") {
		t.Fatal("desktop version selector must read PUBLISH_TAG from the release target")
	}
	if strings.Contains(step, "GITHUB_REF") || strings.Contains(step, "github.ref") {
		t.Fatal("desktop version selector must not read the event ref")
	}
	_, body, ok := strings.Cut(step, "        run: |\n")
	if !ok {
		t.Fatal("desktop version selector shell missing")
	}
	for _, tt := range []struct {
		name, publishTag, dryRun, dispatch, version string
		invalid                                     bool
	}{
		{name: "stable tag", publishTag: "v0.52.0", version: "0.52.0"},
		{name: "canary tag", publishTag: "v0.52.0-canary.0", version: "0.52.0-canary.0"},
		{name: "other tag", publishTag: "v0.52.0-rc.1"},
		{name: "tag dispatch", publishTag: "v0.55.7", dryRun: "false", version: "0.55.7"},
		{name: "normal dispatch", dryRun: "false", dispatch: "0.52.0"},
		{name: "pull request"},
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
			// A tag-shaped event ref proves the selector ignores it.
			cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output, "PUBLISH_TAG="+tt.publishTag,
				"GITHUB_REF=refs/tags/v9.9.9", "GITHUB_REF_NAME=main", "TAURI_DRY_RUN="+tt.dryRun, "DISPATCH_VERSION="+tt.dispatch)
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
	jobs := ciWorkflowJobs(t, text)
	publication := jobs["publish"]
	if !reflect.DeepEqual(ciJobNeeds(t, publication), []string{"build", "windows-smoke"}) {
		t.Fatal("native publication must wait for build and windows-smoke")
	}
	for _, want := range []string{
		"\n    if: needs.build.outputs.publish_tag != '' && !inputs.tauri_dry_run && (needs.build.outputs.tauri_version == '' || contains(needs.build.outputs.tauri_version, '-canary.'))",
		"name: ws-mcp-assets", "path: dist", "shasum -a 256 -c SHA256SUMS",
		"GH_TOKEN: ${{ github.token }}", "GH_REPO: ${{ github.repository }}",
		"PUBLISH_TAG: ${{ needs.build.outputs.publish_tag }}",
	} {
		if !strings.Contains(publication, want) {
			t.Errorf("native publication missing %q", want)
		}
	}
	if strings.Contains(jobs["build"], "gh release") {
		t.Fatal("build must not publish releases")
	}
	smoke := jobs["windows-smoke"]
	if !reflect.DeepEqual(ciJobNeeds(t, smoke), []string{"build"}) {
		t.Fatal("windows-smoke must consume build")
	}
	for _, want := range []string{
		"uses: actions/download-artifact@", "name: ws-mcp-assets", "path: agents-plugin-tool/dist",
		"sha256sum -c SHA256SUMS", "dist\\ws-mcp-windows-amd64.exe",
		`& .\dist\ws-mcp-windows-amd64.exe version`,
		`& .\dist\ws-mcp-windows-amd64.exe doctor --root ..`,
		`& .\dist\ws-mcp-windows-amd64.exe runtime capabilities`,
		`run native-smoke -- pwsh -NoProfile -Command $smokeCommand`,
	} {
		if !strings.Contains(smoke, want) {
			t.Errorf("windows-smoke missing %q", want)
		}
	}
	for _, forbidden := range []string{"go build", "setup-go", "setup-node", "ws-mcp-windows-amd64.exe smoke --root .."} {
		if strings.Contains(smoke, forbidden) {
			t.Errorf("windows-smoke must use the built artifact without %q", forbidden)
		}
	}
	body := ciStepScript(t, publication, "Publish GitHub release assets")
	if strings.Contains(body, "GITHUB_REF") {
		t.Fatal("native publication must publish PUBLISH_TAG, not the event ref")
	}
	// The extraction already removed YAML indentation.
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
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
			// GITHUB_REF_NAME is main on a `tag` dispatch; publication must ignore it.
			cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"), "PUBLISH_TAG="+tt.tag, "GITHUB_REF_NAME=main", "CALL_LOG="+log)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("publication failed: %v\n%s", err, out)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			want := "<release>\n<create>\n<" + tt.tag + ">\n<--verify-tag>\n<--title>\n<" + tt.tag + ">\n<--notes>\n<Automated Werkschaft release assets for " + tt.tag + ". " + electronCutoverWarning + ">\n"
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
		"needs: [build, windows-smoke]",
		"if: needs.build.outputs.tauri_version != ''",
		"uses: ./.github/workflows/werkschaft-tauri-build.yml",
		"version: ${{ needs.build.outputs.tauri_version }}",
		"dry_run: ${{ inputs.tauri_dry_run || false }}",
		"checkout_ref: ${{ needs.build.outputs.checkout_ref }}",
		"publish_tag: ${{ needs.build.outputs.publish_tag }}",
		"tag_sha: ${{ needs.build.outputs.tag_sha }}",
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
		"if: ${{ !inputs.dry_run && (github.ref == format('refs/tags/v{0}', inputs.version) || inputs.publish_tag == format('v{0}', inputs.version)) }}",
		"feed=\"$RUNNER_TEMP/tauri-release/werkschaft-tauri-update.json\"",
		"files=( \"$RUNNER_TEMP/ws-mcp-assets/\"* \"${desktop[@]}\" \"$feed\" \"${runtime[@]}\" )",
		"gh release upload \"$PUBLISH_TAG\" \"${desktop[@]}\" --repo \"$GITHUB_REPOSITORY\" --clobber",
		"gh release upload \"$PUBLISH_TAG\" \"$feed\" --repo \"$GITHUB_REPOSITORY\" --clobber",
		"gh release upload \"$PUBLISH_TAG\" \"${runtime[@]}\" --repo \"$GITHUB_REPOSITORY\" --clobber",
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
		want := 1
		if name == "ws-canary.yml" {
			want = 2
		}
		if n := strings.Count(text, "WS_RUNTIME_DEFAULT_PUBKEY: ${{"); n != want {
			t.Fatalf("%s sets WS_RUNTIME_DEFAULT_PUBKEY on %d builds, want %d", name, n, want)
		}
		hasSmokeLDFlag := strings.Contains(text, "-X "+wsruntimeupdate.DefaultPubkeyLDFlag+"=$($env:WS_RUNTIME_DEFAULT_PUBKEY)")
		if hasSmokeLDFlag != (name == "ws-canary.yml") {
			t.Fatalf("%s Windows smoke ldflag present=%t; only canary rebuilds smoke", name, hasSmokeLDFlag)
		}
	}

}

const electronCutoverWarning = "When upgrading across a minor version, active sessions from the previous minor version stop during cutover while session history, workspace state, and tickets are preserved. See the dashboard release notes for full changelog details."

// Canary notes are version-agnostic: they warn about the same Tauri-state loss
// on any canary core, not only the Electron 0.55 cutover.
const canaryCutoverWarning = "Canary prerelease: unsent drafts and browser-local UI state do not transfer from Tauri. Send or save drafts before updating. Runtime, daemon, session and ticket data are retained; Tauri browser profiles remain untouched for rollback."

func TestCIElectronCutoverContracts(t *testing.T) {
	workflows := filepath.Join("..", "..", "..", ".github", "workflows")
	for _, name := range []string{"ws-mcp-release.yml", "ws-canary.yml", "werkschaft-tauri-build.yml"} {
		raw, err := os.ReadFile(filepath.Join(workflows, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if strings.Contains(text, "Electron 0.55 upgrade:") {
			t.Errorf("%s must not contain stale Electron 0.55 cutover wording", name)
		}
		wantWarning := electronCutoverWarning
		if name == "ws-canary.yml" {
			wantWarning = canaryCutoverWarning
		}
		if !strings.Contains(text, wantWarning) {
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
		"run: python ../scripts/ci_retry.py run desktop-shell -- npm test",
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

func ciReadWorkflow(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// ciStepBlock returns a named step's YAML up to the next step of its job.
func ciStepBlock(t *testing.T, job, step string) string {
	t.Helper()
	start := strings.Index(job, "      - name: "+step+"\n")
	if start < 0 {
		t.Fatalf("step %q missing", step)
	}
	block := job[start:]
	if end := strings.Index(block[1:], "\n      - "); end >= 0 {
		block = block[:end+2]
	}
	return block
}

// ciMappingEntry returns the YAML mapping entry key at indent, including its
// nested lines.
func ciMappingEntry(t *testing.T, text string, indent int, key string) string {
	t.Helper()
	prefix := strings.Repeat(" ", indent) + key + ":"
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != prefix && !strings.HasPrefix(line, prefix+" ") {
			continue
		}
		entry := []string{line}
		for _, next := range lines[i+1:] {
			if strings.TrimSpace(next) != "" && len(next)-len(strings.TrimLeft(next, " ")) <= indent {
				break
			}
			entry = append(entry, next)
		}
		return strings.TrimRight(strings.Join(entry, "\n"), "\n") + "\n"
	}
	t.Fatalf("mapping entry %q missing", prefix)
	return ""
}

func ciWriteExecutable(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
}

// ciReadOptional reads a file a script may never have created.
func ciReadOptional(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// ciTargetGH serves `gh api <path>` from fixture files named by the path with
// slashes replaced, logging every invocation; unknown paths fail like a 404.
const ciTargetGH = `#!/bin/sh
printf '%s\n' "$*" >> "$CALL_LOG"
if [ "$1" != api ] || [ $# -ne 2 ]; then exit 1; fi
fixture="$GH_FIXTURES/$(printf '%s' "$2" | tr '/' '_')"
if [ ! -f "$fixture" ]; then
  echo 'gh: Not Found (HTTP 404)' >&2
  exit 1
fi
cat "$fixture"
`

// The release target step decides which tag a run publishes, which tree it
// checks out, the tag's peeled commit, and whether the CI gate runs.
func TestCIReleaseTargetResolution(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq unavailable")
	}
	jobs := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-release.yml"))
	build := jobs["build"]
	resolve := ciStepBlock(t, build, "Resolve the release target")
	for _, want := range []string{
		"        id: target\n",
		"        working-directory: ${{ github.workspace }}\n",
		"          GH_TOKEN: ${{ github.token }}\n",
		"          EVENT_NAME: ${{ github.event_name }}\n",
		"          DISPATCH_TAG: ${{ inputs.tag }}\n",
		"          DISPATCH_VERSION: ${{ inputs.version }}\n",
		"          FORCE_SKIP_CI_GATE: ${{ inputs.force_skip_ci_gate }}\n",
		"          FORCE_REASON: ${{ inputs.reason }}\n",
		"          TAURI_DRY_RUN: ${{ inputs.tauri_dry_run }}\n",
	} {
		if !strings.Contains(resolve, want) {
			t.Errorf("release target step missing %q", want)
		}
	}
	for _, want := range []string{
		"      checkout_ref: ${{ steps.target.outputs.checkout_ref }}\n",
		"      publish_tag: ${{ steps.target.outputs.publish_tag }}\n",
		"      tag_sha: ${{ steps.target.outputs.tag_sha }}\n",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("build outputs missing %q", want)
		}
	}
	assets := ciStepBlock(t, build, "Build release assets")
	for _, want := range []string{
		"          PUBLISH_TAG: ${{ steps.target.outputs.publish_tag }}\n",
		"scripts/build-release-assets.sh \"$PUBLISH_TAG\"",
	} {
		if !strings.Contains(assets, want) {
			t.Errorf("release asset build missing %q", want)
		}
	}
	if strings.Contains(assets, "GITHUB_REF") {
		t.Error("release asset build must build PUBLISH_TAG, not the event ref")
	}
	script := ciStepScript(t, build, "Resolve the release target")

	const repo = "acme/widget"
	shaA := strings.Repeat("a", 40)
	shaB := strings.Repeat("b", 40)
	shaC := strings.Repeat("c", 40)
	shaD := strings.Repeat("d", 40)
	tag1 := strings.Repeat("1", 40)
	tag2 := strings.Repeat("2", 40)
	tag3 := strings.Repeat("3", 40)
	object := func(kind, sha string) string {
		return `{"ref":"ignored","object":{"type":"` + kind + `","sha":"` + sha + `"}}`
	}
	ref := func(tag string) string { return "repos/" + repo + "/git/ref/tags/" + tag }
	tagObject := func(sha string) string { return "repos/" + repo + "/git/tags/" + sha }
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	fixtures := filepath.Join(root, "fixtures")
	for _, dir := range []string{bin, fixtures} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		ref("v0.55.7"):          object("commit", shaA),
		ref("v0.55.8-canary.2"): object("tag", tag1),
		tagObject(tag1):         object("commit", shaB),
		ref("v0.55.9"):          object("tag", tag2),
		tagObject(tag2):         object("tag", tag3),
		tagObject(tag3):         object("commit", shaC),
		ref("v0.55.7-rc.1"):     object("commit", shaD),
		ref("v0.55.10"):         object("tree", shaD),
		ref("v0.55.11"):         object("commit", "abc123"),
		ref("v0.55.12"):         object("commit", strings.ToUpper(shaD)),
	} {
		if err := os.WriteFile(filepath.Join(fixtures, strings.ReplaceAll(path, "/", "_")), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	ciWriteExecutable(t, bin, "gh", ciTargetGH)
	if runtime.GOOS == "windows" {
		// The release job runs on ubuntu-latest, whose jq emits LF; native
		// Windows jq emits CRLF, which would corrupt the script's $(jq ...).
		ciWriteExecutable(t, bin, "jq", "#!/bin/sh\nout=$(\"$REAL_JQ\" \"$@\") || exit $?\nprintf '%s\\n' \"$out\" | tr -d '\\r'\n")
	}

	type input struct{ event, ref, refName, tag, version, force, reason, dryRun string }
	pushTag := func(tag string) input { return input{event: "push", ref: "refs/tags/" + tag, refName: tag} }
	dispatch := func(tag string) input {
		return input{event: "workflow_dispatch", ref: "refs/heads/main", refName: "main", tag: tag, force: "false", dryRun: "false"}
	}
	forced := func(tag, reason string) input {
		in := dispatch(tag)
		in.force, in.reason = "true", reason
		return in
	}
	withVersion := func(in input, version string) input { in.version = version; return in }
	withDryRun := func(in input) input { in.dryRun = "true"; return in }
	onTagRef := func(in input, tag string) input { in.ref, in.refName = "refs/tags/"+tag, tag; return in }

	const reason = "Owner approved 2026-12-14\r\nRun 2 disproof: windows flake #812\nrerun green on fork"
	const probeReason = "Owner approval $(id) `id` ${GITHUB_RUN_ID}\nsecond reason line"
	type want struct {
		fail                                    string // ::error:: substring; empty means success
		resolved                                bool   // a failing case reached gh
		checkoutRef, publishTag, tagSHA, ciGate string
		audit                                   bool
	}
	gated := func(tag, sha string) want { return want{publishTag: tag, tagSHA: sha, ciGate: "true"} }
	dispatched := func(tag, sha, gate string) want {
		return want{checkoutRef: "refs/tags/" + tag, publishTag: tag, tagSHA: sha, ciGate: gate}
	}
	nothing := want{ciGate: "false"}
	rejected := func(fail string) want { return want{fail: fail} }
	const (
		needReason = "::error::force_skip_ci_gate requires a non-empty reason"
		needTag    = "::error::force_skip_ci_gate requires tag"
		onlyOne    = "::error::tag publishes that release and tauri_dry_run publishes nothing; set only one."
		badTag     = "::error::tag must be vX.Y.Z or vX.Y.Z-canary.N"
		conflict   = "::error::version '"
		noTag      = "::error::Could not resolve tag "
		notCommit  = "::error::Tag "
	)
	type targetCase struct {
		name string
		in   input
		want want
	}
	cases := []targetCase{
		{"tag push lightweight", pushTag("v0.55.7"), gated("v0.55.7", shaA)},
		{"tag push annotated canary", pushTag("v0.55.8-canary.2"), gated("v0.55.8-canary.2", shaB)},
		{"tag push nested annotated", pushTag("v0.55.9"), gated("v0.55.9", shaC)},
		{"tag push non-conforming v tag", pushTag("v0.55.7-rc.1"), gated("v0.55.7-rc.1", shaD)},
		{"tag push ignores force input", func() input { in := pushTag("v0.55.7"); in.force = "true"; return in }(), gated("v0.55.7", shaA)},
		{"tag dispatch from main", dispatch("v0.55.7"), dispatched("v0.55.7", shaA, "true")},
		{"tag dispatch annotated canary", dispatch("v0.55.8-canary.2"), dispatched("v0.55.8-canary.2", shaB, "true")},
		{"tag dispatch matching version", withVersion(dispatch("v0.55.7"), "0.55.7"), dispatched("v0.55.7", shaA, "true")},
		{"tag dispatch matching v version", withVersion(dispatch("v0.55.7"), "v0.55.7"), dispatched("v0.55.7", shaA, "true")},
		{"tag dispatch matching padded version", withVersion(dispatch("v0.55.7"), " 0.55.7\n"), dispatched("v0.55.7", shaA, "true")},
		{"forced stable", forced("v0.55.7", reason), func() want { w := dispatched("v0.55.7", shaA, "false"); w.audit = true; return w }()},
		{"forced canary", forced("v0.55.8-canary.2", probeReason), func() want { w := dispatched("v0.55.8-canary.2", shaB, "false"); w.audit = true; return w }()},
		{"forced empty reason", forced("v0.55.7", ""), rejected(needReason)},
		{"forced whitespace reason", forced("v0.55.7", " \t\r\n "), rejected(needReason)},
		{"forced without tag", forced("", reason), rejected(needTag)},
		{"tag with tauri dry run", withDryRun(dispatch("v0.55.7")), rejected(onlyOne)},
		{"forced tag with tauri dry run", withDryRun(forced("v0.55.7", reason)), rejected(onlyOne)},
		{"tag dispatch conflicting version", withVersion(dispatch("v0.55.7"), "0.55.6"), rejected(conflict)},
		{"forced conflicting version", withVersion(forced("v0.55.7", reason), "v0.55.8"), rejected(conflict)},
		{"tag dispatch on tag ref conflicting version", withVersion(onTagRef(input{event: "workflow_dispatch", force: "false", dryRun: "false"}, "v0.55.7"), "0.55.6"), rejected(conflict)},
		{"nonexistent tag", dispatch("v0.99.0"), want{fail: noTag + "v0.99.0", resolved: true}},
		{"forced nonexistent tag", forced("v0.99.0", reason), want{fail: noTag + "v0.99.0", resolved: true}},
		{"tag naming a tree", dispatch("v0.55.10"), want{fail: notCommit + "v0.55.10 does not name a commit", resolved: true}},
		{"tag with short sha", dispatch("v0.55.11"), want{fail: notCommit + "v0.55.11 does not name a commit", resolved: true}},
		{"tag with uppercase sha", dispatch("v0.55.12"), want{fail: notCommit + "v0.55.12 does not name a commit", resolved: true}},
		{"tag push missing tag", pushTag("v0.99.1"), want{fail: noTag + "v0.99.1", resolved: true}},
		{"plain dispatch on main", withVersion(dispatch(""), "0.55.7"), nothing},
		{"tauri dry run dispatch on main", withVersion(withDryRun(dispatch("")), "0.55.7"), nothing},
		{"dispatch on tag ref", onTagRef(dispatch(""), "v0.55.7"), gated("v0.55.7", shaA)},
		{"dispatch on tag ref with tauri dry run", withVersion(withDryRun(onTagRef(dispatch(""), "v0.55.7")), "0.55.7"), nothing},
		{"pull request", input{event: "pull_request", ref: "refs/pull/1/merge", refName: "1/merge"}, nothing},
		{"branch push", input{event: "push", ref: "refs/heads/main", refName: "main"}, nothing},
	}
	for _, tag := range []string{"0.55.7", "v0.55", "v01.2.3", "v0.55.7-rc.1", "v0.55.7-canary.01", " v0.55.7", "v0.55.7 ", "refs/tags/v0.55.7", "v0.55.7;id", "v0.55.7\nv0.55.8", "v0.55.7-canary."} {
		cases = append(cases, targetCase{"invalid tag " + strconv.Quote(tag), dispatch(tag), rejected(badTag)})
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "output")
			summary := filepath.Join(dir, "summary")
			calls := filepath.Join(dir, "calls")
			for _, path := range []string{output, summary} {
				if err := os.WriteFile(path, nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(bash, "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "REAL_JQ="+jq,
				"CALL_LOG="+calls, "GH_FIXTURES="+fixtures, "GH_TOKEN=fixture-token",
				"EVENT_NAME="+tt.in.event, "DISPATCH_TAG="+tt.in.tag, "DISPATCH_VERSION="+tt.in.version,
				"FORCE_SKIP_CI_GATE="+tt.in.force, "FORCE_REASON="+tt.in.reason, "TAURI_DRY_RUN="+tt.in.dryRun,
				"GITHUB_REF="+tt.in.ref, "GITHUB_REF_NAME="+tt.in.refName, "GITHUB_REPOSITORY="+repo,
				"GITHUB_ACTOR=octo-owner", "GITHUB_TRIGGERING_ACTOR=octo-trigger",
				"GITHUB_SERVER_URL=https://github.example", "GITHUB_RUN_ID=4242",
				"GITHUB_OUTPUT="+output, "GITHUB_STEP_SUMMARY="+summary)
			raw, runErr := cmd.CombinedOutput()
			out := string(raw)
			written := strings.ReplaceAll(ciReadOptional(t, output), "\r", "")
			audit := ciReadOptional(t, summary)
			log := ciReadOptional(t, calls)
			if tt.want.fail != "" {
				if _, ok := runErr.(*exec.ExitError); !ok {
					t.Fatalf("resolution must fail with %q, got %v\n%s", tt.want.fail, runErr, out)
				}
				if !strings.Contains(out, tt.want.fail) {
					t.Fatalf("output missing %q:\n%s", tt.want.fail, out)
				}
				if written != "" || audit != "" {
					t.Fatalf("a rejected run wrote GITHUB_OUTPUT %q or GITHUB_STEP_SUMMARY %q", written, audit)
				}
				if tt.want.resolved != (log != "") {
					t.Fatalf("gh calls = %q, want calls=%t", log, tt.want.resolved)
				}
				return
			}
			if runErr != nil {
				t.Fatalf("resolution failed: %v\n%s", runErr, out)
			}
			if strings.Contains(out, "::error::") {
				t.Fatalf("successful resolution printed an error:\n%s", out)
			}
			wantOutput := "checkout_ref=" + tt.want.checkoutRef + "\npublish_tag=" + tt.want.publishTag +
				"\ntag_sha=" + tt.want.tagSHA + "\nci_gate=" + tt.want.ciGate + "\n"
			if written != wantOutput {
				t.Fatalf("GITHUB_OUTPUT = %q, want %q", written, wantOutput)
			}
			if tt.want.publishTag == "" {
				if log != "" {
					t.Fatalf("a run publishing nothing called gh: %q", log)
				}
			} else if first, _, _ := strings.Cut(log, "\n"); first != "api "+ref(tt.want.publishTag) {
				t.Fatalf("first gh call = %q, want the tag ref lookup", first)
			}
			if !tt.want.audit {
				if audit != "" || strings.Contains(out, "::warning::") {
					t.Fatalf("unforced run wrote an override audit: summary %q, output %q", audit, out)
				}
				return
			}
			collapsed := strings.ReplaceAll(strings.ReplaceAll(tt.in.reason, "\r", " "), "\n", " ")
			lines := map[string]bool{}
			for _, line := range strings.Split(audit, "\n") {
				lines[line] = true
			}
			for _, line := range []string{
				"### ws-mcp CI gate override",
				"- actor: octo-owner",
				"- triggering_actor: octo-trigger",
				"- tag: " + tt.want.publishTag,
				"- tag_sha: " + tt.want.tagSHA,
				"- reason: " + collapsed,
				"- run: https://github.example/" + repo + "/actions/runs/4242",
			} {
				if !lines[line] {
					t.Errorf("override audit missing line %q:\n%s", line, audit)
				}
			}
			if n := strings.Count(audit, "- reason: "); n != 1 {
				t.Errorf("override audit has %d reason lines, want 1", n)
			}
			warning := ""
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "::warning::") {
					warning = line
				}
			}
			if !strings.Contains(warning, tt.want.publishTag) || !strings.Contains(warning, tt.want.tagSHA) {
				t.Errorf("override warning must name the tag and commit: %q", warning)
			}
			for _, fragment := range strings.FieldsFunc(tt.in.reason, func(r rune) bool { return r == '\r' || r == '\n' }) {
				if strings.Contains(out, fragment) {
					t.Errorf("step log leaks reason fragment %q:\n%s", fragment, out)
				}
			}
		})
	}
}

// The CI gate checks the tag's commit (TAG_SHA), never GITHUB_SHA, which is
// main's head on a `tag` dispatch.
func TestCIReleaseCIGateTagSHA(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}
	build := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-release.yml"))["build"]
	gate := ciStepBlock(t, build, "Require green ws-mcp CI on the tagged commit")
	for _, want := range []string{
		"        if: steps.target.outputs.ci_gate != 'false'\n",
		"          GH_TOKEN: ${{ github.token }}\n",
		"          TAG_SHA: ${{ steps.target.outputs.tag_sha }}\n",
	} {
		if !strings.Contains(gate, want) {
			t.Errorf("CI gate missing %q", want)
		}
	}
	script := ciStepScript(t, build, "Require green ws-mcp CI on the tagged commit")
	if !strings.Contains(script, "head_sha=${TAG_SHA}") {
		t.Fatal("CI gate must query runs for the tag commit")
	}
	if strings.Contains(gate, "GITHUB_SHA") || strings.Contains(gate, "github.sha") {
		t.Fatal("CI gate must not read the event SHA")
	}

	const repo = "acme/widget"
	tagSHA := strings.Repeat("a", 40)
	redSHA := strings.Repeat("c", 40)
	mainSHA := strings.Repeat("f", 40)
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	fixtures := filepath.Join(root, "fixtures")
	for _, dir := range []string{bin, fixtures} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	jobs := func(verdict string) string {
		return `{"jobs":[{"name":"ws-mcp CI verdict","conclusion":"` + verdict + `"},{"name":"shard","conclusion":"success"}]}`
	}
	for name, body := range map[string]string{
		"no-runs.json":              `{"workflow_runs":[]}`,
		"runs-" + tagSHA + ".json":  `{"workflow_runs":[{"id":11},{"id":12}]}`,
		"runs-" + redSHA + ".json":  `{"workflow_runs":[{"id":21}]}`,
		"runs-" + mainSHA + ".json": `{"workflow_runs":[{"id":31}]}`,
		"jobs-11.json":              jobs("failure"),
		"jobs-12.json":              jobs("success"),
		"jobs-21.json":              jobs("failure"),
		"jobs-31.json":              jobs("success"),
	} {
		if err := os.WriteFile(filepath.Join(fixtures, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// Serves `gh api <path> --jq <filter>` by applying the filter with real jq
	// to canned API responses; runs are keyed by the queried head_sha.
	ciWriteExecutable(t, bin, "gh", `#!/bin/sh
printf '%s\n' "$2" >> "$CALL_LOG"
if [ "$1" != api ] || [ "$3" != --jq ] || [ $# -ne 4 ]; then exit 1; fi
case "$2" in
*/actions/workflows/ws-mcp-ci.yml/runs\?*)
  sha=${2#*head_sha=}
  sha=${sha%%&*}
  fixture="$GH_FIXTURES/runs-$sha.json"
  [ -f "$fixture" ] || fixture="$GH_FIXTURES/no-runs.json" ;;
*/actions/runs/*/jobs\?per_page=100)
  id=${2#*/actions/runs/}
  id=${id%%/*}
  fixture="$GH_FIXTURES/jobs-$id.json" ;;
*) exit 1 ;;
esac
jq -r "$4" < "$fixture" | tr -d '\r'
`)
	for _, tt := range []struct {
		name, sha, fail string
	}{
		{"empty tag sha", "", "::error::The CI gate needs the release tag commit; got ''."},
		{"non-hex tag sha", "v0.55.7", "::error::The CI gate needs the release tag commit; got 'v0.55.7'."},
		{"green tag commit", tagSHA, ""},
		{"no run for tag commit", strings.Repeat("b", 40), "::error::No successful ws-mcp CI run for " + strings.Repeat("b", 40)},
		{"only red runs", redSHA, "::error::No successful ws-mcp CI run for " + redSHA},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"CALL_LOG="+calls, "GH_FIXTURES="+fixtures, "GH_TOKEN=fixture-token",
				"GITHUB_REPOSITORY="+repo, "GITHUB_SHA="+mainSHA, "TAG_SHA="+tt.sha)
			out, runErr := cmd.CombinedOutput()
			log := ciReadOptional(t, calls)
			if strings.Contains(log, mainSHA) {
				t.Fatalf("CI gate queried GITHUB_SHA: %q", log)
			}
			if tt.fail != "" {
				if _, ok := runErr.(*exec.ExitError); !ok || !strings.Contains(string(out), tt.fail) {
					t.Fatalf("gate = %v, want failure %q:\n%s", runErr, tt.fail, out)
				}
				if tt.sha == "" || tt.sha == "v0.55.7" {
					if log != "" {
						t.Fatalf("an invalid TAG_SHA must fail before querying runs: %q", log)
					}
				}
				return
			}
			if runErr != nil {
				t.Fatalf("gate failed: %v\n%s", runErr, out)
			}
			query := "repos/" + repo + "/actions/workflows/ws-mcp-ci.yml/runs?head_sha=" + tt.sha + "&status=success"
			if first, _, _ := strings.Cut(log, "\n"); first != query {
				t.Fatalf("runs query = %q, want %q", first, query)
			}
		})
	}
}

// Every checkout of the release source is the tag's tree and must equal the
// commit the release target resolved.
func TestCIReleaseTagCheckout(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	release := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-release.yml"))
	tauri := ciWorkflowJobs(t, ciReadWorkflow(t, "werkschaft-tauri-build.yml"))
	const confirm = "Confirm the checkout is the release tag commit"
	type site struct {
		name, job, checkout, cond, tagSHA string
		bash                              bool
	}
	sites := []site{
		{"ws-mcp-release build", release["build"], "      - name: Check out repository\n        uses: actions/checkout@v5\n        with:\n          ref: ${{ steps.target.outputs.checkout_ref }}\n",
			"steps.target.outputs.tag_sha != ''", "${{ steps.target.outputs.tag_sha }}", false},
		{"ws-mcp-release windows-smoke", release["windows-smoke"], "      - name: Check out repository\n        uses: actions/checkout@v5\n        with:\n          ref: ${{ needs.build.outputs.checkout_ref }}\n",
			"needs.build.outputs.tag_sha != ''", "${{ needs.build.outputs.tag_sha }}", true},
		{"werkschaft package", tauri["package"], "      - uses: actions/checkout@v5\n        with:\n          ref: ${{ inputs.checkout_ref }}\n",
			"inputs.tag_sha != ''", "${{ inputs.tag_sha }}", true},
		{"werkschaft combine", tauri["combine"], "      - uses: actions/checkout@v5\n        with:\n          ref: ${{ inputs.checkout_ref }}\n",
			"inputs.tag_sha != ''", "${{ inputs.tag_sha }}", false},
	}
	for _, s := range sites {
		wantCheckouts := 1
		if strings.Contains(s.job, "      - name: Check out current workflow retry helper\n") {
			helper := ciStepBlock(t, s.job, "Check out current workflow retry helper")
			for _, want := range []string{
				"uses: actions/checkout@v5\n", "ref: ${{ github.workflow_sha }}\n",
				"path: .ci-tools\n", "sparse-checkout: agents-plugin-tool/scripts/ci_retry.py\n",
				"sparse-checkout-cone-mode: false\n", "persist-credentials: false\n",
			} {
				if !strings.Contains(helper, want) {
					t.Errorf("%s helper checkout missing %q", s.name, want)
				}
			}
			wantCheckouts++
		}
		if n := strings.Count(s.job, "uses: actions/checkout@"); n != wantCheckouts {
			t.Errorf("%s has %d checkouts, want %d (one release source plus any pinned helper)", s.name, n, wantCheckouts)
		}
		checkout := strings.Index(s.job, s.checkout)
		check := strings.Index(s.job, "      - name: "+confirm+"\n")
		if checkout < 0 || check < 0 || check < checkout {
			t.Errorf("%s must check out the release ref (%t) and confirm the tag commit after it (%t)", s.name, checkout >= 0, check > checkout)
			continue
		}
		// The confirm step immediately follows the checkout.
		if between := s.job[checkout+len(s.checkout) : check]; strings.TrimSpace(between) != "" {
			t.Errorf("%s has steps between checkout and confirmation: %q", s.name, between)
		}
		block := ciStepBlock(t, s.job, confirm)
		for _, want := range []string{"        if: " + s.cond + "\n", "          TAG_SHA: " + s.tagSHA + "\n"} {
			if !strings.Contains(block, want) {
				t.Errorf("%s confirmation missing %q", s.name, want)
			}
		}
		if got := strings.Contains(block, "        shell: bash\n"); got != s.bash {
			t.Errorf("%s confirmation sets shell: bash = %t, want %t", s.name, got, s.bash)
		}
	}
	build := release["build"]
	order := []string{"Resolve the release target", "Check out repository", confirm, "Require green ws-mcp CI on the tagged commit", "Build release assets"}
	last := -1
	for _, step := range order {
		at := strings.Index(build, "      - name: "+step+"\n")
		if at <= last {
			t.Fatalf("build step order must be %q; %q is at %d after %d", order, step, at, last)
		}
		last = at
	}

	repo := t.TempDir()
	gitRun := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	gitRun("init", "--quiet")
	gitRun("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "--quiet", "--allow-empty", "-m", "release")
	head := gitRun("rev-parse", "HEAD")
	moved := strings.Repeat("0", len(head))
	for _, s := range sites {
		script := ciStepScript(t, s.job, confirm)
		for _, tt := range []struct {
			name, sha string
			ok        bool
		}{{"matching", head, true}, {"moved", moved, false}} {
			t.Run(s.name+"/"+tt.name, func(t *testing.T) {
				cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
				cmd.Dir = repo
				cmd.Env = append(os.Environ(), "TAG_SHA="+tt.sha)
				out, err := cmd.CombinedOutput()
				if tt.ok {
					if err != nil {
						t.Fatalf("confirmation rejected HEAD: %v\n%s", err, out)
					}
					return
				}
				if _, isExit := err.(*exec.ExitError); !isExit || !strings.Contains(string(out), "::error::Checked out "+head+", but the release tag resolved to "+moved) {
					t.Fatalf("confirmation accepted a moved tag: %v\n%s", err, out)
				}
			})
		}
	}
}

// The override reason lives only in the release target step's job summary,
// never in release notes or publication scripts.
func TestCIReleaseOverrideAuditIsolation(t *testing.T) {
	text := ciReadWorkflow(t, "ws-mcp-release.yml")
	jobs := ciWorkflowJobs(t, text)
	resolve := ciStepBlock(t, jobs["build"], "Resolve the release target")
	for _, token := range []string{"GITHUB_STEP_SUMMARY", "${{ inputs.reason }}", "FORCE_REASON"} {
		total := strings.Count(text, token)
		if total == 0 || strings.Count(resolve, token) != total {
			t.Errorf("%q appears %d times, %d inside the release target step; it must appear only there", token, total, strings.Count(resolve, token))
		}
	}
	if n := strings.Count(text, "${{ inputs.reason }}"); n != 1 {
		t.Errorf("inputs.reason is wired %d times, want once", n)
	}
	tauri := ciReadWorkflow(t, "werkschaft-tauri-build.yml")
	for name, job := range map[string]string{
		"ws-mcp-release publish":       jobs["publish"],
		"werkschaft publish":           ciWorkflowJobs(t, tauri)["publish"],
		"ws-mcp-release tauri-desktop": jobs["tauri-desktop"],
	} {
		for _, forbidden := range []string{"reason", "FORCE_", "force_skip_ci_gate", "GITHUB_STEP_SUMMARY"} {
			if strings.Contains(strings.ToLower(job), strings.ToLower(forbidden)) {
				t.Errorf("%s must not reference %q", name, forbidden)
			}
		}
	}
	for _, forbidden := range []string{"inputs.reason", "FORCE_REASON", "force_skip_ci_gate"} {
		if strings.Contains(tauri, forbidden) {
			t.Errorf("werkschaft-tauri-build.yml must not receive %q", forbidden)
		}
	}
}

func TestCIReleaseDispatchInputsAndConcurrency(t *testing.T) {
	text := ciReadWorkflow(t, "ws-mcp-release.yml")
	const concurrency = "\nconcurrency:\n  group: ws-mcp-release-${{ inputs.tag && format('refs/tags/{0}', inputs.tag) || github.ref }}\n  cancel-in-progress: false\n"
	if !strings.Contains(text, concurrency) || strings.Count(text, "concurrency:") != 1 {
		t.Fatalf("release concurrency must be exactly %q", concurrency)
	}
	if !strings.Contains(text, "\non:\n  push:\n    tags:\n      - \"v*\"\n") {
		t.Fatal("tag pushes must still trigger the release")
	}
	_, dispatch, ok := strings.Cut(text, "\n  workflow_dispatch:\n    inputs:\n")
	if !ok {
		t.Fatal("workflow_dispatch inputs missing")
	}
	dispatch, _, _ = strings.Cut(dispatch, "\n\n")
	for _, tt := range []struct {
		name  string
		wants []string
	}{
		{"version", []string{"        required: false\n", "        default: \"\"\n"}},
		{"tauri_dry_run", []string{"        type: boolean\n", "        required: false\n", "        default: false\n"}},
		{"tag", []string{"        type: string\n", "        required: false\n", "        default: \"\"\n"}},
		{"force_skip_ci_gate", []string{"        type: boolean\n", "        required: false\n", "        default: false\n"}},
		{"reason", []string{"        type: string\n", "        required: false\n", "        default: \"\"\n"}},
	} {
		entry := ciMappingEntry(t, dispatch, 6, tt.name)
		for _, want := range append(tt.wants, "        description: ") {
			if !strings.Contains(entry, want) {
				t.Errorf("dispatch input %s missing %q:\n%s", tt.name, want, entry)
			}
		}
	}
}

// The reusable Electron workflow publishes the caller's tag and commit on a
// `tag` dispatch, and the event ref and SHA otherwise.
func TestCIReleaseWerkschaftTagPublication(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}
	text := ciReadWorkflow(t, "werkschaft-tauri-build.yml")
	_, call, ok := strings.Cut(text, "\n  workflow_call:\n    inputs:\n")
	if !ok {
		t.Fatal("workflow_call inputs missing")
	}
	call, _, _ = strings.Cut(call, "\n    secrets:\n")
	for _, name := range []string{"checkout_ref", "publish_tag", "tag_sha"} {
		want := "      " + name + ":\n        type: string\n        required: false\n        default: \"\"\n"
		if got := ciMappingEntry(t, call, 6, name); got != want {
			t.Errorf("workflow_call input %s = %q, want %q", name, got, want)
		}
	}
	publish := ciWorkflowJobs(t, text)["publish"]
	const step = "Publish the complete stable release or add the signed canary assets"
	block := ciStepBlock(t, publish, step)
	for _, want := range []string{
		"\n    if: ${{ !inputs.dry_run && (github.ref == format('refs/tags/v{0}', inputs.version) || inputs.publish_tag == format('v{0}', inputs.version)) }}\n",
	} {
		if !strings.Contains(publish, want) {
			t.Errorf("Electron publish missing %q", want)
		}
	}
	for _, want := range []string{
		"          RELEASE_VERSION: ${{ inputs.version }}\n",
		"          PUBLISH_TAG: ${{ inputs.publish_tag || github.ref_name }}\n",
		"          TAG_SHA: ${{ inputs.tag_sha || github.sha }}\n",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("Electron publish env missing %q", want)
		}
	}
	script := ciStepScript(t, publish, step)
	for _, forbidden := range []string{"GITHUB_REF", "GITHUB_SHA", "github.ref", "github.sha"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("Electron publish script must use PUBLISH_TAG/TAG_SHA, not %q", forbidden)
		}
	}

	canaryJobs := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-canary.yml"))
	callers := 0
	for id, job := range canaryJobs {
		if !strings.Contains(job, "uses: ./.github/workflows/werkschaft-tauri-build.yml") {
			continue
		}
		callers++
		for _, input := range []string{"checkout_ref", "publish_tag", "tag_sha"} {
			if strings.Contains(job, input) {
				t.Errorf("ws-canary.yml %s must keep the default %s", id, input)
			}
		}
	}
	if callers != 1 {
		t.Fatalf("ws-canary.yml has %d werkschaft-tauri-build callers, want 1", callers)
	}

	const repo = "acme/widget"
	mainSHA := strings.Repeat("f", 40)
	tagSHA := strings.Repeat("a", 40)
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	runner := filepath.ToSlash(filepath.Join(root, "runner"))
	for _, path := range []string{
		"ws-mcp-assets/ws-mcp-linux-amd64",
		"tauri-release/Werkschaft-linux-x64.AppImage",
		"tauri-release/werkschaft-tauri-update.json",
		"runtime-release/ws-mcp-runtime.json",
		"runtime-release/ws-mcp-runtime.json.sig",
		"runtime-release/ws-mcp-runtime-linux-amd64.tar.gz",
	} {
		full := filepath.Join(filepath.FromSlash(runner), filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("fixture"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	// Every release lookup misses: the stable path creates the tag release and
	// the canary path creates runtime-canary.
	ciWriteExecutable(t, bin, "gh", `#!/bin/sh
for arg in "$@"; do printf '<%s>\n' "$arg"; done >> "$CALL_LOG"
printf '<end>\n' >> "$CALL_LOG"
case "$1 $2" in
"release view"|"release download") exit 1 ;;
esac
exit 0
`)
	run := func(t *testing.T, version, tag string) [][]string {
		t.Helper()
		calls := filepath.Join(t.TempDir(), "calls")
		cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"CALL_LOG="+calls, "GH_TOKEN=fixture-token", "RUNNER_TEMP="+runner, "GITHUB_REPOSITORY="+repo,
			"GITHUB_REF=refs/heads/main", "GITHUB_REF_NAME=main", "GITHUB_SHA="+mainSHA,
			"RELEASE_VERSION="+version, "PUBLISH_TAG="+tag, "TAG_SHA="+tagSHA)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Electron publish failed: %v\n%s", err, out)
		}
		var parsed [][]string
		for _, call := range strings.Split(strings.TrimSuffix(ciReadOptional(t, calls), "<end>\n"), "<end>\n") {
			var args []string
			for _, line := range strings.Split(strings.TrimSuffix(call, "\n"), "\n") {
				args = append(args, strings.TrimSuffix(strings.TrimPrefix(line, "<"), ">"))
				if args[len(args)-1] == "main" || strings.Contains(line, mainSHA) {
					t.Errorf("gh call uses the event ref or SHA: %q", call)
				}
			}
			parsed = append(parsed, args)
		}
		return parsed
	}
	after := func(args []string, flag string) string {
		for i, arg := range args[:len(args)-1] {
			if arg == flag {
				return args[i+1]
			}
		}
		return ""
	}
	t.Run("canary", func(t *testing.T) {
		const tag = "v0.55.8-canary.2"
		calls := run(t, "0.55.8-canary.2", tag)
		if len(calls) != 7 {
			t.Fatalf("canary gh calls = %q, want 7", calls)
		}
		for _, call := range calls[:3] {
			if call[0] != "release" || call[1] != "upload" || call[2] != tag {
				t.Errorf("canary asset upload = %q, want release upload %s", call, tag)
			}
		}
		create := calls[5]
		if create[0] != "release" || create[1] != "create" || create[2] != "runtime-canary" || after(create, "--target") != tagSHA {
			t.Errorf("runtime-canary create = %q, want --target %s", create, tagSHA)
		}
		if feed := calls[6]; feed[1] != "upload" || feed[2] != "runtime-canary" {
			t.Errorf("runtime-canary feed upload = %q", feed)
		}
	})
	t.Run("stable", func(t *testing.T) {
		const tag = "v0.55.7"
		calls := run(t, "0.55.7", tag)
		if len(calls) != 2 {
			t.Fatalf("stable gh calls = %q, want view then create", calls)
		}
		if view := calls[0]; view[1] != "view" || view[2] != tag {
			t.Errorf("stable release lookup = %q", view)
		}
		create := calls[1]
		if create[0] != "release" || create[1] != "create" || create[2] != tag ||
			after(create, "--verify-tag") != "--title" || after(create, "--title") != tag || after(create, "--repo") != repo {
			t.Errorf("stable create = %q, want %s --verify-tag --title %s", create, tag, tag)
		}
		if !strings.HasSuffix(create[3], "/ws-mcp-assets/ws-mcp-linux-amd64") {
			t.Errorf("stable create must attach the native assets first: %q", create)
		}
	})
}

// Workflow wiring stays here; runner behavior is covered by the Python suites.
func TestCIRetryWorkflowCommands(t *testing.T) {
	const helper = `python "${{ github.workspace }}/.ci-tools/agents-plugin-tool/scripts/ci_retry.py"`
	for _, tt := range []struct {
		workflow, job, step, command string
	}{
		{"ws-mcp-ci.yml", "prep", "Verify and build the TypeScript frontend", "python scripts/ci_retry.py run frontend-verify -- npm run --prefix frontend verify"},
		{"ws-mcp-ci.yml", "prep", "Generate and verify embedded workflow packages", "python scripts/ci_retry.py run package-assets -- python -m unittest discover -s scripts -p test_generate_package_assets.py -v"},
		{"ws-mcp-browser-ci.yml", "prep", "Build the TypeScript frontend", "python scripts/ci_retry.py run frontend-build -- node frontend/build.mjs --install"},
		{"ws-mcp-ci.yml", "test", "Download Go modules", "python scripts/ci_retry.py run go-mod-download -- go mod download"},
		{"ws-mcp-ci.yml", "test", "Download Go modules", "python scripts/ci_retry.py run go-mod-download-historical -- go mod download golang.org/x/sys@v0.30.0"},
		{"ws-mcp-ci.yml", "lite", "Download Go modules", "python scripts/ci_retry.py run go-mod-download -- go mod download"},
		{"ws-mcp-ci.yml", "lite", "Download Go modules", "python scripts/ci_retry.py run go-mod-download-historical -- go mod download golang.org/x/sys@v0.30.0"},
		{"ws-mcp-ci.yml", "lite", "Test wsflow package and release version contracts", "python scripts/ci_retry.py run wsflow-contracts -- python -m unittest discover -s ../agents-plugin-wsflow/tests -v"},
		{"ws-mcp-ci.yml", "lite", "Test wsflow package and release version contracts", "python scripts/ci_retry.py run version-contracts -- python -m unittest discover -s scripts -p 'test_*version.py' -v"},
		{"ws-mcp-ci.yml", "lite", "Test daemon rebuild helper contracts", "python agents-plugin-tool/scripts/ci_retry.py run dev-contracts -- python -m unittest discover -s scripts -p 'test_dev*.py' -v"},
		{"ws-mcp-ci.yml", "lite", "Test CI retry runner fixtures", "python scripts/ci_retry.py run shard-fixtures -- python -m unittest discover -s scripts -p test_ci_test_shard.py -v"},
		{"ws-mcp-ci.yml", "lite", "Test CI retry runner fixtures", "python scripts/ci_retry.py run retry-fixtures -- python -m unittest discover -s scripts -p test_ci_retry.py -v"},
		{"ws-mcp-ci.yml", "lite", "Race-check in-memory routing and serialization", "python scripts/ci_retry.py run lite-race -- go test -json -short -race -count=1 -timeout 7m ./internal/wsdashboard ./internal/wswhiteboard ./internal/wsagent ./internal/wslive -run '^(TestDaemonSetCompanionPersonaChangedTriggers|TestTopicTicketsRoundTrip|TestACPDeadSessionRPC|TestUIRingReplaysUnchanged)$'"},
		{"ws-mcp-ci.yml", "desktop", "Run the shell's tests", "python ../scripts/ci_retry.py run desktop-shell -- npm test"},
		{"ws-mcp-ci.yml", "desktop", "Run the desktop script tests", "python ../scripts/ci_retry.py run desktop-build-slot -- python -m unittest discover -s scripts -p test_build_slot.py -v"},
		{"ws-mcp-ci.yml", "desktop", "Run the desktop script tests", "python ../scripts/ci_retry.py run desktop-evaluation-feed -- python scripts/test-evaluation-feed.py -v"},
		{"ws-mcp-ci.yml", "desktop", "Run the desktop script tests", "python ../scripts/ci_retry.py run windows-version-info -- python ../scripts/test_windows_version_info.py -v"},
		{"ws-mcp-ci.yml", "desktop", "Test the native speech addon", "python ../../../scripts/ci_retry.py run desktop-speech -- cargo test --locked"},
		{"pages.yml", "build", "Test the release data and download contracts", "python agents-plugin-tool/scripts/ci_retry.py run pages-contracts -- node --test scripts/test-werkschaft-release-data.mjs"},
		{"werkschaft-tauri-build.yml", "package", "Test the shell, packaging and release contracts", helper + " run tauri-shell -- npm test"},
		{"werkschaft-tauri-build.yml", "package", "Launch the mounted DMG app with its bundled daemon", helper + ` run electron-smoke -- node scripts/smoke-electron.cjs --app "${{ runner.temp }}/tauri-output/Werkschaft-darwin-arm64.dmg" --expect-feature speech.v1`},
		{"werkschaft-tauri-build.yml", "package", "Launch the extracted portable app with its bundled daemon", helper + ` run electron-smoke -- node scripts/smoke-electron.cjs --app "${{ runner.temp }}/tauri-output/Werkschaft-win32-x64-portable.zip" --expect-feature speech.v1`},
		{"werkschaft-tauri-build.yml", "package", "Launch the AppImage headlessly with its bundled daemon", helper + ` run appimage-smoke -- xvfb-run -a node scripts/smoke-electron.cjs --app "${{ runner.temp }}/tauri-output/Werkschaft-linux-x64.AppImage"`},
		{"ws-mcp-release.yml", "windows-smoke", "Run Windows executable smoke", helper + ` run native-smoke -- pwsh -NoProfile -Command $smokeCommand`},
		{"ws-canary.yml", "windows-smoke", "Run Windows executable smoke", `python scripts/ci_retry.py run native-smoke -- pwsh -NoProfile -Command $smokeCommand`},
	} {
		t.Run(tt.workflow+"/"+tt.job+"/"+tt.step, func(t *testing.T) {
			job := ciWorkflowJobs(t, ciReadWorkflow(t, tt.workflow))[tt.job]
			step := ciStepBlock(t, job, tt.step)
			// Fold YAML command continuations without changing argument ordering.
			if !strings.Contains(strings.Join(strings.Fields(step), " "), tt.command) {
				t.Errorf("retry command missing %q", tt.command)
			}
			if strings.Index(job, "      - name: Set retry deadline\n") >= strings.Index(job, "      - name: "+tt.step+"\n") {
				t.Error("deadline must be established before the test command")
			}
		})
	}
	// The Windows smoke runs three daemonless subcommands in a literal
	// here-string child so ci_retry's argv quoting cannot interpolate the
	// outer shell or swallow a native failure; every native call must be
	// guarded immediately and empty or malformed output must fail closed.
	for _, workflow := range []string{"ws-mcp-release.yml", "ws-canary.yml"} {
		job := ciWorkflowJobs(t, ciReadWorkflow(t, workflow))["windows-smoke"]
		script := ciStepScript(t, job, "Run Windows executable smoke")
		for _, want := range []string{
			"$smokeCommand = @'\n$ErrorActionPreference = \"Stop\"\n",
			"$versionOutput = (& .\\dist\\ws-mcp-windows-amd64.exe version) -join \"" + "`n" + "\"\n" +
				"if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n" +
				"if ([string]::IsNullOrWhiteSpace($versionOutput)) { throw \"ws-mcp version produced no output\" }",
			"& .\\dist\\ws-mcp-windows-amd64.exe doctor --root ..\n" +
				"if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }",
			"$capabilitiesOutput = (& .\\dist\\ws-mcp-windows-amd64.exe runtime capabilities) -join \"" + "`n" + "\"\n" +
				"if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n" +
				"if ([string]::IsNullOrWhiteSpace($capabilitiesOutput)) { throw \"ws-mcp runtime capabilities produced no output\" }",
			"$capabilities = $capabilitiesOutput | ConvertFrom-Json -ErrorAction Stop -NoEnumerate\n" +
				"if ($null -eq $capabilities) { throw \"ws-mcp runtime capabilities returned null\" }",
			"if ($capabilities -isnot [PSCustomObject]) { throw \"ws-mcp runtime capabilities must be a JSON object\" }",
			"if (@($capabilities.PSObject.Properties).Count -eq 0) { throw \"ws-mcp runtime capabilities returned an empty JSON object\" }",
			"exit 0\n'@\n",
			"run native-smoke -- pwsh -NoProfile -Command $smokeCommand\n" +
				"if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }",
		} {
			if !strings.Contains(script, want) {
				t.Errorf("%s windows-smoke missing %q", workflow, want)
			}
		}
		ordered := []string{
			"& .\\dist\\ws-mcp-windows-amd64.exe version",
			"& .\\dist\\ws-mcp-windows-amd64.exe doctor --root ..",
			"& .\\dist\\ws-mcp-windows-amd64.exe runtime capabilities",
		}
		prev := -1
		for _, call := range ordered {
			if idx := strings.Index(script, call); idx <= prev {
				t.Errorf("%s windows-smoke daemonless calls out of order at %q", workflow, call)
			} else {
				prev = idx
			}
		}
		if strings.Contains(script, "ws-mcp-windows-amd64.exe smoke --root ..") {
			t.Errorf("%s windows-smoke still invokes retired smoke", workflow)
		}
	}
	jobs := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-ci.yml"))
	for _, id := range []string{"test", "lite", "long-ubuntu", "long-windows"} {
		for _, line := range strings.Split(jobs[id], "\n") {
			if strings.Contains(line, "bash scripts/ci-test-shard.sh") && strings.Contains(line, "ci_retry.py") {
				t.Errorf("%s must not nest the shard's selective retries inside command retries", id)
			}
		}
	}
	for id, want := range map[string]string{"prep": "agents-plugin-tool", "lite": "agents-plugin-tool", "desktop": "agents-plugin-tool/desktop"} {
		defaults := ciMappingEntry(t, jobs[id], 4, "defaults")
		if !strings.Contains(defaults, "working-directory: "+want+"\n") {
			t.Errorf("%s lost its command working directory %q", id, want)
		}
	}
	if !strings.Contains(ciStepBlock(t, jobs["lite"], "Test daemon rebuild helper contracts"), "working-directory: ${{ github.workspace }}") ||
		!strings.Contains(ciStepBlock(t, jobs["desktop"], "Test the native speech addon"), "working-directory: agents-plugin-tool/desktop/native/speech") {
		t.Error("root Python or native speech working-directory override missing")
	}
}

func TestCIRetryDeadlinePropagationAndLogs(t *testing.T) {
	for _, tt := range []struct {
		workflow, job, source, minutes string
		shard                          bool
	}{
		{"ws-mcp-ci.yml", "test-matrix", "", "5", false},
		{"ws-mcp-ci.yml", "prep", "test-matrix", "15", false},
		{"ws-mcp-ci.yml", "test", "test-matrix", "25", true},
		{"ws-mcp-ci.yml", "lite", "test-matrix", "25", true},
		{"ws-mcp-ci.yml", "desktop", "test-matrix", "40", false},
		{"ws-mcp-ci.yml", "long-ubuntu", "test-matrix", "25", true},
		{"ws-mcp-ci.yml", "long-windows", "test-matrix", "25", true},
		{"ws-mcp-browser-ci.yml", "prep", "", "15", false},
		{"ws-mcp-browser-ci.yml", "browser", "prep", "35", true},
		{"ws-canary.yml", "plan", "", "10", false},
		{"ws-canary.yml", "windows-smoke", "plan", "15", false},
		{"ws-mcp-release.yml", "build", "", "20", false},
		{"ws-mcp-release.yml", "windows-smoke", "build", "15", false},
		{"werkschaft-tauri-build.yml", "retry-budget", "", "5", false},
		{"werkschaft-tauri-build.yml", "package", "retry-budget", "50", false},
		{"pages.yml", "build", "", "10", false},
	} {
		t.Run(tt.workflow+"/"+tt.job, func(t *testing.T) {
			job := ciWorkflowJobs(t, ciReadWorkflow(t, tt.workflow))[tt.job]
			if ciMappingEntry(t, job, 4, "timeout-minutes") != "    timeout-minutes: "+tt.minutes+"\n" {
				t.Error("outer job timeout changed")
			}
			capture := ciStepBlock(t, job, "Capture job start")
			if !strings.Contains(capture, `echo "WS_JOB_STARTED_AT=$(date +%s)" >> "$GITHUB_ENV"`) || strings.Index(job, capture) > strings.Index(job, "uses: actions/checkout@") {
				t.Error("job budget must include checkout and setup time")
			}
			deadline := ciStepBlock(t, job, "Set retry deadline")
			if !strings.Contains(deadline, "deadline --job-minutes "+tt.minutes+"\n") || !strings.Contains(deadline, "working-directory: .\n") {
				t.Error("deadline must use this job's budget from the workspace root")
			}
			if tt.source != "" {
				if !strings.Contains(deadline, "WS_RETRY_INPUT: ${{ needs."+tt.source+".outputs.retry_deadline }}") {
					t.Error("consumer lost the shared absolute cutoff")
				}
				if !strings.Contains(deadline, "WS_RUN_STARTED_AT: ${{ needs."+tt.source+".outputs.run_started_at }}") {
					t.Error("consumer must retain originating run start")
				}
			} else {
				origin := ciStepBlock(t, job, "Read originating run start")
				if !strings.Contains(origin, `actions/runs/$GITHUB_RUN_ID" --jq .run_started_at`) || !strings.Contains(origin, `echo "WS_RUN_STARTED_AT=$started" >> "$GITHUB_ENV"`) {
					t.Error("deadline origin must come from the run, not the delayed job start")
				}
				// These three take no retry_deadline input.
				if tt.workflow != "pages.yml" && tt.workflow != "ws-mcp-release.yml" && tt.workflow != "ws-mcp-browser-ci.yml" && !strings.Contains(deadline, "WS_RETRY_INPUT: ${{ inputs.retry_deadline }}") {
					t.Error("dispatch/reusable input cutoff must reach the origin job")
				}
			}
			if tt.source == "" && tt.workflow != "pages.yml" {
				if !strings.Contains(ciMappingEntry(t, job, 4, "outputs"), "retry_deadline: ${{ steps.retry.outputs.retry_deadline }}") {
					t.Error("origin must publish the absolute cutoff to downstream jobs")
				}
			}
			// Origin-only jobs execute no tests and need no attempt artifacts.
			if tt.job == "test-matrix" || tt.job == "plan" || tt.job == "retry-budget" || tt.workflow == "ws-mcp-release.yml" && tt.job == "build" {
				return
			}
			upload := ciStepBlock(t, job, "Upload retry logs")
			for _, want := range []string{"if: always()\n", "uses: actions/upload-artifact@", "${{ runner.temp }}/ci-retry-logs/*.log", "if-no-files-found: ignore", "overwrite: true\n"} {
				if !strings.Contains(upload, want) {
					t.Errorf("recovered runs must retain retry diagnostics: missing %q", want)
				}
			}
			if tt.shard {
				shardUpload := upload
				if tt.job == "test" {
					shardUpload = ciStepBlock(t, job, "Upload shard logs")
				}
				for _, want := range []string{"if: always()\n", "uses: actions/upload-artifact@", "${{ runner.temp }}/ci-shard-logs/*.log"} {
					if !strings.Contains(shardUpload, want) {
						t.Errorf("must retain original shard diagnostics on recovery: missing %q", want)
					}
				}
			}
		})
	}
	for _, tt := range []struct{ workflow, job, source, target string }{
		{"ws-canary.yml", "ci", "plan", "ws-mcp-ci.yml"},
		{"ws-canary.yml", "tauri-desktop", "plan", "werkschaft-tauri-build.yml"},
		{"ws-mcp-release.yml", "tauri-desktop", "build", "werkschaft-tauri-build.yml"},
	} {
		job := ciWorkflowJobs(t, ciReadWorkflow(t, tt.workflow))[tt.job]
		if !strings.Contains(job, "uses: ./.github/workflows/"+tt.target) || !strings.Contains(ciMappingEntry(t, job, 4, "with"), "retry_deadline: ${{ needs."+tt.source+".outputs.retry_deadline }}") {
			t.Errorf("%s/%s must forward the same absolute deadline to %s", tt.workflow, tt.job, tt.target)
		}
	}
	ci := ciReadWorkflow(t, "ws-mcp-ci.yml")
	for _, event := range []string{"workflow_call", "workflow_dispatch"} {
		entry := ciMappingEntry(t, ci, 2, event)
		input := ciMappingEntry(t, entry, 6, "retry_deadline")
		if !strings.Contains(input, "type: string\n") || !strings.Contains(input, `default: ""`) {
			t.Errorf("%s must accept an optional absolute deadline", event)
		}
	}
}

func TestCIRetryBash32SyntaxContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "ci-test-shard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// Ignore comment-only documentation of unsupported Bash constructs.
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, line)
		}
	}
	script := strings.Join(lines, "\n")
	for _, pattern := range []string{`\b(?:declare|local|typeset)\s+-[a-zA-Z]*[An]`, `\b(?:mapfile|readarray)\b`, `\$\{[^}\n]*,,`, `\bwait\s+-n\b`} {
		if regexp.MustCompile(pattern).MatchString(script) {
			t.Errorf("Bash 3.2 cannot execute %s", pattern)
		}
	}
}
