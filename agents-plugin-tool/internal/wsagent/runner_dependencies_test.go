package wsagent

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRunnerProcessDependenciesAreIsolatedAcrossRestarts(t *testing.T) {
	// Every Windows start resolves explicit commands, and ChildEnv must not
	// import the machine's registry PATH into either fixture.
	setHostWindows(t, true)
	first, second := newLeadHarness(t), newLeadHarness(t)
	for i, h := range []*leadHarness{first, second} {
		marker := []string{"first", "second"}[i]
		command := "C:/fixture/" + marker + ".exe"
		reg := h.opts.Backends[BackendClaude]
		reg.Backend = ClaudeBackend{Command: command}
		h.opts.Backends[BackendClaude] = reg
		lookup := func(string) (string, error) { return command, nil }
		h.opts.lookPath = lookup
		h.opts.binaryResolver = stubHarnessResolver(lookup)
		h.opts.environ = func() []string {
			return append(slices.Clone(leadDaemonEnv), "FIXTURE="+marker)
		}
		h.start()
		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(id, "first start")
		holder := h.holder(id)
		spawn := h.holders.spawned(holder)
		if spawn.Argv[0] != command || spawn.Env["FIXTURE"] != marker {
			t.Fatalf("%s start: argv=%v env=%v", marker, spawn.Argv, spawn.Env)
		}
		wantPath := `C:\fixture;/bin`
		if spawn.Env["PATH"] != wantPath {
			t.Fatalf("%s PATH = %q, want %q", marker, spawn.Env["PATH"], wantPath)
		}
		h.restart()
		next := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(next, "replacement start")
		spawn = h.holders.spawned(h.holder(next))
		if spawn.Argv[0] != command || spawn.Env["FIXTURE"] != marker || spawn.Env["PATH"] != wantPath {
			t.Fatalf("%s replacement start: argv=%v env=%v", marker, spawn.Argv, spawn.Env)
		}
	}
}

func TestRunnerCommandShimUsesScopedNodeResolver(t *testing.T) {
	setHostWindows(t, true)
	shim := filepath.Join(t.TempDir(), "pi.cmd")
	if err := os.WriteFile(shim, []byte(readPiShim(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(t.TempDir(), "scoped-node.exe")
	lookup := func(command string) (string, error) {
		if command == "node" {
			return node, nil
		}
		return shim, nil
	}
	r := NewRunner(Options{Dir: t.TempDir(), lookPath: lookup, binaryResolver: stubHarnessResolver(lookup)})
	program, pre, err := harnessCommandFor("pi", "pi", r.lookPathFn(), r.harnessResolver())
	// The simulated Windows resolver normalizes node's separators on Linux too.
	programPath := strings.ReplaceAll(program, string(rune(92)), "/")
	nodePath := strings.ReplaceAll(node, string(rune(92)), "/")
	if err != nil || programPath != nodePath || !reflect.DeepEqual(pre, []string{filepath.Join(filepath.Dir(shim), piShimScript)}) {
		t.Fatalf("scoped shim = %q %v, %v", program, pre, err)
	}
}
