package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wscatalog"
)

const (
	catalogRoutePrefix = "/api/catalog"
	catalogBodyLimit   = 64 << 10
)

func (d *Daemon) registerCatalogRoutes(mux *http.ServeMux) {
	mux.HandleFunc(catalogRoutePrefix, d.handleCatalogStatus)
	mux.HandleFunc(catalogRoutePrefix+"/consent", d.handleCatalogConsent)
	mux.HandleFunc(catalogRoutePrefix+"/revoke", d.handleCatalogRevoke)
	mux.HandleFunc(catalogRoutePrefix+"/refresh", d.handleCatalogRefresh)
}

type catalogStatusResponse struct {
	wscatalog.Inventory
	SessionID string `json:"session_id,omitempty"`
}

type catalogConsentRequest struct {
	SessionID    string         `json:"session_id"`
	Kind         wscatalog.Kind `json:"kind"`
	ID           string         `json:"id"`
	ExpectedHash string         `json:"expected_hash"`
	TrustConsent bool           `json:"trust_consent"`
}

type catalogRevokeRequest struct {
	SessionID    string         `json:"session_id"`
	Kind         wscatalog.Kind `json:"kind"`
	ID           string         `json:"id"`
	ExpectedHash string         `json:"expected_hash"`
	TrustConsent bool           `json:"trust_consent"`
	All          bool           `json:"all"`
}

type catalogRefreshRequest struct {
	SessionID string `json:"session_id"`
}

func catalogTrustedRead(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localViewer(r) {
		http.NotFound(w, r)
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if !localBrowseViewer(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return false
	}
	return true
}

func catalogTrustedPost(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if !own || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return false
	}
	return true
}

func decodeCatalogJSON(w http.ResponseWriter, r *http.Request, allowEmpty bool, into any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, catalogBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			companionWriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		companionWriteError(w, http.StatusBadRequest, "the request body could not be read")
		return false
	}
	if allowEmpty && strings.TrimSpace(string(raw)) == "" {
		return true
	}
	if json.Unmarshal(raw, into) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return false
	}
	return true
}

func (d *Daemon) catalogSessionRoot(w http.ResponseWriter, sessionID string) (string, bool) {
	if sessionID == "" {
		return "", true
	}
	if !ValidReplyID(sessionID) {
		companionWriteError(w, http.StatusBadRequest, "invalid session_id")
		return "", false
	}
	if d.index == nil {
		companionWriteError(w, http.StatusNotFound, "unknown session")
		return "", false
	}
	s, ok := d.index.Session(sessionID)
	if !ok || !s.Live {
		companionWriteError(w, http.StatusNotFound, "unknown or inactive session")
		return "", false
	}
	if s.Project == "" {
		companionWriteError(w, http.StatusBadRequest, "session has no project root")
		return "", false
	}
	return s.Project, true
}

func normalizeCatalogInventory(inv wscatalog.Inventory) wscatalog.Inventory {
	if inv.Entries == nil {
		inv.Entries = []wscatalog.Entry{}
	}
	if inv.ImportCandidates == nil {
		inv.ImportCandidates = []wscatalog.Entry{}
	}
	if inv.Conflicts == nil {
		inv.Conflicts = []wscatalog.Conflict{}
	}
	if inv.Errors == nil {
		inv.Errors = []string{}
	}
	return inv
}

func writeCatalogError(w http.ResponseWriter, err error) {
	msg := err.Error()
	switch {
	case msg == "contribution not found":
		companionWriteError(w, http.StatusNotFound, msg)
	case strings.Contains(msg, "trust_consent: true"):
		companionWriteError(w, http.StatusBadRequest, msg)
	default:
		companionWriteError(w, http.StatusConflict, msg)
	}
}

func (d *Daemon) handleCatalogStatus(w http.ResponseWriter, r *http.Request) {
	if !catalogTrustedRead(w, r) {
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	sessionID := r.URL.Query().Get("session_id")
	root, ok := d.catalogSessionRoot(w, sessionID)
	if !ok {
		return
	}
	res, err := d.catalogResolver()
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inv, err := res.Status(root)
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalogStatusResponse{
		Inventory: normalizeCatalogInventory(inv),
		SessionID: sessionID,
	})
}

func (d *Daemon) handleCatalogConsent(w http.ResponseWriter, r *http.Request) {
	if !catalogTrustedPost(w, r) {
		return
	}
	var req catalogConsentRequest
	if !decodeCatalogJSON(w, r, false, &req) {
		return
	}
	root, ok := d.catalogSessionRoot(w, req.SessionID)
	if !ok {
		return
	}
	if req.Kind == "" || req.ID == "" {
		companionWriteError(w, http.StatusBadRequest, "kind and id are required")
		return
	}
	if !req.TrustConsent || req.ExpectedHash == "" {
		companionWriteError(w, http.StatusBadRequest, "trust_consent: true and expected_hash are required")
		return
	}
	res, err := d.catalogResolver()
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := res.Grant(root, req.Kind, req.ID, req.ExpectedHash, req.TrustConsent); err != nil {
		writeCatalogError(w, err)
		return
	}
	inv, err := res.Status(root)
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalogStatusResponse{
		Inventory: normalizeCatalogInventory(inv),
		SessionID: req.SessionID,
	})
}

func (d *Daemon) handleCatalogRevoke(w http.ResponseWriter, r *http.Request) {
	if !catalogTrustedPost(w, r) {
		return
	}
	var req catalogRevokeRequest
	if !decodeCatalogJSON(w, r, false, &req) {
		return
	}
	root, ok := d.catalogSessionRoot(w, req.SessionID)
	if !ok {
		return
	}
	if req.Kind == "" || req.ID == "" {
		companionWriteError(w, http.StatusBadRequest, "kind and id are required")
		return
	}
	if !req.TrustConsent || req.ExpectedHash == "" {
		companionWriteError(w, http.StatusBadRequest, "trust_consent: true and expected_hash are required")
		return
	}
	res, err := d.catalogResolver()
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := res.Revoke(root, req.Kind, req.ID, req.ExpectedHash, req.TrustConsent, req.All); err != nil {
		writeCatalogError(w, err)
		return
	}
	inv, err := res.Status(root)
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalogStatusResponse{
		Inventory: normalizeCatalogInventory(inv),
		SessionID: req.SessionID,
	})
}

func (d *Daemon) handleCatalogRefresh(w http.ResponseWriter, r *http.Request) {
	if !catalogTrustedPost(w, r) {
		return
	}
	var req catalogRefreshRequest
	if !decodeCatalogJSON(w, r, true, &req) {
		return
	}
	root, ok := d.catalogSessionRoot(w, req.SessionID)
	if !ok {
		return
	}
	res, err := d.catalogResolver()
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = res.SetLiveRoots(d.catalogLiveRoots())
	if err := res.Refresh(); err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inv, err := res.Status(root)
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalogStatusResponse{
		Inventory: normalizeCatalogInventory(inv),
		SessionID: req.SessionID,
	})
}
