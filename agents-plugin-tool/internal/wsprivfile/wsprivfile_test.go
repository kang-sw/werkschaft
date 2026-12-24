package wsprivfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreateExclusiveCreatesReadWriteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.staged")
	f, err := CreateExclusive(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "fixture" {
		t.Fatalf("read back %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %v, want 0600", perm)
		}
	}
}

func TestCreateExclusiveRefusesExistingPathWithoutTouchingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.staged")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := CreateExclusive(path)
	if err == nil {
		f.Close()
		t.Fatal("CreateExclusive replaced an existing file")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("error = %v, want fs.ErrExist", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatalf("existing file now holds %q", data)
	}
}

func TestCreateExclusiveSecondCallLoses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.staged")
	first, err := CreateExclusive(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if second, err := CreateExclusive(path); err == nil || !errors.Is(err, fs.ErrExist) {
		if second != nil {
			second.Close()
		}
		t.Fatalf("second create = %v, want fs.ErrExist", err)
	}
}

func TestCreateExclusiveMissingParentFails(t *testing.T) {
	f, err := CreateExclusive(filepath.Join(t.TempDir(), "missing", "x"))
	if err == nil {
		f.Close()
		t.Fatal("created a file in a missing directory")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want fs.ErrNotExist", err)
	}
}
