package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Dispatch before TestMain scrubs inherited WS_*: slot metadata belongs to the
// admitted payload and must be observed before the test runner resets its env.
func init() {
	if os.Getenv("HOLDER_LOCK_PAYLOAD") != "" {
		runHolderLockPayload()
		os.Exit(0)
	}
}
func runHolderLockPayload() {
	mode := os.Getenv("HOLDER_LOCK_PAYLOAD")
	fmt.Printf("READY %d\n", os.Getpid())
	if mode == "env" {
		fmt.Printf("ENV %s %s %s %s %s\n", os.Getenv("WS_LOCK_SLOT"), os.Getenv("WS_LOCK_SLOTS"), os.Getenv("WS_LOCK_CAPACITY"), os.Getenv("WS_LOCK_EXCLUSIVE"), os.Getenv("WS_LOCK_PRIORITY"))
	}
	if mode == "native" {
		return
	}
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
func TestHolderLockPayloadFixture(t *testing.T) {}

type holderLockEvents struct {
	mu   sync.Mutex
	byID map[string][]core.Event
}

func (e *holderLockEvents) add(v core.Event) {
	e.mu.Lock()
	e.byID[v.ChildID] = append(e.byID[v.ChildID], v)
	e.mu.Unlock()
}

func (e *holderLockEvents) text(id, stream string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var b strings.Builder
	for _, v := range e.byID[id] {
		if v.Stream == stream {
			b.Write(v.Data)
		}
	}
	return b.String()
}

type inProcessHolderFixture struct {
	t      *testing.T
	bin    string
	root   string
	locks  string
	config string
	env    []string
	cmd    *exec.Cmd
	done   chan struct{}
	record core.Record
	client *core.Client
	events *holderLockEvents
}

func newInProcessHolderFixture(t *testing.T) *inProcessHolderFixture {
	t.Helper()
	bin := buildDashboardTestBin(t, "")
	root := t.TempDir()
	locks := filepath.Join(root, "locks")
	config := filepath.Join(root, "config")
	env := isolatedHolderLockEnv(t, root, config)
	if err := os.MkdirAll(filepath.Join(root, "home", ".werkschaft"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "home", ".werkschaft", "sys_lock_profile.json"), []byte(`{"lanes":{"default":{"max_concurrent":2}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "holder", "serve", "--kind=core", "--cache-dir="+root, "--idle-grace=1h", "--unconsumed-grace=2h")
	cmd.Env = env
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	f := &inProcessHolderFixture{t: t, bin: bin, root: root, locks: locks, config: config, env: env, cmd: cmd, done: done, events: &holderLockEvents{byID: map[string][]core.Event{}}}
	t.Cleanup(func() {
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
		defer cancel()
		shutdown := false
		if f.client != nil {
			if t.Failed() {
				inv, listErr := f.client.List(ctx, core.ListOptions{})
				t.Logf("Core holder children on failure: %+v err=%v", inv, listErr)
			}
			result, err := f.client.Shutdown(ctx, core.ShutdownOptions{})
			shutdown = err == nil && result.ShuttingDown
			_ = f.client.Close()
		}
		if shutdown {
			// An acknowledged Shutdown exits the holder on its own; kill only
			// when it does not within the deadline.
			select {
			case <-done:
			case <-ctx.Done():
			}
		}
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			wstestutil.WaitSignal(t, "Core holder process reaped", done)
		}
		if waitErr != nil {
			t.Logf("Core holder exit: %v", waitErr)
		}
		if t.Failed() && stderr.Len() > 0 {
			t.Logf("Core holder stderr on failure:\n%s", stderr.String())
		}
	})
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	wstestutil.Wait(t, "authenticated in-process Core holder", func() (bool, string) {
		entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: root})
		if err != nil || len(entries) != 1 || entries[0].Err != nil {
			return false, fmt.Sprintf("entries=%v err=%v", entries, err)
		}
		f.record = entries[0].Record
		if !entries[0].Authenticated {
			return false, "record not authenticated"
		}
		c, err := core.Attach(ctx, f.record, core.ClientOptions{OnEvent: f.events.add})
		if err != nil {
			return false, err.Error()
		}
		f.client = c
		return true, f.record.String()
	})
	return f
}

func isolatedHolderLockEnv(t *testing.T, root, config string) []string {
	t.Helper()
	home, tmp := filepath.Join(root, "home"), filepath.Join(root, "tmp")
	values := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "WS_") || strings.Contains(upper, "TOKEN") ||
			strings.Contains(upper, "SECRET") || strings.Contains(upper, "CREDENTIAL") ||
			strings.HasSuffix(upper, "API_KEY") || strings.HasPrefix(upper, "AWS_") ||
			strings.HasPrefix(upper, "AZURE_") || strings.HasPrefix(upper, "GOOGLE_") {
			continue
		}
		if runtime.GOOS == "windows" {
			key = upper
		}
		values[key] = value
	}
	for key, value := range testHomeOverrides(home) {
		if value == "" {
			delete(values, key)
		} else {
			values[key] = value
		}
	}
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"WS_CACHE_HOME": filepath.Join(root, "cache"), "WS_CONFIG_HOME": config,
		"TMP": tmp, "TEMP": tmp, "TMPDIR": tmp,
		"WS_LOCK_SLOT": "stale", "WS_LOCK_SLOTS": "stale", "WS_LOCK_CAPACITY": "stale", "WS_LOCK_EXCLUSIVE": "stale", "WS_LOCK_PRIORITY": "stale",
	} {
		values[key] = value
	}
	for _, dir := range []string{home, tmp, config, values["LOCALAPPDATA"], values["APPDATA"]} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env
}

func (f *inProcessHolderFixture) lockArgs(domain string, flags ...string) []string {
	args := []string{f.bin, "lock", "--lane", "default", "--domain", domain, "--lock-root", f.locks}
	args = append(args, flags...)
	return append(args, "--", os.Args[0], "-test.run=^TestHolderLockPayloadFixture$", "--")
}

func (f *inProcessHolderFixture) spawnDetailed(t *testing.T, mode string, flags ...string) (string, core.Status, string, []string) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	id, err := f.client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	domain := uuid.NewString()
	args := f.lockArgs(domain, flags...)
	env := append([]string{}, f.env...)
	env = append(env, "HOLDER_LOCK_PAYLOAD="+mode)
	st, err := f.client.Spawn(ctx, core.SpawnSpec{ChildID: id, Kind: "exec", Argv: args, Cwd: f.root, Env: env, Mode: "pipe"})
	if err != nil {
		t.Fatalf("spawn %s: %v", mode, err)
	}
	return id, st, domain, args
}

func (f *inProcessHolderFixture) spawn(t *testing.T, mode string, flags ...string) (string, core.Status, string) {
	id, st, domain, _ := f.spawnDetailed(t, mode, flags...)
	return id, st, domain
}

func (f *inProcessHolderFixture) waitQueued(t *testing.T, id, domain string) {
	t.Helper()
	laneDir, err := wslock.LaneDir(f.locks, "default")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := wslock.New(laneDir, wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	wstestutil.Wait(t, "in-process lock "+id+" is queued", func() (bool, string) {
		snapshot, err := lock.Snapshot(context.Background())
		if err != nil {
			return false, err.Error()
		}
		for _, attempt := range snapshot.Attempts {
			if attempt.ID == domain && attempt.Phase == "waiting" {
				return true, fmt.Sprint(attempt)
			}
		}
		return false, fmt.Sprint(snapshot.Attempts)
	})
}

func (f *inProcessHolderFixture) status(t *testing.T, id string) core.Status {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	defer cancel()
	st, err := f.client.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (f *inProcessHolderFixture) waitState(t *testing.T, id, state string) core.Status {
	t.Helper()
	var st core.Status
	wstestutil.Wait(t, "holder child "+id+" reaches "+state, func() (bool, string) {
		st = f.status(t, id)
		return st.State == state, fmt.Sprintf("%+v", st)
	})
	return st
}

func (f *inProcessHolderFixture) waitText(t *testing.T, id, text string) {
	t.Helper()
	wstestutil.Wait(t, "payload output "+text, func() (bool, string) {
		got := f.events.text(id, "stdout")
		if strings.Contains(got, text) {
			return true, got
		}
		stderr := f.events.text(id, "stderr")
		return false, fmt.Sprintf("child=%s stdout=%q stderr=%q client=%v", id, got, stderr, f.client.Err())
	})
}

func (f *inProcessHolderFixture) input(t *testing.T, id string, data string, eof bool) {
	t.Helper()
	st := f.status(t, id)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	defer cancel()
	if _, err := f.client.Stdin(ctx, id, st.AttachmentEpoch, []byte(data), eof); err != nil {
		t.Fatal(err)
	}
}

func (f *inProcessHolderFixture) signal(t *testing.T, id, name string) {
	t.Helper()
	st := f.status(t, id)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	defer cancel()
	if err := f.client.Signal(ctx, id, st.AttachmentEpoch, name); err != nil {
		t.Fatal(err)
	}
}

func TestInProcessCoreHolderGatePIDSlotsAndTrailer(t *testing.T) {
	f := newInProcessHolderFixture(t)
	first, firstStatus, firstDomain, firstArgs := f.spawnDetailed(t, "env", "--exclusive")
	if firstStatus.PID != f.record.PID {
		t.Fatalf("in-process lock PID=%d, holder PID=%d", firstStatus.PID, f.record.PID)
	}
	f.waitText(t, first, "ENV 0 0,1 2 1 normal")
	second, secondStatus, secondDomain := f.spawn(t, "queued")
	if secondStatus.PID != f.record.PID {
		t.Fatalf("queued lock PID=%d, holder PID=%d", secondStatus.PID, f.record.PID)
	}
	f.waitQueued(t, second, secondDomain)
	if got := f.events.text(second, "stdout"); got != "" {
		t.Fatalf("queued payload crossed gate before Acquire: %q", got)
	}
	f.input(t, first, "release\n", true)
	f.waitText(t, second, "READY")
	f.input(t, second, "release\n", true)
	firstDone := f.waitState(t, first, "exited")
	f.waitState(t, second, "exited")
	if firstDone.Exit == nil {
		t.Fatal("first lock has no exit status")
	}
	stderr := f.events.text(first, "stderr")
	outcome, _, ok := wslock.ParseResult([]byte(stderr), firstDomain, firstDone.Exit.Code)
	if !ok || outcome != wslock.OutcomePass || !strings.HasSuffix(stderr, wslock.FormatResult(firstDomain, wslock.OutcomePass, firstDone.Exit.Code, nil)) {
		t.Fatalf("first lock trailer outcome=%q ok=%v stderr=%q", outcome, ok, stderr)
	}
	cliCtx, cliCancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cliCancel()
	cli := exec.CommandContext(cliCtx, firstArgs[0], firstArgs[1:]...)
	cli.Dir = f.root
	cli.Env = append(append([]string{}, f.env...), "HOLDER_LOCK_PAYLOAD=env")
	cli.Stdin = strings.NewReader("release\n")
	var cliStdout, cliStderr bytes.Buffer
	cli.Stdout, cli.Stderr = &cliStdout, &cliStderr
	if err := cli.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != firstDone.Exit.Code {
			t.Fatalf("same-argv CLI run: %v stdout=%q stderr=%q", err, cliStdout.String(), cliStderr.String())
		}
	}
	cliOutcome, _, cliOK := wslock.ParseResult(cliStderr.Bytes(), firstDomain, firstDone.Exit.Code)
	if !cliOK || cliOutcome != outcome || !strings.Contains(cliStdout.String(), "ENV 0 0,1 2 1 normal") {
		t.Fatalf("same-argv CLI parity outcome=%q ok=%v stdout=%q stderr=%q", cliOutcome, cliOK, cliStdout.String(), cliStderr.String())
	}
}

func TestInProcessCoreHolderTERMKILLSOnlyTarget(t *testing.T) {
	f := newInProcessHolderFixture(t)
	first, _, _ := f.spawn(t, "term")
	// Wait for first to commit its slot before spawning second: under wslock's
	// admission protocol (internal/wslock/slots_concurrent_test.go, ca5df291e3),
	// a concurrent higher-ticket peer can commit slot 0 while first holds a
	// tentative claim on slot 0, blocking first until second exits.
	f.waitText(t, first, "READY")
	second, _, _ := f.spawn(t, "kill")
	f.waitText(t, second, "READY")
	if runtime.GOOS == "windows" {
		// The Core service admits only KILL on Windows: Service.signal validates
		// the name (wsholdergo platformSignal, process_windows.go) before routing
		// to any child, so TERM is refused without touching either child and
		// KILL is the only per-target signal to prove sibling isolation with.
		st := f.status(t, first)
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
		err := f.client.Signal(ctx, first, st.AttachmentEpoch, "TERM")
		cancel()
		var refused *core.Error
		if !errors.As(err, &refused) || refused.Code != "unsupported_signal" {
			t.Fatalf("Windows TERM=%v, want unsupported_signal refusal", err)
		}
		if got := f.status(t, first); got.State != "running" {
			t.Fatalf("refused TERM stopped target: %+v", got)
		}
		f.signal(t, first, "KILL")
		firstDone := f.waitState(t, first, "exited")
		if firstDone.Exit == nil || firstDone.Exit.Code != 1 || firstDone.Exit.Signal != "" {
			t.Fatalf("Windows first KILL status=%+v", firstDone.Exit)
		}
	} else {
		f.signal(t, first, "TERM")
		firstDone := f.waitState(t, first, "exited")
		if firstDone.Exit == nil || firstDone.Exit.Code == 0 || firstDone.Exit.Signal != "" {
			t.Fatalf("TERM status=%+v", firstDone.Exit)
		}
	}
	if got := f.status(t, second); got.State != "running" {
		t.Fatalf("signal stopped sibling: %+v", got)
	}
	f.signal(t, second, "KILL")
	secondDone := f.waitState(t, second, "exited")
	if secondDone.Exit == nil {
		t.Fatalf("KILL status=%+v", secondDone.Exit)
	}
	if runtime.GOOS == "windows" {
		if secondDone.Exit.Code != 1 || secondDone.Exit.Signal != "" {
			t.Fatalf("Windows KILL status=%+v", secondDone.Exit)
		}
	} else if secondDone.Exit.Signal != "KILL" {
		t.Fatalf("KILL status=%+v", secondDone.Exit)
	}
}

func launchInProcessHostedLock(t *testing.T, f *lockLifecycleFixture, exclusive bool) execjob.HostedView {
	t.Helper()
	req := f.request("stdin", "", "build")
	req.Environ = append(isolatedHolderLockEnv(t, f.root, filepath.Join(f.root, "config")), "HOSTED_LOCK_PAYLOAD=stdin")
	req.Lock.Exclusive = exclusive
	view, err := f.h.Launch(context.Background(), nil, req)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestInProcessCoreHolderHostedStopQueued(t *testing.T) {
	f := newLockLifecycleFixture(t)
	running := launchInProcessHostedLock(t, f, true)
	f.entered(t, running.ID)
	queued := launchInProcessHostedLock(t, f, false)
	f.state(t, queued.ID, "queued", 1)
	if _, err := f.h.Stop("lead", queued.ID); err != nil {
		t.Fatalf("Hosted.Stop queued lock: %v", err)
	}
	wstestutil.Wait(t, "Hosted.Stop ends queued lock", func() (bool, string) {
		view, err := f.h.Get("lead", queued.ID)
		return err == nil && view.State == execjob.HostedStopped, fmt.Sprintf("%+v %v", view, err)
	})
	if view, err := f.h.Get("lead", running.ID); err != nil || view.State != execjob.HostedRunning {
		t.Fatalf("Hosted.Stop queued sibling=%+v err=%v", view, err)
	}
	f.release(t, running.ID)
}

func TestInProcessCoreHolderNativeFallbackMismatch(t *testing.T) {
	f := newInProcessHolderFixture(t)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	defer cancel()
	id, err := f.client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	env := append([]string{}, f.env...)
	env = append(env, "HOLDER_LOCK_PAYLOAD=native")
	args := f.lockArgs(uuid.NewString())
	args[0] = buildDashboardTestBin(t, "0.0.0-inprocess-mismatch")
	st, err := f.client.Spawn(ctx, core.SpawnSpec{ChildID: id, Kind: "exec", Argv: args, Cwd: f.root, Env: env, Mode: "pipe"})
	if err != nil {
		t.Fatal(err)
	}
	if st.PID == f.record.PID {
		t.Fatalf("mismatched image unexpectedly used in-process holder PID=%d", st.PID)
	}
	f.waitText(t, id, "READY")
	f.waitState(t, id, "exited")
}

func TestInProcessCoreHolderProbeUnreachableTrailer(t *testing.T) {
	f := newInProcessHolderFixture(t)
	profiles, err := json.Marshal(map[string]wslockremote.Profile{"unreachable": {Host: "127.0.0.1", Port: 1}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{wslockremote.ProfilesConfigKey: string(profiles)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.config, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	id, err := f.client.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	domain := uuid.NewString()
	args := []string{f.bin, "lock", "probe", "--profile", "unreachable", "--timeout-sec", "1", "--domain", domain, "--", os.Args[0]}
	env := append([]string{}, f.env...)
	env = append(env, "HOLDER_LOCK_PAYLOAD=probe")
	st, err := f.client.Spawn(ctx, core.SpawnSpec{ChildID: id, Kind: "exec", Argv: args, Cwd: f.root, Env: env, Mode: "pipe"})
	if err != nil {
		t.Fatal(err)
	}
	if st.PID != f.record.PID {
		t.Fatalf("probe PID=%d, holder PID=%d", st.PID, f.record.PID)
	}
	finished := f.waitState(t, id, "exited")
	if finished.Exit == nil {
		t.Fatal("probe has no exit status")
	}
	stderr := f.events.text(id, "stderr")
	result, ok := wslockremote.ParseProbeResult([]byte(stderr), domain, finished.Exit.Code)
	if !ok || result.Outcome != wslock.OutcomeFail {
		t.Fatalf("unreachable probe trailer=%+v ok=%v stderr=%q", result, ok, stderr)
	}
	if !strings.Contains(stderr, "ws-mcp probe["+domain+"]:") {
		t.Fatalf("probe trailer missing from stderr: %q", stderr)
	}
}

func TestInProcessCoreAndPTYStopAllFenced(t *testing.T) {
	f := newLockLifecycleFixture(t)
	running := launchInProcessHostedLock(t, f, true)
	f.entered(t, running.ID)
	queued := launchInProcessHostedLock(t, f, false)
	f.state(t, queued.ID, "queued", 1)
	// Read the durable job identities after handoff to the real Core holder.
	running, err := f.h.Get("lead", running.ID)
	if err != nil {
		t.Fatal(err)
	}
	queued, err = f.h.Get("lead", queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, entry := range append(isolatedHolderLockEnv(t, f.root, filepath.Join(f.root, "config")), "HOLDER_LOCK_PAYLOAD=stopall") {
		key, value, _ := strings.Cut(entry, "=")
		env[key] = value
	}
	ptyID, err := f.hub.Launch([]byte(`{"kind":"terminal"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.hub.Spawn(ptyID, wsholder.SpawnSpec{Argv: []string{os.Args[0], "-test.run=^TestHolderLockPayloadFixture$", "--"}, Cwd: f.root, Env: env, Mode: "pty", Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	ids := []string{running.HolderID, queued.HolderID, ptyID}
	seen := map[string]int{}
	listing := f.hub.List()
	for _, info := range listing.Holders {
		seen[info.ID]++
	}
	for _, id := range ids {
		if id == "" || seen[id] != 1 {
			t.Fatalf("listing=%+v ids=%v", listing, ids)
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	defer cancel()
	coreEntries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: f.root})
	if err != nil || len(coreEntries) != 1 {
		t.Fatalf("Core census=%+v %v", coreEntries, err)
	}
	if running.PID != coreEntries[0].Record.PID || queued.PID != running.PID {
		t.Fatalf("jobs are not in process: running=%+v queued=%+v", running, queued)
	}
	result, release := f.hub.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("StopAllFenced survivors=%+v", result.Remaining)
	}
	stopped := map[string]int{}
	for _, id := range result.Stopped {
		stopped[id]++
	}
	for _, id := range ids {
		if stopped[id] != 1 {
			t.Fatalf("stopped=%v wanted=%v", result.Stopped, ids)
		}
	}
	wstestutil.Wait(t, "Core and PTY discovery empty after StopAllFenced", func() (bool, string) {
		c, ce := core.Discover(ctx, core.DiscoveryOptions{CacheDir: f.root})
		p, pe := core.Discover(ctx, core.DiscoveryOptions{CacheDir: f.root, Kind: "pty"})
		return ce == nil && pe == nil && len(c) == 0 && len(p) == 0, fmt.Sprintf("core=%v pty=%v errs=%v/%v", c, p, ce, pe)
	})
}
