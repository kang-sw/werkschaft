package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsalarm"
)

type alarmTestService struct {
	store *wsalarm.Store
	gate  error
}

func (s *alarmTestService) ListAll() []wsalarm.Alarm {
	alarms := []wsalarm.Alarm{}
	for _, id := range s.store.Sessions() {
		alarms = append(alarms, s.store.SnapshotForSession(id).Alarms...)
	}
	return alarms
}

func (s *alarmTestService) OpenHostedLead(string) error { return s.gate }
func (s *alarmTestService) List(r string) ([]wsalarm.Alarm, int64, error) {
	a, v := s.store.List(r)
	return a, v, nil
}
func (s *alarmTestService) Add(r, c string) (wsalarm.Alarm, []wsalarm.Alarm, int64, error) {
	return s.store.Add(r, c, wsalarm.ActivityFingerprint{})
}
func (s *alarmTestService) Cancel(r, id string) (bool, []wsalarm.Alarm, int64, error) {
	return s.store.Cancel(r, id)
}
func (s *alarmTestService) CancelAll(r string) (int, int64, error) { return s.store.CancelAll(r) }
func (s *alarmTestService) Rev(r string) int64                     { return s.store.Rev(r) }
func alarmFixture(t *testing.T) (*composerFixture, *alarmTestService) {
	t.Helper()
	f := startComposerFixture(t)
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.sqlite"), wsalarm.WithOnChange(f.d.UserAlarmsChanged))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := &alarmTestService{store: store}
	f.d.SetUserAlarms(s)
	return f, s
}
func TestUserAlarmRoutes(t *testing.T) {
	f, s := alarmFixture(t)
	request := func(method, rest, body string) *httptest.ResponseRecorder {
		return composerHTTP(f.d, method, "/s/livesession/alarms"+rest, body, "http://127.0.0.1", "127.0.0.1:1234", nil)
	}
	if r := request("GET", "", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"alarms":[]`) {
		t.Fatalf("empty %d %s", r.Code, r.Body)
	}
	for _, body := range []string{`{}`, `null`, `{"condition":" "}`, `{"condition":"ok","other":1}`, `{"condition":"ok"} {}`, `{"condition":"` + strings.Repeat("x", 501) + `"}`, strings.Repeat("x", 16385)} {
		if r := request("POST", "", body); r.Code != 400 {
			t.Fatalf("invalid body status %d: %s", r.Code, r.Body)
		}
	}
	for i := 0; i < wsalarm.MaxAlarmsPerSession; i++ {
		if r := request("POST", "", `{"condition":"done"}`); r.Code != 201 {
			t.Fatalf("add %d %s", r.Code, r.Body)
		}
	}
	if r := request("POST", "", `{"condition":"full"}`); r.Code != 409 {
		t.Fatalf("limit %d", r.Code)
	}
	if r := request("DELETE", "/absent", ""); r.Code != 404 || !strings.Contains(r.Body.String(), `"removed":false`) {
		t.Fatalf("missing %d %s", r.Code, r.Body)
	}
	alarms, _ := s.store.List("livesession")
	if r := request("DELETE", "/"+alarms[0].ID, ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"removed":true`) {
		t.Fatalf("delete %d %s", r.Code, r.Body)
	}
	if r := request("DELETE", "", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"alarms":[]`) {
		t.Fatalf("clear %d %s", r.Code, r.Body)
	}
	for _, tc := range []struct {
		method, rest string
		want         int
	}{{"PUT", "", 405}, {"GET", "/x", 405}, {"DELETE", "/x/y", 404}, {"DELETE", "/", 404}, {"HEAD", "", 200}} {
		if r := request(tc.method, tc.rest, ""); r.Code != tc.want {
			t.Fatalf("%+v: %d", tc, r.Code)
		}
	}
	s.gate = wsalarm.ErrNotHostedTopLevelLead
	if r := request("GET", "", ""); r.Code != 403 {
		t.Fatalf("closed %d", r.Code)
	}
	s.gate = errors.New("unknown session")
	if r := request("GET", "", ""); r.Code != 404 {
		t.Fatalf("unknown %d", r.Code)
	}
	f.d.SetUserAlarms(nil)
	if r := request("GET", "", ""); r.Code != 503 {
		t.Fatalf("unbound %d", r.Code)
	}
}
func TestUserAlarmOriginGate(t *testing.T) {
	f, _ := alarmFixture(t)
	for _, tc := range []struct {
		method, origin, remote, site string
		want                         int
	}{{"POST", "", "127.0.0.1:1234", "", 403}, {"DELETE", "http://evil.test", "127.0.0.1:1234", "", 403}, {"GET", "http://evil.test", "127.0.0.1:1234", "", 403}, {"GET", "", "127.0.0.1:1234", "cross-site", 403}} {
		r := composerHTTP(f.d, tc.method, "/s/livesession/alarms", "", tc.origin, tc.remote, map[string]string{"Sec-Fetch-Site": tc.site})
		if r.Code != tc.want {
			t.Fatalf("%+v: %d %s", tc, r.Code, r.Body)
		}
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/s/livesession/alarms", nil)
	req.RemoteAddr = "192.0.2.1:4"
	out := httptest.NewRecorder()
	f.d.handleUserAlarms(out, req, "livesession", "")
	if out.Code != 404 {
		t.Fatalf("nonlocal %d", out.Code)
	}
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.ParentReplyID = "parent"
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	if r := composerGet(f.d, "/s/livesession/alarms"); r.Code != 403 {
		t.Fatalf("child %d %s", r.Code, r.Body)
	}
}
func TestUserAlarmDispatchRealStore(t *testing.T) {
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &Daemon{log: io.Discard}
	d.SetAlarmDisarmer(store.Disarm)
	alarm, _, _, err := store.Add("lead", "done", wsalarm.ActivityFingerprint{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: alarm.ID})
	if err != nil || got.Status != "queued" || !got.AlarmDisarmed {
		t.Fatalf("queued %+v %v", got, err)
	}
	got, err = d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: alarm.ID})
	if err != nil || got.AlarmDisarmed {
		t.Fatalf("already disarmed %+v %v", got, err)
	}
	_, _, _, cancel := d.LocalAlertSink().subscribe()
	defer cancel()
	alarm, _, _, _ = store.Add("lead", "again", wsalarm.ActivityFingerprint{})
	got, err = d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: alarm.ID})
	if err != nil || got.Status != "delivered" || !got.AlarmDisarmed {
		t.Fatalf("delivered %+v %v", got, err)
	}
	alarm, _, _, _ = store.Add("lead", "retain", wsalarm.ActivityFingerprint{})
	d.UserAlertRouter().SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return nil }))
	if _, err = d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: alarm.ID}); err == nil {
		t.Fatal("empty sinks accepted")
	}
	a, _ := store.List("lead")
	if len(a) != 1 {
		t.Fatal("failed dispatch removed alarm")
	}
}

func TestUserAlarmSSERevision(t *testing.T) {
	f, s := alarmFixture(t)
	if f.d.userAlarmRev("") != 0 {
		t.Fatal("empty session revision")
	}
	events := openSSE(t, f.base+"/s/livesession/events")
	_, _, rev, err := s.Add("livesession", "done")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "alarm revision event", func() bool {
		got, closed := collect(events)
		if closed {
			t.Fatal("stream closed")
		}
		for _, ev := range got {
			if ev.name == "user-alarms" {
				var body struct {
					Rev int64 `json:"rev"`
				}
				if err := json.Unmarshal([]byte(ev.data), &body); err != nil {
					t.Fatal(err)
				}
				if body.Rev == rev {
					return true
				}
			}
		}
		return false
	})
	f.d.SetUserAlarms(nil)
	if f.d.userAlarmRev("livesession") != 0 {
		t.Fatal("unbound revision")
	}
}

func TestUserAlarmFailedSinkRetainsAlarm(t *testing.T) {
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &Daemon{log: io.Discard}
	d.SetAlarmDisarmer(store.Disarm)
	alarm, _, _, err := store.Add("lead", "done", wsalarm.ActivityFingerprint{})
	if err != nil {
		t.Fatal(err)
	}
	failing := &alertSinkStub{channel: "failed", err: errors.New("sink down")}
	d.UserAlertRouter().SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return []UserAlertSink{failing} }))
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: alarm.ID}); err == nil {
		t.Fatal("failed sink accepted")
	}
	alarms, _ := store.List("lead")
	if len(alarms) != 1 {
		t.Fatal("failed sink removed alarm")
	}
	d.UserAlertRouter().SetPolicy(nil)
	got, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: "unknown"})
	if err != nil || got.AlarmDisarmed {
		t.Fatalf("unknown %+v %v", got, err)
	}
}

func waitAlarmRevision(t *testing.T, events <-chan sseEvent, rev int64) {
	t.Helper()
	waitFor(t, "alarm revision", func() bool {
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("alarm stream closed")
				}
				if ev.name != "user-alarms" {
					continue
				}
				var body struct {
					Rev int64 `json:"rev"`
				}
				if err := json.Unmarshal([]byte(ev.data), &body); err != nil {
					t.Fatal(err)
				}
				if body.Rev == rev {
					return true
				}
			default:
				return false
			}
		}
	})
}

func TestUserAlarmAcceptedDispatchPublishesDisarmRevision(t *testing.T) {
	for _, status := range []string{"queued", "delivered"} {
		t.Run(status, func(t *testing.T) {
			f, s := alarmFixture(t)
			f.d.SetAlarmDisarmer(s.store.Disarm)
			alarm, _, rev, err := s.Add("livesession", "done")
			if err != nil {
				t.Fatal(err)
			}
			var events <-chan sseEvent
			if status == "delivered" {
				events = openSSE(t, f.base+"/s/livesession/events")
				waitAlarmRevision(t, events, rev)
			}
			result, err := f.d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "livesession", AlarmID: alarm.ID})
			if err != nil || result.Status != status || !result.AlarmDisarmed {
				t.Fatalf("dispatch %+v, %v", result, err)
			}
			if status == "queued" && result.DeliveredTo != 0 {
				t.Fatalf("queued receivers %d", result.DeliveredTo)
			}
			alarms, after := s.store.List("livesession")
			if len(alarms) != 0 || after != rev+1 {
				t.Fatalf("disarm alarms=%v rev=%d, want %d", alarms, after, rev+1)
			}
			if events == nil {
				events = openSSE(t, f.base+"/s/livesession/events")
			}
			waitAlarmRevision(t, events, after)
		})
	}
}
