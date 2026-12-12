package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func bindTestAlertHistory(t *testing.T, d *Daemon) *wsalerthistory.Store {
	t.Helper()
	h, err := wsalerthistory.Open(filepath.Join(t.TempDir(), wsalerthistory.StoreName), wsalerthistory.WithOnChange(d.AlertHistoryChanged))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.SetAlertHistory(nil); _ = h.Close() })
	d.SetAlertHistory(h)
	return h
}

func historyTestDaemon(t *testing.T) (*Daemon, *wsalerthistory.Store) {
	t.Helper()
	d := &Daemon{dir: t.TempDir(), log: io.Discard, labels: map[string]string{"live": "Live lead"}}
	d.index = NewIndex(IndexOptions{})
	d.index.sessions["live"] = &indexEntry{session: Session{
		Registration: Registration{ReplyID: "live", Project: "/repo/worktree", GitCommonDir: "/repo/.git", Branch: "feature"},
	}}
	d.index.publishRowsForTest()
	// History rendering must not invoke Session's lifecycle checks.
	d.index.opts.ClosedAt = func(string) string { t.Fatal("history called Session"); return "" }
	return d, bindTestAlertHistory(t, d)
}

func historyRequest(d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	return composerHTTP(d, method, path, body, "http://127.0.0.1", "127.0.0.1:1234", nil)
}

func recordTestHistory(t *testing.T, h *wsalerthistory.Store, e wsalerthistory.Entry) wsalerthistory.Entry {
	t.Helper()
	if e.Kind == "" {
		e.Kind = wsalerthistory.KindCallUser
	}
	if e.ReplyID == "" {
		e.ReplyID = "live"
	}
	e, changed, err := h.Record(e)
	if err != nil || !changed {
		t.Fatalf("record %+v: changed=%t err=%v", e, changed, err)
	}
	return e
}

type historyAlarmService struct {
	*alarmTestService
	cancelCalls int
}

func (s *historyAlarmService) Cancel(r, id string) (bool, []wsalarm.Alarm, int64, error) {
	s.cancelCalls++
	return s.alarmTestService.Cancel(r, id)
}
func (s *historyAlarmService) CancelAll(r string) (int, int64, error) {
	s.cancelCalls++
	return s.alarmTestService.CancelAll(r)
}

func bindHistoryAlarms(t *testing.T, d *Daemon) *historyAlarmService {
	t.Helper()
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), wsalarm.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := &historyAlarmService{alarmTestService: &alarmTestService{store: store, gate: errors.New("per-lead authority must not run")}}
	d.SetUserAlarms(s)
	return s
}

func TestAlertHistoryGETAndClear(t *testing.T) {
	d, h := historyTestDaemon(t)
	s := bindHistoryAlarms(t, d)
	boundRev, _ := d.alertHistoryHub.current()
	for _, id := range []string{"live", "closed"} {
		if _, _, _, err := s.Add(id, "condition "+id); err != nil {
			t.Fatal(err)
		}
	}
	recordTestHistory(t, h, wsalerthistory.Entry{AlertID: "old", ReplyID: "closed", Urgency: "normal"})
	recordTestHistory(t, h, wsalerthistory.Entry{AlertID: "new", Urgency: "alarm", Title: "Attention"})
	var body struct {
		Rev           uint64              `json:"rev"`
		Entries       []alertHistoryEntry `json:"entries"`
		TotalUnread   int                 `json:"total_unread"`
		AlarmUnread   int                 `json:"alarm_unread"`
		Armed         []armedHistoryAlarm `json:"armed"`
		MaxEntries    int                 `json:"max_entries"`
		RetentionDays int                 `json:"retention_days"`
	}
	ops := h.Ops()
	for i := 0; i < 3; i++ {
		r := historyRequest(d, "GET", "/api/alerts/history", "")
		if r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %d %s", r.Code, r.Body)
		}
		if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
	if h.Ops() != ops {
		t.Fatalf("GET touched history store: ops %d -> %d", ops, h.Ops())
	}
	if body.Rev != boundRev+2 || body.TotalUnread != 2 || body.AlarmUnread != 1 || body.MaxEntries != 200 || body.RetentionDays != 30 {
		t.Fatalf("GET metadata %+v", body)
	}
	if len(body.Entries) != 2 || body.Entries[0].AlertID != "new" || !body.Entries[0].SessionAvailable || body.Entries[1].AlertID != "old" || body.Entries[1].SessionAvailable {
		t.Fatalf("entries %+v", body.Entries)
	}
	if len(body.Armed) != 2 {
		t.Fatalf("armed %+v", body.Armed)
	}
	for _, a := range body.Armed {
		if a.ReplyID == "live" {
			if !a.SessionAvailable || a.SessionLabel != "Live lead" || a.Worktree != "worktree" || a.Branch != "feature" {
				t.Fatalf("live alarm %+v", a)
			}
		} else if a.ReplyID != "closed" || a.SessionAvailable {
			t.Fatalf("closed alarm %+v", a)
		}
	}
	if r := historyRequest(d, "HEAD", "/api/alerts/history", ""); r.Code != 200 {
		t.Fatalf("HEAD %d %s", r.Code, r.Body)
	}
	armed := s.ListAll()
	r := historyRequest(d, "DELETE", "/api/alerts/history", "")
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"removed":2`) || !strings.Contains(r.Body.String(), fmt.Sprintf(`"rev":%d`, boundRev+3)) {
		t.Fatalf("clear %d %s", r.Code, r.Body)
	}
	if len(h.Snapshot().Entries) != 0 || s.cancelCalls != 0 || !reflect.DeepEqual(armed, s.ListAll()) {
		t.Fatal("history clear changed armed alarms")
	}
	d.SetUserAlarms(nil)
	r = historyRequest(d, "GET", "/api/alerts/history", "")
	if !strings.Contains(r.Body.String(), `"armed":[]`) || !strings.Contains(r.Body.String(), `"entries":[]`) {
		t.Fatalf("empty arrays %s", r.Body)
	}
}

func TestAlertHistoryReadAndDismissCoupling(t *testing.T) {
	d, h := historyTestDaemon(t)
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "pending", ReplyID: "live"}); err != nil {
		t.Fatal(err)
	}
	r := historyRequest(d, "POST", "/api/alerts/read", `{"id":"pending"}`)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":1`) || len(d.LocalAlertSink().Pending()) != 0 {
		t.Fatalf("read %d %s pending=%v", r.Code, r.Body, d.LocalAlertSink().Pending())
	}
	entry := h.Snapshot().Entries[0]
	if entry.ReadAt == "" || entry.DismissedAt != "" {
		t.Fatalf("read audit %+v", entry)
	}
	if r = historyRequest(d, "POST", "/api/alerts/read", `{"id":"pending"}`); r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":0`) {
		t.Fatalf("repeat read %d %s", r.Code, r.Body)
	}
	if r = historyRequest(d, "POST", "/api/alerts/read", `{"id":"unknown"}`); r.Code != 404 || !strings.Contains(r.Body.String(), `"error":"alert not found"`) {
		t.Fatalf("unknown %d %s", r.Code, r.Body)
	}
	for _, body := range []string{`{}`, `null`, `[]`, `{"id":"pending","all":true}`, `{"id":"pending","all":null}`, `{"id":null,"all":true}`, `{"all":false}`, `{"all":null}`, `{"id":""}`, `{"id":1}`, `{"all":"true"}`, `{"all":true,"extra":1}`, `{"all":true} {}`, strings.Repeat("x", 16385)} {
		if r = historyRequest(d, "POST", "/api/alerts/read", body); r.Code != 400 {
			t.Fatalf("malformed %s -> %d %s", body, r.Code, r.Body)
		}
	}
	for i := 0; i < 40; i++ {
		recordTestHistory(t, h, wsalerthistory.Entry{AlertID: fmt.Sprintf("old-%d", i)})
	}
	sink := d.LocalAlertSink()
	seq, _, _ := sink.since(0)
	if r = historyRequest(d, "POST", "/api/alerts/read", `{"all":true}`); r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":40`) {
		t.Fatalf("all read %d %s", r.Code, r.Body)
	}
	_, events, _ := sink.since(seq)
	if len(events) != 0 {
		t.Fatalf("non-pending history published %d banner events", len(events))
	}
	// Mark-all also dismisses pending IDs already read, not just changed IDs.
	if _, err := sink.Deliver(context.Background(), UserAlert{AlertID: "pending"}); err != nil {
		t.Fatal(err)
	}
	if r = historyRequest(d, "POST", "/api/alerts/read", `{"all":true}`); r.Code != 200 || len(sink.Pending()) != 0 {
		t.Fatalf("all pending %d %s", r.Code, r.Body)
	}
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "dismissed", ReplyID: "live"}); err != nil {
		t.Fatal(err)
	}
	if r = historyRequest(d, "POST", "/api/alerts/dismissed/dismiss", ""); r.Code != 200 {
		t.Fatalf("dismiss %d %s", r.Code, r.Body)
	}
	entry = h.Snapshot().Entries[0]
	if entry.AlertID != "dismissed" || entry.ReadAt == "" || entry.DismissedAt == "" {
		t.Fatalf("dismiss audit %+v", entry)
	}
}

func TestAlertHistoryDispatchRecording(t *testing.T) {
	for _, tc := range []struct {
		name                string
		alarm, disarm, fail bool
	}{
		{name: "fired", alarm: true, disarm: true},
		{name: "unknown alarm", alarm: true},
		{name: "call"},
		{name: "failed", alarm: true, disarm: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, h := historyTestDaemon(t)
			s := bindHistoryAlarms(t, d)
			alert := UserAlert{AlertID: "dispatch", ReplyID: "live", Message: "Please review", Urgency: "alarm", Topic: "decision"}
			if tc.alarm {
				alarm, _, _, err := s.Add("live", "build finished")
				if err != nil {
					t.Fatal(err)
				}
				alert.AlarmID = alarm.ID
			}
			d.SetAlarmDisarmer(func(replyID, alarmID string) (bool, error) {
				if !tc.disarm {
					return false, nil
				}
				return s.store.Disarm(replyID, alarmID)
			})
			if tc.fail {
				d.UserAlertRouter().SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return nil }))
			}
			result, err := d.DispatchUserAlert(context.Background(), alert)
			if tc.fail {
				if err == nil || len(h.Snapshot().Entries) != 0 || len(s.ListAll()) != 1 {
					t.Fatalf("failed dispatch result=%+v err=%v history=%+v", result, err, h.Snapshot())
				}
				return
			}
			if err != nil || result.AlarmDisarmed != tc.disarm {
				t.Fatalf("dispatch %+v %v", result, err)
			}
			entries := h.Snapshot().Entries
			if len(entries) != 1 {
				t.Fatalf("exactly one row: %+v", entries)
			}
			e := entries[0]
			if e.AlertID != result.AlertID || e.Title != "Live lead" || e.Message != alert.Message || e.Urgency != result.Urgency || e.ReplyID != alert.ReplyID || e.Topic != alert.Topic || e.SessionLabel != "Live lead" || e.Branch != "feature" || e.Worktree != "worktree" || e.CreatedAt == "" {
				t.Fatalf("recorded envelope %+v", e)
			}
			if tc.disarm {
				if e.Kind != wsalerthistory.KindAlarmFired || e.AlarmID != alert.AlarmID || e.Condition != "build finished" || len(s.ListAll()) != 0 {
					t.Fatalf("pre-disarm condition %+v armed=%v", e, s.ListAll())
				}
			} else if e.Kind != wsalerthistory.KindCallUser || e.AlarmID != "" || e.Condition != "" {
				t.Fatalf("call row %+v", e)
			}
			d.SetAlertHistory(nil)
			if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "live"}); err != nil {
				t.Fatalf("unbound dispatch %v", err)
			}
		})
	}
}

func TestAlertHistoryCancelledAndRecordFailure(t *testing.T) {
	d, h := historyTestDaemon(t)
	rev, wake := d.alertHistoryHub.current()
	if rev != 1 {
		t.Fatal(rev)
	}
	d.RecordAlarmsCancelled("live", "user", nil)
	if after, _ := d.alertHistoryHub.current(); after != rev {
		t.Fatal("empty cancellation bumped revision")
	}
	d.RecordAlarmsCancelled("live", wsalerthistory.ReasonUser, []wsalarm.Alarm{{ID: "a", Condition: "done"}})
	select {
	case <-wake:
	default:
		t.Fatal("history mutation did not wake hub")
	}
	d.RecordAlarmsCancelled("live", wsalerthistory.ReasonSessionClosed, []wsalarm.Alarm{{ID: "b", Condition: "closed"}})
	entries := h.Snapshot().Entries
	if len(entries) != 2 || entries[0].Reason != "session_closed" || entries[1].Reason != "user" {
		t.Fatalf("cancel rows %+v", entries)
	}
	for _, e := range entries {
		if e.Kind != wsalerthistory.KindAlarmCancelled || e.ReadAt == "" || e.Urgency != "normal" || e.Title != "Live lead" || e.SessionLabel != "Live lead" || e.Worktree != "worktree" || e.Branch != "feature" {
			t.Fatalf("cancel audit %+v", e)
		}
	}
	rev, _ = d.alertHistoryHub.current()
	d.UserAlarmsChanged("live")
	if after, _ := d.alertHistoryHub.current(); after != rev+1 {
		t.Fatal("armed list did not bump history revision")
	}
	var logs bytes.Buffer
	d.log = &logs
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "live"})
	d.RecordAlarmsCancelled("live", "user", []wsalarm.Alarm{{ID: "c"}})
	if err != nil || result.Status != "queued" || strings.Count(logs.String(), "dashboard: alert history:") != 2 {
		t.Fatalf("best effort recording result=%+v err=%v logs=%s", result, err, logs.String())
	}
	d.SetAlertHistory(nil)
	d.RecordAlarmsCancelled("live", "user", []wsalarm.Alarm{{ID: "d"}})
}

func TestAlertHistoryAccess(t *testing.T) {
	d, _ := historyTestDaemon(t)
	for _, tc := range []struct {
		name, method, path, origin, remote, fetch string
		want                                      int
	}{
		{"nonlocal", "GET", "/api/alerts/history", "", "192.0.2.1:1234", "", 404},
		{"foreign post", "POST", "/api/alerts/read", "http://evil.example", "127.0.0.1:1234", "", 403},
		{"foreign delete", "DELETE", "/api/alerts/history", "http://evil.example", "127.0.0.1:1234", "", 403},
		{"missing origin", "POST", "/api/alerts/read", "", "127.0.0.1:1234", "", 403},
		{"foreign get", "GET", "/api/alerts/history", "http://evil.example", "127.0.0.1:1234", "", 403},
		{"cross site get", "GET", "/api/alerts/history", "", "127.0.0.1:1234", "cross-site", 403},
		{"wrong history method", "POST", "/api/alerts/history", "http://127.0.0.1", "127.0.0.1:1234", "", 405},
		{"wrong read method", "GET", "/api/alerts/read", "", "127.0.0.1:1234", "", 405},
		{"put", "PUT", "/api/alerts/history", "http://127.0.0.1", "127.0.0.1:1234", "", 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://127.0.0.1"+tc.path, strings.NewReader(`{"all":true}`))
			req.RemoteAddr = tc.remote
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.fetch)
			r := httptest.NewRecorder()
			if tc.path == "/api/alerts/read" {
				d.handleAlertRead(r, req)
			} else {
				d.handleAlertHistory(r, req)
			}
			if r.Code != tc.want || r.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d want %d: %s", r.Code, tc.want, r.Body)
			}
			if tc.want == 403 && strings.TrimSpace(r.Body.String()) != `{"error":"cross-origin request refused"}` {
				t.Fatalf("JSON refusal %s", r.Body)
			}
		})
	}
	d.SetAlertHistory(nil)
	for _, tc := range []struct{ method, path string }{{"GET", "/api/alerts/history"}, {"DELETE", "/api/alerts/history"}, {"POST", "/api/alerts/read"}} {
		r := historyRequest(d, tc.method, tc.path, `{"all":true}`)
		if r.Code != 503 || strings.TrimSpace(r.Body.String()) != `{"error":"alert history is unavailable"}` {
			t.Fatalf("unbound %d %s", r.Code, r.Body)
		}
	}
}

func TestAlertHistorySSEConnectAndRead(t *testing.T) {
	f := startPageFixture(t, withTracker(newFakeTracker()))
	h := bindTestAlertHistory(t, f.d)
	railEvents := openSSE(t, f.base+"/rail/events")
	if event := nextUserAlertEvent(t, railEvents, "alert-history"); event.data != `{"rev":1}` {
		t.Fatalf("rail connect %s", event.data)
	}
	filtered := openSSE(t, f.base+"/s/livesession/events?regions=entries,convlive")
	// The tracker sentinel is sent after all connect events, establishing that
	// this filtered consumer passed the history-connect boundary.
	waitFor(t, "filtered stream connect sentinel", func() bool {
		for {
			select {
			case event, ok := <-filtered:
				if !ok {
					t.Fatal("filtered stream closed")
				}
				if event.name == "alert-history" {
					t.Fatal("filtered consumer received history")
				}
				if event.name == "tracker" {
					return true
				}
			default:
				return false
			}
		}
	})
	events := openSSE(t, f.base+"/s/livesession/events")
	initial := nextUserAlertEvent(t, events, "alert-history")
	if initial.data != `{"rev":1}` {
		t.Fatalf("connect %s", initial.data)
	}
	recordTestHistory(t, h, wsalerthistory.Entry{AlertID: "sse", ReplyID: "livesession"})
	if r := historyRequest(f.d, http.MethodPost, "/api/alerts/read", `{"id":"sse"}`); r.Code != 200 {
		t.Fatalf("read %d %s", r.Code, r.Body)
	}
	for {
		event := nextUserAlertEvent(t, events, "alert-history")
		var body struct {
			Rev uint64 `json:"rev"`
		}
		if err := json.Unmarshal([]byte(event.data), &body); err != nil {
			t.Fatal(err)
		}
		if body.Rev == 3 {
			break
		}
	}
}

// Hold dispatch after banner publication and disarm, but before history insertion.
func blockHistoryDispatch(t *testing.T, d *Daemon, id string) func() AlertDispatchResult {
	t.Helper()
	s := bindHistoryAlarms(t, d)
	alarm, _, _, err := s.Add("live", "dispatch condition")
	if err != nil {
		t.Fatal(err)
	}
	disarmed, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	d.SetAlarmDisarmer(func(replyID, alarmID string) (bool, error) {
		found, err := s.store.Disarm(replyID, alarmID)
		close(disarmed)
		<-release
		return found, err
	})
	var result AlertDispatchResult
	var dispatchErr error
	go func() {
		defer close(done)
		result, dispatchErr = d.DispatchUserAlert(context.Background(), UserAlert{
			AlertID: id, ReplyID: "live", AlarmID: alarm.ID, Urgency: "alarm",
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "blocked dispatch joined", done)
	})
	wstestutil.WaitSignal(t, "banner published and alarm disarmed before recording", disarmed)
	return func() AlertDispatchResult {
		t.Helper()
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "dispatch history recorded", done)
		if dispatchErr != nil || !result.AlarmDisarmed {
			t.Fatalf("dispatch %+v: %v", result, dispatchErr)
		}
		return result
	}
}

func TestAlertHistoryDismissBeforeRecording(t *testing.T) {
	d, h := historyTestDaemon(t)
	finish := blockHistoryDispatch(t, d, "in-flight")
	if len(h.Snapshot().Entries) != 0 || len(d.LocalAlertSink().Pending()) != 1 {
		t.Fatal("dispatch did not stop between banner publication and recording")
	}
	ops := h.Ops()
	r := historyRequest(d, "POST", "/api/alerts/in-flight/dismiss", "")
	if r.Code != 200 {
		t.Fatalf("dismiss %d %s", r.Code, r.Body)
	}
	finish()
	snapshot := h.Snapshot()
	if len(snapshot.Entries) != 1 {
		t.Fatalf("history %+v", snapshot)
	}
	e := snapshot.Entries[0]
	if e.AlertID != "in-flight" || e.ReadAt == "" || e.DismissedAt == "" || snapshot.TotalUnread != 0 || snapshot.AlarmUnread != 0 {
		t.Fatalf("dismissal lost before insertion: %+v", snapshot)
	}
	if len(d.LocalAlertSink().Pending()) != 0 || h.Ops() != ops+1 {
		t.Fatalf("pending banner or extra history commit: pending=%v ops=%d", d.LocalAlertSink().Pending(), h.Ops()-ops)
	}
}

func TestAlertHistoryMarkAllDuringDispatch(t *testing.T) {
	d, h := historyTestDaemon(t)
	finish := blockHistoryDispatch(t, d, "in-flight")
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "recorded", ReplyID: "live"}); err != nil {
		t.Fatal(err)
	}
	r := historyRequest(d, "POST", "/api/alerts/read", `{"all":true}`)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":1`) {
		t.Fatalf("mark all %d %s", r.Code, r.Body)
	}
	pending := d.LocalAlertSink().Pending()
	if len(pending) != 1 || pending[0].AlertID != "in-flight" {
		t.Fatalf("mark-all banner selection: %+v", pending)
	}
	// The selection is taken under the store writer lock, so there is no
	// separate snapshot window between the read mutation and its banner targets.
	finish()
	snapshot := h.Snapshot()
	if len(snapshot.Entries) != 2 || snapshot.TotalUnread != 1 || snapshot.AlarmUnread != 1 {
		t.Fatalf("history %+v", snapshot)
	}
	for _, e := range snapshot.Entries {
		if (e.AlertID == "recorded" && e.ReadAt == "") || (e.AlertID == "in-flight" && e.ReadAt != "") || e.DismissedAt != "" {
			t.Fatalf("mark-all audit %+v", e)
		}
	}
	pending = d.LocalAlertSink().Pending()
	if len(pending) != 1 || pending[0].AlertID != "in-flight" {
		t.Fatalf("in-flight banner was dismissed: %+v", pending)
	}
}

func TestAlertHistoryPendingDismissalsAreBounded(t *testing.T) {
	d, h := historyTestDaemon(t)
	for i := 0; i < pendingAlertDismissalLimit+1; i++ {
		id := fmt.Sprintf("pending-%d", i)
		if _, err := d.LocalAlertSink().Deliver(context.Background(), UserAlert{AlertID: id}); err != nil {
			t.Fatal(err)
		}
		if r := historyRequest(d, "POST", "/api/alerts/"+id+"/dismiss", ""); r.Code != 200 {
			t.Fatalf("dismiss %d %s", r.Code, r.Body)
		}
	}
	if len(d.alertDismissals.entries) != pendingAlertDismissalLimit || d.alertDismissals.entries[0].id != "pending-1" {
		t.Fatalf("unbounded or unordered dismissals: %+v", d.alertDismissals.entries)
	}
	for _, id := range []string{"unknown", "pending-1"} {
		if r := historyRequest(d, "POST", "/api/alerts/"+id+"/dismiss", ""); r.Code != 200 {
			t.Fatalf("repeat dismiss %d %s", r.Code, r.Body)
		}
	}
	if len(d.alertDismissals.entries) != pendingAlertDismissalLimit || d.alertDismissals.entries[0].id != "pending-1" {
		t.Fatal("non-pending dismissal changed retained set")
	}
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "live", AlertID: "pending-1"}); err != nil {
		t.Fatal(err)
	}
	if len(d.alertDismissals.entries) != pendingAlertDismissalLimit-1 {
		t.Fatal("applied dismissal was not consumed")
	}
	e := h.Snapshot().Entries[0]
	if e.ReadAt == "" || e.DismissedAt == "" {
		t.Fatalf("retained dismissal not applied: %+v", e)
	}
}

func TestAlertHistoryBindingPublishesRevision(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	_, wake := d.alertHistoryHub.current()
	bindTestAlertHistory(t, d)
	select {
	case <-wake:
	default:
		t.Fatal("history binding did not wake existing subscriber")
	}
	rev, wake := d.alertHistoryHub.current()
	if rev != 1 {
		t.Fatal(rev)
	}
	if r := historyRequest(d, "GET", "/api/alerts/history", ""); r.Code != 200 {
		t.Fatal(r.Code)
	}
	bindHistoryAlarms(t, d)
	select {
	case <-wake:
	default:
		t.Fatal("alarm binding did not wake existing subscriber")
	}
	if after, _ := d.alertHistoryHub.current(); after != rev+1 {
		t.Fatal(after)
	}
}

func TestAlertHistorySessionRemovalWithoutArmedAlarms(t *testing.T) {
	f := startPageFixture(t)
	h := bindTestAlertHistory(t, f.d)
	recordTestHistory(t, h, wsalerthistory.Entry{AlertID: "retained", ReplyID: "boardsession"})
	before := historyRequest(f.d, "GET", "/api/alerts/history", "")
	if !strings.Contains(before.Body.String(), `"session_available":true`) {
		t.Fatal(before.Body)
	}
	_, wake := f.d.alertHistoryHub.current()
	if err := RemoveRegistration(f.dir, "boardsession"); err != nil {
		t.Fatal(err)
	}
	f.d.index.RefreshSession("boardsession")
	wstestutil.WaitSignal(t, "membership removal wakes history without alarms", wake)
	after := historyRequest(f.d, "GET", "/api/alerts/history", "")
	if !strings.Contains(after.Body.String(), `"session_available":false`) || !strings.Contains(after.Body.String(), `"alert_id":"retained"`) {
		t.Fatal(after.Body)
	}
}

func TestDispatchedAlertHistoryCreatedAt(t *testing.T) {
	for _, supplied := range []bool{false, true} {
		t.Run(fmt.Sprint(supplied), func(t *testing.T) {
			d, h := historyTestDaemon(t)
			stamp := ""
			if supplied {
				stamp = time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
			}
			d.recordDispatchedAlert(UserAlert{ReplyID: "live", CreatedAt: stamp},
				AlertDispatchResult{AlertID: "timestamp", Urgency: "normal"}, "")
			entries := h.Snapshot().Entries
			if len(entries) != 1 {
				t.Fatalf("entries = %+v", entries)
			}
			if supplied && entries[0].CreatedAt != stamp {
				t.Fatalf("created_at = %q, want %q", entries[0].CreatedAt, stamp)
			}
			if _, err := time.Parse(time.RFC3339Nano, entries[0].CreatedAt); err != nil {
				t.Fatal(err)
			}
		})
	}
}
