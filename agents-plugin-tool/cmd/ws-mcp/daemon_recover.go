package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

// daemon-recover is the user-confirmed recovery subcommand for the v0.56
// cutover dead end (261223-bug-v056-cutover-deadend-trap-elimination).
// Desktop Full Quit / upgrade consent and the NSIS installer invoke the
// verified bundled daemon binary (resources/daemon/ws-mcp(.exe)) with
// exactly one argument:
//
//	ws-mcp daemon-recover --action=inspect|cutover|full-quit|uninstall|locked-install
//
// It prints exactly one JSON line on stdout:
//
//	{"ok":bool,"crossing":bool,"floor":"0.56","sub_reason":"...",
//	 "survivors":[{"pid":1,"image":"ws-mcp"}],"quarantine_path":"..."}
//
// with a non-zero exit on failure. The executing binary is the vetted
// candidate runtime: main() verifies the executable identity environment
// before dispatch, and the state directory is resolved through
// wsdashboard.Dir("") so the inherited wsstate cache environment
// (WS_CACHE_HOME etc.) decides the location. No dashboard configuration
// is loaded and no endpoint token is ever read for output or logging.
//
// Action gates (fail-safe in every direction):
//
//   - inspect is strictly read-only admission evidence (floor state +
//     endpoint existence only). It never touches the process table,
//     never takes the starter lock, and never kills.
//   - cutover kills only at a proven dynamic crossing: the candidate
//     minor must exceed the reconciled trusted floor
//     (wsdashboard.ReadMinorFloorState / effective admission), with a
//     corrupt floor resolving only against trusted reconstruction
//     evidence (floor_unknown refuses even when a stale endpoint
//     exists). A legacy absent floor crosses only on established state
//     and never when a valid prior endpoint already names the candidate
//     minor or a newer one. The admission is re-read while
//     launcher-start.lock is held, immediately before the bounded
//     force stop; any recheck refusal never acts. The force stop and
//     the starter discharge below are scoped to this cache root
//     (wsproctree.ScopeCacheIsolated): processes of another cache
//     root and their subtrees are spared, and processes without a
//     cache-root marker are in scope only on the user's real default
//     root.
//     One narrow exception discharges a proven stalled starter
//     (review C1): when the launcher lock is positively busy across
//     a bounded wait, helpers serialize on a separate bounded
//     recovery lock, capture same-user canonical daemon-start
//     contenders, wait bounded again, and only if the lock is still
//     busy and the crossing still re-proves may they terminate those
//     stable starters alone (never a broad unlocked ForceStop, never
//     unlinking the launcher lock) before reacquiring it and
//     rechecking admission again ahead of the regular ForceStop.
//   - full-quit, uninstall and locked-install are explicit
//     user-confirmed actions (hung Full Quit, NSIS uninstall, NSIS
//     locked-install fallback): they force-stop directly, with
//     admission reported as evidence only and never used as a gate.
//     full-quit keeps the cache-isolated scope; uninstall and
//     locked-install explicitly request the sweep of every same-user
//     cache root (wsproctree.ScopeGlobalSameUser), so a sibling cache
//     cannot keep an installed binary locked.
//   - Every kill, refusal and skip is audited as one JSON line on
//     stderr and, when the state directory already holds established
//     daemon state, in its bounded owner-only cutover-audit.log. The
//     records carry no argv and no tokens (see
//     daemon_recover_audit.go).
//   - Unknown actions, absent/extra arguments and every other bad
//     parameter shape are rejected before any directory, lock or
//     process access. No unknown ordinary startup error ever becomes a
//     kill trigger here: only the exact action strings act.
const (
	daemonRecoverActionInspect       = "inspect"
	daemonRecoverActionCutover       = "cutover"
	daemonRecoverActionFullQuit      = "full-quit"
	daemonRecoverActionUninstall     = "uninstall"
	daemonRecoverActionLockedInstall = "locked-install"

	daemonRecoverSubInvalidAction       = "invalid_action"
	daemonRecoverSubStateDirUnavailable = "state_dir_unavailable"
	daemonRecoverSubLockUnavailable     = "lock_unavailable"

	// daemonRecoverForceStopTimeout bounds one ForceStop escalation,
	// matching the locked cutover ladder's bound.
	daemonRecoverForceStopTimeout = 45 * time.Second
	daemonRecoverLockWait         = 10 * time.Second
)

// errDaemonRecoverLockBusy positively identifies launcher-start.lock
// contention: the bounded wait expired with the parent context alive
// and no lock error. Ordinary lock errors (permission, I/O,
// cancelled parent context) never wrap it and never authorize a
// stalled-starter discharge.
var errDaemonRecoverLockBusy = errors.New("dashboard: launcher start lock: busy")

// daemonRecoverResult is the single-line stdout contract. Optional
// members are omitted when unknown, mirroring the T0 starter JSON
// diagnostics (wsdashboard.CutoverDiagnostic).
type daemonRecoverResult struct {
	OK             bool                          `json:"ok"`
	Crossing       bool                          `json:"crossing"`
	Floor          string                        `json:"floor,omitempty"`
	SubReason      string                        `json:"sub_reason,omitempty"`
	Survivors      []wsdashboard.CutoverSurvivor `json:"survivors,omitempty"`
	QuarantinePath string                        `json:"quarantine_path,omitempty"`
}

// parseDaemonRecoverArgs accepts exactly one --action=<value> argument
// with a known value and nothing else. It is pure: bad parameters have
// no side effects of any kind.
func parseDaemonRecoverArgs(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("daemon-recover requires exactly one --action=<inspect|cutover|full-quit|uninstall|locked-install> argument")
	}
	action, ok := strings.CutPrefix(args[0], "--action=")
	if !ok {
		return "", errors.New("daemon-recover requires exactly one --action=<inspect|cutover|full-quit|uninstall|locked-install> argument")
	}
	switch action {
	case daemonRecoverActionInspect, daemonRecoverActionCutover,
		daemonRecoverActionFullQuit, daemonRecoverActionUninstall,
		daemonRecoverActionLockedInstall:
		return action, nil
	}
	return "", errors.New("daemon-recover action must be one of inspect, cutover, full-quit, uninstall, locked-install")
}

// daemonRecoverDeps are the injected seams for runDaemonRecover.
// Production fills every field with the real implementations
// (normalize); tests inject synthetic admission, floor, endpoint,
// lock and force-stop fakes so no test ever touches the host process
// table.
type daemonRecoverDeps struct {
	candidateVersion string
	inspect          func(dir, candidateVersion string) wsdashboard.CutoverAdmission
	readFloorState   func(dir string) wsdashboard.MinorFloorState
	readEndpoint     func(dir string) (wsdashboard.Endpoint, error)
	forceStop        func(ctx context.Context, dir string, carry []wsproctree.KnownIncarnation, opts wsproctree.CutoverOptions) ([]wsproctree.Survivor, error)
	withLock         func(ctx context.Context, dir string, fn func() error) error
	// Stalled-starter discharge seams (cutover action only). The
	// recovery lock serializes competing helpers; capture and
	// terminate are exercised only after positively busy lock waits.
	withRecoveryLock  func(ctx context.Context, dir string, fn func() error) error
	captureStarters   func(ctx context.Context, dir string, opts wsproctree.CutoverOptions) ([]wsproctree.StalledStarter, []wsproctree.KnownIncarnation, error)
	terminateStarters func(ctx context.Context, dir string, starters []wsproctree.StalledStarter, opts wsproctree.CutoverOptions) ([]wsproctree.Survivor, error)
	// auditWriter receives audit lines (stderr by default, never
	// stdout); hasEstablishedState gates the durable audit file.
	auditWriter         io.Writer
	hasEstablishedState func(dir string) bool
}

func (d daemonRecoverDeps) normalize() daemonRecoverDeps {
	if d.candidateVersion == "" {
		d.candidateVersion = version
	}
	if d.inspect == nil {
		d.inspect = wsdashboard.InspectCutoverAdmission
	}
	if d.readFloorState == nil {
		d.readFloorState = wsdashboard.ReadMinorFloorState
	}
	if d.readEndpoint == nil {
		d.readEndpoint = wsdashboard.ReadEndpoint
	}
	if d.forceStop == nil {
		d.forceStop = wsproctree.ForceStopWithKnownOptions
	}
	if d.withLock == nil {
		d.withLock = daemonRecoverWithLauncherLock
	}
	if d.withRecoveryLock == nil {
		d.withRecoveryLock = daemonRecoverWithRecoveryLock
	}
	if d.captureStarters == nil {
		d.captureStarters = wsproctree.CaptureStalledStartersWithOptions
	}
	if d.terminateStarters == nil {
		d.terminateStarters = wsproctree.TerminateStalledStartersWithOptions
	}
	if d.auditWriter == nil {
		d.auditWriter = os.Stderr
	}
	if d.hasEstablishedState == nil {
		d.hasEstablishedState = wsdashboard.HasEstablishedCutoverState
	}
	return d
}

// daemonRecoverWithLauncherLock serializes the cutover recheck and
// force-stop under launcher-start.lock, the same starter lock Ensure
// joins when it does not already hold it. A bounded wait that expires
// against a live parent context returns errDaemonRecoverLockBusy
// (positive contention); ordinary lock errors and parent
// cancellation return unwrapped.
func daemonRecoverWithLauncherLock(ctx context.Context, dir string, fn func() error) error {
	return daemonRecoverWithFlock(ctx, dir, "launcher-start.lock", true, fn)
}

// daemonRecoverWithRecoveryLock is the separate bounded flock that
// serializes competing cutover helpers during a stalled-starter
// discharge, so two helpers cannot discharge the same contender or
// race the reacquire. It never substitutes for launcher-start.lock:
// the regular ForceStop still runs only under that lock.
func daemonRecoverWithRecoveryLock(ctx context.Context, dir string, fn func() error) error {
	return daemonRecoverWithFlock(ctx, dir, "daemon-recover-cutover.lock", false, fn)
}

func daemonRecoverWithFlock(ctx context.Context, dir, name string, busyOnTimeout bool, fn func() error) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(ctx, daemonRecoverLockWait)
	defer cancel()
	lock := flock.New(filepath.Join(dir, name))
	ok, err := lock.TryLockContext(lockCtx, 50*time.Millisecond)
	if err != nil {
		if ctx.Err() != nil {
			return err // parent cancelled/deadline: not positive contention
		}
		if busyOnTimeout && errors.Is(err, context.DeadlineExceeded) {
			// Our own bounded wait expired while the parent context
			// stayed alive: the lock is positively held by another
			// process. flock surfaces TryLock errors directly, so a
			// DeadlineExceeded here can only be that expiry.
			return fmt.Errorf("%w: %v", errDaemonRecoverLockBusy, err)
		}
		return err
	}
	if !ok {
		if busyOnTimeout && ctx.Err() == nil {
			return errDaemonRecoverLockBusy
		}
		return errors.New("dashboard: lock: not acquired")
	}
	defer lock.Unlock() // Never unlink: concurrent waiters may already hold the inode.
	return fn()
}

// daemonRecoverMinor parses the major.minor pair of a candidate or
// endpoint version ("0.56.0-dev" -> 0.56). It mirrors wsdashboard's
// digit-only parsing without importing unexported helpers.
func daemonRecoverMinor(v string) (wsdashboard.MinorVersion, bool) {
	core := v
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) < 2 {
		return wsdashboard.MinorVersion{}, false
	}
	major, ok1 := daemonRecoverUnsignedDecimal(parts[0])
	minor, ok2 := daemonRecoverUnsignedDecimal(parts[1])
	if !ok1 || !ok2 {
		return wsdashboard.MinorVersion{}, false
	}
	return wsdashboard.MinorVersion{Major: major, Minor: minor}, true
}

func daemonRecoverUnsignedDecimal(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func daemonRecoverSurvivors(in []wsproctree.Survivor) []wsdashboard.CutoverSurvivor {
	if len(in) == 0 {
		return nil
	}
	out := make([]wsdashboard.CutoverSurvivor, 0, len(in))
	for _, s := range in {
		out = append(out, wsdashboard.CutoverSurvivor{PID: s.PID, Image: s.Image})
	}
	return out
}

// daemonRecoverAdmission resolves the read-only admission evidence for
// dir: the reconciled trusted floor (physical value, or reconstruction
// evidence for a corrupt physical file) against the dynamic candidate
// crossing. It never accesses processes and never writes. A corrupt
// floor without trusted evidence is floor_unknown and never a
// crossing, even when a stale endpoint file exists.
func daemonRecoverAdmission(dir string, deps daemonRecoverDeps) daemonRecoverResult {
	res := daemonRecoverResult{}
	adm := deps.inspect(dir, deps.candidateVersion)
	state := deps.readFloorState(dir)
	eff, hasEff := state.EffectiveFloor()
	switch {
	case state.PhysicalError != nil && !hasEff:
		res.SubReason = wsdashboard.CutoverSubReasonFloorUnknown
		return res
	case hasEff:
		res.Floor = eff.String()
	case adm.Floor != "":
		res.Floor = adm.Floor
	}
	candidate, candOK := daemonRecoverMinor(deps.candidateVersion)
	if !candOK {
		res.SubReason = wsdashboard.CutoverSubReasonNotCrossing
		return res
	}
	if hasEff && candidate.Compare(eff) < 0 {
		res.SubReason = wsdashboard.CutoverSubReasonBelowFloor
		return res
	}
	if !adm.Crossing {
		res.SubReason = adm.SubReason
		if res.SubReason == "" {
			res.SubReason = wsdashboard.CutoverSubReasonNotCrossing
		}
		return res
	}
	if hasEff && candidate.Compare(eff) <= 0 {
		// Defensive agreement with the effective fence: Inspect and
		// this recheck must never disagree into a kill.
		res.SubReason = wsdashboard.CutoverSubReasonNotCrossing
		return res
	}
	if !hasEff {
		// Legacy absent floor: Inspect already required established
		// state, but a valid prior endpoint naming the candidate
		// minor (or newer) proves this is not a prior-minor crossing
		// at all — refuse rather than kill same-minor workers.
		if ep, err := deps.readEndpoint(dir); err == nil && ep.Version != "" {
			if prior, ok := daemonRecoverMinor(ep.Version); ok && prior.Compare(candidate) >= 0 {
				res.SubReason = wsdashboard.CutoverSubReasonNotCrossing
				res.Floor = ""
				return res
			}
		}
	}
	res.Crossing = true
	return res
}

// runDaemonRecover executes one already-parsed action against dir and
// returns the result plus the process exit code (0 success, 1
// failure). All process access goes through deps.forceStop; all lock
// holding through deps.withLock.
func runDaemonRecover(ctx context.Context, action, dir string, deps daemonRecoverDeps) (daemonRecoverResult, int) {
	deps = deps.normalize()
	if ctx == nil {
		ctx = context.Background()
	}
	switch action {
	case daemonRecoverActionInspect:
		res := daemonRecoverAdmission(dir, deps)
		if res.SubReason == wsdashboard.CutoverSubReasonFloorUnknown {
			// Unrecoverable provenance: the evidence itself is the
			// actionable refusal (install a forward version whose
			// floor can be established; never boot or kill blind).
			res.OK = false
			return res, 1
		}
		res.OK = true
		return res, 0
	case daemonRecoverActionCutover:
		pre := daemonRecoverAdmission(dir, deps)
		if !pre.Crossing {
			pre.OK = false
			return pre, 1
		}
		opts := deps.cutoverOptions(action, dir)
		lockFailed := func() (daemonRecoverResult, int) {
			pre.OK = false
			pre.SubReason = daemonRecoverSubLockUnavailable
			return pre, 1
		}
		// runLocked is the regular locked path: acquire
		// launcher-start.lock (bounded), re-read admission under it,
		// and only then ForceStop. settled reports that the callback
		// ran (lock held and admission read), whatever its verdict.
		runLocked := func(carry []wsproctree.KnownIncarnation) (daemonRecoverResult, bool, error) {
			var locked daemonRecoverResult
			settled := false
			err := deps.withLock(ctx, dir, func() error {
				// Re-read the admission while the starter lock is held;
				// a crossing that vanished (floor advanced, same-minor
				// endpoint appeared) must never reach ForceStop.
				again := daemonRecoverAdmission(dir, deps)
				locked = again
				settled = true
				if !again.Crossing {
					locked.OK = false
					return nil
				}
				survivors, ferr := deps.forceStop(ctx, dir, carry, opts)
				if ferr != nil || len(survivors) > 0 {
					locked.OK = false
					locked.SubReason = wsdashboard.CutoverSubReasonTerminationFailed
					locked.Survivors = daemonRecoverSurvivors(survivors)
					return nil
				}
				locked.OK = true
				locked.SubReason = ""
				return nil
			})
			return locked, settled, err
		}
		locked, settled, err := runLocked(nil)
		if err == nil && settled {
			if locked.OK {
				return locked, 0
			}
			return locked, 1
		}
		if err == nil || !errors.Is(err, errDaemonRecoverLockBusy) {
			// Ordinary lock error / cancelled context: never a
			// discharge trigger.
			return lockFailed()
		}
		// Positive contention only from here: a separate bounded
		// recovery lock serializes competing helpers while the
		// stalled-starter discharge is considered. The launcher lock
		// itself is never unlinked or bypassed for ForceStop.
		var done daemonRecoverResult
		handled := false
		rerr := deps.withRecoveryLock(ctx, dir, func() error {
			starters, carry, cerr := deps.captureStarters(ctx, dir, opts)
			if cerr != nil || len(starters) == 0 {
				return nil // insufficient evidence: refuse below
			}
			// Bounded second wait, with the capture taken at its
			// beginning: if the lock frees naturally (the starter
			// finished), the regular locked path runs and nothing is
			// discharged.
			again, settled2, err2 := runLocked(carry)
			if settled2 {
				done, handled = again, true
				return nil
			}
			if err2 == nil || !errors.Is(err2, errDaemonRecoverLockBusy) {
				return nil // no longer positively busy, or ordinary error
			}
			// Still positively busy after the bounded wait. Recheck
			// the dynamic crossing immediately before discharge; a
			// floor/pin that advanced in the meantime never acts.
			admission := daemonRecoverAdmission(dir, deps)
			if !admission.Crossing {
				done, handled = admission, true
				return nil
			}
			survivors, terr := deps.terminateStarters(ctx, dir, starters, opts)
			if terr != nil {
				done = admission
				done.OK = false
				done.Survivors = daemonRecoverSurvivors(survivors)
				if errors.Is(terr, wsproctree.ErrStalledStarterUnverified) {
					done.SubReason = daemonRecoverSubLockUnavailable
				} else {
					done.SubReason = wsdashboard.CutoverSubReasonTerminationFailed
				}
				handled = true
				return nil
			}
			// Starters discharged: reacquire the launcher lock and
			// recheck admission again before the regular ForceStop,
			// carrying the captured descendant incarnations so
			// reparented children stay in scope.
			again, settled3, err3 := runLocked(carry)
			if settled3 {
				done, handled = again, true
				return nil
			}
			_ = err3 // any reacquire failure is a plain lock refusal
			return nil
		})
		if rerr != nil || !handled {
			return lockFailed()
		}
		if done.OK {
			return done, 0
		}
		return done, 1
	case daemonRecoverActionFullQuit, daemonRecoverActionUninstall, daemonRecoverActionLockedInstall:
		// Explicit user-confirmed actions: admission is reported as
		// evidence only and never gates the force-stop.
		res := daemonRecoverAdmission(dir, deps)
		survivors, ferr := deps.forceStop(ctx, dir, nil, deps.cutoverOptions(action, dir))
		if ferr != nil || len(survivors) > 0 {
			res.OK = false
			res.SubReason = wsdashboard.CutoverSubReasonTerminationFailed
			res.Survivors = daemonRecoverSurvivors(survivors)
			return res, 1
		}
		res.OK = true
		res.SubReason = ""
		return res, 0
	default:
		return daemonRecoverResult{OK: false, SubReason: daemonRecoverSubInvalidAction}, 1
	}
}

func writeDaemonRecoverResult(w io.Writer, res daemonRecoverResult) {
	raw, err := json.Marshal(res)
	if err != nil {
		raw = []byte(`{"ok":false,"crossing":false}`)
	}
	fmt.Fprintln(w, string(raw))
}

// daemonRecoverMain is the production entry: parse first (bad
// parameters never resolve a directory, take a lock, or touch a
// process), then resolve the state directory in the inherited cache
// environment and run the bounded action.
func daemonRecoverMain(args []string, stdout io.Writer) int {
	action, err := parseDaemonRecoverArgs(args)
	if err != nil {
		writeDaemonRecoverResult(stdout, daemonRecoverResult{OK: false, SubReason: daemonRecoverSubInvalidAction})
		return 1
	}
	dir, err := wsdashboard.Dir("")
	if err != nil {
		writeDaemonRecoverResult(stdout, daemonRecoverResult{OK: false, SubReason: daemonRecoverSubStateDirUnavailable})
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonRecoverForceStopTimeout)
	defer cancel()
	res, code := runDaemonRecover(ctx, action, dir, daemonRecoverDeps{candidateVersion: version, auditWriter: os.Stderr})
	writeDaemonRecoverResult(stdout, res)
	return code
}

// formatCutoverDiagnosticForLog renders one structured, token-free
// diagnostic line for the detached dashboard log, preserving the
// actionable classification (reason/sub_reason/floor/quarantine/
// survivors) that the typed error's message text alone would lose.
func formatCutoverDiagnosticForLog(diag wsdashboard.CutoverDiagnostic) string {
	if diag.Reason == "" && diag.SubReason == "" && diag.Floor == "" && diag.QuarantinePath == "" && len(diag.Survivors) == 0 {
		return ""
	}
	parts := make([]string, 0, 6)
	if diag.Reason != "" {
		parts = append(parts, "reason="+diag.Reason)
	}
	if diag.SubReason != "" {
		parts = append(parts, "sub_reason="+diag.SubReason)
	}
	if diag.Floor != "" {
		parts = append(parts, "floor="+diag.Floor)
	}
	if diag.QuarantinePath != "" {
		parts = append(parts, "quarantine_path="+diag.QuarantinePath)
	}
	if len(diag.Survivors) > 0 {
		rendered := make([]string, 0, len(diag.Survivors))
		for _, s := range diag.Survivors {
			rendered = append(rendered, fmt.Sprintf("%d:%s", s.PID, s.Image))
		}
		parts = append(parts, "survivors="+strings.Join(rendered, ","))
	}
	return "cutover diagnostic " + strings.Join(parts, " ")
}

// cutoverBackendStubForTest is a linker-injected, test-only switch
// (-X main.cutoverBackendStubForTest=empty), following the existing
// detachedCutoverPhaseWaitForTest pattern: empty in every production
// binary (nothing is installed and the real backend is used only by
// the production daemon-recover/starter paths), and never settable
// from the environment. Test-built normal binaries (which are not
// .test processes, so wsproctree's go-test guard cannot fire) use it
// to install the synthetic empty backend below in both the starter
// and its detached successor, so compiling/running such a binary can
// never enumerate or signal host processes. Such binaries also launch
// dashboards directly, so fixtures never submit launchd jobs.
var cutoverBackendStubForTest string

func installCutoverBackendStubForTest() {
	if cutoverBackendStubForTest != "empty" {
		return
	}
	wsproctree.InstallCutoverBackend(emptyCutoverBackend{})
	wsdashboard.ForceDirectDashboardLaunch()
}

// emptyCutoverBackend is a synthetic process table that is always
// empty: Census proves zero survivors and ForceStop terminates
// nothing. Terminate is unreachable with an empty table and refuses
// loudly if a future change ever calls it.
type emptyCutoverBackend struct{}

func (emptyCutoverBackend) List(context.Context) ([]wsproctree.ProcInfo, error) {
	return nil, nil
}

func (emptyCutoverBackend) Inspect(context.Context, int) (wsproctree.ProcInfo, bool, error) {
	return wsproctree.ProcInfo{}, false, nil
}

func (emptyCutoverBackend) CurrentUser(context.Context) (string, error) {
	return "synthetic-test-user", nil
}

func (emptyCutoverBackend) SelfPID() int {
	return os.Getpid()
}

func (emptyCutoverBackend) Terminate(context.Context, wsproctree.ProcInfo, bool) error {
	return errors.New("wsproctree: synthetic empty cutover backend never signals a process")
}
