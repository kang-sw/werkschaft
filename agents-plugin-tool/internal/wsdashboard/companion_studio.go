package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const companionStudioRoute = "/api/companion/studio"

// CompanionStudioSession identifies a hosted co-author scoped to one local pack.
type CompanionStudioSession struct {
	ReplyID    string `json:"reply_id"`
	SessionKey string `json:"session_key"`
	PackID     string `json:"pack_id"`
	Cwd        string `json:"cwd"`
	FrameURL   string `json:"frame_url"`
}

type companionStudioBinding struct {
	session    CompanionStudioSession
	context    companionStudioContext
	validation map[string]string
	observed   map[string]companionStudioFile
	// previewWaiters wakes studio.preview callers when the browser acks a command.
	previewWaiters map[string]chan struct{}
	captureWaiters map[string]*companionStudioCaptureWaiter
	lastCapture    *CompanionStudioCaptureMetadata
}

// Ephemeral Studio data has no recovery store; Type 5 pack files are authoritative.
type companionStudioState struct {
	sessionMu    sync.Mutex
	syncMu       sync.Mutex
	mu           sync.Mutex
	byPack       map[string]*companionStudioBinding
	byReply      map[string]*companionStudioBinding
	events       map[string]*companionStudioEventHub
	captureTimer func(time.Duration) (<-chan time.Time, func())
}

// SetCompanionStudioSession installs the hosted-session provider; nil removes it.
func (d *Daemon) SetCompanionStudioSession(fn func(packID, root string) (CompanionStudioSession, error)) {
	if fn == nil {
		d.companionStudioSession.Store(nil)
	} else {
		d.companionStudioSession.Store(&fn)
	}
}

// SetCompanionStudioStop installs the non-blocking history-preserving stop hook.
// Nil removes it.
func (d *Daemon) SetCompanionStudioStop(fn func(replyID string)) {
	if d == nil {
		return
	}
	if fn == nil {
		d.companionStudioStopHook.Store(nil)
	} else {
		d.companionStudioStopHook.Store(&fn)
	}
}

func (d *Daemon) companionStudioStopGrace() time.Duration {
	if d.studioStopGrace > 0 {
		return d.studioStopGrace
	}
	return 5 * time.Second
}

func (d *Daemon) registerCompanionStudioRoutes(mux *http.ServeMux) {
	mux.HandleFunc(companionStudioRoute+"/session", d.handleCompanionStudioSession)
	mux.HandleFunc(companionStudioRoute+"/context", d.handleCompanionStudioContext)
	mux.HandleFunc(companionStudioRoute+"/capture", d.handleCompanionStudioCapture)
	mux.HandleFunc(companionStudioRoute+"/events", d.handleCompanionStudioEvents)
	mux.HandleFunc(companionPacksRoute+"/{id}/fork-local", d.handleCompanionPackFork)
	mux.HandleFunc(companionPacksRoute+"/{id}/clips-v2/unpack", d.handleCompanionPackUnpack)
}

func companionStudioWriteGate(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	if !configRouteMethod(w, r, http.MethodPost) {
		return false
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return false
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return false
	}
	return true
}

func companionStudioAuthorable(pack *companionPack) error {
	if pack == nil {
		return companionClipRefuse(http.StatusNotFound, "pack not found")
	}
	if pack.info.Source != "local" || pack.info.Schema != companionPackVRMSchema ||
		(pack.info.Origin != nil && pack.info.Origin.Kind != "local") {
		return companionClipRefuse(http.StatusConflict, "Studio requires an authorable local VRM pack; fork this pack first")
	}
	return nil
}

func (d *Daemon) handleCompanionStudioSession(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	body, ok := companionReadBody(w, r, 4096)
	if !ok {
		return
	}
	var req struct {
		PackID string `json:"pack_id"`
	}
	if json.Unmarshal(body, &req) != nil || !companionPackID.MatchString(req.PackID) {
		companionWriteError(w, http.StatusBadRequest, "pack_id is required")
		return
	}
	pack := d.companionPacks.snapshot(d.companionOptions()).byID[req.PackID]
	if err := companionStudioAuthorable(pack); err != nil {
		companionClipFail(w, err)
		return
	}
	paths, err := companionPaths(d.companionOptions())
	if err != nil {
		companionClipFail(w, err)
		return
	}
	root, err := filepath.Abs(filepath.Join(paths.packs, req.PackID))
	if err != nil {
		companionWriteError(w, 500, "cannot resolve pack directory")
		return
	}
	state := &d.companionStudio
	state.sessionMu.Lock()
	defer state.sessionMu.Unlock()
	fn := d.companionStudioSession.Load()
	if fn == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "Studio sessions are unavailable")
		return
	}
	// The provider owns liveness and reuse; invoke it again so a closed session
	// can be replaced without retaining a stale daemon-side credential.
	session, err := (*fn)(req.PackID, root)
	if err != nil {
		companionWriteError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if strings.TrimSpace(session.ReplyID) == "" || strings.TrimSpace(session.SessionKey) == "" || strings.ContainsAny(session.ReplyID, "/\\?#\r\n") {
		companionWriteError(w, http.StatusServiceUnavailable, "Studio provider returned an invalid session")
		return
	}
	session.PackID, session.Cwd = req.PackID, root
	session.FrameURL = "/s/" + url.PathEscape(session.ReplyID) + "?frame=1&compact=1&studio=1"
	state.mu.Lock()
	if state.byPack == nil {
		state.byPack = map[string]*companionStudioBinding{}
		state.byReply = map[string]*companionStudioBinding{}
	}
	if other := state.byReply[session.ReplyID]; other != nil && other.session.PackID != req.PackID {
		state.mu.Unlock()
		companionWriteError(w, 409, "Studio session is already bound to another pack")
		return
	}
	binding := state.byPack[req.PackID]
	if binding == nil {
		binding = &companionStudioBinding{}
	} else {
		delete(state.byReply, binding.session.ReplyID)
		if binding.session != session {
			binding.lastCapture = nil
			for _, waiter := range binding.captureWaiters {
				waiter.done <- CompanionStudioCaptureResult{Note: "Studio session changed"}
			}
			binding.captureWaiters = nil
		}
	}
	binding.session = session
	state.byPack[req.PackID], state.byReply[session.ReplyID] = binding, binding
	state.mu.Unlock()
	writeJSON(w, http.StatusOK, session)
}

// SetCompanionStudioGuardedStop installs a stop dispatcher that carries the
// viewer guard into its asynchronous job.
func (d *Daemon) SetCompanionStudioGuardedStop(fn func(string, func(func()))) {
	if fn == nil {
		d.companionStudioGuardedStopHook.Store(nil)
	} else {
		d.companionStudioGuardedStopHook.Store(&fn)
	}
}
