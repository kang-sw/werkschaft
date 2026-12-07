package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsalarm"
)

// UserAlarmService supplies live lead authority and memory-backed alarm operations.
type UserAlarmService interface {
	OpenHostedLead(string) error
	List(string) ([]wsalarm.Alarm, int64, error)
	ListAll() []wsalarm.Alarm
	Add(string, string) (wsalarm.Alarm, []wsalarm.Alarm, int64, error)
	Cancel(string, string) (bool, []wsalarm.Alarm, int64, error)
	CancelAll(string) (int, int64, error)
	Rev(string) int64
}

func (d *Daemon) SetUserAlarms(svc UserAlarmService) {
	defer d.AlertHistoryChanged()
	if svc == nil {
		d.userAlarms.Store(nil)
		return
	}
	d.userAlarms.Store(&svc)
}
func (d *Daemon) UserAlarmsChanged(replyID string) {
	d.AlertHistoryChanged()
	if d.broker != nil {
		d.broker.signalAll()
	}
}
func (d *Daemon) userAlarmRev(replyID string) int64 {
	svc := d.userAlarms.Load()
	if svc == nil || replyID == "" {
		return 0
	}
	return (*svc).Rev(replyID)
}

const alarmLeadOnly = "alarms are only supported for open hosted top-level lead sessions"

func alarmError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
func alarmServiceError(w http.ResponseWriter, err error) {
	status := http.StatusNotFound
	switch {
	case errors.Is(err, wsalarm.ErrNotHostedTopLevelLead):
		alarmError(w, http.StatusForbidden, alarmLeadOnly)
		return
	case errors.Is(err, wsalarm.ErrEmptyCondition), errors.Is(err, wsalarm.ErrConditionTooLong):
		status = http.StatusBadRequest
	case errors.Is(err, wsalarm.ErrAlarmLimit):
		status = http.StatusConflict
	}
	alarmError(w, status, err.Error())
}
func (d *Daemon) handleUserAlarms(w http.ResponseWriter, r *http.Request, replyID, rest string) {
	w.Header().Set("Cache-Control", "no-store")
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	write := r.Method == http.MethodPost || r.Method == http.MethodDelete
	if write && !own {
		alarmError(w, 403, "cross-origin request refused")
		return
	}
	if !write && (crossSiteFetch(r) || (r.Header.Get("Origin") != "" && !own)) {
		alarmError(w, 403, "cross-origin request refused")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !write {
		alarmError(w, 405, "method not allowed")
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		alarmError(w, 404, "unknown session")
		return
	}
	session, found := d.index.Session(replyID)
	if !found {
		alarmError(w, 404, "unknown session")
		return
	}
	if !session.Hosted || session.ParentReplyID != "" {
		alarmError(w, 403, alarmLeadOnly)
		return
	}
	sp := d.userAlarms.Load()
	if sp == nil {
		alarmError(w, 503, "user alarms are unavailable")
		return
	}
	svc := *sp
	if err := svc.OpenHostedLead(replyID); err != nil {
		alarmServiceError(w, err)
		return
	}
	if rest != "" && (!strings.HasPrefix(rest, "/") || len(rest) == 1 || strings.Contains(rest[1:], "/")) {
		alarmError(w, 404, "unknown alarm route")
		return
	}
	if rest != "" && r.Method != http.MethodDelete {
		alarmError(w, 405, "method not allowed")
		return
	}
	list := func(alarms []wsalarm.Alarm) []wsalarm.Alarm {
		if alarms == nil {
			return []wsalarm.Alarm{}
		}
		return alarms
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		alarms, rev, err := svc.List(replyID)
		if err != nil {
			alarmServiceError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"alarms": list(alarms), "rev": rev})
	case http.MethodPost:
		var req struct {
			Condition string `json:"condition"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			alarmError(w, 400, "malformed request")
			return
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			alarmError(w, 400, "malformed request")
			return
		}
		alarm, alarms, rev, err := svc.Add(replyID, req.Condition)
		if err != nil {
			alarmServiceError(w, err)
			return
		}
		writeJSON(w, 201, map[string]any{"alarm": alarm, "alarms": list(alarms), "rev": rev})
	case http.MethodDelete:
		if rest == "" {
			removed, rev, err := svc.CancelAll(replyID)
			if err != nil {
				alarmServiceError(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"removed": removed, "alarms": []wsalarm.Alarm{}, "rev": rev})
			return
		}
		removed, alarms, rev, err := svc.Cancel(replyID, rest[1:])
		if err != nil {
			alarmServiceError(w, err)
			return
		}
		body := map[string]any{"removed": removed, "alarms": list(alarms), "rev": rev}
		status := 200
		if !removed {
			status = 404
			body["error"] = "alarm not found"
		}
		writeJSON(w, status, body)
	}
}
