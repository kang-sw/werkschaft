package mcp

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// startSidePass validates even a backed-off or resumed root. A replacement
// invalidates both the open stream and any project queued from that stream.
func (c *sessionSideCursor) startSidePass(root string, now time.Time, bypass bool) (bool, error) {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		c.reset()
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if c.dir != nil {
		opened, statErr := c.dir.Stat()
		if statErr != nil || !os.SameFile(info, opened) {
			c.reset()
		}
	}
	if bypass {
		c.retryAt = time.Time{}
	}
	if now.Before(c.retryAt) {
		return false, nil
	}
	if c.dir == nil {
		c.dir, err = os.Open(root)
		if err != nil {
			c.reset()
			return false, err
		}
		opened, statErr := c.dir.Stat()
		if statErr != nil || !os.SameFile(info, opened) {
			c.reset()
			return false, statErr
		}
	}
	return true, nil
}

func (c *sessionSideCursor) finishSideCycle(now time.Time) {
	progress := c.progress
	c.reset()
	if !progress {
		c.retryAt = now.Add(12 * time.Hour)
	}
}

func (db *sessionDB) gcLocalSide(ctx context.Context, now, cutoff time.Time, explicit map[string]bool, stores *wsdostate.DoStateStores, approve func([]string) error, recheck func(string) bool) error {
	c := &db.gcProjects
	root := filepath.Join(db.dirs.cacheRoot(), "proj")
	ready, err := c.startSidePass(root, now, len(explicit) != 0)
	if err != nil || !ready {
		return err
	}
	var failures error
	scopes := 0
	for projects := 0; projects < 32 && scopes < 512; projects++ {
		if err := ctx.Err(); err != nil {
			c.reset()
			return err
		}
		if c.project == "" {
			entries, err := c.dir.ReadDir(1)
			if err == io.EOF {
				c.finishSideCycle(now)
				return failures
			}
			if err != nil {
				c.reset()
				return errors.Join(failures, err)
			}
			if len(entries) == 0 {
				continue
			}
			if !entries[0].IsDir() {
				continue
			}
			c.project = entries[0].Name()
		}
		dir := filepath.Join(root, c.project)
		// Recheck the queued project on every pass, before any registry access.
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			c.project, c.after = "", ""
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				failures = errors.Join(failures, err)
			}
			continue
		}
		for scopes < 512 {
			if err := ctx.Err(); err != nil {
				c.reset()
				return err
			}
			limit := min(64, 512-scopes)
			page, err := stores.LocalSessionPage(ctx, dir, c.after, limit)
			if err != nil {
				// Consume a broken project rather than restarting at it each pass.
				failures = errors.Join(failures, err)
				c.project, c.after = "", ""
				break
			}
			if len(page) == 0 {
				c.project, c.after = "", ""
				break
			}
			scopes += len(page)
			c.after = page[len(page)-1].Key
			var keys []string
			for _, age := range page {
				if explicit[age.Key] || age.UpdatedMS < cutoff.UnixMilli() {
					keys = append(keys, age.Key)
				}
			}
			if len(keys) == 0 {
				if len(page) < limit {
					c.project, c.after = "", ""
					break
				}
				continue
			}
			if err := approve(keys); err != nil {
				c.reset()
				return errors.Join(failures, err)
			}
			if !c.sameSideRoot(root) {
				return failures
			}
			current, statErr := os.Lstat(dir)
			if statErr != nil || !current.IsDir() || !os.SameFile(info, current) {
				if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
					failures = errors.Join(failures, statErr)
				}
				c.project, c.after = "", ""
				break
			}
			var approved []wsdostate.LocalSessionAge
			for _, age := range page {
				if (explicit[age.Key] || age.UpdatedMS < cutoff.UnixMilli()) && recheck(age.Key) {
					approved = append(approved, age)
				}
			}
			// No callbacks or session DB locks run within the do-state operation.
			n, err := stores.PruneLocalSessions(ctx, dir, approved)
			if err != nil {
				failures = errors.Join(failures, err)
				c.project, c.after = "", ""
				break
			}
			c.progress = c.progress || n > 0
			if len(page) < limit {
				c.project, c.after = "", ""
				break
			}
		}
	}
	return failures
}

func (db *sessionDB) gcHistorySide(ctx context.Context, now, cutoff time.Time, bypass bool, approve func([]string) error, permitted func(string) bool) error {
	return db.gcHistorySideRemove(ctx, now, cutoff, bypass, approve, permitted, os.RemoveAll)
}

// Pass-local removal seam keeps fault injection independent of other instances.
func (db *sessionDB) gcHistorySideRemove(ctx context.Context, now, cutoff time.Time, bypass bool, approve func([]string) error, permitted func(string) bool, remove func(string) error) error {
	c := &db.gcHistory
	root := filepath.Join(db.dirs.cacheRoot(), wsmailbox.HistoryDirName)
	ready, err := c.startSidePass(root, now, bypass)
	if err != nil || !ready {
		return err
	}
	entries, readErr := c.dir.ReadDir(512)
	if readErr != nil && readErr != io.EOF {
		c.reset()
		return readErr
	}
	var keys []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			c.reset()
			return err
		}
		if !entry.IsDir() || !sessionKeyFilenamePattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.IsDir() && info.ModTime().Before(cutoff) {
			keys = append(keys, entry.Name())
		}
	}
	var failures error
	for len(keys) > 0 {
		n := min(64, len(keys))
		group := keys[:n]
		keys = keys[n:]
		if err := approve(group); err != nil {
			c.reset()
			return errors.Join(failures, err)
		}
		if !c.sameSideRoot(root) {
			return failures
		}
		for _, key := range group {
			if err := ctx.Err(); err != nil {
				c.reset()
				return errors.Join(failures, err)
			}
			// Filter permissions before file I/O, then revalidate SQL just before removal.
			if !permitted(key) {
				continue
			}
			path := filepath.Join(root, key)
			info, err := os.Lstat(path)
			if err == nil && info.IsDir() && info.ModTime().Before(cutoff) && db.gcSideAbsent(ctx, key) {
				if err := remove(path); err != nil {
					failures = errors.Join(failures, err)
					continue
				}
				c.progress = true
			}
		}
	}
	if readErr == io.EOF || len(entries) < 512 {
		c.finishSideCycle(now)
	}
	return failures
}

// sameSideRoot fails closed if a policy callback replaced or redirected a root.
// It never opens the replacement as part of the current approval batch.
func (c *sessionSideCursor) sameSideRoot(root string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || c.dir == nil {
		c.reset()
		return false
	}
	opened, err := c.dir.Stat()
	if err != nil || !os.SameFile(info, opened) {
		c.reset()
		return false
	}
	return true
}
