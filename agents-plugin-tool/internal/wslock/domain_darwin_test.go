//go:build darwin

package wslock

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestDarwinGateScansIsTwo(t *testing.T) {
	if got := gateScans(); got != 2 {
		t.Fatalf("gateScans() = %d, want 2 on darwin", got)
	}
}

func TestDarwinFSGuardMatrix(t *testing.T) {
	accepted := []struct {
		name  string
		fs    string
		flags uint32
		mount string
		path  string
	}{
		{"apfs-local", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/.ws/locks"},
		{"hfs-local", "hfs", unix.MNT_LOCAL, "/Volumes/Work", "/Volumes/Work/locks"},
	}
	for _, tc := range accepted {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if err := validateDarwinFS(tc.fs, tc.flags, tc.mount, tc.path); err != nil {
				t.Fatalf("rejected %s: %v", tc.name, err)
			}
		})
	}

	rejected := []struct {
		name  string
		fs    string
		flags uint32
		mount string
		path  string
	}{
		{"nfs-remote", "nfs", 0, "/mnt/nfs", "/mnt/nfs/locks"},
		{"nfs-claiming-local", "nfs", unix.MNT_LOCAL, "/mnt/nfs", "/mnt/nfs/locks"},
		{"smbfs", "smbfs", 0, "/Volumes/Share", "/Volumes/Share/locks"},
		{"afpfs", "afpfs", 0, "/Volumes/AFP", "/Volumes/AFP/locks"},
		{"webdav", "webdav", 0, "/Volumes/DAV", "/Volumes/DAV/locks"},
		{"macfuse", "macfuse", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"osxfuse", "osxfuse", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"fusefs", "fusefs", unix.MNT_LOCAL, "/Volumes/Fuse", "/Volumes/Fuse/locks"},
		{"9p", "9p", unix.MNT_LOCAL, "/mnt/9p", "/mnt/9p/locks"},
		{"virtiofs", "virtiofs", unix.MNT_LOCAL, "/mnt/shared", "/mnt/shared/locks"},
		{"exfat", "exfat", unix.MNT_LOCAL, "/Volumes/USB", "/Volumes/USB/locks"},
		{"apfs-without-mnt-local", "apfs", 0, "/Volumes/Net", "/Volumes/Net/locks"},
		{"apfs-cloudstorage", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/Library/CloudStorage/OneDrive-Corp/locks"},
		{"apfs-icloud", "apfs", unix.MNT_LOCAL, "/", "/Users/alice/Library/Mobile Documents/com~apple~CloudDocs/locks"},
	}
	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if err := validateDarwinFS(tc.fs, tc.flags, tc.mount, tc.path); err == nil {
				t.Fatalf("accepted rejected case %s", tc.name)
			}
		})
	}
}

func TestDarwinDescendantWatcherTracksAndJoinsOnClose(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnixEscapeFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_ESCAPE=supervisor")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	// TestUnixEscapeFixture reads the grandchild's lifetime pipe from fd 3.
	childInput, childHold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer childInput.Close()
	defer childHold.Close()
	cmd.ExtraFiles = []*os.File{childInput}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	dd := d.(*darwinDomain)
	s := &supervisor{domain: d, cmd: cmd, input: in, output: bufio.NewReader(out)}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = in.Close()
		_ = cmd.Wait()
		_ = d.Close()
	})
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	s.send(t, "SPAWN")
	line := s.line(t)
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "CHILD" {
		t.Fatal(line)
	}
	childPID, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}

	// Wait for the periodic syscall-only descendant watcher to record the child's raw start time.
	wstestutil.Wait(t, "periodic descendant snapshot records child", func() (bool, string) {
		tracked := dd.trackedCopy()
		start, ok := tracked[childPID]
		return ok && start != 0, fmt.Sprintf("tracked=%v want pid=%d", tracked, childPID)
	})

	if err := d.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	_ = cmd.Wait()
	if err := d.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	select {
	case <-dd.watchDone:
	default:
		t.Fatal("Close returned without joining descendant watcher goroutine")
	}
}
