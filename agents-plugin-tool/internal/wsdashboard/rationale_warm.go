package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// rationaleWarmDelay is how long the post-boot rationale cache warm-up waits
// after the initial index refresh (30–60s past boot, (3846)), so the cold
// backfill never competes with daemon startup or session restoration I/O.
var rationaleWarmDelay = 45 * time.Second

// rationaleWarmer is the part of *wsrationalecache.Manager the daemon drives;
// tests substitute a recording wrapper through DaemonOptions.rationaleWarmer.
type rationaleWarmer interface {
	Warm(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error
	EnableLazyBackfill()
	Close() error
}

// startRationaleWarm prepares the warm-up's join channel and cancel before
// Serve starts (a Serve failure calls Close from its own goroutine, and Close
// reads them), then runs the warm-up. It does nothing without a cache.
func (d *Daemon) startRationaleWarm(opts DaemonOptions) {
	var warmer rationaleWarmer
	if opts.RationaleCache != nil {
		warmer = opts.RationaleCache
	}
	if opts.rationaleWarmer != nil {
		warmer = opts.rationaleWarmer
	}
	if warmer == nil {
		return
	}
	runner := opts.rationaleRunner
	if runner == nil {
		// Whole-tree kill on cancel (Windows git children included).
		runner = wsgit.ExecRunner{Output: gitbatch.RunOutput, Stream: gitbatch.RunStream}
	}
	after := opts.rationaleWarmAfter
	if after == nil {
		after = time.After
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.rationaleCache = warmer
	d.rationaleWarmCancel = cancel
	d.rationaleWarmDone = make(chan struct{})
	go d.rationaleWarm(ctx, runner, after)
}

// rationaleWarm is the single-flight, one-clone-at-a-time post-boot warm-up.
// It waits for the initial refresh and then rationaleWarmDelay (both yield to
// d.stop), warms each distinct indexed or stored repository clone in turn,
// and only then lets later queries start lazy backfills: hosted queries before
// the pass only fall back to the bounded scan, keeping the post-boot I/O delay
// intact. Every per-clone failure (ErrLeaseHeld and ErrRepoTooLarge included)
// is logged and skipped; a clone left incomplete fills lazily later.
func (d *Daemon) rationaleWarm(ctx context.Context, runner wsgit.StdinStreamRunner, after func(time.Duration) <-chan time.Time) {
	defer close(d.rationaleWarmDone)
	select {
	case <-d.InitialRefreshDone():
	case <-d.stop:
		return
	}
	select {
	case <-after(rationaleWarmDelay):
	case <-d.stop:
		return
	}
	roots := d.rationaleWarmRoots()
	start := time.Now()
	warmed := 0
	for _, root := range roots {
		if ctx.Err() != nil {
			return
		}
		if err := d.rationaleCache.Warm(ctx, runner, root); err != nil {
			if ctx.Err() != nil {
				return
			}
			switch {
			case errors.Is(err, wsrationalecache.ErrLeaseHeld):
				fmt.Fprintf(d.log, "dashboard: rationale warm-up %s: lease held elsewhere; skipped\n", root)
			case errors.Is(err, wsrationalecache.ErrRepoTooLarge):
				fmt.Fprintf(d.log, "dashboard: rationale warm-up %s: repository exceeds cache size limit; skipped\n", root)
			default:
				fmt.Fprintf(d.log, "dashboard: rationale warm-up %s: %v\n", root, err)
			}
			continue
		}
		warmed++
	}
	d.rationaleCache.EnableLazyBackfill()
	fmt.Fprintf(d.log, "dashboard: rationale warm-up clones=%d warmed=%d ms=%d\n", len(roots), warmed, time.Since(start).Milliseconds())
}

// rationaleWarmRoots lists one root per distinct repository clone among the
// indexed sessions' projects and the stored repository workspaces. A
// session's recorded git common directory dedupes without running git; other
// roots dedupe by their wsstate clone identity (the cache's own key). Roots
// with no repository (no .git at or above them) are skipped without git. A
// common directory counts as seen only once one of its roots exists and
// resolves, so a stale session in a deleted worktree never hides a live
// worktree of the same clone.
func (d *Daemon) rationaleWarmRoots() []string {
	state := d.stateOptions()
	seenCommon := map[string]bool{}
	seenClone := map[string]bool{}
	var roots []string
	add := func(root, common string) {
		root = strings.TrimSpace(root)
		if root == "" || !filepath.IsAbs(root) {
			return
		}
		if common != "" {
			common = filepath.Clean(common)
			if seenCommon[common] {
				return
			}
			if info, err := os.Stat(root); err != nil || !info.IsDir() {
				return // a removed worktree; a live sibling may follow
			}
		} else if !locateWorkspace(root).Repo {
			return
		}
		clone, err := wsstate.CloneProjectDir(state, root)
		if err != nil {
			return
		}
		if common != "" {
			seenCommon[common] = true
		}
		if seenClone[clone] {
			return
		}
		seenClone[clone] = true
		roots = append(roots, root)
	}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			add(s.Project, s.GitCommonDir)
		}
	}
	for _, w := range d.workspaces.workspaces() {
		if w.Repo {
			add(w.Path, "")
		}
	}
	return roots
}

// stopRationaleWarm cancels a running warm-up (its git is killed with its
// process tree) and joins it. Close calls it with the other background loops,
// right after the stop.
func (d *Daemon) stopRationaleWarm() {
	if d.rationaleWarmCancel != nil {
		d.rationaleWarmCancel()
	}
	if d.rationaleWarmDone != nil {
		<-d.rationaleWarmDone
	}
}

// closeRationaleCache closes the cache the daemon owns (canceling and joining
// any lazy backfill). Close calls it after hosted calls drained, which may
// still query it, and before the metadata store closes and the lock is
// released.
func (d *Daemon) closeRationaleCache() {
	if d.rationaleCache != nil {
		if err := d.rationaleCache.Close(); err != nil {
			fmt.Fprintf(d.log, "dashboard: rationale cache close: %v\n", err)
		}
	}
}
