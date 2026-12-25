// prelaunch_version_probe.go learns an opt-in harness's version before its
// first process starts (ExecCutoverSupport.PreLaunchVersion), so the exec
// cutover's version gate (cutoverVersionFor) can verify a cold daemon's, or
// a just-upgraded binary's, first start instead of leaving it on native
// tools until a process reports over its protocol and later recycles into
// the cutover (an OFF -> ON change that rotates its ws-mcp token).
//
// Cost (ai-docs/manuals/performance.md Rule 6): the probe spawns the
// harness's own launch command with --version. It runs only for an opt-in
// harness (AGY: a compiled native executable with no sibling version file,
// so no in-process route to its version exists), only when the launch
// binary's fingerprint is valid and has no stored version, and at most once
// per fingerprint across concurrent starts (preLaunchVersionCache). A
// steady-state start, whose binary already has a stored version, spawns
// nothing. Measured: agy 1.6.4 --version exits in ~67-69 ms and writes no
// files. This partially supersedes 6e99c2a596's fingerprint-only choice for
// opt-in harnesses on a cold or changed binary only.
//
// Trust: stdout is untrusted. It is read through a capped buffer, parsed
// strictly by the harness's Parse, and never logged; stderr is discarded.
// A result is kept only when the binary's fingerprint is the same after the
// probe as before it (a binary replaced mid-probe is not attributed).
// Failure of any kind keeps today's behavior: the version stays unknown, the
// start proceeds with native tools, nothing is written.
package wsagent

import (
	"context"
	"sync"
	"time"
)

const (
	// preLaunchProbeTimeout bounds one probe subprocess.
	preLaunchProbeTimeout = 5 * time.Second
	// preLaunchProbeWaitDelay bounds the wait for the probe's output pipes
	// after its context ends (exec.Cmd.WaitDelay).
	preLaunchProbeWaitDelay = time.Second
	// preLaunchProbeOutputCap caps the stdout kept; more cancels the probe.
	preLaunchProbeOutputCap = 4096
	// preLaunchProbeCacheCap bounds preLaunchVersionCache (Rule 1), as
	// maxShardVersions does the Codex shard probe's.
	preLaunchProbeCacheCap = 64
	// preLaunchProbeNegativeTTL is how long a failed (not cancelled) probe
	// of a fingerprint is remembered before a start probes it again.
	preLaunchProbeNegativeTTL = 60 * time.Second
)

// harnessVersionProbeFunc runs one pre-launch version probe: prog with argv
// (the launch's shim prefix followed by the probe's Args) under env, stdin
// closed (/dev/null), stdout captured up to preLaunchProbeOutputCap, stderr
// discarded, bounded by preLaunchProbeTimeout under ctx. It returns stdout,
// or an error on a non-zero exit, timeout, cancellation, or overflow.
type harnessVersionProbeFunc func(ctx context.Context, prog string, argv, env []string) (string, error)

// spawnHarnessVersionProbe is the production harnessVersionProbeFunc.
func spawnHarnessVersionProbe(ctx context.Context, prog string, argv, env []string) (string, error) {
	// TODO(spine): exec.CommandContext + wsexec.HideWindow, WaitDelay,
	// Stdin nil, Stdout oneShotBuffer{onOverflow: cancel}, Stderr nil.
	return "", context.Canceled
}

// defaultHarnessVersionProbe is the probe a runner without the
// Options.probeHarnessVersion seam runs. The package's TestMain replaces it,
// before any test runs, with one that always fails, so a test that launches
// the test binary (or a developer's installed harness) as an opt-in harness
// never spawns it with --version unless the test injects a probe.
var defaultHarnessVersionProbe harnessVersionProbeFunc = spawnHarnessVersionProbe

// preLaunchVersionCache is a runner's per-fingerprint memory of pre-launch
// probes: one in-flight probe per fingerprint that concurrent starts wait
// on (ready), positive results for the runner's life (bounded FIFO), and
// failed results for preLaunchProbeNegativeTTL. Its zero value is usable.
// mu is never held across the probe or a wait on ready.
type preLaunchVersionCache struct {
	mu      sync.Mutex
	entries map[string]*preLaunchProbeEntry
	// order lists fingerprints in insertion order for FIFO eviction; only
	// completed entries are evicted.
	order []string
}

// preLaunchProbeEntry is one fingerprint's probe: ready closes when it
// completes; version and ok are then fixed. failedAt is when a failed
// probe completed (for the negative TTL).
type preLaunchProbeEntry struct {
	ready    chan struct{}
	version  string
	ok       bool
	failedAt time.Time
}

// lookupOrProbe returns binary's probed version: a cached positive result,
// an unexpired negative one, the result of an in-flight probe (waiting on
// it, or on ctx), or that of a new probe it runs itself (probe is called
// with mu released). A cancelled probe's entry is removed before ready
// closes, so waiters and later starts retry. When the cache is full of
// in-flight probes it probes nothing and reports false.
func (c *preLaunchVersionCache) lookupOrProbe(ctx context.Context, binary string, now func() time.Time, probe func(context.Context) (string, bool)) (string, bool) {
	// TODO(spine)
	return "", false
}

// clearNegative forgets a completed failed probe of binary, so the next
// start may probe it again (a live process just reported its version).
func (c *preLaunchVersionCache) clearNegative(binary string) {
	// TODO(spine)
}

// validProbeFingerprint reports whether a launch fingerprint names real
// files a probe may run and attribute a version to: not empty, not the
// no-executable stand-in "-", not unresolved, and with no missing part.
func validProbeFingerprint(binary string) bool {
	// TODO(spine)
	return false
}

// ensurePreLaunchVersion runs backend's opt-in pre-launch probe for launch
// when its fingerprint is valid and the store holds no version for it, and
// keeps a verified result (noteIfAbsentForBinary). A positive cached result
// is re-kept the same way, since a late report from an older binary's
// process may have replaced it in the one-record-per-backend store. It
// returns nothing: cutoverVersionFor reads the store afterwards. Called
// without r.mu or any conv lock held.
func (r *Runner) ensurePreLaunchVersion(backend string, probe *PreLaunchVersionProbe, launch harnessLaunch) {
	// TODO(spine)
}
