//go:build linux || darwin

package wsholdergo

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type ptyDescriptorIdentity struct {
	FD             int
	Dev, Ino, Rdev uint64
}

func TestPTYUnixDescriptorInheritance(t *testing.T) {
	if raw := os.Getenv("PTY_FD_PROBE"); raw != "" {
		var descriptors []ptyDescriptorIdentity
		if err := json.Unmarshal([]byte(raw), &descriptors); err != nil {
			t.Fatal(err)
		}
		for _, d := range descriptors {
			var stat unix.Stat_t
			err := unix.Fstat(d.FD, &stat)
			if errors.Is(err, unix.EBADF) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			// The Go runtime may reuse the descriptor number after exec. Only
			// the same device/inode identifies an inherited parent PTY handle.
			if uint64(stat.Dev) == d.Dev && uint64(stat.Ino) == d.Ino && uint64(stat.Rdev) == d.Rdev {
				t.Fatalf("subprocess inherited parent PTY master descriptor %d", d.FD)
			}
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for worker := 0; worker < 4; worker++ {
		t.Run(fmt.Sprint(worker), func(t *testing.T) {
			t.Parallel()
			for cycle := 0; cycle < 4; cycle++ {
				func() {
					proc, err := startPTY(nativeContext(t), ptySpec(t, "fd-fixture", "terminal", "emit"))
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						proc.SignalTree("KILL")
						proc.Wait()
						if err := proc.Close(); err != nil {
							t.Error(err)
						}
					}()
					p := proc.(*unixPTY)
					var descriptors []ptyDescriptorIdentity
					for _, file := range []*os.File{p.in, p.out} {
						raw, err := file.SyscallConn()
						if err != nil {
							t.Fatal(err)
						}
						var inspectErr error
						if err = raw.Control(func(fd uintptr) {
							flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
							if err != nil || flags&unix.FD_CLOEXEC == 0 {
								inspectErr = fmt.Errorf("PTY fd %d lacks close-on-exec: flags=%d error=%v", fd, flags, err)
								return
							}
							var stat unix.Stat_t
							inspectErr = unix.Fstat(int(fd), &stat)
							descriptors = append(descriptors, ptyDescriptorIdentity{int(fd), uint64(stat.Dev), uint64(stat.Ino), uint64(stat.Rdev)})
						}); err != nil || inspectErr != nil {
							t.Fatalf("inspect PTY descriptor: %v %v", err, inspectErr)
						}
					}
					encoded, err := json.Marshal(descriptors)
					if err != nil {
						t.Fatal(err)
					}
					probe := exec.CommandContext(integrationContext(t), exe, "-test.run=^TestPTYUnixDescriptorInheritance$")
					probe.Env = append(os.Environ(), "PTY_FD_PROBE="+string(encoded))
					if out, err := probe.CombinedOutput(); err != nil {
						t.Fatalf("concurrent exec descriptor probe: %v\n%s", err, out)
					}
					// Keep the real master's final output contract while checking
					// inheritance; the fixture emits well below the PTY buffer cap.
					out, _ := io.ReadAll(proc.Stdout())
					if !strings.Contains(string(out), "final-without-newline") {
						t.Fatalf("PTY final output=%q", out)
					}
				}()
			}
		})
	}
}
