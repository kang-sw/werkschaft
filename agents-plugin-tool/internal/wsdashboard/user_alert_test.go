package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"

	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type alertSinkStub struct {
	channel string
	count   int
	err     error
	alerts  []UserAlert
}

func (s *alertSinkStub) Channel() string { return s.channel }
func (s *alertSinkStub) Deliver(_ context.Context, a UserAlert) (AlertDelivery, error) {
	s.alerts = append(s.alerts, a)
	status := "queued"
	if s.count > 0 {
		status = "delivered"
	}
	return AlertDelivery{Channel: s.channel, Status: status, DeliveredTo: s.count}, s.err
}

type alertPolicyFunc func(UserAlert, []UserAlertSink) []UserAlertSink

func (f alertPolicyFunc) Select(a UserAlert, sinks []UserAlertSink) []UserAlertSink {
	return f(a, sinks)
}

func TestUserAlertRouterFanOutPolicyAndIdentity(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.FixedZone("test", 3600))
	router := NewUserAlertRouter(func() time.Time { return now })
	local := &alertSinkStub{channel: "local-dashboard"}
	chat := &alertSinkStub{channel: "chat", count: 2}
	email := &alertSinkStub{channel: "email", count: 1}
	for _, sink := range []UserAlertSink{local, chat, email} {
		router.Register(sink)
	}
	result, err := router.Dispatch(context.Background(), UserAlert{ReplyID: "lead", Message: "Ready"})
	if err != nil || result.Status != "delivered" || result.DeliveredTo != 3 || len(result.Channels) != 3 || result.AlertID == "" || result.Urgency != "normal" {
		t.Fatalf("fan out = %+v, %v", result, err)
	}
	for _, sink := range []*alertSinkStub{local, chat, email} {
		if a := sink.alerts[0]; a.AlertID != result.AlertID || a.CreatedAt != "2026-12-03T11:00:00Z" {
			t.Fatalf("%s envelope = %+v", sink.channel, a)
		}
	}
	router.SetPolicy(alertPolicyFunc(func(a UserAlert, sinks []UserAlertSink) []UserAlertSink {
		if a.Urgency != "alarm" || len(sinks) != 3 {
			t.Fatalf("policy inputs = %+v, %d", a, len(sinks))
		}
		// Policies run outside the registry lock.
		router.Register(&alertSinkStub{channel: "later"})
		return sinks[:1]
	}))
	result, err = router.Dispatch(context.Background(), UserAlert{AlertID: "kept", CreatedAt: "kept-time", Urgency: "alarm"})
	if err != nil || result.Status != "queued" || result.DeliveredTo != 0 || len(result.Channels) != 1 || result.AlertID != "kept" {
		t.Fatalf("selected queued = %+v, %v", result, err)
	}
	if local.alerts[1].CreatedAt != "kept-time" || len(chat.alerts) != 1 || len(email.alerts) != 1 {
		t.Fatal("selection or caller identity changed")
	}
	router.SetPolicy(nil)
	result, err = router.Dispatch(context.Background(), UserAlert{})
	if err != nil || result.AlertID == local.alerts[0].AlertID || len(result.Channels) != 4 {
		t.Fatalf("default policy reset / unique ID = %+v, %v", result, err)
	}
}

func TestUserAlertRouterFailureAggregation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sinks []UserAlertSink
		want  string
	}{
		{"none", nil, "no user alert channels"},
		{"all fail", []UserAlertSink{&alertSinkStub{channel: "chat", count: 9, err: errors.New("chat down")}, &alertSinkStub{channel: "email", err: errors.New("email down")}}, "all user alert channels failed"},
		{"accepted despite failure", []UserAlertSink{&alertSinkStub{channel: "local-dashboard"}, &alertSinkStub{channel: "email", err: errors.New("email down")}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewUserAlertRouter()
			for _, sink := range tc.sinks {
				r.Register(sink)
			}
			got, err := r.Dispatch(context.Background(), UserAlert{})
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || got.DeliveredTo != 0 {
					t.Fatalf("failure = %+v, %v", got, err)
				}
			} else if err != nil || got.Status != "queued" || got.Channels[1].Status != "failed" {
				t.Fatalf("partial success = %+v, %v", got, err)
			}
		})
	}
	r := NewUserAlertRouter()
	r.Register(&alertSinkStub{channel: "local-dashboard"})
	r.SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return nil }))
	if _, err := r.Dispatch(context.Background(), UserAlert{}); err == nil {
		t.Fatal("empty selection accepted")
	}
}

type userAlertClock struct {
	mu   sync.Mutex
	time time.Time
}

func (c *userAlertClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.time }
func (c *userAlertClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.time = c.time.Add(d)
}

func TestLocalDashboardSinkPendingCapTTLAndMemoryOnly(t *testing.T) {
	clock := &userAlertClock{time: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	sink := NewLocalDashboardSink(clock.now)
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := range 18 {
		got, err := sink.Deliver(context.Background(), UserAlert{AlertID: fmt.Sprint(i), CreatedAt: clock.now().Format(time.RFC3339)})
		if err != nil || got.Status != "queued" || got.DeliveredTo != 0 || got.Channel != "local-dashboard" {
			t.Fatalf("delivery = %+v, %v", got, err)
		}
		clock.advance(time.Minute)
	}
	pending := sink.Pending()
	if len(pending) != 16 || pending[0].AlertID != "2" || pending[15].AlertID != "17" {
		t.Fatalf("cap/order = %+v", pending)
	}
	pending[0].Message = "caller mutation"
	if sink.Pending()[0].Message != "" {
		t.Fatal("pending aliases internal buffer")
	}
	clock.advance(14 * time.Minute) // ID 2 expires exactly at 12:32.
	pending = sink.Pending()
	if len(pending) != 15 || pending[0].AlertID != "3" {
		t.Fatalf("TTL read prune = %+v", pending)
	}
	clock.advance(30 * time.Minute)
	_, _ = sink.Deliver(context.Background(), UserAlert{AlertID: "fresh"})
	if got := sink.Pending(); len(got) != 1 || got[0].AlertID != "fresh" {
		t.Fatalf("TTL write prune = %+v", got)
	}
	if !sink.Dismiss("fresh") || sink.Dismiss("fresh") || len(sink.Pending()) != 0 {
		t.Fatal("dismiss not idempotent")
	}
	if got := wsstate.FileIOCounters()["file_io_total"] - before; got != 0 {
		t.Fatalf("alert operations touched files: %d", got)
	}
	t.Log("18 queued deliveries, cap/TTL reads, expiry write and dismisses: file_io_total delta=0")
}

func TestLocalDashboardSinkLiveFanOutReplayAndUnsubscribe(t *testing.T) {
	s := NewLocalDashboardSink()
	_, _ = s.Deliver(context.Background(), UserAlert{AlertID: "pending"})
	seq, pending, wake, cancel := s.subscribe()
	_, _, _, cancel2 := s.subscribe()
	if len(pending) != 1 || pending[0].AlertID != "pending" {
		t.Fatalf("replay = %+v", pending)
	}
	got, err := s.Deliver(context.Background(), UserAlert{AlertID: "live"})
	if err != nil || got.Status != "delivered" || got.DeliveredTo != 2 {
		t.Fatalf("live count = %+v, %v", got, err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("publish did not wake subscriber")
	}
	seq, events, wake := s.since(seq)
	if len(events) != 1 || events[0].event != userAlertEvent || !strings.Contains(string(events[0].payload), `"alert_id":"live"`) {
		t.Fatalf("live events = %+v", events)
	}
	if !s.Dismiss("live") {
		t.Fatal("live alert not pending")
	}
	select {
	case <-wake:
	default:
		t.Fatal("dismiss did not wake subscriber")
	}
	_, events, _ = s.since(seq)
	if len(events) != 1 || events[0].event != userAlertDismissEvent || string(events[0].payload) != `{"alert_id":"live"}` {
		t.Fatalf("dismiss event = %+v", events)
	}
	cancel()
	cancel()
	got, _ = s.Deliver(context.Background(), UserAlert{AlertID: "one"})
	if got.DeliveredTo != 1 {
		t.Fatalf("after unsubscribe = %+v", got)
	}
	cancel2()
	got, _ = s.Deliver(context.Background(), UserAlert{AlertID: "none"})
	if got.DeliveredTo != 0 || got.Status != "queued" {
		t.Fatalf("after all streams left = %+v", got)
	}
	for range 100 {
		s.Dismiss("unknown")
	}
	if len(s.ring) != userAlertCapacity {
		t.Fatalf("live ring unbounded: %d", len(s.ring))
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := s.Deliver(ctx, UserAlert{AlertID: "cancelled"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled deliver = %v", err)
	}
}

func TestDaemonDispatchUserAlertTitleAndDisarmOrder(t *testing.T) {
	d := &Daemon{log: io.Discard, labels: map[string]string{"lead": "Named lead"}}
	d.index = NewIndex(IndexOptions{})
	d.index.sessions["indexed"] = &indexEntry{session: Session{Label: "Indexed lead"}}
	d.index.publishRowsForTest()
	for _, tc := range []struct{ reply, title, want string }{{"lead", "", "Named lead"}, {"indexed", "", "Indexed lead"}, {"fallback", "", "fallback"}, {"lead", "Custom", "Custom"}} {
		result, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: tc.reply, Title: tc.title})
		if err != nil || result.AlarmDisarmed {
			t.Fatalf("dispatch = %+v, %v", result, err)
		}
		pending := d.LocalAlertSink().Pending()
		if pending[len(pending)-1].Title != tc.want {
			t.Fatalf("title = %+v, want %s", pending, tc.want)
		}
	}
	calls := 0
	d.SetAlarmDisarmer(func(reply, alarm string) (bool, error) {
		calls++
		if reply != "lead" || alarm != "a1" || len(d.LocalAlertSink().Pending()) != 5 {
			t.Fatal("disarm ran before accepted delivery")
		}
		return true, nil
	})
	got, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: "a1"})
	if err != nil || got.Status != "queued" || !got.AlarmDisarmed || calls != 1 {
		t.Fatalf("queued disarm = %+v, %v, calls=%d", got, err, calls)
	}
	d.UserAlertRouter().SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return nil }))
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "lead", AlarmID: "a1"}); err == nil || calls != 1 {
		t.Fatal("failed dispatch disarmed alarm")
	}
	d.UserAlertRouter().SetPolicy(nil)
	d.SetAlarmDisarmer(func(string, string) (bool, error) { return false, errors.New("store unavailable") })
	_, _, _, cancel := d.LocalAlertSink().subscribe()
	defer cancel()
	got, err = d.DispatchUserAlert(context.Background(), UserAlert{AlarmID: "a1"})
	if err != nil || got.Status != "delivered" || got.AlarmDisarmed {
		t.Fatalf("accepted delivery after disarm failure = %+v, %v", got, err)
	}
}

func TestUserAlertDismissHTTPAuthAndIdempotency(t *testing.T) {
	d := &Daemon{dir: t.TempDir(), log: io.Discard}
	_, _ = d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "alert1"})
	h := d.Handler()
	for _, tc := range []struct {
		name, method, origin, path string
		cookie                     bool
		want                       int
	}{
		{"no cookie", "POST", "http://localhost", "/api/alerts/alert1/dismiss", false, 401},
		{"no origin", "POST", "", "/api/alerts/alert1/dismiss", true, 403},
		{"foreign origin", "POST", "http://evil.example", "/api/alerts/alert1/dismiss", true, 403},
		{"method", "GET", "http://localhost", "/api/alerts/alert1/dismiss", true, 405},
		{"empty ID", "POST", "http://localhost", "/api/alerts/ /dismiss", true, 400},
		{"dismiss", "POST", "http://localhost", "/api/alerts/alert1/dismiss", true, 200},
		{"dismiss again", "POST", "http://localhost", "/api/alerts/alert1/dismiss", true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://localhost"+strings.ReplaceAll(tc.path, " ", "%20"), nil)
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set("Origin", tc.origin)
			if tc.cookie {
				req.AddCookie(localhostTestCookie(t, d))
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if w.Code == 200 && strings.TrimSpace(w.Body.String()) != `{"alert_id":"alert1","ok":true}` {
				t.Fatalf("dismiss response = %s", w.Body)
			}
		})
	}
	for _, peer := range []string{"192.0.2.1:1234", "127.0.0.1:1234"} {
		req := httptest.NewRequest("POST", "http://localhost/api/alerts/alert1/dismiss", nil)
		req.RemoteAddr = peer
		if strings.HasPrefix(peer, "127.") {
			req.Host = "192.0.2.2"
		}
		req.Header.Set("Origin", "http://"+req.Host)
		w := httptest.NewRecorder()
		d.handleUserAlertDismiss(w, req)
		if w.Code != 404 {
			t.Fatalf("nonlocal status = %d", w.Code)
		}
	}
	if len(d.LocalAlertSink().Pending()) != 0 {
		t.Fatal("dismiss left pending alert")
	}
}

func TestInternalUserAlertHTTPAuthAndRAMOnly(t *testing.T) {
	d := &Daemon{dir: t.TempDir(), endpoint: Endpoint{Token: "secret"}, log: io.Discard}
	h := d.Handler()
	request := func(method, token, origin, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://localhost/internal/user-alert", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct {
		name, token, origin, body string
		want                      int
	}{
		{"no bearer", "", "", `{}`, 401}, {"wrong bearer", "bad", "", `{}`, 401},
		{"origin", "secret", "http://localhost", `{}`, 403}, {"bad JSON", "secret", "", `{`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := request("POST", tc.token, tc.origin, tc.body); w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	w := request("POST", "secret", "", `{"reply_id":"lead","message":"Ready","urgency":"alarm"}`)
	var got AlertDispatchResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Status != "queued" || got.Urgency != "alarm" || got.AlertID == "" || got.AlarmDisarmed || len(got.Channels) != 1 {
		t.Fatalf("machine dispatch = %d %s", w.Code, w.Body)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("internal dispatch file ops = %d", delta)
	}
	req := httptest.NewRequest("GET", "http://localhost/internal/user-alert", nil)
	w = httptest.NewRecorder()
	d.handleInternalUserAlert(w, req)
	if w.Code != 405 || accessExempt(req) {
		t.Fatalf("method = %d, exempt=%t", w.Code, accessExempt(req))
	}
	for _, peer := range []string{"192.0.2.1:1234", "127.0.0.1:1234"} {
		req := httptest.NewRequest("POST", "http://localhost/internal/user-alert", strings.NewReader(`{}`))
		req.RemoteAddr = peer
		req.Header.Set("Authorization", "Bearer secret")
		if strings.HasPrefix(peer, "127.") {
			req.Host = "evil.example"
		}
		w := httptest.NewRecorder()
		d.handleInternalUserAlert(w, req)
		if w.Code != 403 || accessExempt(req) {
			t.Fatalf("nonloopback machine dispatch = %d, exempt=%t", w.Code, accessExempt(req))
		}
	}
	d.UserAlertRouter().SetPolicy(alertPolicyFunc(func(UserAlert, []UserAlertSink) []UserAlertSink { return nil }))
	if w = request("POST", "secret", "", `{}`); w.Code != 502 {
		t.Fatalf("dispatch failure = %d %s", w.Code, w.Body)
	}
}

func alertSubscriberCount(s *LocalDashboardSink) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subs)
}

func nextUserAlertEvent(t *testing.T, events <-chan sseEvent, name string) sseEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("stream closed waiting for %s", name)
			}
			if ev.name == name {
				return ev
			}
		case <-timer.C:
			t.Fatalf("stream did not send %s", name)
		}
	}
}

func TestUserAlertsSSEAndWebSocketReplayLiveDismissAndClose(t *testing.T) {
	for _, protocol := range []string{"sse", "websocket"} {
		t.Run(protocol, func(t *testing.T) {
			f := startPageFixture(t)
			clock := &userAlertClock{time: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
			sink := f.d.LocalAlertSink()
			sink.mu.Lock()
			sink.now = clock.now
			sink.mu.Unlock()
			_, _ = f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "expired"})
			clock.advance(userAlertTTL)
			for _, id := range []string{"first", "second"} {
				_, _ = f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: id})
			}
			var events <-chan sseEvent
			var closeStream func()
			if protocol == "websocket" {
				live := openWS(t, f.base, "/rail/events", f.base, true)
				events = live.events
				closeStream = func() { _ = live.conn.Close() }
			} else {
				client := &http.Client{Transport: localhostTestHTTPTransport()}
				resp, err := client.Get(f.base + "/rail/events")
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				closeStream = func() { _ = resp.Body.Close() }
				ch := make(chan sseEvent, 64)
				go readEvents(t, bufio.NewReader(resp.Body), ch)
				events = ch
			}
			defer closeStream()
			for _, id := range []string{"first", "second"} {
				ev := nextUserAlertEvent(t, events, userAlertEvent)
				var a UserAlert
				if json.Unmarshal([]byte(ev.data), &a) != nil || a.AlertID != id {
					t.Fatalf("replay = %s, want %s", ev.data, id)
				}
			}
			got, err := f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "live"})
			if err != nil || got.Status != "delivered" || got.DeliveredTo != 1 {
				t.Fatalf("live dispatch = %+v, %v", got, err)
			}
			ev := nextUserAlertEvent(t, events, userAlertEvent)
			if !strings.Contains(ev.data, `"alert_id":"live"`) {
				t.Fatalf("live = %s", ev.data)
			}
			code, _, body := postJSON(t, f.base+"/api/alerts/live/dismiss", f.base, "")
			if code != 200 {
				t.Fatalf("dismiss HTTP = %d %s", code, body)
			}
			ev = nextUserAlertEvent(t, events, userAlertDismissEvent)
			if ev.data != `{"alert_id":"live"}` {
				t.Fatalf("dismiss event = %s", ev.data)
			}
			closeStream()
			wstestutil.Wait(t, "alert stream unsubscribed", func() (bool, string) { n := alertSubscriberCount(sink); return n == 0, fmt.Sprint(n) })
			got, err = f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "after-close"})
			if err != nil || got.Status != "queued" || got.DeliveredTo != 0 {
				t.Fatalf("closed stream count = %+v, %v", got, err)
			}
			// A reconnect gets only still-pending alerts, including the one
			// queued with no clients, and never the dismissed live banner.
			reconnected := openWS(t, f.base, "/rail/events", f.base, true)
			for _, id := range []string{"first", "second", "after-close"} {
				ev := nextUserAlertEvent(t, reconnected.events, userAlertEvent)
				var a UserAlert
				if json.Unmarshal([]byte(ev.data), &a) != nil || a.AlertID != id {
					t.Fatalf("reconnect replay = %s, want %s", ev.data, id)
				}
			}
		})
	}
}

func TestUserAlertStreamOwnership(t *testing.T) {
	f := startPageFixture(t)
	framed := openWS(t, f.base, "/s/livesession/events?frame=1", f.base, true)
	nextUserAlertEvent(t, framed.events, "execjobs") // initial render reached the event loop
	if n := alertSubscriberCount(f.d.LocalAlertSink()); n != 0 {
		t.Fatalf("framed stream subscribed: %d", n)
	}
	unframed := openWS(t, f.base, "/s/livesession/events", f.base, true)
	nextUserAlertEvent(t, unframed.events, "execjobs")
	if n := alertSubscriberCount(f.d.LocalAlertSink()); n != 1 {
		t.Fatalf("unframed subscription = %d", n)
	}
	got, err := f.d.DispatchUserAlert(context.Background(), UserAlert{AlertID: "owner"})
	if err != nil || got.DeliveredTo != 1 {
		t.Fatalf("ownership = %+v, %v", got, err)
	}
	ev := nextUserAlertEvent(t, unframed.events, userAlertEvent)
	var a UserAlert
	_ = json.Unmarshal([]byte(ev.data), &a)
	if a.AlertID != "owner" {
		t.Fatalf("owner event = %s", ev.data)
	}
}

func TestUserAlertCachedAddressDispatchAndReplay(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing-worktree")
	workspace := filepath.Join(t.TempDir(), "missing-repo")
	d := &Daemon{log: io.Discard, labels: map[string]string{"cached": "Current label"}}
	d.index = NewIndex(IndexOptions{})
	// None of these callbacks may run on dispatch, even on a cache miss.
	d.index.opts.ClosedAt = func(string) string { t.Fatal("lifecycle callback on alert path"); return "" }
	d.index.sessions["cached"] = &indexEntry{session: Session{
		Registration: Registration{ReplyID: "cached", Project: root, GitCommonDir: filepath.Join(workspace, ".git"), Harness: "codex", Branch: "registered"},
		Label:        "Old label",
	}}
	d.index.publishRowsForTest()
	d.git = newGitWatcher(func(string) GitBadge { t.Fatal("Git read on alert path"); return GitBadge{} }, nil, nil)
	d.git.roots[gitKey(root)] = &gitRoot{badge: &GitBadge{State: gitOK, Repo: wslive.Repo{Branch: "cached-branch"}}}
	if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: "cached", AlertID: "enriched"}); err != nil {
		t.Fatal(err)
	}
	want := d.LocalAlertSink().Pending()[0]
	if want.Workspace != filepath.Base(workspace) || want.Worktree != filepath.Base(root) || want.Branch != "cached-branch" || want.Harness != "codex" || want.SessionLabel != "Current label" || want.Title != "Current label" {
		t.Fatalf("cached address = %+v", want)
	}
	// Live event bytes and reconnect replay retain the same enriched envelope.
	_, events, _ := d.LocalAlertSink().since(0)
	var live UserAlert
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if err := json.Unmarshal(events[0].payload, &live); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(live, want) {
		t.Fatalf("live = %+v, want %+v", live, want)
	}
	_, replay, _, release := d.LocalAlertSink().subscribe()
	defer release()
	if len(replay) != 1 || !reflect.DeepEqual(replay[0], want) {
		t.Fatalf("replay = %+v", replay)
	}
	supplied := UserAlert{ReplyID: "cached", AlertID: "caller", Title: "Title", Workspace: "workspace", Worktree: "worktree", Branch: "branch", Harness: "harness", SessionLabel: "label"}
	if _, err := d.DispatchUserAlert(context.Background(), supplied); err != nil {
		t.Fatal(err)
	}
	got := d.LocalAlertSink().Pending()[1]
	supplied.CreatedAt, supplied.Urgency = got.CreatedAt, got.Urgency
	if got != supplied {
		t.Fatalf("caller fields changed: %+v, want %+v", got, supplied)
	}
	if len(d.git.roots) != 1 {
		t.Fatalf("alert created watcher roots: %d", len(d.git.roots))
	}
}

func TestUserAlertAddressCacheMissAndOptionalJSON(t *testing.T) {
	d := &Daemon{log: io.Discard}
	d.index = NewIndex(IndexOptions{})
	d.git = newGitWatcher(func(string) GitBadge { t.Fatal("Git read on cache miss"); return GitBadge{} }, nil, nil)
	for _, id := range []string{"unknown", ""} {
		if _, err := d.DispatchUserAlert(context.Background(), UserAlert{ReplyID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range d.LocalAlertSink().Pending() {
		if a.Title != a.ReplyID {
			t.Fatalf("fallback = %+v", a)
		}
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"workspace", "worktree", "branch", "session_label", "harness"} {
			if _, exists := fields[key]; exists {
				t.Fatalf("empty optional field %s in %s", key, raw)
			}
		}
	}
	if len(d.git.roots) != 0 {
		t.Fatal("cache miss started Git watcher")
	}
	// Registration evidence remains useful without a live badge or label cache.
	d.index.sessions["registered"] = &indexEntry{session: Session{Registration: Registration{Project: "cached-project", Branch: "registered-branch", Harness: "claude"}, Label: "Indexed label"}}
	d.index.publishRowsForTest()
	got := d.enrichUserAlert(UserAlert{ReplyID: "registered"})
	if got.Workspace != "cached-project" || got.Worktree != "" || got.Branch != "registered-branch" || got.SessionLabel != "Indexed label" {
		t.Fatalf("registration fallback = %+v", got)
	}
}

func TestUserAlertAddressFolderNames(t *testing.T) {
	for _, tc := range []struct{ name, project, common, workspace, worktree string }{
		{"root", "/projects/repo", "/projects/repo/.git", "repo", ""},
		{"linked", "/worktrees/topic", "/projects/repo/.git", "repo", "topic"},
		{"same folder name", "/worktrees/repo", "/projects/repo/.git", "repo", ""},
		{"no git evidence", "/projects/repo", "", "repo", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{index: NewIndex(IndexOptions{})}
			d.index.sessions["session"] = &indexEntry{session: Session{Registration: Registration{
				Project: filepath.FromSlash(tc.project), GitCommonDir: filepath.FromSlash(tc.common),
			}}}
			d.index.publishRowsForTest()
			got := d.enrichUserAlert(UserAlert{ReplyID: "session"})
			if got.Workspace != tc.workspace || got.Worktree != tc.worktree {
				t.Fatalf("address = %+v, want workspace %q worktree %q", got, tc.workspace, tc.worktree)
			}
		})
	}
}
