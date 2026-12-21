package execjob

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestThinSSHPayloadNotice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile string
		mode    string
		argv    []string
		command string
		want    bool
	}{
		// Direct exe form.
		{name: "argv ssh", argv: []string{"ssh", "host"}, want: true},
		{name: "argv ssh.exe", argv: []string{"ssh.exe", "host"}, want: true},
		{name: "argv windows ssh.exe path", argv: []string{`C:\Windows\System32\OpenSSH\ssh.exe`, "host"}, want: true},
		{name: "argv posix ssh path", argv: []string{"/usr/bin/ssh", "host"}, want: true},
		{name: "argv sshd", argv: []string{"sshd", "host"}},
		{name: "argv myssh", argv: []string{"myssh", "host"}},
		{name: "argv no payload"},

		// Shell form: plain ssh first command.
		{name: "cmd ssh", command: "ssh host 'cmd'", want: true},
		{name: "cmd ssh heredoc", command: "ssh host 'bash -se' <<'REMOTE'\necho a && echo b; echo c || echo d\nREMOTE", want: true},
		{name: "cmd ssh heredoc dash terminator", command: "ssh host 'bash -se' <<-REMOTE\necho hi\n\tREMOTE", want: true},
		{name: "cmd ssh heredoc trailing comment", command: "ssh host 'bash -se' <<'REMOTE'\necho hi\nREMOTE\n# done", want: true},
		{name: "cmd ssh multiline quoted", command: "ssh host 'echo a\necho b'", want: true},
		{name: "cmd ssh trailing comment line", command: "ssh host true\n# note", want: true},
		{name: "cmd ssh env prefix", command: "FOO=1 ssh -o ServerAliveInterval=30 host", want: true},
		{name: "cmd ssh exec prefix", command: "exec ssh host", want: true},
		{name: "cmd ssh command prefix", command: "command ssh host", want: true},
		{name: "cmd ssh after comment", command: "# wait for deploy\n\nssh host", want: true},
		{name: "cmd ssh quoted separator", command: "ssh host 'echo a; echo b'", want: true},
		{name: "cmd ssh trailing comment", command: "ssh host # not a; chain", want: true},

		// Shell form: substrings and compound chains never match.
		{name: "cmd git sshCommand", command: "git -c core.sshCommand=ssh fetch"},
		{name: "cmd make SSH", command: "make SSH=ssh all"},
		{name: "cmd comment only", command: "# ssh host"},
		{name: "cmd echo ssh", command: "echo ssh host"},
		{name: "cmd local build then ssh substring", command: "go test ./... && echo ssh"},
		{name: "cmd ssh then and chain", command: "ssh host true && echo done"},
		{name: "cmd ssh then or chain", command: "ssh host true || echo done"},
		{name: "cmd ssh then semicolon chain", command: "ssh host true; echo done"},
		{name: "cmd local then ssh chain", command: "echo start; ssh host true"},
		{name: "cmd ssh then local line", command: "ssh host true\ngo test ./..."},
		{name: "cmd ssh heredoc then local line", command: "ssh host 'bash -se' <<'REMOTE'\necho a && echo b\nREMOTE\ngo test ./..."},

		// Gates: remote profiles and hold mode never fire.
		{name: "remote profile argv", profile: "builder", argv: []string{"ssh", "host"}},
		{name: "remote profile cmd", profile: "builder", command: "ssh host"},
		{name: "hold mode argv", mode: "hold", argv: []string{"ssh", "host"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := thinSSHPayloadNotice(tc.profile, tc.mode, tc.argv, tc.command)
			if tc.want && got != thinSSHLockNotice {
				t.Fatalf("thinSSHPayloadNotice(%q, %q, %q, %q) = %q, want the thin-ssh notice", tc.profile, tc.mode, tc.argv, tc.command, got)
			}
			if !tc.want && got != "" {
				t.Fatalf("thinSSHPayloadNotice(%q, %q, %q, %q) = %q, want no notice", tc.profile, tc.mode, tc.argv, tc.command, got)
			}
		})
	}
}

func TestThinSSHLockNoticeText(t *testing.T) {
	want := "wslock: local exec.locked invoked with a plain ssh client; holding a local lock slot while waiting on remote-only work blocks local builds and tests without protecting the remote host. Use exec.shell or exec.run (or detach remotely) for thin SSH waits, or pass a configured profile in exec.lock_profiles for managed remote offload."
	if thinSSHLockNotice != want {
		t.Fatalf("thinSSHLockNotice = %q, want %q", thinSSHLockNotice, want)
	}
}

func thinSSHFixture(t *testing.T) *hostedFixture {
	t.Helper()
	fx := newHostedFixture(t, time.Hour)
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
	return fx
}

// TestHostedLocalThinSSHLockNotice: a local exec.locked launch with a plain
// ssh payload still runs, but its view and stored row carry the thin-ssh
// lock_notice advisory; a remote-profile launch stays silent.
func TestHostedLocalThinSSHLockNotice(t *testing.T) {
	t.Run("shell ssh fires and does not block", func(t *testing.T) {
		fx := thinSSHFixture(t)
		defer fx.h.Close()
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		command := "ssh host 'true'"
		v, err := fx.launch(context.Background(), nil, HostedLaunch{
			Tool: "exec.locked", Argv: []string{binary, "-c", command}, Command: command,
			Environ: os.Environ(), Async: true, Lock: &LockSpec{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if v.LockNotice != thinSSHLockNotice {
			t.Fatalf("LockNotice = %q, want %q", v.LockNotice, thinSSHLockNotice)
		}
		if spawn := fx.holders.spawnOf(v.HolderID); len(spawn.Argv) == 0 {
			t.Fatal("job was not spawned: the advisory must not block execution")
		}
		if row, ok := fx.store.row(v.ID); !ok || row.LockNotice != thinSSHLockNotice {
			t.Fatalf("stored row = %+v (ok=%v)", row, ok)
		}
		fx.holders.exit(v.HolderID, 0)
	})

	t.Run("argv ssh fires when ssh resolves", func(t *testing.T) {
		ssh, err := exec.LookPath("ssh")
		if err != nil {
			t.Skipf("ssh not resolved on this host: %v", err)
		}
		fx := thinSSHFixture(t)
		defer fx.h.Close()
		v, err := fx.launch(context.Background(), nil, HostedLaunch{
			Tool: "exec.locked", Argv: []string{ssh, "host", "true"},
			Environ: os.Environ(), Async: true, Lock: &LockSpec{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(v.LockNotice, thinSSHLockNotice) {
			t.Fatalf("LockNotice = %q, want it to contain %q", v.LockNotice, thinSSHLockNotice)
		}
		fx.holders.exit(v.HolderID, 0)
	})

	t.Run("remote profile stays silent", func(t *testing.T) {
		fx := thinSSHFixture(t)
		defer fx.h.Close()
		req := HostedLaunch{
			Tool: "exec.locked", Argv: []string{"ssh", "host", "true"},
			Environ: os.Environ(), Async: true,
			Lock: &LockSpec{Lane: "heavy", Profile: "builder"},
		}
		req.ApproveModel = func(_ context.Context, _ HostedCall, _ bool) (bool, error) { return true, nil }
		req.BindJob = func(string) error { return nil }
		v, err := fx.launch(context.Background(), nil, req)
		if err != nil {
			t.Fatal(err)
		}
		// A remote run with no sync selection carries its own unrelated
		// sync notice; the thin-ssh advisory must simply be absent.
		if strings.Contains(v.LockNotice, thinSSHLockNotice) {
			t.Fatalf("LockNotice = %q, want no thin-ssh advisory for a remote profile", v.LockNotice)
		}
		if row, ok := fx.store.row(v.ID); !ok || strings.Contains(row.LockNotice, thinSSHLockNotice) {
			t.Fatalf("stored row = %+v (ok=%v)", row, ok)
		}
		fx.holders.exit(v.HolderID, 0)
	})
}
