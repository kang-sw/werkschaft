package main

import (
	"context"
	"encoding/json"
	"io"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
)

func newAlarmWatcher(alarms *userAlarms, agents *wsagent.Runner, boards *mcp.WhiteboardStores, pool wsagent.SupervisorPool, host *proxyHost, logw io.Writer) *wsalarm.Watcher {
	return wsalarm.NewWatcher(wsalarm.WatcherOptions{
		Store: alarms.store,
		OnPurged: func(replyID string, purged []wsalarm.Alarm) {
			alarms.recordCancelled(replyID, wsalerthistory.ReasonSessionClosed, purged)
		},
		BoardVersion: boards.AuditVersion,
		BoardSnapshot: func(root, replyID string) ([]byte, error) {
			payload, _, err := boards.AuditSnapshotNoActivity(root, replyID, "")
			return payload, err
		},
		ActiveChildren: func(replyID string) []wsalarm.ChildSummary {
			children := agents.ActiveChildrenSummary(replyID)
			out := make([]wsalarm.ChildSummary, len(children))
			for i, c := range children {
				out[i] = wsalarm.ChildSummary{ReplyID: c.ReplyID, Label: c.Label, State: c.State}
			}
			return out
		},
		HostedExecCount: func(replyID string) int {
			if host != nil {
				if jobs := host.exec.Load(); jobs != nil {
					return jobs.RunningOwners()[replyID]
				}
			}
			return 0
		},
		RunStage1: func(ctx context.Context, root, replyID, harness, prompt, system string, schema json.RawMessage) (string, error) {
			return agents.RunAlarmWatcher(ctx, pool, root, replyID, harness, prompt, system, schema)
		},
		DeliverCheck: agents.DeliverAlarmCheck,
		Log:          logw,
	})
}

func (h *userAlarmsHost) watcher() *wsalarm.Watcher {
	if h != nil {
		if a := h.alarms.Load(); a != nil {
			return a.watcher
		}
	}
	return nil
}
func (h *userAlarmsHost) onLeadBusy(replyID string) {
	if w := h.watcher(); w != nil {
		w.OnLeadBusy(replyID)
	}
}
func (h *userAlarmsHost) onLeadTurnSettled(replyID string, s wsagent.LeadTurnSnapshot) {
	if w := h.watcher(); w != nil {
		w.OnLeadTurnSettled(replyID, wsalarm.TurnSnapshot{
			AlarmCheckOnly: s.AlarmCheckOnly, DaemonInternal: s.DaemonInternal, TurnReply: s.TurnReply, RingDir: s.RingDir, Root: s.Root,
		})
	}
}
func (h *userAlarmsHost) onLeadIdle(replyID string, s wsagent.LeadIdleSnapshot) {
	if w := h.watcher(); w != nil {
		w.OnLeadIdle(replyID, wsalarm.IdleSnapshot{
			AlarmCheckOnly: s.AlarmCheckOnly, DaemonInternal: s.DaemonInternal, TurnReply: s.TurnReply, RingDir: s.RingDir, Root: s.Root, Harness: s.Harness, ActivityGen: s.ActivityGen,
		})
	}
}
func (h *userAlarmsHost) onLeadClosed(replyID string) {
	if w := h.watcher(); w != nil {
		w.OnLeadClosed(replyID)
	}
}
func (h *userAlarmsHost) closeWatcher() {
	if w := h.watcher(); w != nil {
		w.Close()
	}
}
