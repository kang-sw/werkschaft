//go:build !windows

package wslockremote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSFTPUploadFileNormalizesRemoteWindowsDriveTarget(t *testing.T) {
	dir := t.TempDir()
	batchOut := filepath.Join(dir, "batch.txt")
	fakeSftp := filepath.Join(dir, "fake-sftp")
	script := "#!/bin/sh\ncat > '" + strings.ReplaceAll(batchOut, "'", "'\\''") + "'\n"
	if err := os.WriteFile(fakeSftp, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	localFile := filepath.Join(dir, "ws-mcp.exe")
	if err := os.WriteFile(localFile, []byte("binary"), 0644); err != nil {
		t.Fatal(err)
	}
	p := SyncPlan{
		SftpProgram: fakeSftp,
		SSHProgram:  "/usr/bin/ssh",
		Profile:     Profile{Host: "host", Port: 2222},
	}
	if err := SFTPUploadFile(context.Background(), p, localFile, `E:\Users\runner\cache\ws-mcp.exe`); err != nil {
		t.Fatalf("SFTPUploadFile failed: %v", err)
	}
	got, err := os.ReadFile(batchOut)
	if err != nil {
		t.Fatal(err)
	}
	wantLine := `put "` + filepath.ToSlash(localFile) + `" "/E:/Users/runner/cache/ws-mcp.exe"` + "\n"
	if string(got) != wantLine {
		t.Fatalf("batch stdin = %q, want %q", string(got), wantLine)
	}
}
