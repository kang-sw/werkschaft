package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// StartupStatusPath is the unauthenticated loopback-only startup progress
	// route served both before and after the atomic full-handler swap.
	StartupStatusPath = "/api/daemon/startup-status"

	startupFileName = "startup.json"
)

// StartupHint is the short-lived loopback discovery hint written to
// startup.json immediately after acquiring dashboard.lock and binding the
// listener. It carries no tokens and never substitutes for endpoint.json.
type StartupHint struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	BootID    string `json:"boot_id"`
	StartedAt string `json:"started_at"`
}

// RemoteBridgeState is the closed additive R2 status enum reported on
// /api/daemon/startup-status and ready /health responses without exposing host
// IDs, relay URLs, or auth tokens.
type RemoteBridgeState string

const (
	RemoteBridgeStatePending        RemoteBridgeState = "pending"
	RemoteBridgeStateUnavailable    RemoteBridgeState = "unavailable"
	RemoteBridgeStateSecretsBlocked RemoteBridgeState = "secrets_blocked"
	RemoteBridgeStateDisconnected   RemoteBridgeState = RemoteBridgeState(wsremote.ConnDisconnected)
	RemoteBridgeStateConnecting     RemoteBridgeState = RemoteBridgeState(wsremote.ConnConnecting)
	RemoteBridgeStateConnected      RemoteBridgeState = RemoteBridgeState(wsremote.ConnConnected)
	RemoteBridgeStateError          RemoteBridgeState = RemoteBridgeState(wsremote.ConnError)
)

// RemoteBridgeHealth is the credential-free additive R2 status object mirrored
// on /api/daemon/startup-status and ready /health responses.
type RemoteBridgeHealth struct {
	State RemoteBridgeState `json:"state"`
}

// StartupStatus is the JSON body returned by pre-ready GET /health (HTTP 503)
// and loopback GET /api/daemon/startup-status (HTTP 200).
type StartupStatus struct {
	Ready        bool                `json:"ready"`
	Stage        string              `json:"stage"`
	Seq          int                 `json:"seq,omitempty"`
	Total        int                 `json:"total,omitempty"`
	Label        string              `json:"label"`
	PID          int                 `json:"pid"`
	BootID       string              `json:"boot_id"`
	RemoteBridge *RemoteBridgeHealth `json:"remote_bridge,omitempty"`
}

const (
	remoteBridgePhaseUnwired int32 = iota
	remoteBridgePhasePending
	remoteBridgePhaseUnavailable
	remoteBridgePhaseSecretsBlocked
)

func remoteBridgeStateFromTransport(s wsremote.ConnectionState) RemoteBridgeState {
	switch s {
	case wsremote.ConnConnecting:
		return RemoteBridgeStateConnecting
	case wsremote.ConnConnected:
		return RemoteBridgeStateConnected
	case wsremote.ConnError:
		return RemoteBridgeStateError
	default:
		return RemoteBridgeStateDisconnected
	}
}

type startupStageSnapshot struct {
	stage string
	seq   int
	total int
	label string
}

func makeStartupStageSnapshot(stage string) *startupStageSnapshot {
	ev, ok := wssplash.EventForStage(stage)
	if !ok {
		return &startupStageSnapshot{
			stage: stage,
			label: wssplash.LabelForStage(stage),
		}
	}
	return &startupStageSnapshot{
		stage: ev.Stage,
		seq:   ev.Seq,
		total: ev.Total,
		label: wssplash.LabelForStage(ev.Stage),
	}
}

// startupStatusState holds the lock-free startup stage and R2 remote-bridge
// state shared by the pre-swap startup handler and the post-swap full handler.
type startupStatusState struct {
	pid    int
	bootID string

	stage        atomic.Pointer[startupStageSnapshot]
	remotePhase  atomic.Int32
	remoteBridge atomic.Pointer[wsremote.Bridge]
}

func newStartupStatusState(pid int, bootID string, remoteBridgeEnabled bool) *startupStatusState {
	s := &startupStatusState{
		pid:    pid,
		bootID: bootID,
	}
	s.stage.Store(makeStartupStageSnapshot(wssplash.StageLock))
	if remoteBridgeEnabled {
		s.remotePhase.Store(remoteBridgePhasePending)
	}
	return s
}

func (s *startupStatusState) setStage(stage string) {
	if s == nil {
		return
	}
	stage = strings.TrimSpace(stage)
	if stage == "" {
		return
	}
	s.stage.Store(makeStartupStageSnapshot(stage))
}

func (s *startupStatusState) setRemoteBridge(b *wsremote.Bridge) {
	if s == nil {
		return
	}
	if b != nil {
		// Publish the live bridge before updating the fallback phase so
		// concurrent readers transition directly from pending to transport
		// state without flickering through unavailable.
		s.remoteBridge.Store(b)
		s.remotePhase.Store(remoteBridgePhaseUnavailable)
		return
	}
	s.remoteBridge.Store(nil)
}

func (s *startupStatusState) setRemoteBridgeSecretsBlocked(blocked bool) {
	if s == nil {
		return
	}
	if blocked {
		s.remotePhase.Store(remoteBridgePhaseSecretsBlocked)
		return
	}
	s.remotePhase.CompareAndSwap(remoteBridgePhaseSecretsBlocked, remoteBridgePhaseUnavailable)
}

func (s *startupStatusState) setRemoteBridgeUnavailable() {
	if s == nil {
		return
	}
	s.remoteBridge.Store(nil)
	s.remotePhase.CompareAndSwap(remoteBridgePhaseUnwired, remoteBridgePhaseUnavailable)
	s.remotePhase.CompareAndSwap(remoteBridgePhasePending, remoteBridgePhaseUnavailable)
}

// finalizePendingRemoteBridge transitions an unresolved pending remote bridge
// to unavailable once OnMetaReady has finished (or been skipped in legacy
// fallback) without attaching a bridge or flagging secrets_blocked.
func (s *startupStatusState) finalizePendingRemoteBridge() {
	if s == nil || s.remoteBridge.Load() != nil {
		return
	}
	s.remotePhase.CompareAndSwap(remoteBridgePhasePending, remoteBridgePhaseUnavailable)
}

func (s *startupStatusState) remoteBridgeHealth() *RemoteBridgeHealth {
	if s == nil {
		return nil
	}
	if b := s.remoteBridge.Load(); b != nil {
		return &RemoteBridgeHealth{State: remoteBridgeStateFromTransport(b.ConnectionState())}
	}
	switch s.remotePhase.Load() {
	case remoteBridgePhasePending:
		return &RemoteBridgeHealth{State: RemoteBridgeStatePending}
	case remoteBridgePhaseSecretsBlocked:
		return &RemoteBridgeHealth{State: RemoteBridgeStateSecretsBlocked}
	case remoteBridgePhaseUnavailable:
		return &RemoteBridgeHealth{State: RemoteBridgeStateUnavailable}
	default:
		return nil
	}
}

func (s *startupStatusState) snapshot(ready bool) StartupStatus {
	var st *startupStageSnapshot
	if s != nil {
		st = s.stage.Load()
	}
	if st == nil {
		if ready {
			st = makeStartupStageSnapshot(wssplash.StageReady)
		} else {
			st = makeStartupStageSnapshot(wssplash.StageLock)
		}
	}
	pid := os.Getpid()
	bootID := ""
	if s != nil {
		if s.pid > 0 {
			pid = s.pid
		}
		bootID = s.bootID
	}
	return StartupStatus{
		Ready:        ready,
		Stage:        st.stage,
		Seq:          st.seq,
		Total:        st.total,
		Label:        st.label,
		PID:          pid,
		BootID:       bootID,
		RemoteBridge: s.remoteBridgeHealth(),
	}
}

type switcherMode int

const (
	switcherStartup switcherMode = iota
	switcherFull
	switcherAborted
)

// daemonHandlerSwitcher serves the loopback-only startup handler until swap
// atomically publishes the full daemon handler. Loopback /mcp/session requests
// arriving pre-swap wait until swap, abort, or client context cancellation.
type daemonHandlerSwitcher struct {
	status *startupStatusState

	full        atomic.Pointer[http.Handler]
	abortedFlag atomic.Bool

	mu      sync.Mutex
	mode    switcherMode
	swapped chan struct{}
	aborted chan struct{}
}

func newDaemonHandlerSwitcher(status *startupStatusState) *daemonHandlerSwitcher {
	return &daemonHandlerSwitcher{
		status:  status,
		swapped: make(chan struct{}),
		aborted: make(chan struct{}),
	}
}

// swap atomically transitions from startup handling to the full daemon handler.
// It returns false if the switcher was already aborted or swapped.
func (s *daemonHandlerSwitcher) swap(full http.Handler) bool {
	if full == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode != switcherStartup {
		return false
	}
	h := full
	s.full.Store(&h)
	s.mode = switcherFull
	close(s.swapped)
	return true
}

// abort terminates startup handling (or pre-publish swapped handling on
// writeEndpoint rollback), unblocking any held /mcp/session requests with 503.
func (s *daemonHandlerSwitcher) abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == switcherAborted {
		return
	}
	s.abortedFlag.Store(true)
	s.full.Store(nil)
	s.mode = switcherAborted
	close(s.aborted)
}

func (s *daemonHandlerSwitcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.abortedFlag.Load() {
		if !localViewer(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
		return
	}
	if full := s.full.Load(); full != nil {
		(*full).ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !localViewer(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case StartupStatusPath:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, s.status.snapshot(false))
	case "/health":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
	case ProxyHTTPPath:
		s.holdMCPSession(w, r)
	default:
		writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
	}
}

// heldBodyReadAhead bounds how much of a held request's body is buffered.
const heldBodyReadAhead = 1 << 20

// holdMCPSession holds r until swap, abort or client disconnect. It buffers the
// body first: net/http watches for a disconnect only once the body is read to
// its end. A body over heldBodyReadAhead is still forwarded whole, but its
// client's disconnect goes unnoticed until the hold ends.
func (s *daemonHandlerSwitcher) holdMCPSession(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		head, err := io.ReadAll(io.LimitReader(r.Body, heldBodyReadAhead+1))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		held := *r
		held.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head), r.Body), r.Body}
		r = &held
	}
	select {
	case <-s.swapped:
		if s.abortedFlag.Load() {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
			return
		}
		if full := s.full.Load(); full != nil {
			(*full).ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
	case <-s.aborted:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusServiceUnavailable, s.status.snapshot(false))
	case <-r.Context().Done():
	}
}

// earlyHTTPServer owns the daemon's single HTTP listener and Serve goroutine
// from right after dashboard.lock acquisition until StartDaemon hands ownership
// to the finished Daemon after endpoint publication and background-loop launch.
type earlyHTTPServer struct {
	dir        string
	bootID     string
	listener   net.Listener
	switcher   *daemonHandlerSwitcher
	server     *http.Server
	serveDone  chan struct{}
	baseCtx    context.Context
	baseCancel context.CancelFunc

	mu        sync.Mutex
	serveErr  error
	handedOff bool
	onPostErr func(error)
	stopOnce  sync.Once
}

func startEarlyHTTPServer(dir, bootID string, listener net.Listener, status *startupStatusState, logw io.Writer) *earlyHTTPServer {
	if logw == nil {
		logw = io.Discard
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	switcher := newDaemonHandlerSwitcher(status)
	srv := &http.Server{
		Handler:           switcher,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return baseCtx
		},
	}
	e := &earlyHTTPServer{
		dir:        dir,
		bootID:     bootID,
		listener:   listener,
		switcher:   switcher,
		server:     srv,
		serveDone:  make(chan struct{}),
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
	}
	go e.serveLoop(logw)
	return e
}

func (e *earlyHTTPServer) serveLoop(logw io.Writer) {
	// Serve returns as soon as Shutdown begins, while requests still drain, so
	// the request base context is never canceled here (see stop).
	defer close(e.serveDone)
	err := e.server.Serve(e.listener)
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return
	}
	e.mu.Lock()
	e.serveErr = err
	handedOff := e.handedOff
	onPostErr := e.onPostErr
	e.mu.Unlock()
	if !handedOff {
		e.switcher.abort()
		fmt.Fprintf(logw, "dashboard: early serve: %v\n", err)
		return
	}
	fmt.Fprintf(logw, "dashboard: serve: %v\n", err)
	if onPostErr != nil {
		onPostErr(err)
	}
}

func (e *earlyHTTPServer) err() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.serveErr
}

// handoff transfers post-startup Serve error handling to Daemon.Close once all
// background loops are running. If Serve failed right before handoff, onPostErr
// is invoked asynchronously so the caller still receives the finished Daemon
// and Close runs cleanly against started loops.
func (e *earlyHTTPServer) handoff(onPostErr func(error)) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.handedOff = true
	e.onPostErr = onPostErr
	err := e.serveErr
	e.mu.Unlock()
	if err != nil && onPostErr != nil {
		go onPostErr(err)
	}
}

// stop aborts startup handling, releases held /mcp/session callers with 503,
// drains or closes the server and listener, joins the Serve goroutine, and
// removes this boot's startup.json hint. Idempotent across rollback paths.
func (e *earlyHTTPServer) stop(drainProxy func()) {
	if e == nil {
		return
	}
	e.stopOnce.Do(func() {
		e.switcher.abort()
		ctx, cancel := context.WithTimeout(context.Background(), shutdownDeadline)
		shutdownDone := make(chan struct{})
		var shutdownErr error
		go func() {
			shutdownErr = e.server.Shutdown(ctx)
			close(shutdownDone)
		}()
		if drainProxy != nil {
			drainProxy()
		}
		<-shutdownDone
		cancel()
		e.baseCancel()
		if shutdownErr != nil {
			_ = e.server.Close()
		}
		_ = e.listener.Close()
		<-e.serveDone
		removeStartupHintIfOwned(e.dir, e.bootID)
	})
}

// ReportStartupProgress records a startup stage reached after StartDaemon
// returned ("index", "ready") for /api/daemon/startup-status.
func (d *Daemon) ReportStartupProgress(stage string) {
	d.startupStatus.setStage(stage)
}

// startupStatusSnapshot is the full handler's startup status, always ready. A
// daemon StartDaemon did not build reports the final stage.
func (d *Daemon) startupStatusSnapshot() StartupStatus {
	if d.startupStatus != nil {
		return d.startupStatus.snapshot(true)
	}
	pid := d.endpoint.PID
	if pid == 0 {
		pid = os.Getpid()
	}
	return StartupStatus{
		Ready:        true,
		Stage:        wssplash.StageReady,
		Seq:          wssplash.TotalStages,
		Total:        wssplash.TotalStages,
		Label:        wssplash.LabelForStage(wssplash.StageReady),
		PID:          pid,
		BootID:       d.bootID,
		RemoteBridge: d.remoteBridgeHealth(),
	}
}

// remoteBridgeHealth reads the bridge state from atomics only, never the
// bridge store; nil when no bridge lifecycle is wired.
func (d *Daemon) remoteBridgeHealth() *RemoteBridgeHealth {
	if d.startupStatus != nil {
		return d.startupStatus.remoteBridgeHealth()
	}
	if b := d.remoteBridge.Load(); b != nil {
		return &RemoteBridgeHealth{State: remoteBridgeStateFromTransport(b.ConnectionState())}
	}
	if d.remoteSecretsBlocked.Load() {
		return &RemoteBridgeHealth{State: RemoteBridgeStateSecretsBlocked}
	}
	switch d.remoteBridgePhase.Load() {
	case remoteBridgePhasePending:
		return &RemoteBridgeHealth{State: RemoteBridgeStatePending}
	case remoteBridgePhaseSecretsBlocked:
		return &RemoteBridgeHealth{State: RemoteBridgeStateSecretsBlocked}
	case remoteBridgePhaseUnavailable:
		return &RemoteBridgeHealth{State: RemoteBridgeStateUnavailable}
	}
	return nil
}

// handleStartupStatus serves StartupStatusPath after the handler swap, to
// loopback callers without a login.
func (d *Daemon) handleStartupStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !localViewer(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, d.startupStatusSnapshot())
}

// ReadStartupHint reads dir's startup.json loopback hint. Unknown fields are ignored.
func ReadStartupHint(dir string) (StartupHint, error) {
	path := filepath.Join(dir, startupFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return StartupHint{}, err
	}
	var hint StartupHint
	if err := json.Unmarshal(bytes.TrimSpace(raw), &hint); err != nil {
		return StartupHint{}, fmt.Errorf("parse startup hint: %w", err)
	}
	return hint, nil
}

func writeStartupHint(dir string, hint StartupHint) error {
	raw, err := json.MarshalIndent(hint, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateFile(dir, startupFileName, append(raw, '\n'))
}

// removeStartupHintIfOwned deletes dir's startup.json only when it still
// carries bootID, so a daemon never deletes a successor's hint.
func removeStartupHintIfOwned(dir, bootID string) {
	if dir == "" || bootID == "" {
		return
	}
	if hint, err := ReadStartupHint(dir); err == nil && hint.BootID == bootID {
		_ = os.Remove(filepath.Join(dir, startupFileName))
	}
}

// CleanStaleStartupHint removes dir's startup.json when its recorded PID is
// invalid or no longer alive. It returns true if a stale file was removed.
func CleanStaleStartupHint(dir string) bool {
	return cleanStaleStartupHint(dir, wsstate.ProcessAlive)
}

func cleanStaleStartupHint(dir string, pidAlive func(int) bool) bool {
	if dir == "" {
		return false
	}
	if pidAlive == nil {
		pidAlive = wsstate.ProcessAlive
	}
	path := filepath.Join(dir, startupFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var hint StartupHint
	if err := json.Unmarshal(bytes.TrimSpace(raw), &hint); err != nil || hint.PID <= 0 || !pidAlive(hint.PID) {
		return os.Remove(path) == nil
	}
	return false
}
