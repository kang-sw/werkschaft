//go:build darwin || linux

package wslock

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func anchorTestSpec(t *testing.T, argv ...string) AnchorSpec {
	t.Helper()
	dir := t.TempDir()
	// No inherited credentials, provider configuration or host HOME.
	return AnchorSpec{Argv: argv, Dir: dir, Env: []string{"PATH=/bin:/usr/bin", "HOME=" + dir, "TMPDIR=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_DATA_HOME=" + dir, "XDG_CACHE_HOME=" + dir}}
}
func newTestAnchor(t *testing.T, s AnchorSpec) Anchor {
	t.Helper()
	a, _, err := StartAnchor(uuid.NewString(), s, StartDomainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 5*time.Second))
		defer cancel()
		_ = a.Fence(ctx)
		_ = a.Close()
	})
	return a
}
func anchorCode(t *testing.T, a Anchor, want int) {
	t.Helper()
	code, ok := AnchorExitCode(a.Wait())
	if !ok || code != want {
		t.Fatalf("exit=%d,%v want %d", code, ok, want)
	}
}
func TestAnchorAbort(t *testing.T) {
	s := anchorTestSpec(t, "/bin/sh", "-c", "echo ran > marker")
	a := newTestAnchor(t, s)
	if _, err := os.Stat(filepath.Join(s.Dir, "marker")); !os.IsNotExist(err) {
		t.Fatalf("payload ran before Admit: %v", err)
	}
	if a.Probe() != Alive {
		t.Fatal("queued anchor not alive")
	}
	if err := a.Abort(); err != nil {
		t.Fatal(err)
	}
	if err := a.Abort(); err != nil {
		t.Fatal(err)
	}
	anchorCode(t, a, 125)
	if a.Probe() != Dead {
		t.Fatal("aborted anchor not dead")
	}
	if err := a.Admit(StartGatePayload{}); err == nil {
		t.Fatal("admitted after abort")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "marker")); !os.IsNotExist(err) {
		t.Fatalf("aborted payload ran: %v", err)
	}
}
func TestAnchorLookupFailure(t *testing.T) {
	const name = "wslock-anchor-does-not-exist"
	_, want := exec.LookPath(name)
	s := anchorTestSpec(t, name)
	f, err := os.Create(filepath.Join(s.Dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.Stderr = f
	a := newTestAnchor(t, s)
	got := a.Admit(StartGatePayload{})
	if got == nil || got.Error() != want.Error() {
		t.Fatalf("lookup %v want %v", got, want)
	}
	anchorCode(t, a, 127)
	data, err := os.ReadFile(f.Name())
	if err != nil || string(data) != want.Error()+"\n" {
		t.Fatalf("stderr %q %v", data, err)
	}
}
func TestAnchorEnvironmentDirArgvStdio(t *testing.T) {
	s := anchorTestSpec(t, "capture")
	bin := filepath.Join(s.Dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bin, "capture")
	script := "#!/bin/sh\nprintf '%s\n' \"$0\" \"$HOME\" \"$VALUE\" \"$PWD\"\nIFS= read -r input\nprintf '%s\n' \"$input\" >&2\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(s.Dir, "input")
	if err := os.WriteFile(input, []byte("stdin-data\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	s.Stdin, err = os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stdin.Close()
	s.Stdout, err = os.Create(filepath.Join(s.Dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stdout.Close()
	s.Stderr, err = os.Create(filepath.Join(s.Dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stderr.Close()
	a := newTestAnchor(t, s)
	if st, err := s.Stdout.Stat(); err != nil || st.Size() != 0 {
		t.Fatal("output before admission", err)
	}
	if err := a.Admit(StartGatePayload{Env: map[string]string{"PATH": bin, "VALUE": "literal $() `text` = ; quote'", "line": "caller-line"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Abort(); err != nil {
		t.Fatal(err)
	}
	anchorCode(t, a, 0)
	out, _ := os.ReadFile(s.Stdout.Name())
	want := strings.Join([]string{path, s.Dir, "literal $() `text` = ; quote'", s.Dir, ""}, "\n")
	if string(out) != want {
		t.Fatalf("stdout %q want %q", out, want)
	}
	data, _ := os.ReadFile(s.Stderr.Name())
	if string(data) != "stdin-data\n" {
		t.Fatalf("stderr %q", data)
	}
}
func TestAnchorPeerFence(t *testing.T) {
	for _, admitted := range []bool{false, true} {
		t.Run(strconv.FormatBool(admitted), func(t *testing.T) {
			s := anchorTestSpec(t, "/bin/sh", "-c", "echo ready > ready; exec /bin/cat")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			s.Stdin = r
			a := newTestAnchor(t, s)
			if admitted {
				if err := a.Admit(StartGatePayload{}); err != nil {
					t.Fatal(err)
				}
				wstestutil.Wait(t, "payload entered", func() (bool, string) {
					_, err := os.Stat(filepath.Join(s.Dir, "ready"))
					return err == nil, fmt.Sprint(err)
				})
			}
			peer, err := OpenDomain(a.Identity())
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if peer.Probe() != Alive {
				t.Fatal("peer not alive")
			}
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 5*time.Second))
			defer cancel()
			if err := peer.Fence(ctx); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "fenced job empty", func() (bool, string) { empty, err := peer.Empty(); return empty && err == nil, fmt.Sprint(empty, err) })
			a.Wait()
		})
	}
}
func TestAnchorSignalNiceIdentity(t *testing.T) {
	s := anchorTestSpec(t, "/bin/sh", "-c", "echo $$ > pid; exec /bin/cat")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	s.Stdin = r
	a := newTestAnchor(t, s)
	identity := a.Identity()
	nice := 19
	if err := a.Admit(StartGatePayload{Nice: &nice}); err != nil {
		t.Fatal(err)
	}
	var pid int
	wstestutil.Wait(t, "exec identity", func() (bool, string) {
		data, err := os.ReadFile(filepath.Join(s.Dir, "pid"))
		if err != nil {
			return false, err.Error()
		}
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 0, string(data)
	})
	if pid != identity.PID || a.Identity() != identity {
		t.Fatal("identity changed", pid, identity, a.Identity())
	}
	got, err := anchorProcessNice(pid)
	if err != nil || got != 19 {
		t.Fatalf("nice=%d %v", got, err)
	}
	if err := unix.Kill(pid, unix.SIGTERM); err != nil {
		t.Fatal(err)
	}
	anchorCode(t, a, 143)
}
func TestAnchorResolver(t *testing.T) {
	s := anchorTestSpec(t, "unused")
	file := filepath.Join(s.Dir, "tool")
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := resolveAnchorPath("tool", s.Dir, []string{"PATH=."})
	if p != "tool" || !errors.Is(err, exec.ErrDot) {
		t.Fatalf("%q %v", p, err)
	}
	p, err = resolveAnchorPath("./tool", s.Dir, nil)
	if p != "./tool" || err != nil {
		t.Fatalf("%q %v", p, err)
	}
	for _, pair := range [][2]string{{"BAD-KEY", "x"}, {"OK", "bad\nvalue"}, {"OK", "bad\x00value"}} {
		a := newTestAnchor(t, anchorTestSpec(t, "/bin/true"))
		if err := a.Admit(StartGatePayload{Env: map[string]string{pair[0]: pair[1]}}); err == nil {
			t.Fatal("invalid env accepted")
		}
		anchorCode(t, a, 125)
	}
}

func TestAnchorShellVariables(t *testing.T) {
	s := anchorTestSpec(t, "/bin/sh", "-c", `printf '%s\n' "$line" "$path" "${VALUE-unset}" "$value"`)
	s.Env = append(s.Env, "VALUE=base")
	f, err := os.Create(filepath.Join(s.Dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.Stdout = f
	a := newTestAnchor(t, s)
	if err := a.Admit(StartGatePayload{Env: map[string]string{"line": "caller line", "path": "caller path", "value": "overlay"}}); err != nil {
		t.Fatal(err)
	}
	anchorCode(t, a, 0)
	data, err := os.ReadFile(f.Name())
	if err != nil || string(data) != "caller line\ncaller path\nunset\noverlay\n" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestAnchorExecutableFormat(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"text", "exit 0\n", 126}, {"empty", "", 126}, {"shebang", "#!/bin/sh\nexit 7\n", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.code == 126 && anchorBinfmtRegistered() {
				t.Skip("registered binfmt handlers own unknown formats")
			}
			s := anchorTestSpec(t, "unused")
			path := filepath.Join(s.Dir, "payload")
			if err := os.WriteFile(path, []byte(tc.body), 0700); err != nil {
				t.Fatal(err)
			}
			s.Argv = []string{path}
			stderr, err := os.Create(filepath.Join(s.Dir, "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			defer stderr.Close()
			s.Stderr = stderr
			a := newTestAnchor(t, s)
			err = a.Admit(StartGatePayload{})
			var start *PayloadStartError
			if tc.code == 126 && !errors.As(err, &start) {
				t.Fatalf("Admit=%v", err)
			}
			if tc.code != 126 && err != nil {
				t.Fatal(err)
			}
			anchorCode(t, a, tc.code)
			data, err := os.ReadFile(stderr.Name())
			if err != nil {
				t.Fatal(err)
			}
			if tc.code == 126 && (strings.Count(string(data), "exec format error") != 1) {
				t.Fatalf("stderr=%q", data)
			}
		})
	}
	t.Run("native", func(t *testing.T) {
		s := anchorTestSpec(t, "/bin/sh", "-c", "exit 0")
		a := newTestAnchor(t, s)
		if err := a.Admit(StartGatePayload{}); err != nil {
			t.Fatal(err)
		}
		anchorCode(t, a, 0)
	})
	// An unreadable header defers to the kernel: execute-only binaries run.
	t.Run("execute-only", func(t *testing.T) {
		truePath, err := exec.LookPath("true")
		if err != nil {
			t.Skip("no true(1) binary")
		}
		data, err := os.ReadFile(truePath)
		if err != nil {
			t.Fatal(err)
		}
		s := anchorTestSpec(t, "unused")
		path := filepath.Join(s.Dir, "payload")
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0111); err != nil {
			t.Fatal(err)
		}
		s.Argv = []string{path}
		a := newTestAnchor(t, s)
		if err := a.Admit(StartGatePayload{}); err != nil {
			t.Fatal(err)
		}
		anchorCode(t, a, 0)
	})
}
