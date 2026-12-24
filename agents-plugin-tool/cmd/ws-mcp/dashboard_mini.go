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

const miniCatalogRefreshInterval = 5 * time.Minute

type miniLeadCatalogReader interface {
	OpenTopLevelLeads() []wsagent.OpenLeadCatalogTarget
	OpenTopLevelLead(id string) (wsagent.OpenLeadCatalogTarget, bool)
}

type miniCatalogPair struct {
	wsKey   string
	backend string
}

// miniChatWiring is populated under the singleton lock, then recovered after
// the runner starts. No HTTP or MCP request sees a half-recovered mapping.
type miniChatWiring struct {
	runner            *wsagent.Runner
	host              *proxyHost
	log               io.Writer
	adapter           *miniChatAdapter
	snap              *wsmeta.Snapshot
	stop              func()
	catalogServer     *mcp.Server
	probeAvailability func(string) string
	newTicker         func(time.Duration) (<-chan time.Time, func())
	wrapLeadReader    func(miniLeadCatalogReader) miniLeadCatalogReader
	watchMu           sync.Mutex
	watchPending      map[string]struct{}
	watchNotify       chan struct{}
}

func (w *miniChatWiring) bind(_ *wsdashboard.Daemon, store *wsmeta.Store, snap *wsmeta.Snapshot) {
	// Tier resolution needs backend and record reads, not a worker feed. Giving
	// this catalog-only server Agents subscribes it to every runner transition
	// without a board owner, and retains it through the observer indefinitely.
	opts := mcp.ServerOptions{Endpoint: w.host.endpoint, AgentBackends: w.runner, RecordReader: w.runner, RegistrationLookup: w.host.registration, WebResearchMemo: true, SessionRecords: w.host.sessionRecords, CodeIndex: w.host.codeIndex}
	if store != nil {
		opts.GeneratedPathTokens = store
	}
	server := mcp.NewServerWithOptions(opts)
	w.catalogServer = server
	available := w.probeAvailability
	if available == nil {
		available = w.runner.MiniHarnessAvailability
	}
	catalog := server.NewMiniTierCatalog(available)
	manager := wsagent.NewMiniManager(w.runner, store, catalog.Resolve)
	var leads miniLeadCatalogReader = w.runner
	if w.wrapLeadReader != nil {
		leads = w.wrapLeadReader(leads)
	}
	w.adapter = &miniChatAdapter{leads: leads, manager: manager, catalog: catalog}
	w.snap = snap
}

func (w *miniChatWiring) enqueueChanged(st wsagent.State) bool {
	// Watch emits child transitions, including closure. Resolve their owning
	// top-level lead from resident records; Root is a filesystem path.
	id := st.ID
	parent := st.Parent
	seen := map[string]bool{id: true}
	for parent != nil {
		id = parent.ReplyID
		if id == "" || seen[id] || w.runner == nil {
			return false
		}
		seen[id] = true
		rec, ok := w.runner.AgentRecord(id)
		if !ok {
			return false
		}
		parent = nil
		if rec.Parent != nil {
			parent = &wsagent.ParentRef{Kind: rec.Parent.Kind, ReplyID: rec.Parent.ReplyID}
		}
	}
	if id == "" {
		return false
	}
	// refreshIDs checks current lead eligibility outside the watcher callback.
	w.watchMu.Lock()
	if w.watchPending == nil {
		w.watchPending = map[string]struct{}{}
	}
	w.watchPending[id] = struct{}{}
	notify := w.watchNotify
	w.watchMu.Unlock()
	if notify != nil {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	return true
}

func (w *miniChatWiring) drainChanged() []string {
	w.watchMu.Lock()
	defer w.watchMu.Unlock()
	if len(w.watchPending) == 0 {
		return nil
	}
	ids := make([]string, 0, len(w.watchPending))
	for id := range w.watchPending {
		ids = append(ids, id)
	}
	clear(w.watchPending)
	return ids
}

func (w *miniChatWiring) start(d *wsdashboard.Daemon) {
	if w.adapter == nil {
		w.snap = nil
		return
	}
	a := w.adapter
	if err := a.manager.LoadFromSnapshot(w.snap); err != nil {
		fmt.Fprintf(w.log, "dashboard: recovered mini-assistant mappings: %v\n", err)
	}
	// Release the full startup snapshot once mini-assistant mappings are recovered.
	w.snap = nil
	w.runner.SetMiniManager(a.manager)
	w.host.mini = a.manager
	// Bind before Serve; the proxy needs the conversation host from its first call.
	w.host.live.Store(d)
	a.refreshAll()
	d.SetMiniAssistant(a, deliverMiniDigest)
	ctx, cancel := context.WithCancel(context.Background())
	changed := make(chan struct{}, 1)
	w.watchMu.Lock()
	w.watchPending = map[string]struct{}{}
	w.watchNotify = changed
	w.watchMu.Unlock()
	unwatch := w.runner.Watch(func(st wsagent.State) {
		w.enqueueChanged(st)
	})
	newTicker := w.newTicker
	if newTicker == nil {
		newTicker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	tickC, stopTicker := newTicker(miniCatalogRefreshInterval)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stopTicker()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				if ctx.Err() != nil {
					return
				}
				if ids := w.drainChanged(); len(ids) > 0 {
					a.refreshIDs(ids)
				}
			case <-tickC:
				if ctx.Err() != nil {
					return
				}
				a.refreshAll()
			}
		}
	}()
	w.stop = func() {
		unwatch()
		cancel()
		<-done
		w.watchMu.Lock()
		w.watchNotify = nil
		clear(w.watchPending)
		w.watchMu.Unlock()
	}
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
	w.snap = nil
	if w.stop != nil {
		w.stop()
	}
	if w.catalogServer != nil {
		w.catalogServer.Close()
	}
}

type miniChatAdapter struct {
	leads     miniLeadCatalogReader
	manager   *wsagent.MiniManager
	catalog   *mcp.MiniTierCatalog
	refreshMu sync.Mutex
	warmed    map[string]string
}

func (a *miniChatAdapter) refresh(id string) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	target, ok := a.leads.OpenTopLevelLead(id)
	if !ok {
		return
	}
	a.refreshTargetLocked(target, true)
}

func (a *miniChatAdapter) refreshTargetLocked(target wsagent.OpenLeadCatalogTarget, force bool) {
	if a.warmed == nil {
		a.warmed = map[string]string{}
	}
	if !force && a.warmed[target.WSKey] == target.Backend {
		return
	}
	a.catalog.Refresh(target.WSKey, target.Backend)
	a.warmed[target.WSKey] = target.Backend
}

func (a *miniChatAdapter) refreshIDs(ids []string) {
	if len(ids) == 0 {
		return
	}
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	for _, id := range ids {
		target, ok := a.leads.OpenTopLevelLead(id)
		if !ok {
			continue
		}
		a.refreshTargetLocked(target, false)
	}
}

func (a *miniChatAdapter) refreshAll() {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	targets := a.leads.OpenTopLevelLeads()
	nextWarmed := make(map[string]string, len(targets))
	seen := make(map[miniCatalogPair]struct{}, len(targets))
	for _, target := range targets {
		pair := miniCatalogPair{wsKey: target.WSKey, backend: target.Backend}
		if _, dup := seen[pair]; dup {
			continue
		}
		seen[pair] = struct{}{}
		a.catalog.Refresh(target.WSKey, target.Backend)
		nextWarmed[target.WSKey] = target.Backend
	}
	a.warmed = nextWarmed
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
