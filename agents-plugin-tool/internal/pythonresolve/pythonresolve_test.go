package pythonresolve

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveCustomLookPathDoesNotScanHost(t *testing.T) {
	var asked []string
	_, _, err := Resolve("darwin", func(key string) string {
		if key == "PATH" {
			return t.TempDir()
		}
		return ""
	}, func(name string) (string, error) {
		asked = append(asked, name)
		return "", os.ErrNotExist
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "no Python >= 3.10 interpreter found") {
		t.Fatalf("Resolve with missing custom lookup = %v, want a clear version error", err)
	}
	if len(asked) != 1 || asked[0] != "python3" {
		t.Fatalf("custom lookup calls = %v, want only python3", asked)
	}
}

func TestProbePythonCachesByFileMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	path := filepath.Join(dir, "python3")
	script := fmt.Sprintf("#!/bin/sh\nn=0\nif [ -f %q ]; then n=$(cat %q); fi\nn=$((n + 1))\nprintf '%%s' \"$n\" > %q\nprintf '3\\n10\\n'\n", counter, counter, counter)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ok, err := probePython(path, nil)
		if err != nil || !ok {
			t.Fatalf("probePython = %v, %v; want cached Python >= 3.10 result", ok, err)
		}
	}
	count, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(count)) != "1" {
		t.Fatalf("probe invocation count = %q, want 1", count)
	}
}

func TestProbePythonTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	path := filepath.Join(t.TempDir(), "python3")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := probePython(path, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("probePython timeout error = %v, want bounded timeout", err)
	}
}
