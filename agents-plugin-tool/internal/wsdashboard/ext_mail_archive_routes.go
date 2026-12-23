package wsdashboard

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Local-only mail archive endpoints (ticket 261221, additive
// /api/ext/chat/mail/archive/*). They are dashboard HTTP surfaces for the
// signed-in local browser only: no MCP/agent tool reaches them. Every route
// is gated before any decode, store read, or adapter call — Cache-Control
// private/no-store, loopback viewer (404 otherwise, as if the route did not
// exist), per-method allowlist, and TrustedWrite (same-origin) for POSTs —
// mirroring extChatRoute, except that availability is reported per handler
// so a disabled archive yields a safe 503 diagnostic while Chat continues.

func (d *Daemon) registerExtMailArchiveRoutes(mux *http.ServeMux) {
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/stats", map[string]http.HandlerFunc{"GET": d.handleExtMailArchiveStats})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/trim", map[string]http.HandlerFunc{"POST": d.handleExtMailArchiveTrim})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/blobs/{sha256}", map[string]http.HandlerFunc{"GET": d.handleExtMailArchiveBlob, "HEAD": d.handleExtMailArchiveBlob})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/remote-images/{image_id}", map[string]http.HandlerFunc{"GET": d.handleExtMailArchiveRemoteImage})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/backfill", map[string]http.HandlerFunc{"GET": d.handleExtMailArchiveBackfillStatus})
	for _, action := range []string{"start", "pause", "resume"} {
		d.extMailArchiveRoute(mux, "/api/ext/chat/mail/archive/backfill/"+action, map[string]http.HandlerFunc{"POST": d.handleExtMailArchiveBackfillAction(action)})
	}
}

func (d *Daemon) extMailArchiveRoute(mux *http.ServeMux, path string, methods map[string]http.HandlerFunc) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !localViewer(r) {
			http.NotFound(w, r)
			return
		}
		handler, ok := methods[r.Method]
		if !ok {
			allowed := make([]string, 0, len(methods))
			for method := range methods {
				allowed = append(allowed, method)
			}
			sort.Strings(allowed)
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
			local, own := TrustedWrite(r)
			if !local {
				http.NotFound(w, r)
				return
			}
			if !own {
				extChatError(w, &wsext.ExtError{Code: wsext.ErrCodePermissionDenied, Message: "same-origin request required"})
				return
			}
		}
		handler(w, r)
	})
}

func extMailArchiveWriteError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

// extMailArchiveUnavailable answers 503 with the startup diagnostic when one
// exists. The reason is this daemon's own open failure (local viewer only);
// chat is unaffected by an unavailable archive.
func (d *Daemon) extMailArchiveUnavailable(w http.ResponseWriter) {
	body := map[string]any{"error": "unavailable", "message": "mail archive unavailable", "override_configured": d.extMailArchiveOverrideConfigured()}
	if d.extMailArchiveErr != "" {
		body["reason"] = d.extMailArchiveErr
	}
	writeJSON(w, http.StatusServiceUnavailable, body)
}

func (d *Daemon) extMailArchiveOverrideConfigured() bool {
	return strings.TrimSpace(d.extMailArchiveOverride) != ""
}

func (d *Daemon) handleExtMailArchiveStats(w http.ResponseWriter, r *http.Request) {
	if d.extMailArchive == nil {
		d.extMailArchiveUnavailable(w)
		return
	}
	stats, err := d.extMailArchive.Stats(r.Context())
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: mail archive stats: %v\n", err)
		extMailArchiveWriteError(w, http.StatusServiceUnavailable, "unavailable", "mail archive stats unavailable")
		return
	}
	var fileSize int64
	if info, err := os.Stat(stats.DBPath); err == nil {
		fileSize = info.Size()
	}
	writeJSON(w, http.StatusOK, struct {
		wsmailarchive.MailArchiveStats
		OverrideConfigured bool   `json:"override_configured"`
		FileSizeBytes      int64  `json:"file_size_bytes"`
		StreamError        string `json:"stream_error,omitempty"`
	}{
		MailArchiveStats:   stats,
		OverrideConfigured: d.extMailArchiveOverrideConfigured(),
		FileSizeBytes:      fileSize,
		StreamError:        d.extMailStreamErr,
	})
}

func (d *Daemon) handleExtMailArchiveTrim(w http.ResponseWriter, r *http.Request) {
	if d.extMailArchive == nil {
		d.extMailArchiveUnavailable(w)
		return
	}
	// Bounded single-object decode (unknown fields rejected). Scope and
	// selector validation — including the no-selector guard that keeps an
	// empty request from becoming a whole-scope wipe — lives in the store.
	var req wsmailarchive.MailArchiveTrimRequest
	if !extChatDecode(w, r, &req) {
		return
	}
	result, err := d.extMailArchive.Trim(r.Context(), req)
	if err != nil {
		if errors.Is(err, wsmailarchive.ErrInvalidTrimRequest) {
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", err.Error())
			return
		}
		fmt.Fprintf(d.log, "dashboard: mail archive trim: %v\n", err)
		extMailArchiveWriteError(w, http.StatusInternalServerError, "failed", "mail archive trim failed")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (d *Daemon) handleExtMailArchiveBlob(w http.ResponseWriter, r *http.Request) {
	if d.extMailArchive == nil {
		d.extMailArchiveUnavailable(w)
		return
	}
	q := r.URL.Query()
	// Ownership context is mandatory and every ID is an opaque byte-exact
	// identity: TrimSpace gates blankness only, values are never rewritten.
	// Knowing the SHA-256 alone grants nothing.
	owner := wsmailarchive.Owner{
		PluginID:       q.Get("plugin_id"),
		WorkspaceExtID: q.Get("workspace_ext_id"),
		ExtMsgID:       q.Get("ext_msg_id"),
		DraftID:        q.Get("draft_id"),
	}
	if !owner.Valid() {
		extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id, workspace_ext_id and exactly one of ext_msg_id or draft_id are required")
		return
	}
	meta, rc, err := d.extMailArchive.OpenBlob(r.Context(), owner, r.PathValue("sha256"))
	if err != nil {
		switch {
		case errors.Is(err, wsmailarchive.ErrInvalidOwner):
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "invalid blob owner")
		case errors.Is(err, wsmailarchive.ErrBlobNotFound), errors.Is(err, wsmailarchive.ErrBlobAccessDenied):
			// Cross-owner existence is indistinguishable from absence.
			extMailArchiveWriteError(w, http.StatusNotFound, "not_found", "blob not found")
		default:
			fmt.Fprintf(d.log, "dashboard: mail archive blob open: %v\n", err)
			extMailArchiveWriteError(w, http.StatusServiceUnavailable, "unavailable", "mail archive unavailable")
		}
		return
	}
	defer rc.Close()

	download := q.Get("download") == "1"
	// Mail-scoped inline allowlist (adds image/avif for CID images); the
	// shared safeInlineBlobImageMIME used by chat blobs is unchanged.
	contentType := declaredMailRemoteImageMIME(meta.MIME)
	if contentType == "" || download {
		contentType = "application/octet-stream"
		w.Header().Set("Content-Disposition", "attachment")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(meta.SizeBytes, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		// The reader yields one 128 KiB chunk at a time; copy stays bounded.
		_, _ = io.Copy(w, rc)
	}
}

// extMailBackfillRequest names one exact backfill folder. IDs are opaque
// byte-exact identities (see wsmailarchive identity contract): blankness is
// TrimSpace-checked, values pass through verbatim.
type extMailBackfillRequest struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	FolderExtID    string `json:"folder_ext_id"`
}

func (req extMailBackfillRequest) folder() (wsmailarchive.Folder, bool) {
	folder := wsmailarchive.Folder{PluginID: req.PluginID, WorkspaceExtID: req.WorkspaceExtID, FolderExtID: req.FolderExtID}
	if strings.TrimSpace(folder.PluginID) == "" || strings.TrimSpace(folder.WorkspaceExtID) == "" || strings.TrimSpace(folder.FolderExtID) == "" {
		return wsmailarchive.Folder{}, false
	}
	return folder, true
}

func (d *Daemon) extMailBackfillRunner(w http.ResponseWriter) *wschat.MailBackfillRunner {
	if d.extMailBackfill == nil {
		d.extMailArchiveUnavailable(w)
		return nil
	}
	return d.extMailBackfill
}

func (d *Daemon) extMailBackfillError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wschat.ErrMailBackfillUnavailable), errors.Is(err, wschat.ErrMailBackfillClosed):
		extMailArchiveWriteError(w, http.StatusServiceUnavailable, "unavailable", "mail backfill unavailable")
	case errors.Is(err, wsmailarchive.ErrInvalidBackfillState):
		extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", err.Error())
	case errors.Is(err, wschat.ErrMailBackfillNotMailFolder), errors.Is(err, wsmailarchive.ErrBackfillStateNotFound):
		extMailArchiveWriteError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, wsmailarchive.ErrBackfillStateConflict):
		extMailArchiveWriteError(w, http.StatusConflict, "conflict", err.Error())
	default:
		fmt.Fprintf(d.log, "dashboard: mail backfill: %v\n", err)
		extMailArchiveWriteError(w, http.StatusInternalServerError, "failed", "mail backfill operation failed")
	}
}

func (d *Daemon) handleExtMailArchiveBackfillStatus(w http.ResponseWriter, r *http.Request) {
	runner := d.extMailBackfillRunner(w)
	if runner == nil {
		return
	}
	q := r.URL.Query()
	req := extMailBackfillRequest{PluginID: q.Get("plugin_id"), WorkspaceExtID: q.Get("workspace_ext_id"), FolderExtID: q.Get("folder_ext_id")}
	if strings.TrimSpace(req.PluginID) == "" || strings.TrimSpace(req.WorkspaceExtID) == "" {
		extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id and workspace_ext_id are required")
		return
	}
	if q.Has("folder_ext_id") {
		folder, ok := req.folder()
		if !ok {
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id, workspace_ext_id and folder_ext_id are required")
			return
		}
		st, found, err := runner.Status(r.Context(), folder)
		if err != nil {
			d.extMailBackfillError(w, err)
			return
		}
		if !found {
			extMailArchiveWriteError(w, http.StatusNotFound, "not_found", "backfill state not found")
			return
		}
		writeJSON(w, http.StatusOK, st)
		return
	}
	states, err := runner.ListStatus(r.Context(), req.PluginID, req.WorkspaceExtID)
	if err != nil {
		d.extMailBackfillError(w, err)
		return
	}
	if states == nil {
		states = []wsmailarchive.MailBackfillState{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"backfill": states})
}

func (d *Daemon) handleExtMailArchiveBackfillAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		runner := d.extMailBackfillRunner(w)
		if runner == nil {
			return
		}
		var req extMailBackfillRequest
		if !extChatDecode(w, r, &req) {
			return
		}
		folder, ok := req.folder()
		if !ok {
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id, workspace_ext_id and folder_ext_id are required")
			return
		}
		var (
			st  wsmailarchive.MailBackfillState
			err error
		)
		switch action {
		case "start":
			st, err = runner.Start(r.Context(), folder)
		case "pause":
			st, err = runner.Pause(r.Context(), folder)
		case "resume":
			st, err = runner.Resume(r.Context(), folder)
		default:
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "unknown backfill action")
			return
		}
		if err != nil {
			d.extMailBackfillError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}
}
