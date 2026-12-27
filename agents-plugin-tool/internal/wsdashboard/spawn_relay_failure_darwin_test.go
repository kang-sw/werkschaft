package wsdashboard

// Relay failure coverage through the real launch path. launchctl is a fake on
// an isolated PATH that records argv and copies the bootstrapped job, the test
// process plays the relay on the job's socket, and the process proof
// (relayInspect) and abort signal (relaySignal) are stubbed with synthetic
// pids (stubRelayHandoff). No launchd job, relay process, or real signal is
// ever created; the only real child is the direct-start script, which exits
// at once. Pre-handoff failures must yield exactly one direct child of the
// starter; post-handoff failures must never launch again.

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	relayFailureScope = "relayfail"
	// relayFailureToken marks launchCanonical's fallback diagnostic.
	relayFailureToken = "started directly"
)

var (
	relayFailureLabelRE  = regexp.MustCompile(`<key>Label</key><string>([^<]*)</string>`)
	relayFailureArgsRE   = regexp.MustCompile(`<key>ProgramArguments</key><array>(.*?)</array>`)
	relayFailureStringRE = regexp.MustCompile(`<string>([^<]*)</string>`)
)

// relayFailureJob is the relay job the starter bootstrapped.
type relayFailureJob struct{ label, program, sock, nonce string }

type relayFailureRig struct {
	dir, child, launchctlLog, plist string

	mu  sync.Mutex
	job relayFailureJob
}

// newRelayFailureRig enables the relay under a test label scope with a fake
// launchctl as the only PATH entry; its bootstrap copies the job plist and
// exits with bootstrapExit, bootout succeeds, anything else fails. The
// dashboard child prints the expected identity line and records its PPID.
func newRelayFailureRig(t *testing.T, bootstrapExit int) *relayFailureRig {
	t.Helper()
	oldScope, oldDirect, oldBudget := relayLabelScopeForTest, relayForceDirect.Load(), relayConnectBudget
	relayLabelScopeForTest = relayFailureScope
	relayForceDirect.Store(false)
	t.Cleanup(func() {
		relayLabelScopeForTest, relayConnectBudget = oldScope, oldBudget
		relayForceDirect.Store(oldDirect)
	})
	bin := wstestutil.CanonicalTempDir(t)
	r := &relayFailureRig{
		dir:          wstestutil.CanonicalTempDir(t),
		launchctlLog: filepath.Join(bin, "argv.log"),
		plist:        filepath.Join(bin, "job.plist"),
	}
	r.child = filepath.Join(r.dir, "ws-mcp-dashboard")
	launchctl := fmt.Sprintf(`#!/bin/sh
echo "$*" >> '%[1]s'
case "$1" in
bootstrap) /bin/cp "$3" '%[2]s.tmp' && /bin/mv '%[2]s.tmp' '%[2]s'; exit %[3]d ;;
bootout) exit 0 ;;
*) exit 2 ;;
esac
`, r.launchctlLog, r.plist, bootstrapExit)
	child := fmt.Sprintf("#!/bin/sh\necho \"%s$%s\"\necho \"$PPID\" >> '%s'\n",
		wsexecidentity.LinePrefix, wsexecidentity.ExpectedEnvironment, filepath.Join(r.dir, "runs"))
	for path, script := range map[string]string{filepath.Join(bin, "launchctl"): launchctl, r.child: child} {
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return r
}

// patientRelay lets the test-played relay connect within the global wait
// budget instead of the production relay-connect budget.
func (r *relayFailureRig) patientRelay(t *testing.T) {
	t.Helper()
	relayConnectBudget = time.Until(wstestutil.WaitDeadline(t))
}

func (r *relayFailureRig) spawn(ctx context.Context, strict bool) (<-chan error, error) {
	return SpawnDetachedContextWithExit(ctx, r.child, DaemonArgs(0, false, 0), r.dir, strict)
}

type relayFailureSpawn struct {
	done <-chan error
	err  error
}

func (r *relayFailureRig) spawnAsync(ctx context.Context) <-chan relayFailureSpawn {
	out := make(chan relayFailureSpawn, 1)
	go func() {
		done, err := r.spawn(ctx, false)
		out <- relayFailureSpawn{done, err}
	}()
	return out
}

func relayFailureLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// readJob parses the last bootstrapped job plist.
func (r *relayFailureRig) readJob(t *testing.T) relayFailureJob {
	t.Helper()
	raw, err := os.ReadFile(r.plist)
	if err != nil {
		t.Fatalf("no relay job was bootstrapped: %v", err)
	}
	label := relayFailureLabelRE.FindSubmatch(raw)
	array := relayFailureArgsRE.FindSubmatch(raw)
	if label == nil || array == nil {
		t.Fatalf("unparsable relay job:\n%s", raw)
	}
	var args []string
	for _, m := range relayFailureStringRE.FindAllSubmatch(array[1], -1) {
		args = append(args, html.UnescapeString(string(m[1])))
	}
	if len(args) < 5 || args[1] != wsproctree.DashboardRelayCommand {
		t.Fatalf("relay job argv = %q", args)
	}
	return relayFailureJob{label: html.UnescapeString(string(label[1])), program: args[0], sock: args[2], nonce: args[3]}
}

// awaitJob waits for the bootstrap and publishes the job to the relay proof.
func (r *relayFailureRig) awaitJob(t *testing.T) relayFailureJob {
	t.Helper()
	wstestutil.Wait(t, "relay job bootstrapped", func() (bool, string) {
		_, err := os.Stat(r.plist)
		return err == nil, fmt.Sprint(err)
	})
	job := r.readJob(t)
	r.mu.Lock()
	r.job = job
	r.mu.Unlock()
	return job
}

func (r *relayFailureRig) currentJob() relayFailureJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job
}

// relayFailureRelayProc is the proof a launchd relay for job passes; this
// test process is the socket peer.
func relayFailureRelayProc(job relayFailureJob) wsproctree.ProcInfo {
	return wsproctree.ProcInfo{
		PID: os.Getpid(), PPID: 1, UID: procOwner(), Birth: "relay-birth", ImagePath: job.program, CmdlineKnown: true,
		Cmdline: []string{job.program, wsproctree.DashboardRelayCommand, job.sock, job.nonce, job.label},
	}
}

// relayFailureDaemonProc is the proof of the synthetic relay-launched daemon.
func relayFailureDaemonProc(job relayFailureJob, birth string) wsproctree.ProcInfo {
	return wsproctree.ProcInfo{
		PID: relayHandoffDaemonPID, PPID: os.Getpid(), UID: procOwner(), Birth: birth, ImagePath: job.program, CmdlineKnown: true,
		Cmdline: []string{job.program, "dashboard", RelayFDFlag},
	}
}

// relayFailureNoProof fails the test on any process proof.
func relayFailureNoProof(t *testing.T) func(context.Context, int) (wsproctree.ProcInfo, bool, error) {
	return func(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
		t.Errorf("unexpected process proof of pid %d", pid)
		return wsproctree.ProcInfo{}, false, nil
	}
}

// relayFailureRelayOnly proves only the relay peer.
func (r *relayFailureRig) relayFailureRelayOnly(t *testing.T) func(context.Context, int) (wsproctree.ProcInfo, bool, error) {
	return func(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
		if pid != os.Getpid() {
			t.Errorf("unexpected process proof of pid %d", pid)
			return wsproctree.ProcInfo{}, false, nil
		}
		return relayFailureRelayProc(r.currentJob()), true, nil
	}
}

// dialRelay connects to job's socket as its relay and sends a hello carrying
// nonce. The write may fail when the starter already rejected the peer.
func dialRelay(t *testing.T, job relayFailureJob, nonce []byte) *net.UnixConn {
	t.Helper()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: job.sock, Net: "unix"})
	if err != nil {
		t.Fatalf("dial relay socket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write(append([]byte(relayHelloMagic), nonce...))
	return conn
}

func relayFailureNonce(t *testing.T, job relayFailureJob) []byte {
	t.Helper()
	nonce, err := hex.DecodeString(job.nonce)
	if err != nil || len(nonce) != relayNonceSize {
		t.Fatalf("job nonce %q: %v", job.nonce, err)
	}
	return nonce
}

// assertNoRelayGrant requires the starter to close the connection without
// sending any byte or descriptor.
func assertNoRelayGrant(t *testing.T, conn *net.UnixConn) {
	t.Helper()
	buf := make([]byte, relayGrantSize)
	oob := make([]byte, unix.CmsgSpace(4*relayGrantFDs))
	n, oobn, _, _, err := conn.ReadMsgUnix(buf, oob)
	if n != 0 || oobn != 0 || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("rejected relay read %d bytes and %d control bytes (err %v); want the connection closed without a grant", n, oobn, err)
	}
}

// assertOneDirectChild requires a successful start whose only child is a
// direct child of this starter, and wantDiag fallback diagnostics.
func (r *relayFailureRig) assertOneDirectChild(t *testing.T, done <-chan error, err error, wantDiag int) {
	t.Helper()
	if err != nil || done == nil {
		t.Fatalf("spawn = done %v, err %v; want a started dashboard", done, err)
	}
	if err := recvRelayHandoff(t, "direct child exit", done); err != nil {
		t.Fatalf("direct child exit = %v", err)
	}
	r.assertDirectChildren(t, 1)
	diag := 0
	for _, name := range []string{"dashboard.stderr.log", "dashboard.stderr.log.1"} {
		raw, _ := os.ReadFile(filepath.Join(r.dir, name))
		diag += strings.Count(string(raw), relayFailureToken)
	}
	if diag != wantDiag {
		t.Fatalf("fallback diagnostics = %d, want %d", diag, wantDiag)
	}
}

func (r *relayFailureRig) assertDirectChildren(t *testing.T, want int) {
	t.Helper()
	runs := relayFailureLines(t, filepath.Join(r.dir, "runs"))
	if len(runs) != want || slices.ContainsFunc(runs, func(ppid string) bool { return ppid != strconv.Itoa(os.Getpid()) }) {
		t.Fatalf("direct children by PPID = %q, want %d child(ren) of starter %d", runs, want, os.Getpid())
	}
}

// assertOnlyOwnLabelBootedOut requires exactly one bootstrap of job and one
// bootout of its own test-scoped label, and no other launchctl use.
func (r *relayFailureRig) assertOnlyOwnLabelBootedOut(t *testing.T, job relayFailureJob) {
	t.Helper()
	if !relayTestLabelPattern.MatchString(job.label) || !strings.HasPrefix(job.label, relayTestLabelPrefix+relayFailureScope+".") {
		t.Fatalf("relay label %q is not in the test scope", job.label)
	}
	domain := launchdDomain()
	calls := relayFailureLines(t, r.launchctlLog)
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "bootstrap "+domain+" ") || calls[1] != "bootout "+domain+"/"+job.label {
		t.Fatalf("launchctl calls = %q; want one bootstrap and the bootout of %s", calls, job.label)
	}
}

// assertSocketRetired requires the socket unlinked with its directory, so a
// late relay can never connect.
func assertSocketRetired(t *testing.T, job relayFailureJob) {
	t.Helper()
	if _, err := os.Stat(filepath.Dir(job.sock)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("relay socket directory survived the fallback: %v", err)
	}
	if c, err := net.Dial("unix", job.sock); err == nil {
		_ = c.Close()
		t.Fatal("a late relay could still connect after the fallback")
	}
}

// TestRelayFailureConnectTimeoutFallsBackOnce: a bootstrapped job whose relay
// never connects within the relay-connect budget falls back, inside the
// still-live start context, to exactly one direct child; the socket is gone
// before a late relay could connect and only the job's own label is booted out.
func TestRelayFailureConnectTimeoutFallsBackOnce(t *testing.T) {
	r := newRelayFailureRig(t, 0)
	relayConnectBudget = 0 // the accept deadline has expired when no relay connected
	stubs := stubRelayHandoff(t, relayFailureNoProof(t))
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done, err := r.spawn(ctx, false)
	if ctx.Err() != nil {
		t.Fatalf("start context ended before the fallback: %v", ctx.Err())
	}
	r.assertOneDirectChild(t, done, err, 1)
	job := r.readJob(t)
	r.assertOnlyOwnLabelBootedOut(t, job)
	assertSocketRetired(t, job)
	if _, signals := stubs.counts(); len(signals) != 0 {
		t.Fatalf("signals = %v", signals)
	}
}

// TestRelayFailureHandshakeRejectionFallsBackOnce: a peer that is not this
// launch's relay (wrong nonce, not a launchd job, another launch's socket)
// never receives a grant, and the starter falls back to one direct child.
func TestRelayFailureHandshakeRejectionFallsBackOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*wsproctree.ProcInfo)
		nonce  func([]byte)
	}{
		{name: "wrong-nonce", nonce: func(n []byte) { n[0] ^= 0xff }},
		{name: "not-launchd-job", mutate: func(p *wsproctree.ProcInfo) { p.PPID = os.Getppid() }},
		{name: "other-launch-socket", mutate: func(p *wsproctree.ProcInfo) { p.Cmdline[2] = "/tmp/wsr-other/" + relaySocketName }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRelayFailureRig(t, 0)
			r.patientRelay(t)
			stubs := stubRelayHandoff(t, func(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
				if pid != os.Getpid() {
					t.Errorf("unexpected process proof of pid %d", pid)
					return wsproctree.ProcInfo{}, false, nil
				}
				p := relayFailureRelayProc(r.currentJob())
				if tc.mutate != nil {
					tc.mutate(&p)
				}
				return p, true, nil
			})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			res := r.spawnAsync(ctx)
			job := r.awaitJob(t)
			nonce := relayFailureNonce(t, job)
			if tc.nonce != nil {
				tc.nonce(nonce)
			}
			assertNoRelayGrant(t, dialRelay(t, job, nonce))
			out := recvRelayHandoff(t, "spawn result", res)
			r.assertOneDirectChild(t, out.done, out.err, 1)
			r.assertOnlyOwnLabelBootedOut(t, job)
			assertSocketRetired(t, job)
			if _, signals := stubs.counts(); len(signals) != 0 {
				t.Fatalf("signals = %v", signals)
			}
		})
	}
}

// TestRelayFailurePostGrantReportNeverLaunchesTwice: after the grant only a
// failed-start report whose exit-notify writer is proven closed may fall back
// (once); an ambiguous failure report or a lost report is final, starts no
// direct child, and never proves or signals a pid.
func TestRelayFailurePostGrantReportNeverLaunchesTwice(t *testing.T) {
	for _, mode := range []string{"failed-start", "ambiguous-failure", "no-report"} {
		t.Run(mode, func(t *testing.T) {
			r := newRelayFailureRig(t, 0)
			r.patientRelay(t)
			stubs := stubRelayHandoff(t, r.relayFailureRelayOnly(t))
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			res := r.spawnAsync(ctx)
			job := r.awaitJob(t)
			conn := dialRelay(t, job, relayFailureNonce(t, job))
			files, _, _, err := recvRelayGrant(conn)
			if err != nil {
				t.Fatalf("relay grant: %v", err)
			}
			t.Cleanup(files.close)
			switch mode {
			case "failed-start":
				files.close() // no daemon holds the exit-notify writer
				if err := writeRelayFrame(conn, relayReportFail, 0); err != nil {
					t.Fatal(err)
				}
			case "ambiguous-failure":
				if err := writeRelayFrame(conn, relayReportFail, relayHandoffDaemonPID); err != nil {
					t.Fatal(err)
				}
				if rest, err := io.ReadAll(conn); err != nil || len(rest) != 0 {
					t.Fatalf("starter answered an ambiguous report with %q (err %v)", rest, err)
				}
				files.close() // the relay stopped its unconfirmed child
			case "no-report":
				files.close()
				_ = conn.Close()
			}
			out := recvRelayHandoff(t, "spawn result", res)
			if mode == "failed-start" {
				r.assertOneDirectChild(t, out.done, out.err, 1)
			} else {
				if out.err == nil || out.done != nil {
					t.Fatalf("spawn = done %v, err %v; want a final error", out.done, out.err)
				}
				r.assertDirectChildren(t, 0)
			}
			r.assertOnlyOwnLabelBootedOut(t, job)
			if inspects, signals := stubs.counts(); inspects != 1 || len(signals) != 0 {
				t.Fatalf("proofs = %d, signals = %v; want only the relay proof", inspects, signals)
			}
		})
	}
}

// TestRelayFailureIdentityAbortSignalsOnlyProvenDaemon: a confirmed
// relay-launched daemon that fails the identity check is signalled only
// while its exit-notify writer is open and a fresh proof matches its
// incarnation. An exited daemon is neither proven again nor signalled; a
// reused birth is never signalled and, with its exit unproven, ends the start
// without a retry. No direct child is started in any case.
func TestRelayFailureIdentityAbortSignalsOnlyProvenDaemon(t *testing.T) {
	for _, mode := range []string{"proven", "exited", "reused-birth"} {
		t.Run(mode, func(t *testing.T) {
			r := newRelayFailureRig(t, 0)
			r.patientRelay(t)
			var (
				mu             sync.Mutex
				notify         *os.File
				daemonInspects int
			)
			closeNotify := func() {
				mu.Lock()
				f := notify
				mu.Unlock()
				if f != nil {
					_ = f.Close()
				}
			}
			abortProof := make(chan struct{})
			stubs := stubRelayHandoff(t, func(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
				job := r.currentJob()
				switch pid {
				case os.Getpid():
					return relayFailureRelayProc(job), true, nil
				case relayHandoffDaemonPID:
					mu.Lock()
					daemonInspects++
					n := daemonInspects
					mu.Unlock()
					if n == 2 && mode == "reused-birth" {
						close(abortProof)
						return relayFailureDaemonProc(job, "birth-b"), true, nil
					}
					return relayFailureDaemonProc(job, "birth-a"), true, nil
				}
				t.Errorf("unexpected process proof of pid %d", pid)
				return wsproctree.ProcInfo{}, false, nil
			})
			stubs.onSignal = func(int) { closeNotify() } // the signalled daemon exits
			staged, sum, err := prepareLaunchCandidate(r.child, r.dir)
			if err != nil {
				t.Fatal(err)
			}
			base, cancelBase := wstestutil.WaitContext(t)
			defer cancelBase()
			ctx, cancel := context.WithCancel(base)
			defer cancel()
			res := make(chan error, 1)
			go func() {
				h, err := startLaunchDetachedAttempt(ctx, staged, sum, DaemonArgs(0, false, 0), r.dir, nil, nil, detachCold)
				if h != nil {
					t.Errorf("identity failure returned a launch handle")
				}
				res <- err
			}()
			job := r.awaitJob(t)
			conn := dialRelay(t, job, relayFailureNonce(t, job))
			files, gotSum, _, err := recvRelayGrant(conn)
			if err != nil || gotSum != sum {
				t.Fatalf("relay grant: sum %q, err %v", gotSum, err)
			}
			t.Cleanup(files.close)
			mu.Lock()
			notify = files.notify
			mu.Unlock()
			if err := writeRelayFrame(conn, relayReportPID, relayHandoffDaemonPID); err != nil {
				t.Fatal(err)
			}
			if kind, pid, err := readRelayHandoffFrame(t, conn); err != nil || kind != relayConfirm || pid != relayHandoffDaemonPID {
				t.Fatalf("confirm = %q %d, %v", kind, pid, err)
			}
			if mode == "exited" {
				closeNotify()
			}
			if _, err := files.stdout.Write([]byte(wsexecidentity.LinePrefix + strings.Repeat("0", 64) + "\n")); err != nil {
				t.Fatal(err)
			}
			if mode == "reused-birth" {
				wstestutil.WaitSignal(t, "abort-time proof", abortProof)
				cancel() // the start ends while the writer stays open
			}
			err = recvRelayHandoff(t, "launch attempt", res)
			inspects, signals := stubs.counts()
			switch mode {
			case "proven":
				if !errors.Is(err, errLaunchIdentity) || !reflect.DeepEqual(signals, []int{relayHandoffDaemonPID}) {
					t.Fatalf("attempt = %v, signals %v; want a retryable identity failure after one signal", err, signals)
				}
			case "exited":
				if !errors.Is(err, errLaunchIdentity) || len(signals) != 0 || inspects != 2 {
					t.Fatalf("attempt = %v, proofs %d, signals %v; want a retryable identity failure without a second proof", err, inspects, signals)
				}
			case "reused-birth":
				if errors.Is(err, errLaunchIdentity) || !errors.Is(err, context.Canceled) || len(signals) != 0 {
					t.Fatalf("attempt = %v, signals %v; want a final unproven-exit error without a signal", err, signals)
				}
			}
			r.assertDirectChildren(t, 0)
			if calls := relayFailureLines(t, r.launchctlLog); len(calls) != 1 || !strings.HasPrefix(calls[0], "bootstrap ") {
				t.Fatalf("launchctl calls = %q; want only the bootstrap", calls)
			}
		})
	}
}

// TestRelayFailureRelayRejectsMalformedRights: a grant with a surplus
// descriptor, a descriptor of the wrong type, or a non-hex image hash starts
// nothing, reports a failed start, and keeps none of the received
// descriptors (every granted pipe reaches EOF once the starter's ends close).
func TestRelayFailureRelayRejectsMalformedRights(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		surplus, regularNotify bool
		sum                    string
	}{
		{name: "surplus-descriptor", surplus: true, sum: relayHandoffSum},
		{name: "wrong-descriptor-type", regularNotify: true, sum: relayHandoffSum},
		{name: "non-hex-sum", sum: strings.Repeat("zz", 32)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startRelayHandoffRelaySide(t)
			null, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer null.Close()
			var readers, writers []*os.File
			pipe := func() int {
				r, w := relayHandoffPipe(t)
				readers, writers = append(readers, r), append(writers, w)
				return int(w.Fd())
			}
			fds := []int{int(null.Fd()), pipe(), int(relayHandoffLog(t).Fd())}
			if tc.regularNotify {
				fds = append(fds, int(relayHandoffLog(t).Fd()))
			} else {
				fds = append(fds, pipe())
			}
			if tc.surplus {
				fds = append(fds, pipe())
			}
			grant := append([]byte(relayGrantMagic), 0, 0, 0x13, 0x88)
			grant = append(grant, tc.sum...)
			if _, _, err := s.starter.WriteMsgUnix(grant, unix.UnixRights(fds...), nil); err != nil {
				t.Fatal(err)
			}
			if kind, pid, err := readRelayHandoffFrame(t, s.starter); err != nil || kind != relayReportFail || pid != 0 {
				t.Fatalf("report = %q %d, %v; want a failed start", kind, pid, err)
			}
			if err := recvRelayHandoff(t, "relayHandoff result", s.done); err == nil {
				t.Fatal("malformed grant accepted")
			}
			if s.started.Load() != 0 {
				t.Fatal("a daemon was started for a malformed grant")
			}
			for _, w := range writers {
				_ = w.Close()
			}
			for i, r := range readers {
				eof := make(chan error, 1)
				go func() {
					_, err := io.Copy(io.Discard, r)
					eof <- err
				}()
				if err := recvRelayHandoff(t, fmt.Sprintf("granted pipe %d EOF", i), eof); err != nil {
					t.Fatalf("granted pipe %d: %v", i, err)
				}
			}
		})
	}
}

// TestRelayFailureDirectSeamsNeverSubmitJobs: with the relay enabled, the
// fixture seam (ForceDirectDashboardLaunch) and strict starts launch exactly
// one direct child without invoking launchctl or writing a fallback
// diagnostic.
func TestRelayFailureDirectSeamsNeverSubmitJobs(t *testing.T) {
	for _, mode := range []string{"fixture", "strict"} {
		t.Run(mode, func(t *testing.T) {
			r := newRelayFailureRig(t, 0)
			stubRelayHandoff(t, relayFailureNoProof(t))
			if mode == "fixture" {
				ForceDirectDashboardLaunch() // restored by the rig's cleanup
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			done, err := r.spawn(ctx, mode == "strict")
			r.assertOneDirectChild(t, done, err, 0)
			if calls := relayFailureLines(t, r.launchctlLog); len(calls) != 0 {
				t.Fatalf("launchctl calls = %q; want none", calls)
			}
		})
	}
}
