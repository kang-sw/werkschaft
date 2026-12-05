package main

import (
	"errors"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeeting"
)

// Runner hooks exist before StartDaemon publishes the daemon.
type meetingHost struct {
	live atomic.Pointer[wsdashboard.Daemon]
}

func (h *meetingHost) onLeadIdle(replyID string) {
	if h != nil {
		if d := h.live.Load(); d != nil {
			d.MeetingLeadIdle(replyID)
		}
	}
}
func (h *meetingHost) onLeadClosed(replyID string) {
	if h != nil {
		if d := h.live.Load(); d != nil {
			d.MeetingLeadClosed(replyID)
		}
	}
}

func composeMeetingIdle(alarm func(string, wsagent.LeadIdleSnapshot), meeting func(string)) func(string, wsagent.LeadIdleSnapshot) {
	return func(id string, s wsagent.LeadIdleSnapshot) { alarm(id, s); meeting(id) }
}
func composeMeetingClosed(alarm, meeting func(string)) func(string) {
	return func(id string) { alarm(id); meeting(id) }
}

func meetingDelivery(deliver func(string, string) error) func(string, string) error {
	return func(id, text string) error {
		err := deliver(id, text)
		switch {
		case errors.Is(err, wsagent.ErrMeetingLeadGone):
			return wsmeeting.ErrTargetGone
		case errors.Is(err, wsagent.ErrMeetingLeadBusy):
			return wsmeeting.ErrLeadBusy
		default:
			return err
		}
	}
}

func (h *userAlarmsHost) meetingAlarmPending(replyID string) bool {
	if h != nil {
		if a := h.alarms.Load(); a != nil {
			return a.store.EvalPending(replyID)
		}
	}
	return false
}
