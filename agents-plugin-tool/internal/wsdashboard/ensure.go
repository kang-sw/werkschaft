package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// Outcome is what Ensure found or did.
type Outcome string

const (
	// OutcomeRunning: a healthy daemon was already running and was left
	// alone: newer than this ws-mcp, or as new and in the LAN mode it asks
	// for.
	OutcomeRunning Outcome = "running"
	// OutcomeStarted: no reachable daemon was running; a new one is up.
	OutcomeStarted Outcome = "started"
	// OutcomeReplaced: an older daemon, an explicitly selected equal-core
	// daemon, or one as new in the other LAN mode was replaced.
	OutcomeReplaced Outcome = "replaced"
	// OutcomeUnavailable: no healthy daemon came up in time. After an
	// accepted replacement drain, the predecessor may already have stopped.
	OutcomeUnavailable Outcome = "unavailable"
)

// DefaultStartWait bounds how long Ensure waits for a started daemon's
// endpoint file after predecessor handoff. Replacement drain has its own
// SuccessorLockWait budget.
const DefaultStartWait = SuccessorLockWait + 15*time.Second

// CutoverPhaseWait bounds the distinct first-crossing / committed-restart
// stop-reconcile-settle phase of a successor wait. It is measured from the
// successor's "cutover" progress stage until "cutover-recovered", and is
// separate from both the predecessor-handoff (draining) window and the
// post-handoff readiness (StartWait) window, so stop/reconcile duration
// never consumes the readiness budget. Same-minor successors emit neither
// stage and are unaffected.
const CutoverPhaseWait = SuccessorLockWait

// Startup progress stage names emitted by StartDaemon around holder
// cutover work: "cutover" immediately before the stop/stage/reconcile
// work under dashboard.lock, "cutover-recovered" right after settlement
// and intent clear (or after a no-work crossing), before publication.
const (
	successorStageCutover          = "cutover"
	successorStageCutoverRecovered = "cutover-recovered"
)

// maxSpawns bounds the daemons one Ensure starts: the first, and one more to
// replace an older daemon that a concurrent older ws-mcp started and that won
// the lock race.
const maxSpawns = 2

// EnsureOptions configures Ensure.
type EnsureOptions struct {
	// Dir is the state directory (Dir's result).
	Dir string
	// Version is this ws-mcp's version; a running daemon older than it is
	// replaced.
	Version string
	// BuildTime and ContentHash describe this candidate. At an equal SemVer
	// version, a strictly newer positive BuildTime replaces an older positive
	// BuildTime; ContentHash mismatch alone never triggers a swap.
	BuildTime   int64
	ContentHash string
	// Replace requests one explicit equal-version replacement, even for the
	// same build time or content. It never permits downgrading a newer version.
	Replace bool
	// BelowFloor explicitly admits starting a candidate whose minor is lower
	// than dir's daemon-minor-floor and lowers the floor to that candidate's
	// minor under the singleton lock. It never drains a healthy newer daemon.
	BelowFloor bool
	// CutoverStopHolders defers a first-crossing preliminary refusal to the
	// successor and propagates --cutover-stop-holders to it, so the one
	// lock-protected stop routine under dashboard.lock owns stopping. It is
	// explicit CLI consent only (never environment-implied).
	CutoverStopHolders bool
	// SpawnBeforeShutdown waits for a gated successor's readiness before drain.
	SpawnBeforeShutdown bool
	// JoinStarterLock serializes starters whose caller does not hold launcher-start.lock.
	JoinStarterLock bool
	// PreserveRunningLAN uses each fresh healthy observation, not an earlier probe.
	PreserveRunningLAN bool
	// DesktopStart limits the starter to one handoff of the shell's observed
	// daemon. A nil Predecessor authorizes a missing-only start.
	DesktopStart bool
	Predecessor  *DaemonIdentity
	// PrepareSuccessor creates a process gated on the returned admission
	// callback, returning only after the child finishes pre-lock initialization.
	PrepareSuccessor func(args []string) (admit func(bool) error, err error)
	// Port is the configured dashboard.port, passed to a started daemon as
	// its --port flag.
	Port int
	// LAN is the LAN mode this ws-mcp asks for, passed to a started daemon as
	// its --lan flag; a running daemon as new in the other mode is replaced.
	LAN bool
	// SuccessorProgress, when non-nil, reports the latest startup stage
	// emitted by an in-process successor. The successor wait uses the
	// "cutover" / "cutover-recovered" transitions to delimit its distinct
	// CutoverPhaseWait window; other stages change nothing. Nil (detached
	// successors, whose progress has no channel back to the starter)
	// earns the detached cutover budget when the spawn crosses the floor
	// or resumes a pending intent (see waitForSuccessor).
	SuccessorProgress func() (stage string, seq uint64)
	// SuccessorFailure, when non-nil, returns the in-process successor's
	// recorded startup failure once it has finished failing. A failed wait
	// reuses that typed error for its guidance instead of repeating the
	// classification census; nil keeps the census-based classification.
	SuccessorFailure func() error
	// SuccessorDone, when non-nil, returns the latest cold spawn's detached
	// exit channel (cap-1, never closed), or nil when no exit signal exists
	// (launchd, in-process serve, prepared successor). A received exit before
	// endpoint readiness ends the successor wait immediately — exit code 0
	// before readiness is still failure-to-start — and the existing
	// unavailable classification owns the outcome. Prepared waits never
	// consult it.
	SuccessorDone func() <-chan error
	// Spawn starts a detached daemon process with the given ws-mcp
	// arguments ("dashboard", "--port", N). It returns once the process is
	// started; it does not wait for the daemon to serve.
	Spawn func(args []string) error
	// HTTP is the client for /health and shutdown; nil uses a client with
	// DefaultHealthTimeout and no proxy.
	HTTP *http.Client
	// StartWait bounds startup after handoff (drain gets SuccessorLockWait); zero means
	// DefaultStartWait.
	StartWait time.Duration
	// PollInterval is the endpoint-file poll period; zero means 50ms.
	PollInterval time.Duration
	// Log receives diagnostics; nil discards them.
	Log io.Writer
}

// DaemonIdentity binds a desktop handoff to a health observation without
// putting the endpoint bearer into the starter's arguments or input.
type DaemonIdentity struct {
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	StartedAt string `json:"started_at"`
	Version   string `json:"version"`
	TokenHash string `json:"token_sha256"`
}

func (id *DaemonIdentity) matches(ep Endpoint, info HealthInfo) bool {
	if id == nil || ep.Token == "" {
		return false
	}
	sum := sha256.Sum256([]byte(ep.Token))
	return ep.Port == id.Port && ep.PID == id.PID && info.StartedAt == id.StartedAt &&
		(info.Port == 0 || info.Port == ep.Port) && info.Version == id.Version &&
		hex.EncodeToString(sum[:]) == id.TokenHash
}

// DaemonArgs is the ws-mcp argument list that starts a daemon on port, in
// LAN mode when lan is set, reporting buildTime when it is known (non-zero).
func DaemonArgs(port int, lan bool, buildTime int64) []string {
	args := []string{"dashboard", "--port", strconv.Itoa(port)}
	if lan {
		args = append(args, "--lan")
	}
	if buildTime > 0 {
		args = append(args, "--build-time", strconv.FormatInt(buildTime, 10))
	}
	return args
}

func ensureDaemonArgs(port int, lan bool, buildTime int64, intent StartIntent, belowFloor bool) []string {
	return ensureDaemonArgsWithCutoverStopHolders(port, lan, buildTime, intent, belowFloor, false)
}

func ensureDaemonArgsWithCutoverStopHolders(port int, lan bool, buildTime int64, intent StartIntent, belowFloor bool, cutoverStopHolders bool) []string {
	args := DaemonArgs(port, lan, buildTime)
	if intent != "" {
		args = append(args, "--start-intent", string(intent))
	}
	if belowFloor {
		args = append(args, "--below-floor")
	}
	if cutoverStopHolders {
		args = append(args, "--cutover-stop-holders")
	}
	return args
}

func replaceIntent(info HealthInfo, opts EnsureOptions) StartIntent {
	if CompareVersions(info.Version, opts.Version) < 0 {
		return StartIntentUpgrade
	}
	return StartIntentReplace
}

// Ensure makes sure a daemon at least as new as opts.Version runs:
//
//   - A healthy newer daemon (by full SemVer 2.0 precedence) is left alone
//     whatever its LAN mode or build time, so an older ws-mcp never replaces a
//     newer daemon; an equal-version daemon is left alone when its LAN mode
//     matches opts.LAN, opts.Replace is unset, and candidate BuildTime is not
//     strictly newer than the running daemon's positive BuildTime. Content
//     hash mismatch alone never authorizes a swap.
//   - A healthy older daemon, an equal-version daemon with a strictly older
//     positive BuildTime, an explicitly selected equal-version daemon, or one
//     as new in the other LAN mode, gets a prepared successor before the
//     token-authenticated shutdown request when SpawnBeforeShutdown is enabled.
//     Admission then lets the successor wait for the singleton lock.
//   - An unreachable daemon (no endpoint file, a refused or unanswered
//     /health, an answer from another process) is never treated as dead:
//     a new daemon is started and the lock decides. When the recorded daemon
//     is alive but hung, the new daemon cannot take the lock and exits, and
//     Ensure reports OutcomeUnavailable.
//
// When a concurrently started older daemon wins the lock, Ensure replaces it
// once more; it starts at most maxSpawns daemons.
func Ensure(ctx context.Context, opts EnsureOptions) (Outcome, error) {
	return ensureWithHooks(ctx, opts, defaultHolderCutoverStartHooks())
}

func ensureWithHooks(ctx context.Context, opts EnsureOptions, hooks holderCutoverStartHooks) (Outcome, error) {
	hooks = hooks.normalize()
	if opts.Spawn == nil {
		return OutcomeUnavailable, errors.New("dashboard: no spawner")
	}
	client := opts.HTTP
	if client == nil {
		client = &http.Client{Timeout: DefaultHealthTimeout, Transport: &http.Transport{Proxy: nil}}
	}
	if opts.DesktopStart {
		direct := *client
		direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &direct
	}
	logw := opts.Log
	if logw == nil {
		logw = io.Discard
	}
	if opts.JoinStarterLock {
		lock := flock.New(filepath.Join(opts.Dir, "launcher-start.lock"))
		ok, err := lock.TryLockContext(ctx, 50*time.Millisecond)
		if err != nil {
			return OutcomeUnavailable, fmt.Errorf("dashboard: launcher start lock: %v", err)
		}
		if !ok {
			return OutcomeUnavailable, errors.New("dashboard: launcher start lock: not acquired")
		}
		defer lock.Unlock() // Never unlink: concurrent waiters may already hold the inode.
	}
	replaced := false
	spawns := 0
	for {
		intent := StartIntentAbsence
		drainToken := ""
		previous, readErr := readEndpoint(opts.Dir, 0)
		if readErr == nil {
			info, err := Health(ctx, client, previous)
			if opts.DesktopStart && err == nil && !opts.Predecessor.matches(previous, info) {
				return OutcomeRunning, nil
			}
			if opts.DesktopStart && err != nil && opts.Predecessor != nil {
				return OutcomeUnavailable, errors.New("dashboard: observed predecessor health became uncertain")
			}
			if err == nil && opts.PreserveRunningLAN {
				opts.LAN = info.LAN
			}
			switch {
			case err == nil && (keepRunning(info, opts) || spawns >= maxSpawns):
				switch {
				case spawns == 0:
					return OutcomeRunning, nil
				case replaced:
					return OutcomeReplaced, nil
				}
				return OutcomeStarted, nil
			case err == nil:
				intent = replaceIntent(info, opts)
				if _, _, err := checkMinorFloorForIntent(opts.Dir, opts.Version, intent, opts.BelowFloor); err != nil {
					return OutcomeUnavailable, err
				}
				// Effective fence: a corrupt physical floor resolves
				// against trusted reconstruction evidence, so a crossing
				// above that evidence (or a readable floor) is gated here;
				// a same-minor candidate against the evidence is not.
				floor, hasFloor := hooks.effectiveFloorPair(opts.Dir)
				if firstHolderCutoverCrossing(opts.Version, floor, hasFloor) && !opts.CutoverStopHolders {
					// A healthy predecessor is still running: never run the
					// disk census against data it may concurrently rewrite,
					// and never drain it on the unconsented path. Refuse as
					// holders-active so the caller can request explicit
					// --cutover-stop-holders consent; the successor's
					// locked stop/stage under dashboard.lock owns the real
					// classification after consent.
					guided := holderCutoverPreliminaryError(fmt.Errorf("healthy prior-minor predecessor is running: %w", ErrCutoverHoldersActive))
					fmt.Fprintf(logw, "dashboard: %v\n", guided)
					return OutcomeUnavailable, guided
				}
				if opts.SpawnBeforeShutdown {
					if err := replaceWithPreparedSuccessor(ctx, client, opts, previous, info, intent, logw); err != nil {
						if errors.Is(err, ErrShutdownRefusedNewer) {
							return OutcomeRunning, nil
						}
						return OutcomeUnavailable, err
					}
					if !waitForSuccessor(ctx, client, opts, previous.Token, true, logw, true) {
						return ensureWaitUnavailable(ctx, opts, hooks, logw)
					}
					return OutcomeReplaced, nil
				}
				if err := RequestShutdown(ctx, client, previous, shutdownMetadata(opts, intent)); err != nil {
					if errors.Is(err, ErrShutdownRefusedNewer) {
						fmt.Fprintf(logw, "dashboard: newer daemon remains running: %v\n", err)
					} else {
						fmt.Fprintf(logw, "dashboard: older daemon %s refused shutdown: %v\n", info.Version, err)
					}
					return OutcomeRunning, nil
				}
				fmt.Fprintf(logw, "dashboard: replacing daemon %s (lan %v, build %d) with %s (lan %v, build %d)\n", info.Version, info.LAN, info.BuildTime, opts.Version, opts.LAN, opts.BuildTime)
				drainToken = previous.Token
				replaced = true
			default:
				fmt.Fprintf(logw, "dashboard: recorded daemon unreachable (%v); starting one\n", err)
			}
		}
		if opts.DesktopStart && readErr != nil && opts.Predecessor != nil {
			return OutcomeUnavailable, errors.New("dashboard: observed predecessor endpoint became unavailable")
		}
		if spawns >= maxSpawns {
			return OutcomeUnavailable, nil
		}
		if intent == StartIntentAbsence {
			if _, _, err := checkMinorFloorForIntent(opts.Dir, opts.Version, intent, opts.BelowFloor); err != nil {
				return OutcomeUnavailable, err
			}
		}
		spawns++
		// An explicit request applies only to the initial daemon, not a
		// successor (including when the initial endpoint was absent).
		opts.Replace = false
		if err := opts.Spawn(ensureDaemonArgsWithCutoverStopHolders(opts.Port, opts.LAN, opts.BuildTime, intent, opts.BelowFloor, opts.CutoverStopHolders)); err != nil {
			return OutcomeUnavailable, fmt.Errorf("dashboard: start daemon: %w", err)
		}
		if !waitForSuccessor(ctx, client, opts, previous.Token, false, logw, drainToken != "") {
			return ensureWaitUnavailable(ctx, opts, hooks, logw)
		}
		if opts.DesktopStart {
			return OutcomeStarted, nil
		}
	}
}

func ensureWaitUnavailable(ctx context.Context, opts EnsureOptions, hooks holderCutoverStartHooks, logw io.Writer) (Outcome, error) {
	var knownErr error
	if opts.SuccessorFailure != nil {
		knownErr = opts.SuccessorFailure()
	}
	// A still-running successor must not be census-scanned a second time
	// by the starter while its own locked cutover/preflight owns the
	// data: that duplicates the sessions scan (the fallback path scans
	// every registration) and races the successor's reconciliation
	// writes, flipping the classification. Two in-flight signals cover
	// it without a new callback: the latched "cutover" progress stage
	// (an admitted in-process successor inside its cutover phase, with
	// no typed failure recorded yet), and an expired observer context
	// (the wait ended because the starter stopped watching, not because
	// the successor finished). A recorded typed failure still wins and
	// is reused below; a detached successor whose wait expired normally
	// keeps the bounded census classification.
	successorInFlight := false
	if knownErr == nil {
		switch {
		case ctx != nil && ctx.Err() != nil:
			successorInFlight = true
		case opts.SuccessorProgress != nil:
			if stage, _ := opts.SuccessorProgress(); stage == successorStageCutover {
				successorInFlight = true
			}
		}
	}
	if err := hooks.ensurePrecommitWaitGuidanceWithFailure(opts.Dir, opts.Version, opts.CutoverStopHolders, knownErr, successorInFlight); err != nil {
		fmt.Fprintf(logw, "dashboard: %v\n", err)
		return OutcomeUnavailable, err
	}
	return OutcomeUnavailable, nil
}

func replaceWithPreparedSuccessor(ctx context.Context, client *http.Client, opts EnsureOptions, previous Endpoint, previousHealth HealthInfo, intent StartIntent, logw io.Writer) error {
	if opts.PrepareSuccessor == nil {
		return errors.New("dashboard: no successor preflight")
	}
	port := opts.Port
	if opts.DesktopStart {
		// Retain the dashboard origin and its webview-local drafts.
		port = previous.Port
	}
	admit, err := opts.PrepareSuccessor(ensureDaemonArgsWithCutoverStopHolders(port, opts.LAN, opts.BuildTime, intent, opts.BelowFloor, opts.CutoverStopHolders))
	if err != nil {
		return fmt.Errorf("dashboard: successor preflight: %w", err)
	}
	allowed := false
	defer func() {
		if !allowed {
			_ = admit(false)
		}
	}()
	// Process creation can block under antivirus. Recheck the endpoint and
	// REST identity immediately before draining the predecessor.
	current, err := readEndpoint(opts.Dir, 0)
	if err != nil {
		return errors.New("dashboard: predecessor endpoint became unreadable")
	}
	health, err := Health(ctx, client, current)
	if err != nil || current != previous || health.StartedAt != previousHealth.StartedAt ||
		health.Version != previousHealth.Version || (opts.DesktopStart && !opts.Predecessor.matches(current, health)) {
		return errors.New("dashboard: predecessor changed before drain")
	}
	if rechecked, err := readEndpoint(opts.Dir, 0); err != nil || rechecked != current {
		return errors.New("dashboard: predecessor endpoint changed before drain")
	}
	fmt.Fprintf(logw, "dashboard: successor %s preflight admitted; requesting shutdown of daemon %s\n", opts.Version, health.Version)
	if err := RequestShutdown(ctx, client, current, shutdownMetadata(opts, intent)); err != nil {
		if errors.Is(err, ErrShutdownRefusedNewer) {
			fmt.Fprintf(logw, "dashboard: newer daemon remains running; successor admission withheld: %v\n", err)
			return err
		}
		return fmt.Errorf("dashboard: authenticated drain uncertain: %w", err)
	}
	allowed = true
	if err := admit(true); err != nil {
		return fmt.Errorf("dashboard: successor release after drain: %w", err)
	}
	return nil
}

// keepRunning reports whether the healthy daemon info describes may stay:
// it is strictly newer than opts.Version by full SemVer 2.0 precedence, or
// equal in version, matching in LAN mode, without opts.Replace, and either
// running identical binary bytes (same non-empty ContentHash, regardless of
// per-harness copy mtime) or not strictly older in positive BuildTime. Hash
// mismatch alone never triggers a replacement, so equal-version binaries
// cannot ping-pong.
func keepRunning(info HealthInfo, opts EnsureOptions) bool {
	cmp := CompareVersions(info.Version, opts.Version)
	if cmp > 0 {
		return true
	}
	if cmp < 0 {
		return false
	}
	if _, _, ok := parseVersion(opts.Version); !ok {
		return true
	}
	if opts.Replace || info.LAN != opts.LAN {
		return false
	}
	if info.ContentHash != "" && opts.ContentHash != "" && info.ContentHash == opts.ContentHash {
		return true
	}
	if info.BuildTime > 0 && opts.BuildTime > 0 && opts.BuildTime > info.BuildTime {
		return false
	}
	return true
}

// detachedCutoverPhaseWaitForTest is a test-only linker-injected
// budget override for binary-level detached-successor tests, set via
// -X github.com/kang-sw/devenv/internal/wsdashboard.detachedCutoverPhaseWaitForTest=<duration>
// at test-binary build time (buildDashboardTestBinLD). It is never
// set from the environment or user input: empty (the production
// default) keeps CutoverPhaseWait, and only a parsed duration in
// (0, 2s] replaces it, so a test binary can expire a genuine detached
// starter into census classification without waiting out the
// production phase. Invalid or oversized values keep the production
// phase, so the override can never widen a budget.
var detachedCutoverPhaseWaitForTest string

func detachedCutoverPhaseWait() time.Duration {
	return parseDetachedCutoverPhaseWait(detachedCutoverPhaseWaitForTest)
}

func parseDetachedCutoverPhaseWait(raw string) time.Duration {
	if raw = strings.TrimSpace(raw); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 && d <= 2*time.Second {
			return d
		}
	}
	return CutoverPhaseWait
}

// successorCutoverPending reports whether a successor spawned for opts
// is expected to run the holder-cutover work: the candidate crosses the
// durable minor floor, or a committed cutover intent is still pending
// recovery. It reads only the bounded floor marker and Lstat-s the
// intent marker (never a sessions scan, and never the intent content,
// which may be large): anything unreadable falls through to the intent
// presence check, and a present-but-corrupt intent counts as pending so
// the bounded distinct deadline stays fail-safe.
func successorCutoverPending(opts EnsureOptions) bool {
	if floor, hasFloor, err := ReadMinorFloor(opts.Dir); err == nil && firstHolderCutoverCrossing(opts.Version, floor, hasFloor) {
		return true
	}
	_, err := os.Lstat(filepath.Join(opts.Dir, holderCutoverIntentFile))
	return err == nil
}

// waitForSuccessor polls the endpoint file until it names a healthy daemon
// other than the one carrying previousToken, or the start wait ends. A wait
// that ends unmet logs its last endpoint-read and health errors: a daemon can
// serve while its endpoint file stays unreadable to others (seen under heavy
// antivirus on Windows), and only these lines tell that apart from no daemon.
func waitForSuccessor(ctx context.Context, client *http.Client, opts EnsureOptions, previousToken string, prepared bool, logw io.Writer, draining bool) bool {
	wait := opts.StartWait
	if wait <= 0 {
		wait = DefaultStartWait
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = 50 * time.Millisecond
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	budget := newSuccessorWaitBudget(time.Now(), wait, draining)
	if opts.SuccessorProgress == nil && successorCutoverPending(opts) {
		// A detached successor reports no progress back to the starter,
		// so its cutover phase cannot be delimited by stages. When this
		// spawn is known to cross the holder-cutover floor (or to resume
		// a committed pending recovery), give the wait the phased
		// detached budget instead of letting the plain startup window
		// expire (and the starter re-scan) while the successor is still
		// stopping/reconciling under dashboard.lock: the drain window
		// first when draining, then cutover + startup from handoff.
		// Every detached crossing earns this budget regardless of the
		// requested startup wait.
		budget = newSuccessorWaitBudgetDetachedCutover(time.Now(), wait, draining, detachedCutoverPhaseWait())
	}
	deadline := time.NewTimer(time.Until(budget.deadline))
	defer deadline.Stop()
	return waitForSuccessorObserved(ctx, client, opts, previousToken, prepared, logw,
		budget, ticker.C, deadline.C, func(wait time.Duration) {
			if !deadline.Stop() {
				select {
				case <-deadline.C:
				default:
				}
			}
			deadline.Reset(wait)
		},
		func() (Endpoint, error, time.Time) {
			ep, err := readEndpoint(opts.Dir, 0)
			return ep, err, time.Now()
		})
}

// Observations carry their clock so phase transitions can be exercised without
// wall-clock delays; production retains the existing endpoint polling cadence.
func waitForSuccessorObserved(ctx context.Context, client *http.Client, opts EnsureOptions, previousToken string, prepared bool, logw io.Writer, budget successorWaitBudget, ticks <-chan time.Time, expired <-chan time.Time, arm func(time.Duration), observe func() (Endpoint, error, time.Time)) bool {
	stageOf := func() string {
		if opts.SuccessorProgress == nil {
			return ""
		}
		stage, _ := opts.SuccessorProgress()
		return stage
	}
	// The detached exit channel is sampled once per wait: a buffered early
	// exit is already queued, and a consumed channel is never re-read
	// (the local is nilled below), so its select arm cannot spin.
	var doneCh <-chan error
	if !prepared && opts.SuccessorDone != nil {
		doneCh = opts.SuccessorDone()
	}
	childExited := false
	var childExitErr error
	var readErr error
	healthErr := errors.New("not attempted")
	unmet := func(reason string) bool {
		fmt.Fprintf(logw, "dashboard: successor wait ended (%s); last endpoint read: %v\n", reason, readErr)
		fmt.Fprintf(logw, "dashboard: successor wait ended (%s); last health check: %v\n", reason, healthErr)
		return false
	}
	for {
		ep, err, now := observe()
		// Close removes its owned endpoint after teardown, immediately before
		// unlocking. A changed token also proves handoff if polling missed removal.
		handoff := os.IsNotExist(err) || (err == nil && ep.Token != "" && ep.Token != previousToken)
		if reason := budget.observeStage(now, handoff, stageOf()); reason != "" {
			return unmet(reason)
		}
		if rearmed := budget.consumeRearm(); rearmed > 0 {
			arm(rearmed)
		}
		switch {
		case err != nil:
			readErr = err
		case ep.Token == "" || ep.Token == previousToken:
			readErr = errors.New("endpoint file names no successor yet")
		default:
			readErr = nil
			var info HealthInfo
			info, healthErr = Health(ctx, client, ep)
			if healthErr == nil {
				if !prepared || (info.Version == opts.Version && info.LAN == opts.LAN &&
					(opts.ContentHash == "" || info.ContentHash == opts.ContentHash)) {
					return true
				}
				healthErr = errors.New("healthy endpoint does not match the prepared successor")
			}
		}
		if childExited {
			// The loop-top check above was the one final readiness check
			// after the exit observation; still not ready is an immediate
			// failure-to-start, never a reason to burn the remaining
			// detached budget. Classification stays with
			// ensureWaitUnavailable (SuccessorFailure / bounded census).
			if childExitErr != nil {
				return unmet(fmt.Sprintf("detached successor exited before becoming ready: %v", childExitErr))
			}
			return unmet("detached successor exited before becoming ready")
		}
		select {
		case exitErr := <-doneCh:
			childExited = true
			childExitErr = exitErr
			doneCh = nil
		case <-ctx.Done():
			return unmet(ctx.Err().Error())
		case <-expired:
			reason := budget.observeStage(budget.deadline, false, stageOf())
			if reason == "" {
				// The successor reported progress at the deadline: it
				// earned the next phase window. Re-arm and keep waiting
				// instead of declaring a timeout.
				if rearmed := budget.consumeRearm(); rearmed > 0 {
					arm(rearmed)
				}
				continue
			}
			return unmet(reason)
		case <-ticks:
		}
	}
}

// successorWaitBudget is process-local timer arithmetic; endpoint observations
// never authorize writes or lock acquisition. Unreadable endpoints do not prove
// handoff. The startup deadline is armed once and cannot be extended by churn.
// A successor reporting the "cutover" stage enters a distinct cutover phase
// (CutoverPhaseWait from that observation); "cutover-recovered" ends it and
// arms the ordinary startup window from that observation. Each transition
// arms exactly once; repeated observations of the same stage never extend a
// deadline.
type successorWaitBudget struct {
	deadline    time.Time
	startup     time.Duration
	cutoverWait time.Duration
	draining    bool
	inCutover   bool
	cutoverDone bool
	// detachedCutover marks a no-progress-callback budget expected to
	// run the cutover phase (see
	// newSuccessorWaitBudgetDetachedCutover). It starts inCutover
	// because the cutover phase is inside the covered span, and handoff
	// re-arms the remaining cutover+startup span instead of startup
	// alone.
	detachedCutover bool
	rearmed         time.Duration
}

func newSuccessorWaitBudget(now time.Time, startup time.Duration, draining bool) successorWaitBudget {
	return newSuccessorWaitBudgetCutover(now, startup, draining, CutoverPhaseWait)
}

func newSuccessorWaitBudgetCutover(now time.Time, startup time.Duration, draining bool, cutoverWait time.Duration) successorWaitBudget {
	phase := startup
	if draining {
		phase = SuccessorLockWait
	}
	return successorWaitBudget{deadline: now.Add(phase), startup: startup, cutoverWait: cutoverWait, draining: draining}
}

// newSuccessorWaitBudgetDetachedCutover bounds a detached successor
// (no progress callback) that is known to cross or resume holder
// cutover. The initial deadline is the drain window alone when
// replacing (SuccessorLockWait), otherwise the cutover phase plus the
// ordinary startup window; handoff re-arms the remaining
// cutover+startup span (see observeStage), so the drain window is
// never double-counted against the later phases. Bounded like every
// other phase; a healthy endpoint inside the span still succeeds
// immediately, and expiry keeps the census-based typed classification.
func newSuccessorWaitBudgetDetachedCutover(now time.Time, startup time.Duration, draining bool, cutoverWait time.Duration) successorWaitBudget {
	total := cutoverWait + startup
	if draining {
		total = SuccessorLockWait
	}
	return successorWaitBudget{
		deadline:        now.Add(total),
		startup:         startup,
		cutoverWait:     cutoverWait,
		draining:        draining,
		inCutover:       true,
		detachedCutover: true,
	}
}

func (b *successorWaitBudget) consumeRearm() time.Duration {
	rearmed := b.rearmed
	b.rearmed = 0
	return rearmed
}

func (b *successorWaitBudget) observe(now time.Time, handoff bool) string {
	return b.observeStage(now, handoff, "")
}

func (b *successorWaitBudget) observeStage(now time.Time, handoff bool, stage string) string {
	// Progress transitions are processed before the deadline check: a
	// successor that reports "cutover" (or "cutover-recovered") at the
	// exact moment the previous window expires is progressing and earns
	// the next phase's bounded window.
	switch stage {
	case successorStageCutover:
		if !b.inCutover && !b.cutoverDone && b.cutoverWait > 0 {
			b.inCutover = true
			b.draining = false
			b.deadline = now.Add(b.cutoverWait)
			b.rearmed = b.cutoverWait
		}
	case successorStageCutoverRecovered:
		if !b.cutoverDone {
			b.cutoverDone = true
			b.inCutover = false
			b.detachedCutover = false
			b.draining = false
			b.deadline = now.Add(b.startup)
			b.rearmed = b.startup
		}
	}
	if !now.Before(b.deadline) {
		if b.detachedCutover && b.draining {
			return "predecessor handoff timeout " + SuccessorLockWait.String()
		}
		if b.inCutover {
			return "cutover timeout " + b.cutoverWait.String()
		}
		if b.draining {
			return "predecessor handoff timeout " + SuccessorLockWait.String()
		}
		return "startup timeout " + b.startup.String()
	}
	if b.draining && handoff {
		b.draining = false
		if b.detachedCutover {
			// The remaining phases from handoff are cutover + startup;
			// re-arming startup alone would let the observed predecessor
			// exit consume the cutover reservation.
			b.deadline = now.Add(b.cutoverWait + b.startup)
			b.rearmed = b.cutoverWait + b.startup
			return ""
		}
		b.deadline = now.Add(b.startup)
		b.rearmed = b.startup
	}
	return ""
}
