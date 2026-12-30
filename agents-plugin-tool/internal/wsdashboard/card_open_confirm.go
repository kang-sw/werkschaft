package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// Private path metadata is returned only to the requesting owner, never an
// event payload, MCP result, log, or error. Expiry is a UTC RFC3339 timestamp.
type cardOpenConfirmation struct {
	RequestID    string `json:"request_id"`
	ResolvedPath string `json:"resolved_path"`
	TargetKind   string `json:"target_kind"`
	Line         int    `json:"line,omitempty"`
	ExpiresAt    string `json:"expires_at"`
}

func cardOpenConfirmationMetadata(item *cardOpenItem) cardOpenConfirmation {
	kind := "file"
	if item.kind == CardOpenExplorer {
		kind = "dir"
	}
	return cardOpenConfirmation{
		RequestID: item.id, ResolvedPath: item.path, TargetKind: kind,
		Line: item.line, ExpiresAt: item.at.Add(cardOpenQueueTTL).UTC().Format(time.RFC3339),
	}
}

func (d *Daemon) handleCardOpenConfirm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !d.outsideOwner(r) {
		http.NotFound(w, r)
		return
	}
	action := r.URL.Path
	wantMethod := http.MethodPost
	if action == cardConfirmRoute {
		wantMethod = http.MethodGet
	}
	if r.Method != wantMethod {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("request_id")
	if wantMethod == http.MethodPost {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		var req struct {
			RequestID string `json:"request_id"`
		}
		fields, decodeErr := decodeJSONObject(raw, false)
		if err != nil || decodeErr != nil || len(fields) > 1 || (len(fields) == 1 && fields["request_id"] == nil) || json.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid confirmation request", http.StatusBadRequest)
			return
		}
		id = req.RequestID
	}
	// Keep the request pending during unlocked filesystem/runner checks so
	// its own close removes it, even if the lead reopens before we return.
	item, drops := d.cardOpens.confirmation(id, false)
	d.logCardOpenDiscards(drops)
	if item == nil {
		http.Error(w, "confirmation is no longer available", http.StatusGone)
		return
	}
	err := d.recheckCardOpen(item.outside.replyID, item)
	// Commit only the same pending decision. POSTs and failed rechecks
	// consume atomically; valid metadata only re-reads. An unrelated lead's
	// close does not affect this identity, while concurrent losers return 410.
	current, drops := d.cardOpens.confirmation(id, wantMethod == http.MethodPost || err != nil)
	d.logCardOpenDiscards(drops)
	if current != item {
		http.Error(w, "confirmation is no longer available", http.StatusGone)
		return
	}
	if err != nil {
		if errors.Is(err, errCardOpenMoved) || errors.Is(err, errCardPathSymlink) {
			http.Error(w, "confirmation target moved", http.StatusConflict)
		} else {
			http.Error(w, "confirmation is no longer available", http.StatusGone)
		}
		return
	}
	if action == cardConfirmRoute+"/dismiss" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, cardOpenConfirmationMetadata(item))
}
