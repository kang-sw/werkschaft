package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Fake SSH accepts the real SSH argv, counts connections and relays to the real
// worker through private pipes. Killing this process closes the worker's input
// rather than leaving the worker holding the controller's original SSH pipe.
func init() {
	if os.Getenv("LOCK_CONTROLLER_FAKE_SFTP") == "1" && len(os.Args) > 1 && os.Args[1] == "-b" {
		// A sibling batch client copies only to the worker-created stage. No
		// network and no worker mux byte stream is used by this fixture.
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var source, target string
			if _, err := fmt.Sscanf(scanner.Text(), "put %q %q", &source, &target); err != nil {
				os.Exit(93)
			}
			input, err := os.Open(source)
			if err != nil {
				os.Exit(94)
			}
			// OpenSSH represents Windows drive roots as /C:/; the fake
			// client writes through native filesystem APIs instead.
			if runtime.GOOS == "windows" && len(target) >= 4 && target[0] == '/' && target[2] == ':' {
				target = target[1:]
			}
			output, err := os.Create(target)
			if err != nil {
				_ = input.Close()
				os.Exit(95)
			}
			_, err = io.Copy(output, input)
			_ = input.Close()
			_ = output.Close()
			if err != nil {
				os.Exit(96)
			}
			if err := os.WriteFile(os.Getenv("LOCK_CONTROLLER_UPLOAD"), []byte(target), 0600); err != nil {
				os.Exit(97)
			}
		}
		if scanner.Err() != nil {
			os.Exit(98)
		}
		os.Exit(0)
	}
	if v := os.Getenv("LOCK_BOOTSTRAP_RELEASE"); v != "" {
		version = v
	}
	if os.Getenv("LOCK_BOOTSTRAP_HOME") != "" && len(os.Args) > 1 && os.Args[1] == "-O" {
		a := os.Args
		src, dst := a[len(a)-2], a[len(a)-1]
		_, dst, _ = strings.Cut(dst, ":")
		dst = strings.ReplaceAll(dst, "~/", os.Getenv("LOCK_BOOTSTRAP_HOME")+"/")
		b, e := os.ReadFile(src)
		if e == nil {
			e = os.WriteFile(dst, b, 0600)
		}
		if e != nil {
			os.Exit(91)
		}
		os.Exit(0)
	}

	if os.Getenv("LOCK_CONTROLLER_FAKE_SSH") != "1" || len(os.Args) < 2 || os.Args[1] != "-T" {
		return
	}
	argv := os.Args[1:]
	if log := os.Getenv("LOCK_CONTROLLER_SSH_ARGV"); log != "" {
		b, _ := json.Marshal(argv)
		if err := os.WriteFile(log, b, 0600); err != nil {
			os.Exit(99)
		}
	}
	for len(argv) > 0 && argv[0] != "--" {
		argv = argv[1:]
	}
	if len(argv) < 3 {
		os.Exit(80)
	}
	argv = argv[2:] // --, host
	if argv[0] == "rsync" {
		if os.Getenv("LOCK_CONTROLLER_RSYNC_STALL") == "1" {
			// Withhold the server handshake until rsync's --timeout closes
			// this fake SSH input. No fixture timer or external host is needed.
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
		// Direct rsync opens a second SSH process, outside the worker mux.
		command := exec.Command(argv[0], argv[1:]...)
		command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := command.Run(); err != nil {
			os.Exit(12)
		}
		os.Exit(0)
	}
	f, err := os.OpenFile(os.Getenv("LOCK_CONTROLLER_COUNTER"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(81)
	}
	_, _ = fmt.Fprintln(f, os.Getpid())
	_ = f.Close()
	if home := os.Getenv("LOCK_BOOTSTRAP_HOME"); home != "" {
		if len(argv) == 1 {
			command := strings.ReplaceAll(argv[0], "~/", home+"/")
			if command == "uname -sm" {
				fmt.Fprintln(os.Stdout, runtime.GOOS+" "+runtime.GOARCH)
				os.Exit(0)
			}
			if os.Getenv("LOCK_BOOTSTRAP_BAD_HASH") == "1" && strings.HasPrefix(command, "sha256sum") {
				fmt.Fprintln(os.Stdout, strings.Repeat("0", 64)+"  binary")
				os.Exit(0)
			}
			c := exec.Command("sh", "-c", command)
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			if c.Run() != nil {
				os.Exit(92)
			}
			os.Exit(0)
		}
		argv[0] = strings.ReplaceAll(argv[0], "~/", home+"/")
	}

	if os.Getenv("LOCK_CONTROLLER_FREEZE") == "1" {
		fmt.Fprintln(os.Stderr, "FROZEN")
		// Parent-driven stdin closure terminates this deterministic frozen peer.
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	if mode := os.Getenv("LOCK_CONTROLLER_PROTOCOL"); mode != "" {
		nonce, err := wslockremote.ParseNonce(argv[3])
		if err != nil {
			os.Exit(86)
		}
		c := wslockremote.NewConn(os.Stdin, os.Stdout, nonce, wslockremote.ConnOptions{})
		_ = c.Start(context.Background())
		hello := wslockremote.Control{Type: wslockremote.ControlHello, Version: 1}
		if os.Getenv("LOCK_CONTROLLER_RSYNC_HELLO") == "1" {
			hello.HasRsync = true
		}
		if mode == "fetch-failure" || mode == "old-worker-no-wave2a" || mode == "old-worker-no-syncv2" {
			hello.Features = []string{wslockremote.FeatureDeadline, wslockremote.FeatureFetchAlways}
			if mode == "old-worker-no-syncv2" {
				hello.Features = append(hello.Features, wslockremote.FeatureWave2aOptions)
			}
		}
		if mode == "mismatch" {
			hello.Version = 2
		}
		if mode == "transfer-tune" || mode == "claim-effective-mode" || strings.HasPrefix(mode, "retained-") {
			hello.Features = remoteWorkerFeatures(runtime.GOOS)
		}
		_ = c.SendControl(hello)
		if mode != "mismatch" {
			start, ok := <-c.Controls()
			if ok {
				if path := os.Getenv("LOCK_CONTROLLER_START"); path != "" {
					body, _ := json.Marshal(start)
					_ = os.WriteFile(path, body, 0600)
				}
				if strings.HasPrefix(mode, "retained-") {
					retainedControllerProtocolFixture(c, mode)
					_ = c.Close()
					os.Exit(0)
				}
				if mode == "claim-effective-mode" {
					remoteClaimControllerProtocolFixture(c)
					_ = c.Close()
					os.Exit(0)
				}
				if mode == "telemetry" {
					remoteTelemetryProtocolFixture(c, start)
					_ = c.Close()
					os.Exit(0)
				}
				if mode == "transfer-tune" {
					// Late/orphan samples must be claimed before the controller's
					// unknown-control guard, even without any pending transfer.
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlTransferStats, Channel: 99})
				}
				if mode == "old-worker-no-wave2a" || mode == "transfer-tune" {
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
					<-c.Controls()
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 0, Outcome: "pass"})
					for req := range c.Controls() {
						if req.Type == wslockremote.ControlFinish {
							_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 0, Outcome: "pass"})
							break
						}
					}
					_ = c.Close()
					os.Exit(0)
				}
				if mode == "fetch-failure" {
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
					<-c.Controls()
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
					_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 23, Outcome: "fail"})
					for req := range c.Controls() {
						if req.Type == wslockremote.ControlOpen {
							c.Channel(req.Channel).Reset("fixture fetch transport failure")
						}
						if req.Type == wslockremote.ControlFinish {
							_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 23, Outcome: "fail"})
							break
						}
					}
					_ = c.Close()
					os.Exit(0)
				}
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlError, Code: mode, Text: "fixture diagnostic"})
			}
		}
		_ = c.Close()
		os.Exit(1)
	}
	command := exec.Command(argv[0], append(argv[1:], "--lock-root", os.Getenv("LOCK_CONTROLLER_ROOT"), "--profile-file", os.Getenv("LOCK_CONTROLLER_PROFILE"))...)
	input, err := command.StdinPipe()
	if err != nil {
		os.Exit(82)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		os.Exit(83)
	}
	command.Stderr = os.Stderr
	fmt.Fprintln(os.Stdout, "login banner before nonce frames")
	fmt.Fprintln(os.Stderr, "ssh warning before frames")
	if err = command.Start(); err != nil {
		os.Exit(84)
	}
	go func() { _, _ = io.Copy(input, os.Stdin); _ = input.Close() }()
	_, _ = io.Copy(os.Stdout, output)
	err = command.Wait()
	if err != nil {
		os.Exit(85)
	}
	os.Exit(0)
}

type controllerCapture struct {
	mu      sync.Mutex
	data    bytes.Buffer
	lines   chan string
	pending string
}

func newControllerCapture() *controllerCapture {
	return &controllerCapture{lines: make(chan string, 128)}
}
func (w *controllerCapture) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, _ := w.data.Write(p)
	w.pending += string(p)
	for {
		line, rest, ok := strings.Cut(w.pending, "\n")
		if !ok {
			break
		}
		w.pending = rest
		select {
		case w.lines <- line:
		default:
		}
	}
	return n, nil
}
func (w *controllerCapture) String() string { w.mu.Lock(); defer w.mu.Unlock(); return w.data.String() }
func (w *controllerCapture) line(t *testing.T, prefix string) string {
	t.Helper()
	for {
		line := spikeResult(t, prefix, w.lines)
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
}

type controllerFixture struct {
	self, root, remote, work, profile, counter string
	opts                                       lockControllerOptions
}

func newControllerFixture(t *testing.T) *controllerFixture {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Profiles reject shell metacharacters, including the tilde in Windows 8.3
	// TEMP aliases (RUNNER~1). Use the existing paths' canonical spelling.
	self = wstestutil.CanonicalPath(self)
	f := &controllerFixture{self: self, root: wstestutil.CanonicalTempDir(t), remote: wstestutil.CanonicalTempDir(t), work: wstestutil.CanonicalTempDir(t), profile: filepath.Join(wstestutil.CanonicalTempDir(t), "lanes.json"), counter: filepath.Join(wstestutil.CanonicalTempDir(t), "connections")}
	// The target-host profile alone owns its notice.
	if err = os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	config := wstestutil.CanonicalTempDir(t)
	t.Setenv(wsconfig.EnvConfigHome, config)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: self, SyncDriver: wslockremote.SyncDriverTar}})
	f.opts = lockControllerOptions{Lane: "heavy", Domain: uuid.NewString(), Remote: lockRemoteOptions{Profile: "build", Project: "My.Project", Worktree: f.work, SSHProgram: self},
		Executable: self, Stdin: strings.NewReader("hello stdin"), Payload: []string{self, "remote-fixture", "normal", "0"},
		Env: append(os.Environ(), "LOCK_CONTROLLER_FAKE_SSH=1", "LOCK_CONTROLLER_ROOT="+f.root, "LOCK_CONTROLLER_PROFILE="+f.profile, "LOCK_CONTROLLER_COUNTER="+f.counter)}
	return f
}
func (f *controllerFixture) storeProfiles(t *testing.T, profiles map[string]wslockremote.Profile) {
	t.Helper()
	raw, err := json.Marshal(profiles)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{wslockremote.ProfilesConfigKey: string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	// The fixture rewrites the global profile several times while exercising
	// cache invalidation. Publish the bytes through the same wsconfig contract
	// as a real config writer so later attempts do not read a stale snapshot.
	wsconfig.InvalidatePath(path)
}

type controllerAttempt struct {
	done        chan struct{}
	opts        lockControllerOptions
	out, stderr *controllerCapture
	result      chan int
	stop        chan os.Signal
	cancel      context.CancelFunc
	ssh         chan *exec.Cmd
}

func (f *controllerFixture) start(t *testing.T, opts lockControllerOptions, deps lockRemoteControllerDeps) *controllerAttempt {
	t.Helper()
	a := &controllerAttempt{done: make(chan struct{}), opts: opts, out: newControllerCapture(), stderr: newControllerCapture(), result: make(chan int, 1), stop: make(chan os.Signal, 1), ssh: make(chan *exec.Cmd, 8)}
	opts.Stdout, opts.Stderr = a.out, a.stderr
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	a.cancel = cancel
	deps.Started = func(cmd *exec.Cmd) { a.ssh <- cmd }
	go func() { a.result <- runLockRemoteControllerWith(ctx, opts, a.stop, deps); close(a.done) }()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "controller joined", a.done) })
	return a
}
func (a *controllerAttempt) wait(t *testing.T, want int) {
	t.Helper()
	got := spikeResult(t, "controller completion", a.result)
	if got != want {
		t.Fatalf("exit=%d want=%d stdout=%s stderr=%s", got, want, a.out.String(), a.stderr.String())
	}
}
func (f *controllerFixture) connections(t *testing.T, want int) {
	t.Helper()
	raw, err := os.ReadFile(f.counter)
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Fields(string(raw))) != want {
		t.Fatalf("ssh invocations=%s want=%d", raw, want)
	}
}
func controllerPut(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestLockRemoteControllerSyncRunFetch(t *testing.T) {
	for _, transport := range []string{"tar", "rsync"} {
		t.Run(transport, func(t *testing.T) {
			if transport == "rsync" && wslockremote.LookRsync() == "" {
				t.Skip("rsync with -s (--protect-args) support unavailable")
			}
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: transport, SyncExcludes: []string{"local-extra"}}})
			controllerPut(t, filepath.Join(f.work, "tree", "source"), "source contents")
			controllerPut(t, filepath.Join(f.work, "tree", "local-extra"), "keep me")
			opts := f.opts
			opts.Remote.Sync = []string{"tree"}
			opts.Remote.Fetch = []string{"tree"}
			opts.Cwd = "tree"
			for _, code := range []int{0, 23} {
				if code == 23 {
					opts.Remote.FetchDest = "copies/nested"
				}
				opts.Domain = uuid.NewString()
				opts.Stdin = strings.NewReader("hello stdin")
				opts.Payload = []string{f.self, "remote-fixture", "normal", strconv.Itoa(code)}
				deps := lockRemoteControllerDeps{}
				if transport == "tar" {
					deps.LookRsync = func() string { return "" }
				}
				a := f.start(t, opts, deps)
				a.wait(t, code)
				if !strings.Contains(a.out.String(), "INPUT:hello stdin") || !strings.Contains(a.stderr.String(), "remote stderr") ||
					!strings.Contains(a.stderr.String(), "ssh warning before frames") || !strings.Contains(a.stderr.String(), "ws-mcp lock: notice:") {
					t.Fatalf("stdout=%s stderr=%s", a.out.String(), a.stderr.String())
				}
				var info map[string]string
				scanner := bufio.NewScanner(strings.NewReader(a.out.String()))
				if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &info) != nil {
					t.Fatalf("output=%s", a.out.String())
				}
				work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy")
				if info["WS_SYS_LOCK_WORK_DIR"] != work || info["cwd"] != filepath.Join(work, "tree") {
					t.Fatalf("layout=%+v", info)
				}
				for name, want := range map[string]string{"result": "artifact", "local-extra": "keep me", "source": "source contents"} {
					fetchRoot := f.work
					if name != "local-extra" && opts.Remote.FetchDest != "" {
						fetchRoot = filepath.Join(fetchRoot, opts.Remote.FetchDest)
					}
					raw, err := os.ReadFile(filepath.Join(fetchRoot, "tree", name))
					if err != nil || string(raw) != want {
						t.Fatalf("fetch %s=%q: %v", name, raw, err)
					}
				}
				remoteEmpty(t, f.root, "heavy", opts.Domain)
			}
			f.connections(t, 2)
		})
	}
}

func TestLockRemoteControllerRejectsBeforeSSH(t *testing.T) {
	for _, mode := range []string{"unknown", "missing-bin", "invalid-profile", "empty-project", "cwd", "sync", "fetch", "missing-sync", "shell", "invalid-priority"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			switch mode {
			case "unknown":
				opts.Remote.Profile = "missing"
			case "missing-bin":
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote}})
			case "invalid-profile":
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "-unsafe", RemoteRoot: f.remote, RemoteBinPath: f.self}})
			case "empty-project":
				opts.Remote.Project = "..."
			case "cwd":
				opts.Cwd = "../escape"
			case "sync":
				opts.Remote.Sync = []string{"tree/../escape"}
			case "fetch":
				opts.Remote.Fetch = []string{"/absolute"}
			case "missing-sync":
				opts.Remote.Sync = []string{"absent"}
			case "shell":
				opts.Remote.Shell = true
			case "invalid-priority":
				opts.Priority = "urgent"
			}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 2)
			if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
				t.Fatalf("SSH invoked: %v", err)
			}
		})
	}
}

func TestLockRemoteFetchDestValidation(t *testing.T) {
	for _, dest := range []string{"../bad", "/bad", "copies"} {
		opts := lockControllerOptions{Remote: lockRemoteOptions{Profile: "builder", FetchDest: dest}}
		if _, _, err := prepareLockRemote(&opts); err == nil || !strings.Contains(err.Error(), "fetch_dest") {
			t.Fatalf("%q: %v", dest, err)
		}
	}
	// "." still needs a profile's fetch paths like any named destination.
	opts := lockControllerOptions{Remote: lockRemoteOptions{Profile: "builder", FetchDest: "."}}
	if _, _, err := prepareLockRemote(&opts); err == nil || !strings.Contains(err.Error(), "fetch_dest") {
		t.Fatalf("dot: %v", err)
	}
	f := newControllerFixture(t)
	for _, dest := range []string{".", "./"} {
		opts := f.opts
		opts.Remote.Fetch = []string{"tree"}
		opts.Remote.FetchDest = dest
		if _, _, err := prepareLockRemote(&opts); err != nil {
			t.Fatalf("%q: %v", dest, err)
		}
		if opts.Remote.FetchDest != "" {
			t.Fatalf("%q normalized to %q", dest, opts.Remote.FetchDest)
		}
	}
}

func TestLockRemoteProjectDefault(t *testing.T) {
	f := newControllerFixture(t)
	// A plain folder defaults to its own basename; whitespace is empty like unset.
	for _, project := range []string{"", "   "} {
		opts := f.opts
		opts.Remote.Project = project
		if _, _, err := prepareLockRemote(&opts); err != nil {
			t.Fatal(err)
		}
		if want := filepath.Base(f.work); opts.Remote.Project != want {
			t.Fatalf("project = %q, want %q", opts.Remote.Project, want)
		}
	}
	// A repository subdirectory and a linked worktree both default to the git
	// common-root basename, sharing the repository's remote cache.
	repoDir := wstestutil.CanonicalTempDir(t)
	repo := filepath.Join(repoDir, "repo-main")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	controllerPut(t, filepath.Join(repo, "seed.txt"), "seed\n")
	runGit(t, repo, "add", "seed.txt")
	runGit(t, repo, "-c", "user.email=test@example.com", "-c", "user.name=test", "commit", "-qm", "seed")
	linked := filepath.Join(repoDir, "linked-worktree")
	runGit(t, repo, "worktree", "add", "-q", "-b", "wt-branch", linked)
	for _, worktree := range []string{filepath.Join(repo, "sub"), linked} {
		opts := f.opts
		opts.Remote.Project = ""
		opts.Remote.Worktree = worktree
		if _, _, err := prepareLockRemote(&opts); err != nil {
			t.Fatalf("%s: %v", worktree, err)
		}
		if opts.Remote.Project != "repo-main" {
			t.Fatalf("%s project = %q, want repo-main", worktree, opts.Remote.Project)
		}
	}
	// An explicit --project override stays intact.
	opts := f.opts
	opts.Remote.Project = "Explicit.Project"
	if _, _, err := prepareLockRemote(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Remote.Project != "Explicit.Project" {
		t.Fatalf("override mutated: %q", opts.Remote.Project)
	}
}
