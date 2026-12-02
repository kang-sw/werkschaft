package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// DaemonGrantsPath is the local-viewer endpoint listing active timed
	// auto-approval grants.
	DaemonGrantsPath = "/api/daemon/grants"
	// DaemonGrantsRevokePath is the TrustedWrite endpoint revoking active
	// timed auto-approval grants.
	DaemonGrantsRevokePath = "/api/daemon/grants/revoke"
	// DaemonGrantStateEvent pushes the full active grant list to connected
	// local bridge tabs on grant add/extend or revoke.
	DaemonGrantStateEvent = "daemon-grant-state"

	daemonGrantsRevokeMaxBytes = 16 << 10
	daemonMCPToolNameMaxLen    = 128
)

// DaemonPermissionScope is a canonical, normalized permission scope with a
// display kind and concise label.
type DaemonPermissionScope struct {
	Scope string `json:"scope"`
	Kind  string `json:"kind"`  // "curl" | "ui" | "mcp"
	Label string `json:"label"` // concise display label
}

// DaemonPermissionRequest is the structured input to ws/daemon.request_permission.
type DaemonPermissionRequest struct {
	SessionID       string   `json:"session_id,omitempty"`
	Scopes          []string `json:"scopes"`
	DurationMinutes int      `json:"duration_minutes"`
	Reason          string   `json:"reason"`
	AllowMCP        bool     `json:"allow_mcp,omitempty"`       // true only for companion-work
	CompanionPause  bool     `json:"companion_pause,omitempty"` // true for companion-work
	TabID           string   `json:"tab_id,omitempty"`
}

// DaemonPermissionResult is the settled outcome of DaemonRequestPermission.
type DaemonPermissionResult struct {
	Approved      bool     `json:"approved"`
	FastPass      bool     `json:"fast_pass"`
	GrantedTTLSec int      `json:"granted_ttl_sec"`
	Scopes        []string `json:"scopes"`
	ExpiresAt     int64    `json:"expires_at"`
}

// DaemonGrantSnapshot is an immutable snapshot of one active timed grant.
type DaemonGrantSnapshot struct {
	GrantID         string `json:"grant_id"`
	CallerSessionID string `json:"caller_session_id"`
	CallerLabel     string `json:"caller_label"`
	Scope           string `json:"scope"`
	Kind            string `json:"kind"`
	Label           string `json:"label"`
	Source          string `json:"source"`
	TTLSec          int    `json:"ttl_sec"`
	CreatedAt       int64  `json:"created_at"`
	ExpiresAt       int64  `json:"expires_at"`
}

// NormalizeDaemonScope validates and canonicalizes a single exact permission
// scope. Wildcards and whitespace are always rejected. mcp: scopes are
// accepted only when allowMCP is true.
func NormalizeDaemonScope(raw string, allowMCP bool) (DaemonPermissionScope, error) {
	if raw == "" {
		return DaemonPermissionScope{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: "scope must be non-empty",
		}
	}
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return DaemonPermissionScope{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: fmt.Sprintf("scope %q must not contain whitespace or control characters", raw),
		}
	}
	if strings.Contains(raw, "*") {
		return DaemonPermissionScope{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: fmt.Sprintf("scope %q must not contain wildcards", raw),
		}
	}

	if rest, ok := strings.CutPrefix(raw, "daemon.curl:"); ok {
		rawMethod, rawPath, hasColon := strings.Cut(rest, ":")
		if !hasColon || rawMethod == "" || rawPath == "" {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("invalid daemon.curl scope %q (expected daemon.curl:<METHOD>:<path>)", raw),
			}
		}
		if strings.ContainsAny(rawPath, "?#") {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("daemon.curl scope %q must not contain query or fragment", raw),
			}
		}
		method, err := normalizeDaemonCurlMethod(rawMethod)
		if err != nil {
			return DaemonPermissionScope{}, err
		}
		if method == http.MethodGet || method == http.MethodHead {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("%s requests do not require approval and cannot be scoped", method),
			}
		}
		cleanPath, err := validateDaemonCurlPath(rawPath)
		if err != nil {
			return DaemonPermissionScope{}, err
		}
		if isDaemonCurlForbiddenPath(cleanPath) {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "forbidden_path",
				Message: fmt.Sprintf("path %q is forbidden for daemon.curl", cleanPath),
			}
		}
		return DaemonPermissionScope{
			Scope: "daemon.curl:" + method + ":" + cleanPath,
			Kind:  "curl",
			Label: method + " " + cleanPath,
		}, nil
	}

	if action, ok := strings.CutPrefix(raw, "daemon.ui:"); ok {
		switch action {
		case "click_ref", "fill_ref":
			return DaemonPermissionScope{
				Scope: "daemon.ui:" + action,
				Kind:  "ui",
				Label: "daemon.ui · " + action,
			}, nil
		default:
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("unsupported daemon.ui scope action %q (allowed: click_ref, fill_ref)", action),
			}
		}
	}

	if toolName, ok := strings.CutPrefix(raw, "mcp:"); ok {
		if !allowMCP {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: "mcp: scopes are only permitted for companion-work callers",
			}
		}
		if !validDaemonMCPToolName(toolName) {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("invalid mcp scope tool name %q", toolName),
			}
		}
		lowerTool := strings.ToLower(toolName)
		if lowerTool == "daemon" || strings.HasPrefix(lowerTool, "daemon.") {
			return DaemonPermissionScope{}, &DaemonControlError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("daemon tools must use daemon.curl: or daemon.ui: scopes, not %q", raw),
			}
		}
		return DaemonPermissionScope{
			Scope: "mcp:" + toolName,
			Kind:  "mcp",
			Label: "mcp · " + toolName,
		}, nil
	}

	return DaemonPermissionScope{}, &DaemonControlError{
		Code:    "invalid_request",
		Message: fmt.Sprintf("unsupported scope %q (allowed prefixes: daemon.curl:, daemon.ui:, mcp:)", raw),
	}
}

func validDaemonMCPToolName(name string) bool {
	if name == "" || len(name) > daemonMCPToolNameMaxLen {
		return false
	}
	first := name[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
		return false
	}
	if name[len(name)-1] == '.' || strings.Contains(name, "..") {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

type daemonGrantKey struct {
	callerSessionID string
	scope           string
}

type daemonGrantEntry struct {
	grantID         string
	callerSessionID string
	callerLabel     string
	scope           string
	kind            string
	label           string
	source          string
	ttlSec          int
	createdAt       int64
	expiresAt       int64
}

// daemonGrantStore is a pure in-memory TTL auto-approval store (zero disk I/O).
// Lock ordering with daemonBridge: pushMu -> daemonBridge.mu -> grants.mu.
type daemonGrantStore struct {
	pushMu sync.Mutex
	mu     sync.Mutex
	now    func() time.Time
	grants map[daemonGrantKey]*daemonGrantEntry
}

func (s *daemonGrantStore) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *daemonGrantStore) pruneLocked(nowMs int64) {
	for k, e := range s.grants {
		if e.expiresAt <= nowMs {
			delete(s.grants, k)
		}
	}
}

// Check reports whether callerSessionID holds an unexpired grant for scope.
func (s *daemonGrantStore) Check(callerSessionID, scope string) bool {
	callerSessionID = strings.TrimSpace(callerSessionID)
	scope = strings.TrimSpace(scope)
	if callerSessionID == "" || scope == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := s.nowTime().UnixMilli()
	s.pruneLocked(nowMs)
	e := s.grants[daemonGrantKey{callerSessionID: callerSessionID, scope: scope}]
	return e != nil && e.expiresAt > nowMs
}

// HasAllWithMinTTL reports whether callerSessionID holds active grants for all
// listed scopes with at least minTTL remaining, returning the earliest expiry
// timestamp across those scopes.
func (s *daemonGrantStore) HasAllWithMinTTL(callerSessionID string, scopes []string, minTTL time.Duration) (bool, int64) {
	callerSessionID = strings.TrimSpace(callerSessionID)
	if callerSessionID == "" || len(scopes) == 0 {
		return false, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowTime()
	nowMs := now.UnixMilli()
	s.pruneLocked(nowMs)
	minExpMs := now.Add(minTTL).UnixMilli()
	var earliest int64
	for _, sc := range scopes {
		e := s.grants[daemonGrantKey{callerSessionID: callerSessionID, scope: sc}]
		if e == nil || e.expiresAt < minExpMs {
			return false, 0
		}
		if earliest == 0 || e.expiresAt < earliest {
			earliest = e.expiresAt
		}
	}
	return true, earliest
}

// Grant upserts or extends grants for callerSessionID over items for ttl.
// Extending an active grant preserves its original grant_id, caller_label, and
// created_at while advancing expires_at to max(existing, now+ttl).
func (s *daemonGrantStore) Grant(callerSessionID, callerLabel string, items []DaemonPermissionScope, ttl time.Duration, source string) ([]string, int64) {
	callerSessionID = strings.TrimSpace(callerSessionID)
	if callerSessionID == "" || ttl <= 0 || len(items) == 0 {
		return nil, 0
	}
	callerLabel = strings.TrimSpace(callerLabel)
	if callerLabel == "" {
		callerLabel = callerSessionID
	}
	ttlSec := int(ttl / time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowTime()
	nowMs := now.UnixMilli()
	s.pruneLocked(nowMs)
	newExpMs := now.Add(ttl).UnixMilli()
	if s.grants == nil {
		s.grants = map[daemonGrantKey]*daemonGrantEntry{}
	}
	granted := make([]string, 0, len(items))
	var earliest int64
	for _, item := range items {
		if item.Scope == "" {
			continue
		}
		k := daemonGrantKey{callerSessionID: callerSessionID, scope: item.Scope}
		if existing, ok := s.grants[k]; ok {
			if newExpMs > existing.expiresAt {
				existing.expiresAt = newExpMs
				existing.ttlSec = ttlSec
				existing.source = source
			}
			if earliest == 0 || existing.expiresAt < earliest {
				earliest = existing.expiresAt
			}
			granted = append(granted, item.Scope)
			continue
		}
		grantID := mintBridgeID("grant", 12)
		if grantID == "" {
			continue
		}
		label := item.Label
		if label == "" {
			label = item.Scope
		}
		e := &daemonGrantEntry{
			grantID:         grantID,
			callerSessionID: callerSessionID,
			callerLabel:     callerLabel,
			scope:           item.Scope,
			kind:            item.Kind,
			label:           label,
			source:          source,
			ttlSec:          ttlSec,
			createdAt:       nowMs,
			expiresAt:       newExpMs,
		}
		s.grants[k] = e
		if earliest == 0 || e.expiresAt < earliest {
			earliest = e.expiresAt
		}
		granted = append(granted, item.Scope)
	}
	return granted, earliest
}

// RevokeGrant removes a single active grant by grantID.
func (s *daemonGrantStore) RevokeGrant(grantID string) (int, []string) {
	grantID = strings.TrimSpace(grantID)
	if grantID == "" {
		return 0, []string{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.nowTime().UnixMilli())
	for k, e := range s.grants {
		if e.grantID == grantID {
			delete(s.grants, k)
			return 1, []string{e.scope}
		}
	}
	return 0, []string{}
}

// RevokeScopes removes active grants matching (callerSessionID, scope) for each
// scope in scopes.
func (s *daemonGrantStore) RevokeScopes(callerSessionID string, scopes []string) (int, []string) {
	callerSessionID = strings.TrimSpace(callerSessionID)
	if callerSessionID == "" || len(scopes) == 0 {
		return 0, []string{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.nowTime().UnixMilli())
	revoked := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		k := daemonGrantKey{callerSessionID: callerSessionID, scope: sc}
		if e, ok := s.grants[k]; ok {
			delete(s.grants, k)
			revoked = append(revoked, e.scope)
		}
	}
	sort.Strings(revoked)
	return len(revoked), revoked
}

// RevokeSession removes every active grant held by callerSessionID.
func (s *daemonGrantStore) RevokeSession(callerSessionID string) (int, []string) {
	callerSessionID = strings.TrimSpace(callerSessionID)
	if callerSessionID == "" {
		return 0, []string{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.nowTime().UnixMilli())
	revoked := make([]string, 0)
	for k, e := range s.grants {
		if k.callerSessionID == callerSessionID {
			delete(s.grants, k)
			revoked = append(revoked, e.scope)
		}
	}
	sort.Strings(revoked)
	return len(revoked), revoked
}

// RevokeAll removes every active grant across all sessions.
func (s *daemonGrantStore) RevokeAll() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.nowTime().UnixMilli())
	revoked := make([]string, 0, len(s.grants))
	for k, e := range s.grants {
		delete(s.grants, k)
		revoked = append(revoked, e.scope)
	}
	sort.Strings(revoked)
	return len(revoked), revoked
}

// List returns active grants sorted by ExpiresAt desc, Scope asc,
// CallerSessionID asc. An empty optionalSessionID lists all sessions' grants.
func (s *daemonGrantStore) List(optionalSessionID string) []DaemonGrantSnapshot {
	optionalSessionID = strings.TrimSpace(optionalSessionID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.nowTime().UnixMilli())
	out := make([]DaemonGrantSnapshot, 0, len(s.grants))
	for _, e := range s.grants {
		if optionalSessionID != "" && e.callerSessionID != optionalSessionID {
			continue
		}
		out = append(out, DaemonGrantSnapshot{
			GrantID:         e.grantID,
			CallerSessionID: e.callerSessionID,
			CallerLabel:     e.callerLabel,
			Scope:           e.scope,
			Kind:            e.kind,
			Label:           e.label,
			Source:          e.source,
			TTLSec:          e.ttlSec,
			CreatedAt:       e.createdAt,
			ExpiresAt:       e.expiresAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExpiresAt != out[j].ExpiresAt {
			return out[i].ExpiresAt > out[j].ExpiresAt
		}
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].CallerSessionID < out[j].CallerSessionID
	})
	return out
}

func (s *daemonGrantStore) snapshotJSON() ([]byte, int) {
	list := s.List("")
	data, _ := json.Marshal(struct {
		Grants []DaemonGrantSnapshot `json:"grants"`
	}{Grants: list})
	return data, len(list)
}

func (s *daemonGrantStore) pushTo(enqueue func(event string, data []byte) bool) {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	data, n := s.snapshotJSON()
	if n == 0 {
		return
	}
	enqueue(DaemonGrantStateEvent, data)
}

// resolveCallerLabel resolves a session's display label strictly from memory
// (zero file I/O), falling back to replyID when no label is known.
func (d *Daemon) resolveCallerLabel(replyID string) string {
	replyID = strings.TrimSpace(replyID)
	if replyID == "" {
		return ""
	}
	if d == nil {
		return replyID
	}
	if d.meta != nil {
		d.labelMu.RLock()
		label := strings.TrimSpace(d.labels[replyID])
		d.labelMu.RUnlock()
		if label != "" {
			return label
		}
	}
	if d.index != nil {
		if s, ok := d.index.Session(replyID); ok {
			if label := strings.TrimSpace(s.Label); label != "" {
				return label
			}
		}
	}
	if rec, ok := d.agentRecord(replyID); ok {
		if label := strings.TrimSpace(rec.Label); label != "" {
			return label
		}
	}
	return replyID
}

// RevokeDaemonGrantsForSession revokes every active timed grant held by
// replyID, cancels any still-pending confirmation belonging to replyID so a
// stale banner cannot mint a grant after session exit/revocation, and
// broadcasts the updated grant state to connected bridge tabs when at least
// one grant was removed.
func (d *Daemon) RevokeDaemonGrantsForSession(replyID string) int {
	if d == nil {
		return 0
	}
	sid := strings.TrimSpace(replyID)
	n, _ := d.daemonBridge.grants.RevokeSession(sid)
	if sid != "" {
		b := &d.daemonBridge
		type stalePending struct {
			reqID string
			tab   *daemonBridgeStream
			alive bool
			ch    chan bridgeReplyOutcome
		}
		var stale []stalePending
		b.mu.Lock()
		for id, p := range b.pending {
			if p.kind == "confirm" && p.callerSessionID == sid {
				delete(b.pending, id)
				stale = append(stale, stalePending{
					reqID: id,
					tab:   p.tabStream,
					alive: p.tabStream != nil && !p.tabStream.closed,
					ch:    p.ch,
				})
			}
		}
		b.mu.Unlock()
		for _, item := range stale {
			if item.alive {
				clearData, _ := json.Marshal(map[string]string{"request_id": item.reqID})
				item.tab.enqueue(DaemonConfirmClearEvent, clearData)
			}
			select {
			case item.ch <- bridgeReplyOutcome{Decision: "dismiss"}:
			default:
			}
		}
	}
	if n > 0 {
		d.broadcastDaemonGrantState()
	}
	return n
}

func (d *Daemon) broadcastDaemonGrantState() {
	b := &d.daemonBridge
	b.grants.pushMu.Lock()
	defer b.grants.pushMu.Unlock()
	data, _ := b.grants.snapshotJSON()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.tabs {
		if t.closed || !t.registered {
			continue
		}
		t.enqueue(DaemonGrantStateEvent, data)
	}
}

// DaemonRequestPermission validates a proactive scoped permission request,
// fast-passes when all requested scopes already carry at least the requested
// remaining TTL (with a visible local tab present), and otherwise blocks behind
// a single bundle-mode confirmation banner.
func (d *Daemon) DaemonRequestPermission(ctx context.Context, req DaemonPermissionRequest) (DaemonPermissionResult, error) {
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return DaemonPermissionResult{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: "daemon.request_permission requires a hosted session identity",
		}
	}
	if req.DurationMinutes < 1 || req.DurationMinutes > 30 {
		return DaemonPermissionResult{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: "duration_minutes must be between 1 and 30",
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return DaemonPermissionResult{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: "reason must be non-empty",
		}
	}
	if len(req.Scopes) == 0 {
		return DaemonPermissionResult{}, &DaemonControlError{
			Code:    "invalid_request",
			Message: "scopes must contain at least one scope",
		}
	}

	normalized := make([]DaemonPermissionScope, 0, len(req.Scopes))
	scopeKeys := make([]string, 0, len(req.Scopes))
	seen := make(map[string]struct{}, len(req.Scopes))
	for _, raw := range req.Scopes {
		item, err := NormalizeDaemonScope(raw, req.AllowMCP)
		if err != nil {
			return DaemonPermissionResult{}, err
		}
		if _, dup := seen[item.Scope]; dup {
			continue
		}
		seen[item.Scope] = struct{}{}
		normalized = append(normalized, item)
		scopeKeys = append(scopeKeys, item.Scope)
	}

	b := &d.daemonBridge
	b.mu.Lock()
	_, tabErr := b.selectTabLocked(strings.TrimSpace(req.TabID), true)
	if tabErr != nil {
		b.mu.Unlock()
		return DaemonPermissionResult{}, tabErr
	}
	minTTL := time.Duration(req.DurationMinutes) * time.Minute
	fastPass, earliestExp := b.grants.HasAllWithMinTTL(sessionID, scopeKeys, minTTL)
	b.mu.Unlock()

	if fastPass {
		return DaemonPermissionResult{
			Approved:      true,
			FastPass:      true,
			GrantedTTLSec: 0,
			Scopes:        scopeKeys,
			ExpiresAt:     earliestExp,
		}, nil
	}

	requestedTTLSec := req.DurationMinutes * 60
	shorterTTLSec := 0
	if req.DurationMinutes > 5 {
		shorterTTLSec = 300
	}

	confirm := d.RequestDaemonConfirmation(ctx, DaemonConfirmRequest{
		TabID:           req.TabID,
		Mode:            "bundle",
		Tool:            "daemon.request_permission",
		CallerSessionID: sessionID,
		RequestedTTLSec: requestedTTLSec,
		ShorterTTLSec:   shorterTTLSec,
		Reason:          reason,
		Scopes:          normalized,
		Summary:         reason,
		CompanionPause:  req.CompanionPause,
	})
	if !confirm.Approved {
		code := confirm.Code
		if code == "" {
			code = "denied"
		}
		return DaemonPermissionResult{}, &DaemonControlError{
			Code:    code,
			Reason:  confirm.Reason,
			Message: fmt.Sprintf("permission request not approved (%s)", confirm.Reason),
		}
	}

	return DaemonPermissionResult{
		Approved:      true,
		FastPass:      false,
		GrantedTTLSec: confirm.GrantedTTLSec,
		Scopes:        scopeKeys,
		ExpiresAt:     confirm.ExpiresAt,
	}, nil
}

func (d *Daemon) handleDaemonGrants(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	grants := d.daemonBridge.grants.List(sessionID)
	writeJSON(w, http.StatusOK, struct {
		OK     bool                  `json:"ok"`
		Grants []DaemonGrantSnapshot `json:"grants"`
	}{
		OK:     true,
		Grants: grants,
	})
}

type daemonGrantsRevokeRequest struct {
	GrantID         string `json:"grant_id,omitempty"`
	All             bool   `json:"all,omitempty"`
	CallerSessionID string `json:"caller_session_id,omitempty"`
}

func (d *Daemon) handleDaemonGrantsRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content_type_json_required"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, daemonGrantsRevokeMaxBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unreadable_body"})
		return
	}
	if len(raw) > daemonGrantsRevokeMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "payload_too_large"})
		return
	}
	var body daemonGrantsRevokeRequest
	if err := json.Unmarshal(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	grantID := strings.TrimSpace(body.GrantID)
	callerSessionID := strings.TrimSpace(body.CallerSessionID)

	var (
		revokedCount  int
		revokedScopes []string
	)
	switch {
	case grantID != "":
		revokedCount, revokedScopes = d.daemonBridge.grants.RevokeGrant(grantID)
	case body.All && callerSessionID != "":
		revokedCount, revokedScopes = d.daemonBridge.grants.RevokeSession(callerSessionID)
	case body.All:
		revokedCount, revokedScopes = d.daemonBridge.grants.RevokeAll()
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if revokedScopes == nil {
		revokedScopes = []string{}
	}
	if revokedCount > 0 {
		d.broadcastDaemonGrantState()
	}
	writeJSON(w, http.StatusOK, struct {
		OK            bool     `json:"ok"`
		RevokedCount  int      `json:"revoked_count"`
		RevokedScopes []string `json:"revoked_scopes"`
	}{
		OK:            true,
		RevokedCount:  revokedCount,
		RevokedScopes: revokedScopes,
	})
}
