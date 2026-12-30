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
	// Consume before approval's filesystem/runner work. Concurrent decisions
	// have one winner, and a failed recheck cannot resurrect the request.
	consume := wantMethod == http.MethodPost
	closes := d.cardOpens.closeCount()
	item, drops := d.cardOpens.confirmation(id, consume)
	d.logCardOpenDiscards(drops)
	if item == nil {
		http.Error(w, "confirmation is no longer available", http.StatusGone)
		return
	}
	if err := d.recheckCardOpen(item.outside.replyID, item); err != nil {
		if !consume {
			_, drops = d.cardOpens.confirmation(id, true)
			d.logCardOpenDiscards(drops)
		}
		if errors.Is(err, errCardOpenMoved) || errors.Is(err, errCardPathSymlink) {
			http.Error(w, "confirmation target moved", http.StatusConflict)
		} else {
			http.Error(w, "confirmation is no longer available", http.StatusGone)
		}
		return
	}
	if d.cardOpens.closeCount() != closes {
		http.Error(w, "confirmation is no longer available", http.StatusGone)
		return
	}
	if !consume {
		// A close, expiry or concurrent decision during the unlocked check
		// invalidates this metadata response too.
		current, expired := d.cardOpens.confirmation(id, false)
		d.logCardOpenDiscards(expired)
		if current != item {
			http.Error(w, "confirmation is no longer available", http.StatusGone)
			return
		}
	}
	if action == cardConfirmRoute+"/dismiss" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, cardOpenConfirmationMetadata(item))
}
