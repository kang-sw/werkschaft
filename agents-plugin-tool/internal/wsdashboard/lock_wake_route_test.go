package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsredact"
)

type wakeLockService struct{ p *wslockview.Projector }

func (s wakeLockService) LockProjection() *wslockview.Projector                     { return s.p }
func (s wakeLockService) RemoteFence(context.Context, string, string, string) error { return nil }
func (s wakeLockService) RemoteSnapshot(context.Context, string, string) (json.RawMessage, error) {
	return nil, nil
}

func TestLockWakeAuthAndProjection(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := &Daemon{endpoint: Endpoint{Token: "secret"}}
	d.SetLockService(wakeLockService{p})
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "exec_test", Owner: "lead", Lane: "heavy", Profile: "build"})
	body := func(id, lane string, remote bool) string {
		value := map[string]any{"domain": id, "lane": lane, "event": "syncing"}
		if remote {
			value["profile"] = "build"
			value["remote"] = map[string]any{"state": "syncing", "position": 0}
		}
		b, _ := json.Marshal(value)
		return string(b)
	}
	for _, tc := range []struct {
		name, token, addr, body string
		want                    int
	}{
		{"bearer absent", "", "127.0.0.1:12", body(domain, "heavy", true), 401},
		{"bearer wrong", "bad", "127.0.0.1:12", body(domain, "heavy", true), 401},
		{"remote peer", "secret", "192.0.2.7:12", body(domain, "heavy", true), 401},
		{"uuid", "secret", "127.0.0.1:12", body("bad", "heavy", true), 400},
		{"lane", "secret", "127.0.0.1:12", body(domain, "../bad", true), 400},
		{"bounded", "secret", "127.0.0.1:12", body(domain, "heavy", true) + strings.Repeat(" ", 1<<20), 400},
		{"older body", "secret", "127.0.0.1:12", body(uuid.NewString(), "heavy", false), 204},
		{"remote wake", "secret", "127.0.0.1:12", body(domain, "heavy", true), 204},
		{"new outcome body", "secret", "127.0.0.1:12", fmt.Sprintf(`{"domain":%q,"lane":"heavy","event":"syncing","profile":"build","remote":{"state":"syncing","position":0},"outcome":"timeout","exit_code":124,"signal":"terminated","enqueued_at":100,"started_at":200,"finished_at":300,"timeout_sec":1,"command":"build","cwd":"tree","sync_dirs":["src"],"fetch_paths":["out"],"fetch_status":{"state":"partial","fetched":[],"missing":["out"]},"future_field":true}`, domain), 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, strings.NewReader(tc.body))
			req.RemoteAddr = tc.addr
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			out := httptest.NewRecorder()
			d.Handler().ServeHTTP(out, req)
			if out.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", out.Code, tc.want, out.Body.String())
			}
		})
	}
	if state, _ := p.Status("heavy", domain); state != "syncing" {
		t.Fatal(state)
	}
	exempt := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockWakePath, nil)
	exempt.RemoteAddr = "127.0.0.1:12"
	if !accessExempt(exempt) {
		t.Fatal("machine route not exempt")
	}
	exempt.RemoteAddr = "192.0.2.7:12"
	exempt.Header.Set("Authorization", "Bearer secret")
	refused := httptest.NewRecorder()
	d.handleLockWake(refused, exempt)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("remote handler=%d", refused.Code)
	}
	_, err = d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: LockWakePath})
	if control, ok := IsDaemonControlError(err); !ok || control.Code != "forbidden_path" {
		t.Fatalf("self curl=%v", err)
	}
}

func TestLockWakeWave2aFieldsProjectionAndHistory(t *testing.T) {
	d, p, h, _ := lockHistoryFixture(t)
	activeID := uuid.NewString()
	p.Track(activeID, execjob.LockMeta{ExecID: "exec_active", Owner: "lead", Lane: "multi", Profile: "build"})
	activeBody := fmt.Sprintf(`{"domain":%q,"lane":"multi","profile":"build","event":"running","capacity":3,"slot":1,"slots":[1],"exclusive":false,"priority":"user","job_breakaway":true,"notice":"qos notice","remote":{"state":"running","holder":{"pid":51},"capacity":3,"slot":1,"slots":[1],"priority":"user","job_breakaway":true}}`, activeID)
	if w := releaseLockWake(t, d, activeBody); w.Code != 204 {
		t.Fatalf("active wake=%d %s", w.Code, w.Body.String())
	}
	state, err := p.State()
	if err != nil || len(state.Remote) != 1 || len(state.Remote[0].Attempts) != 1 {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	a := state.Remote[0].Attempts[0]
	if a.Capacity != 3 || a.Slot != 1 || len(a.Slots) != 1 || a.Slots[0] != 1 || a.Priority != "user" || !a.JobBreakaway || a.Notice != "qos notice" {
		t.Fatalf("remote attempt=%+v", a)
	}
	doneID := uuid.NewString()
	doneBody := fmt.Sprintf(`{"domain":%q,"lane":"multi","event":"released","outcome":"pass","exit_code":0,"capacity":3,"slot":0,"slots":[0,1,2],"exclusive":true,"priority":"user","job_breakaway":true,"command":"go test ./..."}`, doneID)
	if w := releaseLockWake(t, d, doneBody); w.Code != 204 {
		t.Fatalf("terminal wake=%d %s", w.Code, w.Body.String())
	}
	entries := h.Snapshot().Entries
	if len(entries) != 1 {
		t.Fatalf("entries=%+v", entries)
	}
	e := entries[0]
	if e.AttemptID != doneID || e.Capacity != 3 || e.SlotIndex == nil || *e.SlotIndex != 0 || len(e.Slots) != 3 || !e.Exclusive || e.Priority != "user" || !e.JobBreakaway {
		t.Fatalf("history entry=%+v", e)
	}
}

// lockWakeLiveHost is an agent host that only names its live credentials.
type lockWakeLiveHost struct {
	stubAgentHost
	live *wsredact.LiveTokens
}

func (h lockWakeLiveHost) LiveTokens() *wsredact.LiveTokens { return h.live }

// TestLiveTokenLockWakeCommand: the command a lock controller posts is masked
// before the projection, the drawer and the history take it, also where the
// drawer's short label cuts it.
func TestLiveTokenLockWakeCommand(t *testing.T) {
	digestOf := func(seed string) string {
		sum := sha256.Sum256([]byte("synthetic lock wake " + seed))
		return hex.EncodeToString(sum[:])
	}
	token, digest := digestOf("token"), digestOf("digest")
	command := "go run ./send -note " + strings.Repeat("n", 40) + " " + token + " " + digest
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("known=%t", known), func(t *testing.T) {
			d, p, h, _ := lockHistoryFixture(t)
			want := command // Without a live value nothing changes.
			if known {
				d.agents = lockWakeLiveHost{live: wsredact.NewLiveTokens([]string{token}, nil, nil)}
				want = strings.ReplaceAll(command, token, "***")
			}
			send := func(id, event string) {
				t.Helper()
				body := map[string]any{"domain": id, "lane": "multi", "profile": "build", "event": event, "command": command, "started_at": 200}
				if event == "running" {
					body["remote"] = map[string]any{"state": "running", "holder": map[string]any{"pid": 51}}
				}
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				if w := releaseLockWake(t, d, string(raw)); w.Code != http.StatusNoContent {
					t.Fatalf("%s wake = %d %s", event, w.Code, w.Body.String())
				}
			}
			view := func() (locksView, string) {
				t.Helper()
				w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
				var v locksView
				if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				return v, w.Body.String()
			}
			check := func(what, got, want string) {
				t.Helper()
				if got != want {
					t.Errorf("%s = %q, want %q", what, got, want)
				}
			}
			id := uuid.NewString()
			p.Track(id, execjob.LockMeta{ExecID: "exec_live", Owner: "lead", Lane: "multi", Profile: "build"})
			send(id, "running")
			state, err := p.State()
			if err != nil || len(state.Remote) != 1 || len(state.Remote[0].Attempts) != 1 {
				t.Fatalf("state = %+v, %v", state, err)
			}
			check("projected command", state.Remote[0].Attempts[0].Details.Command, want)
			active, body := view()
			if len(active.Active) != 1 {
				t.Fatalf("active = %+v", active.Active)
			}
			check("active command", active.Active[0].Command, want)
			check("active label", active.Active[0].ShortLabel, lockShortLabel(want))
			if known && strings.Contains(body, token[:16]) {
				t.Errorf("the drawer shows the value: %s", body)
			}

			send(id, "released")
			entries := h.Snapshot().Entries
			if len(entries) != 1 {
				t.Fatalf("history = %+v", entries)
			}
			check("recorded command", entries[0].Command, want)
			past, body := view()
			if len(past.History) != 1 {
				t.Fatalf("shown history = %+v", past.History)
			}
			check("history command", past.History[0].Command, want)
			check("history label", past.History[0].ShortLabel, want[:min(len(want), 160)]) // The history's own cut.
			if known && strings.Contains(body, token[:16]) {
				t.Errorf("the history shows the value: %s", body)
			}
		})
	}
}

func TestLockWakeLaneFallbackProjectionAndHistory(t *testing.T) {
	for _, profile := range []string{"", "build"} {
		t.Run("profile="+profile, func(t *testing.T) {
			d, p, h, root := lockHistoryFixture(t)
			id := uuid.NewString()
			if profile == "" {
				holder, _ := publishDashboardHolder(t, root, "default")
				id = holder.Identity().Domain
			}
			p.Track(id, execjob.LockMeta{ExecID: "exec_fallback", Owner: "lead", Lane: "default", Profile: profile})
			send := func(event, requested string, fallback bool) int {
				raw, _ := json.Marshal(map[string]any{"domain": id, "lane": "default", "profile": profile, "event": event, "requested_lane": requested, "lane_fallback": fallback, "remote": map[string]any{"state": "running", "holder": map[string]any{"pid": 51}}})
				return releaseLockWake(t, d, string(raw)).Code
			}
			if code := send("running", "../bad", true); code != 400 {
				t.Fatal(code)
			}
			if code := send("running", "heavy", true); code != 204 {
				t.Fatal(code)
			}
			w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
			var view locksView
			if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, a := range view.Active {
				if a.AttemptID != id {
					continue
				}
				found = true
				if a.Lane != "default" || !(a.Slot == "default" || strings.HasPrefix(a.Slot, "default#")) || a.RequestedLane != "heavy" || !a.LaneFallback {
					t.Fatalf("item=%+v", a)
				}
			}
			if !found {
				t.Fatalf("missing fallback: %s", w.Body.String())
			}
			if strings.Contains(w.Body.String(), `"lane":"heavy"`) {
				t.Fatal(w.Body.String())
			}
			if code := send("released", "heavy", true); code != 204 {
				t.Fatal(code)
			}
			e := h.Snapshot().Entries[0]
			if e.Lane != "default" || e.RequestedLane != "heavy" || !e.LaneFallback {
				t.Fatal(e)
			}
			state, err := p.State()
			if err != nil {
				t.Fatal(err)
			}
			hist := d.locksView(state, nil).History
			if len(hist) != 1 || hist[0].RequestedLane != "heavy" || !hist[0].LaneFallback || hist[0].Lane != "default" {
				t.Fatal(hist)
			}
		})
	}
}

func TestLockWakeLaneFallbackLenientMetadata(t *testing.T) {
	for _, tc := range []struct {
		requested string
		fallback  bool
		want      string
	}{{"heavy", false, ""}, {"", true, ""}} {
		d, _, h, _ := lockHistoryFixture(t)
		raw, _ := json.Marshal(map[string]any{"domain": uuid.NewString(), "lane": "default", "event": "released", "requested_lane": tc.requested, "lane_fallback": tc.fallback})
		if w := releaseLockWake(t, d, string(raw)); w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
		e := h.Snapshot().Entries[0]
		if e.RequestedLane != tc.want || e.LaneFallback != tc.fallback {
			t.Fatal(e)
		}
	}
}

// Exercise the two independent terminal writers through their production sinks.
// Hosted's spawn clock must never become an acquisition clock for a waiter.
func TestLockWakeCancelledTiming(t *testing.T) {
	for _, tc := range []struct {
		name, hostedOutcome, wakeOutcome  string
		partial                           bool
		capacity                          int
		hosted, wake, acquired, exclusive bool
	}{
		{name: "hosted only", hosted: true, hostedOutcome: "cancelled"},
		{name: "wake only", wake: true},
		{name: "both cancelled", hosted: true, wake: true, hostedOutcome: "cancelled"},
		{name: "holder fail queued cancellation", hosted: true, wake: true, hostedOutcome: "fail"},
		{name: "acquired slot zero", hosted: true, wake: true, acquired: true, hostedOutcome: "cancelled"},
		{name: "exclusive waiter", hosted: true, wake: true, exclusive: true, hostedOutcome: "cancelled"},
		{name: "wake fail", wake: true, wakeOutcome: "fail"},
		{name: "both fail", hosted: true, wake: true, hostedOutcome: "fail", wakeOutcome: "fail"},
		{name: "acquired fail", hosted: true, wake: true, acquired: true, hostedOutcome: "fail", wakeOutcome: "fail"},
		{name: "wake fail exclusive", wake: true, wakeOutcome: "fail", exclusive: true},
		{name: "both fail exclusive", hosted: true, wake: true, hostedOutcome: "fail", wakeOutcome: "fail", exclusive: true},
		{name: "acquired fail exclusive", hosted: true, wake: true, acquired: true, hostedOutcome: "fail", wakeOutcome: "fail", exclusive: true},
		{name: "partial release capacity one", wake: true, partial: true, capacity: 1, wakeOutcome: "fail"},
	} {
		wakeOutcome := tc.wakeOutcome
		if wakeOutcome == "" {
			wakeOutcome = "cancelled"
		}
		capacity := tc.capacity
		if capacity == 0 {
			capacity = 3
		}
		orders := []string{"hosted first"}
		if tc.hosted && tc.wake {
			orders = append(orders, "wake first")
		}
		for _, order := range orders {
			for _, reopen := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/reopen=%t", tc.name, order, reopen), func(t *testing.T) {
					d, p, h, root := lockHistoryFixture(t)
					id := uuid.NewString()
					// Recent injected clocks avoid history retention pruning.
					finish := time.Now().UnixMilli()
					enqueued, spawned, acquired := finish-3000, finish-3008, int64(0)
					event := "canceled"
					if tc.acquired || tc.partial {
						event = "released"
					}
					if tc.acquired {
						acquired = finish - 1000
					}
					hosted := func() {
						d.RecordLockFinished(execjob.LockFinish{
							Domain: id, Lane: "multi", ExecID: "exec_cancelled", Owner: "lead",
							Outcome: tc.hostedOutcome, StartedAt: time.UnixMilli(spawned),
							FinishedAt: time.UnixMilli(finish), Exclusive: tc.exclusive,
						})
					}
					wake := func() {
						raw, err := json.Marshal(LockWakeBody{
							Domain: id, Lane: "multi", Event: event, Outcome: wakeOutcome,
							EnqueuedAt: enqueued, StartedAt: acquired, FinishedAt: finish,
							Capacity: capacity, Slot: 0, Exclusive: tc.exclusive,
						})
						if err != nil {
							t.Fatal(err)
						}
						if w := releaseLockWake(t, d, string(raw)); w.Code != http.StatusNoContent {
							t.Fatalf("wake=%d %s", w.Code, w.Body.String())
						}
					}
					var writes []func()
					if tc.hosted {
						writes = append(writes, hosted)
					}
					if tc.wake {
						writes = append(writes, wake)
					}
					if order == "wake first" {
						writes[0], writes[1] = writes[1], writes[0]
					}
					for _, write := range writes {
						write()
						if reopen {
							if err := h.Close(); err != nil {
								t.Fatal(err)
							}
							var err error
							h, err = wslockhistory.Open(filepath.Join(root, wslockhistory.StoreName), wslockhistory.WithOnChange(d.LockHistoryChanged))
							if err != nil {
								t.Fatal(err)
							}
							t.Cleanup(func() { _ = h.Close() })
							d.SetLockHistory(h)
						}
					}
					rows := h.Snapshot().Entries
					if len(rows) != 1 {
						t.Fatalf("rows=%+v", rows)
					}
					e := rows[0]
					wantEnqueued := int64(0)
					if tc.wake {
						wantEnqueued = enqueued
					}
					wantOutcome := tc.hostedOutcome
					if tc.wake {
						wantOutcome = wakeOutcome
					}
					if e.StartedAt != acquired || e.EnqueuedAt != wantEnqueued || e.FinishedAt != finish || e.Outcome != wantOutcome {
						t.Errorf("terminal clocks/outcome=%+v", e)
					}
					state, err := p.State()
					if err != nil {
						t.Fatal(err)
					}
					history := d.locksView(state, nil).History
					if len(history) != 1 {
						t.Fatalf("history=%+v", history)
					}
					item := history[0]
					if item.StartedAt != acquired || item.EnqueuedAt != wantEnqueued || item.FinishedAt != finish || item.Exclusive != tc.exclusive || item.Outcome != wantOutcome {
						t.Errorf("projected clocks=%+v", item)
					}
					if tc.acquired {
						if e.SlotIndex == nil || *e.SlotIndex != 0 || item.SlotIndex == nil || *item.SlotIndex != 0 || item.Slot != "multi#0" || item.DurationMS != 1000 {
							t.Fatalf("lost acquisition: entry=%+v item=%+v", e, item)
						}
					} else if tc.partial {
						if e.SlotIndex == nil || *e.SlotIndex != 0 || len(e.Slots) != 0 || item.SlotIndex != nil || item.Slot != "multi" || len(item.Slots) != 1 || item.Slots[0] != 0 || item.DurationMS != 0 {
							t.Fatalf("lost partial release: entry=%+v item=%+v", e, item)
						}
					} else if e.SlotIndex != nil || len(e.Slots) != 0 || item.SlotIndex != nil || len(item.Slots) != 0 || item.Slot != "multi" || item.DurationMS != 0 {
						t.Fatalf("fabricated acquisition: entry=%+v item=%+v", e, item)
					}
				})
			}
		}
	}
}
