package wssplash

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEventStagesAndLabels(t *testing.T) {
	wantStages := []struct {
		stage string
		seq   int
		label string
	}{
		{StageLock, 1, "Acquiring daemon lock"},
		{StageMetadata, 2, "Loading workspace metadata"},
		{StageSubsystems, 3, "Initializing subsystems"},
		{StageAgents, 4, "Reattaching sessions"},
		{StageServer, 5, "Starting dashboard server"},
		{StageIndex, 6, "Refreshing session index"},
		{StageReady, 7, "Ready"},
	}

	if len(wantStages) != TotalStages {
		t.Fatalf("expected %d canonical stages, got %d", TotalStages, len(wantStages))
	}

	for _, tc := range wantStages {
		ev, ok := EventForStage(tc.stage)
		if !ok {
			t.Fatalf("EventForStage(%q): ok=false, want true", tc.stage)
		}
		if ev.Stage != tc.stage || ev.Seq != tc.seq || ev.Total != TotalStages {
			t.Fatalf("EventForStage(%q) = %+v, want seq=%d total=%d", tc.stage, ev, tc.seq, TotalStages)
		}
		if got := LabelForStage(tc.stage); got != tc.label {
			t.Fatalf("LabelForStage(%q) = %q, want %q", tc.stage, got, tc.label)
		}
	}

	for _, unknown := range []string{"", "unknown", "LOCK", "boot"} {
		if _, ok := EventForStage(unknown); ok {
			t.Fatalf("EventForStage(%q): ok=true, want false", unknown)
		}
		if got := LabelForStage(unknown); got != "Starting Werkschaft…" {
			t.Fatalf("LabelForStage(%q) = %q, want default label", unknown, got)
		}
	}
}

func TestEventEncodeDecodeRoundTripAndValidation(t *testing.T) {
	if err := EncodeEvent(nil, Event{Stage: StageLock, Seq: 1, Total: TotalStages}); err == nil {
		t.Fatal("EncodeEvent(nil, ...) succeeded, want error")
	}

	var buf bytes.Buffer
	orig, _ := EventForStage(StageMetadata)
	if err := EncodeEvent(&buf, orig); err != nil {
		t.Fatalf("EncodeEvent: %v", err)
	}
	raw := buf.String()
	if !strings.HasSuffix(raw, "\n") {
		t.Fatalf("encoded event %q missing trailing newline", raw)
	}
	if strings.Count(raw, "\n") != 1 {
		t.Fatalf("encoded event %q should be a single line", raw)
	}

	decoded, err := DecodeEvent(buf.Bytes())
	if err != nil {
		t.Fatalf("DecodeEvent round-trip: %v", err)
	}
	if decoded != orig {
		t.Fatalf("round-trip got %+v, want %+v", decoded, orig)
	}

	// Canonical Seq/Total backfill when missing or zero.
	filled, err := DecodeEvent([]byte("  {\"stage\":\"agents\"}\r\n"))
	if err != nil {
		t.Fatalf("DecodeEvent backfill: %v", err)
	}
	if filled.Stage != StageAgents || filled.Seq != 4 || filled.Total != TotalStages {
		t.Fatalf("backfill got %+v, want stage=agents seq=4 total=%d", filled, TotalStages)
	}

	// Explicit positive Seq/Total are preserved (forward compatibility).
	custom, err := DecodeEvent([]byte(`{"stage":"agents","seq":9,"total":12}`))
	if err != nil {
		t.Fatalf("DecodeEvent custom seq/total: %v", err)
	}
	if custom.Seq != 9 || custom.Total != 12 {
		t.Fatalf("custom got %+v, want seq=9 total=12", custom)
	}

	// Unknown non-empty stage decodes without inventing canonical seq/total.
	unknownStage, err := DecodeEvent([]byte(`{"stage":"future_phase"}`))
	if err != nil {
		t.Fatalf("DecodeEvent unknown stage: %v", err)
	}
	if unknownStage.Stage != "future_phase" || unknownStage.Seq != 0 || unknownStage.Total != 0 {
		t.Fatalf("unknown stage got %+v", unknownStage)
	}

	// Malformed or empty inputs fail cleanly.
	for _, bad := range []string{"", "   \r\n", "{", `{}`, `{"stage":""}`, `{"stage":"   "}`, `[]`} {
		if ev, err := DecodeEvent([]byte(bad)); err == nil {
			t.Fatalf("DecodeEvent(%q) = %+v, want error", bad, ev)
		}
	}
}

func TestShouldShowGuardMatrix(t *testing.T) {
	makeEnv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	alwaysInteractive := func() bool { return true }
	neverInteractive := func() bool { return false }

	cases := []struct {
		name       string
		in         GuardInput
		wantAllow  bool
		wantReason string
	}{
		{
			name: "allow_interactive_windows_clean_env",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(nil),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_darwin",
			in: GuardInput{
				GOOS:               "darwin",
				Getenv:             makeEnv(nil),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "unsupported_os",
		},
		{
			name: "suppress_linux",
			in: GuardInput{
				GOOS:               "linux",
				Getenv:             makeEnv(nil),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "unsupported_os",
		},
		{
			name: "suppress_desktop_start_flag",
			in: GuardInput{
				GOOS:               "windows",
				DesktopStart:       true,
				Getenv:             makeEnv(nil),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "desktop_start",
		},
		{
			name: "suppress_env_no_splash_1",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvNoSplash: "1"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "env_no_splash",
		},
		{
			name: "suppress_env_no_splash_true_case_insensitive",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvNoSplash: " TrUe "}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "env_no_splash",
		},
		{
			name: "allow_env_no_splash_falsy",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvNoSplash: "0"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "allow_env_no_splash_false",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvNoSplash: "false"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_desktop_progress_1",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvStartProgress: "1"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "desktop_progress",
		},
		{
			name: "suppress_desktop_progress_true",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvStartProgress: "TRUE"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "desktop_progress",
		},
		{
			name: "allow_desktop_progress_0",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvStartProgress: "0"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_desktop_env_1",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvDesktop: "1"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "desktop_env",
		},
		{
			name: "suppress_desktop_env_custom_value",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvDesktop: "electron"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "desktop_env",
		},
		{
			name: "allow_desktop_env_0_and_false",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvDesktop: "FALSE"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "allow_desktop_env_zero",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{EnvDesktop: "0"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_ci_true",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"CI": "true"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "ci",
		},
		{
			name: "suppress_ci_custom_string",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"CI": "github"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "ci",
		},
		{
			name: "allow_ci_false",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"CI": "False"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "allow_ci_zero",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"CI": "0"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_ssh_connection",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"SSH_CONNECTION": "10.0.0.1 1234 10.0.0.2 22"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "ssh",
		},
		{
			name: "suppress_ssh_client",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"SSH_CLIENT": "10.0.0.1 1234 22"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "ssh",
		},
		{
			name: "suppress_ssh_tty",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"SSH_TTY": "/dev/pts/0"}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  false,
			wantReason: "ssh",
		},
		{
			name: "allow_ssh_whitespace_only",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(map[string]string{"SSH_CONNECTION": "   ", "SSH_CLIENT": "\t", "SSH_TTY": ""}),
				InteractiveSession: alwaysInteractive,
			},
			wantAllow:  true,
			wantReason: "",
		},
		{
			name: "suppress_non_interactive_session",
			in: GuardInput{
				GOOS:               "windows",
				Getenv:             makeEnv(nil),
				InteractiveSession: neverInteractive,
			},
			wantAllow:  false,
			wantReason: "non_interactive_session",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldShow(tc.in)
			if got.Allow != tc.wantAllow || got.Reason != tc.wantReason {
				t.Fatalf("ShouldShow = %+v, want Allow=%v Reason=%q", got, tc.wantAllow, tc.wantReason)
			}
		})
	}

	// Verify earlier suppressors short-circuit before calling InteractiveSession.
	probeCalled := false
	res := ShouldShow(GuardInput{
		GOOS:         "windows",
		DesktopStart: true,
		Getenv:       makeEnv(nil),
		InteractiveSession: func() bool {
			probeCalled = true
			return true
		},
	})
	if res.Allow || res.Reason != "desktop_start" || probeCalled {
		t.Fatalf("short-circuit failed: res=%+v probeCalled=%v", res, probeCalled)
	}
}

func TestScrubbedSplashEnv(t *testing.T) {
	input := []string{
		"PATH=/usr/bin",
		wsexecidentity.ExpectedEnvironment + "=deadbeef",
		"ws_dashboard_expected_hash=lowercase",
		"WS_MCP_DAEMON_START_SERVE=1",
		"ws_mcp_daemon_start_serve=1",
		EnvStartProgress + "=1",
		"Ws_Mcp_Daemon_Start_Progress=true",
		"WS_MCP_NAMESPACE=wsflow",
		"=C:=C:\\work",
	}
	snapshot := append([]string(nil), input...)

	got := scrubbedSplashEnv(input)
	want := []string{
		"PATH=/usr/bin",
		"WS_MCP_NAMESPACE=wsflow",
		"=C:=C:\\work",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scrubbedSplashEnv = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(input, snapshot) {
		t.Fatalf("scrubbedSplashEnv mutated input slice: %v", input)
	}
}

func TestLaunchSuppressedAndFailOpen(t *testing.T) {
	if s := Launch(LaunchOptions{
		Executable: "/nonexistent/ws-mcp",
		Guard: GuardInput{
			GOOS:               "linux",
			Getenv:             func(string) string { return "" },
			InteractiveSession: func() bool { return true },
		},
	}); s != nil {
		s.Close()
		t.Fatal("Launch returned non-nil Sink when suppressed")
	}

	missingExe := filepath.Join(t.TempDir(), "does-not-exist-ws-mcp")
	s := Launch(LaunchOptions{
		Executable: missingExe,
		Guard: GuardInput{
			GOOS:               "windows",
			Getenv:             func(string) string { return "" },
			InteractiveSession: func() bool { return true },
		},
		Env: []string{"PATH=" + os.Getenv("PATH")},
	})
	if s == nil {
		t.Fatal("expected non-nil async Sink when guards allow; start failure must happen off startup goroutine")
	}
	s.Report(StageLock)
	wstestutil.WaitSignal(t, "async Launch failed open on missing executable", s.Done())
	// Subsequent calls after async start failure must remain safe no-ops.
	s.Report(StageMetadata)
	s.Close()
}

// --- Deterministic RunController fixtures (zero wall-clock timers/sleeps) ---

type fakeTimer struct {
	ch       chan time.Time
	stopped  chan struct{}
	stopOnce sync.Once
	mu       sync.Mutex
	wasStop  bool
}

func newFakeTimer() *fakeTimer {
	return &fakeTimer{
		ch:      make(chan time.Time, 1),
		stopped: make(chan struct{}),
	}
}

func (f *fakeTimer) C() <-chan time.Time { return f.ch }

func (f *fakeTimer) Stop() bool {
	f.mu.Lock()
	already := f.wasStop
	f.wasStop = true
	f.mu.Unlock()
	f.stopOnce.Do(func() { close(f.stopped) })
	return !already
}

func (f *fakeTimer) isStopped() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wasStop
}

func (f *fakeTimer) fire() {
	select {
	case f.ch <- time.Now():
	default:
	}
}

// syncReader wraps an io.Reader and notifies readCh right before each Read.
// Because RunController uses an unbuffered events channel, once the scanner
// enters Read N+1, RunController has already received the decoded event from
// Read N and committed to handling it before evaluating the grace timer again.
type syncReader struct {
	r      io.Reader
	readCh chan struct{}
}

func newSyncReader(r io.Reader) *syncReader {
	return &syncReader{
		r:      r,
		readCh: make(chan struct{}, 32),
	}
}

func (s *syncReader) Read(p []byte) (int, error) {
	select {
	case s.readCh <- struct{}{}:
	default:
	}
	return s.r.Read(p)
}

type fakeSession struct {
	mu         sync.Mutex
	startErr   error
	startCount int
	initial    Event
	updates    []Event
	closed     int

	startedCh chan struct{}
	updateCh  chan Event
	closedCh  chan struct{}
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		startedCh: make(chan struct{}, 4),
		updateCh:  make(chan Event, 32),
		closedCh:  make(chan struct{}, 4),
	}
}

func (s *fakeSession) Start(initial Event) (SessionHandle, error) {
	s.mu.Lock()
	s.startCount++
	s.initial = initial
	err := s.startErr
	s.mu.Unlock()
	select {
	case s.startedCh <- struct{}{}:
	default:
	}
	if err != nil {
		return nil, err
	}
	return &fakeSessionHandle{s: s}, nil
}

type fakeSessionHandle struct {
	s *fakeSession
}

func (h *fakeSessionHandle) Update(ev Event) {
	h.s.mu.Lock()
	h.s.updates = append(h.s.updates, ev)
	h.s.mu.Unlock()
	select {
	case h.s.updateCh <- ev:
	default:
	}
}

func (h *fakeSessionHandle) Close() {
	h.s.mu.Lock()
	h.s.closed++
	h.s.mu.Unlock()
	select {
	case h.s.closedCh <- struct{}{}:
	default:
	}
}

func (s *fakeSession) snapshot() (starts int, initial Event, updates []Event, closes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := append([]Event(nil), s.updates...)
	return s.startCount, s.initial, cp, s.closed
}

func TestRunControllerFastBootSkipsWindow(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()

	done := make(chan error, 1)
	go func() {
		done <- RunController(pr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(d time.Duration) Timer {
				if d != DefaultGraceDelay {
					t.Errorf("NewTimer duration = %v, want %v", d, DefaultGraceDelay)
				}
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)

	for _, stage := range []string{StageLock, StageMetadata, StageReady} {
		ev, _ := EventForStage(stage)
		if err := EncodeEvent(pw, ev); err != nil {
			t.Fatalf("EncodeEvent(%s): %v", stage, err)
		}
	}

	var runErr error
	returned := make(chan struct{})
	go func() {
		runErr = <-done
		close(returned)
	}()
	wstestutil.WaitSignal(t, "RunController exit on fast ready", returned)

	if runErr != nil {
		t.Fatalf("RunController error = %v, want nil", runErr)
	}
	if !ft.isStopped() {
		t.Fatal("grace timer was not stopped on fast ready")
	}
	starts, _, _, closes := sess.snapshot()
	if starts != 0 || closes != 0 {
		t.Fatalf("expected zero window starts/closes on fast boot, got starts=%d closes=%d", starts, closes)
	}
}

func TestRunControllerEarlyEOFSkipsWindow(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()

	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = RunController(pr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer {
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)
	ev, _ := EventForStage(StageLock)
	if err := EncodeEvent(pw, ev); err != nil {
		t.Fatalf("EncodeEvent: %v", err)
	}
	_ = pw.Close()

	wstestutil.WaitSignal(t, "RunController exit on early EOF", done)
	if runErr != nil {
		t.Fatalf("RunController error = %v, want nil", runErr)
	}
	if !ft.isStopped() {
		t.Fatal("grace timer was not stopped on early EOF")
	}
	starts, _, _, _ := sess.snapshot()
	if starts != 0 {
		t.Fatalf("expected 0 window starts on early EOF, got %d", starts)
	}
}

func TestRunControllerSlowBootLifecycle(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})
	sr := newSyncReader(pr)

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()

	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = RunController(sr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer {
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)
	wstestutil.WaitSignal(t, "scanner first read", sr.readCh)

	lockEv, _ := EventForStage(StageLock)
	if err := EncodeEvent(pw, lockEv); err != nil {
		t.Fatalf("EncodeEvent(lock): %v", err)
	}
	// Wait until scanner re-enters Read, proving lockEv was received by RunController.
	wstestutil.WaitSignal(t, "scanner second read after lock", sr.readCh)

	ft.fire()
	wstestutil.WaitSignal(t, "session started after grace", sess.startedCh)

	starts, initial, _, _ := sess.snapshot()
	if starts != 1 || initial != lockEv {
		t.Fatalf("Start got starts=%d initial=%+v, want starts=1 initial=%+v", starts, initial, lockEv)
	}

	metaEv, _ := EventForStage(StageMetadata)
	subEv, _ := EventForStage(StageSubsystems)
	readyEv, _ := EventForStage(StageReady)

	for _, ev := range []Event{metaEv, subEv} {
		if err := EncodeEvent(pw, ev); err != nil {
			t.Fatalf("EncodeEvent(%s): %v", ev.Stage, err)
		}
	}

	wstestutil.Wait(t, "two stage updates applied", func() (bool, string) {
		_, _, updates, _ := sess.snapshot()
		if len(updates) >= 2 {
			return true, ""
		}
		return false, "waiting for 2 updates"
	})

	if err := EncodeEvent(pw, readyEv); err != nil {
		t.Fatalf("EncodeEvent(ready): %v", err)
	}

	wstestutil.WaitSignal(t, "session closed on ready", sess.closedCh)
	wstestutil.WaitSignal(t, "RunController exited on ready", done)

	if runErr != nil {
		t.Fatalf("RunController error = %v, want nil", runErr)
	}
	starts, _, updates, closes := sess.snapshot()
	if starts != 1 || closes != 1 {
		t.Fatalf("lifecycle counts starts=%d closes=%d, want 1 and 1", starts, closes)
	}
	wantUpdates := []Event{metaEv, subEv}
	if !reflect.DeepEqual(updates, wantUpdates) {
		t.Fatalf("updates = %+v, want %+v", updates, wantUpdates)
	}
}

func TestRunControllerSilentSlowBootOrphanExitOnEOF(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()

	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = RunController(pr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer {
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)
	ft.fire()
	wstestutil.WaitSignal(t, "session started on silent slow boot", sess.startedCh)

	starts, initial, _, closes := sess.snapshot()
	if starts != 1 || initial != (Event{}) || closes != 0 {
		t.Fatalf("silent start got starts=%d initial=%+v closes=%d", starts, initial, closes)
	}

	// Simulate daemon crash / pipe closure (EOF without ready).
	_ = pw.Close()
	wstestutil.WaitSignal(t, "session closed on EOF", sess.closedCh)
	wstestutil.WaitSignal(t, "RunController exited on EOF", done)

	if runErr != nil {
		t.Fatalf("RunController error = %v, want nil", runErr)
	}
	_, _, _, closes = sess.snapshot()
	if closes != 1 {
		t.Fatalf("expected 1 Close call on EOF, got %d", closes)
	}
}

func TestRunControllerSkipsInvalidLines(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})
	sr := newSyncReader(pr)

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunController(sr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer {
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)
	wstestutil.WaitSignal(t, "scanner read ready", sr.readCh)

	// Send blank line, malformed JSON, empty stage, then a valid lock event.
	if _, err := io.WriteString(pw, "\nnot-json\n{\"stage\":\"\"}\n{\"stage\":\"lock\"}\n"); err != nil {
		t.Fatalf("write invalid+valid lines: %v", err)
	}
	wstestutil.WaitSignal(t, "scanner advanced past valid line", sr.readCh)

	ft.fire()
	wstestutil.WaitSignal(t, "session started", sess.startedCh)

	if _, err := io.WriteString(pw, "   \n{bad}\n{\"stage\":\"server\"}\n{\"stage\":\"ready\"}\n"); err != nil {
		t.Fatalf("write active lines: %v", err)
	}

	wstestutil.WaitSignal(t, "session closed", sess.closedCh)
	wstestutil.WaitSignal(t, "RunController exited", done)

	lockEv, _ := EventForStage(StageLock)
	serverEv, _ := EventForStage(StageServer)
	starts, initial, updates, closes := sess.snapshot()
	if starts != 1 || closes != 1 || initial != lockEv {
		t.Fatalf("got starts=%d closes=%d initial=%+v", starts, closes, initial)
	}
	if !reflect.DeepEqual(updates, []Event{serverEv}) {
		t.Fatalf("updates = %+v, want [%+v]", updates, serverEv)
	}
}

func TestRunControllerSessionStartErrorFailsOpen(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ft := newFakeTimer()
	timerCreated := make(chan struct{}, 1)
	sess := newFakeSession()
	sess.startErr = errors.New("win32 window creation denied")

	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = RunController(pr, ControllerOptions{
			Grace: DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer {
				select {
				case timerCreated <- struct{}{}:
				default:
				}
				return ft
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "grace timer created", timerCreated)
	ft.fire()
	wstestutil.WaitSignal(t, "session start attempted", sess.startedCh)
	wstestutil.WaitSignal(t, "RunController fails open on Start error", done)

	if runErr != nil {
		t.Fatalf("RunController error = %v, want nil (fail-open)", runErr)
	}
	starts, _, _, closes := sess.snapshot()
	if starts != 1 || closes != 0 {
		t.Fatalf("got starts=%d closes=%d, want 1 and 0", starts, closes)
	}
}

func TestRunControllerZeroGraceStartsImmediately(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	var timerCalled atomic.Bool
	sess := newFakeSession()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = RunController(pr, ControllerOptions{
			Grace: 0,
			NewTimer: func(time.Duration) Timer {
				timerCalled.Store(true)
				return newFakeTimer()
			},
			Session: sess,
		})
	}()

	wstestutil.WaitSignal(t, "session started with zero grace", sess.startedCh)
	if timerCalled.Load() {
		t.Fatal("NewTimer should not be invoked when Grace <= 0")
	}

	idxEv, _ := EventForStage(StageIndex)
	if err := EncodeEvent(pw, idxEv); err != nil {
		t.Fatalf("EncodeEvent(index): %v", err)
	}
	wstestutil.Wait(t, "index update received", func() (bool, string) {
		_, _, updates, _ := sess.snapshot()
		return len(updates) == 1 && updates[0] == idxEv, "waiting for index update"
	})

	_ = pw.Close()
	wstestutil.WaitSignal(t, "session closed on EOF", sess.closedCh)
	wstestutil.WaitSignal(t, "RunController exited", done)
}

// --- Deterministic Sink fixtures ---

type recordingWriteCloser struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
	err    error
}

func (w *recordingWriteCloser) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	if w.err != nil {
		return 0, w.err
	}
	return w.buf.Write(p)
}

func (w *recordingWriteCloser) Close() error {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	return nil
}

func (w *recordingWriteCloser) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
}

func (w *recordingWriteCloser) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

func (w *recordingWriteCloser) snapshotLines() []string {
	raw := strings.TrimSpace(string(w.bytes()))
	if raw == "" {
		return nil
	}
	return strings.Split(raw, "\n")
}

// blockingWriteCloser stalls the first Write until release or Close is called.
type blockingWriteCloser struct {
	entered   chan struct{}
	enterOnce sync.Once
	release   chan struct{}
	relOnce   sync.Once
	closeCh   chan struct{}
	closeOnce sync.Once

	mu     sync.Mutex
	lines  []string
	closed bool
}

func newBlockingWriteCloser() *blockingWriteCloser {
	return &blockingWriteCloser{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		closeCh: make(chan struct{}),
	}
}

func (b *blockingWriteCloser) Write(p []byte) (int, error) {
	b.enterOnce.Do(func() { close(b.entered) })
	select {
	case <-b.release:
	case <-b.closeCh:
		return 0, io.ErrClosedPipe
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	b.lines = append(b.lines, string(p))
	return len(p), nil
}

func (b *blockingWriteCloser) unblock() {
	b.relOnce.Do(func() { close(b.release) })
}

func (b *blockingWriteCloser) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.closeOnce.Do(func() { close(b.closeCh) })
	return nil
}

func (b *blockingWriteCloser) snapshotLines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

func (b *blockingWriteCloser) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func TestSinkNilSafe(t *testing.T) {
	var s *Sink
	s.Report(StageLock)
	s.Report(StageReady)
	s.Close()
	wstestutil.WaitSignal(t, "nil Sink Done is already closed", s.Done())

	if got := NewSink(nil); got != nil {
		t.Fatalf("NewSink(nil) = %v, want nil", got)
	}
}

func TestSinkOrderedDeliveryAndReadyAutoClose(t *testing.T) {
	w := &recordingWriteCloser{}
	var onCloseCount atomic.Int32
	s := NewSinkWithClose(w, func() { onCloseCount.Add(1) })

	s.Report(StageLock)
	s.Report("unknown_stage_ignored")
	s.Report(StageMetadata)
	s.Report(StageSubsystems)
	s.Report(StageReady)
	s.Report(StageServer) // ignored after ready

	wstestutil.WaitSignal(t, "sink exits after StageReady", s.Done())

	if !w.isClosed() {
		t.Fatal("writer was not closed after StageReady")
	}
	if got := onCloseCount.Load(); got != 1 {
		t.Fatalf("onClose count = %d, want 1", got)
	}

	var got []Event
	scanner := bufio.NewScanner(bytes.NewReader(w.bytes()))
	for scanner.Scan() {
		ev, err := DecodeEvent(scanner.Bytes())
		if err != nil {
			t.Fatalf("DecodeEvent(%q): %v", scanner.Text(), err)
		}
		got = append(got, ev)
	}

	wantStages := []string{StageLock, StageMetadata, StageSubsystems, StageReady}
	if len(got) != len(wantStages) {
		t.Fatalf("got %d events (%+v), want %d", len(got), got, len(wantStages))
	}
	for i, st := range wantStages {
		wantEv, _ := EventForStage(st)
		if got[i] != wantEv {
			t.Fatalf("event[%d] = %+v, want %+v", i, got[i], wantEv)
		}
	}

	// Idempotent close after auto-close.
	s.Close()
	if got := onCloseCount.Load(); got != 1 {
		t.Fatalf("onClose count after extra Close = %d, want 1", got)
	}
}

func TestSinkNonBlockingUnderBlockedWriter(t *testing.T) {
	bw := newBlockingWriteCloser()
	s := NewSink(bw)

	// Trigger the writer goroutine so it blocks inside Write.
	s.Report(StageLock)
	wstestutil.WaitSignal(t, "writer entered blocked Write", bw.entered)

	// Send 80 rapid reports (>64, well beyond cap 32): none may block.
	stages := []string{StageMetadata, StageSubsystems, StageAgents, StageServer, StageIndex}
	for i := 0; i < 80; i++ {
		s.Report(stages[i%len(stages)])
	}

	// Close must return immediately without waiting on the blocked writer, and
	// closing bw must interrupt the blocked Write so the writer exits cleanly.
	s.Close()
	wstestutil.WaitSignal(t, "sink exited cleanly after Close on blocked writer", s.Done())
}

func TestSinkPreservesStageReadyWhenQueueOverflows(t *testing.T) {
	bw := newBlockingWriteCloser()
	s := NewSink(bw)

	s.Report(StageLock)
	wstestutil.WaitSignal(t, "writer entered blocked Write", bw.entered)

	// Overflow the 32-item queue with non-ready stages, then enqueue StageReady.
	for i := 0; i < 64; i++ {
		s.Report(StageMetadata)
	}
	s.Report(StageReady)
	// Post-ready sends must never evict StageReady.
	for i := 0; i < 16; i++ {
		s.Report(StageServer)
	}

	bw.unblock()
	wstestutil.WaitSignal(t, "sink drained and exited on StageReady", s.Done())

	lines := bw.snapshotLines()
	if len(lines) == 0 {
		t.Fatal("expected delivered lines after unblocking writer")
	}
	last, err := DecodeEvent([]byte(lines[len(lines)-1]))
	if err != nil {
		t.Fatalf("DecodeEvent last line: %v", err)
	}
	if last.Stage != StageReady {
		t.Fatalf("last delivered event = %+v, want StageReady", last)
	}
}

func TestSinkWriteErrorFailsOpen(t *testing.T) {
	w := &recordingWriteCloser{err: errors.New("broken pipe")}
	s := NewSink(w)

	s.Report(StageLock)
	wstestutil.WaitSignal(t, "sink exited after write error", s.Done())

	if !w.isClosed() {
		t.Fatal("writer should be closed after write error")
	}

	// Subsequent calls must be harmless no-ops.
	s.Report(StageMetadata)
	s.Report(StageReady)
	s.Close()
}

func TestSinkCloseIdempotentConcurrently(t *testing.T) {
	w := &recordingWriteCloser{}
	var onCloseCount atomic.Int32
	s := NewSinkWithClose(w, func() { onCloseCount.Add(1) })

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Close()
		}()
	}
	wg.Wait()
	wstestutil.WaitSignal(t, "sink exited after concurrent Close", s.Done())

	if got := onCloseCount.Load(); got != 1 {
		t.Fatalf("onClose invoked %d times, want 1", got)
	}
}

func TestLaunchAsyncBlocksOffStartupGoroutine(t *testing.T) {
	allowGuard := GuardInput{
		GOOS:               "windows",
		Getenv:             func(string) string { return "" },
		InteractiveSession: func() bool { return true },
	}

	t.Run("boot_proceeds_and_delivers_bounded_reports_after_release", func(t *testing.T) {
		startEntered := make(chan struct{})
		releaseStart := make(chan struct{})
		waitDone := make(chan struct{})
		rec := &recordingWriteCloser{}

		s := launchWithStarter(
			LaunchOptions{Executable: "ws-mcp.exe", Guard: allowGuard, Env: []string{"PATH=/bin"}},
			func(exe string, args []string, env []string) (startedProcess, error) {
				close(startEntered)
				<-releaseStart
				return startedProcess{
					stdin: rec,
					wait: func() error {
						close(waitDone)
						return nil
					},
				}, nil
			},
			nil,
		)
		if s == nil {
			t.Fatal("launchWithStarter returned nil")
		}
		wstestutil.WaitSignal(t, "async starter entered before boot", startEntered)

		// While process creation is blocked, boot proceeds and reports stay bounded.
		s.Report(StageLock)
		for i := 0; i < 40; i++ {
			s.Report(StageMetadata)
		}
		s.Report(StageServer)

		// Now unblock process creation; queued stages must begin delivering
		// before StageReady closes the sink.
		close(releaseStart)
		wstestutil.Wait(t, "queued stages delivered after starter release", func() (bool, string) {
			n := len(rec.snapshotLines())
			return n > 0, fmt.Sprintf("delivered=%d", n)
		})
		s.Report(StageReady)

		wstestutil.WaitSignal(t, "async sink drained and exited", s.Done())
		wstestutil.WaitSignal(t, "async child reaped via wait", waitDone)

		lines := rec.snapshotLines()
		if len(lines) == 0 || len(lines) > sinkQueueCap+1 {
			t.Fatalf("delivered %d lines, want 1..%d", len(lines), sinkQueueCap+1)
		}
		last, err := DecodeEvent([]byte(lines[len(lines)-1]))
		if err != nil {
			t.Fatalf("DecodeEvent last line: %v", err)
		}
		if last.Stage != StageReady {
			t.Fatalf("last delivered event = %+v, want StageReady", last)
		}
		if !rec.isClosed() {
			t.Fatal("expected stdin pipe closed after StageReady")
		}
	})

	t.Run("abort_close_proceeds_before_release_and_reaps_late_child", func(t *testing.T) {
		startEntered := make(chan struct{})
		releaseStart := make(chan struct{})
		var killed, waited atomic.Bool
		rec := &recordingWriteCloser{}

		s := launchWithStarter(
			LaunchOptions{Executable: "ws-mcp.exe", Guard: allowGuard, Env: []string{"PATH=/bin"}},
			func(exe string, args []string, env []string) (startedProcess, error) {
				close(startEntered)
				<-releaseStart
				return startedProcess{
					stdin: rec,
					kill: func() error {
						killed.Store(true)
						return nil
					},
					wait: func() error {
						waited.Store(true)
						return nil
					},
				}, nil
			},
			nil,
		)
		wstestutil.WaitSignal(t, "async starter entered", startEntered)

		// Boot reports and aborts (Close) BEFORE process creation unblocks.
		s.Report(StageLock)
		s.Close()

		// Release the slow scanner/process start; late child must be closed, killed, and reaped.
		close(releaseStart)
		wstestutil.WaitSignal(t, "async sink finished after late child cleanup", s.Done())

		if !rec.isClosed() {
			t.Fatal("late child stdin was not closed")
		}
		if len(rec.snapshotLines()) != 0 {
			t.Fatalf("late child received %d lines after abort, want 0", len(rec.snapshotLines()))
		}
		if !killed.Load() || !waited.Load() {
			t.Fatalf("late child cleanup killed=%v waited=%v, want both true", killed.Load(), waited.Load())
		}
	})

	t.Run("ready_before_start_returns_reaps_late_child", func(t *testing.T) {
		startEntered := make(chan struct{})
		releaseStart := make(chan struct{})
		var killed, waited atomic.Bool
		rec := &recordingWriteCloser{}

		s := launchWithStarter(
			LaunchOptions{Executable: "ws-mcp.exe", Guard: allowGuard, Env: []string{"PATH=/bin"}},
			func(exe string, args []string, env []string) (startedProcess, error) {
				close(startEntered)
				<-releaseStart
				return startedProcess{
					stdin: rec,
					kill: func() error {
						killed.Store(true)
						return nil
					},
					wait: func() error {
						waited.Store(true)
						return nil
					},
				}, nil
			},
			nil,
		)
		wstestutil.WaitSignal(t, "async starter entered", startEntered)

		// Fast boot reaches StageReady before process creation even finishes.
		s.Report(StageLock)
		s.Report(StageReady)

		close(releaseStart)
		wstestutil.WaitSignal(t, "async sink exited after late child cleanup", s.Done())

		if !rec.isClosed() {
			t.Fatal("late child stdin was not closed")
		}
		if len(rec.snapshotLines()) != 0 {
			t.Fatalf("late child received %d lines after fast boot, want 0", len(rec.snapshotLines()))
		}
		if !killed.Load() || !waited.Load() {
			t.Fatalf("late child cleanup killed=%v waited=%v, want both true", killed.Load(), waited.Load())
		}
	})
}

func TestSinkFinishDrainsReadyAndFallsBackWhenStalled(t *testing.T) {
	t.Run("drains_queued_ready_after_held_write_unblocks", func(t *testing.T) {
		bw := newBlockingWriteCloser()
		s := NewSink(bw)
		ft := newFakeTimer()

		s.Report(StageIndex)
		wstestutil.WaitSignal(t, "writer entered blocked Write for StageIndex", bw.entered)

		// Enqueue StageReady and arm bounded Finish; neither may block or drop StageReady.
		s.Report(StageReady)
		s.finishWithTimer(DefaultReadyDrainTimeout, func(time.Duration) Timer { return ft })

		if bw.isClosed() {
			t.Fatal("Finish closed writer immediately while StageReady was still queued")
		}

		bw.unblock()
		wstestutil.WaitSignal(t, "sink auto-closed after delivering StageReady", s.Done())
		wstestutil.WaitSignal(t, "fallback timer stopped after clean drain", ft.stopped)

		lines := bw.snapshotLines()
		if len(lines) != 2 {
			t.Fatalf("delivered %d lines (%v), want [index, ready]", len(lines), lines)
		}
		first, err := DecodeEvent([]byte(lines[0]))
		if err != nil || first.Stage != StageIndex {
			t.Fatalf("first event = %+v (err=%v), want StageIndex", first, err)
		}
		second, err := DecodeEvent([]byte(lines[1]))
		if err != nil || second.Stage != StageReady {
			t.Fatalf("second event = %+v (err=%v), want StageReady", second, err)
		}
	})

	t.Run("stalled_writer_closed_by_fallback_timer", func(t *testing.T) {
		bw := newBlockingWriteCloser()
		s := NewSink(bw)
		ft := newFakeTimer()

		s.Report(StageIndex)
		wstestutil.WaitSignal(t, "writer entered blocked Write", bw.entered)

		s.Report(StageReady)
		s.finishWithTimer(DefaultReadyDrainTimeout, func(time.Duration) Timer { return ft })
		if bw.isClosed() {
			t.Fatal("writer closed before fallback timer fired")
		}

		ft.fire()
		wstestutil.WaitSignal(t, "stalled sink closed after fallback timer", s.Done())
		if !bw.isClosed() {
			t.Fatal("expected writer closed after fallback timer fired")
		}
	})
}

func TestInteractiveSessionProbes(t *testing.T) {
	okSession := func() (uint32, bool) { return 1, true }
	zeroSession := func() (uint32, bool) { return 0, true }
	errSession := func() (uint32, bool) { return 0, false }
	visibleStation := func() (bool, bool) { return true, true }
	hiddenStation := func() (bool, bool) { return false, true }
	errStation := func() (bool, bool) { return false, false }
	activeDesktop := func() (bool, bool) { return true, true }
	inactiveDesktop := func() (bool, bool) { return false, true }
	errDesktop := func() (bool, bool) { return false, false }

	cases := []struct {
		name   string
		probes InteractiveSessionProbes
		want   bool
	}{
		{
			name:   "interactive_session_visible_station_active_desktop",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: visibleStation, DesktopHasInput: activeDesktop},
			want:   true,
		},
		{
			name:   "visible_station_with_inactive_desktop_fails_closed",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: visibleStation, DesktopHasInput: inactiveDesktop},
			want:   false,
		},
		{
			name:   "visible_station_with_unavailable_desktop_probe_fails_closed",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: visibleStation, DesktopHasInput: errDesktop},
			want:   false,
		},
		{
			name:   "session_zero_fails_closed",
			probes: InteractiveSessionProbes{SessionID: zeroSession, StationVisible: visibleStation, DesktopHasInput: activeDesktop},
			want:   false,
		},
		{
			name:   "session_probe_error_fails_closed",
			probes: InteractiveSessionProbes{SessionID: errSession, StationVisible: visibleStation, DesktopHasInput: activeDesktop},
			want:   false,
		},
		{
			name:   "invisible_station_fails_closed",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: hiddenStation, DesktopHasInput: activeDesktop},
			want:   false,
		},
		{
			name:   "station_probe_error_fails_closed",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: errStation, DesktopHasInput: activeDesktop},
			want:   false,
		},
		{
			name:   "nil_desktop_probe_fails_closed",
			probes: InteractiveSessionProbes{SessionID: okSession, StationVisible: visibleStation, DesktopHasInput: nil},
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evaluateInteractiveSession(tc.probes); got != tc.want {
				t.Fatalf("evaluateInteractiveSession = %v, want %v", got, tc.want)
			}
			res := ShouldShow(GuardInput{
				GOOS:               "windows",
				Getenv:             func(string) string { return "" },
				InteractiveSession: func() bool { return evaluateInteractiveSession(tc.probes) },
			})
			if res.Allow != tc.want {
				t.Fatalf("ShouldShow.Allow = %v (reason=%q), want %v", res.Allow, res.Reason, tc.want)
			}
		})
	}
}

func TestControllerSuppressesWhenDesktopBecomesInactiveDuringGrace(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()

	ft := newFakeTimer()
	sess := newFakeSession()
	var desktopActive atomic.Bool
	desktopActive.Store(true)

	done := make(chan error, 1)
	go func() {
		done <- RunController(pr, ControllerOptions{
			Grace:    DefaultGraceDelay,
			NewTimer: func(time.Duration) Timer { return ft },
			Session:  sess,
			CanShow: func() bool {
				return evaluateInteractiveSession(InteractiveSessionProbes{
					SessionID:       func() (uint32, bool) { return 1, true },
					StationVisible:  func() (bool, bool) { return true, true },
					DesktopHasInput: func() (bool, bool) { return desktopActive.Load(), true },
				})
			},
		})
	}()

	// Daemon starts while desktop is active, then user switches to secure desktop
	// during grace before the grace timer fires.
	if err := EncodeEvent(pw, Event{Stage: StageLock, Seq: 1, Total: TotalStages}); err != nil {
		t.Fatal(err)
	}
	desktopActive.Store(false)
	ft.fire()

	var runErr error
	gotDone := make(chan struct{})
	go func() {
		runErr = <-done
		close(gotDone)
	}()
	wstestutil.WaitSignal(t, "controller exited without showing window", gotDone)
	_ = pw.Close()

	if runErr != nil {
		t.Fatalf("RunController returned error: %v", runErr)
	}
	if starts, _, _, _ := sess.snapshot(); starts != 0 {
		t.Fatalf("Session.Start called %d times on inactive desktop, want 0", starts)
	}
}

type simulatedCloseFailHandle struct {
	mu          sync.Mutex
	closed      bool
	wakeCh      chan struct{}
	wakeOnce    sync.Once
	done        chan struct{}
	postAttempt atomic.Int32
	wakeSignal  atomic.Int32
	timedOut    atomic.Bool
	newTimer    TimerFactory
}

func newSimulatedCloseFailHandle(wedged bool, newTimer TimerFactory) *simulatedCloseFailHandle {
	h := &simulatedCloseFailHandle{
		wakeCh:   make(chan struct{}),
		done:     make(chan struct{}),
		newTimer: newTimer,
	}
	if !wedged {
		go func() {
			defer close(h.done)
			<-h.wakeCh
		}()
	}
	return h
}

func (h *simulatedCloseFailHandle) Update(Event) {}

func (h *simulatedCloseFailHandle) Close() {
	timedOut := closeWithFallback(closeFallbackOps{
		markClosed: func() (already bool, active bool) {
			h.mu.Lock()
			already = h.closed
			h.closed = true
			h.mu.Unlock()
			return already, true
		},
		signalWake: func() bool {
			h.wakeSignal.Add(1)
			h.wakeOnce.Do(func() { close(h.wakeCh) })
			return true
		},
		postClose: func() bool {
			h.postAttempt.Add(1)
			// Simulate PostMessageW failing due to full Win32 message queue.
			return false
		},
		done:        h.done,
		waitTimeout: defaultCloseWaitTimeout,
		newTimer:    h.newTimer,
		onTimeout: func() {
			h.timedOut.Store(true)
		},
	})
	if timedOut {
		h.timedOut.Store(true)
	}
}

func TestCloseWithFallbackHandlesFailedPostMessage(t *testing.T) {
	t.Run("failed_post_wakes_live_handle_on_eof", func(t *testing.T) {
		pr, pw := io.Pipe()
		defer pr.Close()

		ft := newFakeTimer()
		handle := newSimulatedCloseFailHandle(false, nil)
		started := make(chan struct{})
		sess := &funcSession{start: func(Event) (SessionHandle, error) {
			close(started)
			return handle, nil
		}}

		ctrlDone := make(chan error, 1)
		go func() {
			ctrlDone <- RunController(pr, ControllerOptions{
				Grace:    DefaultGraceDelay,
				NewTimer: func(time.Duration) Timer { return ft },
				Session:  sess,
			})
		}()

		if err := EncodeEvent(pw, Event{Stage: StageMetadata, Seq: 2, Total: TotalStages}); err != nil {
			t.Fatal(err)
		}
		ft.fire()
		wstestutil.WaitSignal(t, "live splash handle started before EOF", started)
		// Close pipe (daemon exit / EOF): PostMessageW fails, but reliable wake
		// shuts down the live handle cleanly without waiting for timeout.
		_ = pw.Close()

		doneSig := make(chan struct{})
		var err error
		go func() {
			err = <-ctrlDone
			close(doneSig)
		}()
		wstestutil.WaitSignal(t, "controller terminated after failed PostMessageW", doneSig)
		if err != nil {
			t.Fatalf("RunController err = %v", err)
		}
		if handle.postAttempt.Load() != 1 || handle.wakeSignal.Load() != 1 {
			t.Fatalf("postAttempt=%d wakeSignal=%d, want 1/1", handle.postAttempt.Load(), handle.wakeSignal.Load())
		}
		if handle.timedOut.Load() {
			t.Fatal("expected clean wake before fallback timeout")
		}
	})

	t.Run("failed_post_and_wedged_ui_exits_on_bounded_fallback", func(t *testing.T) {
		ft := newFakeTimer()
		handle := newSimulatedCloseFailHandle(true, func(time.Duration) Timer { return ft })

		closeDone := make(chan struct{})
		go func() {
			defer close(closeDone)
			handle.Close()
		}()

		// Fire bounded fallback timer while done remains unclosed (wedged UI thread).
		ft.fire()
		wstestutil.WaitSignal(t, "Close returned via bounded fallback when UI thread wedged", closeDone)
		if !handle.timedOut.Load() {
			t.Fatal("expected timedOut=true on wedged UI thread fallback")
		}
		if handle.postAttempt.Load() != 1 {
			t.Fatalf("postAttempt=%d, want 1", handle.postAttempt.Load())
		}
	})
}

type funcSession struct {
	start func(Event) (SessionHandle, error)
}

func (f *funcSession) Start(initial Event) (SessionHandle, error) {
	return f.start(initial)
}
