package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeeting"
)

type meetingHookTimer struct {
	at      time.Time
	f       func()
	stopped bool
}
type meetingHookClock struct {
	now    time.Time
	timers []*meetingHookTimer
}

func (c *meetingHookClock) after(d time.Duration, f func()) func() {
	t := &meetingHookTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() { t.stopped = true }
}
func (c *meetingHookClock) advance(d time.Duration) {
	end := c.now.Add(d)
	for {
		var next *meetingHookTimer
		for _, t := range c.timers {
			if !t.stopped && !t.at.After(end) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = end
			return
		}
		next.stopped = true
		c.now = next.at
		next.f()
	}
}

func TestMeetingComposedAlarmFairnessWithRealWatcher(t *testing.T) {
	c := &meetingHookClock{now: time.Unix(1000, 0)}
	// Repeated simulated rejected checks must become eligible again; the
	// production rejection duration is independent of scheduling fairness.
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), wsalarm.StoreName), wsalarm.WithClock(func() time.Time { return c.now }), wsalarm.WithRejectionCooldown(time.Nanosecond))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	tail := "initial"
	alarm, _, _, err := store.Add("lead", "work finished", wsalarm.ActivityFingerprint{RingTailName: tail})
	if err != nil {
		t.Fatal(err)
	}
	stage1, checks := 0, 0
	busy := false
	var watcher *wsalarm.Watcher
	watcher = wsalarm.NewWatcher(wsalarm.WatcherOptions{
		Store: store, AfterFunc: c.after,
		ReadRingTail: func(string, int) ([]wslive.RingRecord, bool) { return []wslive.RingRecord{{Name: tail}}, true },
		RunStage1: func(context.Context, string, string, string, string, string, json.RawMessage) (string, error) {
			stage1++
			return fmt.Sprintf(`{"suspected":[{"alarm_id":%q,"urgency":"alarm","reason":"ready","evidence":"reply"}]}`, alarm.ID), nil
		},
		DeliverCheck: func(string, uint64, string) error { checks++; busy = true; watcher.OnLeadBusy("lead"); return nil },
	})
	t.Cleanup(watcher.Close)
	host := &userAlarmsHost{}
	host.alarms.Store(&userAlarms{store: store, watcher: watcher})
	var delivered []string
	hub := wsmeeting.NewHub(wsmeeting.Options{Now: func() time.Time { return c.now }, AfterFunc: c.after, AlarmPending: host.meetingAlarmPending, Deliver: func(id, text string) error {
		if busy {
			return wsmeeting.ErrLeadBusy
		}
		busy = true
		watcher.OnLeadBusy(id)
		delivered = append(delivered, text)
		return nil
	}})
	t.Cleanup(hub.Close)
	idle := composeMeetingIdle(host.onLeadIdle, hub.OnLeadIdle)
	hub.Begin("lead", "meeting")
	for i := 0; i < 3; i++ {
		start := float64(i * 10)
		hub.Append("meeting", []wsmeeting.Segment{{Speaker: "speaker_1", Start: start, End: start + 2, Text: fmt.Sprintf("unique-batch-%d", i)}}, start+5, true)
		// Ordinary meeting turns change the ring and follow normal settle.
		tail = fmt.Sprintf("reply-%d", i)
		host.onLeadTurnSettled("lead", wsagent.LeadTurnSnapshot{})
		if !store.EvalPending("lead") {
			t.Fatal("ordinary settle did not schedule alarm")
		}
		busy = false
		idle("lead", wsagent.LeadIdleSnapshot{ActivityGen: uint64(i + 1)})
		c.advance(0)
		if len(delivered) != i {
			t.Fatal("meeting bypassed pending alarm")
		}
		c.advance(wsalarm.DefaultDebounceDelay)
		if checks != i+1 || stage1 != i+1 {
			t.Fatalf("alarm starved: checks=%d stage1=%d", checks, stage1)
		}
		// An alarm verification turn wins first. Its idle lets the queued
		// meeting proceed, without claiming alarm-only provenance for it.
		host.onLeadTurnSettled("lead", wsagent.LeadTurnSnapshot{AlarmCheckOnly: true})
		busy = false
		idle("lead", wsagent.LeadIdleSnapshot{AlarmCheckOnly: true})
		c.advance(wsmeeting.DeliveryInterval)
		if len(delivered) != i+1 {
			t.Fatal("meeting batch lost after alarm")
		}
	}
	all := strings.Join(delivered, "\n")
	for i := 0; i < 3; i++ {
		if strings.Count(all, fmt.Sprintf("unique-batch-%d", i)) != 1 {
			t.Fatalf("batch lost or duplicated: %s", all)
		}
	}
}

func TestMeetingComposedHooksRunAlarmsFirst(t *testing.T) {
	var calls []string
	snapshot := wsagent.LeadIdleSnapshot{ActivityGen: 42}
	composeMeetingIdle(func(id string, s wsagent.LeadIdleSnapshot) {
		if id != "lead" || !reflect.DeepEqual(s, snapshot) {
			t.Fatal("idle snapshot lost")
		}
		calls = append(calls, "alarm-idle")
	}, func(id string) { calls = append(calls, "meeting-idle:"+id) })("lead", snapshot)
	composeMeetingClosed(func(string) { calls = append(calls, "alarm-close") }, func(id string) { calls = append(calls, "meeting-close:"+id) })("lead")
	if !reflect.DeepEqual(calls, []string{"alarm-idle", "meeting-idle:lead", "alarm-close", "meeting-close:lead"}) {
		t.Fatal(calls)
	}
	// Runner construction without either late-bound subsystem remains valid.
	var alarms *userAlarmsHost
	var meetings *meetingHost
	composeMeetingIdle(alarms.onLeadIdle, meetings.onLeadIdle)("lead", snapshot)
	composeMeetingClosed(alarms.onLeadClosed, meetings.onLeadClosed)("lead")
	if alarms.meetingAlarmPending("lead") || (&userAlarmsHost{}).meetingAlarmPending("lead") {
		t.Fatal("unbound alarm pending")
	}
}

func TestMeetingDeliveryErrorMapping(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct{ in, want error }{{nil, nil}, {wsagent.ErrMeetingLeadBusy, wsmeeting.ErrLeadBusy}, {fmt.Errorf("wrapped: %w", wsagent.ErrMeetingLeadGone), wsmeeting.ErrTargetGone}, {other, other}} {
		got := meetingDelivery(func(id, text string) error {
			if id != "lead" || text != "text" {
				t.Fatal("delivery payload changed")
			}
			return tc.in
		})("lead", "text")
		if got != tc.want {
			t.Fatalf("mapping %v => %v want %v", tc.in, got, tc.want)
		}
	}
}
