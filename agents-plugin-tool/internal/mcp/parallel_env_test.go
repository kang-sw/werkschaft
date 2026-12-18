package mcp

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// parallelTestEnv returns the process environment with kv ("KEY=value")
// entries overriding or adding keys, for ServerOptions.Env. A test that runs
// under t.Parallel() cannot call t.Setenv (it panics) and must not mutate the
// process environment, so per-test roots such as WS_CACHE_HOME or
// WS_CONFIG_HOME reach its Server through the connection environment instead;
// every subprocess the Server starts inherits the same list. Test-side code
// that resolved those roots from os.Getenv must take the paths explicitly.
//
// State that production code still resolves from the process environment
// (bypassing Server.getenv) is shared with every other parallel test through
// the package-wide roots TestMain sets; only parallelize a test when that
// state is keyed by project path or session key.
func parallelTestEnv(t testing.TB, kv ...string) []string {
	t.Helper()
	override := make(map[string]string, len(kv))
	order := make([]string, 0, len(kv))
	for _, entry := range kv {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			t.Fatalf("parallelTestEnv: malformed entry %q", entry)
		}
		norm := envKeyNorm(key)
		if _, seen := override[norm]; !seen {
			order = append(order, norm)
		}
		override[norm] = entry
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+len(kv))
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := override[envKeyNorm(key)]; replaced {
			continue
		}
		out = append(out, entry)
	}
	for _, norm := range order {
		out = append(out, override[norm])
	}
	return out
}

func envKeyNorm(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

func TestParallelTestEnvOverridesKeys(t *testing.T) {
	t.Parallel()
	env := parallelTestEnv(t, "WS_CACHE_HOME=/a", "WS_PARALLEL_TEST_ENV_PROBE=1", "WS_CACHE_HOME=/b")
	counts := map[string]int{}
	values := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		counts[envKeyNorm(key)]++
		values[envKeyNorm(key)] = value
	}
	if counts["WS_CACHE_HOME"] != 1 || values["WS_CACHE_HOME"] != "/b" {
		t.Fatalf("WS_CACHE_HOME count=%d value=%q, want one entry /b", counts["WS_CACHE_HOME"], values["WS_CACHE_HOME"])
	}
	if values["WS_PARALLEL_TEST_ENV_PROBE"] != "1" {
		t.Fatalf("added key missing: %v", values)
	}
	if got := os.Getenv("WS_PARALLEL_TEST_ENV_PROBE"); got != "" {
		t.Fatalf("process environment mutated: %q", got)
	}
}
