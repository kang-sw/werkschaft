package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// standinOutEnv names the directory a stand-in harness writes its records
// to. Neither harness environment filter drops it, so it reaches the child.
const standinOutEnv = "WSAGENT_STANDIN_OUT"

// standinVersionEnv, when set, makes a stand-in answer --version with it and
// record nothing, so a version probe does not stand for the harness launch.
const standinVersionEnv = "WSAGENT_STANDIN_VERSION"

// legacyHarnessHome is owned and removed by TestMain after all tests finish.
var legacyHarnessHome string

var inheritedWSEnvExemptions = []string{"WS_TEST_EMBEDDED_PACKAGES", "WS_TEST_WAIT_TIMEOUT"}

// TestMain turns this test binary into a stand-in harness when standinOutEnv
// is set: it records its arguments (NUL-separated, so an empty value
// survives), working directory, and environment, marks itself ready, and
// reads its input to EOF. A shell script would do the same on Unix only;
// Windows cannot execute one as a harness command.
func TestMain(m *testing.M) {
	if path := os.Getenv(agyWorkerTestEnv); path != "" {
		agyWorkerStandin(path)
		os.Exit(0)
	}
	if path := os.Getenv(codexWorkerTestEnv); path != "" {
		codexWorkerStandin(path)
		os.Exit(0)
	}
	if path := os.Getenv(pirpcStandinLogEnv); path != "" {
		pirpcStandin(path)
		os.Exit(0)
	}
	if out := os.Getenv(pirpcOneShotStandinEnv); out != "" {
		pirpcOneShotStandin(out)
	}
	// The fake agy --version of the pre-launch probe tests: selected by the
	// environment alone (never by an argv --version, which a test launching
	// this binary as agy passes too), and exits before os.MkdirTemp below.
	if mode := preLaunchProbeStandinMode(os.Getenv); mode != "" {
		preLaunchProbeStandin(mode)
	}
	if out := os.Getenv(standinOutEnv); out != "" {
		if version := os.Getenv(standinVersionEnv); version != "" && len(os.Args) > 1 && os.Args[len(os.Args)-1] == "--version" {
			fmt.Println(version)
			os.Exit(0)
		}
		write := func(name, body string) {
			if err := os.WriteFile(filepath.Join(out, name), []byte(body), 0o644); err != nil {
				os.Exit(2)
			}
		}
		write("args", strings.Join(os.Args[1:], "\x00"))
		cwd, _ := os.Getwd()
		write("cwd", cwd)
		write("env", strings.Join(os.Environ(), "\n"))
		write("ready", "")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	if os.Getenv("WS_TEST_INHERITED_ENV_SCRUBBED") != "1" {
		scrubInheritedWSEnv(inheritedWSEnvExemptions...)
		_ = os.Setenv("WS_TEST_INHERITED_ENV_SCRUBBED", "1")
	}
	checkout, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		panic(err)
	}
	if os.Getenv("WS_TEST_EMBEDDED_PACKAGES") != "1" {
		_ = os.Setenv("WS_RSRC_DEV_CHECKOUT", checkout)
	}
	// Hosted package resolution reads machine-global config and daemon state.
	// Never let test launches consult the developer's actual configuration.
	// NewSuiteHome reclaims homes that killed or timed-out earlier runs left behind.
	home, err := wstestutil.NewSuiteHome("wsagent-test-homes-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("WS_CONFIG_HOME", filepath.Join(home, "config"))
	_ = os.Setenv("WS_CACHE_HOME", filepath.Join(home, "cache"))
	legacyHarnessHome = home
	// A test that launches this binary (or an installed agy) as a harness
	// opted into the pre-launch version probe must never spawn it with
	// --version: its flag parsing would exit 2. Tests inject
	// Options.probeHarnessVersion instead. The production default is kept
	// for TestPreLaunchProductionDefaultProbeIsTheSpawner.
	productionHarnessVersionProbe = defaultHarnessVersionProbe
	defaultHarnessVersionProbe = func(context.Context, string, []string, []string) (string, error) {
		return "", errors.New("pre-launch version probe disabled in tests; inject Options.probeHarnessVersion")
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// scrubInheritedWSEnv prevents hosted-session WS_* values from reaching the live daemon.
func scrubInheritedWSEnv(exempt ...string) {
	scrubWSEnv(os.Environ(), os.Unsetenv, exempt...)
}

// scrubWSEnv calls unset for every WS_* key in env that is not exempt; tests
// pass a synthetic env and a recording unset so the live process env is untouched.
func scrubWSEnv(env []string, unset func(string) error, exempt ...string) {
	keep := make(map[string]struct{}, len(exempt))
	for _, key := range exempt {
		keep[key] = struct{}{}
	}
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "WS_") {
			if _, ok := keep[key]; !ok {
				_ = unset(key)
			}
		}
	}
}

func TestInheritedWSEnvIsScrubbed(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"WS_MCP_PI_TOKEN", "WS_MCP_PI_ENDPOINT"} {
		if got := os.Getenv(key); got != "" {
			t.Fatalf("%s = %q, want empty", key, got)
		}
	}
}

func TestScrubInheritedWSEnvPreservesTestWaitTimeout(t *testing.T) {
	t.Parallel()
	configHome := os.Getenv("WS_CONFIG_HOME")
	env := []string{
		"WS_TEST_WAIT_TIMEOUT=42s",
		"WS_TEST_EMBEDDED_PACKAGES=1",
		"WS_UNRELATED_SCRUB_CHECK=drop",
		"PATH=/usr/bin",
	}
	unset := make(map[string]bool)
	scrubWSEnv(env, func(key string) error {
		unset[key] = true
		return nil
	}, inheritedWSEnvExemptions...)
	for _, preserved := range []string{"WS_TEST_WAIT_TIMEOUT", "WS_TEST_EMBEDDED_PACKAGES", "PATH"} {
		if unset[preserved] {
			t.Fatalf("%s was unexpectedly unset", preserved)
		}
	}
	if !unset["WS_UNRELATED_SCRUB_CHECK"] {
		t.Fatalf("WS_UNRELATED_SCRUB_CHECK was not unset")
	}
	if len(unset) != 1 {
		t.Fatalf("unset keys = %v, want only WS_UNRELATED_SCRUB_CHECK", unset)
	}
	if got := os.Getenv("WS_CONFIG_HOME"); got != configHome {
		t.Fatalf("WS_CONFIG_HOME changed from %q to %q", configHome, got)
	}
}

// standin is the stand-in harness command and the directory it records to;
// the caller adds the returned environment entry to the spec's Env.
func standin(t *testing.T) (command, out, env string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out = t.TempDir()
	return exe, out, standinOutEnv + "=" + out
}

// sameDir reports whether two spellings name one directory (a Windows temp
// path can come back in its 8.3 short form, a macOS one through /private).
func sameDir(a, b string) bool {
	ea, errA := filepath.EvalSymlinks(a)
	eb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ea == eb
}

// isPrivate reports whether info's file is readable by its owner only.
// Windows files carry no POSIX permission bits (os.Chmod there only sets the
// read-only attribute), so any file passes there.
func isPrivate(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm() == 0o600
}

// lookPython is a python3 that runs, or skips the test. The Windows Store
// alias python3.exe is on PATH yet only prints an install hint and exits.
func lookPython(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	python, err := exec.LookPath("python3")
	if err == nil {
		err = exec.Command(python, "-c", "pass").Run()
	}
	if err != nil {
		t.Skipf("python3 not available: %v", err)
	}
	return python
}
