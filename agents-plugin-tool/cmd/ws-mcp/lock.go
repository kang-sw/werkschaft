package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
)

const (
	lockDrainTimeout = 3 * time.Second
	lockAdmitTimeout = 5 * time.Second
)

// Proof seams. Production fences the supervisor domain and releases the lease
// directly; tests replace them (before any controller runs, and restore them
// afterwards) to inject scanner classifications such as *wslock.ProofChurnError.
var (
	lockFenceDomain  = func(ctx context.Context, d wslock.Domain) error { return d.Fence(ctx) }
	lockReleaseLease = func(ctx context.Context, lease *wslock.Lease) error { return lease.ReleaseContext(ctx) }
)

// lockControllerOptions makes controller inputs explicit. Hosted holders invoke
// the same native entry point with their domain UUID, cwd, environment and stdio.
type lockControllerOptions struct {
	Runtime                                  *lockRuntime
	Workspace                                *wslock.Workspace
	Remote                                   lockRemoteOptions
	Lane, ETA, Domain, LockRoot, ProfileFile string
	Priority                                 string
	Owner                                    string
	DisableLaneFallback                      bool
	Exclusive, JobBreakaway                  bool
	Executable, Cwd                          string
	Env                                      []string
	Payload                                  []string
	Stdin                                    io.Reader
	Stdout, Stderr                           io.Writer
	Timeout                                  time.Duration
	MaxCPUCount                              int
	// RaceAddress and RaceToken name a race_group sibling's daemon grant
	// endpoint; both empty means the attempt is ungated. Local and remote
	// controllers ask for the winner grant after acquisition and before any
	// sync byte or payload admission.
	RaceAddress, RaceToken string
	// clock drives the queue drain, BeforeRun guard and separate payload timer.
	clock wslockremote.Clock
	// admitContext bounds each anchor admission independently of the payload
	// timer. Nil uses context.WithTimeout with lockAdmitTimeout; tests may
	// inject a fake clock.
	admitContext func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// admit gives one anchor admission its own bounded child context without
// deriving it from the payload timer. A committed admission is returned raw:
// cancellation racing a successful handoff never rewrites the result.
func (o lockControllerOptions) admit(ctx context.Context, d wslock.Anchor, p wslock.StartGatePayload) error {
	admitContext := context.WithTimeout
	if o.admitContext != nil {
		admitContext = o.admitContext
	}
	admitCtx, cancel := admitContext(ctx, lockAdmitTimeout)
	defer cancel()
	return d.Admit(admitCtx, p)
}

func lockMain(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	rt := processLockRuntime()
	rt.Executable, _ = os.Executable() // CLI rsync bridge; embedded callers supply an explicit bridge executable.
	rt.Stdin, rt.Stdout, rt.Stderr = stdin, stdout, stderr
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, lockStopSignals()...)
	defer signal.Stop(stops)
	rt.Stops = stops
	return runLockCommand(context.Background(), argv, rt)
}

func runLockCommand(ctx context.Context, argv []string, rt lockRuntime) (code int) {
	if rt.Stdout == nil {
		rt.Stdout = io.Discard
	}
	if rt.Stderr == nil {
		rt.Stderr = io.Discard
	}
	rt.Env = append([]string{}, rt.Env...)
	if !filepath.IsAbs(rt.Dir) {
		return lockError(rt.Stderr, 2, errors.New("lock runtime requires an absolute directory"))
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			code = lockError(rt.Stderr, 3, fmt.Errorf("controller panic: %v", recovered))
		}
	}()
	stdin, stdout, stderr := rt.Stdin, rt.Stdout, rt.Stderr
	probe := len(argv) > 0 && argv[0] == "probe"
	if len(argv) > 0 && (argv[0] == "run" || probe) {
		argv = argv[1:]
	}
	fs := flag.NewFlagSet("lock", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	opts := lockControllerOptions{Runtime: &rt, Env: rt.Env, Executable: rt.Executable, Stdin: stdin, Stdout: stdout, Stderr: stderr}
	opts.Remote.Probe = probe
	fs.StringVar(&opts.Remote.Profile, "profile", "", "global remote SSH profile")
	fs.StringVar(&opts.Remote.Project, "project", "", "remote project name (default: repository or worktree name)")
	fs.StringVar(&opts.Remote.Worktree, "worktree", "", "source worktree (default current directory)")
	fs.StringVar(&opts.Cwd, "cwd", "", "relative remote working directory")
	fs.StringVar(&opts.Remote.SSHProgram, "ssh-program", "", "")
	fs.StringVar(&opts.Remote.SCPProgram, "scp-program", "", "")
	fs.StringVar(&opts.Remote.EnvJSON, "env-json", "", "explicit remote environment overlay")
	fs.StringVar(&opts.Remote.CancelAddress, "cancel-address", "", "")
	fs.StringVar(&opts.Remote.CancelToken, "cancel-token", "", "")
	fs.StringVar(&opts.RaceAddress, "race-address", "", "")
	fs.StringVar(&opts.RaceToken, "race-token", "", "")
	var timeoutSec int
	fs.IntVar(&timeoutSec, "timeout-sec", 0, "payload execution timeout in seconds")
	fs.BoolVar(&opts.Remote.Hold, "hold", false, "hold a remote slot while running the command locally")
	fs.StringVar(&opts.Remote.SyncMode, "sync-mode", "", "remote sync mode")
	fs.BoolVar(&opts.Remote.Shell, "shell", false, "run one shell line on the remote")
	var cmdFile string
	fs.StringVar(&cmdFile, "cmd-file", "", "")
	fs.Var((*lockPathFlags)(&opts.Remote.Sync), "sync", "relative directory or regular file to sync, or . for the worktree (repeatable)")
	fs.Var((*lockPathFlags)(&opts.Remote.SyncExcludes), "sync-exclude", "Profile only: extra sync exclude glob (repeatable; merged with exec.lock_sync_excludes)")
	fs.StringVar(&opts.Remote.FetchDest, "fetch-dest", "", "local root-relative fetch destination prefix")
	fs.Var((*lockPathFlags)(&opts.Remote.Fetch), "fetch", "relative artifact path to fetch (repeatable)")
	fs.StringVar(&opts.Lane, "lane", "default", "lock lane")
	fs.StringVar(&opts.ETA, "eta", "", "estimated duration (display only)")
	fs.StringVar(&opts.Owner, "owner", "", "queue owner identity")
	fs.BoolVar(&opts.Exclusive, "exclusive", false, "claim all slots in the lane exclusively")
	fs.StringVar(&opts.Priority, "priority", wslock.PriorityNormal, "queue priority: normal, or user to run ahead of normal waiters (human terminal: ws-mcp lock --priority user -- PROGRAM [ARGS...])")
	fs.BoolVar(&opts.JobBreakaway, "job-breakaway", false, "Windows only: allow descendants to use CREATE_BREAKAWAY_FROM_JOB (a lane profile with \"job_breakaway\": true enables it even when this is false)")
	fs.DurationVar(&opts.Timeout, "timeout", 0, "payload execution timeout (maximum 168h)")
	fs.StringVar(&opts.Domain, "domain", "", "containment domain UUID")
	fs.StringVar(&opts.LockRoot, "lock-root", "", "explicit lock root")
	fs.StringVar(&opts.ProfileFile, "profile-file", "", "lane profile JSON (default ~/.werkschaft/sys_lock_profile.json); its \"job_breakaway\": true overrides --job-breakaway=false")
	// Require the separator so payload flags never become controller options.
	printDefaults := func() {
		visible := flag.NewFlagSet("lock", flag.ContinueOnError)
		visible.SetOutput(stderr)
		fs.VisitAll(func(f *flag.Flag) {
			if f.Usage != "" {
				visible.Var(f.Value, f.Name, f.Usage)
				visible.Lookup(f.Name).DefValue = f.DefValue
			}
		})
		visible.PrintDefaults()
	}
	split := -1
	help := false
	for i, arg := range argv {
		if arg == "-h" || arg == "-help" || arg == "--help" || arg == "--h" {
			help = true
		}
		if arg == "--" {
			split = i
			break
		}
	}
	if help || split < 0 {
		lockError(stderr, 2, errors.New("usage: lock [options] -- PROGRAM [ARGS...]"))
		printDefaults()
		return 2
	}
	if err := fs.Parse(argv[:split]); err != nil {
		return lockError(stderr, 2, err)
	}
	if fs.NArg() != 0 {
		return lockError(stderr, 2, errors.New("unexpected positional controller arguments"))
	}
	opts.Payload = argv[split+1:]
	if cmdFile != "" {
		var err error
		cmdFile, err = rt.abs(cmdFile)
		if err != nil {
			return lockError(stderr, 2, err)
		}
	}
	if opts.LockRoot != "" {
		opts.LockRoot, _ = rt.abs(opts.LockRoot)
	}
	if opts.ProfileFile != "" {
		opts.ProfileFile, _ = rt.abs(opts.ProfileFile)
	}
	if err := loadLockCommandFile(&opts, cmdFile); err != nil {
		return lockError(stderr, 2, err)
	}
	raceSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "race-address" || f.Name == "race-token" {
			raceSet = true
		}
	})
	if raceSet && (opts.RaceAddress == "" || opts.RaceToken == "") {
		return lockError(stderr, 2, errors.New("race_group gate requires both --race-address and --race-token"))
	}
	if probe {
		bad := ""
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "sync", "sync-exclude", "fetch", "fetch-dest", "sync-mode", "job-breakaway", "exclusive", "priority", "owner", "hold", "timeout", "lock-root", "profile-file", "eta", "race-address", "race-token":
				bad = f.Name
			}
		})
		if bad != "" {
			return lockError(stderr, 2, fmt.Errorf("lock probe rejects --%s", bad))
		}
		if opts.Remote.Profile == "" {
			return lockError(stderr, 2, errors.New("lock probe requires a nonempty --profile"))
		}
		if err := wslockremote.ValidateProbeTimeoutSec(int64(timeoutSec)); err != nil {
			return lockError(stderr, 2, err)
		}
	}
	var secondsSet, durationSet, prioritySet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "timeout":
			durationSet = true
		case "timeout-sec":
			secondsSet = true
		case "priority":
			prioritySet = true
		}
	})
	syncModePresent := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "sync-mode" {
			syncModePresent = true
		}
	})
	if syncModePresent && (opts.Remote.Profile == "" || (opts.Remote.SyncMode != "incremental" && opts.Remote.SyncMode != "ephemeral")) {
		return lockError(stderr, 2, errors.New("--sync-mode requires --profile and must be incremental or ephemeral"))
	}
	if opts.Remote.Hold {
		bad := ""
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "sync", "sync-exclude", "fetch", "fetch-dest", "sync-mode", "job-breakaway", "race-address", "race-token":
				bad = f.Name
			}
		})
		if bad != "" {
			return lockError(stderr, 2, fmt.Errorf("--hold rejects --%s", bad))
		}
	}
	if prioritySet && opts.Priority == "" {
		return lockError(stderr, 2, fmt.Errorf("invalid priority %q: must be %q or %q", opts.Priority, wslock.PriorityNormal, wslock.PriorityUser))
	}
	if secondsSet && durationSet {
		return lockError(stderr, 2, errors.New("use only one of --timeout and --timeout-sec"))
	}
	if secondsSet {
		if err := wslock.ValidateTimeoutSec(int64(timeoutSec)); !opts.Remote.Probe && err != nil {
			return lockError(stderr, 2, err)
		}
		opts.Timeout = time.Duration(timeoutSec) * time.Second
	}
	opts.Remote.TimeoutSet = secondsSet || durationSet
	if opts.Remote.Profile == "" {
		remoteFlag := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "profile", "project", "worktree", "cwd", "ssh-program", "scp-program", "shell", "sync", "sync-exclude", "fetch", "fetch-dest", "env-json", "cancel-address", "cancel-token", "hold", "sync-mode":
				remoteFlag = true
			}
		})
		if remoteFlag {
			return lockError(stderr, 2, errors.New("remote options require a nonempty --profile"))
		}
	}
	if opts.Remote.CancelAddress != "" || opts.Remote.CancelToken != "" {
		cancel, complete, err := startLockRemoteCancel(opts.Remote.CancelAddress, opts.Remote.CancelToken)
		if err != nil {
			return lockError(stderr, 2, err)
		}
		defer complete()
		opts.Remote.Cancel = cancel
	}
	if opts.Remote.Profile == "" {
		opts.Cwd = rt.Dir
	}
	return runLockController(ctx, opts, rt.Stops)
}

func lockError(stderr io.Writer, code int, err error) int {
	// Paths and OS diagnostics may contain newlines; each diagnostic is one line.
	fmt.Fprintln(stderr, "ws-mcp lock: "+strings.Join(strings.Fields(err.Error()), " "))
	return code
}

// Acquire joins cancellation with any drain/withdrawal errors. Only a clean
// cancellation gets a stop code; a joined cleanup failure remains protocol 3.
func lockCanceledCleanly(err error) bool {
	if err == context.Canceled {
		return true
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return false
	}
	children := joined.Unwrap()
	if len(children) == 0 {
		return false
	}
	for _, child := range children {
		if !lockCanceledCleanly(child) {
			return false
		}
	}
	return true
}

type lockStopped struct{ signal os.Signal }

func (e lockStopped) Error() string { return "stopped: " + e.signal.String() }

func lockStopCode(ctx context.Context) int {
	var stopped lockStopped
	if errors.As(context.Cause(ctx), &stopped) {
		return lockSignalCode(stopped.signal)
	}
	return 1
}

// runLockController owns one attempt outside its contained supervisor. It never
// releases a lease until Fence and Release's independent Empty proof succeed.
// stops may be nil when the caller uses ctx cancellation instead of OS signals.
func runLockController(parent context.Context, opts lockControllerOptions, stops <-chan os.Signal) int {
	rt := opts.lockRuntime()
	opts.Runtime = rt
	if opts.Env == nil {
		opts.Env = append([]string{}, rt.Env...)
	}
	if opts.Cwd == "" && opts.Remote.Profile == "" {
		opts.Cwd = rt.Dir
	}

	if opts.Remote.Profile != "" {
		return runLockRemoteController(parent, opts, stops)
	}
	return runLockControllerCore(parent, opts, stops, lockControllerHooks{
		OnPayloadPID: rt.OnPayloadPID,
		RetainResult: true,
		// nil without race flags; otherwise the winner gate runs after
		// acquisition and before the payload is admitted.
		BeforeRun: opts.raceGate(),
	})
}

// raceLostError cancels a race_group sibling at its winner gate: another
// sibling won, or (err set) no decision could be obtained and the sibling
// fails closed. Either way the payload never runs.
type raceLostError struct {
	winner string
	err    error
}

func (e raceLostError) Error() string { return e.notice() }

// notice is the lock_notice recorded on the cancelled sibling.
func (e raceLostError) notice() string {
	if e.err != nil {
		return "race_group: winner grant unavailable (" + strings.Join(strings.Fields(e.err.Error()), " ") + "); cancelled without running"
	}
	return wsracegroup.LostNotice(e.winner)
}

// raceGate returns the race_group winner gate, or nil for an ungated attempt.
// It returns nil only on a granted win; a caller stop or a sync watchdog
// cancellation surfaces as the context error so existing stop handling owns
// it, and every other failure is a raceLostError (fail closed, never ungated).
func (o lockControllerOptions) raceGate() func(context.Context) error {
	if o.RaceAddress == "" && o.RaceToken == "" {
		return nil
	}
	address, token := o.RaceAddress, o.RaceToken
	return func(ctx context.Context) error {
		d, err := wsracegroup.RequestGrant(ctx, address, token)
		switch {
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return raceLostError{err: err}
		case !d.Win:
			return raceLostError{winner: d.Winner}
		}
		return nil
	}
}

// Called during resolved remote preparation before SSH or any acquisition.
// Local-only lock runs deliberately do not inspect the remote hold sentinel.
func checkLockHoldNesting(opts lockControllerOptions, p wslockremote.Profile) error {
	environ := opts.Env
	if environ == nil {
		environ = opts.lockRuntime().Env
	}
	return wslockremote.CheckHoldNestingEnv(environ, p.Host, p.RemoteRoot, opts.Lane)
}

// Hooks bracket the gated critical section. They may wait for protocol work,
// but must honor ctx; cleanup always remains in the core, even on hook failure.
type lockControllerHooks struct {
	OnPayloadPID func(int)
	// Hold retains the gated supervisor domain without ever spawning a payload.
	Hold func(context.Context) (int, string)

	Diagnostic io.Writer
	Notice     func(string)
	Fail       func(int, error)
	Event      func(wslock.Event)
	Configured func(capacity, baseCapacity int, jobBreakaway bool, declared map[string]wslock.DeclaredLane)
	Acquired   func(*wslock.Lease)
	// Waiting returns a join that reports only internal drain expiry.
	Waiting   func(context.Context, *wslock.Lock, wslockremote.Clock) func() error
	BeforeRun func(context.Context) error
	// syncTransport names the initial remote driver and is empty for ordinary hooks.
	syncTransport string
	// Resolved runs once right after lane resolution, before the supervisor
	// domain starts or any waiting record exists. A non-nil error fails the
	// attempt (remote workers refuse hold nesting on the effective lane here).
	Resolved func(wslock.LaneResolution) error
	// StartPayload amends the private start-gate handoff after BeforeRun
	// succeeded, immediately before the gate opens (e.g. a late-bound workdir).
	StartPayload      func(*wslock.StartGatePayload)
	AfterFence        func(context.Context, int, string) error
	StartGuard        func(context.Context, wslock.Domain) (<-chan string, func())
	OnGuardTerminated func(string)
	PayloadStop       <-chan struct{}
	// Admitted runs once right after the start gate was offered to the anchor,
	// whether or not the payload started. The payload has inherited its stdio by
	// then (Windows anchors create it only at Admit), so callers may release
	// parent copies here; pre-admission exits never call it.
	Admitted func()
	// Result replaces the final diagnostic trailer for framed remote workers.
	Result func(outcome string, code int)
	// RetainResult opts into preserving a known payload result when the only
	// teardown failure is proof-only churn (*wslock.ProofChurnError) from the
	// post-payload fence or the lease release: AfterFence still runs, the lease
	// and its lock record stay held for dead-holder reaping, cleanup is never
	// acknowledged, and the run finishes "released" with the payload code.
	// Without it every teardown failure fails closed with exit 3.
	RetainResult bool
	// ResultRetained runs once when a RetainResult run completes with cleanup
	// unproven, receiving the classified churn error.
	ResultRetained func(error)
}

// runLockSyncStage joins the watchdog before admission, even if work returned
// nil at the deadline. Stop returns parent.Err() for caller cancellation and
// a distinct expiry error if the watchdog had to close a wedged transport.
func runLockSyncStage(parent context.Context, clock wslockremote.Clock, transport string, work func(context.Context) error) (err error, expired bool) {
	ctx, stop := wslockremote.StartSyncGuard(parent, clock, transport)
	defer func() {
		if stageErr := stop(); stageErr != nil {
			err, expired = stageErr, stageErr != parent.Err()
		}
	}()
	return work(ctx), false
}

func runLockControllerCore(parent context.Context, opts lockControllerOptions, stops <-chan os.Signal, hooks lockControllerHooks) (code int) {
	diagnostic := hooks.Diagnostic
	if diagnostic == nil {
		diagnostic = opts.Stderr
	}
	fail := func(code int, err error) int {
		if hooks.Fail != nil {
			hooks.Fail(code, err)
		}
		return lockError(diagnostic, code, err)
	}
	if err := lockDomain(&opts); err != nil {
		return fail(2, err)
	}
	outcome := wslock.OutcomeFail
	// Registered before cleanup: the trailer is one write after every other
	// diagnostic and after all supervisor output has been joined.
	defer func() {
		if hooks.Result != nil {
			hooks.Result(outcome, code)
		} else {
			fmt.Fprint(diagnostic, wslock.FormatResult(opts.Domain, outcome, code, nil))
		}
	}()
	if err := lockTimeout(opts.Timeout); err != nil {
		return fail(2, err)
	}
	if hooks.Hold == nil && (len(opts.Payload) == 0 || opts.Payload[0] == "") {
		return fail(2, errors.New("missing PROGRAM after --"))
	}
	var err error
	opts.Lane, err = wslock.NormalizeLane(opts.Lane)
	if err != nil {
		return fail(2, err)
	}
	opts.Priority, err = normalizeLockPriority(opts.Priority)
	if err != nil {
		return fail(2, err)
	}
	if opts.ETA != "" {
		if _, err = time.ParseDuration(opts.ETA); err != nil {
			return fail(2, fmt.Errorf("invalid eta %q: expected a Go duration like \"15m\" or \"1h30m\" (%w)", opts.ETA, err))
		}
	}
	if opts.LockRoot == "" {
		opts.LockRoot, err = opts.lockRuntime().lockRoot()
		if err != nil {
			return fail(2, err)
		}
	}
	if opts.ProfileFile == "" {
		opts.ProfileFile, err = opts.lockRuntime().profilePath()
		if err != nil {
			return fail(2, err)
		}
	}
	profile, loadNotice := wslock.LoadProfile(opts.ProfileFile)
	var res wslock.LaneResolution
	var laneNotice string
	if opts.DisableLaneFallback {
		res = wslock.LaneResolution{Requested: opts.Lane, Lane: opts.Lane}
		res.Config, laneNotice = profile.EffectiveLane(opts.Lane)
	} else {
		res, laneNotice = profile.ResolveLane(opts.Lane)
	}
	opts.Lane = res.Lane
	if hooks.Resolved != nil {
		if err := hooks.Resolved(res); err != nil {
			return fail(2, err)
		}
	}
	laneDir, err := wslock.LaneDir(opts.LockRoot, res.Lane)
	if err != nil {
		return fail(2, err)
	}
	effective := res.Config
	effectiveBreakaway := effective.JobBreakaway || opts.JobBreakaway
	notice := joinLockNotices(loadNotice, laneNotice)
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	go func() {
		select {
		case sig := <-stops:
			if sig != nil {
				cancel(lockStopped{sig})
			}
		case <-hooks.PayloadStop:
			cancel(context.Canceled)
		case <-ctx.Done():
		}
	}()

	wakes := newLockWakes(opts, notice)
	if res.Fallback {
		wakes.mu.Lock()
		wakes.body.RequestedLane = res.Requested
		wakes.body.LaneFallback = true
		wakes.mu.Unlock()
	}
	defer wakes.close()
	streams := &lockAnchorIO{}
	defer streams.close()
	argv := opts.Payload
	if hooks.Hold != nil {
		// A held lease never admits this placeholder.
		argv = []string{"ws-lock-hold"}
	}
	env := opts.Env
	if env == nil {
		env = opts.lockRuntime().Env // Legacy direct-controller and remote-worker callers.
	}
	spec, err := streams.spec(argv, opts.Cwd, env, opts.Stdin, opts.Stdout, opts.Stderr)
	if err != nil {
		return fail(3, err)
	}
	d, domainNotice, err := wslock.StartAnchor(opts.Domain, spec, wslock.StartDomainOptions{
		CPUAffinity:  effective.CPUAffinity,
		MaxCPUCount:  opts.MaxCPUCount,
		JobBreakaway: effectiveBreakaway,
	})
	if err != nil {
		return fail(3, err)
	}
	defer d.Close()
	if force := opts.lockRuntime().Force; force != nil {
		defer force.register(func() {
			// A canceled fence still sends the kernel kill before its first
			// wait. The controller owns the subsequent drain and proof.
			bounded, done := context.WithCancel(context.Background())
			done()
			_ = d.Fence(bounded)
		})()
	}
	defer d.Abort()
	fenced := false
	defer func() {
		// A recovered controller panic must not leave an admitted payload alive.
		if !fenced {
			bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
			defer done()
			if d.Fence(bounded) != nil {
				streams.interruptOutputs()
			}
		}
	}()
	notice = joinLockNotices(loadNotice, laneNotice, domainNotice, wslock.BreakawayPayloadNotice(runtime.GOOS, effectiveBreakaway, opts.Payload))
	baseCapacity := 0
	if effective.Elastic != nil {
		baseCapacity = effective.MaxConcurrent
	}
	wakes.configure(effective.Capacity(), effectiveBreakaway, notice, baseCapacity)
	if hooks.Configured != nil {
		hooks.Configured(effective.Capacity(), baseCapacity, effectiveBreakaway, profile.ValidatedDeclaredLanes(loadNotice))
	}
	if notice != "" {
		if hooks.Notice != nil {
			hooks.Notice(notice)
		}
		fmt.Fprintln(diagnostic, "ws-mcp lock: notice: "+strings.Join(strings.Fields(notice), " "))
	}
	domainNotices := wslock.DomainNotices(d)
	emitNotice := func(text string) {
		emitLockNotice(wakes, hooks.Notice, diagnostic, text)
	}
	drainNotices := func() {
		drainDomainNotices(domainNotices, emitNotice)
	}
	// Reap the anchor concurrently so Fence can prove the domain empty.
	waited := make(chan error, 1)
	go func() { waited <- d.Wait() }()
	drain := func() error {
		// Withdraw a pending gate before fencing. Abort is inert after commit.
		_ = d.Abort()
		bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
		defer done()
		err := lockFenceDomain(bounded, d)
		if err == nil {
			fenced = true
			streams.close()
		}
		return err
	}
	join := func() (error, error) {
		bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
		defer done()
		select {
		case err := <-waited:
			return err, nil
		case <-bounded.Done():
			return nil, fmt.Errorf("supervisor wait: %w", bounded.Err())
		}
	}
	l, err := wslock.New(laneDir, wslock.Options{Workspace: opts.Workspace, QueuedCancel: true, Event: func(e wslock.Event) {
		drainNotices()
		wakes.event(e)
		if hooks.Event != nil {
			hooks.Event(e)
		}
	}})
	if err != nil {
		fenceErr := drain()
		_, waitErr := join()
		drainNotices()
		if fenceErr != nil || waitErr != nil {
			return fail(3, errors.Join(err, fenceErr, waitErr))
		}
		return fail(2, err)
	}
	defer l.Close()
	stopWaiting := func() error { return nil }
	if hooks.Waiting != nil {
		stopWaiting = hooks.Waiting(ctx, l, opts.clock)
	}
	lease, err := l.AcquireWithOptions(ctx, d, wslock.AcquireOptions{
		Capacity:  effective.Capacity(),
		BaseSlots: effective.MaxConcurrent,
		Elastic:   effective.Elastic,
		Exclusive: opts.Exclusive,
		Priority:  opts.Priority,
		Owner:     opts.Owner,
	})
	hookErr := stopWaiting()
	if err != nil {
		fenceErr := drain()
		_, waitErr := join()
		drainNotices()
		if fenceErr != nil {
			return fail(3, errors.Join(err, fenceErr, waitErr))
		}
		if errors.Is(err, wslock.ErrDomainNotEmpty) || waitErr != nil {
			return fail(3, errors.Join(err, waitErr))
		}
		if lockCanceledCleanly(err) && ctx.Err() != nil {
			outcome = wslock.OutcomeCancelled
			code = lockStopCode(ctx)
			wakes.finish("canceled", outcome, code, lockSignal(ctx))
			return code
		}
		return fail(3, err)
	}
	// Registered after l.Close, so LIFO runs it first: every exit that leaves
	// the lease unreleased (fail(3, ...), retained result) still stops the
	// heartbeat and closes the record handle, letting l.Close close the
	// directory in this long-lived holder. The unproven record stays on disk.
	defer func() { _ = lease.Abandon() }()
	drainNotices()
	wakes.lease(lease)
	if hooks.Acquired != nil {
		hooks.Acquired(lease)
	}
	wakes.send("acquired")
	// A payload stop cancels ctx; cleanup gets an independent bounded window.
	release := func() error {
		bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
		defer done()
		return lockReleaseLease(bounded, lease)
	}
	if hooks.Hold != nil && hookErr == nil {
		code, outcome = hooks.Hold(ctx)
		fenceErr := drain()
		_, waitErr := join()
		drainNotices()
		if err := errors.Join(fenceErr, waitErr); err != nil {
			return fail(3, err)
		}
		if err := release(); err != nil {
			return fail(3, err)
		}
		wakes.finish("released", outcome, code, lockSignal(ctx))
		return code
	}
	// A signal racing acquisition must not open the payload gate.
	var payloadErr error
	var gateErr error
	joined := false
	hookExpired := hookErr != nil
	timedOut := false
	started := false
	guardProcess := ""
	if hookErr == nil && ctx.Err() == nil && hooks.BeforeRun != nil {
		hookErr, hookExpired = runLockSyncStage(ctx, opts.clock, hooks.syncTransport, hooks.BeforeRun)
	}
	if ctx.Err() == nil && hookErr == nil {
		startPayload := lockStartPayload(lease, effective.SlotNice(lease.Slot))
		if hooks.StartPayload != nil {
			hooks.StartPayload(&startPayload)
		}
		err = opts.admit(ctx, d, startPayload)
		if err == nil && hooks.Hold == nil && hooks.OnPayloadPID != nil {
			if pid := d.PayloadPID(); pid > 0 {
				hooks.OnPayloadPID(pid)
			}
		}
		if hooks.Admitted != nil {
			hooks.Admitted()
		}
		if err != nil && !lockAnchorPayloadError(err) {
			gateErr = err
		} else {
			started = true
			var guardCh <-chan string
			stopGuard := func() {}
			if hooks.StartGuard != nil {
				guardCh, stopGuard = hooks.StartGuard(ctx, d)
			}
			var timer wslockremote.Timer
			var deadline <-chan time.Time
			if opts.Timeout > 0 {
				timer = wslockremote.NewTimer(opts.clock, opts.Timeout)
				deadline = timer.C()
			}
			payloadErr, joined, timedOut, guardProcess = waitPayloadWithNotices(ctx, waited, deadline, domainNotices, emitNotice, guardCh)
			stopGuard()
			if timer != nil {
				timer.Stop()
			}
		}
	}
	// Only classified proof churn may pass through to a known payload result.
	fenceErr := drain()
	var churn *wslock.ProofChurnError
	unproven := fenceErr != nil && hooks.RetainResult && started && errors.As(fenceErr, &churn)
	// A failed proof cannot substitute for joining the sole Wait caller.
	var waitErr error
	if !joined {
		payloadErr, waitErr = join()
	}
	drainNotices()
	if waitErr != nil || fenceErr != nil && !unproven {
		streams.interruptOutputs()
		return fail(3, errors.Join(fenceErr, waitErr))
	}
	// Determine the payload result after fencing and joining, before fetch.
	// The session parent remains usable when only PayloadStop was cancelled.
	var exitErr *exec.ExitError
	resultKnown := started && (guardProcess != "" || timedOut || ctx.Err() != nil || payloadErr == nil || errors.As(payloadErr, &exitErr))
	if unproven && !resultKnown {
		return fail(3, fenceErr)
	}
	code = lockPayloadCode(payloadErr)
	var guardBlocked remoteGuardBlockedError
	var raceLost raceLostError
	switch {
	case !started && errors.As(hookErr, &raceLost):
		// A losing (or fail-closed) race_group sibling never admitted its
		// payload; it ends as a clean non-signal cancellation, not a failure.
		outcome, code = wslock.OutcomeCancelled, 1
		emitNotice(raceLost.notice())
	case guardProcess != "":
		outcome, code = wslock.OutcomeFenced, wslock.GuardTerminatedExitCode
	case timedOut:
		outcome, code = wslock.OutcomeTimeout, wslock.TimeoutExitCode
	case hookExpired:
		code = fail(3, hookErr)
	case ctx.Err() != nil:
		outcome, code = wslock.OutcomeStopped, lockStopCode(ctx)
		if !started && hooks.PayloadStop != nil {
			outcome = wslock.OutcomeCancelled
		}
	case errors.As(hookErr, &guardBlocked):
		outcome, code = wslock.OutcomeFail, wslock.GuardBlockedExitCode
	case hookErr != nil:
		code = fail(3, hookErr)
	case gateErr != nil:
		code = fail(3, gateErr)
	default:
		if _, ok := wslock.AnchorExitCode(payloadErr); !ok {
			code = fail(3, payloadErr)
		} else {
			// A signal-killed payload is still a payload exit, including the
			// negative status used by the remote worker fetch/exit handshake.
			outcome = wslock.OutcomeFromExit(code)
		}
	}
	if guardProcess != "" && hooks.OnGuardTerminated != nil {
		hooks.OnGuardTerminated(guardProcess)
	}
	if started && parent.Err() == nil && hooks.AfterFence != nil {
		if err := hooks.AfterFence(parent, code, outcome); err != nil {
			// A post-payload transfer never replaces the payload result.
			lockError(diagnostic, code, err)
		}
	}
	if err = release(); err != nil {
		if !hooks.RetainResult || !resultKnown || !errors.As(err, &churn) {
			return fail(3, err)
		}
		// This is the sole retained completion point. A late successful release
		// above proves cleanup even when the earlier fence was unproven.
		emitNotice("payload result kept, but process-table churn prevented proving the payload process domain empty; the lock record stays until a later dead-holder reap proves it empty")
		if hooks.ResultRetained != nil {
			hooks.ResultRetained(err)
		}
	}
	wakes.finish("released", outcome, code, lockSignal(ctx))
	return code
}

// lockPayloadCode keeps the supervisor's payload status separate from worker
// protocol success (the latter exits zero after sending an exit control).
func lockPayloadCode(err error) int {
	code, _ := wslock.AnchorExitCode(err)
	return code
}

// Lookup and creation failures are already diagnosed by Admit; Wait reports 127 or 126.
func lockAnchorPayloadError(err error) bool {
	var lookup *exec.Error
	var start *wslock.PayloadStartError
	return errors.As(err, &lookup) || errors.As(err, &start)
}

// Domain validation precedes all attempt diagnostics and resource acquisition.
func lockDomain(opts *lockControllerOptions) error {
	if opts.Domain == "" {
		opts.Domain = uuid.NewString()
	}
	parsed, err := uuid.Parse(opts.Domain)
	if err != nil || parsed.String() != opts.Domain {
		return errors.New("domain must be a canonical UUID")
	}
	return nil
}

func lockTimeout(timeout time.Duration) error {
	if timeout < 0 || timeout > time.Duration(wslock.MaxTimeoutSec)*time.Second {
		return fmt.Errorf("timeout must be between 0 and %ds", wslock.MaxTimeoutSec)
	}
	return nil
}

func lockSignal(ctx context.Context) string {
	var stopped lockStopped
	if errors.As(context.Cause(ctx), &stopped) {
		return stopped.signal.String()
	}
	return ""
}

func normalizeLockPriority(raw string) (string, error) {
	switch raw {
	case "", wslock.PriorityNormal:
		return wslock.PriorityNormal, nil
	case wslock.PriorityUser:
		return wslock.PriorityUser, nil
	default:
		return "", fmt.Errorf("invalid priority %q: must be %q or %q", raw, wslock.PriorityNormal, wslock.PriorityUser)
	}
}

func joinLockNotices(notices ...string) string {
	var parts []string
	for _, n := range notices {
		if n = strings.TrimSpace(n); n != "" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, "; ")
}

func emitLockNotice(wakes *lockWakes, hook func(string), diagnostic io.Writer, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if wakes != nil {
		wakes.notice(text)
	}
	if hook != nil {
		hook(text)
	}
	if diagnostic != nil {
		fmt.Fprintln(diagnostic, "ws-mcp lock: notice: "+strings.Join(strings.Fields(text), " "))
	}
}

func drainDomainNotices(notices <-chan string, emit func(string)) {
	if notices == nil {
		return
	}
	for {
		select {
		case text := <-notices:
			emit(text)
		default:
			return
		}
	}
}

func waitPayloadWithNotices(ctx context.Context, waited <-chan error, deadline <-chan time.Time, notices <-chan string, emit func(string), guardCh <-chan string) (payloadErr error, joined, timedOut bool, guardProcess string) {
	for {
		select {
		case payloadErr = <-waited:
			return payloadErr, true, false, ""
		case <-ctx.Done():
			return nil, false, false, ""
		case <-deadline:
			return nil, false, true, ""
		case proc, ok := <-guardCh:
			if !ok {
				guardCh = nil
			} else if proc != "" {
				return nil, false, false, proc
			}
		case text := <-notices:
			emit(text)
		}
	}
}

func formatLockSlots(slots []int, fallback int) string {
	if len(slots) == 0 {
		return strconv.Itoa(fallback)
	}
	parts := make([]string, len(slots))
	for i, s := range slots {
		parts[i] = strconv.Itoa(s)
	}
	return strings.Join(parts, ",")
}

func lockStartPayload(lease *wslock.Lease, nice int) wslock.StartGatePayload {
	slot := 0
	var slots []int
	capacity := 1
	exclusive := false
	priority := wslock.PriorityNormal
	if lease != nil {
		slot = lease.Slot
		slots = lease.Slots
		if lease.Capacity > 0 {
			capacity = lease.Capacity
		}
		exclusive = lease.Exclusive
		if lease.Priority != "" {
			priority = lease.Priority
		}
	}
	exclusiveVal := "0"
	if exclusive {
		exclusiveVal = "1"
	}
	niceVal := nice
	return wslock.StartGatePayload{
		Env: map[string]string{
			"WS_LOCK_SLOT":      strconv.Itoa(slot),
			"WS_LOCK_SLOTS":     formatLockSlots(slots, slot),
			"WS_LOCK_CAPACITY":  strconv.Itoa(capacity),
			"WS_LOCK_EXCLUSIVE": exclusiveVal,
			"WS_LOCK_PRIORITY":  priority,
		},
		Nice: &niceVal,
	}
}

// The same-binary controller reads a daemon-owned blob; stdin remains exclusively
// the payload input channel. No file is opened for ordinary argv launches.
func loadLockCommandFile(opts *lockControllerOptions, path string) error {
	if path == "" {
		return nil
	}
	if opts.Remote.Profile == "" || opts.Remote.Hold || !opts.Remote.Shell || len(opts.Payload) != 0 {
		return errors.New("--cmd-file requires a remote --shell command with no payload after --")
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read --cmd-file: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, wslockremote.MaxFramePayload+1))
	if err != nil {
		return fmt.Errorf("read --cmd-file: %w", err)
	}
	if err := wslockremote.ValidateStartFrame(wslockremote.Control{Type: wslockremote.ControlStart, Shell: string(raw)}); err != nil {
		return err
	}
	opts.Payload = []string{string(raw)}
	return nil
}
