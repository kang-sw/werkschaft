package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/kang-sw/devenv/internal/wslock"
)

// ErrFetchMissing is returned only for an explicit tar_pull missing reply.
var ErrFetchMissing = errors.New("remote fetch path missing")

// FetchPaths always uses the Go tar receiver, including when rsync is present.
// It overwrites and adds at the same relative path, never deleting local extras.
func FetchPaths(ctx context.Context, op Opener, localRoot string, paths []string) error {
	status := FetchPathsStatus(ctx, op, localRoot, paths)
	if status.Error != "" {
		return errors.New(status.Error)
	}
	if len(status.Missing) > 0 {
		return fmt.Errorf("%w: %v", ErrFetchMissing, status.Missing)
	}
	return nil
}

// FetchPathsStatus attempts every declared path and retains the payload's result
// separately. Only explicit missing replies count as missing paths.
func FetchPathsStatus(ctx context.Context, op Opener, localRoot string, paths []string) wslock.FetchStatus {
	return FetchPathsStatusTo(ctx, op, localRoot, paths, "")
}

// FetchPathsStatusTo extracts under a confined local directory prefix.
func FetchPathsStatusTo(ctx context.Context, op Opener, localRoot string, paths []string, dest string) wslock.FetchStatus {
	return FetchPathsStatusToWithFilters(ctx, op, localRoot, paths, dest, FetchFilters{})
}

// FetchPathsStatusWithFilters fetches declared paths with server-side filters.
// Non-empty filters require a ControlOpener and fail closed without one.
func FetchPathsStatusWithFilters(ctx context.Context, op Opener, localRoot string, paths []string, filters FetchFilters) wslock.FetchStatus {
	return FetchPathsStatusToWithFilters(ctx, op, localRoot, paths, "", filters)
}

// FetchPathsStatusToWithFilters combines a confined destination prefix with
// server-side Includes/Excludes filters applied before packing files.
func FetchPathsStatusToWithFilters(ctx context.Context, op Opener, localRoot string, paths []string, dest string, filters FetchFilters) wslock.FetchStatus {
	dest = NormalizeFetchDest(dest)
	status := wslock.FetchStatus{Dest: dest, State: wslock.FetchSkipped, Fetched: []string{}, Missing: []string{}}
	if err := filters.Validate(); err != nil {
		status.State, status.Error = wslock.FetchFailed, err.Error()
		return status
	}
	if len(paths) == 0 {
		return status
	}
	status.State = wslock.FetchOK
	if !filters.Empty() {
		if err := filters.Validate(); err != nil {
			status.State, status.Error = wslock.FetchFailed, err.Error()
			return status
		}
		if _, ok := op.(ControlOpener); !ok {
			status.State, status.Error = wslock.FetchFailed, "remote opener does not support fetch filters"
			return status
		}
	}
	root, err := canonicalRoot(localRoot)
	if err != nil {
		status.State, status.Error = wslock.FetchFailed, err.Error()
		return status
	}
	if dest != "" {
		root, err = ensureDir(root, dest)
		if err != nil {
			status.State, status.Error = wslock.FetchFailed, err.Error()
			return status
		}
	}
	var failures []error
	for _, name := range paths {
		name, err := ValidateRelPath(name)
		if err == nil {
			err = fetchPath(ctx, op, root, name, filters)
		}
		switch {
		case errors.Is(err, ErrFetchMissing):
			status.Missing = append(status.Missing, name)
		case err != nil:
			failures = append(failures, fmt.Errorf("fetch %q: %w", name, err))
		default:
			status.Fetched = append(status.Fetched, name)
		}
	}
	if len(status.Missing) > 0 {
		status.State = wslock.FetchPartial
	}
	if len(failures) > 0 {
		status.State, status.Error = wslock.FetchFailed, errors.Join(failures...).Error()
	}
	return status
}

func fetchPath(ctx context.Context, op Opener, root, name string, filters FetchFilters) (err error) {
	if _, err := checkedPath(root, name, true); err != nil {
		return err
	}
	var ch *Channel
	if !filters.Empty() {
		ch, err = op.(ControlOpener).OpenControl(ctx, Control{
			Type:     ControlOpen,
			Kind:     "tar_pull",
			Path:     name,
			Includes: filters.Includes,
			Excludes: filters.Excludes,
		})
	} else {
		ch, err = op.Open(ctx, "tar_pull", nil, name)
	}
	if err != nil {
		return err
	}
	defer abortOnCancel(ctx, ch)()
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		}
	}()
	if err := ch.CloseWrite(); err != nil {
		return err
	}
	if err := applyTar(ctx, root, ch, name, nil, nil); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, ch)
	return err
}

func serveTarPull(ctx context.Context, ch *Channel, root, name string, filters FetchFilters) error {
	if err := filters.Validate(); err != nil {
		return err
	}
	p, i, err := safeInfo(root, name)
	if err != nil {
		return err
	}
	var entries []entry
	if i.IsDir() {
		entries, err = scanTree(ctx, p, nil, true)
		if err != nil {
			return err
		}
		for j := range entries {
			entries[j].Path = path.Join(name, entries[j].Path)
		}
		e, err := describe(root, name, i)
		if err != nil {
			return err
		}
		entries = append([]entry{e}, entries...)
		if !filters.Empty() {
			entries = filterTarPullEntries(name, entries, filters)
		}
	} else if !i.Mode().IsRegular() {
		return fmt.Errorf("fetch path %q must be a regular file or directory", name)
	} else if filters.Empty() || filters.Match(name, name) {
		e, err := describe(root, name, i)
		if err != nil {
			return err
		}
		entries = []entry{e}
	}
	// The subtree pre-scan above enforces the narrower fetch boundary and filter
	// selection before writeTar opens any regular file; writer validation is
	// repeated inline to catch source changes during streaming.
	if err := writeTar(ctx, ch, root, entries, nil); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, ch)
	return err
}

// ValidateFetchDest keeps destination prefixes local to remote fetch requests.
// The root-naming forms "." and "./" pass like the empty prefix, but a caller
// that named any destination still needs the profile and fetch paths.
func ValidateFetchDest(profile string, paths []string, dest string) error {
	if dest == "" {
		return nil
	}
	if profile == "" || len(paths) == 0 {
		return fmt.Errorf("fetch_dest requires a remote profile and fetch_paths")
	}
	if NormalizeFetchDest(dest) == "" {
		return nil
	}
	if _, err := ValidateRelPath(dest); err != nil {
		return fmt.Errorf("fetch_dest: %w", err)
	}
	return nil
}

// NormalizeFetchDest maps the root-naming fetch destinations "." and "./" to
// the empty worktree-root prefix. Every other value is returned unchanged for
// ValidateFetchDest to accept or refuse; traversal, absolute and backslash
// forms never normalize.
func NormalizeFetchDest(dest string) string {
	if dest == "." || dest == "./" {
		return ""
	}
	return dest
}
