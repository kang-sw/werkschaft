package wslockremote

import (
	"context"
	"fmt"
	"io"
	"path"
)

// FetchPaths always uses the Go tar receiver, including when rsync is present.
// It overwrites and adds at the same relative path, never deleting local extras.
func FetchPaths(ctx context.Context, op Opener, localRoot string, paths []string) error {
	root, err := canonicalRoot(localRoot)
	if err != nil {
		return err
	}
	for _, name := range paths {
		name, err := ValidateRelPath(name)
		if err != nil {
			return err
		}
		if err := fetchPath(ctx, op, root, name); err != nil {
			return fmt.Errorf("fetch %q: %w", name, err)
		}
	}
	return nil
}
func fetchPath(ctx context.Context, op Opener, root, name string) (err error) {
	if _, err := checkedPath(root, name, true); err != nil {
		return err
	}
	ch, err := op.Open(ctx, "tar_pull", nil, name)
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

func serveTarPull(ctx context.Context, ch *Channel, root, name string) error {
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
	} else if !i.Mode().IsRegular() {
		return fmt.Errorf("fetch path %q must be a regular file or directory", name)
	}
	e, err := describe(root, name, i)
	if err != nil {
		return err
	}
	entries = append([]entry{e}, entries...)
	// The subtree pre-scan above enforces the narrower fetch boundary; writer
	// validation is repeated inline to catch source changes during streaming.
	if err := writeTar(ctx, ch, root, entries, nil); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, ch)
	return err
}
