//go:build heavy

package main

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// devOnlyGoSymbols are the //go:noinline entry points of the dev-build-only
// local Go cache and temp hygiene. They are named exactly: the bare substring
// "wsdev" also matches the production package internal/wsdevassets, and the
// shared trim core (internal/wsgocache) ships with the remote pruner.
var devOnlyGoSymbols = []string{
	"github.com/kang-sw/devenv/internal/execjob.devGoEnv",
	"github.com/kang-sw/devenv/internal/wsdashboard.(*Daemon).devGoCacheLoop",
	"github.com/kang-sw/devenv/internal/execjob.(*Hosted).sweepDevGoTmp",
}

// devOnlyControlSymbol is present in every ws-mcp binary, so an nm listing
// without it means the symbol table is unreadable and absence proves nothing.
const devOnlyControlSymbol = "main.main"

// TestDevGoBinaryIsolation builds ws-mcp untagged (the release configuration)
// and with -tags wsdev, then checks the exact dev-only symbols with go tool nm:
// absent from the untagged binary, present in the tagged one.
func TestDevGoBinaryIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: builds two ws-mcp binaries")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("go toolchain not on PATH: %v", err)
	}
	dir := t.TempDir()
	untagged := buildDevIsolationBinary(t, goBin, dir, "ws-mcp-release", "")
	tagged := buildDevIsolationBinary(t, goBin, dir, "ws-mcp-wsdev", "wsdev")

	release := devIsolationSymbols(t, goBin, untagged)
	dev := devIsolationSymbols(t, goBin, tagged)
	for name, symbols := range map[string]map[string]bool{"untagged": release, "wsdev": dev} {
		if !symbols[devOnlyControlSymbol] {
			t.Fatalf("%s binary symbol table lacks control symbol %s; nm output is not usable", name, devOnlyControlSymbol)
		}
	}
	for _, symbol := range devOnlyGoSymbols {
		if release[symbol] {
			t.Errorf("untagged (release) binary contains dev-only symbol %s", symbol)
		}
		for got := range release {
			if strings.HasPrefix(got, symbol+".") {
				t.Errorf("untagged (release) binary contains dev-only closure %s", got)
			}
		}
		if !dev[symbol] {
			t.Errorf("-tags wsdev binary lacks dev-only symbol %s (renamed, inlined, or unreachable)", symbol)
		}
	}
}

// buildDevIsolationBinary mirrors the release build flags that keep the symbol
// table (-trimpath, CGO_ENABLED=0, no -s/-w). The explicit -tags overrides any
// inherited GOFLAGS tags, so the untagged build cannot pick up wsdev.
func buildDevIsolationBinary(t *testing.T, goBin, dir, name, tags string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(dir, name)
	cmd := exec.Command(goBin, "build", "-trimpath", "-buildvcs=false", "-tags="+tags, "-o", out, ".")
	cmd.Env = devIsolationBuildEnv(os.Environ())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -tags=%q: %v\n%s", tags, err, output)
	}
	return out
}

// devIsolationBuildEnv drops inherited GOFLAGS (which could carry -tags or
// instrumentation such as -race/-cover) and disables cgo like release builds.
func devIsolationBuildEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+2)
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "GOFLAGS") || strings.EqualFold(key, "CGO_ENABLED") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GOFLAGS=", "CGO_ENABLED=0")
}

// devIsolationSymbols returns the exact symbol names go tool nm lists.
func devIsolationSymbols(t *testing.T, goBin, binary string) map[string]bool {
	t.Helper()
	cmd := exec.Command(goBin, "tool", "nm", binary)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("go tool nm %s: %v\n%s", binary, err, stderr.Bytes())
	}
	symbols := make(map[string]bool)
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if name, ok := parseNMSymbol(scanner.Text()); ok {
			symbols[name] = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan go tool nm %s: %v", binary, err)
	}
	return symbols
}

// parseNMSymbol extracts the name from a go tool nm line ("addr type name",
// or "type name" for undefined symbols): everything after the
// single-character type field. The address is checked first so a one-digit
// address is never mistaken for the type.
func parseNMSymbol(line string) (string, bool) {
	fields := strings.Fields(line)
	switch {
	case len(fields) >= 3 && len(fields[1]) == 1:
		return strings.Join(fields[2:], " "), true
	case len(fields) >= 2 && len(fields[0]) == 1:
		return strings.Join(fields[1:], " "), true
	}
	return "", false
}
