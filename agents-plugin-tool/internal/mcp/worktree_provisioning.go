package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wskey"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	worktreeProvisionLockPrefix         = "ws-provisioning:"
	worktreeProvisionStateFileName      = "ws-worktree-provisioning.json"
	worktreeProvisionStateSchemaVersion = 1
	worktreeCleanupTimeout              = 30 * time.Second
)

var (
	worktreeFreshFlockTimeout       = 2 * time.Second
	worktreeDisconnectFinishTimeout = 10 * time.Minute
	writeWorktreeProvisionLockHook  func(adminDir string) error
	writeWorktreeProvisionStateHook func(adminDir string) error
	afterFreshWorktreeAdd           func(path string)
	beforeFreshWorktreeFlockWait    func(path string)
	afterWorktreePhaseA             func(path string)
)

// Separate type-5 admin files are read by other processes and survive crashes.
// They never extend the profile marker, whose older writers replace its fields.
type worktreeProvisionState struct {
	SchemaVersion int    `json:"schema_version"`
	Token         string `json:"token"`
	PID           int    `json:"pid"`
	StartedAt     string `json:"started_at"`
	Profile       string `json:"profile"`
	Branch        string `json:"branch"`
	SessionKey    string `json:"session_key,omitempty"`
	Reused        bool   `json:"reused"`
}

func newWorktreeProvisionToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%x-%x", time.Now().UnixNano(), os.Getpid())
}

func inspectWorktreeGitLock(adminDir string) (present bool, isProvisioning bool, token string, reason string, err error) {
	data, err := wsstate.ReadFileOnce(filepath.Join(adminDir, "locked"))
	if errors.Is(err, os.ErrNotExist) {
		return false, false, "", "", nil
	}
	if err != nil {
		return false, false, "", "", err
	}
	reason = strings.TrimSpace(string(data))
	if strings.HasPrefix(reason, worktreeProvisionLockPrefix) {
		return true, true, strings.TrimPrefix(reason, worktreeProvisionLockPrefix), reason, nil
	}
	return true, false, "", reason, nil
}

func writeWorktreeProvisionFile(adminDir, name string, data []byte) error {
	f, err := os.CreateTemp(adminDir, "ws-provision-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return wsstate.AtomicReplaceFile(f.Name(), filepath.Join(adminDir, name))
}

func writeWorktreeProvisionLock(adminDir, token string) error {
	if writeWorktreeProvisionLockHook != nil {
		if err := writeWorktreeProvisionLockHook(adminDir); err != nil {
			return err
		}
	}
	return writeWorktreeProvisionFile(adminDir, "locked", []byte(worktreeProvisionLockPrefix+token+"\n"))
}

func removeWorktreeProvisionFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func clearWorktreeProvisionLock(adminDir, token string) error {
	present, provisioning, holder, _, err := inspectWorktreeGitLock(adminDir)
	if err != nil {
		return err
	}
	if !present || !provisioning || (token != "" && token != holder) {
		return nil
	}
	return removeWorktreeProvisionFile(filepath.Join(adminDir, "locked"))
}

// Only the fresh attempt calls this while it still owns the global locks.
// Git versions use either an empty reason or this default for add --lock.
func clearFreshWorktreeAddLock(adminDir string) error {
	present, provisioning, _, reason, err := inspectWorktreeGitLock(adminDir)
	if err != nil {
		return err
	}
	if !present || provisioning || (reason != "" && reason != "added with --lock") {
		return nil
	}
	return removeWorktreeProvisionFile(filepath.Join(adminDir, "locked"))
}

func writeWorktreeProvisionState(adminDir string, st worktreeProvisionState) error {
	if writeWorktreeProvisionStateHook != nil {
		if err := writeWorktreeProvisionStateHook(adminDir); err != nil {
			return err
		}
	}
	st.SchemaVersion = worktreeProvisionStateSchemaVersion
	if st.PID == 0 {
		st.PID = os.Getpid()
	}
	if st.StartedAt == "" {
		st.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeWorktreeProvisionFile(adminDir, worktreeProvisionStateFileName, data)
}

func readWorktreeProvisionState(adminDir string) (*worktreeProvisionState, bool, error) {
	data, err := wsstate.ReadFileOnce(filepath.Join(adminDir, worktreeProvisionStateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var st worktreeProvisionState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, true, err
	}
	return &st, true, nil
}

func clearWorktreeProvisionState(adminDir, token string) error {
	if token == "" {
		return removeWorktreeProvisionFile(filepath.Join(adminDir, worktreeProvisionStateFileName))
	}
	st, present, err := readWorktreeProvisionState(adminDir)
	if err != nil {
		return err
	}
	if !present || st.Token != token {
		return nil
	}
	return removeWorktreeProvisionFile(filepath.Join(adminDir, worktreeProvisionStateFileName))
}

// The caller must hold the exclusive release flock. Its availability, rather
// than metadata age or process liveness, proves provisioning has ended.
func reclaimStaleWorktreeProvisioning(adminDir string) (bool, error) {
	present, provisioning, token, _, err := inspectWorktreeGitLock(adminDir)
	if err != nil {
		return false, err
	}
	if present && !provisioning {
		return false, nil
	}
	if !present {
		_ = clearWorktreeProvisionState(adminDir, "")
		return false, nil
	}
	if err := clearWorktreeProvisionState(adminDir, token); err != nil {
		return false, err
	}
	if err := clearWorktreeProvisionLock(adminDir, token); err != nil {
		return false, err
	}
	return true, nil
}

func resolveWorktreeProvisionAdmin(ctx context.Context, runner wsgit.Runner, path string) (string, error) {
	if dir := wsgit.WorktreeAdminDirNoSpawn(path); dir != "" {
		return dir, nil
	}
	return worktreeAdminDir(ctx, runner, path)
}

// No deadline applies while connected. Cancellation starts the finish budget;
// cancel and the AfterFunc callback serialize timer creation so neither can leak it.
func derivePhaseBContext(caller context.Context) (context.Context, func(), *atomic.Bool) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(caller))
	timedOut := &atomic.Bool{}
	var mu sync.Mutex
	var timer *time.Timer
	stopped := false
	stopWatch := context.AfterFunc(caller, func() {
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		timer = time.AfterFunc(worktreeDisconnectFinishTimeout, func() {
			mu.Lock()
			defer mu.Unlock()
			if !stopped {
				timedOut.Store(true)
				cancel()
			}
		})
	})
	return ctx, func() {
		mu.Lock()
		stopped = true
		if timer != nil {
			timer.Stop()
		}
		cancel()
		mu.Unlock()
		stopWatch()
	}, timedOut
}

const (
	worktreeSkippedCandidatesCap = 32
	worktreeSkippedDetailMaxLen  = 200
	worktreeSkippedOccupantsCap  = 8
)

type worktreeSkippedCandidate struct {
	Path       string   `json:"path"`
	Reason     string   `json:"reason"`
	Detail     string   `json:"detail,omitempty"`
	Occupants  []string `json:"occupants,omitempty"`
	ActiveJobs int      `json:"active_jobs,omitempty"`
}

func worktreeSkippedDetail(detail string) string {
	runes := []rune(detail)
	if len(runes) > worktreeSkippedDetailMaxLen {
		return string(runes[:worktreeSkippedDetailMaxLen-1]) + "…"
	}
	return detail
}

func skippedWorktree(path, reason string, err error) worktreeSkippedCandidate {
	s := worktreeSkippedCandidate{Path: path, Reason: reason}
	if err != nil {
		s.Detail = worktreeSkippedDetail(err.Error())
	}
	return s
}

// The release flock is held throughout every gate, including stale recovery.
func inspectReusableWorktree(ctx context.Context, runner wsgit.Runner, env []string, target, profile string, opts worktreeAcquireOptions) (*worktreeMarker, *worktreeSkippedCandidate) {
	skip := func(reason string, err error) (*worktreeMarker, *worktreeSkippedCandidate) {
		s := skippedWorktree(target, reason, err)
		return nil, &s
	}
	admin, err := resolveWorktreeProvisionAdmin(ctx, runner, target)
	if err != nil {
		return skip("locked", err)
	}
	present, provisioning, _, reason, err := inspectWorktreeGitLock(admin)
	if err != nil {
		return skip("locked", err)
	}
	if present && !provisioning {
		s := skippedWorktree(target, "locked", nil)
		s.Detail = worktreeSkippedDetail(reason)
		return nil, &s
	}
	if _, err := reclaimStaleWorktreeProvisioning(admin); err != nil {
		return skip("locked", err)
	}
	marker, err := readWorktreeMarkerFromDir(target, admin)
	if err != nil {
		return skip("marker_error", err)
	}
	if marker != nil {
		if marker.Profile != profile {
			return skip("profile_mismatch", nil)
		}
		if marker.Quarantine != nil {
			return skip("quarantined", nil)
		}
	} else if legacyWorktreeProfile(env, target) != profile {
		return skip("profile_mismatch", nil)
	}
	lease, err := readWorktreeLease(ctx, runner, target)
	if err != nil {
		return skip("lease_error", err)
	}
	if lease != nil {
		return skip("leased", nil)
	}
	if opts.InspectOccupancy != nil {
		occupants, err := opts.InspectOccupancy(ctx, target)
		if err != nil {
			return skip("occupancy_error", err)
		}
		if len(occupants) > 0 {
			s := skippedWorktree(target, "occupied", nil)
			for _, occupant := range occupants[:min(len(occupants), worktreeSkippedOccupantsCap)] {
				s.Occupants = append(s.Occupants, worktreeSkippedDetail(occupant))
			}
			return nil, &s
		}
	} else if opts.Busy != nil && opts.Busy(ctx, target) {
		return skip("occupied", nil)
	}
	status, err := wtRun(ctx, runner, target, "--no-optional-locks", "status", "--porcelain")
	if err != nil {
		return skip("status_error", err)
	}
	if status != "" {
		return skip("dirty", errors.New(status))
	}
	return marker, nil
}

var errWorktreeCandidateChanged = errors.New("worktree candidate changed during discovery")

// Another allocator may claim a discovered candidate before mutation admission.
// Retry discovery, then bypass reuse so contention cannot prevent fresh allocation.
func provisionWorktreeWithOptions(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string, opts worktreeAcquireOptions) (worktreeAcquireResult, func() []string, error) {
	for attempt := 0; ; attempt++ {
		res, unclaim, err := provisionWorktreeAttempt(waitCtx, runner, env, root, base, targetBranch, profile, poolConfigValue, opts, attempt < 3)
		if !errors.Is(err, errWorktreeCandidateChanged) || waitCtx.Err() != nil {
			return res, unclaim, err
		}
		unclaim()
	}
}

// Discovery drops the pool lock before taking the repository transaction.
// Phase B retains only flock -> fence. The returned unclaim clears durable
// reservations before dropping those guards.
func provisionWorktreeAttempt(waitCtx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolConfigValue string, opts worktreeAcquireOptions, allowReuse bool) (res worktreeAcquireResult, unclaim func() []string, err error) {
	runner = worktreePhaseRunner(runner)
	unclaim = func() []string { return nil }
	unlockPool, err := lockWorktreePoolWithMeta(waitCtx, runner, root, "worktree.acquire", opts.PoolLockMeta)
	if err != nil {
		return res, unclaim, err
	}
	var poolOnce sync.Once
	releasePool := func() { poolOnce.Do(unlockPool) }
	var releaseRepoTx, releaseFreshPool func()
	var globalOnce sync.Once
	releaseGlobalLocks := func() {
		globalOnce.Do(func() {
			if releaseFreshPool != nil {
				releaseFreshPool()
			}
			if releaseRepoTx != nil {
				releaseRepoTx()
			}
			releasePool()
		})
	}
	defer releaseGlobalLocks()
	if err := waitCtx.Err(); err != nil {
		return res, unclaim, err
	}
	ctx := waitCtx
	base, targetBranch = strings.TrimSpace(base), strings.TrimSpace(targetBranch)
	if base == "" {
		return res, unclaim, errors.New("worktree provisioning requires base")
	}
	if profile.Name == "" {
		return res, unclaim, errors.New("worktree provisioning requires a profile")
	}
	res.Profile = profile.Name
	hash := profile.Definition.provisionHash()
	entries, err := listWorktrees(ctx, runner, root)
	if err != nil {
		return res, unclaim, err
	}
	if len(entries) == 0 {
		return res, unclaim, fmt.Errorf("could not resolve the primary worktree for %q", root)
	}
	mainRoot := entries[0].Path
	desiredBranch := targetBranch
	if desiredBranch == "" {
		desiredBranch = base
	}
	for _, entry := range entries {
		if entry.Branch == "refs/heads/"+desiredBranch {
			action := "reserve target branch"
			if targetBranch == "" {
				action = "check out base"
			}
			return res, unclaim, fmt.Errorf("worktree.acquire: %s %q: branch is checked out at %s; release that checkout and re-acquire, or pass target_branch (the branch and both worktrees were left intact)", action, desiredBranch, entry.Path)
		}
	}
	if targetBranch == "" {
		if _, err := wtRun(ctx, runner, root, "show-ref", "--verify", "--quiet", "refs/heads/"+base); err != nil {
			return res, unclaim, fmt.Errorf("worktree.acquire: check out base %q: base must name a local branch: %w", base, err)
		}
	}
	commonDir := wsgit.WorktreeCommonDirNoSpawn(root)
	if commonDir == "" {
		commonDir, err = wtRun(ctx, runner, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return res, unclaim, err
		}
	}
	poolRoot := resolvePoolRoot(poolConfigValue, mainRoot)
	res.Pool = poolRoot
	if err := os.MkdirAll(poolRoot, 0o755); err != nil {
		if !isDefaultPoolConfig(poolConfigValue) || pathUnder(mainRoot, poolRoot) {
			return res, unclaim, fmt.Errorf("create worktree pool %q: %w", poolRoot, err)
		}
		fallback := resolvePoolRoot(legacyInTreePoolTemplate, mainRoot)
		if fbErr := os.MkdirAll(fallback, 0o755); fbErr != nil {
			return res, unclaim, fmt.Errorf("create worktree pool %q (in-tree fallback %q also failed): %w", poolRoot, fallback, fbErr)
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf("out-of-tree worktree pool %q not creatable (%v); falling back to in-tree pool %q", poolRoot, err, fallback))
		poolRoot, res.Pool = fallback, fallback
	}
	if pathUnder(mainRoot, poolRoot) {
		if err := registerPoolExclude(commonDir, mainRoot, poolRoot); err != nil {
			return res, unclaim, fmt.Errorf("register pool in git exclude: %w", err)
		}
	}
	var lock *flock.Flock
	var unfence func()
	var claimMarker *worktreeMarker
	var wtPath, adminDir string
	token := newWorktreeProvisionToken()
	skippedOverflow := 0
	recordSkip := func(s worktreeSkippedCandidate) {
		if len(res.SkippedCandidates) < worktreeSkippedCandidatesCap {
			res.SkippedCandidates = append(res.SkippedCandidates, s)
		} else {
			skippedOverflow++
		}
	}
	for _, e := range entries {
		if !allowReuse {
			break
		}
		if pathsEqual(e.Path, mainRoot) {
			continue
		}
		reason := ""
		switch {
		case !pathUnder(poolRoot, e.Path):
			reason = "outside_pool"
		case inPoolTrash([]string{poolRoot}, e.Path):
			reason = "in_trash"
		}
		if reason != "" {
			recordSkip(skippedWorktree(e.Path, reason, nil))
			continue
		}
		lease, leaseErr := readWorktreeLease(ctx, runner, e.Path)
		if leaseErr != nil {
			recordSkip(skippedWorktree(e.Path, "lease_error", leaseErr))
			continue
		}
		if lease != nil {
			recordSkip(skippedWorktree(e.Path, "leased", nil))
			continue
		}
		if !e.Detached {
			recordSkip(skippedWorktree(e.Path, "not_detached", nil))
			continue
		}
		candidateLock, lockErr := worktreeReleaseLock(ctx, runner, e.Path)
		if lockErr != nil {
			recordSkip(skippedWorktree(e.Path, "release_lock_error", lockErr))
			continue
		}
		locked, lockErr := candidateLock.TryLock()
		if lockErr != nil || !locked {
			reason := "release_lock_busy"
			if lockErr != nil {
				reason = "release_lock_error"
			}
			recordSkip(skippedWorktree(e.Path, reason, lockErr))
			continue
		}
		marker, skipped := inspectReusableWorktree(ctx, runner, env, e.Path, profile.Name, opts)
		if skipped != nil {
			_ = candidateLock.Unlock()
			recordSkip(*skipped)
			continue
		}
		candidateUnfence := func() {}
		if opts.FenceExec != nil {
			candidateUnfence, lockErr = opts.FenceExec(e.Path)
			if lockErr != nil {
				skipped := skippedWorktree(e.Path, "exec_fenced", lockErr)
				if opts.ActiveExecJobs != nil {
					skipped.ActiveJobs = max(0, opts.ActiveExecJobs(e.Path))
				}
				_ = candidateLock.Unlock()
				recordSkip(skipped)
				continue
			}
		}
		wtPath, claimMarker = e.Path, marker
		res.Reused = true
		// Never wait for the repo transaction with a checkout flock held:
		// release/remove take the repo transaction before the checkout flock.
		candidateUnfence()
		_ = candidateLock.Unlock()
		break
	}
	if skippedOverflow > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("skipped_candidates capped at %d; %d additional candidates skipped", worktreeSkippedCandidatesCap, skippedOverflow))
	}

	freshAdded, phaseA, headAttached := false, true, false
	var origHeadOID, createdBranch, previousStaleOID string
	var claimOnce sync.Once
	unclaim = func() []string {
		var warnings []string
		claimOnce.Do(func() {
			if adminDir != "" {
				if err := clearWorktreeProvisionState(adminDir, token); err != nil {
					warnings = append(warnings, "could not clear provisioning state: "+err.Error())
				}
				if err := clearWorktreeProvisionLock(adminDir, token); err != nil {
					warnings = append(warnings, "could not clear provisioning lock: "+err.Error())
				}
			}
			if unfence != nil {
				unfence()
			}
			if lock != nil {
				_ = lock.Unlock()
			}
		})
		return warnings
	}
	// This defer runs before releaseGlobalLocks. Every post-add Phase A error
	// retires the empty-index checkout after closing its Windows flock handle.
	defer func() {
		if !phaseA || err == nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), worktreeCleanupTimeout)
		defer cancel()
		cleanupRunner := worktreePhaseRunner(runner)
		var cleanupErrors []error
		if headAttached && origHeadOID != "" {
			if _, e := wtRun(cleanupCtx, cleanupRunner, wtPath, "update-ref", "--no-deref", "HEAD", origHeadOID); e != nil {
				cleanupErrors = append(cleanupErrors, e)
			}
		}
		if previousStaleOID != "" {
			if _, e := wtRun(cleanupCtx, cleanupRunner, root, "update-ref", "refs/heads/"+targetBranch, previousStaleOID); e != nil {
				cleanupErrors = append(cleanupErrors, e)
			}
		} else if createdBranch != "" {
			if _, e := wtRun(cleanupCtx, cleanupRunner, root, "branch", "-D", "--", createdBranch); e != nil {
				cleanupErrors = append(cleanupErrors, e)
			}
		}
		if freshAdded && adminDir != "" {
			if e := clearFreshWorktreeAddLock(adminDir); e != nil {
				cleanupErrors = append(cleanupErrors, e)
			}
		}
		for _, warning := range unclaim() {
			cleanupErrors = append(cleanupErrors, errors.New(warning))
		}
		if freshAdded {
			if e := rollbackFreshWorktree(cleanupCtx, cleanupRunner, root, commonDir, poolRoot, wtPath, adminDir); e != nil {
				cleanupErrors = append(cleanupErrors, e)
			}
		}
		if len(cleanupErrors) > 0 {
			err = fmt.Errorf("%w; rollback of %s failed: %v", err, wtPath, errors.Join(cleanupErrors...))
		}
	}()

	// Drop all discovery locks before taking the repository transaction, then
	// re-claim the selected checkout in repo -> flock order. Fresh paths use Mkdir.
	releasePool()
	releaseRepoTx, err = wsgit.LockGitTransactionWithMeta(ctx, runner, root, opts.PoolLockMeta)
	if err != nil {
		return res, unclaim, err
	}
	if opts.RepoTxReleased != nil {
		unlock := releaseRepoTx
		releaseRepoTx = func() { unlock(); opts.RepoTxReleased() }
	}
	// A commit/merge or checkout may have changed discovery's branch facts.
	current, listErr := listWorktrees(ctx, runner, root)
	if listErr != nil {
		return res, unclaim, listErr
	}
	selectedDetached := false
	for _, entry := range current {
		if entry.Branch == "refs/heads/"+desiredBranch {
			return res, unclaim, fmt.Errorf("worktree.acquire: branch %q is checked out at %s", desiredBranch, entry.Path)
		}
		if pathsEqual(entry.Path, wtPath) {
			selectedDetached = entry.Detached
		}
	}
	if res.Reused {
		if !selectedDetached {
			return res, unclaim, fmt.Errorf("%w: selected candidate %s is no longer detached", errWorktreeCandidateChanged, wtPath)
		}
		lock, err = worktreeReleaseLock(ctx, runner, wtPath)
		if err != nil {
			return res, unclaim, err
		}
		held, lockErr := lock.TryLock()
		if lockErr != nil || !held {
			lock = nil
			return res, unclaim, fmt.Errorf("%w: selected candidate %s is busy: %v", errWorktreeCandidateChanged, wtPath, lockErr)
		}
		var skipped *worktreeSkippedCandidate
		claimMarker, skipped = inspectReusableWorktree(ctx, runner, env, wtPath, profile.Name, opts)
		if skipped != nil {
			return res, unclaim, fmt.Errorf("%w: selected candidate %s changed: %s", errWorktreeCandidateChanged, wtPath, skipped.Reason)
		}
		if opts.FenceExec != nil {
			unfence, err = opts.FenceExec(wtPath)
			if err != nil {
				return res, unclaim, fmt.Errorf("%w: %v", errWorktreeCandidateChanged, err)
			}
		}
		if afterWorktreeClaim != nil {
			afterWorktreeClaim(wtPath)
		}
	}
	if !res.Reused {
		// Orphan retirement takes only the pool lock. Hold it from Mkdir through
		// registration (including rollback on failure), in repo -> pool order.
		// Discovery never waits for the repo transaction while holding the pool.
		releaseFreshPool, err = lockWorktreePoolWithMeta(ctx, runner, root, "worktree.acquire", opts.PoolLockMeta)
		if err != nil {
			return res, unclaim, err
		}
		stem, e := wskey.Generate()
		if e != nil {
			return res, unclaim, e
		}
		wtPath = filepath.Join(poolRoot, stem)
		for _, entry := range entries {
			if pathsEqual(entry.Path, wtPath) {
				return res, unclaim, fmt.Errorf("worktree.acquire: fresh path %s is already registered", wtPath)
			}
		}
		// Git names the linked admin directory after this basename when it is
		// free. Establish ownership of both names before add: cancellation can
		// leave an admin directory before the checkout's .git file is written.
		freshAdmin := filepath.Join(commonDir, "worktrees", stem)
		if _, e := os.Lstat(freshAdmin); !errors.Is(e, os.ErrNotExist) {
			return res, unclaim, fmt.Errorf("worktree.acquire: fresh admin path %s is unavailable: %v", freshAdmin, e)
		}
		if e := os.Mkdir(wtPath, 0o755); e != nil {
			return res, unclaim, fmt.Errorf("worktree.acquire: reserve fresh path %s: %w", wtPath, e)
		}
		adminDir, freshAdded = freshAdmin, true
		if _, e := wtRun(ctx, runner, root, noSubmoduleRecurse("worktree", "add", "--detach", "--no-checkout", "--lock", wtPath, base)...); e != nil {
			// An Output wrapper can report failure after Git completed. Prefer
			// its actual registration, even if Git chose a suffixed admin name.
			if addedAdmin := wsgit.WorktreeAdminDirNoSpawn(wtPath); addedAdmin != "" {
				adminDir = addedAdmin
			}
			return res, unclaim, e
		}
		// A successful add is registered and no longer eligible for orphan
		// retirement; drop the pool lock before hooks or materialization.
		releaseFreshPool()
		releaseFreshPool = nil
		if afterFreshWorktreeAdd != nil {
			afterFreshWorktreeAdd(wtPath)
		}
	}
	res.Path = wtPath
	resolvedAdmin, resolveErr := resolveWorktreeProvisionAdmin(ctx, runner, wtPath)
	if resolveErr != nil {
		return res, unclaim, resolveErr
	}
	adminDir = resolvedAdmin
	if !res.Reused {
		flockCtx, cancel := context.WithTimeout(waitCtx, worktreeFreshFlockTimeout)
		freshLock, e := worktreeReleaseLock(flockCtx, runner, wtPath)
		if e == nil {
			var held bool
			if beforeFreshWorktreeFlockWait != nil {
				beforeFreshWorktreeFlockWait(wtPath)
			}
			held, e = freshLock.TryLockContext(flockCtx, 50*time.Millisecond)
			if e == nil && !held {
				e = context.DeadlineExceeded
			}
			if held {
				lock = freshLock
			}
		}
		cancel()
		if e != nil {
			return res, unclaim, fmt.Errorf("worktree.acquire: reserve fresh worktree: %w", e)
		}
		if opts.FenceExec != nil {
			unfence, err = opts.FenceExec(wtPath)
			if err != nil {
				return res, unclaim, err
			}
		}
	}
	origHeadOID, err = wtRun(ctx, runner, wtPath, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return res, unclaim, err
	}
	if err = writeWorktreeProvisionLock(adminDir, token); err != nil {
		return res, unclaim, err
	}
	if err = writeWorktreeProvisionState(adminDir, worktreeProvisionState{Token: token, Profile: profile.Name, Branch: desiredBranch, SessionKey: opts.PoolLockMeta.SessionKey, Reused: res.Reused}); err != nil {
		return res, unclaim, err
	}
	provision := claimMarker == nil || claimMarker.ProvisionHash != hash
	if provision {
		if err = writeWorktreeMarker(ctx, runner, wtPath, worktreeMarker{Profile: profile.Name}); err != nil {
			return res, unclaim, fmt.Errorf("worktree.acquire: record profile marker: %w", err)
		}
		res.Provisioned = true
	}
	if targetBranch != "" {
		branchExists := false
		if _, e := wtRun(ctx, runner, wtPath, "show-ref", "--verify", "--quiet", "refs/heads/"+targetBranch); e == nil {
			branchExists = true
		}
		res.TargetBranchExisted = &branchExists
		// A detached reuse candidate may point at an older or unrelated commit.
		// Resolve base in the caller's root (HEAD must not mean the candidate).
		startOID, resolveErr := wtRun(ctx, runner, root, "rev-parse", "--verify", base+"^{commit}")
		if resolveErr != nil {
			return res, unclaim, fmt.Errorf("worktree.acquire: resolve base %q: %w", base, resolveErr)
		}
		recreate := false
		if branchExists {
			if mergeRoot, _, rooted := parseImplBranchRoot(targetBranch); rooted {
				mergeRootRef := "refs/heads/" + mergeRoot
				if _, e := wtRun(ctx, runner, root, "show-ref", "--verify", "--quiet", mergeRootRef); e == nil {
					ahead, behind, e := branchDivergenceFromMergeRoot(wsgit.Client{Runner: runner}, root, mergeRoot, targetBranch)
					if e != nil {
						res.Warnings = append(res.Warnings, fmt.Sprintf("could not classify target branch %q against encoded merge root %q; it was preserved: %v", targetBranch, mergeRoot, e))
					} else if ahead == 0 && behind > 0 {
						startOID, err = wtRun(ctx, runner, root, "rev-parse", "--verify", mergeRootRef+"^{commit}")
						if err != nil {
							return res, unclaim, err
						}
						if _, err = wtRun(ctx, runner, wtPath, "update-ref", "--no-deref", "HEAD", startOID); err != nil {
							return res, unclaim, err
						}
						previousStaleOID, err = wtRun(ctx, runner, root, "rev-parse", "--verify", "refs/heads/"+targetBranch)
						if err != nil {
							return res, unclaim, err
						}
						if err = deleteStaleTargetBranch(ctx, runner, wtPath, targetBranch); err != nil {
							return res, unclaim, fmt.Errorf("worktree.acquire: delete stale target branch %q without force: %w", targetBranch, err)
						}
						recreate = true
					}
				}
			}
		}
		if !branchExists || recreate {
			if _, err = wtRun(ctx, runner, wtPath, "branch", "--", targetBranch, startOID); err != nil {
				return res, unclaim, err
			}
			createdBranch = targetBranch
		}
	}
	if _, err = wtRun(ctx, runner, wtPath, "symbolic-ref", "HEAD", "refs/heads/"+desiredBranch); err != nil {
		return res, unclaim, err
	}
	headAttached = true
	phaseA = false
	releaseGlobalLocks()
	if afterWorktreePhaseA != nil {
		afterWorktreePhaseA(wtPath)
	}
	phaseBCtx, cancelPhaseB, disconnectedTimeout := derivePhaseBContext(waitCtx)
	defer cancelPhaseB()
	phaseRunner := worktreePhaseRunner(runner)
	err = materializeWorktree(phaseBCtx, phaseRunner, env, root, base, targetBranch, profile, poolRoot, wtPath, provision, &res)
	cancelPhaseB()
	if err != nil {
		if disconnectedTimeout.Load() {
			err = fmt.Errorf("worktree.acquire: exceeded disconnect finish timeout %s: %w", worktreeDisconnectFinishTimeout, err)
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), worktreeCleanupTimeout)
		defer cancel()
		var failure *worktreeHookFailure
		var boardFailure *worktreeBoardFailure
		switch {
		case !disconnectedTimeout.Load() && errors.As(err, &boardFailure):
			if e := releaseHygiene(cleanupCtx, phaseRunner, wtPath, profile.Definition.Preserve); e != nil {
				err = fmt.Errorf("%w; returning the worktree to the pool also failed: %v", err, e)
			}
		default:
			if disconnectedTimeout.Load() || !errors.As(err, &failure) {
				failure = &worktreeHookFailure{Run: worktreeHookRun{Point: "provision", Scope: string(profile.Scope), ExitCode: -1}, Cause: err}
			}
			err = quarantineWorktree(cleanupCtx, phaseRunner, root, poolRoot, wtPath, profile, failure)
		}
		return res, unclaim, err
	}
	return res, unclaim, nil
}

func rollbackFreshWorktree(ctx context.Context, runner wsgit.Runner, root, commonDir, poolRoot, wtPath, adminDir string) error {
	_, removeErr := wtRun(ctx, runner, root, "worktree", "remove", "--force", "--force", wtPath)
	gone := func(p string) bool {
		if p == "" {
			return true
		}
		_, err := os.Lstat(p)
		return errors.Is(err, os.ErrNotExist)
	}
	if gone(wtPath) && gone(adminDir) {
		return nil
	}
	// Git may unregister without deleting the directory. Restrict fallback to
	// this fresh pool child and its linked admin child; never prune other trees.
	if ctx.Err() == nil && !pathsEqual(poolRoot, wtPath) && pathUnder(poolRoot, wtPath) && adminDir != "" && !pathsEqual(filepath.Join(commonDir, "worktrees"), adminDir) && pathUnder(filepath.Join(commonDir, "worktrees"), adminDir) {
		if present, provisioning, _, reason, err := inspectWorktreeGitLock(adminDir); err == nil && (!present || provisioning || reason == "") {
			pathErr := os.RemoveAll(wtPath)
			adminErr := os.RemoveAll(adminDir)
			if pathErr == nil && adminErr == nil && gone(wtPath) && gone(adminDir) {
				return nil
			}
			return fmt.Errorf("remove fresh worktree %s: %v", wtPath, errors.Join(removeErr, pathErr, adminErr))
		}
	}
	return fmt.Errorf("remove fresh worktree %s (admin directory %s remains or could not be verified): %v", wtPath, adminDir, removeErr)
}

type worktreeBoardFailure struct{ message string }

func (f *worktreeBoardFailure) Error() string { return f.message }

func materializeWorktree(ctx context.Context, runner wsgit.Runner, env []string, root, base, targetBranch string, profile resolvedWorktreeProfile, poolRoot, wtPath string, provision bool, res *worktreeAcquireResult) error {
	def := profile.Definition
	if provision {
		if res.Reused {
			if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("-c", "core.longPaths=true", "reset", "--hard")...); err != nil {
				return err
			}
		} else if def.Sparse != nil {
			if _, err := wtRun(ctx, runner, wtPath, noSubmoduleRecurse("read-tree", "--empty")...); err != nil {
				return err
			}
		}
		if err := applyDeclaredSparse(ctx, runner, env, wtPath, def.Sparse); err != nil {
			return err
		}
	}
	if err := worktreeHygiene(ctx, runner, wtPath, def.Preserve); err != nil {
		return err
	}
	res.readCheckoutFacts(ctx, runner, root, wtPath, base, targetBranch)
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, statErr := os.Stat(filepath.Join(wtPath, ".gitmodules")); statErr == nil {
		if _, err := wtRun(ctx, runner, wtPath, "submodule", "update", "--init", "--recursive"); err != nil {
			return fmt.Errorf("submodule sync failed: %w", err)
		}
	}
	hookEnv := worktreeHookEnv{WorktreeDir: wtPath, Base: base, TargetBranch: targetBranch, Environ: env}
	if hookEnv.TargetBranch == "" {
		hookEnv.TargetBranch = base
	}
	var hooks worktreeProfileHooks
	if def.Hooks != nil {
		hooks = *def.Hooks
	}
	if provision {
		runs, failure := runWorktreeHooks(ctx, worktreeHookPostProvision, hooks.PostProvision, profile.Scope, hookEnv)
		res.Hooks = append(res.Hooks, runs...)
		if failure != nil {
			return failure
		}
		if len(runs) > 0 {
			paths, err := unpreservedIgnoredPaths(ctx, runner, wtPath, def.Preserve)
			if err != nil {
				return fmt.Errorf("could not check post_provision outputs against preserve: %w", err)
			}
			if len(paths) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("post_provision created ignored paths that preserve does not cover, so the next acquire's hygiene deletes them: %s; add them to profile %q's preserve if they must persist", strings.Join(paths, ", "), profile.Name))
			}
		}
		if err := writeWorktreeMarker(ctx, runner, wtPath, worktreeMarker{Profile: profile.Name, ProvisionHash: def.provisionHash()}); err != nil {
			return fmt.Errorf("worktree.acquire: record profile marker: %w", err)
		}
	}
	runs, failure := runWorktreeHooks(ctx, worktreeHookPostAcquire, hooks.PostAcquire, profile.Scope, hookEnv)
	res.Hooks = append(res.Hooks, runs...)
	if failure != nil {
		return failure
	}
	if err := checkTicketBoardVisible(ctx, runner, wtPath); err != nil {
		return &worktreeBoardFailure{message: fmt.Sprintf("worktree.acquire: profile %q leaves %s hidden in %s (%v); a worker could not record its ticket result there. Fix the profile's sparse (or the hook that narrows it) so %s stays checked out", profile.Name, wsdoc.TicketsDir, wtPath, err, wsdoc.TicketsDir)}
	}
	return ctx.Err()
}
