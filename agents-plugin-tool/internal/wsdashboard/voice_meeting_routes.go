package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (d *Daemon) handleVoiceMeeting(w http.ResponseWriter, r *http.Request, action string) {
	var input struct {
		Conversation string `json:"conversation"`
		MeetingID    string `json:"meeting_id"`
		Reason       string `json:"reason"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxVoiceFieldBytes))
	if err := decoder.Decode(&input); err != nil {
		voiceError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if decoder.Decode(new(any)) != io.EOF {
		voiceError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if action == "meeting/start" {
		conversation := strings.TrimSpace(input.Conversation)
		host, ok := d.agents.(AgentMeetingHost)
		if !ok || conversation == "" {
			voiceError(w, http.StatusUnprocessableEntity, "meeting_target_unavailable")
			return
		}
		id, err := newMeetingID()
		if err != nil {
			voiceError(w, http.StatusInternalServerError, "meeting_start_failed")
			return
		}
		d.meetingMu.Lock()
		if d.meetingsClosed {
			d.meetingMu.Unlock()
			meetingEnded(w)
			return
		}
		d.initMeetingsLocked()
		for _, m := range d.meetings {
			if m.conversation == conversation {
				d.meetingMu.Unlock()
				voiceError(w, http.StatusConflict, "meeting_active")
				return
			}
		}
		// Reserve before runner admission and catalog discovery. A close while
		// either is in flight removes the reservation and prevents publication.
		m := &voiceMeeting{id: id, conversation: conversation}
		d.meetings[id] = m
		d.meetingMu.Unlock()
		started := false
		defer func() {
			if !started {
				d.meetingMu.Lock()
				if d.meetings[id] == m {
					d.wipeMeetingLocked(m)
				}
				d.meetingMu.Unlock()
			}
		}()
		if _, _, ok := host.TopLevelLeadTarget(conversation); !ok {
			voiceError(w, http.StatusUnprocessableEntity, "meeting_target_unavailable")
			return
		}
		// Never hold the registry lock across a runner or upstream call.
		target, adapter, status, code := d.resolveMeetingTarget(r.Context())
		if code != "" {
			voiceError(w, status, code)
			return
		}
		d.meetingMu.Lock()
		defer d.meetingMu.Unlock()
		if d.meetings[id] != m {
			meetingEnded(w)
			return
		}
		m.target, m.diarizer = target, adapter
		d.meetingHub.Begin(conversation, id)
		d.touchMeetingLocked(m)
		started = true
		writeJSON(w, http.StatusOK, map[string]string{"meeting_id": id})
		return
	}
	d.meetingMu.Lock()
	defer d.meetingMu.Unlock()
	m := d.meetings[input.MeetingID]
	if m == nil {
		meetingEnded(w)
		return
	}
	if action == "meeting/stop" && input.Reason != "" && input.Reason != "stop" && input.Reason != "unload" {
		voiceError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if action == "meeting/keepalive" {
		d.touchMeetingLocked(m)
	} else {
		reason := input.Reason
		if reason == "" {
			reason = "stop"
		}
		d.endMeetingLocked(m, reason)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
