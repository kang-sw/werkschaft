//go:build windows

package wsexec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsNativeRegistryPathReaderZeroSubprocess(t *testing.T) {
	entries, err := readWindowsRegistryPath()
	if err != nil {
		t.Fatalf("readWindowsRegistryPath error: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected non-empty live Windows Registry Path entries on Windows")
	}
	for _, entry := range entries {
		if !filepath.IsAbs(entry) {
			t.Fatalf("Registry Path entry %q is not absolute", entry)
		}
		if strings.Contains(entry, "%") {
			t.Fatalf("Registry Path entry %q still contains unexpanded %%VAR%%", entry)
		}
	}
}

func TestWindowsRegistryExpandString(t *testing.T) {
	expanded, err := registry.ExpandString(`%SystemRoot%\System32`)
	if err != nil {
		t.Fatalf("registry.ExpandString error: %v", err)
	}
	if !filepath.IsAbs(expanded) || strings.Contains(expanded, "%") {
		t.Fatalf("expanded = %q, want absolute expanded System32 path", expanded)
	}
}

func TestWindowsRealPATHEXTAndOverrideValidation(t *testing.T) {
	root := t.TempDir()
	regDir := filepath.Join(root, "reg-bin")
	if err := os.MkdirAll(regDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmdFile := filepath.Join(regDir, "win-tool.cmd")
	exeFile := filepath.Join(regDir, "win-tool.exe")
	if err := os.WriteFile(cmdFile, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exeFile, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := NewHarnessResolver(HarnessResolverConfig{
		ReadRegistryPath: func() ([]string, error) {
			return []string{regDir}, nil
		},
	})
	env := []string{
		"Path=" + t.TempDir(),
		"PATHEXT=.EXE;.CMD",
		"USERPROFILE=" + root,
		"APPDATA=" + root,
		"LOCALAPPDATA=" + root,
	}

	res, err := r.Resolve(HarnessOptions{Command: "win-tool", Env: env})
	if err != nil || res.Path != exeFile || res.Source != BinarySourceRegistryPath {
		t.Fatalf("Windows Resolve (.EXE;.CMD) = %+v, %v; want %q", res, err, exeFile)
	}

	if err := r.ValidateOverride(cmdFile); err != nil {
		t.Fatalf("ValidateOverride(%q) = %v, want nil", cmdFile, err)
	}
	notes := filepath.Join(regDir, "notes.txt")
	if err := os.WriteFile(notes, []byte("not executable"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{notes, `win-tool.exe`, `.\win-tool.exe`, `\win-tool.exe`, `C:win-tool.exe`} {
		if err := r.ValidateOverride(bad); !errors.Is(err, ErrMissingOverride) {
			t.Fatalf("ValidateOverride(%q) = %v, want ErrMissingOverride", bad, err)
		}
	}

	childEnv := r.ChildEnv(env, res)
	pathVal, _ := searchPathForOS("windows", childEnv)
	if !strings.HasPrefix(strings.ToLower(pathVal), strings.ToLower(regDir)) {
		t.Fatalf("Windows ChildEnv Path = %q, want prefix %q", pathVal, regDir)
	}
}
