package wsext

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolvePythonExplicitOverrideWins(t *testing.T) {
	const override = "/custom/python3.12"
	got, prefix, err := ResolvePython(runtime.GOOS, func(key string) string {
		if key == PythonEnv {
			return override
		}
		return ""
	}, func(string) (string, error) {
		t.Fatal("PATH lookup should not run for an explicit override")
		return "", nil
	})
	if err != nil || got != override || len(prefix) != 0 {
		t.Fatalf("ResolvePython override = %q %v %v, want %q", got, prefix, err, override)
	}
}

func TestResolvePythonSkipsOlderPathCandidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	oldDir := t.TempDir()
	newDir := t.TempDir()
	writePythonShim(t, filepath.Join(oldDir, "python3"), "3\n9\n")
	writePythonShim(t, filepath.Join(newDir, "python3"), "3\n10\n")
	path := oldDir + string(os.PathListSeparator) + newDir
	t.Setenv("PATH", path)

	got, prefix, err := ResolvePython(runtime.GOOS, os.Getenv, nil)
	if err != nil {
		t.Fatalf("ResolvePython: %v", err)
	}
	if got != filepath.Join(newDir, "python3") || len(prefix) != 0 {
		t.Fatalf("ResolvePython = %q %v, want the Python 3.10 shim %q", got, prefix, filepath.Join(newDir, "python3"))
	}
}

func TestLaunchEnvOptionsUsesDefaultPathScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	oldDir := t.TempDir()
	newDir := t.TempDir()
	writePythonShim(t, filepath.Join(oldDir, "python3"), "3\n9\n")
	writePythonShim(t, filepath.Join(newDir, "python3"), "3\n10\n")
	t.Setenv("PATH", oldDir+string(os.PathListSeparator)+newDir)

	got, prefix, err := (launchEnvOptions{goos: runtime.GOOS, getenv: os.Getenv}).resolvePython()
	if err != nil {
		t.Fatalf("launchEnvOptions.resolvePython: %v", err)
	}
	if got != filepath.Join(newDir, "python3") || len(prefix) != 0 {
		t.Fatalf("launchEnvOptions.resolvePython = %q %v, want %q", got, prefix, filepath.Join(newDir, "python3"))
	}
}

func writePythonShim(t *testing.T, path, version string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '"+version+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}
