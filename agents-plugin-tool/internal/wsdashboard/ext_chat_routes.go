package wsdashboard

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsext"
)

func (d *Daemon) registerExtChatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/ext/chat/plugins/{plugin_id}/blobs/resolve", d.handleExtChatBlobResolve)
	d.registerExtChatAPI(mux)
	d.registerExtMailArchiveRoutes(mux)
	d.registerExtMailRoutes(mux)
	d.registerExtMailDraftRoutes(mux)
}

// Resolve only on demand. Metadata uses the existing held Type 4 SQLite store;
// bytes stay in Type 5 BlobStore files. Cached and blob:<id> refs work offline.
func (d *Daemon) handleExtChatBlobResolve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !companionReadMethod(w, r) {
		return
	}
	plugin := r.PathValue("plugin_id")
	if wsext.ValidatePluginID(plugin) != nil || d.extBlobs == nil {
		http.NotFound(w, r)
		return
	}
	ref := r.URL.Query().Get("ext_ref")
	purpose := r.URL.Query().Get("purpose")
	if purpose == "" {
		purpose = wsext.BlobPurposeFull
	}
	if strings.TrimSpace(ref) == "" || len(ref) > 512 || !utf8.ValidString(ref) {
		companionWriteError(w, http.StatusBadRequest, "invalid ext_ref")
		return
	}
	switch purpose {
	case wsext.BlobPurposeFull, wsext.BlobPurposeThumbnail, wsext.BlobPurposeAvatar, wsext.BlobPurposeChallenge:
	default:
		companionWriteError(w, http.StatusBadRequest, "invalid purpose")
		return
	}
	blobID := ""
	if strings.HasPrefix(ref, "blob:") {
		blobID = strings.TrimPrefix(ref, "blob:")
		if wsext.ValidateBlobID(blobID) != nil {
			companionWriteError(w, http.StatusBadRequest, "invalid blob ref")
			return
		}
	} else if d.extCache != nil {
		err := d.extCache.WithReadTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			blobID = ""
			err := tx.QueryRowContext(ctx, `SELECT blob_id FROM ext_blobs WHERE plugin_id=? AND ext_ref=? AND purpose=? ORDER BY created_at DESC,blob_id DESC LIMIT 1`, plugin, ref, purpose).Scan(&blobID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		})
		if err != nil {
			companionWriteError(w, http.StatusServiceUnavailable, "blob cache unavailable")
			return
		}
		// A removed/corrupt file must not prevent a fresh adapter fetch.
		if blobID != "" {
			meta, path, err := d.extBlobs.OpenBlob(r.Context(), plugin, blobID)
			if err == nil {
				serveExtensionBlobContent(w, r, meta, path, r.URL.Query().Get("download") == "1")
				return
			}
			blobID = ""
		}
	}
	if blobID == "" {
		if d.extSupervisor == nil {
			companionWriteError(w, http.StatusServiceUnavailable, "adapter unavailable")
			return
		}
		result, err := d.extSupervisor.BlobFetch(r.Context(), plugin, ref, purpose)
		if err != nil {
			extChatError(w, err)
			return
		}
		blobID = result.BlobID
	}
	d.serveExtensionBlob(w, r, plugin, blobID, r.URL.Query().Get("download") == "1")
}
