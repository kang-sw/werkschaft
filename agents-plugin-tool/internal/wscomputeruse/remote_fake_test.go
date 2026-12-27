package wscomputeruse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The fake ssh is this test binary invoked under the name fake-ssh. It
// emulates `ssh <opts> -- <host> gotto-hando ...` against a fake remote
// filesystem rooted at WS_COMPUTER_USE_FAKE_REMOTE; no network or desktop is
// touched. It reports through the same TCP harness as the local fake.
func fakeSSHMode() bool {
	return strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "fake-ssh"
}

func init() {
	if !fakeSSHMode() {
		return
	}
	os.Exit(fakeSSHMain(os.Args[1:]))
}

func fakeSSHMain(argv []string) int {
	sep := -1
	for i, a := range argv {
		if a == "--" {
			sep = i
			break
		}
	}
	if sep < 0 || sep+2 > len(argv) {
		return 250
	}
	words := argv[sep+2:]
	root := os.Getenv("WS_COMPUTER_USE_FAKE_REMOTE")
	if os.Getenv("WS_COMPUTER_USE_FAKE_SSH_MISSING") == "1" {
		fakeNotify("ssh")
		fmt.Fprintln(os.Stderr, "sh: gotto-hando: command not found")
		return 127
	}
	if len(words) < 2 || words[0] != "gotto-hando" {
		return 126
	}
	if len(words) == 2 && words[1] == "--version" {
		fakeNotify("ssh-version")
		v := os.Getenv("WS_COMPUTER_USE_FAKE_SSH_VERSION")
		if v == "" {
			v = "gotto-hando 0.2.2"
		}
		fmt.Println(v)
		return 0
	}
	if len(words) == 2 && strings.HasPrefix(words[1], "--help") {
		fakeNotify("ssh")
		fmt.Println("remote help " + words[1])
		return 0
	}
	var lines []string
	out := ""
	for i := 2; i < len(words); i++ {
		switch words[i] {
		case "-f":
			i++
			data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(words[i])))
			lines = append(lines, strings.Split(string(data), "\n")...)
		case "--out", "--timeout", "--delay":
			if words[i] == "--out" {
				out = words[i+1]
			}
			i++
		default:
			lines = append(lines, words[i])
		}
	}
	line := ""
	for _, l := range lines {
		switch strings.TrimSpace(l) {
		case "qinfo", "session", "permission", "input", "drop", "wait", "ignore", "captures", "timeout", "signal", "leak":
			line = strings.TrimSpace(l)
		}
	}
	fakeNotify("ssh")
	switch line {
	case "qinfo":
		fakeNotify("ssh-qinfo")
		fmt.Println("qinfo: remote session=bridge")
		return 0
	case "session":
		fmt.Println("abort E_SESSION")
		return 4
	case "permission":
		fmt.Println("abort E_PERMISSION")
		return 4
	case "input":
		fmt.Println("abort E_INPUT")
		return 4
	case "timeout":
		// A partial capture exists before the remote CLI's own timeout.
		_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(out), "000-partial.png"), []byte("\x89PNG\r\n\x1a\n"), 0600)
		fmt.Println("err E_TIMEOUT\nskip\nwarn releaseAll\ndone")
		return 1
	case "signal":
		fmt.Println("op started on remote")
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Kill()
		}
		select {}
	case "drop":
		fmt.Println("op started on remote")
		fmt.Fprintln(os.Stderr, `Load key "/keys/id_secret": bad permissions`)
		fmt.Fprintln(os.Stderr, "client_loop: send disconnect: Broken pipe")
		return 255
	case "leak":
		fmt.Println(`using /keys/id_secret and C:\keys\id_secret`)
	case "wait":
		fmt.Println("op completed before cancel")
		fakeNotify("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		fakeNotify("eof")
		fmt.Println("err E_CANCELED\nskip\nwarn releaseAll\ndone")
		return 1
	case "ignore":
		fmt.Println("op completed before hard kill")
		fakeNotify("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		fakeNotify("eof")
		// A live network read prevents graceful exit; the host must kill it.
		c, err := net.Dial("tcp", os.Getenv("WS_COMPUTER_USE_FAKE_ADDR"))
		if err != nil {
			return 93
		}
		_ = json.NewEncoder(c).Encode(fakeEvent{Kind: "blocked"})
		_, _ = io.Copy(io.Discard, c)
	case "captures":
		dir := filepath.Join(root, filepath.FromSlash(out))
		for i := 0; i < 6; i++ {
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d-cap.png", i)), append([]byte("\x89PNG\r\n\x1a\n"), byte(i)), 0600)
		}
		_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a capture"), 0600)
		fmt.Println("cap 6")
	}
	fmt.Println("done")
	return 0
}

// fakeRemote is the injected remoteTransport: it records every remote file
// operation and serves them from a temp dir standing in for the login home.
type fakeRemote struct {
	root, ssh  string
	mu         sync.Mutex
	ops        []string
	uploads    map[string]string
	failCreate bool
	failRemove bool
	onCreate   func()
	onEnsure   func()
	ensureErr  error       // injected parent preflight failure (listing-level refusals, transport)
	createMode os.FileMode // mode a created parent ends with (0 = 0700); models a chmod the server ignores
	deadlines  []time.Time // setup ctx deadline seen by ensureParent and createDir, in call order
	planSSH    []string    // SSHProgram of every SyncPlan the SFTP seam received
}

func (f *fakeRemote) notePlan(plan wslockremote.SyncPlan) {
	f.mu.Lock()
	f.planSSH = append(f.planSSH, plan.SSHProgram)
	f.mu.Unlock()
}

func newRemoteHarness(t *testing.T) (*fakeHarness, *fakeRemote, string) {
	t.Helper()
	h, bin := newFake(t)
	dir := t.TempDir()
	name := "fake-ssh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	ssh := filepath.Join(dir, name)
	if err := os.Symlink(bin, ssh); err != nil {
		data, readErr := os.ReadFile(bin)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = os.WriteFile(ssh, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	t.Setenv("WS_COMPUTER_USE_FAKE_REMOTE", root)
	return h, &fakeRemote{root: root, ssh: ssh, uploads: map[string]string{}}, bin
}

func (f *fakeRemote) record(op string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, op)
}

func (f *fakeRemote) opList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops...)
}

func (f *fakeRemote) local(remote string) string {
	return filepath.Join(f.root, filepath.FromSlash(remote))
}

func (f *fakeRemote) sshProgram() (string, error) { return f.ssh, nil }

func (f *fakeRemote) noteDeadline(ctx context.Context) {
	d, _ := ctx.Deadline()
	f.mu.Lock()
	f.deadlines = append(f.deadlines, d)
	f.mu.Unlock()
}

// ensureParent mirrors SFTPEnsureCallDirParent on the fake login home: it
// never follows a link, refuses a symlink, a non-directory, or (POSIX only, as
// the fake's Windows dirs report 0777) a group/other-writable directory, and
// creates an absent parent 0700, then re-checks the fresh entry.
func (f *fakeRemote) ensureParent(ctx context.Context, plan wslockremote.SyncPlan) error {
	f.record("parent")
	f.notePlan(plan)
	f.noteDeadline(ctx)
	if f.onEnsure != nil {
		f.onEnsure()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.ensureErr != nil {
		return f.ensureErr
	}
	parent := f.local(wslockremote.SFTPCallDirParent)
	info, err := os.Lstat(parent)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.Mkdir(parent, 0700); err != nil {
			return err
		}
		mode := f.createMode
		if mode == 0 {
			mode = 0700
		}
		if err = os.Chmod(parent, mode); err != nil {
			return err
		}
		info, err = os.Lstat(parent)
	}
	switch {
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return &wslockremote.SFTPParentError{Reason: wslockremote.SFTPParentSymlink}
	case !info.IsDir():
		return &wslockremote.SFTPParentError{Reason: wslockremote.SFTPParentNotDirectory}
	case runtime.GOOS != "windows" && info.Mode().Perm()&0o022 != 0:
		return &wslockremote.SFTPParentError{Reason: wslockremote.SFTPParentGroupOtherWritable, Mode: info.Mode().String()}
	}
	return nil
}

// createDir needs a parent created by ensureParent, like the real helper.
func (f *fakeRemote) createDir(ctx context.Context, plan wslockremote.SyncPlan, dir string) error {
	f.record("mkdir " + dir)
	f.notePlan(plan)
	f.noteDeadline(ctx)
	if f.onCreate != nil {
		f.onCreate()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.failCreate {
		return fmt.Errorf(`sftp create remote call dir: exit status 255: Load key "/keys/id_secret"`)
	}
	return os.Mkdir(f.local(dir), 0700)
}

func (f *fakeRemote) upload(ctx context.Context, plan wslockremote.SyncPlan, localPath, remotePath string) error {
	f.record("put " + remotePath)
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.uploads[remotePath] = string(data)
	f.mu.Unlock()
	return os.WriteFile(f.local(remotePath), data, 0600)
}

func (f *fakeRemote) download(ctx context.Context, plan wslockremote.SyncPlan, dir, localDir string) error {
	f.record("get " + dir)
	f.notePlan(plan)
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(f.local(dir))
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 4 {
		names = names[len(names)-4:]
	}
	for i, name := range names {
		data, err := os.ReadFile(filepath.Join(f.local(dir), name))
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(localDir, fmt.Sprintf("remote-%d.png", i)), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeRemote) remove(ctx context.Context, plan wslockremote.SyncPlan, dir string) error {
	f.record("rm " + dir)
	f.notePlan(plan)
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.failRemove {
		return fmt.Errorf(`sftp remove remote call dir: sftp=%q ssh=%q; output: Load key "/keys/id_secret": denied`, "/usr/bin/sftp", f.ssh)
	}
	return os.RemoveAll(f.local(dir))
}

func (f *fakeRemote) sweep(ctx context.Context, plan wslockremote.SyncPlan, before time.Time) error {
	f.record("sweep")
	return ctx.Err()
}

func newRemoteManager(t *testing.T, f *fakeRemote) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.transport = f
	return m
}

func remoteTarget(host string) *RemoteTarget {
	return &RemoteTarget{Name: "winbox", Profile: wslockremote.Profile{Host: host, User: "runner", IdentityFile: "/keys/id_secret", OSHint: "windows", RemoteRoot: "ws"}}
}

// remoteRequest never names a usable local gotto-hando: any local resolution
// would fail on the absent configured path.
func remoteRequest(t *testing.T, args ...string) Request {
	t.Helper()
	return Request{
		ConversationID: "lead", WorkDir: t.TempDir(), StateRoot: t.TempDir(), CacheRoot: t.TempDir(),
		BinaryPath: filepath.Join(t.TempDir(), "absent-gotto-hando"), Args: args, Remote: remoteTarget("host-a"),
	}
}

// drainKinds counts already delivered events. Every fake notification is
// acknowledged before the fake continues, so once a Run has returned all of
// its processes' events are queued.
func drainKinds(h *fakeHarness) map[string]int {
	counts := map[string]int{}
	for {
		select {
		case ev := <-h.events:
			counts[ev.Kind]++
		default:
			return counts
		}
	}
}

func remoteWords(t *testing.T, argv []string) (opts, words []string) {
	t.Helper()
	for i, a := range argv {
		if a == "--" && i+1 < len(argv) {
			return argv[:i], argv[i+2:]
		}
	}
	t.Fatalf("ssh argv without -- host: %q", argv)
	return nil, nil
}
