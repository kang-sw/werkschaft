package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonStartCutoverStopHoldersFlagWiring(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(root, "config"))
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"absent by default", nil, false},
		{"explicit false", []string{"--cutover-stop-holders=false"}, false},
		{"explicit true", []string{"--cutover-stop-holders"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			daemonStartWithEnsure(tc.args, func(_ context.Context, opts wsdashboard.EnsureOptions) (wsdashboard.Outcome, error) {
				called = true
				if opts.CutoverStopHolders != tc.want {
					t.Fatalf("EnsureOptions.CutoverStopHolders = %v, want %v", opts.CutoverStopHolders, tc.want)
				}
				return wsdashboard.OutcomeRunning, nil
			})
			if !called {
				t.Fatal("Ensure not called")
			}
		})
	}
}

func recvDaemonStartCutoverPipe(t *testing.T, condition string, ch <-chan string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-ch:
		return got
	case <-ctx.Done():
		t.Fatalf("%s did not complete: %v", condition, ctx.Err())
		return ""
	}
}

// runDaemonStartCutoverBinary runs the built ws-mcp daemon-start in the
// non-serving (detached successor) mode and captures stdout and stderr
// separately until both reach EOF at starter exit.
func runDaemonStartCutoverBinary(t *testing.T, bin string, env []string, args []string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"daemon-start"}, args...)...)
	hash, err := wsexecidentity.Hash(bin)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(append([]string(nil), env...), wsexecidentity.ExpectedEnvironment+"="+hash)
	daemonServeTestDetach(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := trackStartedChild(t, cmd, stdout, stderr)
	stdoutCh := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(stdout)
		stdoutCh <- string(raw)
	}()
	stderrCh := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(stderr)
		stderrCh <- string(raw)
	}()
	out := recvDaemonStartCutoverPipe(t, "daemon-start stdout", stdoutCh)
	errText := recvDaemonStartCutoverPipe(t, "daemon-start stderr", stderrCh)
	return out, errText, child.waitExit(t)
}

func TestDaemonCutoverNonServingRefusalJSON(t *testing.T) {
	// Linker-inject the test-only detached cutover phase (1ms) and the
	// synthetic empty cutover backend into this binary only;
	// production binaries keep the empty defaults. The backend stub
	// is load-bearing safety, not convenience: this is a normal ws-mcp
	// binary, not a .test process, so wsproctree's go-test guard
	// cannot fire in the starter or its detached successor — without
	// the stub, the successor's locked cutover census would enumerate
	// (and, on an opt-in path, force-stop) real host processes. With
	// it, Census/ForceStop are pure synthetic seams that always prove
	// zero survivors over an empty table. No environment input is
	// involved in either injection.
	//
	// The former opt-in (--cutover-stop-holders) binary case is
	// deliberately removed: under the current locked ladder a
	// consented crossing escalates to quarantine-and-boot instead of
	// refusing, and any binary-level opt-in case would be exactly the
	// process-accessing shape this stub exists to neutralize. That
	// contract is covered with pure fakes instead
	// (TestDaemonRecoverStarterResultMapFields and the synthetic
	// daemon-recover suites in daemon_recover_test.go; the ladder's
	// own quarantine behavior is covered in wsdashboard suites).
	bin := buildDashboardTestBinLD(t, "-X main.version=0.56.0-dev -X main.cutoverBackendStubForTest=empty -X github.com/kang-sw/devenv/internal/wsdashboard.detachedCutoverPhaseWaitForTest=1ms")
	for _, tc := range []struct {
		name       string
		active     bool
		wantReason string
		successor  string
		notWant    []string
		stderrWant string
		errorWants []string
	}{
		{
			name:       "without opt-in detached successor is classified from census",
			wantReason: "cutover_records_unresolved",
			successor:  "holder cutover recheck under dashboard.lock failed before minor floor advancement",
			stderrWant: "successor did not become ready",
			errorWants: []string{"successor did not become ready", "legacy holder descriptor remains"},
			notWant:    []string{"--cutover-stop-holders"},
		},
		{
			name:       "without opt-in live Go holder is classified active from census",
			active:     true,
			wantReason: "cutover_holders_active",
			successor:  "is still running",
			stderrWant: "successor did not become ready",
			errorWants: []string{"successor did not become ready", "is still running", "or re-run with --cutover-stop-holders"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			// Genuine detached starter (binary built above with the
			// linker-injected test-only detached cutover phase): the
			// 1ms start-wait below expires into census classification
			// instead of waiting out the production cutover phase.
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
			env = filterDaemonServeEnvironment(env)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte("0.55\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var holderSvc *core.Service
			if tc.active {
				holderSvc, _ = startPreCutoverHolder(t, dir, "core", "b")
			} else {
				if err := os.MkdirAll(filepath.Join(dir, "holders"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "holders", "legacy.json"), []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			staleEndpoint := writeStaleCutoverEndpoint(t, dir)

			args := []string{"--start-wait", "1ms"}
			stdout, stderr, exitErr := runDaemonStartCutoverBinary(t, bin, env, args)

			var exitStatus *exec.ExitError
			if !errors.As(exitErr, &exitStatus) || exitStatus.ExitCode() != 1 {
				t.Fatalf("non-serving exit = %v, want exit status 1 (stdout=%q stderr=%q)", exitErr, stdout, stderr)
			}
			// Stdout carries the executable-identity handshake line first
			// (the caller requested it via the identity environment), then
			// exactly one JSON result line.
			var jsonLines []string
			for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
				if strings.HasPrefix(line, "{") {
					jsonLines = append(jsonLines, line)
				}
			}
			if len(jsonLines) != 1 {
				t.Fatalf("non-serving stdout = %q, want identity line plus exactly one JSON result", stdout)
			}
			trimmed := jsonLines[0]
			var result map[string]any
			if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
				t.Fatalf("non-serving stdout = %q, want one JSON result: %v", stdout, err)
			}
			if result["outcome"] != "unavailable" || result["port"] != float64(0) || result["pid"] != float64(0) ||
				result["version"] != "0.56.0-dev" || result["reason"] != tc.wantReason {
				t.Fatalf("non-serving result = %v, want unavailable with zero identity, candidate version, reason %q", result, tc.wantReason)
			}
			errorText, _ := result["error"].(string)
			for _, want := range tc.errorWants {
				if !strings.Contains(errorText, want) {
					t.Fatalf("non-serving error = %q, want %q", errorText, want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(errorText, notWant) {
					t.Fatalf("non-serving error = %q, must not contain %q", errorText, notWant)
				}
			}
			if !strings.Contains(stderr, "ws-mcp daemon-start:") || !strings.Contains(stderr, tc.stderrWant) {
				t.Fatalf("non-serving stderr = %q, want starter failure containing %q", stderr, tc.stderrWant)
			}
			if strings.Contains(stderr, `"reason"`) {
				t.Fatalf("non-serving stderr = %q, JSON reason belongs on stdout only", stderr)
			}

			// The detached successor proves argv plumbing through its
			// redirected diagnostic log; wait for that causal record.
			wstestutil.Wait(t, "detached successor diagnostic", func() (bool, string) {
				raw, readErr := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
				return readErr == nil && strings.Contains(string(raw), tc.successor),
					fmt.Sprintf("%q (%v)", raw, readErr)
			})

			if raw, readErr := os.ReadFile(filepath.Join(dir, wsdashboard.MinorFloorFile)); readErr != nil || string(raw) != "0.55\n" {
				t.Fatalf("floor after non-serving refusal = %q (%v), want 0.55\\n", raw, readErr)
			}
			if raw, readErr := os.ReadFile(filepath.Join(dir, "endpoint.json")); readErr != nil || string(raw) != string(staleEndpoint) {
				t.Fatalf("stale endpoint after non-serving refusal = %q (%v), want pre-seeded bytes untouched", raw, readErr)
			}
			if !tc.active {
				if raw, readErr := os.ReadFile(filepath.Join(dir, "holders", "legacy.json")); readErr != nil || string(raw) != "{}\n" {
					t.Fatalf("legacy record after refusal = %q (%v), want untouched", raw, readErr)
				}
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(statErr) {
				t.Fatalf("metadata store created by refusal: %v", statErr)
			}
			if tc.active {
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				client, err := core.Dial(ctx, holderSvc.Endpoint())
				if err != nil {
					t.Fatal(err)
				}
				inv, listErr := client.List(ctx, core.ListOptions{})
				_ = client.Close()
				if listErr != nil || len(inv.Children) != 1 || inv.Children[0].State != "running" || inv.Children[0].Acked {
					t.Fatalf("holder child after refusal = %+v (%v), want the one running child preserved unacked", inv.Children, listErr)
				}
				if holderSvc.State() != "accepting" {
					t.Fatalf("holder state after refusal = %q, want accepting (not shut down)", holderSvc.State())
				}
			}
		})
	}
}

// writeStaleCutoverEndpoint seeds endpoint.json pointing at an inert
// loopback server that answers 404 to every probe, so starter health
// checks can only ever reach this fixture (never a static port that
// might belong to a real service on the host).
func writeStaleCutoverEndpoint(t *testing.T, dir string) []byte {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": 1, "port": port, "pid": 424242,
		"version": "0.55.9-dev", "token": "stale-token",
		"started_at": "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return raw
}

func filterDaemonServeEnvironment(env []string) []string {
	prefix := daemonStartServeEnvironment + "="
	out := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}

// The cutover boundary stages ride the same progress pipe as the
// canonical stages (by name, with no canonical sequence), unknown stages
// stay dropped, and every stage is recorded for the starter's own wait
// budgeting even when pipe progress is disabled.
func TestDaemonServeCutoverProgressForwardingAndRecording(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()

	s := &daemonStartServe{progressEnabled: true, output: pw}
	readDone := make(chan struct{})
	var (
		events  []wssplash.Event
		result  daemonServeResult
		readErr error
	)
	go func() {
		defer close(readDone)
		events, result, readErr = parseDaemonServeProgressStream(pr, "")
	}()

	for _, stage := range []string{
		wssplash.StageLock,
		daemonStartStageCutover,
		"unknown_stage_ignored",
		daemonStartStageCutoverRecovered,
		wssplash.StageServer,
	} {
		s.writeProgress(stage)
	}
	// Polling reports the latched cutover phase, not the latest wire
	// stage: the quick "server" after "cutover-recovered" must not
	// overwrite the transition before the waiter's next poll. The wire
	// assertion below proves the server stage itself is still forwarded.
	if stage, seq := s.successorProgress(); stage != daemonStartStageCutoverRecovered || seq != 5 {
		t.Fatalf("recorded progress = (%q, %d), want latched (%q, 5)", stage, seq, daemonStartStageCutoverRecovered)
	}
	s.writeOutcome(map[string]any{
		"outcome": wsdashboard.OutcomeStarted,
		"port":    4321,
		"pid":     99,
		"version": "0.56.0-dev",
	})

	wstestutil.WaitSignal(t, "cutover progress reader completed", readDone)
	if readErr != nil {
		t.Fatal(readErr)
	}
	wantEvents := []wssplash.Event{
		{Stage: wssplash.StageLock, Seq: 1, Total: wssplash.TotalStages},
		{Stage: daemonStartStageCutover},
		{Stage: daemonStartStageCutoverRecovered},
		{Stage: wssplash.StageServer, Seq: 5, Total: wssplash.TotalStages},
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("forwarded events = %+v, want %+v", events, wantEvents)
	}
	if result.Outcome != wsdashboard.OutcomeStarted || result.Version != "0.56.0-dev" {
		t.Fatalf("outcome = %+v", result)
	}

	// Recording is independent of pipe progress: the starter's phase
	// budget needs the stages even when no caller consumes the pipe.
	quiet := &daemonStartServe{}
	quiet.writeProgress("")
	if stage, seq := quiet.successorProgress(); stage != "" || seq != 0 {
		t.Fatalf("empty stage recorded as (%q, %d), want no record", stage, seq)
	}
	quiet.writeProgress(daemonStartStageCutover)
	quiet.writeProgress(daemonStartStageCutoverRecovered)
	if stage, seq := quiet.successorProgress(); stage != daemonStartStageCutoverRecovered || seq != 2 {
		t.Fatalf("quiet recorded progress = (%q, %d), want (%q, 2)", stage, seq, daemonStartStageCutoverRecovered)
	}
}

// The polling view latches only the cutover phase: quick intermediate
// stages (metadata/subsystems after "cutover", server/index after
// "cutover-recovered") never overwrite it before the waiter polls, and
// a new spawn clears the latch (and the recorded stage/sequence) so a
// previous spawn's phase cannot leak into the next wait.
func TestDaemonServeSuccessorProgressLatchesCutoverStages(t *testing.T) {
	quiet := &daemonStartServe{}
	for _, stage := range []string{wssplash.StageLock, daemonStartStageCutover, wssplash.StageMetadata} {
		quiet.writeProgress(stage)
	}
	if stage, seq := quiet.successorProgress(); stage != daemonStartStageCutover || seq != 3 {
		t.Fatalf("poll after quick metadata = (%q, %d), want latched (%q, 3)", stage, seq, daemonStartStageCutover)
	}
	quiet.writeProgress(wssplash.StageSubsystems)
	if stage, _ := quiet.successorProgress(); stage != daemonStartStageCutover {
		t.Fatalf("poll after subsystems = %q, want latched %q", stage, daemonStartStageCutover)
	}
	quiet.writeProgress(daemonStartStageCutoverRecovered)
	quiet.writeProgress(wssplash.StageServer)
	quiet.writeProgress(wssplash.StageIndex)
	if stage, seq := quiet.successorProgress(); stage != daemonStartStageCutoverRecovered || seq != 7 {
		t.Fatalf("poll after quick server/index = (%q, %d), want latched (%q, 7)", stage, seq, daemonStartStageCutoverRecovered)
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	defer pw.Close()
	s := &daemonStartServe{
		ctx:    context.Background(),
		dir:    t.TempDir(),
		output: pw,
		serveCommand: func([]string, dashboardServeHooks) int {
			return 0
		},
	}
	s.writeProgress(daemonStartStageCutoverRecovered)
	if stage, _ := s.successorProgress(); stage != daemonStartStageCutoverRecovered {
		t.Fatalf("pre-spawn poll = %q, want %q", stage, daemonStartStageCutoverRecovered)
	}
	if err := s.spawn(wsdashboard.DaemonArgs(0, false, 123)); err != nil {
		t.Fatal(err)
	}
	if stage, seq := s.successorProgress(); stage != "" || seq != 0 {
		t.Fatalf("poll after new spawn = (%q, %d), want cleared (\"\", 0)", stage, seq)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case code := <-s.done:
		if code != 0 {
			t.Fatalf("fake serve code = %d, want 0", code)
		}
	case <-ctx.Done():
		t.Fatalf("fake serve did not finish: %v", ctx.Err())
	}
	s.writeProgress(daemonStartStageCutover)
	if stage, seq := s.successorProgress(); stage != daemonStartStageCutover || seq != 1 {
		t.Fatalf("poll in new spawn after cutover = (%q, %d), want (%q, 1)", stage, seq, daemonStartStageCutover)
	}
}

// The real prepare release seam is synchronous: when the release call
// returns having granted admission, the admitted flag is already stored
// (and the running-done guard already reports the serve), so an
// observer ending immediately afterwards cannot exit over the admitted
// successor. A denied release returns with no admission, and an
// unlaunched serve never reports running.
func TestDaemonServePrepareReleaseAdmitsSynchronously(t *testing.T) {
	newServe := func() (*daemonStartServe, chan struct{}) {
		t.Helper()
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pr.Close(); pw.Close() })
		releaseServe := make(chan struct{})
		s := &daemonStartServe{
			ctx:    context.Background(),
			dir:    t.TempDir(),
			output: pw,
			serveCommand: func(_ []string, hooks dashboardServeHooks) int {
				if hooks.admission != nil && !hooks.admission() {
					return 0
				}
				<-releaseServe
				return 0
			},
		}
		return s, releaseServe
	}
	waitCode := func(s *daemonStartServe, want int) {
		t.Helper()
		wstestutil.Wait(t, "serve finished", func() (bool, string) {
			return s.finished.Load(), fmt.Sprint(s.admitted.Load())
		})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case code := <-s.done:
			if code != want {
				t.Fatalf("serve code = %d, want %d", code, want)
			}
		case <-ctx.Done():
			t.Fatalf("serve completion did not arrive: %v", ctx.Err())
		}
	}

	t.Run("granted release admits before it returns", func(t *testing.T) {
		s, releaseServe := newServe()
		release, err := s.prepare(wsdashboard.DaemonArgs(0, false, 123))
		if err != nil {
			t.Fatal(err)
		}
		if err := release(true); err != nil {
			t.Fatal(err)
		}
		if !s.admitted.Load() {
			t.Fatal("granted release returned before the admitted flag was stored")
		}
		if done, ok := s.admittedRunningDone(); !ok || done != s.done {
			t.Fatalf("admittedRunningDone after granted release = (%v, %v), want running serve", done, ok)
		}
		// The hasOutput outcome branch consults the same guard.
		if !s.hasOutput() {
			t.Fatal("fixture serve lost its output")
		}
		close(releaseServe)
		waitCode(s, 0)
	})

	t.Run("denied release admits nothing and cannot hang", func(t *testing.T) {
		s, _ := newServe()
		release, err := s.prepare(wsdashboard.DaemonArgs(0, false, 123))
		if err != nil {
			t.Fatal(err)
		}
		if err := release(false); err != nil {
			t.Fatal(err)
		}
		if s.admitted.Load() {
			t.Fatal("denied release stored admission")
		}
		if _, ok := s.admittedRunningDone(); ok {
			t.Fatal("denied serve reported running; starter would hang or be killed waiting")
		}
		waitCode(s, 0)
	})

	t.Run("unlaunched serve never reports running", func(t *testing.T) {
		s := &daemonStartServe{}
		if _, ok := s.admittedRunningDone(); ok {
			t.Fatal("unlaunched serve reported running")
		}
	})
}

// An admitted in-process serve that is still running keeps the starter
// process alive past the observer deadline; a serve that was never
// admitted, was denied, or already finished must not block the starter.
func TestDaemonServeAdmittedRunningOutlivesObserver(t *testing.T) {
	var nilServe *daemonStartServe
	if done, ok := nilServe.admittedRunningDone(); ok || done != nil {
		t.Fatalf("nil serve admittedRunningDone = (%v, %v), want (nil, false)", done, ok)
	}

	s := &daemonStartServe{done: make(chan int, 1)}
	if _, ok := s.admittedRunningDone(); ok {
		t.Fatal("never-admitted serve reported running")
	}
	s.admitted.Store(true)
	done, ok := s.admittedRunningDone()
	if !ok || done != s.done {
		t.Fatalf("admitted running serve = (%v, %v), want (done, true)", done, ok)
	}
	// The completion channel is empty because this test is the only sender;
	// the admitted serve owns the starter until it sends.
	select {
	case code := <-done:
		t.Fatalf("received %d before the serve finished", code)
	default:
	}
	s.done <- 7
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case code := <-done:
		if code != 7 {
			t.Fatalf("serve code = %d, want 7", code)
		}
	case <-ctx.Done():
		t.Fatalf("admitted serve completion did not arrive: %v", ctx.Err())
	}

	finished := &daemonStartServe{done: make(chan int, 1)}
	finished.admitted.Store(true)
	finished.finished.Store(true)
	finished.done <- 1
	if _, ok := finished.admittedRunningDone(); ok {
		t.Fatal("finished serve reported running; starter would block on a buffered code")
	}
}
