//go:build windows

package wsproctree

// Windows-tagged synthetic cutover coverage. Everything here runs
// against the injected fake backend or pure helpers only; the
// production Windows backend (Toolhelp32 / TerminateProcess) is
// compile-checked via GOOS=windows go test -c and needs the native
// Windows acceptance lane for live execution.

import (
	"reflect"
	"testing"
)

func TestCutoverWindowsPlatformCensusScenario(t *testing.T) {
	cutoverPlatformScenario(t,
		"S-1-5-21-100-200-300-1001",
		"S-1-5-21-100-200-300-1002",
		".exe")
}

func TestCutoverWindowsQuotedCommandLine(t *testing.T) {
	line := `"C:\Program Files\Werkschaft\python.exe" "C:\state\holders\bin\holder-abc123.py" --dir C:\state\holders\id1 --id id1`
	got := parseWindowsCommandLine(line)
	want := []string{
		`C:\Program Files\Werkschaft\python.exe`,
		`C:\state\holders\bin\holder-abc123.py`,
		"--dir", `C:\state\holders\id1`, "--id", "id1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseWindowsCommandLine = %q, want %q", got, want)
	}
	// A doubled backslash before the closing quote halves to one
	// literal backslash and the quote still closes the argument.
	got = parseWindowsCommandLine(`x "a\\" y`)
	if want := []string{"x", `a\`, "y"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("trailing-backslash parse = %q, want %q", got, want)
	}
}

func TestCutoverWindowsBackslashImagePath(t *testing.T) {
	if !matchCutoverImageName(`C:\stage\ws-mcp-dashboard-0123456789abcdef.exe`) {
		t.Fatal("backslash staged-dashboard path did not match")
	}
	if matchCutoverImageName(`C:\stage\ws-mcp-dashboard-evil.exe`) {
		t.Fatal("backslash lookalike path matched")
	}
}
