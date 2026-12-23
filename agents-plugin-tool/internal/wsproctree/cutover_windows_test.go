//go:build windows

package wsproctree

// Windows-tagged synthetic cutover coverage. Everything here runs
// against the injected fake backend or pure helpers only; the
// production Windows backend (Toolhelp32 / TerminateProcess) is
// compile-checked via GOOS=windows go test -c and needs the native
// Windows acceptance lane for live execution.

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"golang.org/x/sys/windows"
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

// The targeted Inspect reads a command line for Python images and
// canonical ws-mcp family images only (stalled-starter argv
// proof); an argv0 claim on a non-family image never qualifies.
func TestCutoverStarterWindowsCommandLineGate(t *testing.T) {
	cases := []struct {
		name string
		p    ProcInfo
		want bool
	}{
		{"python", ProcInfo{Image: "python.exe"}, true},
		{"python3.11 path", ProcInfo{ImagePath: `C:\Python311\python3.11.exe`}, true},
		{"ws-mcp", ProcInfo{Image: "ws-mcp.exe"}, true},
		{"staged dashboard", ProcInfo{ImagePath: `C:\stage\ws-mcp-dashboard-0123456789abcdef.exe`}, true},
		{"argv0 claim only", ProcInfo{Image: "unrelated.exe", Cmdline: []string{"ws-mcp.exe", "daemon-start"}}, false},
		{"lookalike", ProcInfo{Image: "ws-mcp-dashboard-extra.exe"}, false},
		{"other", ProcInfo{Image: "notepad.exe"}, false},
	}
	for _, tc := range cases {
		if got := windowsShouldReadCommandLine(tc.p); got != tc.want {
			t.Errorf("%s: windowsShouldReadCommandLine = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCutoverWindowsDeniedOpenProcessFailure pins the pure
// OpenProcess-failure recording used by enrichWindowsProc: a denied
// open of a Python Toolhelp row sets the non-authorizing hint (the
// core then blocks it instead of a false zero), a genuinely exited
// PID (ERROR_INVALID_PARAMETER) sets nothing, and non-Python rows
// never gain the hint. No process is opened.
func TestCutoverWindowsDeniedOpenProcessFailure(t *testing.T) {
	cases := []struct {
		name string
		p    ProcInfo
		err  error
		want bool
	}{
		{"python access denied", ProcInfo{PID: 800, Image: "python.exe"}, windows.ERROR_ACCESS_DENIED, true},
		{"python wrapped access denied", ProcInfo{PID: 801, Image: "python.exe"}, fmt.Errorf("open process: %w", windows.ERROR_ACCESS_DENIED), true},
		{"python exited", ProcInfo{PID: 802, Image: "python.exe"}, windows.ERROR_INVALID_PARAMETER, false},
		{"wrapped exited", ProcInfo{PID: 803, Image: "python3.11.exe"}, fmt.Errorf("open process: %w", windows.ERROR_INVALID_PARAMETER), false},
		{"non-python access denied", ProcInfo{PID: 804, Image: "ws-mcp.exe"}, windows.ERROR_ACCESS_DENIED, false},
		{"python no error", ProcInfo{PID: 805, Image: "python.exe"}, nil, false},
		{"unrelated error", ProcInfo{PID: 806, Image: "pythonw.exe"}, errors.New("boom"), true},
	}
	for _, tc := range cases {
		p := tc.p
		applyWindowsOpenProcessFailure(&p, tc.err)
		if p.CmdlineAccessDenied != tc.want {
			t.Errorf("%s: CmdlineAccessDenied = %v, want %v", tc.name, p.CmdlineAccessDenied, tc.want)
		}
		if p.CmdlineKnown {
			t.Errorf("%s: CmdlineKnown = true, want false (hint never authorizes)", tc.name)
		}
	}
}
