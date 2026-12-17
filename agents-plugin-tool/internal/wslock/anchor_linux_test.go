//go:build linux

package wslock

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnchorLinuxImageAndStart(t *testing.T) {
	s := anchorTestSpec(t, "/bin/cat")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	s.Stdin = r
	a := newTestAnchor(t, s)
	id := a.Identity()
	image, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", id.PID))
	if err != nil {
		t.Fatal(err)
	}
	// /bin/sh is commonly a symlink to dash or bash.
	want, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	if image != want {
		t.Fatalf("anchor image %s want %s", image, want)
	}
	if err := a.Admit(context.Background(), StartGatePayload{}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "payload image", func() (bool, string) {
		image, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", id.PID))
		return err == nil && strings.HasSuffix(image, "/cat"), fmt.Sprint(image, err)
	})
	st, err := linuxReadProcStat(id.PID)
	if err != nil || st.start != id.Start {
		t.Fatalf("start %v %v want %v", st, err, id)
	}
	w.Close()
	anchorCode(t, a, 0)
}

func TestAnchorLinuxCallerDeath(t *testing.T) {
	if os.Getenv("WSLOCK_ANCHOR_HELPER") == "1" {
		a, _, err := StartAnchor(uuid.NewString(), AnchorSpec{Argv: []string{"/bin/cat"}, Env: []string{"PATH=/bin"}, Stdin: os.Stdin}, StartDomainOptions{})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if os.Getenv("WSLOCK_ANCHOR_ADMIT") == "1" {
			if err := a.Admit(context.Background(), StartGatePayload{}); err != nil {
				os.Exit(2)
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(a.Identity())
		a.Wait()
		os.Exit(0)
	}
	for _, admit := range []string{"0", "1"} {
		t.Run(admit, func(t *testing.T) {
			// Re-exec is a test-only caller-death fixture, never a production anchor.
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(exe, "-test.run=^TestAnchorLinuxCallerDeath$")
			dir := t.TempDir()
			cmd.Env = []string{"WSLOCK_ANCHOR_HELPER=1", "WSLOCK_ANCHOR_ADMIT=" + admit, "HOME=" + dir, "PATH=/bin", "TMPDIR=" + dir}
			inputR, inputW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer inputR.Close()
			defer inputW.Close()
			cmd.Stdin = inputR
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			var id Identity
			if err := json.NewDecoder(out).Decode(&id); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal(err)
			}
			peer, err := OpenDomain(id)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if peer.Probe() != Alive {
				t.Fatal("helper anchor not alive")
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			wstestutil.Wait(t, "caller-death gate killed", func() (bool, string) { live := peer.Probe(); return live == Dead, fmt.Sprint(live) })
		})
	}
}
