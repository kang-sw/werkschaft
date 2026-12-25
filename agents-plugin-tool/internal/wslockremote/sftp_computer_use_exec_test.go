//go:build !windows

package wslockremote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeFakeSFTPClient installs a shell stand-in for OpenSSH sftp that records
// argv and the batch on stdin, prints stdout, writes stderr, and exits code.
func writeFakeSFTPClient(t *testing.T, stdout, stderr string, code int) (program, argvFile, batchFile string) {
	t.Helper()
	dir := t.TempDir()
	argvFile = filepath.Join(dir, "argv.txt")
	batchFile = filepath.Join(dir, "batch.txt")
	outFile := filepath.Join(dir, "stdout.txt")
	errFile := filepath.Join(dir, "stderr.txt")
	if err := os.WriteFile(outFile, []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(errFile, []byte(stderr), 0o600); err != nil {
		t.Fatal(err)
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + q(argvFile) + "\n" +
		"cat > " + q(batchFile) + "\n" +
		"cat " + q(outFile) + "\n" +
		"cat " + q(errFile) + " >&2\n" +
		"exit " + strconv.Itoa(code) + "\n"
	program = filepath.Join(dir, "fake-sftp")
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, argvFile, batchFile
}

func TestSFTPComputerUseExecPassesBatchOnStdinOnly(t *testing.T) {
	program, argvFile, batchFile := writeFakeSFTPClient(t, "", "", 0)
	p := SyncPlan{
		SftpProgram: program,
		SSHProgram:  "/usr/bin/ssh",
		Profile:     Profile{Host: "host", Port: 2222, User: "runner", IdentityFile: "/keys/id"},
	}
	if err := SFTPCreateCallDir(context.Background(), p, testCallDir); err != nil {
		t.Fatalf("SFTPCreateCallDir: %v", err)
	}
	argv, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(argv), "\n"), "\n")
	if len(args) < 4 || args[0] != "-b" || args[1] != "-" || args[len(args)-2] != "--" || args[len(args)-1] != "host" {
		t.Fatalf("argv = %q, want -b - ... -- host", args)
	}
	if strings.Contains(string(argv), SFTPCallDirParent) {
		t.Fatalf("remote path leaked onto argv: %q", args)
	}
	batch, err := os.ReadFile(batchFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(batch), `mkdir ".ws-computer-use/`+testCallID+`"`) {
		t.Fatalf("batch = %q", batch)
	}
}

func TestSFTPComputerUseExecDownloadAndFailureRedaction(t *testing.T) {
	listing := lsLine("-rw-r--r--", 4, testCallDir+"/seq.txt")
	program, _, _ := writeFakeSFTPClient(t, listing, "", 0)
	p := SyncPlan{SftpProgram: program, SSHProgram: "/usr/bin/ssh", Profile: Profile{Host: "host"}}
	if err := SFTPDownloadCaptures(context.Background(), p, testCallDir, t.TempDir()); err != nil {
		t.Fatalf("no-PNG download: %v", err)
	}

	program, _, _ = writeFakeSFTPClient(t, "", "Load key \"/keys/id_runner\": invalid format\nrunner@host: Permission denied\n", 255)
	p = SyncPlan{
		SftpProgram: program,
		SSHProgram:  "/usr/bin/ssh",
		Env:         []string{"PATH=/usr/bin:/bin", "WS_SECRET_TOKEN=hunter2"},
		Profile:     Profile{Host: "host", User: "runner", IdentityFile: "/keys/id_runner"},
	}
	err := SFTPRemoveCallDir(context.Background(), p, testCallDir)
	if err == nil {
		t.Fatal("exit 255 not reported")
	}
	msg := err.Error()
	for _, leak := range []string{"id_runner", "runner@", "hunter2", "WS_SECRET_TOKEN", "-i"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("error leaks %q: %s", leak, msg)
		}
	}
	if !strings.Contains(msg, "exit status 255") || !strings.Contains(msg, "Permission denied") {
		t.Fatalf("error lacks exit status or diagnostic: %s", msg)
	}
}

func TestSFTPComputerUseExecHonorsCallerContext(t *testing.T) {
	program, argvFile, _ := writeFakeSFTPClient(t, "", "", 0)
	p := SyncPlan{SftpProgram: program, SSHProgram: "/usr/bin/ssh", Profile: Profile{Host: "host"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := SFTPSweepCallDirs(ctx, p, time.Unix(1735000000, 0))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("sweep with canceled ctx = %v, want context.Canceled", err)
	}
	if _, statErr := os.Stat(argvFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("canceled sweep still spawned sftp: %v", statErr)
	}
}
