package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertAlarmSchemaV1(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsalarm.StoreName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("active alarm user_version = %d, want 1", version)
	}
}

func assertCancelledHistory(t *testing.T, h *wsalerthistory.Store, reason string, alarms ...wsalarm.Alarm) {
	t.Helper()
	snapshot := h.Snapshot()
	if len(snapshot.Entries) != len(alarms) || snapshot.TotalUnread != 0 || snapshot.AlarmUnread != 0 {
		t.Fatalf("cancelled history = %+v, want %d read rows", snapshot, len(alarms))
	}
	want := make(map[string]wsalarm.Alarm)
	for _, a := range alarms {
		want[a.ID] = a
	}
	for _, e := range snapshot.Entries {
		a, ok := want[e.AlarmID]
		if !ok || e.Kind != wsalerthistory.KindAlarmCancelled || e.Reason != reason || e.Condition != a.Condition || e.ReplyID != a.ReplyID || e.ReadAt == "" {
			t.Fatalf("cancelled entry = %+v, want %+v reason %s", e, a, reason)
		}
		delete(want, e.AlarmID)
	}
	if len(want) != 0 {
		t.Fatalf("missing cancellations: %+v", want)
	}
}

func TestUserAlarmHistoryUserCancelAndCancelAll(t *testing.T) {
	f := newAlarmE2E(t)
	h := f.host.history.Load()
	a := f.arm("single condition")
	f.decode(f.http("DELETE", "/s/"+f.id+"/alarms/"+a.ID, "", true), nil, 200)
	assertCancelledHistory(t, h, wsalerthistory.ReasonUser, a)
	// Repeated/unknown cancellation must not add a second row.
	if found, _, _, err := f.alarms.Cancel(f.id, a.ID); found || err != nil {
		t.Fatalf("repeat cancel = %v %v", found, err)
	}
	b, c := f.arm("batch first"), f.arm("batch second")
	f.decode(f.http("DELETE", "/s/"+f.id+"/alarms", "", true), nil, 200)
	assertCancelledHistory(t, h, wsalerthistory.ReasonUser, a, b, c)
	assertAlarmSchemaV1(t, f.dir)
}

func TestUserAlarmHistoryLeadCloseAndDisarm(t *testing.T) {
	f := newAlarmE2E(t)
	h := f.host.history.Load()
	disarmed := f.arm("plain disarm")
	if found, err := f.alarms.Disarm(f.id, disarmed.ID); !found || err != nil {
		t.Fatalf("disarm = %v %v", found, err)
	}
	if len(h.Snapshot().Entries) != 0 {
		t.Fatal("Disarm recorded a cancellation")
	}
	a, b := f.arm("close first"), f.arm("close second")
	record := f.alarms.cancelled
	f.alarms.cancelled = func(id, reason string, alarms []wsalarm.Alarm) {
		if f.alarms.store.HasActive(id) {
			t.Error("history recorded before session purge")
		}
		record(id, reason, alarms)
	}
	if _, err := f.runner.CloseConversation(f.id); err != nil {
		t.Fatal(err)
	}
	f.alarms.watcher.Close()
	assertCancelledHistory(t, h, wsalerthistory.ReasonSessionClosed, a, b)
	assertAlarmSchemaV1(t, f.dir)
}

func TestUserAlarmHistoryFiredThenLeadClose(t *testing.T) {
	f := newAlarmE2E(t)
	a := f.arm("fire condition")
	result, err := f.daemon.DispatchUserAlert(context.Background(), wsdashboard.UserAlert{
		ReplyID: f.id, AlarmID: a.ID, Title: "Done", Message: "Verified", Urgency: "alarm",
	})
	if err != nil || !result.AlarmDisarmed {
		t.Fatalf("dispatch = %+v %v", result, err)
	}
	if _, err := f.runner.CloseConversation(f.id); err != nil {
		t.Fatal(err)
	}
	f.alarms.watcher.Close()
	entries := f.host.history.Load().Snapshot().Entries
	if len(entries) != 1 || entries[0].Kind != wsalerthistory.KindAlarmFired || entries[0].AlarmID != a.ID || entries[0].Condition != a.Condition || entries[0].AlertID != result.AlertID {
		t.Fatalf("fired history = %+v", entries)
	}
	assertAlarmSchemaV1(t, f.dir)
}

func TestUserAlarmHistoryStartupReconcileAndShutdown(t *testing.T) {
	f := newAlarmE2E(t)
	dir := t.TempDir()
	seed, err := wsalarm.Open(filepath.Join(dir, wsalarm.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	a, _, _, err := seed.Add("missing-lead", "orphan condition", wsalarm.ActivityFingerprint{})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	host := &userAlarmsHost{}
	t.Cleanup(func() { host.close(io.Discard) })
	// Exercise the production open/bind order: reconciliation happens inside
	// openUserAlarms, before this helper publishes the alarm service.
	host.open(dir, f.daemon, f.runner, f.boards, f.pool, nil, io.Discard)
	u, h := host.alarms.Load(), host.history.Load()
	if u == nil || h == nil || u.store.HasActive(a.ReplyID) {
		t.Fatal("startup failed to bind stores or purge orphan")
	}
	assertCancelledHistory(t, h, wsalerthistory.ReasonSessionClosed, a)
	b, _, _, err := u.Add(f.id, "shutdown condition")
	if err != nil {
		t.Fatal(err)
	}
	host.onLeadClosed(f.id)
	host.close(io.Discard) // must join OnPurged before closing history
	reopened, err := wsalerthistory.Open(filepath.Join(dir, wsalerthistory.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertCancelledHistory(t, reopened, wsalerthistory.ReasonSessionClosed, a, b)
	assertAlarmSchemaV1(t, dir)
}

func TestUserAlarmHistoryForgottenWithoutWatcher(t *testing.T) {
	f := newAlarmE2E(t)
	dir := t.TempDir()
	runner := &userAlarmRunnerFake{open: map[string]bool{"lead": true}}
	done := make(chan struct{})
	var u *userAlarms
	record := func(id, reason string, alarms []wsalarm.Alarm) {
		if u.store.HasActive(id) {
			t.Error("fallback history recorded before purge")
		}
		f.daemon.RecordAlarmsCancelled(id, reason, alarms)
		close(done)
	}
	var err error
	u, err = openUserAlarms(dir, runner, nil, nil, record, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	a, _, _, err := u.Add("lead", "forgotten condition")
	if err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	runner.open["lead"] = false
	runner.mu.Unlock()
	u.sessionForgotten("lead")
	wstestutil.WaitSignal(t, "fallback purge history committed", done)
	assertCancelledHistory(t, f.host.history.Load(), wsalerthistory.ReasonSessionClosed, a)
	assertAlarmSchemaV1(t, dir)
}

// The removal set is captured under the store mutex, so there is no separate
// snapshot window left to coordinate. Hold dispatch between disarm and fire
// recording to exercise cancellation-first history ordering deterministically.
func TestUserAlarmHistoryCleanupWhileFireRecordingPending(t *testing.T) {
	for _, cleanup := range []string{"cancel_all", "lead_close", "reconcile"} {
		t.Run(cleanup, func(t *testing.T) {
			f := newAlarmE2E(t)
			a, b := f.arm("fired condition"), f.arm("cancelled condition")
			disarmed, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			f.daemon.SetAlarmDisarmer(func(id, alarmID string) (bool, error) {
				found, err := f.alarms.Disarm(id, alarmID)
				close(disarmed)
				<-release
				return found, err
			})
			var result wsdashboard.AlertDispatchResult
			var dispatchErr error
			go func() {
				defer close(done)
				result, dispatchErr = f.daemon.DispatchUserAlert(context.Background(), wsdashboard.UserAlert{
					ReplyID: f.id, AlarmID: a.ID, Title: "Done", Message: "Verified", Urgency: "alarm",
				})
			}()
			t.Cleanup(func() {
				once.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "dispatch joined", done)
			})
			wstestutil.WaitSignal(t, "dispatch disarmed before recording", disarmed)
			reason := wsalerthistory.ReasonSessionClosed
			switch cleanup {
			case "cancel_all":
				reason = wsalerthistory.ReasonUser
				if n, _, err := f.alarms.CancelAll(f.id); n != 1 || err != nil {
					t.Fatalf("cancel all = %d %v", n, err)
				}
			case "lead_close":
				if _, err := f.runner.CloseConversation(f.id); err != nil {
					t.Fatal(err)
				}
				f.alarms.watcher.Close()
			case "reconcile":
				f.alarms.runner = &userAlarmRunnerFake{open: map[string]bool{}}
				if n, err := f.alarms.reconcile(); n != 1 || err != nil {
					t.Fatalf("reconcile = %d %v", n, err)
				}
			}
			h := f.host.history.Load()
			assertCancelledHistory(t, h, reason, b)
			once.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "fire recorded after cleanup", done)
			if dispatchErr != nil || !result.AlarmDisarmed {
				t.Fatalf("dispatch = %+v %v", result, dispatchErr)
			}
			entries := h.Snapshot().Entries
			if len(entries) != 2 {
				t.Fatalf("terminal history = %+v", entries)
			}
			want := map[string]string{a.ID: wsalerthistory.KindAlarmFired, b.ID: wsalerthistory.KindAlarmCancelled}
			for _, entry := range entries {
				if entry.Kind != want[entry.AlarmID] {
					t.Fatalf("unexpected terminal entry %+v", entry)
				}
				delete(want, entry.AlarmID)
			}
			if len(want) != 0 {
				t.Fatalf("missing terminal entries %+v", want)
			}
			assertAlarmSchemaV1(t, f.dir)
		})
	}
}

func TestUserAlarmHistoryStartupBindingRevisions(t *testing.T) {
	for _, failAlarms := range []bool{false, true} {
		t.Run(fmt.Sprint("alarms-fail=", failAlarms), func(t *testing.T) {
			f := newAlarmE2E(t)
			revision := func() uint64 {
				var payload struct {
					Rev uint64 `json:"rev"`
				}
				f.decode(f.http(http.MethodGet, "/api/alerts/history", "", true), &payload, http.StatusOK)
				return payload.Rev
			}
			before := revision()
			dir := t.TempDir()
			if failAlarms {
				if err := os.Mkdir(filepath.Join(dir, wsalarm.StoreName), 0700); err != nil {
					t.Fatal(err)
				}
			}
			host := &userAlarmsHost{}
			t.Cleanup(func() { host.close(io.Discard) })
			host.open(dir, f.daemon, f.runner, f.boards, f.pool, nil, io.Discard)
			if host.history.Load() == nil {
				t.Fatal("history should bind independently of alarms")
			}
			want := before + 3 // history binding, alarm binding, completed reconciliation
			if failAlarms {
				want = before + 1
				if host.alarms.Load() != nil {
					t.Fatal("expected alarm open failure")
				}
			} else if host.alarms.Load() == nil {
				t.Fatal("alarms did not bind")
			}
			if after := revision(); after != want {
				t.Fatalf("startup revision=%d want %d", after, want)
			}
		})
	}
}
