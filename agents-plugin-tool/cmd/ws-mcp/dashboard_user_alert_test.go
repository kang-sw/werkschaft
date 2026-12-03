package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type userAlertAdapterSink struct {
	alert wsdashboard.UserAlert
	err   error
}

func (s *userAlertAdapterSink) Channel() string { return "adapter-test" }
func (s *userAlertAdapterSink) Deliver(_ context.Context, alert wsdashboard.UserAlert) (wsdashboard.AlertDelivery, error) {
	s.alert = alert
	return wsdashboard.AlertDelivery{Status: "delivered", DeliveredTo: 2}, s.err
}

func TestProxyCallUserDaemonAdapter(t *testing.T) {
	h := &proxyHost{}
	request := mcp.UserAlertRequest{ReplyID: "lead", Title: "Ready", Message: "Review complete", Urgency: "alarm", Topic: "topic-1", AlarmID: "alarm-1"}
	if _, err := h.CallUser(context.Background(), request); err == nil || !strings.Contains(err.Error(), "start Werkschaft") {
		t.Fatalf("unbound daemon: %v", err)
	}
	d := &wsdashboard.Daemon{}
	sink := &userAlertAdapterSink{}
	d.UserAlertRouter().Register(sink)
	h.live.Store(d)
	result, err := h.CallUser(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.AlertID == "" || result.Status != "delivered" || result.DeliveredTo != 2 || result.AlarmDisarmed {
		t.Fatalf("result: %+v", result)
	}
	alert := sink.alert
	if alert.ReplyID != request.ReplyID || alert.Title != request.Title || alert.Message != request.Message || alert.Urgency != request.Urgency || alert.Topic != request.Topic || alert.AlarmID != request.AlarmID || alert.AlertID != result.AlertID || alert.CreatedAt == "" {
		t.Fatalf("alert: %+v", alert)
	}
	// Selecting only the failing test sink proves adapter errors reach callers.
	d.UserAlertRouter().SetPolicy(userAlertAdapterPolicy{sink})
	sink.err = errors.New("channel unavailable")
	if _, err = h.CallUser(context.Background(), request); err == nil || !strings.Contains(err.Error(), "channel unavailable") {
		t.Fatalf("dispatch error: %v", err)
	}
}

type userAlertAdapterPolicy struct{ sink wsdashboard.UserAlertSink }

func (p userAlertAdapterPolicy) Select(_ wsdashboard.UserAlert, _ []wsdashboard.UserAlertSink) []wsdashboard.UserAlertSink {
	return []wsdashboard.UserAlertSink{p.sink}
}
