//go:build windows

package wslock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func isolatedAnchorTestEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	home := t.TempDir()
	tmp := t.TempDir()
	localAppData := filepath.Join(home, "AppData", "Local")
	appData := filepath.Join(home, "AppData", "Roaming")
	xdgConfig := filepath.Join(home, ".config")
	xdgCache := filepath.Join(home, ".cache")
	xdgData := filepath.Join(home, ".local", "share")
	for _, dir := range []string{localAppData, appData, xdgConfig, xdgCache, xdgData} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	sysRoot := filepath.Dir(sysDir)
	vol := filepath.VolumeName(sysRoot)
	env := []string{
		"SystemRoot=" + sysRoot,
		"WINDIR=" + sysRoot,
		"SystemDrive=" + vol,
		"COMSPEC=" + filepath.Join(sysDir, "cmd.exe"),
		"PATH=" + sysDir,
		"PATHEXT=.COM;.EXE;.BAT;.CMD",
		"HOME=" + home,
		"USERPROFILE=" + home,
		"LOCALAPPDATA=" + localAppData,
		"APPDATA=" + appData,
		"XDG_CONFIG_HOME=" + xdgConfig,
		"XDG_CACHE_HOME=" + xdgCache,
		"XDG_DATA_HOME=" + xdgData,
		"TEMP=" + tmp,
		"TMP=" + tmp,
		"TMPDIR=" + tmp,
	}
	return append(env, extra...)
}

func TestWindowsAnchorHelperProcess(t *testing.T) {
	if os.Getenv("WSLOCK_ANCHOR_TEST_HELPER") != "1" {
		return
	}
	mode := os.Getenv("WSLOCK_ANCHOR_HELPER_MODE")
	switch mode {
	case "env_exit":
		if marker := os.Getenv("WSLOCK_ANCHOR_MARKER"); marker != "" {
			if err := os.WriteFile(marker, []byte("ran"), 0o644); err != nil {
				os.Exit(8)
			}
		}
		if stdinBytes, err := io.ReadAll(os.Stdin); err == nil && len(stdinBytes) > 0 {
			_, _ = os.Stderr.Write(stdinBytes)
		}
		wd, _ := os.Getwd()
		fmt.Printf("%s\n%s\n%s\n", os.Getenv("WSLOCK_ANCHOR_ENV_PROBE"), wd, os.Args[0])
		os.Exit(7)
	case "marker":
		if marker := os.Getenv("WSLOCK_ANCHOR_MARKER"); marker != "" {
			_ = os.WriteFile(marker, []byte("ran"), 0o644)
		}
		os.Exit(0)
	case "print_pid":
		fmt.Printf("%d\n", os.Getpid())
		os.Exit(0)
	case "sleep_forever":
		// Stay alive until the owning Job Object terminates this process.
		// An empty select can trigger the Go runtime deadlock detector when
		// launched directly without -test.timeout.
		_, err := windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE)
		t.Fatalf("unexpected return from process lifetime wait: %v", err)
	case "spawn_child":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		child := exec.Command(exe, "-test.run=^TestWindowsAnchorHelperProcess$")
		child.Env = append(os.Environ(),
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=sleep_forever",
		)
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Printf("%d\n", child.Process.Pid)
		os.Exit(0)
	case "caller_death_owner":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		id := uuid.NewString()
		anchor, _, err := StartAnchor(id, AnchorSpec{
			Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
			Dir:  os.TempDir(),
			Env: append(os.Environ(),
				"WSLOCK_ANCHOR_TEST_HELPER=1",
				"WSLOCK_ANCHOR_HELPER_MODE=sleep_forever",
			),
		}, StartDomainOptions{})
		if err != nil {
			os.Exit(3)
		}
		if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
			_ = anchor.Close()
			os.Exit(4)
		}
		wa := anchor.(*windowsAnchor)
		fmt.Printf("%s %d %d\n", id, anchor.Identity().PID, wa.payloadCmd.Process.Pid)
		select {}
	default:
		os.Exit(0)
	}
}

func TestWindowsResolveAnchorPath(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	subExe := filepath.Join(subDir, "tool.exe")
	if err := os.WriteFile(subExe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	binCmd := filepath.Join(binDir, "mytool.cmd")
	if err := os.WriteFile(binCmd, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dotExe := filepath.Join(dir, "mytool.exe")
	if err := os.WriteFile(dotExe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Relative path with separator resolves against dir and returns absolute path.
	got, err := resolveAnchorPath(`sub\tool`, dir, []string{"PATHEXT=.EXE;.CMD"})
	if err != nil {
		t.Fatalf("resolveAnchorPath relative with PATHEXT: %v", err)
	}
	if !filepath.IsAbs(got) || !strings.EqualFold(got, subExe) {
		t.Fatalf("got %q, want %q", got, subExe)
	}

	// Bare name in dir without NoDefaultCurrentDirectoryInExePath returns ErrDot.
	_, err = resolveAnchorPath("mytool", dir, []string{"Path=" + binDir, "pathext=.EXE;.CMD"})
	if !errors.Is(err, exec.ErrDot) {
		t.Fatalf("expected ErrDot, got %v", err)
	}

	// With NoDefaultCurrentDirectoryInExePath (case-insensitive), resolves from PATH.
	got, err = resolveAnchorPath("mytool", dir, []string{
		"Path=" + binDir,
		"pathext=.EXE;.CMD",
		"nodefaultcurrentdirectoryinexepath=1",
	})
	if err != nil {
		t.Fatalf("resolveAnchorPath with NoDefaultCurrentDirectoryInExePath: %v", err)
	}
	if !filepath.IsAbs(got) || !strings.EqualFold(got, binCmd) {
		t.Fatalf("got %q, want %q", got, binCmd)
	}

	// Missing command returns exec.ErrNotFound.
	_, err = resolveAnchorPath("definitely-missing-wslock-bin", dir, []string{"PATH=" + binDir})
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Empty or NUL command returns *exec.Error.
	var execErr *exec.Error
	if _, err = resolveAnchorPath("", dir, nil); !errors.As(err, &execErr) {
		t.Fatalf("expected *exec.Error for empty command, got %v", err)
	}
}

func TestWindowsAnchorAdmitEnvAndExitCode(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	tmpDir := t.TempDir()
	workDir := filepath.Join(tmpDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(tmpDir, "admitted.marker")
	inPath := filepath.Join(tmpDir, "stdin.txt")
	if err := os.WriteFile(inPath, []byte("stdin-pass"), 0o644); err != nil {
		t.Fatal(err)
	}
	inFile, err := os.Open(inPath)
	if err != nil {
		t.Fatal(err)
	}
	defer inFile.Close()
	outPath := filepath.Join(tmpDir, "stdout.txt")
	outFile, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()
	errPath := filepath.Join(tmpDir, "stderr.txt")
	errFile, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	defer errFile.Close()

	env := isolatedAnchorTestEnv(t,
		"WSLOCK_ANCHOR_TEST_HELPER=1",
		"WSLOCK_ANCHOR_HELPER_MODE=env_exit",
		"WSLOCK_ANCHOR_MARKER="+markerPath,
	)
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = kv + string(os.PathListSeparator) + filepath.Dir(exe)
			break
		}
	}

	spec := AnchorSpec{
		Argv:   []string{filepath.Base(exe), "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:    workDir,
		Env:    env,
		Stdin:  inFile,
		Stdout: outFile,
		Stderr: errFile,
	}

	anchor, notice, err := StartAnchor(id, spec, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	wa := anchor.(*windowsAnchor)
	if _, statErr := os.Stat(markerPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("marker file must not exist while queued: %v", statErr)
	}

	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	var imgBuf [windows.MAX_PATH]uint16
	imgLen := uint32(len(imgBuf))
	if err := windows.QueryFullProcessImageName(wa.proc, 0, &imgBuf[0], &imgLen); err != nil {
		t.Fatalf("QueryFullProcessImageName: %v", err)
	}
	gotImg := windows.UTF16ToString(imgBuf[:imgLen])
	wantImg := filepath.Join(sysDir, "cmd.exe")
	if !strings.EqualFold(gotImg, wantImg) {
		t.Fatalf("anchor image = %q, want %q", gotImg, wantImg)
	}
	if anchor.Probe() != Alive {
		t.Fatalf("expected Alive probe before Admit, got %v", anchor.Probe())
	}
	empty, err := anchor.Empty()
	if err != nil || empty {
		t.Fatalf("expected non-empty job before Admit, empty=%v err=%v", empty, err)
	}

	if inNamed, err := isProcessInJob(wa.proc, wa.job); err != nil || !inNamed {
		t.Fatalf("anchor not in named job: inNamed=%v err=%v", inNamed, err)
	}
	if inSub, err := isProcessInJob(wa.proc, wa.subJob); err != nil || !inSub {
		t.Fatalf("anchor not in sub-job: inSub=%v err=%v", inSub, err)
	}

	peer, err := OpenDomain(anchor.Identity())
	if err != nil {
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()
	if peer.Probe() != Alive {
		t.Fatalf("peer expected Alive before Admit, got %v", peer.Probe())
	}

	if err := anchor.Admit(context.Background(), StartGatePayload{
		Env: map[string]string{"WSLOCK_ANCHOR_ENV_PROBE": "admitted-ok"},
	}); err != nil {
		t.Fatalf("Admit: %v", err)
	}

	waitErr := anchor.Wait()
	code, ok := AnchorExitCode(waitErr)
	if !ok || code != 7 {
		t.Fatalf("Wait() = %v (code=%d, ok=%v), want code 7", waitErr, code, ok)
	}

	_ = outFile.Close()
	_ = errFile.Close()
	if _, statErr := os.Stat(markerPath); statErr != nil {
		t.Fatalf("marker file missing after Admit: %v", statErr)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	if len(lines) != 3 {
		t.Fatalf("stdout lines = %q, want 3 lines", string(data))
	}
	if lines[0] != "admitted-ok" {
		t.Fatalf("env probe = %q, want %q", lines[0], "admitted-ok")
	}
	if !strings.EqualFold(lines[1], workDir) {
		t.Fatalf("payload Dir = %q, want %q", lines[1], workDir)
	}
	if !strings.EqualFold(lines[2], exe) {
		t.Fatalf("payload argv[0] = %q, want %q", lines[2], exe)
	}
	stderrData, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(stderrData) != "stdin-pass" {
		t.Fatalf("stderr = %q, want %q", string(stderrData), "stdin-pass")
	}

	if err := anchor.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wstestutil.Wait(t, "peer observes anchor dead after Close", func() (bool, string) {
		return peer.Probe() == Dead, fmt.Sprintf("probe=%v", peer.Probe())
	})
}

func TestWindowsAnchorPayloadContainmentAndFence(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	spec := AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=sleep_forever",
		),
	}

	anchor, notice, err := StartAnchor(id, spec, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
		t.Fatalf("Admit: %v", err)
	}

	// Abort after Admit is a no-op and must not kill the payload.
	if err := anchor.Abort(); err != nil {
		t.Fatalf("Abort after Admit: %v", err)
	}

	wa := anchor.(*windowsAnchor)
	payloadPID := uint32(wa.payloadCmd.Process.Pid)
	payloadHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, payloadPID)
	if err != nil {
		t.Fatalf("OpenProcess payload: %v", err)
	}
	defer windows.CloseHandle(payloadHandle)

	if inNamed, err := isProcessInJob(payloadHandle, wa.job); err != nil || !inNamed {
		t.Fatalf("payload not in named job: inNamed=%v err=%v", inNamed, err)
	}
	if inSub, err := isProcessInJob(payloadHandle, wa.subJob); err != nil || !inSub {
		t.Fatalf("payload not in sub-job: inSub=%v err=%v", inSub, err)
	}
	if st, qErr := queryEcoQoSState(payloadHandle); qErr == nil {
		if st.ControlMask&processPowerThrottlingExecSpeed == 0 || st.StateMask&processPowerThrottlingExecSpeed != 0 {
			t.Fatalf("payload EcoQoS not opted out: %+v", st)
		}
	}

	peer, err := OpenDomain(anchor.Identity())
	if err != nil {
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()

	var waitErr error
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		waitErr = anchor.Wait()
	}()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := peer.Fence(ctx); err != nil {
		t.Fatalf("peer.Fence: %v", err)
	}

	wstestutil.WaitSignal(t, "Wait returns after Fence", waitDone)
	if code, ok := AnchorExitCode(waitErr); !ok || code == 0 {
		t.Fatalf("expected non-zero exit after Fence, got err=%v code=%d ok=%v", waitErr, code, ok)
	}
	empty, err := peer.Empty()
	if err != nil || !empty {
		t.Fatalf("expected empty domain after Fence, empty=%v err=%v", empty, err)
	}
}

func TestWindowsAnchorAbort125(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	markerPath := filepath.Join(t.TempDir(), "aborted.marker")
	anchor, notice, err := StartAnchor(id, AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=marker",
			"WSLOCK_ANCHOR_MARKER="+markerPath,
		),
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	if err := anchor.Abort(); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if err := anchor.Abort(); err != nil {
		t.Fatalf("second Abort: %v", err)
	}
	if err := anchor.Admit(context.Background(), StartGatePayload{}); err == nil {
		t.Fatal("expected Admit after Abort to fail")
	}

	err = anchor.Wait()
	var anchorExit *AnchorExitError
	if !errors.As(err, &anchorExit) || anchorExit.Code != 125 {
		t.Fatalf("Wait() = %v, want *AnchorExitError{Code: 125}", err)
	}
	if code, ok := AnchorExitCode(err); !ok || code != 125 {
		t.Fatalf("AnchorExitCode = (%d, %v), want (125, true)", code, ok)
	}
	if anchor.Probe() != Dead {
		t.Fatalf("expected Dead probe after Abort+Wait, got %v", anchor.Probe())
	}
	if _, statErr := os.Stat(markerPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("aborted payload must never run, marker stat=%v", statErr)
	}
}

func TestWindowsAnchorQueuedOpenDomainFence(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env:  isolatedAnchorTestEnv(t),
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	peer, err := OpenDomain(anchor.Identity())
	if err != nil {
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()

	if peer.Probe() != Alive {
		t.Fatalf("expected Alive queued peer, got %v", peer.Probe())
	}
	if empty, err := peer.Empty(); err != nil || empty {
		t.Fatalf("expected non-empty queued domain, empty=%v err=%v", empty, err)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := peer.Fence(ctx); err != nil {
		t.Fatalf("queued peer.Fence: %v", err)
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("expected empty domain after queued Fence, empty=%v err=%v", empty, err)
	}
	if peer.Probe() != Dead {
		t.Fatalf("expected Dead probe after queued Fence, got %v", peer.Probe())
	}
	if code, ok := AnchorExitCode(anchor.Wait()); !ok || code == 0 {
		t.Fatalf("expected non-zero AnchorExitCode after queued Fence, got (%d, %v)", code, ok)
	}
}

func TestWindowsAnchorLookupFailure127(t *testing.T) {
	id := uuid.NewString()
	errPath := filepath.Join(t.TempDir(), "stderr.txt")
	errFile, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	defer errFile.Close()

	const missingName = "definitely-missing-wslock-anchor-exe"
	_, wantLookErr := exec.LookPath(missingName)
	if wantLookErr == nil {
		t.Fatalf("unexpectedly found %q on host PATH", missingName)
	}

	anchor, notice, err := StartAnchor(id, AnchorSpec{
		Argv:   []string{missingName},
		Dir:    t.TempDir(),
		Env:    isolatedAnchorTestEnv(t),
		Stderr: errFile,
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	admitErr := anchor.Admit(context.Background(), StartGatePayload{})
	if !errors.Is(admitErr, exec.ErrNotFound) || admitErr.Error() != wantLookErr.Error() {
		t.Fatalf("Admit lookup err = %v, want %v", admitErr, wantLookErr)
	}

	waitErr := anchor.Wait()
	var anchorExit *AnchorExitError
	if !errors.As(waitErr, &anchorExit) || anchorExit.Code != 127 {
		t.Fatalf("Wait() = %v, want *AnchorExitError{Code: 127}", waitErr)
	}
	if code, ok := AnchorExitCode(waitErr); !ok || code != 127 {
		t.Fatalf("AnchorExitCode = (%d, %v), want (127, true)", code, ok)
	}

	_ = errFile.Close()
	data, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != wantLookErr.Error()+"\n" {
		t.Fatalf("stderr = %q, want %q", string(data), wantLookErr.Error()+"\n")
	}
}

func TestWindowsAnchorSubJobKillOnClose(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	anchor, notice, err := StartAnchor(id, AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=sleep_forever",
		),
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}

	if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
		_ = anchor.Close()
		t.Fatalf("Admit: %v", err)
	}

	wa := anchor.(*windowsAnchor)
	payloadPID := uint32(wa.payloadCmd.Process.Pid)
	payloadHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, payloadPID)
	if err != nil {
		_ = anchor.Close()
		t.Fatalf("OpenProcess payload: %v", err)
	}
	defer windows.CloseHandle(payloadHandle)

	peer, err := OpenDomain(anchor.Identity())
	if err != nil {
		_ = anchor.Close()
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()

	if err := anchor.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	wstestutil.Wait(t, "sub-job KILL_ON_JOB_CLOSE terminates payload", func() (bool, string) {
		state, waitErr := windows.WaitForSingleObject(payloadHandle, 0)
		return waitErr == nil && state == uint32(windows.WAIT_OBJECT_0), fmt.Sprintf("state=%d err=%v", state, waitErr)
	})
	wstestutil.Wait(t, "peer observes domain empty after Close", func() (bool, string) {
		empty, emptyErr := peer.Empty()
		return emptyErr == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, emptyErr)
	})
}

func TestWindowsAnchorNilStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	anchor, notice, err := StartAnchor(id, AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
		),
	}, StartDomainOptions{JobBreakaway: true})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if err := anchor.Wait(); err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}
}

func TestWindowsAnchorNestedDescendantIOCPAndAccounting(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	outPath := filepath.Join(t.TempDir(), "child_pid.txt")
	outFile, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()

	anchor, notice, err := StartAnchor(id, AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=spawn_child",
		),
		Stdout: outFile,
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if err := anchor.Wait(); err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}
	_ = outFile.Close()

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var childPID uint32
	if _, err := fmt.Sscan(strings.TrimSpace(string(raw)), &childPID); err != nil || childPID == 0 {
		t.Fatalf("parse child PID from %q: pid=%d err=%v", string(raw), childPID, err)
	}

	childHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, childPID)
	if err != nil {
		t.Fatalf("OpenProcess descendant %d: %v", childPID, err)
	}
	defer windows.CloseHandle(childHandle)

	wa := anchor.(*windowsAnchor)
	if inNamed, err := isProcessInJob(childHandle, wa.job); err != nil || !inNamed {
		t.Fatalf("descendant not in named job: inNamed=%v err=%v", inNamed, err)
	}
	if inSub, err := isProcessInJob(childHandle, wa.subJob); err != nil || !inSub {
		t.Fatalf("descendant not in sub-job: inSub=%v err=%v", inSub, err)
	}
	if _, qErr := queryEcoQoSState(childHandle); qErr == nil {
		wstestutil.Wait(t, "IOCP descendant EcoQoS opt-out on grandchild", func() (bool, string) {
			st, err := queryEcoQoSState(childHandle)
			if err != nil {
				return false, fmt.Sprintf("queryEcoQoSState err=%v", err)
			}
			ok := st.ControlMask&processPowerThrottlingExecSpeed != 0 && st.StateMask&processPowerThrottlingExecSpeed == 0
			return ok, fmt.Sprintf("state=%+v", st)
		})
	}

	peer, err := OpenDomain(anchor.Identity())
	if err != nil {
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()

	empty, err := peer.Empty()
	if err != nil || empty {
		t.Fatalf("expected non-empty job with surviving descendant, empty=%v err=%v", empty, err)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := peer.Fence(ctx); err != nil {
		t.Fatalf("peer.Fence: %v", err)
	}
	empty, err = peer.Empty()
	if err != nil || !empty {
		t.Fatalf("expected empty job after Fence, empty=%v err=%v", empty, err)
	}
}

func TestWindowsAnchorCallerDeathKillsDomain(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	caller := exec.Command(exe, "-test.run=^TestWindowsAnchorHelperProcess$")
	caller.Env = isolatedAnchorTestEnv(t,
		"WSLOCK_ANCHOR_TEST_HELPER=1",
		"WSLOCK_ANCHOR_HELPER_MODE=caller_death_owner",
	)
	stdout, err := caller.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatalf("start caller helper: %v", err)
	}
	defer func() {
		if caller.Process != nil {
			_ = caller.Process.Kill()
		}
		_ = caller.Wait()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read caller helper output: %v", err)
	}
	var id string
	var anchorPID, payloadPID uint32
	if _, err := fmt.Sscan(strings.TrimSpace(line), &id, &anchorPID, &payloadPID); err != nil {
		t.Fatalf("parse %q: %v", line, err)
	}

	anchorHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, anchorPID)
	if err != nil {
		t.Fatalf("OpenProcess anchor %d: %v", anchorPID, err)
	}
	defer windows.CloseHandle(anchorHandle)

	payloadHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, payloadPID)
	if err != nil {
		t.Fatalf("OpenProcess payload %d: %v", payloadPID, err)
	}
	defer windows.CloseHandle(payloadHandle)

	peer, err := OpenDomain(Identity{PID: int(anchorPID), Start: 1, Domain: id})
	if err != nil {
		t.Fatalf("OpenDomain: %v", err)
	}
	defer peer.Close()

	// Kill the caller process directly; sub-job KILL_ON_JOB_CLOSE must terminate both.
	if err := caller.Process.Kill(); err != nil {
		t.Fatalf("kill caller: %v", err)
	}
	_ = caller.Wait()

	wstestutil.Wait(t, "caller death terminates anchor", func() (bool, string) {
		state, waitErr := windows.WaitForSingleObject(anchorHandle, 0)
		return waitErr == nil && state == uint32(windows.WAIT_OBJECT_0), fmt.Sprintf("state=%d err=%v", state, waitErr)
	})
	wstestutil.Wait(t, "caller death terminates payload", func() (bool, string) {
		state, waitErr := windows.WaitForSingleObject(payloadHandle, 0)
		return waitErr == nil && state == uint32(windows.WAIT_OBJECT_0), fmt.Sprintf("state=%d err=%v", state, waitErr)
	})
	wstestutil.Wait(t, "named job empty after caller death", func() (bool, string) {
		empty, emptyErr := peer.Empty()
		return emptyErr == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, emptyErr)
	})
}

func TestWindowsAnchorSuspendedNeverResumedAndAccidentalResume125(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
		Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:  t.TempDir(),
		Env:  isolatedAnchorTestEnv(t),
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	defer anchor.Close()

	wa := anchor.(*windowsAnchor)
	prevSuspend, err := probeThreadSuspendCount(uint32(wa.identity.PID))
	if err != nil {
		t.Fatalf("probeThreadSuspendCount: %v", err)
	}
	if prevSuspend == 0 {
		t.Fatalf("expected anchor thread to be suspended (suspend count >= 1), got 0")
	}

	// If the anchor cmd.exe were ever accidentally resumed, /d /c exit 125 exits 125.
	if err := resumeSuspendedProcess(uint32(wa.identity.PID), wa.proc); err != nil {
		t.Fatalf("resumeSuspendedProcess: %v", err)
	}
	waitErr := anchor.Wait()
	if code, ok := AnchorExitCode(waitErr); !ok || code != 125 {
		t.Fatalf("accidental resume Wait() = %v (code=%d, ok=%v), want 125", waitErr, code, ok)
	}
}

var procSuspendThread = modKernel32.NewProc("SuspendThread")

func probeThreadSuspendCount(pid uint32) (uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snap)

	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	if err := windows.Thread32First(snap, &te); err != nil {
		return 0, err
	}
	for {
		if te.OwnerProcessID == pid {
			th, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
			if openErr != nil {
				return 0, openErr
			}
			r0, _, e1 := procSuspendThread.Call(uintptr(th))
			_, _ = windows.ResumeThread(th)
			_ = windows.CloseHandle(th)
			if int32(r0) == -1 {
				return 0, e1
			}
			return uint32(r0), nil
		}
		te.Size = uint32(unsafe.Sizeof(te))
		if err := windows.Thread32Next(snap, &te); err != nil {
			return 0, err
		}
	}
}

func TestWindowsAnchorSubJobBreakawayMirror(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, breakaway := range []bool{false, true} {
		t.Run(fmt.Sprintf("breakaway=%v", breakaway), func(t *testing.T) {
			anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
				Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
				Dir:  t.TempDir(),
				Env:  isolatedAnchorTestEnv(t),
			}, StartDomainOptions{JobBreakaway: breakaway})
			if err != nil {
				t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
			}
			defer anchor.Close()

			wa := anchor.(*windowsAnchor)
			var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
			if err := windows.QueryInformationJobObject(
				wa.subJob,
				windows.JobObjectExtendedLimitInformation,
				uintptr(unsafe.Pointer(&limits)),
				uint32(unsafe.Sizeof(limits)),
				nil,
			); err != nil {
				t.Fatalf("QueryInformationJobObject(subJob): %v", err)
			}
			want := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE)
			if breakaway {
				want |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
			}
			if limits.BasicLimitInformation.LimitFlags != want {
				t.Fatalf("subJob LimitFlags = %#x, want %#x", limits.BasicLimitInformation.LimitFlags, want)
			}
		})
	}
}

func TestWindowsAnchorInvalidExecutable126(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.exe")
	if err := os.WriteFile(path, []byte("not PE"), 0700); err != nil {
		t.Fatal(err)
	}
	anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{Argv: []string{path}, Dir: dir, Env: isolatedAnchorTestEnv(t)}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v notice=%s", err, notice)
	}
	defer anchor.Close()
	var start *PayloadStartError
	if err := anchor.Admit(context.Background(), StartGatePayload{}); !errors.As(err, &start) {
		t.Fatalf("Admit=%v", err)
	}
	if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 126 {
		t.Fatalf("exit=%d,%v", code, ok)
	}
}

func TestWindowsAnchorPayloadPIDLifecycle(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("success_differs_from_stub_and_retains_after_exit", func(t *testing.T) {
		tmpDir := t.TempDir()
		outPath := filepath.Join(tmpDir, "stdout.txt")
		outFile, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer outFile.Close()

		env := isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=print_pid",
		)
		spec := AnchorSpec{
			Argv:   []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
			Dir:    tmpDir,
			Env:    env,
			Stdout: outFile,
		}
		anchor, notice, err := StartAnchor(uuid.NewString(), spec, StartDomainOptions{})
		if err != nil {
			t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
		}
		defer anchor.Close()

		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("pre-admission PayloadPID = %d, want 0", got)
		}
		stubPID := anchor.Identity().PID
		if stubPID <= 0 {
			t.Fatalf("Identity().PID = %d, want > 0", stubPID)
		}

		if err := anchor.Admit(context.Background(), StartGatePayload{}); err != nil {
			t.Fatalf("Admit: %v", err)
		}
		admittedPID := anchor.PayloadPID()
		if admittedPID <= 0 {
			t.Fatalf("post-admission PayloadPID = %d, want > 0", admittedPID)
		}
		if admittedPID == stubPID {
			t.Fatalf("post-admission PayloadPID %d == suspended stub Identity().PID %d, want distinct PID", admittedPID, stubPID)
		}

		if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 0 {
			t.Fatalf("Wait() exit = %d,%v, want 0", code, ok)
		}
		if afterExit := anchor.PayloadPID(); afterExit != admittedPID {
			t.Fatalf("post-exit PayloadPID = %d, want retained %d", afterExit, admittedPID)
		}

		_ = outFile.Close()
		data, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		childPID, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || childPID != admittedPID {
			t.Fatalf("child stdout PID = %q (err=%v), want %d", string(data), err, admittedPID)
		}
	})

	t.Run("abort", func(t *testing.T) {
		anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
			Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
			Dir:  t.TempDir(),
			Env: isolatedAnchorTestEnv(t,
				"WSLOCK_ANCHOR_TEST_HELPER=1",
				"WSLOCK_ANCHOR_HELPER_MODE=print_pid",
			),
		}, StartDomainOptions{})
		if err != nil {
			t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
		}
		defer anchor.Close()

		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("pre-abort PayloadPID = %d, want 0", got)
		}
		if err := anchor.Abort(); err != nil {
			t.Fatalf("Abort: %v", err)
		}
		if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 125 {
			t.Fatalf("Wait() exit = %d,%v, want 125", code, ok)
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("post-abort PayloadPID = %d, want 0", got)
		}
		if err := anchor.Admit(context.Background(), StartGatePayload{}); err == nil {
			t.Fatal("Admit after Abort succeeded, want error")
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("PayloadPID after failed post-abort Admit = %d, want 0", got)
		}
	})

	t.Run("lookup_failure_127", func(t *testing.T) {
		dir := t.TempDir()
		anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
			Argv: []string{"definitely-missing-wslock-anchor-bin"},
			Dir:  dir,
			Env:  isolatedAnchorTestEnv(t),
		}, StartDomainOptions{})
		if err != nil {
			t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
		}
		defer anchor.Close()

		if err := anchor.Admit(context.Background(), StartGatePayload{}); !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("Admit = %v, want exec.ErrNotFound", err)
		}
		if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 127 {
			t.Fatalf("Wait() exit = %d,%v, want 127", code, ok)
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("PayloadPID after lookup failure = %d, want 0", got)
		}
	})

	t.Run("start_failure_126", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.exe")
		if err := os.WriteFile(path, []byte("not PE"), 0o700); err != nil {
			t.Fatal(err)
		}
		anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
			Argv: []string{path},
			Dir:  dir,
			Env:  isolatedAnchorTestEnv(t),
		}, StartDomainOptions{})
		if err != nil {
			t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
		}
		defer anchor.Close()

		var startErr *PayloadStartError
		if err := anchor.Admit(context.Background(), StartGatePayload{}); !errors.As(err, &startErr) {
			t.Fatalf("Admit = %v, want *PayloadStartError", err)
		}
		if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 126 {
			t.Fatalf("Wait() exit = %d,%v, want 126", code, ok)
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("PayloadPID after start failure = %d, want 0", got)
		}
	})

	t.Run("invalid_env_overlay", func(t *testing.T) {
		anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
			Argv: []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
			Dir:  t.TempDir(),
			Env: isolatedAnchorTestEnv(t,
				"WSLOCK_ANCHOR_TEST_HELPER=1",
				"WSLOCK_ANCHOR_HELPER_MODE=print_pid",
			),
		}, StartDomainOptions{})
		if err != nil {
			t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
		}
		defer anchor.Close()

		if err := anchor.Admit(context.Background(), StartGatePayload{Env: map[string]string{"BAD=KEY": "x"}}); err == nil {
			t.Fatal("Admit accepted invalid env key")
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("PayloadPID after invalid env = %d, want 0", got)
		}
		if err := anchor.Abort(); err != nil {
			t.Fatalf("Abort: %v", err)
		}
		if code, ok := AnchorExitCode(anchor.Wait()); !ok || code != 125 {
			t.Fatalf("Wait() exit = %d,%v, want 125", code, ok)
		}
		if got := anchor.PayloadPID(); got != 0 {
			t.Fatalf("PayloadPID after abort = %d, want 0", got)
		}
	})
}
