package wsmeeting

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRealAlarmWatcherGetsFirstTurnDuringContinuousMeeting(t *testing.T) {
	clock := newClock()
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.db"), wsalarm.WithClock(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	alarm, _, _, err := store.Add("lead", "decision reached", wsalarm.ActivityFingerprint{RingTailName: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	var watcher *wsalarm.Watcher
	tail := "decision reached"
	busy := false
	alarmDeliveries, stageCalls := 0, 0
	var messages []string
	watcher = wsalarm.NewWatcher(wsalarm.WatcherOptions{
		Store: store, AfterFunc: clock.After,
		ReadRingTail: func(string, int) ([]wslive.RingRecord, bool) {
			return []wslive.RingRecord{{Name: tail}}, true
		},
		RunStage1: func(context.Context, string, string, string, string, string, json.RawMessage) (string, error) {
			stageCalls++
			return fmt.Sprintf(`{"suspected":[{"alarm_id":"%s","urgency":"normal","reason":"reached","evidence":"decision"}]}`, alarm.ID), nil
		},
		DeliverCheck: func(id string, _ uint64, text string) error {
			if busy {
				return fmt.Errorf("lead busy")
			}
			requireContains(t, text, "<ws:alarm-check>", alarm.ID)
			alarmDeliveries++
			busy = true
			watcher.OnLeadBusy(id)
			return nil
		},
	})
	t.Cleanup(watcher.Close)
	hub := NewHub(Options{
		Now: clock.Now, AfterFunc: clock.After, AlarmPending: store.EvalPending,
		Deliver: func(id, text string) error {
			if busy {
				return ErrLeadBusy
			}
			busy = true
			watcher.OnLeadBusy(id)
			messages = append(messages, text)
			return nil
		},
	})
	t.Cleanup(hub.Close)
	composeIdle := func(alarmOnly bool) {
		watcher.OnLeadIdle("lead", wsalarm.IdleSnapshot{AlarmCheckOnly: alarmOnly, ActivityGen: 1})
		hub.OnLeadIdle("lead")
	}
	hub.Begin("lead", "continuous")
	watcher.OnLeadTurnSettled("lead", wsalarm.TurnSnapshot{})
	composeIdle(false)
	if !store.EvalPending("lead") {
		t.Fatal("watcher did not set pending before meeting hook")
	}
	before := store.Ops()
	for i := 0; i < 5; i++ {
		start := float64(i * 4)
		hub.Append("continuous", []Segment{{"speaker_1", start, start + 1, fmt.Sprintf("chunk-%d", i)}}, start+3.5, true)
		if i < 4 {
			clock.advance(2 * time.Second)
		}
	}
	if stageCalls != 1 || alarmDeliveries != 1 || len(messages) != 0 {
		t.Fatal("alarm starved or meeting took alarm turn", stageCalls, alarmDeliveries, len(messages))
	}
	// The check wins the idle lead; the meeting's recheck observes busy and
	// retains every batch until the verification turn settles.
	busy = false
	watcher.OnLeadTurnSettled("lead", wsalarm.TurnSnapshot{AlarmCheckOnly: true, TurnReply: "confirmed"})
	composeIdle(true)
	hub.End("continuous", "stop")
	clock.advance(0)
	if len(messages) != 1 {
		t.Fatal("queued meeting did not resume", len(messages))
	}
	for i := 0; i < 5; i++ {
		requireContains(t, messages[0], fmt.Sprintf("chunk-%d", i))
	}
	requireContains(t, messages[0], `<ws:meeting-transcript-end meeting="continuous"`)
	if len(hub.meetings) != 0 || store.Ops() != before {
		t.Fatal("lost record lifetime or alarm store write")
	}
	// A meeting settles as normal activity; the composed hook sees it and can
	// evaluate the next alarm without a special DaemonInternal exemption.
	busy = false
	tail = "meeting board updated"
	watcher.OnLeadTurnSettled("lead", wsalarm.TurnSnapshot{TurnReply: "notes updated"})
	composeIdle(false)
	if !store.EvalPending("lead") {
		t.Fatal("meeting activity hidden from watcher")
	}
}

func TestRealAlarmPendingClearAndFailedCheckBound(t *testing.T) {
	for _, failCheck := range []bool{false, true} {
		t.Run(fmt.Sprint(failCheck), func(t *testing.T) {
			clock := newClock()
			store, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.db"), wsalarm.WithClock(clock.Now))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			alarm, _, _, err := store.Add("lead", "ready", wsalarm.ActivityFingerprint{RingTailName: "initial"})
			if err != nil {
				t.Fatal(err)
			}
			checks, delivered := 0, 0
			watcher := wsalarm.NewWatcher(wsalarm.WatcherOptions{
				Store: store, AfterFunc: clock.After,
				ReadRingTail: func(string, int) ([]wslive.RingRecord, bool) { return []wslive.RingRecord{{Name: "updated"}}, true },
				RunStage1: func(context.Context, string, string, string, string, string, json.RawMessage) (string, error) {
					if failCheck {
						return fmt.Sprintf(`{"suspected":[{"alarm_id":"%s","urgency":"normal","reason":"reached","evidence":"decision"}]}`, alarm.ID), nil
					}
					return `{"suspected":[]}`, nil
				},
				DeliverCheck: func(string, uint64, string) error { checks++; return fmt.Errorf("busy check") },
			})
			t.Cleanup(watcher.Close)
			hub := NewHub(Options{Now: clock.Now, AfterFunc: clock.After, AlarmPending: store.EvalPending, Deliver: func(string, string) error { delivered++; return nil }})
			t.Cleanup(hub.Close)
			watcher.OnLeadTurnSettled("lead", wsalarm.TurnSnapshot{})
			watcher.OnLeadIdle("lead", wsalarm.IdleSnapshot{})
			hub.Begin("lead", "held")
			hub.Append("held", []Segment{{"speaker_1", 0, 1, "held text"}}, 4, true)
			hub.OnLeadIdle("lead")
			clock.advance(0)
			if delivered != 0 {
				t.Fatal("pending delivery not held")
			}
			clock.advance(8 * time.Second)
			if !failCheck {
				clock.advance(AlarmRecheck)
				if store.EvalPending("lead") || delivered != 1 {
					t.Fatal("did not deliver within recheck", delivered)
				}
			} else {
				if checks != 1 || !store.EvalPending("lead") || delivered != 0 {
					t.Fatal("failed check did not preserve pending")
				}
				clock.advance(AlarmHoldLimit - 8*time.Second)
				if delivered != 1 {
					t.Fatal("persistent pending starved meeting", delivered)
				}
			}
		})
	}
}

// Mirrored budgets are intentional: production wsmeeting must stay independent
// of wsalarm. Pin the shared default here so changes cannot silently break yield.
func TestAlarmBudgetMatchesWatcherDefault(t *testing.T) {
	if AlarmDebounce != wsalarm.DefaultDebounceDelay || AlarmHoldLimit != 73*time.Second || !strings.Contains(modeInstruction, "whiteboard topics") {
		t.Fatal("alarm budget or mode drift")
	}
}
