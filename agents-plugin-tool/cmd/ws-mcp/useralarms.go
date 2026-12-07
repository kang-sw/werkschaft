package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

type userAlarmRunner interface {
	TopLevelLeadTarget(id string) (root, ringDir string, ok bool)
	Exists(id string) bool
}

type alarmBoardVersions interface {
	AuditVersion(root, replyID string) string
}

// alarmTargets adapts existence to alarm ownership: closed and handed-off
// records cannot own alarms even while the runner retains their history.
type alarmTargets struct{ *wsagent.Runner }

func (r alarmTargets) Exists(id string) bool {
	_, _, ok := r.TopLevelLeadTarget(id)
	return ok
}

type userAlarms struct {
	watcher   *wsalarm.Watcher
	store     *wsalarm.Store
	runner    userAlarmRunner
	boards    alarmBoardVersions
	logw      io.Writer
	cancelled func(replyID, reason string, alarms []wsalarm.Alarm)
}

var _ wsdashboard.UserAlarmService = (*userAlarms)(nil)

func openUserAlarms(dir string, runner userAlarmRunner, boards alarmBoardVersions, changed func(string), cancelled func(string, string, []wsalarm.Alarm), logw io.Writer) (*userAlarms, error) {
	store, err := wsalarm.Open(filepath.Join(dir, wsalarm.StoreName), wsalarm.WithOnChange(changed))
	if err != nil {
		return nil, err
	}
	u := &userAlarms{store: store, runner: runner, boards: boards, logw: logw, cancelled: cancelled}
	if _, err := u.reconcile(); err != nil {
		_ = store.Close()
		return nil, err
	}
	return u, nil
}

func (u *userAlarms) fingerprint(root, ringDir, replyID string) wsalarm.ActivityFingerprint {
	var fp wsalarm.ActivityFingerprint
	if records, ok := wslive.ReadPinnedRingTail(ringDir, 1); ok && len(records) != 0 {
		fp.RingTailName = records[len(records)-1].Name
	}
	if u.boards != nil {
		fp.BoardVersion = u.boards.AuditVersion(root, replyID)
	}
	return fp
}

func (u *userAlarms) OpenHostedLead(replyID string) error {
	if _, _, ok := u.runner.TopLevelLeadTarget(replyID); !ok {
		return wsalarm.ErrNotHostedTopLevelLead
	}
	return nil
}

func (u *userAlarms) ListAll() []wsalarm.Alarm {
	alarms := []wsalarm.Alarm{}
	for _, id := range u.store.Sessions() {
		alarms = append(alarms, u.store.SnapshotForSession(id).Alarms...)
	}
	return alarms
}

func (u *userAlarms) List(replyID string) ([]wsalarm.Alarm, int64, error) {
	if err := u.OpenHostedLead(replyID); err != nil {
		return nil, 0, err
	}
	list, rev := u.store.List(replyID)
	return list, rev, nil
}

func (u *userAlarms) Add(replyID, condition string) (wsalarm.Alarm, []wsalarm.Alarm, int64, error) {
	root, ringDir, ok := u.runner.TopLevelLeadTarget(replyID)
	if !ok {
		return wsalarm.Alarm{}, nil, 0, wsalarm.ErrNotHostedTopLevelLead
	}
	return u.store.Add(replyID, condition, u.fingerprint(root, ringDir, replyID))
}

func (u *userAlarms) Cancel(replyID, alarmID string) (bool, []wsalarm.Alarm, int64, error) {
	if err := u.OpenHostedLead(replyID); err != nil {
		return false, nil, 0, err
	}
	snapshot := u.store.SnapshotForSession(replyID).Alarms
	found, list, rev, err := u.store.Cancel(replyID, alarmID)
	if found && err == nil {
		alarm := wsalarm.Alarm{ID: alarmID, ReplyID: replyID}
		for _, a := range snapshot {
			if a.ID == alarmID {
				alarm = a
				break
			}
		}
		u.recordCancelled(replyID, wsalerthistory.ReasonUser, []wsalarm.Alarm{alarm})
	}
	return found, list, rev, err
}

func (u *userAlarms) CancelAll(replyID string) (int, int64, error) {
	if err := u.OpenHostedLead(replyID); err != nil {
		return 0, 0, err
	}
	snapshot := u.store.SnapshotForSession(replyID).Alarms
	n, rev, err := u.store.CancelAll(replyID)
	if n > 0 && err == nil {
		u.recordCancelled(replyID, wsalerthistory.ReasonUser, snapshot)
	}
	return n, rev, err
}

func (u *userAlarms) Rev(replyID string) int64 { return u.store.Rev(replyID) }

func (u *userAlarms) Disarm(replyID, alarmID string) (bool, error) {
	return u.store.Disarm(replyID, alarmID)
}

func (u *userAlarms) recordCancelled(replyID, reason string, alarms []wsalarm.Alarm) {
	if u.cancelled != nil {
		u.cancelled(replyID, reason, alarms)
	}
}

func (u *userAlarms) reconcile() (int, error) {
	sessions := u.store.Sessions()
	if len(sessions) == 0 {
		return 0, nil
	}
	total := 0
	for _, id := range sessions {
		if u.runner.Exists(id) {
			continue
		}
		snapshot := u.store.SnapshotForSession(id).Alarms
		n, err := u.store.PurgeSession(id)
		total += n
		if err != nil {
			return total, err
		}
		if n > 0 {
			u.recordCancelled(id, wsalerthistory.ReasonSessionClosed, snapshot)
		}
	}
	return total, nil
}

func (u *userAlarms) sessionForgotten(replyID string) {
	if u.watcher == nil && !u.store.HasActive(replyID) {
		return
	}
	go func() {
		if !u.runner.Exists(replyID) {
			if u.watcher != nil {
				u.watcher.OnLeadClosed(replyID)
				return
			}
			snapshot := u.store.SnapshotForSession(replyID).Alarms
			n, err := u.store.PurgeSession(replyID)
			if err == nil && n > 0 {
				u.recordCancelled(replyID, wsalerthistory.ReasonSessionClosed, snapshot)
			}
			if err != nil && !errors.Is(err, wsalarm.ErrStoreClosed) && u.logw != nil {
				fmt.Fprintf(u.logw, "dashboard: alarm cleanup: %v\n", err)
			}
		}
	}()
}

func (u *userAlarms) Close() error {
	if u.watcher != nil {
		u.watcher.Close()
	}
	return u.store.Close()
}

// The index hook is installed before startup can open the store under the
// singleton lock. Reconciliation after binding covers notices from that gap.
type userAlarmsHost struct {
	alarms  atomic.Pointer[userAlarms]
	history atomic.Pointer[wsalerthistory.Store]
}

func (h *userAlarmsHost) sessionForgotten(replyID string) {
	if u := h.alarms.Load(); u != nil {
		u.sessionForgotten(replyID)
	}
}

func (h *userAlarmsHost) close(logw io.Writer) {
	if u := h.alarms.Load(); u != nil {
		if err := u.Close(); err != nil {
			fmt.Fprintf(logw, "dashboard: alarms close: %v\n", err)
		}
	}
	if history := h.history.Load(); history != nil {
		if err := history.Close(); err != nil {
			fmt.Fprintf(logw, "dashboard: alert history close: %v\n", err)
		}
	}
}
