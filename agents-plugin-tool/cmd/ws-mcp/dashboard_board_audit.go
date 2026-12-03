package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type boardAuditAdapter struct {
	boards *mcp.WhiteboardStores
	agents *wsagent.Runner
	pool   *wsagent.EphemeralPool
}

func (a boardAuditAdapter) Snapshot(reg wsdashboard.Registration, topic string) ([]byte, string, error) {
	return a.boards.AuditSnapshot(reg.Project, reg.ReplyID, topic)
}
func (a boardAuditAdapter) Details(reg wsdashboard.Registration, topic string, reqs []wswhiteboard.AuditDetailRequest) ([]byte, error) {
	payload, _, err := a.boards.AuditDetails(reg.Project, reg.ReplyID, topic, reqs)
	return payload, err
}
func (a boardAuditAdapter) Run(ctx context.Context, reg wsdashboard.Registration, prompt, system string, schema json.RawMessage) (string, error) {
	return a.agents.RunWhiteboardAudit(ctx, a.pool, reg.Project, reg.ReplyID, reg.Harness, prompt, system, schema)
}
func (a boardAuditAdapter) Notify(reg wsdashboard.Registration, text string) error {
	if reg.Hosted || reg.Agent {
		return a.agents.DeliverWhiteboardAudit(reg.ReplyID, text)
	}
	// Same system mailbox queue and wake as SupervisorAlertPoster; propagate
	// errors so the UI never claims that an undelivered proposal was mailed.
	if err := (wsmailbox.Paths{}).Store().PostSystem(reg.ReplyID, wsmailbox.SystemLabel, text, time.Now()); err != nil {
		return err
	}
	wswake.Mailbox.Wake()
	return nil
}
