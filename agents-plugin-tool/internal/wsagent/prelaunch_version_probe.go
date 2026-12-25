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
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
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

// The probe's coarse failure classes. They carry no probe output, so the
// diagnostic naming them never echoes untrusted stdout.
var (
	errPreLaunchProbeTimeout  = errors.New("pre-launch version probe timed out")
	errPreLaunchProbeOverflow = errors.New("pre-launch version probe output exceeded its cap")
	errPreLaunchProbeFailed   = errors.New("pre-launch version probe did not exit cleanly")
)

// harnessVersionProbeFunc runs one pre-launch version probe: prog with argv
// (the launch's shim prefix followed by the probe's Args) under env, stdin
// closed (/dev/null), stdout captured up to preLaunchProbeOutputCap, stderr
// discarded, bounded by preLaunchProbeTimeout under ctx. It returns stdout,
// or an error on a non-zero exit, timeout, cancellation, or overflow.
type harnessVersionProbeFunc func(ctx context.Context, prog string, argv, env []string) (string, error)

// spawnHarnessVersionProbe is the production harnessVersionProbeFunc. Its
// errors are coarse classes (or ctx's error when ctx ended): never the
// process's output.
func spawnHarnessVersionProbe(ctx context.Context, prog string, argv, env []string) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, preLaunchProbeTimeout)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(pctx, prog, argv...))
	cmd.Env = env
	cmd.WaitDelay = preLaunchProbeWaitDelay
	cmd.Stdin = nil
	out := &oneShotBuffer{remaining: preLaunchProbeOutputCap, onOverflow: cancel}
	cmd.Stdout = out
	cmd.Stderr = nil
	runErr := cmd.Run()
	data, overflow := out.snapshot()
	switch {
	case overflow:
		return "", errPreLaunchProbeOverflow
	case ctx.Err() != nil:
		return "", ctx.Err()
	case runErr == nil:
		return string(data), nil
	case errors.Is(pctx.Err(), context.DeadlineExceeded):
		return "", errPreLaunchProbeTimeout
	default:
		return "", errPreLaunchProbeFailed
	}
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
	// order lists completed entries' fingerprints in completion order, the
	// FIFO eviction order; in-flight entries are never in it, so never
	// evicted.
	order []string
}

// preLaunchProbeEntry is one fingerprint's probe: ready closes when it
// completes; version, ok and canceled are then fixed. done (under the
// cache's mu) marks a completed entry. failedAt is when a failed probe
// completed (for the negative TTL). live (under the cache's mu) is a live
// report's version that arrived while the probe ran: the probe completes
// with it as its positive result. A canceled entry has already left the
// cache when ready closes; its waiters look again.
type preLaunchProbeEntry struct {
	ready    chan struct{}
	version  string
	ok       bool
	done     bool
	canceled bool
	failedAt time.Time
	live     string
}

// lookupOrProbe returns binary's probed version: a cached positive result,
// an unexpired negative one, the result of an in-flight probe (waiting on
// it, or on ctx), or that of a new probe it runs itself (probe is called
// with mu released). A cancelled probe's entry is removed before ready
// closes, so waiters and later starts retry. When the cache is full of
// in-flight probes it probes nothing and reports false.
func (c *preLaunchVersionCache) lookupOrProbe(ctx context.Context, binary string, now func() time.Time, probe func(context.Context) (string, bool)) (string, bool) {
	for {
		if ctx.Err() != nil {
			return "", false
		}
		c.mu.Lock()
		if e := c.entries[binary]; e != nil {
			switch {
			case !e.done:
				c.mu.Unlock()
				select {
				case <-ctx.Done():
					return "", false
				case <-e.ready:
					if e.canceled {
						continue
					}
					return e.version, e.ok
				}
			case e.ok || now().Sub(e.failedAt) < preLaunchProbeNegativeTTL:
				c.mu.Unlock()
				return e.version, e.ok
			default:
				// An expired failure: probe again.
				c.removeLocked(binary)
			}
		}
		if len(c.entries) >= preLaunchProbeCacheCap {
			if len(c.order) == 0 {
				// Every entry is a running probe: evicting one would let a
				// second probe of its fingerprint start.
				c.mu.Unlock()
				return "", false
			}
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		if c.entries == nil {
			c.entries = make(map[string]*preLaunchProbeEntry)
		}
		e := &preLaunchProbeEntry{ready: make(chan struct{})}
		c.entries[binary] = e
		c.mu.Unlock()

		version, ok := probe(ctx)

		c.mu.Lock()
		if ctx.Err() != nil {
			// Shutdown or a cancelled start: no verdict on the binary.
			e.canceled = true
			if c.entries[binary] == e {
				delete(c.entries, binary)
			}
			close(e.ready)
			c.mu.Unlock()
			return "", false
		}
		e.version, e.ok, e.done = version, ok, true
		switch {
		case e.live != "":
			// A live report of the binary landed during the probe: it is
			// authoritative over a failed or disagreeing probe.
			e.version, e.ok = e.live, true
		case !ok:
			e.version = ""
			e.failedAt = now()
		}
		// order lists only completed entries still in the cache. Defensive:
		// nothing removes an in-flight entry but its own prober's cancel
		// branch above (noteLive only sets e.live on one), so e is still
		// cached here.
		if c.entries[binary] == e {
			c.order = append(c.order, binary)
		}
		close(e.ready)
		c.mu.Unlock()
		return e.version, e.ok
	}
}

// removeLocked drops binary's entry and its FIFO slot. Under mu.
func (c *preLaunchVersionCache) removeLocked(binary string) {
	delete(c.entries, binary)
	if i := slices.Index(c.order, binary); i >= 0 {
		c.order = slices.Delete(c.order, i, i+1)
	}
}

// noteLive reconciles the cache with a live process's report of binary's
// version, which is authoritative over any probe of it: a completed entry
// (positive or failed) is replaced by a positive one holding version,
// which takes the newest FIFO slot; an in-flight probe completes with
// version as its positive result. A binary with no entry is left alone
// (the store holds the report). Completed entries are replaced, never
// changed in place, since their waiters read them without mu.
func (c *preLaunchVersionCache) noteLive(binary, version string) {
	if version == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[binary]
	switch {
	case e == nil:
	case !e.done:
		e.live = version
	default:
		c.removeLocked(binary)
		ready := make(chan struct{})
		close(ready)
		c.entries[binary] = &preLaunchProbeEntry{ready: ready, version: version, ok: true, done: true}
		c.order = append(c.order, binary)
	}
}

// validProbeFingerprint reports whether a launch fingerprint names real
// files a probe may run and attribute a version to: not empty, not the
// no-executable stand-in "-", not unresolved, and with no missing part.
func validProbeFingerprint(binary string) bool {
	return binary != "" && binary != "-" && !strings.HasPrefix(binary, harnessUnresolved) && !strings.Contains(binary, "|missing")
}

// ensurePreLaunchVersion runs backend's opt-in pre-launch probe for launch
// when its fingerprint is valid and the store holds no version for it, and
// keeps a verified result (noteIfAbsentForBinary). A positive cached result
// is re-kept the same way, since a late report from an older binary's
// process may have replaced it in the one-record-per-backend store. It
// returns nothing: cutoverVersionFor reads the store afterwards. Called
// without r.mu or any conv lock held.
func (r *Runner) ensurePreLaunchVersion(backend string, probe *PreLaunchVersionProbe, launch harnessLaunch) {
	if probe == nil || probe.Parse == nil || launch.prog == "" || !validProbeFingerprint(launch.binary) {
		return
	}
	if seen := r.versions.get(backend); seen.Version != "" && seen.Binary == launch.binary {
		return
	}
	ctx := r.startCtx
	if ctx == nil {
		ctx = context.Background()
	}
	now := r.opts.preLaunchNow
	if now == nil {
		now = time.Now
	}
	run := r.opts.probeHarnessVersion
	if run == nil {
		run = defaultHarnessVersionProbe
	}
	version, ok := r.preLaunch.lookupOrProbe(ctx, launch.binary, now, func(pctx context.Context) (string, bool) {
		// The daemon's environment with the resolver's child adjustment,
		// as the dashboard's probe: never a start's spec environment.
		env := harnessBinaryEnvironmentFor(r.environ(), launch.res, r.harnessResolver())
		argv := append(slices.Clone(launch.pre), probe.Args...)
		out, err := run(pctx, launch.prog, argv, env)
		if pctx.Err() != nil {
			// Cancelled (shutdown): the cache evicts it, nothing to report.
			return "", false
		}
		var reason string
		var version string
		switch {
		case errors.Is(err, errPreLaunchProbeTimeout):
			reason = "timed out"
		case errors.Is(err, errPreLaunchProbeOverflow):
			reason = fmt.Sprintf("wrote more than %d bytes", preLaunchProbeOutputCap)
		case err != nil:
			reason = "failed"
		default:
			var parsed bool
			if version, parsed = probe.Parse(out); !parsed || version == "" {
				reason = "printed an unparseable version"
			} else if after := harnessBinaryFingerprint(launch.prog, launch.pre); after != launch.binary || !validProbeFingerprint(after) {
				// Replaced mid-probe: the output may be either binary's.
				reason = "saw its binary change during the probe"
			}
		}
		if reason != "" {
			if r.opts.Log != nil {
				fmt.Fprintf(r.opts.Log, "agent runner: %s pre-launch version probe of %s %s; keeps native process tools until a process reports its version\n", backend, launch.binary, reason)
			}
			return "", false
		}
		return version, true
	})
	if ok {
		r.versions.noteIfAbsentForBinary(backend, version, launch.binary)
	}
}
