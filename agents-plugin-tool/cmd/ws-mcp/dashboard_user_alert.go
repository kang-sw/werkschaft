package main

import (
	"context"
	"fmt"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CallUser uses the daemon's channel router for an authenticated MCP lead.
func (h *proxyHost) CallUser(ctx context.Context, req mcp.UserAlertRequest) (mcp.UserAlertResult, error) {
	d := h.live.Load()
	if d == nil {
		return mcp.UserAlertResult{}, fmt.Errorf("user alerts require the dashboard daemon; start Werkschaft or reconnect after daemon startup")
	}
	var command *wsalerthistory.Command
	if req.Command != nil {
		command = &wsalerthistory.Command{Label: req.Command.Label, Line: req.Command.Line, Cwd: req.Command.Cwd, Description: req.Command.Description}
	}
	result, err := d.DispatchUserAlert(ctx, wsdashboard.UserAlert{
		Command: command,
		ReplyID: req.ReplyID, Title: req.Title, Message: req.Message,
		Urgency: req.Urgency, Topic: req.Topic, AlarmID: req.AlarmID,
	})
	return mcp.UserAlertResult{
		AlertID: result.AlertID, Status: result.Status, DeliveredTo: result.DeliveredTo,
		AlarmDisarmed: result.AlarmDisarmed,
	}, err
}
