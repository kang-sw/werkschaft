package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsharnessupdate"
)

const harnessInstallTailMax = 64 << 10

// Lock order is installs.mu then harnessOps.mu. Stop/update only take the
// latter. Admission and release hold both, keeping the global reservation
// and per-harness gate consistent even while cancellation joins a rescan.
type harnessInstallManager struct {
	mu       sync.Mutex
	closed   bool
	sequence uint64
	active   *harnessInstallWork
	// Only allowlisted harness names enter attempts (at most three entries).
	attempts map[string]*harnessInstallWork
}

type harnessInstallWork struct {
	name    string
	started time.Time
	view    harnessInstallAttempt
	cancel  context.CancelFunc
	done    chan struct{}
	tail    [harnessInstallTailMax]byte
	head    int
	size    int
}

// snapshot requires the manager mutex. The builder gives this response its
// own immutable string without copying the entire tail on every emitted line.
func (a *harnessInstallWork) snapshot() harnessInstallAttempt {
	out := a.view
	if out.State == "starting" || out.State == "running" || out.State == "cancelling" {
		out.ElapsedMS = time.Since(a.started).Milliseconds()
	}
	var tail strings.Builder
	tail.Grow(a.size)
	first := min(a.size, len(a.tail)-a.head)
	tail.Write(a.tail[a.head : a.head+first])
	tail.Write(a.tail[:a.size-first])
	out.LogTail = tail.String()
	for len(out.LogTail) > 0 && !utf8.RuneStart(out.LogTail[0]) {
		out.LogTail = out.LogTail[1:]
	}
	return out
}

// appendTail requires the manager mutex. The byte ring may begin inside a
// rune; snapshot drops only those leading continuation bytes before encoding.
func (a *harnessInstallWork) appendTail(chunk string) {
	if len(chunk) >= len(a.tail) {
		copy(a.tail[:], chunk[len(chunk)-len(a.tail):])
		a.head, a.size = 0, len(a.tail)
		return
	}
	if excess := a.size + len(chunk) - len(a.tail); excess > 0 {
		a.head = (a.head + excess) % len(a.tail)
		a.size -= excess
	}
	end := (a.head + a.size) % len(a.tail)
	first := copy(a.tail[end:], chunk)
	copy(a.tail[:], chunk[first:])
	a.size += len(chunk)
}

func (m *harnessInstallManager) shutdown() {
	m.mu.Lock()
	m.closed = true
	a := m.active
	if a != nil {
		a.view.State = "cancelling"
		a.cancel()
	}
	m.mu.Unlock()
	if a != nil {
		<-a.done
	}
}

func (d *Daemon) harnessInstallStopping() bool {
	select {
	case <-d.stop:
		return true
	default:
		return false
	}
}

func (d *Daemon) withHarnessInstallStatus(snap harnessAuthSnapshot) harnessAuthSnapshot {
	preview, supported := wsharnessupdate.PreviewInstall(runtime.GOOS, snap.Harness)
	if !supported {
		return snap
	}
	m := &d.harnessInstalls
	m.mu.Lock()
	defer m.mu.Unlock()
	_, binary, registered := d.harnessUpdateTarget(snap.Harness)
	snap.Install = &harnessInstallInfo{
		InstallPreview: preview,
		CanRun:         registered && binary.Rescan != nil && !m.closed && !d.harnessInstallStopping(),
	}
	if a := m.attempts[snap.Harness]; a != nil {
		view := a.snapshot()
		snap.InstallAttempt = &view
	}
	return snap
}

func (d *Daemon) handleHarnessInstall(w http.ResponseWriter, r *http.Request, target wsharnessupdate.Target, binary *HarnessBinaryTraits, cancelling bool) {
	if !updatesEmptyBody(w, r) {
		return
	}
	if _, supported := wsharnessupdate.PreviewInstall(runtime.GOOS, target.Name); !supported {
		writeUpdates(w, http.StatusNotFound, updatesFail(harnessStopCodeNotFound, updatesMsgNotFound, nil))
		return
	}
	m := &d.harnessInstalls
	m.mu.Lock()
	if cancelling {
		a := m.active
		if a == nil || a.name != target.Name {
			m.mu.Unlock()
			writeUpdates(w, http.StatusConflict, updatesFail("no_active_install", "no active install for this harness", nil))
			return
		}
		a.view.State = "cancelling"
		a.cancel()
		view := a.snapshot()
		m.mu.Unlock()
		writeUpdates(w, http.StatusAccepted, updatesSuccess(harnessInstallReply{InstallAttempt: view}))
		return
	}
	if m.active != nil {
		m.mu.Unlock()
		writeUpdates(w, http.StatusConflict, updatesFail("install_in_progress", "another harness install is in progress", nil))
		return
	}
	if m.closed || d.harnessInstallStopping() {
		m.mu.Unlock()
		writeUpdates(w, http.StatusServiceUnavailable, updatesFail("daemon_stopping", "daemon is stopping", nil))
		return
	}
	if binary.Rescan == nil {
		m.mu.Unlock()
		writeUpdates(w, http.StatusConflict, updatesFail("install_failed", "harness discovery is unavailable", nil))
		return
	}
	op, _, busy := d.harnessOps.begin(target.Name, harnessOpInstall, false)
	if busy != "" {
		m.mu.Unlock()
		writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: busy}))
		return
	}
	// A request or response closing never cancels the installer. This deadline
	// also bounds discovery after the runner's own five-minute child deadline.
	ctx, cancel := context.WithTimeout(context.Background(), wsharnessupdate.InstallTimeout)
	m.sequence++
	a := &harnessInstallWork{
		name: target.Name, started: time.Now(), cancel: cancel, done: make(chan struct{}),
		view: harnessInstallAttempt{Attempt: fmt.Sprint(m.sequence), State: "starting"},
	}
	if m.attempts == nil {
		m.attempts = make(map[string]*harnessInstallWork)
	}
	m.active, m.attempts[target.Name] = a, a
	view := a.snapshot()
	go d.runHarnessInstall(ctx, a, op, binary)
	m.mu.Unlock()
	writeUpdates(w, http.StatusAccepted, updatesSuccess(harnessInstallReply{InstallAttempt: view}))
}

func (d *Daemon) runHarnessInstall(ctx context.Context, a *harnessInstallWork, op *harnessOp, binary *HarnessBinaryTraits) {
	m := &d.harnessInstalls
	m.mu.Lock()
	if a.view.State == "starting" {
		a.view.State = "running"
	}
	m.mu.Unlock()
	emit := func(chunk string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		// RunInstall guarantees sanitized valid UTF-8 chunks.
		a.appendTail(chunk)
	}
	run := d.harnessInstallRun
	if run == nil {
		run = wsharnessupdate.RunInstall
	}
	reason := "cancelled"
	if ctx.Err() == nil {
		reason = run(ctx, a.name, emit)
	}
	if reason == "" && ctx.Err() == nil {
		binary.Rescan(ctx)
		// Keep both gates until all success-side invalidation is published.
		// Even a cancelled rescan may have invalidated its discovery cache.
		d.refreshSupportChoices(a.name)
		d.accountChanged()
	}
	m.mu.Lock()
	// Cancel and terminal publication serialize on the same mutex. A cancel
	// admitted during rescan always wins over a runner's earlier success.
	if ctx.Err() != nil {
		if ctx.Err() == context.DeadlineExceeded {
			reason = "timeout"
		} else {
			reason = "cancelled"
		}
	}
	switch reason {
	case "", "cancelled", "timeout", "network", "prompt_required", "install_failed":
	default:
		reason = "install_failed"
	}
	a.view.State, a.view.Reason = "failed", reason
	if reason == "" {
		a.view.State = "succeeded"
	} else if reason == "cancelled" {
		a.view.State = "cancelled"
	}
	a.view.ElapsedMS = time.Since(a.started).Milliseconds()
	a.cancel()
	d.harnessOps.finish(a.name, op, http.StatusOK, updatesSuccess(harnessInstallReply{InstallAttempt: a.snapshot()}))
	m.active = nil
	close(a.done)
	m.mu.Unlock()
}
