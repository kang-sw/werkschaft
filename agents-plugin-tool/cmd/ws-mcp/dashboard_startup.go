package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func hashExecutableWithStableInfo(exe string) (string, os.FileInfo) {
	if own, sum := wsexecidentity.Current(); sum != "" && wsexecidentity.MatchesPath(own, exe) {
		return sum, nil
	}
	return hashExecutableWithInfo(exe, wsdashboard.ExecutableContentHash)
}

func hashExecutableWithInfo(exe string, hash func(string) string) (string, os.FileInfo) {
	pre, preErr := wsstate.Lstat(exe)
	sum := hash(exe)
	post, postErr := wsstate.Lstat(exe)
	if sum != "" && preErr == nil && postErr == nil && pre.Mode().IsRegular() && post.Mode().IsRegular() && os.SameFile(pre, post) && pre.Size() == post.Size() && pre.ModTime().Equal(post.ModTime()) {
		return sum, post
	}
	return sum, nil
}

// The stop function cancels the refresh wait and joins only the mail worker;
// it never waits for the index's uncancellable disk scan.
func startRemoteMailAfterRefresh(parent context.Context, refreshed <-chan struct{}, reconcile, startBridge func(context.Context) error, logw io.Writer) func() {
	return startRemoteMailAfterRefreshWithWaitHook(parent, refreshed, nil, reconcile, startBridge, logw)
}

func startRemoteMailAfterRefreshWithWaitHook(parent context.Context, refreshed <-chan struct{}, onWait func(), reconcile, startBridge func(context.Context) error, logw io.Writer) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if onWait != nil {
			onWait()
		}
		select {
		case <-ctx.Done():
			return
		case <-refreshed:
		}
		if ctx.Err() != nil {
			return
		}
		if err := reconcile(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(logw, "dashboard: remote mailbox reconcile: %v\n", err)
		}
		if ctx.Err() != nil {
			return
		}
		if err := startBridge(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(logw, "dashboard: remote bridge start: %v\n", err)
		}
	}()
	return func() { cancel(); <-done }
}

// startStartupReadyBarrier waits for both initialRefreshDone and postStartDone
// (in either order) before calling onReady once. If daemonDone or stop closes
// before both finish, onAbort is called once (if non-nil) and the goroutine
// exits cleanly. The returned stop function is idempotent and joins the worker.
func startStartupReadyBarrier(initialRefreshDone, postStartDone, daemonDone <-chan struct{}, onReady, onAbort func()) func() {
	return startStartupReadyBarrierWithWaitHook(initialRefreshDone, postStartDone, daemonDone, nil, onReady, onAbort)
}

func startStartupReadyBarrierWithWaitHook(initialRefreshDone, postStartDone, daemonDone <-chan struct{}, onWait, onReady, onAbort func()) func() {
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for initialRefreshDone != nil || postStartDone != nil {
			if onWait != nil {
				onWait()
			}
			select {
			case <-daemonDone:
				if onAbort != nil {
					onAbort()
				}
				return
			case <-stopCh:
				if onAbort != nil {
					onAbort()
				}
				return
			case <-initialRefreshDone:
				initialRefreshDone = nil
			case <-postStartDone:
				postStartDone = nil
			}
		}
		select {
		case <-daemonDone:
			if onAbort != nil {
				onAbort()
			}
			return
		case <-stopCh:
			if onAbort != nil {
				onAbort()
			}
			return
		default:
		}
		if onReady != nil {
			onReady()
		}
	}()
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			close(stopCh)
			<-done
		})
	}
}

// StartDaemon reports metadata synchronously after the locked cutover
// ladder. Launching the same-image helper any earlier could put it in the
// survivor census. Desktop progress still receives every stage.
type dashboardStartupProgress struct {
	onProgress func(string)
	launch     func() *wssplash.Sink
	splash     *wssplash.Sink
	// daemon receives the stages reached after StartDaemon returned; before
	// that StartDaemon records its own.
	daemon atomic.Pointer[wsdashboard.Daemon]
}

func (p *dashboardStartupProgress) bindDaemon(d *wsdashboard.Daemon) { p.daemon.Store(d) }

func (p *dashboardStartupProgress) report(stage string) {
	if stage == wssplash.StageMetadata && p.launch != nil {
		p.splash = p.launch()
		p.launch = nil
	}
	p.splash.Report(stage)
	if d := p.daemon.Load(); d != nil {
		d.ReportStartupProgress(stage)
	}
	if p.onProgress != nil {
		p.onProgress(stage)
	}
}

// dashboardSplashGuardInput constructs the standalone splash guard input for
// dashboardServeCommand. Preflight admission (--desktop-preflight) is also used
// by plain CLI replacements and upgrades, so desktop provenance comes strictly
// from hooks.desktopStart and inherited environment markers (WS_MCP_DAEMON_NO_SPLASH,
// WS_MCP_DESKTOP, WS_MCP_DAEMON_START_PROGRESS).
func dashboardSplashGuardInput(goos string, getenv func(string) string, hooks dashboardServeHooks, interactive func() bool) wssplash.GuardInput {
	return wssplash.GuardInput{
		GOOS:               goos,
		Getenv:             getenv,
		DesktopStart:       hooks.desktopStart,
		InteractiveSession: interactive,
	}
}

// completeStartupReady reports StageReady and lets the splash sink deliver any
// queued stages (including StageReady) before auto-closing, with a bounded
// fallback close if the pipe is stalled.
func completeStartupReady(reportStage func(string), splash *wssplash.Sink, drainTimeout time.Duration) {
	if reportStage != nil {
		reportStage(wssplash.StageReady)
	}
	splash.Finish(drainTimeout)
}
