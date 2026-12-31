package wsdashboard

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssecret"
	"golang.org/x/net/websocket"
)

const remoteChatPrefix = "/api/remote/"

// SetRemoteBridge attaches the daemon-owned bridge; nil closes admission.
func (d *Daemon) SetRemoteBridge(b *wsremote.Bridge) {
	if b != nil {
		d.remoteSecretsBlocked.Store(false)
		// The bridge before the fallback phase, so a reader never sees a
		// momentary "unavailable".
		d.remoteBridge.Store(b)
		d.remoteBridgePhase.Store(remoteBridgePhaseUnavailable)
	} else {
		d.remoteBridge.Store(nil)
	}
	d.startupStatus.setRemoteBridge(b)
}

// SetRemoteBridgeSecretsBlocked records that the bridge could not open because
// its keyring or sealed store is unopenable. Attaching a bridge clears it.
func (d *Daemon) SetRemoteBridgeSecretsBlocked(blocked bool) {
	d.remoteSecretsBlocked.Store(blocked)
	if blocked {
		d.remoteBridgePhase.Store(remoteBridgePhaseSecretsBlocked)
	} else {
		d.remoteBridgePhase.CompareAndSwap(remoteBridgePhaseSecretsBlocked, remoteBridgePhaseUnavailable)
	}
	d.startupStatus.setRemoteBridgeSecretsBlocked(blocked)
}

// SetRemoteBridgeUnavailable records that the bridge could not open for a
// reason other than its secrets. It never overrides a secrets-blocked state.
func (d *Daemon) SetRemoteBridgeUnavailable() {
	d.remoteBridge.Store(nil)
	d.remoteBridgePhase.CompareAndSwap(remoteBridgePhaseUnwired, remoteBridgePhaseUnavailable)
	d.remoteBridgePhase.CompareAndSwap(remoteBridgePhasePending, remoteBridgePhaseUnavailable)
	d.startupStatus.setRemoteBridgeUnavailable()
}

// remoteBridgeSecretsMessage names files only, never paths or error text.
const remoteBridgeSecretsMessage = "remote bridge is unavailable: " + wssecret.KeyringName + " or " + wsremote.BridgeDBName +
	" (including -wal and -shm) could not be opened. Restore the matching keyring and files if possible. " +
	"If recovery is impossible, stop the daemon and run `ws-mcp credential reset-keyring` to list affected files. " +
	"`ws-mcp credential reset-keyring --confirm` moves aside the keyring, credentials.json and the bridge database with their sidecars. Sign in and pair again afterwards."

type remoteSessionDirectory struct {
	d        *Daemon
	classify func(string) wsremote.SessionClass
}

// RemoteSessionDirectory reads only existing RAM projections. In particular,
// lastKnown's nil-cache fallback reads disk, so it must never be called on nil.
func (d *Daemon) RemoteSessionDirectory(classify func(string) wsremote.SessionClass) wsremote.SessionDirectoryProvider {
	return remoteSessionDirectory{d, classify}
}

func (p remoteSessionDirectory) ListSessions() []wsremote.SessionDirectoryEntry {
	entries := []wsremote.SessionDirectoryEntry{}
	owned := p.d.remoteHostedOwners()
	if p.d.index != nil {
		for s := range p.d.index.sessionRows() {
			if p.eligible(s) {
				entries = append(entries, p.entryWithOwners(s, owned))
			}
		}
	}
	return entries
}

func (p remoteSessionDirectory) GetSession(id string) (wsremote.SessionDirectoryEntry, bool) {
	return p.getSession(id, true)
}

// PeekSession supplies change notifications with the configured classifier
// without promoting cold hydration or computing task counts used only by full reads.
func (p remoteSessionDirectory) PeekSession(id string) (wsremote.SessionDirectoryEntry, bool) {
	if p.d.index != nil {
		if s, ok := p.d.index.PeekSession(id); ok && p.eligible(s) {
			return p.entryBase(s), true
		}
	}
	return wsremote.SessionDirectoryEntry{}, false
}

func (p remoteSessionDirectory) getSession(id string, demand bool) (wsremote.SessionDirectoryEntry, bool) {
	if p.d.index != nil {
		lookup := p.d.index.PeekSession
		if demand {
			lookup = p.d.index.Session
		}
		if s, ok := lookup(id); ok && p.eligible(s) {
			return p.entry(s), true
		}
	}
	return wsremote.SessionDirectoryEntry{}, false
}

// eligible keeps every directory consumer on the same top-level address book.
// All checks use RAM projections; stopped hosted conversations remain addressable.
func (p remoteSessionDirectory) eligible(s Session) bool {
	if !s.Hosted && (s.EndedAt != "" || !s.Live) || s.Lifecycle == SessionPendingDeletion {
		return false
	}
	return p.admissible(s)
}

// RemoteSessionAdmissionAllowed applies the directory's identity and visibility
// policy to an indexed Session while retaining the classifier's stopped-session
// result for ended or pending-deletion sessions.
func (d *Daemon) RemoteSessionAdmissionAllowed(s Session) bool {
	return d != nil && (remoteSessionDirectory{d: d}).admissible(s)
}

func (p remoteSessionDirectory) admissible(s Session) bool {
	role := p.d.remoteCompanionRole(s.ReplyID)
	if role == "companion-body" || role == "rig-studio" {
		return false
	}
	brain := role == "companion-work" && p.d.CompanionRemoteEligible(s.ReplyID)
	if role != "" && !brain {
		return false
	}
	if s.Hidden || s.Unlisted && !brain || s.Lifecycle == SessionArchived {
		return false
	}
	return !sessionIsChild(s, p.d.cardBound, p.d.agents)
}

func (p remoteSessionDirectory) entry(s Session) wsremote.SessionDirectoryEntry {
	return p.entryWithOwners(s, p.d.remoteHostedOwners())
}

func (p remoteSessionDirectory) entryWithOwners(s Session, owned map[string]int) wsremote.SessionDirectoryEntry {
	entry := p.entryBase(s)
	entry.SubagentCount, entry.BackgroundTaskCount = p.d.remoteTaskCountsWithOwners(s.ReplyID, owned)
	return entry
}

// entryBase retains the classifier and display projection without owner snapshots
// or descendant task traversal, which notification comparisons do not consume.
func (p remoteSessionDirectory) entryBase(s Session) wsremote.SessionDirectoryEntry {
	compacting := false
	if host, ok := p.d.agents.(AgentSessionMetaHost); ok && s.Hosted {
		if meta, found := host.SessionMeta(s.ReplyID); found {
			// Retire-first compaction drops the holder (HostStopped / !Live) while
			// the summarizer owns the open hosted conversation in RAM.
			compacting = sessionCompacting(s.Registration, s.Lifecycle, s.EndedAt == "" && !s.Hidden, meta.Compacting)
		}
	}
	mode := wsremote.ManualPoll
	stopped := s.EndedAt != "" || s.Lifecycle == SessionStopped || !s.Live
	wakeable := p.d.RemoteSessionWakeable(s.ReplyID)
	if compacting {
		mode = wsremote.AutoWake
		stopped = false
	} else {
		if p.classify != nil {
			mode = p.classify(s.ReplyID)
		} else if stopped {
			mode = wsremote.Stopped
		} else if s.Hosted {
			mode = wsremote.AutoWake
		}
		if wakeable {
			mode = wsremote.AutoWake
			stopped = false
		} else {
			stopped = stopped || mode == wsremote.Stopped
		}
	}
	workspace, worktree, plain := p.workspace(s.Registration)
	dir, branch, ok := p.d.rail.cachedWorktreeInfo(worktree)
	if !ok {
		dir = filepath.Base(filepath.Clean(worktree))
	}
	state, status := "stopped", "stopped"
	if !stopped {
		status = "active"
		if compacting {
			state = "busy"
		} else {
			state = "idle"
			if p.d.snapshots != nil {
				state = remoteTurnState(p.d.snapshots.lastKnown(p.d.dir, s.ReplyID))
			}
		}
	}
	updated := s.SnapshotUpdatedAt
	// HeartbeatAt is projected as now for owned sessions: it is liveness,
	// not observed activity, and must not advance directory timestamps on reads.
	for _, raw := range []string{s.LastCallAt, s.RegisteredAt} {
		if at, err := time.Parse(time.RFC3339Nano, raw); err == nil && at.After(updated) {
			updated = at
		}
	}
	label := s.Label
	if p.d.remoteCompanionRole(s.ReplyID) == "companion-work" {
		label = "Companion Brain"
	}
	return wsremote.SessionDirectoryEntry{
		RemoteWakeable: wakeable,
		WorkspaceKey:   remoteDirectoryKey(workspace), WorkspaceName: remoteDirectoryName(workspace),
		WorktreeKey: remoteDirectoryKey(worktree), IsRoot: !plain && samePath(workspace, worktree), IsPlainFolder: plain,
		SessionReplyID: s.ReplyID, SessionLabel: label, DirName: dir, BranchName: branch,
		Harness: s.Harness, Hosted: s.Hosted, BindingMode: wsremote.Unbound,
		DeliveryMode: mode, TurnState: state, Status: status, UpdatedAt: updated,
	}
}

// Use the rail's repository identity without its cold filesystem fallback.
// Directory refreshes neither probe metadata nor enqueue a rail read.
func (p remoteSessionDirectory) workspace(reg Registration) (string, string, bool) {
	root := ""
	if reg.GitCommonDir != "" {
		root = railRepoRoot(reg)
		if root == "" {
			return reg.Project, reg.Project, true
		}
	}
	project := admissionPathKey(reg.Project)
	bestRoot, bestPath, bestKey := "", "", ""
	consider := func(repo, path string) {
		if root != "" && !samePath(repo, root) {
			return
		}
		key := admissionPathKey(path)
		if reg.Project == "" || path == "" || !railPathUnder(key, project) {
			return
		}
		if len(key) > len(bestKey) || len(key) == len(bestKey) && (repo < bestRoot || repo == bestRoot && path < bestPath) {
			bestRoot, bestPath, bestKey = repo, path, key
		}
	}
	if l := p.d.rail; l != nil {
		l.mu.Lock()
		for repoRoot, repo := range l.repos {
			if !repo.Read {
				continue
			}
			consider(repoRoot, repoRoot)
			for _, entry := range repo.Entries {
				consider(repoRoot, entry.Path)
			}
		}
		l.mu.Unlock()
	}
	if bestPath != "" {
		return bestRoot, bestPath, false
	}
	if root == "" {
		if cached, ok := railFallbacks.Load(reg.Project); ok {
			root = cached.(string)
		}
	}
	if root != "" {
		worktree := reg.Project
		if railPathUnder(admissionPathKey(root), project) {
			worktree = root
		}
		return root, worktree, false
	}
	return reg.Project, reg.Project, true
}

func remoteDirectoryKey(path string) string {
	if path == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(admissionPathKey(path)))
	return fmt.Sprintf("%x", sum[:16])
}

func remoteDirectoryName(path string) string {
	if path == "" {
		return ""
	}
	name := filepath.Base(filepath.Clean(path))
	if name == string(filepath.Separator) || name == "." || name == filepath.VolumeName(path)+string(filepath.Separator) {
		return ""
	}
	return name
}

func remoteTurnState(snap *wslive.Snapshot) string {
	if snap != nil && leadWorking(snap.Lead.Phase) {
		return "busy"
	}
	return "idle"
}

func (d *Daemon) notifyRemoteSession(replyID string) {
	if b := d.remoteBridge.Load(); b != nil {
		b.NotifySessionProjection(replyID, (remoteSessionDirectory{d: d}).PeekSession)
	}
}

func remoteChatError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, struct {
		Error *wsremote.APIError `json:"error"`
	}{&wsremote.APIError{Code: code, Message: message}})
}

func remoteChatErrorDetail(w http.ResponseWriter, status int, code, message string, detail map[string]any) {
	writeJSON(w, status, struct {
		Error *wsremote.APIError `json:"error"`
	}{&wsremote.APIError{Code: code, Message: message, Detail: detail}})
}

// The bridge predates a not-started sentinel; match its exact lifecycle error.
func remoteChatBridgeUnavailable(err error) bool {
	return errors.Is(err, wsremote.ErrClosed) || err != nil && err.Error() == "wsremote: bridge is not started"
}

// The outer access/host guards still authorize every request. This prefix-only
// adapter makes their refusals follow the remote API's error contract as well.
func (d *Daemon) remoteChatGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, remoteChatPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !remoteChatAllowed(w, r) {
			return
		}
		next.ServeHTTP(&remoteGuardWriter{ResponseWriter: w}, r)
	})
}

func remoteChatAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !localViewer(r) || crossSiteFetch(r) {
		remoteChatError(w, 403, "forbidden", "remote chat requires a local same-origin viewer")
		return false
	}
	mutating := r.Method == http.MethodPut || r.Method == http.MethodPost || r.Method == http.MethodDelete
	if (mutating || r.Header.Get("Origin") != "") && !sameOrigin(r) {
		remoteChatError(w, 403, "forbidden", "same-origin request required")
		return false
	}
	if r.URL.Path == remoteChatPrefix+"local/ws" && !wsOriginAllowed(r) {
		remoteChatError(w, 403, "forbidden", "same-origin WebSocket required")
		return false
	}
	if strings.Contains(r.URL.Path, "//") || strings.Contains(r.URL.Path, "/./") || strings.Contains(r.URL.Path, "/../") {
		remoteChatError(w, 400, "invalid_request", "invalid remote route path")
		return false
	}
	return true
}

type remoteGuardWriter struct {
	http.ResponseWriter
	wrote, refused, route bool
}

func (w *remoteGuardWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if status >= 400 && (!w.route || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json")) {
		w.refused = true
		code := "forbidden"
		if status == http.StatusUnauthorized {
			code = "unauthorized"
		}
		remoteChatError(w.ResponseWriter, status, code, http.StatusText(status))
		return
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *remoteGuardWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}
func (w *remoteGuardWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("WebSocket upgrade unavailable")
	}
	return h.Hijack()
}

// MaxBytesReader reports oversize input even when the first JSON value fits;
// a second decode also rejects trailing values, garbage, and truncated bodies.
func remoteChatBody(w http.ResponseWriter, r *http.Request, dst any, emptyOK bool) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	var raw json.RawMessage
	err := dec.Decode(&raw)
	if err == nil {
		if len(raw) == 0 || raw[0] != '{' {
			err = errors.New("object required")
		} else {
			err = json.Unmarshal(raw, dst)
		}
	}
	if emptyOK && errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		var extra any
		err = dec.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	remoteChatError(w, 400, "invalid_request", "invalid JSON request body")
	return false
}

func (d *Daemon) registerRemoteChatRoutes(mux *http.ServeMux) {
	mux.HandleFunc(remoteChatPrefix, d.handleRemoteChat)
}

func (d *Daemon) handleRemoteChat(w http.ResponseWriter, r *http.Request) {
	// Inner middleware (accessGuard's latency timing writer) may wrap the
	// guard's writer.
	if g, ok := findWriter[*remoteGuardWriter](w); ok {
		g.route = true
	}
	w.Header().Set("Cache-Control", "no-store")
	if !remoteChatAllowed(w, r) {
		return
	}
	b := d.remoteBridge.Load()
	if b == nil {
		msg := "remote bridge is unavailable"
		if d.remoteSecretsBlocked.Load() && r.Method == http.MethodGet && strings.TrimPrefix(r.URL.Path, remoteChatPrefix) == "serve/status" {
			msg = remoteBridgeSecretsMessage
		}
		remoteChatError(w, 503, "bridge_unavailable", msg)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, remoteChatPrefix)
	if path == "serve/mesh" || strings.HasPrefix(path, "serve/mesh/") {
		d.handleRemoteMesh(w, r, b, strings.TrimPrefix(path, "serve/mesh"))
		return
	}
	if strings.HasPrefix(path, "serve/account/") {
		d.handleRemoteAccount(w, r, b, strings.TrimPrefix(path, "serve/account/"))
		return
	}
	method := ""
	switch path {
	case "sessions", "serve/status", "serve/cf-deploy/status", "devices", "local/ws":
		method = http.MethodGet
	case "serve/config", "serve/pwa-origin":
		method = http.MethodPut
	case "serve/health", "serve/disconnect", "serve/cf-deploy/verify", "serve/cf-deploy/teardown", "serve/cf-deploy/start", "serve/cf-deploy/cancel", "pair/create":
		method = http.MethodPost
	default:
		switch {
		case strings.HasPrefix(path, "sessions/"):
			method = http.MethodPut
		case strings.HasPrefix(path, "devices/"):
			method = http.MethodDelete
		default:
			remoteChatError(w, 404, "not_found", "unknown remote route")
			return
		}
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		remoteChatError(w, 405, "method_not_allowed", "method not allowed")
		return
	}
	switch path {
	case "sessions":
		writeJSON(w, 200, map[string]any{"entries": b.ListSessions()})
	case "serve/status":
		writeJSON(w, 200, b.ServeStatus())
	case "serve/pwa-origin":
		var req struct {
			PWAOrigin string `json:"pwa_origin"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		view, err := b.UpdatePWAOrigin(r.Context(), req.PWAOrigin)
		if remoteChatBridgeUnavailable(err) {
			remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
		} else if err != nil {
			remoteChatError(w, 400, "invalid_request", "invalid PWA origin")
		} else {
			writeJSON(w, 200, view)
		}
	case "serve/config":
		var req wsremote.ServeConfigUpdate
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		view, err := b.UpdateServeConfig(r.Context(), req)
		if remoteAccountTypedError(w, err) {
			return
		}
		if errors.Is(err, wsremote.ErrDeployRunning) {
			remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
			return
		}
		if err != nil {
			remoteChatError(w, 400, "invalid_request", "invalid relay configuration")
			return
		}
		writeJSON(w, 200, view)
	case "serve/health":
		var req struct {
			RelayURL  string `json:"relay_url"`
			HostToken string `json:"host_token"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		if strings.TrimSpace(req.RelayURL) == "" {
			remoteChatError(w, 400, "invalid_request", "relay_url is required")
			return
		}
		health, _ := b.CheckServeHealth(r.Context(), req.RelayURL, req.HostToken)
		// A custom relay can return arbitrary diagnostic text, including reflected
		// credentials. Preserve health/auth outcomes with a fixed public diagnostic.
		if health.Protocol != "ws-remote-relay/v1" {
			health.Protocol = ""
		}
		if health.Error != nil {
			code := "relay_health_error"
			switch health.Error.Code {
			case "unauthorized", "invalid_relay_protocol", "rate_limited":
				code = health.Error.Code
			}
			health.Error = &wsremote.APIError{Code: code, Message: "relay health or authentication check failed"}
		}
		writeJSON(w, 200, health)
	case "serve/cf-deploy/start":
		var req struct {
			AccountID string `json:"account_id"`
		}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		status, err := b.StartCFDeploy(req.AccountID)
		if remoteAccountTypedError(w, err) {
			return
		}
		if errors.Is(err, wsremote.ErrDeployRunning) {
			remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
			return
		}
		if err != nil {
			remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
			return
		}
		writeJSON(w, 200, map[string]any{"job_id": status.JobID, "state": wsremote.DeployRunning})
	case "serve/cf-deploy/verify":
		var req struct{}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		status, err := b.VerifyPendingCFDeploy()
		switch {
		case errors.Is(err, wsremote.ErrDeployRunning):
			remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
		case errors.Is(err, wsremote.ErrNoPendingDeploy):
			remoteChatError(w, 409, "no_pending_deploy", "no pending Cloudflare deployment to verify")
		case remoteChatBridgeUnavailable(err):
			remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
		case err != nil:
			remoteChatError(w, 409, "invalid_pending_deploy", "pending Cloudflare deployment could not be verified")
		default:
			writeJSON(w, 200, map[string]any{"job_id": status.JobID, "state": wsremote.DeployRunning})
		}
	case "serve/disconnect":
		var req struct{}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		view, err := b.DisconnectRemote(r.Context())
		if remoteAccountTypedError(w, err) {
			return
		}
		switch {
		case errors.Is(err, wsremote.ErrDeployRunning):
			remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
		case remoteChatBridgeUnavailable(err):
			remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
		case err != nil:
			remoteChatError(w, 500, "disconnect_failed", "remote connection could not be disconnected")
		default:
			writeJSON(w, 200, view)
		}
	case "serve/cf-deploy/teardown":
		var req struct {
			Force     bool   `json:"force"`
			AccountID string `json:"account_id"`
		}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		view, err := b.TeardownCFWorker(r.Context(), req.AccountID, req.Force)
		if remoteAccountTypedError(w, err) {
			return
		}
		var stepErr *wsremote.DeployStepError
		switch {
		case errors.Is(err, wsremote.ErrDeployRunning):
			remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
		case errors.As(err, &stepErr):
			switch stepErr.Code {
			case wsremote.DeployMultipleAccountsSelect:
				accounts := stepErr.Accounts
				if accounts == nil {
					accounts = []wsremote.DeployAccount{}
				}
				remoteChatErrorDetail(w, 409, "multiple_accounts_select", "select a Cloudflare account", map[string]any{"accounts": accounts})
			case wsremote.DeployErrorAuthRequired:
				remoteChatError(w, 401, "auth_required", "Cloudflare authentication is required")
			default:
				remoteChatError(w, 502, "teardown_failed", "Cloudflare worker deletion failed")
			}
		case remoteChatBridgeUnavailable(err):
			remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
		case err != nil:
			remoteChatError(w, 502, "teardown_failed", "Cloudflare worker deletion failed")
		default:
			writeJSON(w, 200, view)
		}
	case "serve/cf-deploy/status":
		writeJSON(w, 200, b.CFDeployStatus())
	case "serve/cf-deploy/cancel":
		var req struct{}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		writeJSON(w, 200, map[string]bool{"cancelled": b.CancelCFDeploy()})
	case "pair/create":
		var req wsremote.PairingCreateOptions
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		result, err := b.CreatePairing(r.Context(), req)
		if err != nil {
			remotePairError(w, err)
			return
		}
		writeJSON(w, 200, result)
	case "devices":
		writeJSON(w, 200, map[string]any{"devices": b.ListDevices()})
	case "local/ws":
		if !remoteWebSocketUpgrade(r) {
			remoteChatError(w, 400, "invalid_request", "valid WebSocket upgrade required")
			return
		}
		d.serveRemoteLocalWS(w, r, b)
	default:
		if strings.HasPrefix(path, "sessions/") {
			id := strings.TrimSuffix(strings.TrimPrefix(path, "sessions/"), "/binding")
			if !strings.HasSuffix(path, "/binding") || !ValidReplyID(id) || strings.Contains(id, "/") {
				remoteChatError(w, 400, "invalid_request", "invalid session path")
				return
			}
			var req struct {
				Mode wsremote.BindingMode `json:"binding_mode"`
			}
			if !remoteChatBody(w, r, &req, false) {
				return
			}
			if req.Mode != wsremote.Unbound && req.Mode != wsremote.LocalOnly && req.Mode != wsremote.RemoteBound {
				remoteChatError(w, 400, "invalid_request", "invalid binding_mode")
				return
			}
			// Serialize validation and writes with replacement publication. A late
			// OFF addressed to the retired Brain follows its in-memory alias.
			d.companionRemoteMu.Lock()
			defer d.companionRemoteMu.Unlock()
			id = d.remoteBindingTarget(id, req.Mode)
			if _, ok := d.RemoteSessionDirectory(nil).GetSession(id); !ok {
				if d.remoteClosedBrainOff(id, req.Mode) {
					// Bridge.SetSessionBinding intentionally requires directory
					// visibility; this revocation must never grant that visibility.
					if err := d.companionRemoteBindings.Load().SetBinding(id, wsremote.Unbound); err != nil {
						remoteChatError(w, 400, "invalid_request", "session binding could not be updated")
						return
					}
					b.NotifyDirectoryChanged()
					writeJSON(w, 200, map[string]any{"entry": wsremote.SessionDirectoryEntry{SessionReplyID: id, BindingMode: wsremote.Unbound, UpdatedAt: time.Now().UTC()}})
					return
				}
				remoteChatError(w, 404, "unknown_session", "unknown session")
				return
			}
			entry, err := b.SetSessionBinding(id, req.Mode)
			if err != nil {
				remoteChatError(w, 400, "invalid_request", "session binding could not be updated")
				return
			}
			writeJSON(w, 200, map[string]any{"entry": entry})
		} else {
			id := strings.TrimPrefix(path, "devices/")
			if id == "" || strings.Contains(id, "/") {
				remoteChatError(w, 400, "invalid_request", "invalid device path")
				return
			}
			err := b.RevokeDevice(r.Context(), id)
			var remoteErr *wsremote.Error
			if errors.As(err, &remoteErr) && remoteErr.Code == wsremote.PeerUnavailable {
				remoteChatError(w, 404, "device_not_found", "unknown device")
				return
			}
			if err != nil {
				remoteChatError(w, 502, "revoke_failed", "device revocation could not be completed")
				return
			}
			writeJSON(w, 200, map[string]bool{"revoked": true})
		}
	}
}

// Relay diagnostics are untrusted. Only expose known codes with fixed text;
// never reflect a relay message or detail that could contain credentials.
func remotePairError(w http.ResponseWriter, err error) {
	var api *wsremote.APIError
	if errors.As(err, &api) {
		switch api.Code {
		case "unauthorized":
			remoteChatError(w, 401, api.Code, "relay authentication failed")
			return
		case "rate_limited":
			remoteChatError(w, 429, api.Code, "relay pairing rate limit reached")
			return
		case "account_pairing_unavailable":
			remoteChatError(w, 409, api.Code, "account pairing is unavailable")
			return
		case "invalid_request":
			remoteChatError(w, 400, api.Code, "invalid pairing options")
			return
		case "relay_not_configured":
			remoteChatError(w, 409, api.Code, "relay is not configured")
			return
		}
	}
	remoteChatError(w, 502, "pairing_failed", "relay pairing failed")
}

// x/net/websocket hijacks before validating its handshake. Validate here so
// malformed upgrade requests still receive the API's no-store JSON error.
func remoteWebSocketUpgrade(r *http.Request) bool {
	if !wsUpgrade(r) || r.Header.Get("Sec-WebSocket-Version") != "13" {
		return false
	}
	connection := false
	for _, value := range r.Header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				connection = true
			}
		}
	}
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	if !connection || err != nil || len(key) != 16 {
		return false
	}
	_, err = url.ParseRequestURI("ws://" + r.Host + r.URL.RequestURI())
	return err == nil
}

// Keep the underlying socket so shutdown can interrupt x/net's locked writer:
// websocket.Conn.Close itself first waits to write a close control frame.
type remoteSocketWriter struct {
	http.ResponseWriter
	conn net.Conn
}

func (w *remoteSocketWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := w.ResponseWriter.(http.Hijacker).Hijack()
	w.conn = conn
	return conn, buf, err
}

func (d *Daemon) serveRemoteLocalWS(w http.ResponseWriter, r *http.Request, b *wsremote.Bridge) {
	socket := &remoteSocketWriter{ResponseWriter: w}
	websocket.Server{
		Config: websocket.Config{Header: http.Header{"Cache-Control": {"no-store"}}},
		Handshake: func(config *websocket.Config, _ *http.Request) error {
			// The route has checked Origin; this endpoint negotiates no subprotocol.
			config.Protocol = nil
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			ws.MaxPayloadBytes = 128 << 10
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			connID := fmt.Sprintf("drawer-%d", d.remoteConnID.Add(1))
			out, detach := b.LocalTransport().Attach(connID)
			defer detach()
			snap, err := b.InitialLocalSnapshot()
			if err != nil {
				_ = ws.Close()
				return
			}
			// Only this goroutine writes, including the initial snapshot. It also
			// closes the socket on daemon stop to release the blocking reader.
			errCh := make(chan []byte, 4)
			readDone, writeDone := make(chan struct{}), make(chan struct{})
			closeDone := make(chan struct{})
			go func() {
				defer close(closeDone)
				select {
				case <-d.stop:
				case <-ctx.Done():
				case <-readDone:
				}
				// Interrupt a blocked write as well as the reader on daemon shutdown.
				_ = socket.conn.Close()
			}()
			go func() {
				defer close(writeDone)
				defer cancel()
				defer ws.Close()
				send := func(raw []byte) error {
					_ = ws.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
					return websocket.Message.Send(ws, string(raw))
				}
				if send(snap) != nil {
					return
				}
				b.NotifyLocalAttached()
				for {
					select {
					case <-d.stop:
						return
					case <-ctx.Done():
						return
					case <-readDone:
						return
					case raw, ok := <-out:
						if !ok || send(raw) != nil {
							return
						}
					case raw := <-errCh:
						if send(raw) != nil {
							return
						}
					}
				}
			}()
			for {
				var frame string
				if websocket.Message.Receive(ws, &frame) != nil {
					break
				}
				if err := b.LocalTransport().SubmitClientFrame(ctx, connID, []byte(frame)); err != nil {
					if errors.Is(err, wsremote.ErrClosed) || ctx.Err() != nil {
						break
					}
					select {
					case errCh <- []byte(`{"type":"error","code":"invalid_frame","message":"invalid local client frame"}`):
					default:
					}
				}
			}
			close(readDone)
			cancel()
			<-writeDone
			<-closeDone
		},
	}.ServeHTTP(socket, r)
}
