package wsext

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/pythonresolve"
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
	t.Setenv(PythonEnv, "")
	t.Setenv("PATH", oldDir+string(os.PathListSeparator)+newDir)

	probe, probed := shimVersionProbe(t, oldDir, newDir)
	got, prefix, err := resolvePython(runtime.GOOS, os.Getenv, nil, probe)
	if err != nil {
		t.Fatalf("resolvePython: %v", err)
	}
	want := filepath.Join(newDir, "python3")
	if got != want || len(prefix) != 0 {
		t.Fatalf("resolvePython = %q %v, want the Python 3.10 shim %q", got, prefix, want)
	}
	wantProbed := []string{filepath.Join(oldDir, "python3"), want}
	if !slices.Equal(*probed, wantProbed) {
		t.Fatalf("probed candidates = %v, want %v", *probed, wantProbed)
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
	t.Setenv(PythonEnv, "")
	t.Setenv("PATH", oldDir+string(os.PathListSeparator)+newDir)

	probe, probed := shimVersionProbe(t, oldDir, newDir)
	got, prefix, err := (launchEnvOptions{
		goos:        runtime.GOOS,
		getenv:      os.Getenv,
		pythonProbe: probe,
	}).resolvePython()
	if err != nil {
		t.Fatalf("launchEnvOptions.resolvePython: %v", err)
	}
	want := filepath.Join(newDir, "python3")
	if got != want || len(prefix) != 0 {
		t.Fatalf("launchEnvOptions.resolvePython = %q %v, want %q", got, prefix, want)
	}
	wantProbed := []string{filepath.Join(oldDir, "python3"), want}
	if !slices.Equal(*probed, wantProbed) {
		t.Fatalf("probed candidates = %v, want %v", *probed, wantProbed)
	}
}

func shimVersionProbe(t *testing.T, allowedDirs ...string) (pythonresolve.Probe, *[]string) {
	t.Helper()
	allowed := make(map[string]bool, len(allowedDirs))
	for _, dir := range allowedDirs {
		allowed[filepath.Clean(dir)] = true
	}
	var probed []string
	return func(candPath string, _ []string) (bool, error) {
		probed = append(probed, candPath)
		if !allowed[filepath.Dir(filepath.Clean(candPath))] {
			t.Errorf("probed unexpected candidate outside test temp dirs: %q", candPath)
			return false, fmt.Errorf("unexpected candidate %q", candPath)
		}
		raw, err := os.ReadFile(candPath)
		if err != nil {
			return false, err
		}
		const marker = "printf '"
		idx := strings.Index(string(raw), marker)
		if idx < 0 {
			return false, fmt.Errorf("shim %q missing version declaration", candPath)
		}
		rest := string(raw)[idx+len(marker):]
		end := strings.IndexByte(rest, '\'')
		if end < 0 {
			return false, fmt.Errorf("shim %q has unterminated version declaration", candPath)
		}
		fields := strings.Fields(rest[:end])
		if len(fields) < 2 {
			return false, fmt.Errorf("shim %q declared incomplete version %q", candPath, rest[:end])
		}
		major, err := strconv.Atoi(fields[0])
		if err != nil {
			return false, fmt.Errorf("shim %q invalid major version %q: %w", candPath, fields[0], err)
		}
		minor, err := strconv.Atoi(fields[1])
		if err != nil {
			return false, fmt.Errorf("shim %q invalid minor version %q: %w", candPath, fields[1], err)
		}
		return major > 3 || (major == 3 && minor >= 10), nil
	}, &probed
}

func writePythonShim(t *testing.T, path, version string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '"+version+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}
