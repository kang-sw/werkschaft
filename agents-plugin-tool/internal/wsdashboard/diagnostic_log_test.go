package wsdashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpawnStderrCapture(t *testing.T) {
	if os.Getenv("WS_STDERR_CHILD") == "1" {
		fmt.Fprintln(os.Stderr, "normal diagnostic")
		if os.Getenv("WS_STDERR_NO_PANIC") == "1" {
			os.Exit(0)
		}
		panic("detached panic diagnostic")
	}
	t.Setenv("WS_STDERR_CHILD", "1")
	dir := t.TempDir()
	cmd, err := startDetachedWithPipes(os.Args[0], []string{"-test.run=^TestSpawnStderrCapture$"}, dir, nil, nil, detachCold)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := cmd.Stderr.(*os.File)
	if !ok {
		t.Fatal("stderr file missing")
	}
	if _, err := f.Stat(); err == nil {
		t.Error("parent stderr handle still open")
	}
	if err := cmd.Wait(); err == nil {
		t.Error("expected panic exit")
	}
	b, err := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"normal diagnostic", "panic: detached panic diagnostic"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q in %s", want, b)
		}
	}
}

func TestSpawnStderrFailureAndRotation(t *testing.T) {
	dir := t.TempDir()
	for _, text := range []string{"first", "second", "third"} {
		f, err := OpenDiagnosticLog(dir, "dashboard.stderr.log")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	b, err := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log.1"))
	if err != nil || string(b) != "second" {
		t.Fatalf("retained=%q err=%v", b, err)
	}
	cmd, err := startDetached("nonexistent-daemon-executable", nil, dir)
	if err == nil {
		t.Fatal("expected start error")
	}
	if f, ok := cmd.Stderr.(*os.File); !ok {
		t.Fatal("missing file")
	} else if _, err := f.Stat(); err == nil {
		t.Fatal("failed start leaked handle")
	}
	// An unavailable diagnostic directory must not mask the spawn error.
	_, err = startDetached("nonexistent-daemon-executable", nil, filepath.Join(dir, "missing"))
	if err == nil {
		t.Fatal("expected start error")
	}
}

func TestSpawnStderrUnavailableStillStarts(t *testing.T) {
	t.Setenv("WS_STDERR_CHILD", "1")
	t.Setenv("WS_STDERR_NO_PANIC", "1")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dashboard.stderr.log"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A directory cannot replace this regular file on Unix or Windows, so
	// rotation cannot turn the unavailable diagnostic path into a writable file.
	if err := os.WriteFile(filepath.Join(dir, "dashboard.stderr.log.1"), []byte("retained"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, err := startDetached(os.Args[0], []string{"-test.run=^TestSpawnStderrCapture$"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Stderr != nil {
		t.Error("unavailable stderr must remain unset")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
