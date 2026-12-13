package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

const MetaSessionPromotePath = "/meta/session-promote"

type metaSessionPromoteRequest struct {
	ReplyID string `json:"reply_id"`
}
type metaSessionPromoteResponse struct {
	Location string `json:"location"`
}

// RequestSessionPromote asks the verified daemon to make an ID writable hot.
// ErrDaemonUnavailable permits legacy callers to proceed at the hot path.
func RequestSessionPromote(ctx context.Context, client *http.Client, dir, replyID string, providers ...EndpointProvider) error {
	return postMetaJSON(ctx, client, dir, MetaSessionPromotePath, metaSessionPromoteRequest{replyID}, nil, providers...)
}
func (d *Daemon) PromoteSession(ctx context.Context, id string) (bool, error) {
	return d.archive.Promote(ctx, id)
}
func (d *Daemon) ResolveSessionDir(id string) (string, wsmeta.ArchiveLocation, bool) {
	if d == nil || !ValidReplyID(id) {
		return "", "", false
	}
	if d.archive == nil {
		path := SessionDir(d.dir, id)
		return path, wsmeta.ArchiveHot, archiveExists(path)
	}
	return d.archive.Resolve(id)
}
func (d *Daemon) ResolveArchiveCopy(id string) (string, bool) {
	if d == nil {
		return "", false
	}
	return d.archive.ResolveCopy(id)
}
func (d *Daemon) handleMetaSessionPromote(w http.ResponseWriter, r *http.Request) {
	if !d.authorizeMeta(w, r) {
		return
	}
	if !d.enterMeta() {
		http.Error(w, "daemon draining", http.StatusServiceUnavailable)
		return
	}
	defer d.leaveMeta()
	var req metaSessionPromoteRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, metaBodyLimit)).Decode(&req); err != nil || !ValidReplyID(req.ReplyID) {
		http.Error(w, "invalid reply_id", http.StatusBadRequest)
		return
	}
	promoted, err := d.PromoteSession(r.Context(), req.ReplyID)
	if errors.Is(err, ErrArchiveMissing) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(metaSessionPromoteResponse{"missing"})
		return
	}
	if err != nil {
		http.Error(w, "session promotion failed", http.StatusInternalServerError)
		return
	}
	loc := "unknown"
	if promoted {
		loc = "promoted"
	} else if _, location, ok := d.ResolveSessionDir(req.ReplyID); ok {
		loc = "hot"
		if location == wsmeta.ArchiveConflict {
			loc = "conflict"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(metaSessionPromoteResponse{loc})
}
