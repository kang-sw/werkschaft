//go:build !windows

package wslockremote

import (
	"context"
	"errors"
	"os"
	"os/exec"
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

func TestSFTPComputerUseExecParentPreflightHonorsCallerContext(t *testing.T) {
	program, argvFile, _ := writeFakeSFTPClient(t, "", "", 0)
	p := SyncPlan{SftpProgram: program, SSHProgram: "/usr/bin/ssh", Profile: Profile{Host: "host"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SFTPEnsureCallDirParent(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("preflight with canceled ctx = %v, want context.Canceled", err)
	}
	if _, statErr := os.Stat(argvFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("canceled preflight still spawned sftp: %v", statErr)
	}
}

// localSFTPServer returns a client stand-in that ignores the ssh options and
// drives a real local OpenSSH sftp-server (`sftp -D`) rooted at the plan's
// LocalRoot, so the preflight runs against real lstat attributes without SSH.
func localSFTPServer(t *testing.T) string {
	t.Helper()
	client, err := exec.LookPath("sftp")
	if err != nil {
		t.Skip("OpenSSH sftp client not installed")
	}
	server := ""
	for _, c := range []string{"/usr/libexec/sftp-server", "/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server"} {
		if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
			server = c
			break
		}
	}
	if server == "" {
		t.Skip("OpenSSH sftp-server not installed")
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	program := filepath.Join(t.TempDir(), "local-sftp")
	script := "#!/bin/sh\nexec " + q(client) + " -b - -D " + q(server) + "\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program
}

func TestSFTPComputerUseExecParentPreflightLocalServer(t *testing.T) {
	program := localSFTPServer(t)
	plan := func(home string) SyncPlan {
		return SyncPlan{SftpProgram: program, SSHProgram: "/usr/bin/ssh", LocalRoot: home,
			Env: []string{"PATH=/usr/bin:/bin", "HOME=" + home}, Profile: Profile{Host: "host"}}
	}
	refusal := func(t *testing.T, err error, reason SFTPParentRefusal, mode string) {
		t.Helper()
		var pe *SFTPParentError
		if !errors.As(err, &pe) || pe.Reason != reason || pe.Mode != mode {
			t.Fatalf("err = %v, want reason %d mode %q", err, reason, mode)
		}
	}
	t.Run("absent-created-private-then-child-lifecycle", func(t *testing.T) {
		home := t.TempDir()
		if err := SFTPEnsureCallDirParent(context.Background(), plan(home)); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(filepath.Join(home, SFTPCallDirParent))
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("created parent: %v %v", info, err)
		}
		if err := SFTPEnsureCallDirParent(context.Background(), plan(home)); err != nil {
			t.Fatalf("safe existing parent: %v", err)
		}
		if err := SFTPCreateCallDir(context.Background(), plan(home), testCallDir); err != nil {
			t.Fatal(err)
		}
		if err := SFTPRemoveCallDir(context.Background(), plan(home), testCallDir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(testCallDir))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("child not removed: %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		home, target := t.TempDir(), t.TempDir()
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(home, SFTPCallDirParent)); err != nil {
			t.Fatal(err)
		}
		refusal(t, SFTPEnsureCallDirParent(context.Background(), plan(home)), SFTPParentSymlink, "")
		info, err := os.Stat(target)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("symlink target touched: %v %v", info, err)
		}
		if entries, _ := os.ReadDir(target); len(entries) != 0 {
			t.Fatalf("symlink target written: %v", entries)
		}
	})
	t.Run("regular-file", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, SFTPCallDirParent), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		refusal(t, SFTPEnsureCallDirParent(context.Background(), plan(home)), SFTPParentNotDirectory, "")
	})
	for mode, want := range map[os.FileMode]string{0o770: "drwxrwx---", 0o702: "drwx----w-"} {
		t.Run(want, func(t *testing.T) {
			home := t.TempDir()
			parent := filepath.Join(home, SFTPCallDirParent)
			if err := os.Mkdir(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, mode); err != nil {
				t.Fatal(err)
			}
			err := SFTPEnsureCallDirParent(context.Background(), plan(home))
			refusal(t, err, SFTPParentGroupOtherWritable, want)
			if !strings.Contains(err.Error(), "~/"+SFTPCallDirParent) || !strings.Contains(err.Error(), want) {
				t.Fatalf("refusal lacks path or mode: %v", err)
			}
			if info, _ := os.Lstat(parent); info.Mode().Perm() != mode {
				t.Fatalf("existing parent chmod-ed: %v", info.Mode())
			}
		})
	}
}
