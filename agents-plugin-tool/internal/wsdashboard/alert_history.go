package wsdashboard

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
)

// alert-history is a revision-only SSE event, independent of the banner ring.
type alertHistoryHub struct {
	mu   sync.Mutex
	rev  uint64
	wake chan struct{}
}

func (h *alertHistoryHub) current() (uint64, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.rev, h.wake
}

func (h *alertHistoryHub) bump() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rev++
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
}

const pendingAlertDismissalLimit = 64

type pendingAlertDismissal struct {
	id string
	at string
}

// Only a dismissal that removed a real banner can precede its history row.
// Keep the set bounded when an accepted banner never reaches history.
type pendingAlertDismissals struct {
	mu      sync.Mutex
	entries []pendingAlertDismissal
}

func (d *Daemon) SetAlertHistory(h *wsalerthistory.Store) {
	d.alertHistory.Store(h)
	d.AlertHistoryChanged()
}

func (d *Daemon) AlertHistoryChanged() { d.alertHistoryHub.bump() }

func (d *Daemon) logAlertHistoryError(err error) {
	if err != nil && d.log != nil {
		fmt.Fprintf(d.log, "dashboard: alert history: %v\n", err)
	}
}

func (d *Daemon) RecordAlarmsCancelled(replyID, reason string, alarms []wsalarm.Alarm) {
	h := d.alertHistory.Load()
	if h == nil || len(alarms) == 0 {
		return
	}
	alert := d.enrichUserAlert(UserAlert{ReplyID: replyID})
	for _, a := range alarms {
		_, _, err := h.Record(wsalerthistory.Entry{
			Kind: wsalerthistory.KindAlarmCancelled, Urgency: "normal",
			ReplyID: replyID, SessionLabel: alert.SessionLabel, Worktree: alert.Worktree,
			Branch: alert.Branch, Title: alert.Title, AlarmID: a.ID, Condition: a.Condition, Reason: reason,
		})
		d.logAlertHistoryError(err)
	}
}

func (d *Daemon) recordDispatchedAlert(alert UserAlert, result AlertDispatchResult, condition string) {
	h := d.alertHistory.Load()
	if h == nil {
		return
	}
	entry := wsalerthistory.Entry{
		CreatedAt: alert.CreatedAt,
		Command:   alert.Command, OpenGen: alert.OpenGen, WorktreeRoot: alert.WorktreeRoot,
		DispatchedDaemonEpoch: alert.DispatchedDaemonEpoch, DispatchedCompactionCount: alert.DispatchedCompactionCount,
		AlertID: result.AlertID, Kind: wsalerthistory.KindCallUser, Urgency: result.Urgency,
		ReplyID: alert.ReplyID, SessionLabel: alert.SessionLabel, Worktree: alert.Worktree,
		Branch: alert.Branch, Topic: alert.Topic, Title: alert.Title, Message: alert.Message,
	}
	if result.AlarmDisarmed {
		entry.Kind, entry.AlarmID, entry.Condition = wsalerthistory.KindAlarmFired, alert.AlarmID, condition
	}
	// Serialize the missing-row dismissal check with insertion, without
	// holding this lock while the router waits on external delivery channels.
	d.alertDismissals.mu.Lock()
	defer d.alertDismissals.mu.Unlock()
	pending := -1
	for i, dismissed := range d.alertDismissals.entries {
		if dismissed.id == result.AlertID {
			entry.ReadAt, entry.DismissedAt = dismissed.at, dismissed.at
			pending = i
			break
		}
	}
	_, _, err := h.Record(entry)
	if err == nil && pending >= 0 {
		d.alertDismissals.entries = append(d.alertDismissals.entries[:pending], d.alertDismissals.entries[pending+1:]...)
	}
	d.logAlertHistoryError(err)
}

func (d *Daemon) alertAlarmCondition(replyID, alarmID string) string {
	if svc := d.userAlarms.Load(); svc != nil {
		for _, a := range (*svc).ListAll() {
			if a.ReplyID == replyID && a.ID == alarmID {
				return a.Condition
			}
		}
	}
	return ""
}

func (d *Daemon) alertSessionAvailable(replyID string) bool {
	if d.index == nil {
		return false
	}
	d.index.mu.Lock()
	defer d.index.mu.Unlock()
	return d.index.sessions[replyID] != nil
}

type alertHistoryEntry struct {
	wsalerthistory.Entry
	SessionAvailable bool `json:"session_available"`
}

type armedHistoryAlarm struct {
	wsalarm.Alarm
	SessionLabel     string `json:"session_label"`
	Worktree         string `json:"worktree"`
	Branch           string `json:"branch"`
	SessionAvailable bool   `json:"session_available"`
}

// The revision precedes both snapshots so it can never describe newer data.
func (d *Daemon) writeAlertHistory(w http.ResponseWriter, h *wsalerthistory.Store) {
	rev, _ := d.alertHistoryHub.current()
	snapshot := h.Snapshot()
	entries := make([]alertHistoryEntry, 0, len(snapshot.Entries))
	for _, e := range snapshot.Entries {
		e.Command = d.alertCommandView(e)
		entries = append(entries, alertHistoryEntry{e, d.alertSessionAvailable(e.ReplyID)})
	}
	armed := []armedHistoryAlarm{}
	if svc := d.userAlarms.Load(); svc != nil {
		for _, a := range (*svc).ListAll() {
			alert := d.enrichUserAlert(UserAlert{ReplyID: a.ReplyID})
			armed = append(armed, armedHistoryAlarm{a, alert.SessionLabel, alert.Worktree, alert.Branch, d.alertSessionAvailable(a.ReplyID)})
		}
	}
	writeJSON(w, 200, map[string]any{
		"rev": rev, "entries": entries, "total_unread": snapshot.TotalUnread, "alarm_unread": snapshot.AlarmUnread,
		"armed": armed, "max_entries": wsalerthistory.MaxEntries, "retention_days": int(wsalerthistory.Retention.Hours() / 24),
	})
}

func (d *Daemon) alertHistoryAccess(w http.ResponseWriter, r *http.Request, readRoute bool) *wsalerthistory.Store {
	w.Header().Set("Cache-Control", "no-store")
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return nil
	}
	write := r.Method == http.MethodPost || r.Method == http.MethodDelete
	if (write && !own) || (!write && (crossSiteFetch(r) || (r.Header.Get("Origin") != "" && !own))) {
		alarmError(w, 403, "cross-origin request refused")
		return nil
	}
	if (readRoute && r.Method != http.MethodPost) || (!readRoute && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodDelete) {
		alarmError(w, 405, "method not allowed")
		return nil
	}
	h := d.alertHistory.Load()
	if h == nil {
		alarmError(w, 503, "alert history is unavailable")
	}
	return h
}

func (d *Daemon) handleAlertHistory(w http.ResponseWriter, r *http.Request) {
	h := d.alertHistoryAccess(w, r, false)
	if h == nil {
		return
	}
	if r.Method != http.MethodDelete {
		d.writeAlertHistory(w, h)
		return
	}
	n, err := h.Clear()
	if err != nil {
		d.logAlertHistoryError(err)
		alarmError(w, 500, "could not clear alert history")
		return
	}
	rev, _ := d.alertHistoryHub.current()
	writeJSON(w, 200, map[string]any{"removed": n, "rev": rev})
}

func (d *Daemon) handleAlertRead(w http.ResponseWriter, r *http.Request) {
	h := d.alertHistoryAccess(w, r, true)
	if h == nil {
		return
	}
	var req struct {
		ID  json.RawMessage `json:"id"`
		All json.RawMessage `json:"all"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		alarmError(w, 400, "malformed request")
		return
	}
	var id string
	var all bool
	if err := dec.Decode(&struct{}{}); err != io.EOF || (len(req.ID) == 0) == (len(req.All) == 0) {
		alarmError(w, 400, "malformed request")
		return
	}
	if (len(req.ID) != 0 && (json.Unmarshal(req.ID, &id) != nil || id == "")) || (len(req.All) != 0 && (json.Unmarshal(req.All, &all) != nil || !all)) {
		alarmError(w, 400, "malformed request")
		return
	}
	ids := make(map[string]bool)
	changed := 0
	var err error
	if len(req.ID) != 0 {
		ids[id] = true
		for _, e := range h.Snapshot().Entries {
			if e.AlertID == id && e.ReadAt == "" {
				changed = 1
			}
		}
		var found bool
		found, err = h.MarkRead(id)
		if err == nil && !found {
			alarmError(w, 404, "alert not found")
			return
		}
	} else {
		// The store selects under its writer lock; banner dismissal must use
		// that same selection, including entries that were already read.
		var selectedIDs, changedIDs []string
		selectedIDs, changedIDs, err = h.MarkAllRead()
		changed = len(changedIDs)
		for _, id := range selectedIDs {
			ids[id] = true
		}
	}
	if err != nil {
		d.logAlertHistoryError(err)
		alarmError(w, 500, "could not mark alert history read")
		return
	}
	sink := d.LocalAlertSink()
	for _, alert := range sink.Pending() {
		if ids[alert.AlertID] {
			sink.Dismiss(alert.AlertID)
		}
	}
	rev, _ := d.alertHistoryHub.current()
	writeJSON(w, 200, map[string]any{"ok": true, "changed": changed, "rev": rev})
}

func (d *Daemon) dismissAlertHistory(id string, removed bool) {
	h := d.alertHistory.Load()
	if h == nil {
		return
	}
	d.alertDismissals.mu.Lock()
	defer d.alertDismissals.mu.Unlock()
	found, err := h.Dismiss(id)
	d.logAlertHistoryError(err)
	if err != nil || found || !removed {
		return
	}
	for _, pending := range d.alertDismissals.entries {
		if pending.id == id {
			return
		}
	}
	if len(d.alertDismissals.entries) == pendingAlertDismissalLimit {
		copy(d.alertDismissals.entries, d.alertDismissals.entries[1:])
		d.alertDismissals.entries = d.alertDismissals.entries[:pendingAlertDismissalLimit-1]
	}
	d.alertDismissals.entries = append(d.alertDismissals.entries, pendingAlertDismissal{id, time.Now().UTC().Format(time.RFC3339Nano)})
}

// Subscribe before sending the connect frame; the returned wake detects a
// mutation even if it occurs while the frame is being flushed.
func (d *Daemon) sendAlertHistory(sink streamSink) (<-chan struct{}, bool) {
	rev, wake := d.alertHistoryHub.current()
	payload := fmt.Appendf(nil, `{"rev":%d}`, rev)
	return wake, sink.event("alert-history", payload) == nil && sink.flush() == nil
}
