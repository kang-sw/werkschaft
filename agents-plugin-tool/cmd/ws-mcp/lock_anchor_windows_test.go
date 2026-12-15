package main

import (
	"context"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lockTestAnchorImage(pid int) (string, error) {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		return "", e
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	e = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	return windows.UTF16ToString(buf[:n]), e
}
func lockTestAnchorBase() string { return "cmd.exe" }

func lockTestAnchorCommand() []string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		panic(err)
	}
	return []string{dir + `\cmd.exe`, "/d", "/c", "echo anchor-payload"}
}

func TestLockAnchorInvalidExecutable126(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "bad.exe")
	if err := os.WriteFile(bad, []byte("not a PE executable"), 0700); err != nil {
		t.Fatal(err)
	}
	diagnostic := newControllerCapture()
	domain := uuid.NewString()
	code := runLockControllerCore(context.Background(), isolatedLockOptions(t, lockControllerOptions{
		Domain: domain, Lane: "default", LockRoot: root, ProfileFile: filepath.Join(root, "absent"),
		Env: []string{}, Cwd: root, Payload: []string{bad}, Stdout: io.Discard, Stderr: diagnostic,
	}), nil, lockControllerHooks{})
	if code != 126 || !strings.HasSuffix(diagnostic.String(), wslock.FormatResult(domain, wslock.OutcomeFail, 126, nil)) {
		t.Fatalf("code=%d stderr=%s", code, diagnostic.String())
	}
	if strings.Count(diagnostic.String(), "start suspended payload") != 1 {
		t.Fatalf("stderr=%s", diagnostic.String())
	}
}
