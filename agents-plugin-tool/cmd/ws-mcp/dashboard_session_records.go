package main

import (
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// newDaemonSessionRecords creates the daemon's shared session registry and
// binds it to boards and the dashboard session source without opening
// sessions.db before StartDaemon acquires the singleton lock. Each server
// still retains its own environment, board owner, and do-state bindings.
func newDaemonSessionRecords(boards *mcp.WhiteboardStores) (*mcp.SessionRecordCaches, *mcp.DashboardSessionSource) {
	records := mcp.NewSessionRecordCaches()
	boards.ShareSessionRecords(records)
	src := mcp.NewDashboardSessionSource(boards)
	src.ShareSessionRecords(records)
	return records, src
}

type daemonReaders struct {
	live   atomic.Pointer[wsdashboard.Daemon]
	nudges atomic.Pointer[mcp.WhiteboardNudges]
	boards *mcp.WhiteboardStores
}

func newDaemonReaders(boards *mcp.WhiteboardStores) (*mcp.SessionRecordCaches, *mcp.DashboardSessionSource, *daemonReaders) {
	records, src := newDaemonSessionRecords(boards)
	return records, src, &daemonReaders{boards: boards}
}

func (r *daemonReaders) registration(dir, id string) (wsdashboard.Registration, bool) {
	return daemonRegistration(r.live.Load(), dir, id)
}

func (h *proxyHost) registration(dir, id string) (wsdashboard.Registration, bool) {
	return daemonRegistration(h.live.Load(), dir, id)
}

func daemonRegistration(d *wsdashboard.Daemon, dir, id string) (wsdashboard.Registration, bool) {
	if d == nil {
		return wsdashboard.Registration{}, false
	}
	return d.Registration(dir, id)
}

func (r *daemonReaders) readRegistration(dir, id string) (wsdashboard.Registration, error) {
	if r == nil {
		return wsdashboard.ReadRegistration(dir, id)
	}
	return r.live.Load().ReadIndexedRegistration(dir, id)
}

func (r *daemonReaders) bind(h *proxyHost, d *wsdashboard.Daemon) {
	r.live.Store(d)
	h.live.Store(d)
}

// bindNudges completes the scheduler's daemon wiring before it starts. The
// scheduler needs the runner, whose hooks therefore reach it only from here on.
func (r *daemonReaders) bindNudges(n *mcp.WhiteboardNudges, records *mcp.SessionRecordCaches, dir string) {
	n.ShareSessionRecords(records)
	n.SetRegistrationReader(func(id string) (wsdashboard.Registration, error) {
		return r.readRegistration(dir, id)
	})
	if r.boards != nil {
		r.boards.SetHygieneChanged(n.PokeHygiene)
	}
	r.nudges.Store(n)
}

// leadWakeNotice is the scheduler's notice for a waking lead, or none while no
// scheduler is bound.
func (r *daemonReaders) leadWakeNotice(replyID string, now time.Time) (wsagent.LeadWakeNotice, error) {
	if n := r.nudges.Load(); n != nil {
		return n.LeadWakeNotice(replyID, now)
	}
	return wsagent.LeadWakeNotice{}, nil
}

// leadWoken re-arms the woken lead's board. A lead rejoined before a scheduler
// is bound needs no poke: the first scan evaluates every board.
func (r *daemonReaders) leadWoken(replyID string) {
	if n := r.nudges.Load(); n != nil {
		n.PokeHygiene(replyID)
	}
}

func daemonEndpoint(d *wsdashboard.Daemon) (wsdashboard.Endpoint, bool) {
	if d == nil {
		return wsdashboard.Endpoint{}, false
	}
	return d.Endpoint(), true
}

func (r *daemonReaders) endpoint() (wsdashboard.Endpoint, bool) {
	return daemonEndpoint(r.live.Load())
}

func (h *proxyHost) endpoint() (wsdashboard.Endpoint, bool) {
	return daemonEndpoint(h.live.Load())
}

func (r *daemonReaders) runnerHooks(records *mcp.SessionRecordCaches, hooks companionRunnerHooks) companionRunnerHooks {
	hooks.sessionRecords = records
	hooks.sessionAddressContext = func(id, root, label string) (string, string, string) {
		return r.live.Load().SessionAddressContext(id, root, label)
	}
	hooks.cachedSessionLabel = func(id string) string {
		return r.live.Load().CachedSessionLabel(id)
	}
	hooks.squadContext = func(id string) (wsdashboard.SquadView, bool) {
		return r.live.Load().SquadFor(id)
	}
	hooks.registrationLookup = r.registration
	hooks.endpoint = r.endpoint
	hooks.transcript = r.transcript
	hooks.leadWakeNotice = r.leadWakeNotice
	hooks.onLeadWoken = r.leadWoken
	return hooks
}

// transcript is the bound daemon as the hosted renders' transcript host, or
// nil before StartDaemon binds it. It never returns a typed-nil interface.
func (r *daemonReaders) transcript() mcp.TranscriptHost {
	if d := r.live.Load(); d != nil {
		return d
	}
	return nil
}
