package wsremote

import (
	"sort"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func roomAttachmentTarget(ev RoomEvent, host, session string) bool {
	for _, r := range ev.AttachmentRecipients {
		if r.HostID == host && r.SessionReplyID == session {
			return true
		}
	}
	return false
}

func (s *Store) queueRoomAttachments(host string, ev RoomEvent) error {
	return s.queueAttachJob(attachJob{ID: ev.OriginEventID, Source: attachJobRoom,
		Request: attachJobRequest{Room: ev, RoomHost: host, Attachments: ev.Attachments}})
}

// Freeze target inboxes and rewritten text in the durable job. Each session
// receives files in its own inbox; no staged path is shared across sessions.
func (b *Bridge) processRoomAttachmentJob(s *Store, j attachJob) error {
	current, err := s.roomAttachmentCurrent(j)
	if err != nil {
		return err
	}
	if !current {
		// Cleanup removes scoped jobs atomically. Legacy unscoped rows are
		// discarded here rather than adopting the current account.
		return s.deleteRoomAttachmentJob(j)
	}
	if !j.Request.Ready {
		c := s.attachmentContext()
		if j.Request.RoomText == nil {
			j.Request.RoomText = map[string]string{}
			j.Request.RoomResults = map[string][]string{}
			s.mu.Lock()
			host := s.roomHostID()
			for _, r := range j.Request.Room.AttachmentRecipients {
				if r.HostID == host {
					j.Request.RoomResults[r.SessionReplyID] = make([]string, len(j.Request.Attachments))
				}
			}
			s.mu.Unlock()
		}
		sessions := make([]string, 0, len(j.Request.RoomResults))
		for session := range j.Request.RoomResults {
			sessions = append(sessions, session)
		}
		sort.Strings(sessions)
		retry := false
		for _, session := range sessions {
			if _, done := j.Request.RoomText[session]; done {
				continue
			}
			results := j.Request.RoomResults[session]
			inbox, ok := "", false
			if c.SessionInbox != nil {
				inbox, ok = c.SessionInbox(session)
			}
			targetRetry := false
			for i, d := range j.Request.Attachments {
				if results[i] != "" {
					continue
				}
				result := "[attachment unavailable: " + wsattach.SanitizeName(d.Name) + "]"
				if ok && inbox != "" {
					staged, err := stageAttachment(b.ctx, c.BlobStore, inbox, j.ID, i+1, d)
					if b.ctx.Err() != nil {
						return b.ctx.Err()
					}
					if err != nil && s.opts.Now().Before(j.CreatedAt.Add(attachJobLifetime)) {
						targetRetry = true
						retry = true
						continue
					}
					if err == nil {
						result = staged
					}
				}
				results[i] = result
			}
			if ok && inbox != "" {
				wsinbox.SweepStagedAttachments(inbox, s.opts.Now(), wsinbox.StagedAttachmentMaxAge)
			}
			if !targetRetry {
				j.Request.RoomText[session] = rewriteAttachments(j.Request.Room.Text, j.Request.Attachments, results)
			}
		}
		if retry {
			return s.retryAttachJob(j, b.opts.RetryInitial, b.opts.RetryMax)
		}
		j.Request.Ready = true
		if err := s.saveAttachJob(j); err != nil {
			return err
		}
	}
	if err := s.admitRoomEvent(b.ctx, j.Request.RoomHost, j.Request.Room, j.Request.RoomText, j.Request.RoomBinding); err != nil {
		if b.ctx.Err() != nil {
			return b.ctx.Err()
		}
		return s.retryAttachJob(j, b.opts.RetryInitial, b.opts.RetryMax)
	}
	return s.deleteRoomAttachmentJob(j)
}
