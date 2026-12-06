//go:build windows

package wsexec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsNativeStandardGitFallbackAndExplicitIsolation(t *testing.T) {
	isolateDefaultWindowsRegistryPath(t)

	tempProgramFiles := t.TempDir()
	tempLocalAppData := t.TempDir()
	gitCmdDir := filepath.Join(tempProgramFiles, "Git", "cmd")
	if err := os.MkdirAll(gitCmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitExe := filepath.Join(gitCmdDir, "git.exe")
	if err := os.WriteFile(gitExe, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	fakeToolDir := fakeProgram(t, "ws-isolated-tool")
	t.Setenv("PATH", fakeToolDir)

	env := []string{
		"PATH=" + t.TempDir(),
		"PATHEXT=.EXE",
		"ProgramFiles=" + tempProgramFiles,
		"ProgramFiles(x86)=" + t.TempDir(),
		"LOCALAPPDATA=" + tempLocalAppData,
	}
	got, err := LookPath("git", env)
	if err != nil {
		t.Fatalf("LookPath(git, env) failed: %v", err)
	}
	if !strings.EqualFold(got, gitExe) {
		t.Fatalf("LookPath(git, env) = %q, want %q", got, gitExe)
	}

	// Standard Git fallback only searches git, never leaking process PATH tools.
	if _, err := LookPath("ws-isolated-tool", env); err == nil {
		t.Fatalf("LookPath(ws-isolated-tool, env) unexpectedly leaked process PATH")
	}
}

func TestWindowsNormalizeRegistryEntriesSkipsUnexpandedPercent(t *testing.T) {
	entries := normalizeRegistryEntries("windows", []string{`C:\%WS_UNSET_VAR%\bin;C:\Windows\System32`})
	if len(entries) != 1 || !strings.EqualFold(entries[0], `C:\Windows\System32`) {
		t.Fatalf("normalizeRegistryEntries = %v, want only C:\\Windows\\System32", entries)
	}

	InvalidateHarnessCache()
	defer InvalidateHarnessCache()
	_ = RefreshProcessPath()
}
