package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wswake"
)

// miniChatWiring is populated under the singleton lock, then recovered after
// the runner starts. No HTTP or MCP request sees a half-recovered mapping.
type miniChatWiring struct {
	runner        *wsagent.Runner
	host          *proxyHost
	log           io.Writer
	adapter       *miniChatAdapter
	snap          *wsmeta.Snapshot
	stop          func()
	catalogServer *mcp.Server
}

func (w *miniChatWiring) bind(_ *wsdashboard.Daemon, store *wsmeta.Store, snap *wsmeta.Snapshot) {
	// Tier resolution needs backend and record reads, not a worker feed. Giving
	// this catalog-only server Agents subscribes it to every runner transition
	// without a board owner, and retains it through the observer indefinitely.
	server := mcp.NewServerWithOptions(mcp.ServerOptions{AgentBackends: w.runner, RecordReader: w.runner})
	w.catalogServer = server
	catalog := server.NewMiniTierCatalog(w.runner.MiniHarnessAvailability)
	manager := wsagent.NewMiniManager(w.runner, store, catalog.Resolve)
	w.adapter = &miniChatAdapter{runner: w.runner, manager: manager, catalog: catalog}
	w.snap = snap
}

func (w *miniChatWiring) start(d *wsdashboard.Daemon) {
	if w.adapter == nil {
		return
	}
	a := w.adapter
	if err := a.manager.LoadFromSnapshot(w.snap); err != nil {
		fmt.Fprintf(w.log, "dashboard: recovered mini-assistant mappings: %v\n", err)
	}
	w.runner.SetMiniManager(a.manager)
	w.host.mini = a.manager
	// Bind before Serve; the proxy needs the conversation host from its first call.
	w.host.live.Store(d)
	a.refreshAll()
	d.SetMiniAssistant(a, deliverMiniDigest)
	ctx, cancel := context.WithCancel(context.Background())
	changed := make(chan struct{}, 1)
	unwatch := w.runner.Watch(func(wsagent.State) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				a.refreshNew()
			case <-ticker.C:
				a.refreshAll()
			}
		}
	}()
	w.stop = func() { unwatch(); cancel(); <-done }
}

// The adapter accepts no address. PostSystem uses the daemon's held mailbox
// store and enqueue transaction; only successful delivery wakes the lead.
func deliverMiniDigest(ctx context.Context, rid, content string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	now := time.Now()
	if err := (wsmailbox.Paths{}).Store().PostSystem(rid, "mini-assistant", content, now); err != nil {
		return "", err
	}
	wswake.Mailbox.Wake()
	return now.UTC().Format(time.RFC3339), nil
}

func (w *miniChatWiring) close() {
	if w.stop != nil {
		w.stop()
	}
	if w.catalogServer != nil {
		w.catalogServer.Close()
	}
}

type miniChatAdapter struct {
	runner    *wsagent.Runner
	manager   *wsagent.MiniManager
	catalog   *mcp.MiniTierCatalog
	refreshMu sync.Mutex
	warmed    map[string]string
}

func (a *miniChatAdapter) refresh(id string) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	a.refreshLocked(id, true)
}

func (a *miniChatAdapter) refreshLocked(id string, force bool) {
	rec, ok := a.runner.AgentRecord(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" || rec.ClosedAt != "" {
		return
	}
	if a.warmed == nil {
		a.warmed = map[string]string{}
	}
	if !force && a.warmed[rec.WSKey] == rec.Backend {
		return
	}
	a.catalog.Refresh(rec.WSKey, rec.Backend)
	a.warmed[rec.WSKey] = rec.Backend
}

func (a *miniChatAdapter) refreshNew() {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	for _, st := range a.runner.List() {
		a.refreshLocked(st.ID, false)
	}
}
func (a *miniChatAdapter) refreshAll() {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	for _, st := range a.runner.List() {
		a.refreshLocked(st.ID, true)
	}
}

func miniChatErr(err error) error {
	var unavailable *wsagent.MiniUnavailableError
	if errors.As(err, &unavailable) {
		return &wsdashboard.MiniChatUnavailable{Code: unavailable.Code, Harness: unavailable.Harness, Message: unavailable.Message}
	}
	return err
}
func miniSelection(t wsagent.MiniResolvedTier) wsdashboard.MiniChatSelection {
	return wsdashboard.MiniChatSelection{Harness: t.Harness, Provider: t.Provider, Model: t.Model, Effort: t.Effort}
}
func (a *miniChatAdapter) state(st wsagent.MiniState, err error) (wsdashboard.MiniChatState, error) {
	out := wsdashboard.MiniChatState{
		LeadReplyID: st.LeadReplyID, MiniReplyID: st.MiniReplyID, Active: st.Active, Running: st.Running,
		Explicit: wsdashboard.MiniChatSelection{Harness: st.ExplicitHarness, Provider: st.ExplicitProvider, Model: st.ExplicitModel, Effort: st.ExplicitEffort},
		Resolved: miniSelection(st.Resolved), AvailableHarnesses: a.AvailableHarnesses(),
	}
	if st.Unavailable != nil {
		out.Unavailable = &wsdashboard.MiniChatUnavailable{Code: st.Unavailable.Code, Harness: st.Unavailable.Harness, Message: st.Unavailable.Message}
	}
	return out, miniChatErr(err)
}
func (a *miniChatAdapter) State(ctx context.Context, rid string) (wsdashboard.MiniChatState, error) {
	// Deliberately no refresh: MiniManager.State and its resolver are RAM-only.
	return a.state(a.manager.State(ctx, rid))
}
func (a *miniChatAdapter) Ensure(ctx context.Context, rid string) (wsdashboard.MiniChatState, error) {
	a.refresh(rid)
	return a.state(a.manager.Ensure(ctx, rid))
}
func (a *miniChatAdapter) Send(ctx context.Context, rid, prompt string) (wsdashboard.MiniChatState, error) {
	a.refresh(rid)
	return a.state(a.manager.Send(ctx, rid, prompt))
}
func (a *miniChatAdapter) Stop(ctx context.Context, rid string) error {
	return miniChatErr(a.manager.Stop(ctx, rid))
}
func (a *miniChatAdapter) SetHarness(ctx context.Context, rid, harness, provider, model, effort string) (wsdashboard.MiniChatState, error) {
	a.refresh(rid)
	return a.state(a.manager.SetHarness(ctx, rid, harness, provider, model, effort))
}
func (a *miniChatAdapter) CloseForLead(ctx context.Context, rid string) error {
	return a.manager.CloseForLead(ctx, rid)
}
func (a *miniChatAdapter) IsMiniSession(id string) bool         { return a.manager.IsMiniSession(id) }
func (a *miniChatAdapter) MiniOwnerOf(id string) (string, bool) { return a.manager.MiniOwnerOf(id) }
func (a *miniChatAdapter) VerifyMiniOwnership(owner, mini string) error {
	return a.manager.VerifyMiniOwnership(owner, mini)
}
func (a *miniChatAdapter) AvailableHarnesses() []string { return a.catalog.AvailableHarnesses() }

var _ wsdashboard.MiniAssistant = (*miniChatAdapter)(nil)
