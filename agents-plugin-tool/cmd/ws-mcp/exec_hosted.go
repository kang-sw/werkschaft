package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// The daemon's hosted exec jobs: their metadata store and exit copies live
// in the daemon's state directory.
const (
	hostedExecStoreName  = "exec-jobs.db"
	hostedExecOutputName = "exec-output.db"
	hostedExecExitsName  = "exec-exits"
)

// hostedExecLink binds the daemon's hosted exec jobs once they exist. The
// holder manager takes its sink and exit hook before the daemon starts (its
// first scan runs inside StartDaemon), while the jobs' store opens only
// under the daemon's lock, after StartDaemon: until then a job holder's
// records are dropped (Start replays them) and an exec holder's cleanup
// leaves its exit copy for Start to read.
type hostedExecLink struct {
	hosted       atomic.Pointer[execjob.Hosted]
	locks        atomic.Pointer[wslockview.Projector]
	notice       func(owner, execID, text string) string
	lockFinished func(execjob.LockFinish)
	locksReady   func()
	lockHosts    func() []execjob.LockHost
	// unavailable is set once the hosted exec jobs failed to open: no store
	// will ever take a Core exec exit, so onExit acknowledges it instead of
	// failing forever (which would leave the child unacknowledged and keep a
	// fenced full stop from ever draining its Core generation).
	unavailable atomic.Bool
}

// HolderEvent forwards a holder's records to the hosted jobs (wsholder.Sink).
func (l *hostedExecLink) HolderEvent(id string, ev wsholder.Event) {
	if h := l.hosted.Load(); h != nil {
		h.HolderEvent(id, ev)
	}
}

// onExit is the holder manager's OnExit: an exec job's holder goes to the
// hosted jobs, every other kind to next.
func (l *hostedExecLink) onExit(next func(wsholder.Descriptor, wsholder.Exit) error) func(wsholder.Descriptor, wsholder.Exit) error {
	return func(desc wsholder.Descriptor, exit wsholder.Exit) error {
		if _, ok := execjob.ExecHolderID(desc.Session); ok {
			if h := l.hosted.Load(); h != nil {
				if holderhub.IsCoreID(desc.ID) {
					return h.HolderGoneDurable(desc, exit)
				}
				h.HolderGone(desc, exit)
			}
			if holderhub.IsCoreID(desc.ID) && !l.unavailable.Load() {
				// Retried (census, listing) until the store binds.
				return fmt.Errorf("hosted exec store is not ready")
			}
			// No store will ever bind: the exit has no job row to settle, and
			// the legacy exec path owns exec tools for this daemon.
			return nil
		}
		return next(desc, exit)
	}
}

// openHostedExec opens the hosted exec jobs over holders for runner's
// conversations and binds them to link; onRunning hears each job start and
// end (HostedOptions.OnRunning). Run it under the daemon's lock, once the
// runner has started. A failure is logged and leaves the daemon on the
// legacy exec path, where the hosted exec tools refuse.
func openHostedExec(dir string, holders *wsholder.Manager, runner *wsagent.Runner, link *hostedExecLink, logw io.Writer, onRunning func()) *execjob.Hosted {
	return openHostedExecWithHolders(dir, execjob.HolderManager{Manager: holders}, runner, link, logw, onRunning)
}

// newHostedLockProjection opens the machine lock root's projection; tests
// replace it to prove a lock-root failure leaves hosted exec available.
var newHostedLockProjection = func() (*wslockview.Projector, error) { return wslockview.New("") }

func openHostedExecWithHolders(dir string, holders execjob.HostedHolders, runner *wsagent.Runner, link *hostedExecLink, logw io.Writer, onRunning func()) *execjob.Hosted {
	store, err := execjob.OpenHostedStore(filepath.Join(dir, hostedExecStoreName))
	if err != nil {
		link.unavailable.Store(true)
		fmt.Fprintf(logw, "dashboard: hosted exec unavailable: %v\n", err)
		return nil
	}
	var cold execjob.ColdOutputStore
	if output, err := execjob.OpenColdOutputStore(filepath.Join(dir, hostedExecOutputName), execjob.ColdStoreOptions{Logf: func(format string, args ...any) { fmt.Fprintf(logw, "dashboard: "+format+"\n", args...) }}); err != nil {
		fmt.Fprintf(logw, "dashboard: cold exec output unavailable: %v\n", err)
	} else {
		cold = output
	}
	// The native controller is the holder's child; projection has no lease.
	// A lock setup failure costs only exec.locked (no binary) or its display
	// (no projection); plain hosted exec must stay available.
	binary, err := os.Executable()
	if err != nil {
		binary = ""
		fmt.Fprintf(logw, "dashboard: exec.locked unavailable: %v\n", err)
	}
	var locks execjob.LockProjector
	projector, err := newHostedLockProjection()
	if err != nil {
		projector = nil
		fmt.Fprintf(logw, "dashboard: exec lock projection unavailable: %v\n", err)
	} else {
		if err := projector.OpenIdentityCache(dir); err != nil {
			fmt.Fprintf(logw, "dashboard: exec lock identity cache unavailable: %v\n", err)
		}
		locks = projector // never a typed-nil interface
	}
	// race_group tie-breaks keep the less-congested host. The score runs under
	// the race coordinator's lock, so it reads the projector's cached view (no
	// lane snapshot I/O) and never calls into Hosted.
	var raceScore func(profile, lane string) float64
	if projector != nil {
		raceScore = func(profile, lane string) float64 {
			state, _ := projector.CachedState()
			return wslockview.CongestionScore(state, profile, lane)
		}
	}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{
		LockBinary:   binary,
		LockFinished: link.lockFinished,
		Locks:        locks,
		LockHosts:    link.lockHosts,
		Holders:      holders,
		Store:        store,
		ColdStore:    cold,
		Sessions:     execSessions{r: runner, notice: link.notice},
		ExitDir:      filepath.Join(dir, hostedExecExitsName),
		Log:          logw,
		OnRunning:    onRunning,
		RaceScore:    raceScore,
		LiveTokens:   runner.LiveTokens,
	})
	if err != nil {
		if projector != nil {
			_ = projector.Close()
		}
		if cold != nil {
			_ = cold.Close()
		}
		_ = store.Close()
		link.unavailable.Store(true)
		fmt.Fprintf(logw, "dashboard: hosted exec unavailable: %v\n", err)
		return nil
	}
	if projector != nil {
		link.locks.Store(projector)
		if link.locksReady != nil {
			link.locksReady()
		}
	}
	link.hosted.Store(hosted)
	hosted.Start()
	return hosted
}

// execSessions is the agent runner as the hosted exec jobs' owner side.
type execSessions struct {
	r      *wsagent.Runner
	notice func(owner, execID, text string) string
}

func (s execSessions) Owner(id string) (execjob.HostedOwner, error) {
	o, err := s.r.ExecOwner(id)
	if err != nil {
		return execjob.HostedOwner{}, err
	}
	return execjob.HostedOwner{ID: o.ID, Gen: o.Gen, Lead: o.Lead}, nil
}

func (s execSessions) Approve(ctx context.Context, id string, call execjob.HostedCall) (bool, error) {
	grant, err := s.r.ApproveExec(ctx, id, wsagent.ExecApproval{Tool: call.Tool, Command: call.Command, Cwd: call.Cwd, Program: call.Program, Env: call.Env, Stdin: call.Stdin, StdinBytes: call.StdinBytes})
	return grant == wsagent.ExecGrantAnswer, err
}

func (s execSessions) Immediate(id string) (bool, error) { return s.r.ExecImmediate(id) }

func (s execSessions) LockExecAuthority(id string) (func(), error) {
	return s.r.LockExecAuthority(id)
}

// StopNote is the user-stop sentence in id's language (its workflow.lang).
func (s execSessions) StopNote(id string) string { return s.r.ExecStopNote(id) }

// Hand puts a receipt of the user's own job into the lead's pending input: it
// wakes no turn (the composer's passive hand-off).
func (s execSessions) Hand(id string, gen uint64, execID, text string) error {
	return s.r.PassiveHand(id, gen, execID, text)
}

func (s execSessions) Notify(id string, gen uint64, eventID, text string) (execjob.NoticeOutcome, error) {
	if s.notice != nil {
		if rest, ok := strings.CutPrefix(eventID, wsinbox.ExecEventPrefix); ok {
			if execID, suffix, found := strings.Cut(rest, ":"); found && execID != "" && (suffix == "exit" || suffix == "stopped-by-user") {
				text = s.notice(id, execID, text)
			}
		}
	}
	out, err := s.r.AdmitCompletion(id, gen, eventID, text)
	if err != nil {
		return 0, err
	}
	switch out {
	case wsagent.CompletionAccepted:
		return execjob.NoticeAccepted, nil
	case wsagent.CompletionDuplicate:
		return execjob.NoticeDuplicate, nil
	case wsagent.CompletionDeferred:
		return execjob.NoticeDeferred, nil
	}
	return execjob.NoticeDropped, nil
}

// LockProjection exposes the daemon's shared local projection for dashboard
// routes. It is nil until hosted exec initialization succeeds.
func (l *hostedExecLink) LockProjection() *wslockview.Projector {
	return l.locks.Load()
}
