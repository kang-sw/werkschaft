package wscomputeruse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var remoteDirPattern = regexp.MustCompile(`^\.ws-computer-use/[1-9][0-9]*-[0-9a-f]{32}$`)

// fixedDeadlineCtx reports a deadline without arming any timer; only budget
// arithmetic reads it.
type fixedDeadlineCtx struct {
	context.Context
	at time.Time
}

func (c fixedDeadlineCtx) Deadline() (time.Time, bool) { return c.at, true }

func mkdirOp(t *testing.T, ops []string) string {
	t.Helper()
	for _, op := range ops {
		if dir, ok := strings.CutPrefix(op, "mkdir "); ok {
			if !remoteDirPattern.MatchString(dir) {
				t.Fatalf("remote dir %q violates the generated grammar", dir)
			}
			return dir
		}
	}
	t.Fatalf("no mkdir in %q", ops)
	return ""
}

func assertRemoved(t *testing.T, f *fakeRemote, ops []string, dir string) {
	t.Helper()
	if len(ops) == 0 || ops[len(ops)-1] != "rm "+dir {
		t.Fatalf("remote dir not removed last: %q", ops)
	}
	if _, err := os.Stat(f.local(dir)); !errors.Is(err, os.ErrNotExist) && !f.failRemove && !f.failCreate {
		t.Fatalf("remote dir still exists: %v", err)
	}
}

func TestRemoteFixedTokenCommandLineSeqUploadAndCaptures(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	lines := []string{`type[a;b & c | "q" %PATH% $HOME ' ` + "`id`" + `]`, "captures"}
	r := remoteRequest(t, append([]string{"-k", "local", "-q", "--delay", "1.5s", "--jsonl", "-k"}, lines...)...)
	r.Args = append(r.Args, "--timeout", "20s")
	res, err := m.Run(context.Background(), r)
	if err != nil {
		t.Fatalf("%s %v", res.Text, err)
	}
	ops := f.opList()
	dir := mkdirOp(t, ops)
	seq := dir + "/seq.txt"
	if want := []string{"parent", "mkdir " + dir, "put " + seq, "get " + dir, "rm " + dir}; !reflect.DeepEqual(ops, want) {
		t.Fatalf("ops = %q, want %q", ops, want)
	}
	assertRemoved(t, f, ops, dir)
	if got := f.uploads[seq]; got != strings.Join(lines, "\n")+"\n" {
		t.Fatalf("seq.txt = %q", got)
	}
	kinds := drainKinds(h)
	if kinds["ssh-version"] != 1 || kinds["ssh"] != 1 || kinds["version"] != 0 || kinds["run"] != 0 || kinds["qinfo"] != 0 {
		t.Fatalf("events = %v (local gotto-hando must never be resolved or run)", kinds)
	}
	if len(res.Images) != 4 || res.Images[0].Data[8] != 2 || res.Images[3].Data[8] != 5 {
		t.Fatalf("last-four remote images: %d", len(res.Images))
	}
	if !strings.HasSuffix(res.Text, "[exit 0]") || strings.Contains(res.Text, "id_secret") {
		t.Fatal(res.Text)
	}
}

func TestRemoteSSHArgvIsFixedTokensWithCappedKeepalive(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	m.now = newFakeClock(time.Now()).Now // queue time would otherwise shave the timeout
	r := remoteRequest(t, "local", "--cap-on-error", "--delay", "250", "type[x & calc | %PATH%]", "--timeout", "20s")
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	h.next("ssh-version")
	ev := h.next("ssh")
	opts, words := remoteWords(t, ev.Args)
	wantOpts := []string{"-T", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3", "-i", "/keys/id_secret", "-l", "runner"}
	if !reflect.DeepEqual(opts, wantOpts) || ev.Args[len(opts)+1] != "host-a" {
		t.Fatalf("ssh options = %q", ev.Args)
	}
	dir := mkdirOp(t, f.opList())
	want := []string{"gotto-hando", "local", "--cap-on-error", "--delay", "250ms", "-f", dir + "/seq.txt", "--out", dir, "--cancel-on-stdin-eof", "--timeout", "20000ms"}
	if !reflect.DeepEqual(words, want) {
		t.Fatalf("remote words = %q, want %q", words, want)
	}
	for _, a := range ev.Args {
		if strings.ContainsAny(a, ";&|\"'`$%[] ") {
			t.Fatalf("caller text reached the ssh command line: %q", ev.Args)
		}
	}
	if r.Remote.Profile.KeepaliveSec != 0 {
		t.Fatal("stored profile mutated")
	}
}

func TestRemoteKeepaliveCapKeepsShorterIntervals(t *testing.T) {
	for keepalive, want := range map[int]string{0: "5", 90: "5", 15: "5", 6: "2"} {
		p := wslockremote.Profile{Host: "h", KeepaliveSec: keepalive}
		args := cappedProfile(p).SSHArgs()
		if args[4] != "ServerAliveInterval="+want || args[6] != "ServerAliveCountMax=3" {
			t.Errorf("keepalive %d: %q", keepalive, args)
		}
	}
}

func TestRemoteRejectedArgsNeverSpawn(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	work := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("captures\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "seq.txt"), []byte("ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "big.txt"), []byte(strings.Repeat("a", seqFileLimit+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(work, "subdir"), 0700); err != nil {
		t.Fatal(err)
	}
	symlinked := os.Symlink(outside, filepath.Join(work, "link.txt")) == nil
	bad := [][]string{
		{"--delay", "1 & calc", "local", "qinfo"}, {"local", "--delay", "1;id", "qinfo"},
		{"local", "--delay", "%PATH%", "qinfo"}, {"local", "--delay", "1m", "qinfo"},
		{"local", "--delay", "541s", "qinfo"}, {"local", "--delay", "1", "--delay", "2", "qinfo"},
		{"local", "-f", "seq.txt", "qinfo"}, {"local", "-f", "seq.txt", "--file", "seq.txt"},
		{"local", "-f", "../outside.txt"}, {"local", "-f", outside}, {"local", "-f", "subdir"},
		{"local", "-f", "big.txt"}, {"local", "-f", "missing.txt"}, {"local", "-"},
		{"local", "--bridge"}, {"local", "--remote-bin", "x", "qinfo"}, {"local", "--expect-version", "x", "qinfo"},
		{"local", "--inline-captures", "qinfo"}, {"local", "--out", "x", "qinfo"}, {"local", "--cancel-on-stdin-eof", "qinfo"},
		{"winbox", "qinfo"}, {"local", "qinfo", "--timeout", "1 & calc"},
	}
	if symlinked {
		bad = append(bad, []string{"local", "-f", "link.txt"})
	}
	for _, args := range bad {
		r := remoteRequest(t, args...)
		r.WorkDir = work
		if _, err := m.Run(context.Background(), r); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	targets := []*RemoteTarget{
		{Name: "", Profile: wslockremote.Profile{Host: "h"}}, {Name: "local", Profile: wslockremote.Profile{Host: "h"}},
		{Name: "x", Profile: wslockremote.Profile{Host: "-oProxyCommand=calc"}}, {Name: "x", Profile: wslockremote.Profile{Host: "a b"}},
		{Name: "x", Profile: wslockremote.Profile{}},
	}
	for _, target := range targets {
		r := remoteRequest(t, "local", "qinfo")
		r.Remote = target
		if _, err := m.Run(context.Background(), r); err == nil {
			t.Errorf("accepted target %+v", target)
		}
	}
	relative := remoteRequest(t, "local", "-f", "seq.txt")
	relative.WorkDir = "relative"
	if _, err := m.Run(context.Background(), relative); err == nil {
		t.Error("accepted -f with a relative work directory")
	}
	if len(h.events) != 0 || len(f.opList()) != 0 {
		t.Fatalf("rejection spawned: events=%d ops=%q", len(h.events), f.opList())
	}
	// Local behavior is unchanged: --delay stays a local passthrough.
	if _, err := validate([]string{"--delay", "1 & calc", "local", "qinfo"}); err != nil {
		t.Fatalf("local validation changed: %v", err)
	}
}

func TestRemoteSeqFileConfinedToWorkDirIsUploaded(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "local", "--file", "sub/seq.txt")
	if err := os.Mkdir(filepath.Join(r.WorkDir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	content := "# from file\nwin[title=a & b]\ncaptures\n"
	if err := os.WriteFile(filepath.Join(r.WorkDir, "sub", "seq.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := m.Run(context.Background(), r)
	if err != nil {
		t.Fatalf("%s %v", res.Text, err)
	}
	dir := mkdirOp(t, f.opList())
	if f.uploads[dir+"/seq.txt"] != content || len(res.Images) != 4 {
		t.Fatalf("upload %q images %d", f.uploads[dir+"/seq.txt"], len(res.Images))
	}
	h.next("ssh-version")
	_, words := remoteWords(t, h.next("ssh").Args)
	if strings.Contains(strings.Join(words, " "), "sub/seq.txt") {
		t.Fatalf("local -f path reached remote: %q", words)
	}
	if symlinkErr := os.Symlink(filepath.Join(r.WorkDir, "sub", "seq.txt"), filepath.Join(r.WorkDir, "inside.txt")); symlinkErr == nil {
		r.Args = []string{"local", "-f", "inside.txt"}
		if _, err = m.Run(context.Background(), r); err != nil {
			t.Fatalf("in-workdir symlink rejected: %v", err)
		}
	}
}

func TestRemoteCleanupOnEveryExitPath(t *testing.T) {
	type tc struct {
		line    string
		prepare func(m *Manager, f *fakeRemote, r *Request)
		drive   func(t *testing.T, h *fakeHarness, m *Manager, cancel context.CancelCauseFunc)
		check   func(t *testing.T, out runOutcome)
	}
	held := func(t *testing.T, out runOutcome) {
		t.Helper()
		if !strings.Contains(out.result.Text, "[held-key warning]") || !strings.Contains(out.result.Text, "not replayed") {
			t.Fatalf("missing held-key warning: %s", out.result.Text)
		}
	}
	cases := map[string]tc{
		"success": {line: "captures", check: func(t *testing.T, out runOutcome) {
			if out.err != nil || len(out.result.Images) != 4 {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
		}},
		"gotto-hando-error": {line: "timeout", check: func(t *testing.T, out runOutcome) {
			if out.err != nil || !strings.Contains(out.result.Text, "E_TIMEOUT") || !strings.HasSuffix(out.result.Text, "[exit 1]") {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
			// Remote CLI timeout: input state unknown, partial capture kept.
			held(t, out)
			if len(out.result.Images) != 1 {
				t.Fatalf("partial capture not fetched: %d images", len(out.result.Images))
			}
			if strings.Index(out.result.Text, "[held-key warning]") > strings.LastIndex(out.result.Text, "[exit 1]") {
				t.Fatalf("warning after exit marker: %s", out.result.Text)
			}
		}},
		"ssh-signal": {line: "signal", check: func(t *testing.T, out runOutcome) {
			if runtime.GOOS == "windows" {
				t.Skip("signal exit codes are POSIX-only")
			}
			if len(out.result.Images) != 0 || !strings.Contains(out.result.Text, "signal") {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
			held(t, out)
		}},
		"disconnect": {line: "drop", check: func(t *testing.T, out runOutcome) {
			if !errors.Is(out.err, errRemoteTransport) || strings.Contains(out.result.Text, "id_secret") || !strings.Contains(out.result.Text, "<identity>") {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
			held(t, out)
		}},
		"cancel": {line: "wait", drive: func(t *testing.T, h *fakeHarness, m *Manager, _ context.CancelCauseFunc) {
			h.next("ready")
			m.CancelRemote("lead")
		}, check: func(t *testing.T, out runOutcome) {
			if !errors.Is(out.err, errRemoteDisabled) || !strings.Contains(out.result.Text, "E_CANCELED") {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
			held(t, out)
		}},
		"host-deadline": {line: "wait", drive: func(t *testing.T, h *fakeHarness, _ *Manager, cancel context.CancelCauseFunc) {
			h.next("ready")
			cancel(context.DeadlineExceeded)
		}, check: func(t *testing.T, out runOutcome) {
			if !errors.Is(out.err, context.DeadlineExceeded) {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
			held(t, out)
		}},
		"hard-kill": {line: "ignore", prepare: func(m *Manager, _ *fakeRemote, _ *Request) { m.waitDelay = time.Millisecond },
			drive: func(t *testing.T, h *fakeHarness, m *Manager, _ context.CancelCauseFunc) {
				h.next("ready")
				m.CancelRemote("lead")
			}, check: func(t *testing.T, out runOutcome) {
				if out.err == nil || !strings.Contains(out.result.Text, "hard-killed") {
					t.Fatalf("%s %v", out.result.Text, out.err)
				}
				held(t, out)
			}},
		"setup-failure": {line: "captures", prepare: func(_ *Manager, f *fakeRemote, _ *Request) { f.failCreate = true },
			check: func(t *testing.T, out runOutcome) {
				if out.err == nil || strings.Contains(out.result.Text, "id_secret") || strings.Contains(out.result.Text, "Load key") {
					t.Fatalf("%s %v", out.result.Text, out.err)
				}
			}},
		"revoked-before-control-ssh": {line: "captures", prepare: func(_ *Manager, _ *fakeRemote, r *Request) {
			var n atomic.Int32
			r.Authorize = func() error {
				if n.Add(1) == 3 {
					return errors.New("remote OFF")
				}
				return nil
			}
		}, check: func(t *testing.T, out runOutcome) {
			if out.err == nil || out.err.Error() != "remote OFF" {
				t.Fatalf("%s %v", out.result.Text, out.err)
			}
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, f, _ := newRemoteHarness(t)
			m := newRemoteManager(t, f)
			r := remoteRequest(t, "local", c.line)
			if c.prepare != nil {
				c.prepare(m, f, &r)
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			ch, done := runAsync(m, ctx, r)
			t.Cleanup(func() { cancel(context.Canceled); wstestutil.WaitSignal(t, "remote cleanup", done) })
			if c.drive != nil {
				c.drive(t, h, m, cancel)
			}
			out := joined(t, ch, done)
			c.check(t, out)
			ops := f.opList()
			assertRemoved(t, f, ops, mkdirOp(t, ops))
			f.mu.Lock()
			for _, p := range f.planSSH {
				if p != f.ssh {
					t.Errorf("SFTP plan SSHProgram %q, want approved ssh %q", p, f.ssh)
				}
			}
			f.mu.Unlock()
			// Driven cases consumed their single control ssh event while
			// waiting for "ready"; any further ssh event would be a replay.
			want := 1
			if c.drive != nil || name == "setup-failure" || name == "revoked-before-control-ssh" {
				want = 0
			}
			if kinds := drainKinds(h); kinds["ssh"] != want {
				t.Fatalf("control ssh runs %v, want %d (no replay)", kinds, want)
			}
		})
	}
}

func TestRemoteHeldKeyStateIsPerConversationAndTarget(t *testing.T) {
	_, f, bin := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "local", "drop")
	if _, err := m.Run(context.Background(), r); !errors.Is(err, errRemoteTransport) {
		t.Fatalf("drop: %v", err)
	}
	r.Args = []string{"local", "input"}
	res, err := m.Run(context.Background(), r)
	if err != nil || !strings.Contains(res.Text, "Keys may still be held on remote profile") {
		t.Fatalf("same conversation and target: %s %v", res.Text, err)
	}
	other := r
	other.ConversationID = "other"
	if res, err = m.Run(context.Background(), other); err != nil || strings.Contains(res.Text, "held-key warning") {
		t.Fatalf("other conversation inherited held state: %s %v", res.Text, err)
	}
	local := request(t, bin, "input")
	if res, err = m.Run(context.Background(), local); err != nil || strings.Contains(res.Text, "held-key warning") {
		t.Fatalf("local target inherited remote held state: %s %v", res.Text, err)
	}
	r.Args = []string{"local", "ok"}
	if _, err = m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	r.Args = []string{"local", "input"}
	if res, err = m.Run(context.Background(), r); err != nil || strings.Contains(res.Text, "held-key warning") {
		t.Fatalf("clean run did not clear held state: %s %v", res.Text, err)
	}
}

func TestRemoteMissingBinaryDiagnostic(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	t.Setenv("WS_COMPUTER_USE_FAKE_SSH_MISSING", "1")
	r := remoteRequest(t, "local", "captures")
	res, err := m.Run(context.Background(), r)
	if err == nil || !strings.Contains(err.Error(), `profile "winbox" (os: windows)`) || !strings.Contains(err.Error(), "gotto-hando >= 0.2.2") || !strings.Contains(res.Text, "not found on the remote PATH") {
		t.Fatalf("%s %v", res.Text, err)
	}
	if len(f.opList()) != 0 {
		t.Fatalf("missing binary still touched the remote dir: %q", f.opList())
	}
	r.Args = []string{"--version"}
	res, _ = m.Run(context.Background(), r)
	if !strings.Contains(res.Text, "not found on the remote PATH") || !strings.HasSuffix(res.Text, "[exit 127]") {
		t.Fatal(res.Text)
	}
	if kinds := drainKinds(h); kinds["version"] != 0 || kinds["run"] != 0 {
		t.Fatalf("local probe: %v", kinds)
	}
}

func TestRemoteVersionProbeCachedPerConnection(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	clk := newFakeClock(time.Now())
	m.now = clk.Now
	r := remoteRequest(t, "local", "ok")
	for i := 0; i < 2; i++ {
		if _, err := m.Run(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if kinds := drainKinds(h); kinds["ssh-version"] != 1 || kinds["ssh"] != 2 {
		t.Fatalf("warm probe re-ran: %v", kinds)
	}
	r.Remote = remoteTarget("host-b")
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if kinds := drainKinds(h); kinds["ssh-version"] != 1 {
		t.Fatalf("new connection not probed: %v", kinds)
	}
	clk.Advance(31 * time.Second)
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if kinds := drainKinds(h); kinds["ssh-version"] != 1 {
		t.Fatalf("expired probe not refreshed: %v", kinds)
	}
	for _, bad := range []struct {
		host string
		ver  string
	}{
		{"host-c", "gotto-hando 0.2.0"},
		{"host-d", "gotto-hando 0.2.1"},
		{"host-e", "gotto-hando 0.2.2-rc1"},
	} {
		t.Setenv("WS_COMPUTER_USE_FAKE_SSH_VERSION", bad.ver)
		before := len(f.opList())
		r.Remote = remoteTarget(bad.host)
		res, err := m.Run(context.Background(), r)
		if err == nil || !strings.Contains(res.Text, ">=0.2.2 required") || len(f.opList()) != before {
			t.Fatalf("old remote version %q accepted: %s %v ops=%q", bad.ver, res.Text, err, f.opList())
		}
		if kinds := drainKinds(h); kinds["ssh"] != 0 {
			t.Fatalf("old version %q ran: %v", bad.ver, kinds)
		}
	}
}

func TestRemoteSessionBridgeDiagnosticUsesRemoteQinfo(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "local", "session")
	for i := 0; i < 2; i++ {
		res, err := m.Run(context.Background(), r)
		if err != nil || !strings.Contains(res.Text, "[remote bridge diagnostic]") || !strings.Contains(res.Text, "--bridge") ||
			!strings.Contains(res.Text, `[readiness: remote qinfo on profile "winbox"]`) || !strings.Contains(res.Text, "session=bridge") {
			t.Fatalf("%s %v", res.Text, err)
		}
		kinds := drainKinds(h)
		if kinds["qinfo"] != 0 || kinds["version"] != 0 || kinds["run"] != 0 {
			t.Fatalf("local desktop probed: %v", kinds)
		}
		if want := 1 - i; kinds["ssh-qinfo"] != want {
			t.Fatalf("call %d remote qinfo probes %d, want %d", i, kinds["ssh-qinfo"], want)
		}
	}
	r.Args = []string{"local", "permission"}
	res, err := m.Run(context.Background(), r)
	if err != nil || !strings.Contains(res.Text, "[remote permission diagnostic]") {
		t.Fatalf("%s %v", res.Text, err)
	}
}

func TestRemoteQueuePerProfileAndScopedCancel(t *testing.T) {
	h, f, bin := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	a1 := remoteRequest(t, "local", "wait")
	first, doneFirst := runAsync(m, context.Background(), a1)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "a1 cleanup", doneFirst) })
	h.next("ready")
	// Another profile is not serialized behind profile A.
	b := remoteRequest(t, "local", "wait")
	b.ConversationID = "other"
	b.Remote = remoteTarget("host-b")
	bOut, doneB := runAsync(m, context.Background(), b)
	t.Cleanup(func() { m.Cancel("other"); wstestutil.WaitSignal(t, "b cleanup", doneB) })
	h.next("ready")
	// The local desktop queue is independent of remote calls.
	local := request(t, bin, "wait")
	localOut, doneLocal := runAsync(m, context.Background(), local)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "local cleanup", doneLocal) })
	h.next("ready")
	// A second call on profile A queues behind the first.
	registered := make(chan struct{})
	var checks atomic.Int32
	a2 := remoteRequest(t, "local", "ok")
	a2.ConversationID = "second"
	a2.Authorize = func() error {
		if checks.Add(1) == 1 {
			close(registered)
		}
		return nil
	}
	second, doneSecond := runAsync(m, context.Background(), a2)
	t.Cleanup(func() { m.Cancel("second"); wstestutil.WaitSignal(t, "a2 cleanup", doneSecond) })
	wstestutil.WaitSignal(t, "a2 registered behind a1", registered)

	m.CancelRemote("lead")
	if out := joined(t, first, doneFirst); !errors.Is(out.err, errRemoteDisabled) {
		t.Fatalf("a1: %s %v", out.result.Text, out.err)
	}
	if out := joined(t, second, doneSecond); out.err != nil || checks.Load() != 3 {
		t.Fatalf("a2: %s %v checks=%d", out.result.Text, out.err, checks.Load())
	}
	// a1's EOF precedes a2's control ssh: the profile queue serialized them.
	var order []string
	for len(h.events) > 0 {
		ev := <-h.events
		if ev.Kind == "eof" || ev.Kind == "ssh" {
			order = append(order, ev.Kind)
		}
	}
	if !reflect.DeepEqual(order, []string{"eof", "ssh"}) {
		t.Fatalf("profile A order = %q", order)
	}
	// CancelRemote left the local call running; only CancelLocal stops it.
	m.CancelLocal("lead")
	if out := joined(t, localOut, doneLocal); !errors.Is(out.err, errDisabled) {
		t.Fatalf("local: %s %v", out.result.Text, out.err)
	}
	m.Cancel("other")
	if out := joined(t, bOut, doneB); !errors.Is(out.err, errRemoteDisabled) {
		t.Fatalf("b: %s %v", out.result.Text, out.err)
	}
}

func TestRemoteCleanupFailureWarningAndSweep(t *testing.T) {
	_, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	f.failRemove = true
	r := remoteRequest(t, "local", "ok")
	res, err := m.Run(context.Background(), r)
	dir := mkdirOp(t, f.opList())
	if err != nil || !strings.Contains(res.Text, `[remote cleanup warning] Remote profile "winbox"`) || !strings.Contains(res.Text, dir) ||
		strings.Contains(res.Text, "id_secret") || strings.Contains(res.Text, "sftp=") || !strings.HasSuffix(res.Text, "[exit 0]") {
		t.Fatalf("%s %v", res.Text, err)
	}
	countSweeps := func() int {
		n := 0
		for _, op := range f.opList() {
			if op == "sweep" {
				n++
			}
		}
		return n
	}
	f.failRemove = false
	r.Args = []string{"local", "drop"}
	if _, err = m.Run(context.Background(), r); err == nil || countSweeps() != 0 {
		t.Fatalf("unhealthy call swept: %v sweeps=%d", err, countSweeps())
	}
	r.Args = []string{"local", "ok"}
	for i := 0; i < 2; i++ {
		if _, err = m.Run(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		if countSweeps() != 1 {
			t.Fatalf("call %d sweeps=%d, want exactly one", i, countSweeps())
		}
	}
}

func TestRemoteDeadlineExcludesSetupAndClampsCodeMode(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	t0 := time.Now()
	clk := newFakeClock(t0)
	m.now = clk.Now
	f.onCreate = func() { clk.Advance(15 * time.Second) }
	timeoutOf := func() string {
		t.Helper()
		_, words := remoteWords(t, h.next("ssh").Args)
		for i, w := range words {
			if w == "--timeout" {
				return words[i+1]
			}
		}
		t.Fatalf("no --timeout: %q", words)
		return ""
	}
	r := remoteRequest(t, "local", "ok", "--timeout", "20s")
	if _, err := m.Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := timeoutOf(); got != "20000ms" {
		t.Fatalf("sftp setup consumed the gotto-hando deadline: %s", got)
	}
	clk = newFakeClock(t0)
	m.now = clk.Now
	r = remoteRequest(t, "local", "ok")
	r.CodeMode = true
	res, err := m.Run(fixedDeadlineCtx{context.Background(), t0.Add(100 * time.Second)}, r)
	if err != nil || !strings.Contains(res.Text, "timeout clamped") {
		t.Fatalf("%s %v", res.Text, err)
	}
	if got := timeoutOf(); got != "70000ms" {
		t.Fatalf("code-mode remote timeout = %s, want 70000ms (100s - 15s setup - 15s reserve)", got)
	}
}

func TestRemoteStandaloneRunsOnTarget(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "--help-remote")
	res, err := m.Run(context.Background(), r)
	if err != nil || !strings.Contains(res.Text, "remote help --help-remote") || !strings.HasSuffix(res.Text, "[exit 0]") {
		t.Fatalf("%s %v", res.Text, err)
	}
	_, words := remoteWords(t, h.next("ssh").Args)
	if !reflect.DeepEqual(words, []string{"gotto-hando", "--help-remote"}) || len(f.opList()) != 0 {
		t.Fatalf("words %q ops %q", words, f.opList())
	}
	if kinds := drainKinds(h); len(kinds) != 0 {
		t.Fatalf("extra processes: %v", kinds)
	}
}

func TestRemoteIdentityMaskedInOutput(t *testing.T) {
	_, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	res, err := m.Run(context.Background(), remoteRequest(t, "local", "leak"))
	if err != nil || strings.Contains(res.Text, "id_secret") || strings.Count(res.Text, "<identity>") != 2 {
		t.Fatalf("%s %v", res.Text, err)
	}
}

func TestRemoteCaptureRetentionKeepsLiveDirs(t *testing.T) {
	m := NewManager()
	root := t.TempDir()
	live, err := m.openCaptureDir(root, "lead")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		d, err := m.openCaptureDir(root, "lead")
		if err != nil {
			t.Fatal(err)
		}
		m.releaseCaptureDir(d)
	}
	if _, err = os.Stat(live); err != nil {
		t.Fatalf("live capture dir pruned: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(live))
	if err != nil || len(entries) != 20 {
		t.Fatalf("retained=%d %v", len(entries), err)
	}
	m.releaseCaptureDir(live)
}

func TestCloseConversationCancelsRemoteAndClearsHeldState(t *testing.T) {
	h, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	r := remoteRequest(t, "local", "wait")
	ch, done := runAsync(m, context.Background(), r)
	t.Cleanup(func() { m.Cancel("lead"); wstestutil.WaitSignal(t, "close cleanup", done) })
	h.next("ready")
	if err := m.CloseConversation("lead", r.StateRoot); err != nil {
		t.Fatal(err)
	}
	out := joined(t, ch, done)
	if !errors.Is(out.err, errClosed) {
		t.Fatalf("close: %v", out.err)
	}
	ops := f.opList()
	assertRemoved(t, f, ops, mkdirOp(t, ops))
	m.mu.Lock()
	n := len(m.held)
	m.mu.Unlock()
	if n != 0 {
		t.Fatalf("held state survived close: %d", n)
	}
}

// seedSweepDebt marks the default remote target as owing a stale-dir sweep,
// so a cleanup that wrongly ran under a refused parent would also sweep.
func seedSweepDebt(m *Manager) string {
	m.init()
	key := remoteTarget("host-a").Profile.IdentityFingerprint()
	m.mu.Lock()
	m.remoteSweep[key] = true
	m.mu.Unlock()
	return key
}

// assertPreflightOnly checks that a failed parent preflight ran exactly once
// and nothing after it: no call dir, upload, fetch, removal, sweep, or
// control ssh, and the sweep debt is untouched.
func assertPreflightOnly(t *testing.T, h *fakeHarness, m *Manager, f *fakeRemote, key string, res Result, err error) {
	t.Helper()
	if err == nil || res.Text != err.Error() || strings.Contains(res.Text, "[exit") {
		t.Fatalf("preflight failure not reported as the result: %q %v", res.Text, err)
	}
	if ops := f.opList(); !reflect.DeepEqual(ops, []string{"parent"}) {
		t.Fatalf("ops = %q, want the single parent preflight", ops)
	}
	if kinds := drainKinds(h); kinds["ssh"] != 0 || kinds["ssh-version"] != 1 {
		t.Fatalf("events = %v, want the version probe only", kinds)
	}
	m.mu.Lock()
	owed := m.remoteSweep[key]
	m.mu.Unlock()
	if !owed {
		t.Fatal("sweep debt consumed under an unverified parent")
	}
}

func TestRemoteParentRefusalsNeverCreateOrClean(t *testing.T) {
	parentPath := "~/" + wslockremote.SFTPCallDirParent
	injected := func(reason wslockremote.SFTPParentRefusal) func(*testing.T, *fakeRemote) func(*testing.T) {
		return func(_ *testing.T, f *fakeRemote) func(*testing.T) {
			f.ensureErr = &wslockremote.SFTPParentError{Reason: reason}
			return nil
		}
	}
	chmodParent := func(mode os.FileMode) func(*testing.T, *fakeRemote) func(*testing.T) {
		return func(t *testing.T, f *fakeRemote) func(*testing.T) {
			parent := f.local(wslockremote.SFTPCallDirParent)
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, mode); err != nil {
				t.Fatal(err)
			}
			return nil
		}
	}
	cases := map[string]struct {
		posixOnly bool
		prepare   func(*testing.T, *fakeRemote) func(*testing.T)
		reason    wslockremote.SFTPParentRefusal
		want      []string
	}{
		"symlink": {prepare: func(t *testing.T, f *fakeRemote) func(*testing.T) {
			target := t.TempDir()
			if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, f.local(wslockremote.SFTPCallDirParent)); err != nil {
				t.Skipf("symlink unsupported: %v", err)
			}
			return func(t *testing.T) {
				entries, err := os.ReadDir(target)
				if err != nil || len(entries) != 1 || entries[0].Name() != "keep.txt" {
					t.Fatalf("symlink target touched: %v %v", entries, err)
				}
			}
		}, reason: wslockremote.SFTPParentSymlink, want: []string{parentPath, "symbolic link", "remove the link"}},
		"not-directory": {prepare: func(t *testing.T, f *fakeRemote) func(*testing.T) {
			if err := os.WriteFile(f.local(wslockremote.SFTPCallDirParent), []byte("file"), 0600); err != nil {
				t.Fatal(err)
			}
			return nil
		}, reason: wslockremote.SFTPParentNotDirectory, want: []string{parentPath, "not a directory"}},
		"group-writable": {posixOnly: true, prepare: chmodParent(0770), reason: wslockremote.SFTPParentGroupOtherWritable,
			want: []string{parentPath, "drwxrwx---", "chmod 700", "Windows host restrict the folder's ACL"}},
		"other-writable": {posixOnly: true, prepare: chmodParent(0702), reason: wslockremote.SFTPParentGroupOtherWritable,
			want: []string{parentPath, "drwx----w-", "chmod 700", "ACL"}},
		// The server accepted chmod 700 but the fresh entry stays writable
		// (inherited Windows ACL): the post-create check refuses it.
		"created-but-writable": {posixOnly: true, prepare: func(_ *testing.T, f *fakeRemote) func(*testing.T) {
			f.createMode = 0770
			return nil
		}, reason: wslockremote.SFTPParentGroupOtherWritable, want: []string{parentPath, "drwxrwx---", "ACL"}},
		"unknown-mode":     {prepare: injected(wslockremote.SFTPParentUnknownMode), reason: wslockremote.SFTPParentUnknownMode, want: []string{parentPath, "unrecognized file mode"}},
		"ambiguous":        {prepare: injected(wslockremote.SFTPParentAmbiguous), reason: wslockremote.SFTPParentAmbiguous, want: []string{parentPath, "more than once"}},
		"malformed":        {prepare: injected(wslockremote.SFTPParentMalformed), reason: wslockremote.SFTPParentMalformed, want: []string{parentPath, "could not be parsed"}},
		"listing-overflow": {prepare: injected(wslockremote.SFTPParentListingOverflow), reason: wslockremote.SFTPParentListingOverflow, want: []string{parentPath, "exceeds 256 KiB"}},
		"unverified":       {prepare: injected(wslockremote.SFTPParentUnverified), reason: wslockremote.SFTPParentUnverified, want: []string{parentPath, "does not report it"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.posixOnly && runtime.GOOS == "windows" {
				t.Skip("POSIX permission bits")
			}
			h, f, _ := newRemoteHarness(t)
			m := newRemoteManager(t, f)
			key := seedSweepDebt(m)
			verify := c.prepare(t, f)
			res, err := m.Run(context.Background(), remoteRequest(t, "local", "captures"))
			var refusal *wslockremote.SFTPParentError
			if !errors.As(err, &refusal) || refusal.Reason != c.reason {
				t.Fatalf("err = %v, want parent refusal %d", err, c.reason)
			}
			for _, w := range append([]string{`profile "winbox"`, "nothing ran"}, c.want...) {
				if !strings.Contains(res.Text, w) {
					t.Fatalf("refusal lacks %q: %s", w, res.Text)
				}
			}
			assertPreflightOnly(t, h, m, f, key, res, err)
			if verify != nil {
				verify(t)
			}
		})
	}
}

func TestRemoteParentAbsentCreatedPrivateThenReused(t *testing.T) {
	_, f, _ := newRemoteHarness(t)
	m := newRemoteManager(t, f)
	parent := f.local(wslockremote.SFTPCallDirParent)
	for run := 0; run < 2; run++ {
		before := len(f.opList())
		if res, err := m.Run(context.Background(), remoteRequest(t, "local", "captures")); err != nil {
			t.Fatalf("run %d: %s %v", run, res.Text, err)
		}
		ops := f.opList()[before:]
		if len(ops) < 2 || ops[0] != "parent" || !strings.HasPrefix(ops[1], "mkdir ") {
			t.Fatalf("run %d ops = %q, want the parent preflight before the child", run, ops)
		}
		parents := 0
		for _, op := range ops {
			if op == "parent" {
				parents++
			}
		}
		if parents != 1 {
			t.Fatalf("run %d preflight ran %d times (no replay)", run, parents)
		}
		info, err := os.Lstat(parent)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("run %d parent: %v %v", run, info, err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
			t.Fatalf("run %d parent mode = %v, want 0700", run, info.Mode().Perm())
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// Preflight and child creation share one setup budget.
	if len(f.deadlines) != 4 || f.deadlines[0].IsZero() || !f.deadlines[0].Equal(f.deadlines[1]) {
		t.Fatalf("setup deadlines = %v, want preflight and create on one budget", f.deadlines)
	}
}

func TestRemoteParentPreflightCancelTimeoutAndTransportNoReplay(t *testing.T) {
	cases := map[string]struct {
		prepare func(m *Manager, f *fakeRemote, cancel context.CancelCauseFunc)
		class   string
	}{
		"remote-off": {prepare: func(m *Manager, f *fakeRemote, _ context.CancelCauseFunc) {
			f.onEnsure = func() { m.CancelRemote("lead") }
		}, class: "(cancelled)"},
		"caller-cancel": {prepare: func(_ *Manager, f *fakeRemote, cancel context.CancelCauseFunc) {
			f.onEnsure = func() { cancel(context.Canceled) }
		}, class: "(cancelled)"},
		"timeout": {prepare: func(_ *Manager, f *fakeRemote, _ context.CancelCauseFunc) {
			f.ensureErr = fmt.Errorf("sftp list remote login home: sftp transport timeout/cancel: %w: Load key \"/keys/id_secret\" drwx------ secret-entry", context.DeadlineExceeded)
		}, class: "(timed out)"},
		"transport": {prepare: func(_ *Manager, f *fakeRemote, _ context.CancelCauseFunc) {
			f.ensureErr = errors.New("sftp list remote login home: sftp transport: client failed to run: drwx------ secret-entry")
		}, class: "(sftp transport failure)"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, f, _ := newRemoteHarness(t)
			m := newRemoteManager(t, f)
			key := seedSweepDebt(m)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			c.prepare(m, f, cancel)
			res, err := m.Run(ctx, remoteRequest(t, "local", "captures"))
			want := `remote call directory parent check failed over profile "winbox" ` + c.class
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			for _, leak := range []string{"id_secret", "secret-entry", "Load key"} {
				if strings.Contains(res.Text, leak) {
					t.Fatalf("raw preflight output leaked %q: %s", leak, res.Text)
				}
			}
			assertPreflightOnly(t, h, m, f, key, res, err)
		})
	}
}
