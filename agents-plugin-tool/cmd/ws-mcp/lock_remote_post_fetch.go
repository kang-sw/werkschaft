package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remotePostFetchEnabled(s wslockremote.Control) bool {
	return s.DiskGuard != nil && s.DiskGuard.PostFetchCleanup
}

// Both ends check the complete declared multiset, including duplicate paths.
func remoteFetchSucceeded(paths []string, status wslock.FetchStatus) bool {
	return len(paths) > 0 && status.State == wslock.FetchOK && status.Error == "" &&
		len(status.Missing) == 0 && remoteFetchPathsMatch(paths, status.Fetched)
}

func remoteFetchPathsMatch(paths, fetched []string) bool {
	if len(paths) != len(fetched) {
		return false
	}
	counts := make(map[string]int, len(paths))
	for _, name := range paths {
		name, err := wslockremote.ValidateRelPath(name)
		if err != nil {
			return false
		}
		counts[name]++
	}
	for _, name := range fetched {
		name, err := wslockremote.ValidateRelPath(name)
		if err != nil || counts[name] == 0 {
			return false
		}
		counts[name]--
	}
	return true
}

type remotePostFetchState struct {
	channels             map[uint32]struct{}
	acknowledged, joined bool
	requests             int
	fetched              []string
	err                  error
}

func (r *remoteRun) beginPostFetchLocked(req wslockremote.Control) {
	r.postFetch.requests++
	if r.postFetch.channels == nil {
		r.postFetch.channels = make(map[uint32]struct{})
	}
	// Track each open once, under r.mu and bounded by the declared fetch count.
	// Even successful transfers cannot make duplicate or extra opens eligible.
	_, duplicate := r.postFetch.channels[req.Channel]
	if duplicate || len(r.postFetch.channels) >= len(r.start.Fetch) {
		if r.postFetch.err == nil {
			r.postFetch.err = errors.New("duplicate or extra tar_pull channel")
		}
		return
	}
	r.postFetch.channels[req.Channel] = struct{}{}
}

func (r *remoteRun) recordPostFetch(req wslockremote.Control, fetched bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil && !fetched {
		err = errors.New("tar_pull did not send a complete successful archive (missing or uncertain fetch)")
	}
	name, pathErr := wslockremote.ValidateRelPath(req.Path)
	if err == nil {
		err = pathErr
	}
	if err == nil && len(r.postFetch.fetched) >= len(r.start.Fetch) {
		err = errors.New("tar_pull exceeds declared fetch path count")
	}
	if err != nil {
		if r.postFetch.err == nil {
			r.postFetch.err = fmt.Errorf("fetch %q: %w", req.Path, err)
		}
		return
	}
	r.postFetch.fetched = append(r.postFetch.fetched, name)
}

// Called only after runLockControllerCore returns: its own lease must already
// have been released. Never exclude the caller's record from the later snapshot;
// a retained or uncertain release is itself a reason to preserve the workspace.
func (r *remoteRun) postFetchPreserveReason(failure, retained error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var reasons []error
	if failure != nil || retained != nil || r.protocolErr != nil || r.transferErr != nil {
		reasons = append(reasons, fmt.Errorf("worker result or release uncertain: %w",
			errors.Join(failure, retained, r.protocolErr, r.transferErr)))
	}
	select {
	case <-r.stop:
		reasons = append(reasons, errors.New("run cancelled"))
	default:
	}
	if err := r.ctx.Err(); err != nil {
		reasons = append(reasons, err)
	}
	if err := r.c.Err(); err != nil {
		reasons = append(reasons, err)
	}
	if r.outcome != wslock.OutcomePass && r.outcome != wslock.OutcomeFail {
		reasons = append(reasons, fmt.Errorf("ineligible run outcome %q", r.outcome))
	}
	if !r.postFetch.acknowledged {
		reasons = append(reasons, errors.New("missing successful retrieval acknowledgement"))
	}
	if len(r.start.Fetch) == 0 {
		reasons = append(reasons, errors.New("no declared fetch paths"))
	}
	if !r.postFetch.joined || r.phase != "fetching-draining" {
		reasons = append(reasons, errors.New("fetch window not finished and joined"))
	}
	if r.postFetch.err != nil {
		reasons = append(reasons, r.postFetch.err)
	}
	if len(r.postFetch.channels) != len(r.start.Fetch) {
		reasons = append(reasons, errors.New("fetch stream completion uncertain"))
	}
	if r.postFetch.requests != len(r.start.Fetch) ||
		!remoteFetchPathsMatch(r.start.Fetch, r.postFetch.fetched) {
		reasons = append(reasons, errors.New("successful tar_pull transfers do not cover declared fetch paths"))
	}
	return errors.Join(reasons...)
}

// Type-5 workspace/lock identities are captured while the worker owns the claim,
// before any sync or payload uses the workspace. A later path lookup alone cannot
// establish which generation was retrieved.
type remotePostFetchWorkspace struct {
	ancestry                  map[string]remotePruneFileID
	path                      string
	workspace, claim, payload remotePruneFileID
}

func captureRemotePostFetchWorkspace(s wslockremote.Control, path string, claim *remoteWorkspaceClaim) (remotePostFetchWorkspace, error) {
	w := remotePostFetchWorkspace{path: path}
	if claim == nil || claim.claim == nil {
		return w, errors.New("incremental workspace claim absent")
	}
	if err := remotePruneConfined(s.RemoteRoot, path); err != nil {
		return w, err
	}
	var err error
	_, w.workspace, err = remotePruneLstatIdentity(path)
	if err != nil {
		return w, err
	}
	claimPath, payloadPath := remoteClaimPaths(s)
	if w.claim, err = remotePostFetchRegularIdentity(claimPath); err != nil {
		return w, err
	}
	w.payload, err = remotePostFetchRegularIdentity(payloadPath)
	if err != nil {
		return w, err
	}
	w.ancestry = make(map[string]remotePruneFileID)
	for _, dir := range []string{s.RemoteRoot, filepath.Join(s.RemoteRoot, "Projects"), filepath.Dir(path), filepath.Dir(claimPath)} {
		_, id, err := remotePruneLstatIdentity(dir)
		if err != nil {
			return w, err
		}
		w.ancestry[dir] = id
	}
	return w, nil
}

func remotePostFetchHeldIdentity(f *os.File, want remotePruneFileID) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Use the held handle's metadata and the eager no-follow identity helper;
	// os.SameFile would reopen Windows paths with incompatible sharing.
	if !info.Mode().IsRegular() || !remotePruneSameIdentity(f.Name(), info, want) {
		return fmt.Errorf("held cleanup lock identity changed: %q", f.Name())
	}
	return nil
}

func remotePostFetchRegularIdentity(path string) (remotePruneFileID, error) {
	info, id, err := remotePruneLstatIdentity(path)
	if err != nil {
		return remotePruneFileID{}, err
	}
	if !info.Mode().IsRegular() || wslockremote.IsReparsePoint(path, info) {
		return remotePruneFileID{}, fmt.Errorf("unsafe cleanup lock %q", path)
	}
	return id, nil
}

func remotePostFetchRecheck(root, path string, id remotePruneFileID) error {
	if err := remotePruneConfined(root, path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !remotePruneSameIdentity(path, info, id) {
		return fmt.Errorf("workspace identity changed: %q", path)
	}
	return nil
}

// Snapshot and Remove are narrow deterministic seams; production uses the native
// all-lane snapshot and removes only this quarantined workspace, never a sweep.
type remotePostFetchDeps struct {
	Snapshot func() (map[string]bool, error)
	Remove   func(string) error
	// Check revalidates cancellation/result evidence at the rename boundary.
	Check func() error
}

func cleanupRemotePostFetch(ctx context.Context, s wslockremote.Control, lockRoot string, claim *remoteWorkspaceClaim, w remotePostFetchWorkspace, deps remotePostFetchDeps) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !remotePostFetchEnabled(s) || s.Mode == wslockremote.ModeHold || s.SyncMode == wslockremote.SyncModeEphemeral {
		return errors.New("workspace is not eligible for opt-in incremental cleanup")
	}
	expected := filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane)
	if w.path != expected || len(w.ancestry) != 4 || claim == nil || claim.claim == nil {
		return errors.New("incremental workspace claim or captured identity absent")
	}
	if err := remotePostFetchRecheck(s.RemoteRoot, w.path, w.workspace); err != nil {
		return err
	}
	if _, err := remoteWorkspaceSidecar(s); err != nil {
		return err
	}
	claimPath, payloadPath := remoteClaimPaths(s)
	for path, id := range map[string]remotePruneFileID{claimPath: w.claim, payloadPath: w.payload} {
		current, err := remotePostFetchRegularIdentity(path)
		if err != nil || current != id {
			return fmt.Errorf("workspace lock identity changed: %q: %v", path, err)
		}
	}
	// Re-take the payload lock while keeping the worker claim. An orphaned
	// descendant that still owns the payload lock makes cleanup ineligible.
	if claim.probe == nil {
		probe, err := remoteClaimLock(payloadPath, false)
		if err != nil {
			return err
		}
		claim.probe = probe
	}
	gatePath := filepath.Join(s.RemoteRoot, ".ws-prune-admission.lock")
	gateID, err := remotePostFetchRegularIdentity(gatePath)
	if err != nil {
		return err
	}
	// remoteClaimLock uses the same flock/LockFileEx range as admission,
	// but opens without following a final symlink or reparse point.
	gate, err := remoteClaimLock(gatePath, false)
	if err != nil {
		return fmt.Errorf("cleanup admission unavailable: %w", err)
	}
	defer gate.Close()
	current, err := remotePostFetchRegularIdentity(gatePath)
	if err != nil || current != gateID {
		return fmt.Errorf("cleanup admission identity changed: %v", err)
	}
	snapshot := deps.Snapshot
	if snapshot == nil {
		snapshot = func() (map[string]bool, error) { return remotePostFetchLive(ctx, lockRoot) }
	}
	live, err := snapshot()
	if err != nil {
		return err
	}
	id := remoteWorkspaceID(s.Project, s.WorktreeKey+"__"+s.Lane)
	for other, busy := range live {
		if busy && strings.EqualFold(other, id) {
			return errors.New("active hold or queued/active sibling references workspace")
		}
	}
	trash := filepath.Join(filepath.Dir(w.path), ".ws-prune-trash")
	if err := os.Mkdir(trash, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := remotePruneConfined(s.RemoteRoot, trash); err != nil {
		return err
	}
	_, trashID, err := remotePruneLstatIdentity(trash)
	if err != nil {
		return err
	}
	if err := remotePostFetchRecheck(s.RemoteRoot, w.path, w.workspace); err != nil {
		return err
	}
	if err := remotePostFetchRecheck(s.RemoteRoot, trash, trashID); err != nil {
		return err
	}
	for dir, id := range w.ancestry {
		if err := remotePruneSafeRoot(dir); err != nil {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil || !remotePruneSameIdentity(dir, info, id) {
			return fmt.Errorf("cleanup ancestor identity changed: %q: %v", dir, err)
		}
	}
	for path, id := range map[string]remotePruneFileID{claimPath: w.claim, payloadPath: w.payload, gatePath: gateID} {
		current, err := remotePostFetchRegularIdentity(path)
		if err != nil || current != id {
			return fmt.Errorf("cleanup lock identity changed: %q: %v", path, err)
		}
	}
	if err := remotePostFetchHeldIdentity(claim.claim, w.claim); err != nil {
		return err
	}
	if err := remotePostFetchHeldIdentity(claim.probe, w.payload); err != nil {
		return err
	}
	if deps.Check != nil {
		if err := deps.Check(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	destination := filepath.Join(trash, uuid.NewString())
	if err := os.Rename(w.path, destination); err != nil {
		return err
	}
	// New publishers may now create a fresh workspace at the old name. Recursive
	// removal never holds up admission, and never follows a replacement target.
	if err := gate.Close(); err != nil {
		return err
	}
	if err := remotePostFetchRecheck(s.RemoteRoot, destination, w.workspace); err != nil {
		return err
	}
	remove := deps.Remove
	if remove == nil {
		remove = os.RemoveAll
	}
	if err := remove(destination); err != nil {
		return fmt.Errorf("workspace quarantined at %q; removal failed: %w", destination, err)
	}
	return nil
}

// remotePostFetchLive uses the workspace lane carried in each record, independent
// of queue fallback. Actual directory names also cover case aliases on
// case-sensitive hosts; symlinks, reparse points and replaced lanes refuse cleanup.
func remotePostFetchLive(ctx context.Context, lockRoot string) (map[string]bool, error) {
	if err := remotePruneSafeRoot(lockRoot); err != nil {
		return nil, err
	}
	_, rootID, err := remotePruneLstatIdentity(lockRoot)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(lockRoot)
	if err != nil {
		return nil, err
	}
	live := make(map[string]bool)
	for _, entry := range entries {
		if wslock.ValidateLane(entry.Name()) != nil {
			continue
		}
		dir := filepath.Join(lockRoot, entry.Name())
		info, id, err := remotePruneLstatIdentity(dir)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(dir, info) {
			return nil, fmt.Errorf("unsafe cleanup snapshot lane %q", dir)
		}
		if !info.IsDir() {
			continue
		}
		l, err := wslock.New(dir, wslock.Options{})
		if err != nil {
			return nil, err
		}
		snap, snapshotErr := l.Snapshot(ctx)
		closeErr := l.Close()
		info, statErr := os.Lstat(dir)
		if err := errors.Join(snapshotErr, closeErr, statErr); err != nil {
			return nil, err
		}
		if !remotePruneSameIdentity(dir, info, id) {
			return nil, fmt.Errorf("cleanup snapshot lane identity changed: %q", dir)
		}
		for _, a := range snap.Attempts {
			w := a.Workspace
			if w == nil || wslock.ValidateLane(w.Project) != nil || wslock.ValidateLane(w.WorktreeKey) != nil || wslock.ValidateLane(w.Lane) != nil {
				return nil, fmt.Errorf("cleanup skipped: lock record %s lacks workspace identity", a.ID)
			}
			live[remoteWorkspaceID(w.Project, w.WorktreeKey+"__"+w.Lane)] = true
		}
	}
	info, err := os.Lstat(lockRoot)
	if err != nil {
		return nil, err
	}
	if !remotePruneSameIdentity(lockRoot, info, rootID) {
		return nil, errors.New("cleanup snapshot lock root identity changed")
	}
	return live, ctx.Err()
}
