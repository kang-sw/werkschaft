package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The gate ends as soon as waiting is published, not when the job finishes.
// Exclusive prune admission only snapshots and renames; recursive I/O follows
// after its release, so a new worker cannot wait on recursive deletion.
func remoteWorkspaceAdmission(s wslockremote.Control) (*flock.Flock, error) {
	if err := os.MkdirAll(s.RemoteRoot, 0755); err != nil {
		return nil, err
	}
	if err := remotePruneSafeRoot(s.RemoteRoot); err != nil {
		return nil, err
	}
	gate := flock.New(filepath.Join(s.RemoteRoot, ".ws-prune-admission.lock"))
	if err := gate.RLock(); err != nil {
		return nil, err
	}
	return gate, nil
}

// remotePruneWaiters tracks the single asynchronous cmd.Wait goroutine for
// each prune child launched by startRemotePrune. Production callers never
// block on it; it exists so a long-lived parent (notably the test binary,
// whose TestMain joins after m.Run when no launcher can run concurrently)
// can prove every expected prune child was reaped before the post-suite
// direct-child zombie audit runs an unscoped Wait4.
var remotePruneWaiters sync.WaitGroup

// waitRemotePruneWorkers blocks until every prune child launched so far has
// been reaped by its waiter goroutine. Callers must guarantee no startRemotePrune
// launch can race this call (sync.WaitGroup forbids a concurrent Add once the
// counter reaches zero); the test TestMain satisfies this by calling it only
// after m.Run returns.
func waitRemotePruneWorkers() {
	remotePruneWaiters.Wait()
}

// This is a separate process because the SSH worker exits after its request.
// Nil stdio maps to the null device: prune can never retain the SSH pipes.
// Launch errors are notices and are deliberately independent of the job result.
// The child is reaped by one asynchronous cmd.Wait waiter instead of
// Process.Release, which would leave a zombie direct child for as long as
// this parent lives; the waiter is tracked in remotePruneWaiters (Add before
// the goroutine launches) so test shutdown can join it without production
// ever blocking on prune completion.
func startRemotePrune(s wslockremote.Control, lockRoot string, diagnostic io.Writer) {
	startRemotePruneAt(s, lockRoot, diagnostic, func(cmd *exec.Cmd) error {
		configureRemotePrune(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		remotePruneWaiters.Add(1)
		go func() {
			defer remotePruneWaiters.Done()
			_ = cmd.Wait()
		}()
		return nil
	}, time.Now())
}

// Both production launcher and sweeper use the same clock-controlled retry
// policy. The injected launcher below remains unconditional for payload and
// launch-error fixtures.
func startRemotePruneAt(s wslockremote.Control, lockRoot string, diagnostic io.Writer, launch func(*exec.Cmd) error, now time.Time) {
	if recent, _ := remotePruneRecent(s.RemoteRoot, now); recent {
		return
	}
	startRemotePruneWith(s, lockRoot, diagnostic, launch)
}

func startRemotePruneWith(s wslockremote.Control, lockRoot string, diagnostic io.Writer, launch func(*exec.Cmd) error) {
	self, err := os.Executable()
	if err == nil {
		var budgets []wslockremote.SharedCacheBudget
		if s.DiskGuard != nil {
			budgets = s.DiskGuard.SharedCacheBudgets
		}
		raw, e := json.Marshal(remotePrunePayload{
			Root: s.RemoteRoot, LockRoot: lockRoot, TTLHours: s.PruneTTLHours, MaxBytes: s.PruneMaxBytes,
			GocacheMaxBytes: s.PruneGocacheMaxBytes, GocacheProtectHours: s.PruneGocacheProtectHours,
			GuardProcesses: s.GuardProcesses, GuardProcessGlobs: s.GuardProcessGlobs, GuardOverrideFile: s.GuardOverrideFile,
			MinFreeBytes: s.PruneMinFreeBytes, CacheSubpaths: s.PruneCacheSubpaths, CacheMaxBytes: s.PruneCacheMaxBytes,
			SharedCacheBudgets: budgets,
		})
		if e != nil {
			err = e
		} else {
			cmd := exec.Command(self, "lock-remote-prune", string(raw))
			cmd.Dir = s.RemoteRoot
			err = launch(cmd)
		}
	}
	if err != nil {
		fmt.Fprintf(diagnostic, "prune launch notice: %v\n", err)
	}
}

func lockRemotePruneMain(argv []string) int {
	return lockRemotePruneWith(argv, remotePrune)
}

func lockRemotePruneWith(argv []string, prune func(remotePruneOptions) error) int {
	if len(argv) != 1 {
		return 0
	}
	var values remotePrunePayload
	if json.Unmarshal([]byte(argv[0]), &values) != nil || !filepath.IsAbs(values.Root) || !filepath.IsAbs(values.LockRoot) {
		return 0
	}
	o := remotePruneOptions{Root: values.Root, LockRoot: values.LockRoot, TTLHours: values.TTLHours, MaxBytes: values.MaxBytes, GocacheMaxBytes: values.GocacheMaxBytes, GocacheProtectHours: values.GocacheProtectHours, GuardProcesses: values.GuardProcesses, GuardProcessGlobs: values.GuardProcessGlobs, GuardOverrideFile: values.GuardOverrideFile,
		MinFreeBytes: values.MinFreeBytes, CacheSubpaths: values.CacheSubpaths, CacheMaxBytes: values.CacheMaxBytes,
		SharedCacheBudgets: values.SharedCacheBudgets, sharedCachePayloadError: values.sharedCachePayloadError}
	// The sweep owns publication after acquiring its lock. Capture its inputs
	// so an earlier failure can be reported without repeating that publication
	// or replacing a newer sweep's result. Nil may mean a quiet skip.
	before, snapshotErr := remotePruneResultSnapshot(o.Root)
	if err := prune(o); err != nil && snapshotErr == nil {
		_ = remotePublishPruneFailure(o.Root, before, err)
	}
	return 0
}

type remotePrunePayload struct {
	GuardProcesses      []string `json:"GuardProcesses,omitempty"`
	GuardProcessGlobs   []string `json:"GuardProcessGlobs,omitempty"`
	GuardOverrideFile   string   `json:"GuardOverrideFile,omitempty"`
	Root, LockRoot      string
	TTLHours            int
	MaxBytes            int64
	GocacheMaxBytes     int64 `json:",omitempty"`
	GocacheProtectHours int   `json:",omitempty"`
	// Storage watermark and cache-subpath budget (omitted when disabled, so a
	// payload from an older worker binary decodes to the disabled defaults).
	MinFreeBytes            int64                            `json:",omitempty"`
	CacheSubpaths           []string                         `json:",omitempty"`
	CacheMaxBytes           int64                            `json:",omitempty"`
	SharedCacheBudgets      []wslockremote.SharedCacheBudget `json:",omitempty"`
	sharedCachePayloadError error
}

// UnmarshalJSON rejects null or mistyped GuardProcessGlobs values instead of
// decoding them into a zero value that would silently disable the opt-in guard.
func (p *remotePrunePayload) UnmarshalJSON(data []byte) error {
	type payloadAlias remotePrunePayload
	aux := struct {
		*payloadAlias
		GuardProcessGlobs  json.RawMessage `json:"GuardProcessGlobs,omitempty"`
		SharedCacheBudgets json.RawMessage `json:"SharedCacheBudgets,omitempty"`
	}{payloadAlias: (*payloadAlias)(p)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	// A malformed cache section withdraws its deletion permission, while the
	// detached sweep still diagnoses it and runs the independent legacy passes.
	p.SharedCacheBudgets, p.sharedCachePayloadError = remoteDecodePruneSharedCaches(aux.SharedCacheBudgets)
	if aux.GuardProcessGlobs == nil {
		p.GuardProcessGlobs = nil
		return nil
	}
	globs, err := wslockremote.DecodeGuardProcessGlobsJSON(aux.GuardProcessGlobs)
	if err != nil {
		return err
	}
	p.GuardProcessGlobs = globs
	return nil
}
