package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func (h *userAlarmsHost) open(dir string, daemon *wsdashboard.Daemon, agents *wsagent.Runner, boards *mcp.WhiteboardStores, pool wsagent.SupervisorPool, host *proxyHost, logw io.Writer) {
	// Reconciliation can remove orphaned alarms during open, so history must
	// already be available before the alarm store starts.
	if history, err := wsalerthistory.Open(filepath.Join(dir, wsalerthistory.StoreName), wsalerthistory.WithOnChange(daemon.AlertHistoryChanged)); err != nil {
		fmt.Fprintf(logw, "dashboard: alert history unavailable: %v\n", err)
	} else {
		h.history.Store(history)
		daemon.SetAlertHistory(history)
	}
	alarms, err := openUserAlarms(dir, alarmTargets{agents}, boards, daemon.UserAlarmsChanged, daemon.RecordAlarmsCancelled, logw)
	if err != nil {
		fmt.Fprintf(logw, "dashboard: alarms unavailable: %v\n", err)
		return
	}
	alarms.watcher = newAlarmWatcher(alarms, agents, boards, pool, host, logw)
	h.alarms.Store(alarms)
	daemon.SetUserAlarms(alarms)
	daemon.SetAlarmDisarmer(alarms.Disarm)
	// A forgotten notice during open had no bound store to clean up yet.
	defer daemon.AlertHistoryChanged()
	if _, err := alarms.reconcile(); err != nil {
		fmt.Fprintf(logw, "dashboard: alarm reconciliation: %v\n", err)
	}
}
