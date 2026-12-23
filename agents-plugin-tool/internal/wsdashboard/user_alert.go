package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"path/filepath"
	"sync"
	"time"
)

// UserAlert is independent of the channels chosen to reach the user.
type UserAlert struct {
	Command      *wsalerthistory.Command `json:"command,omitempty"`
	OpenGen      uint64                  `json:"-"`
	WorktreeRoot string                  `json:"-"`
	// DispatchedDaemonEpoch and DispatchedCompactionCount are a command
	// alert's dispatch-time compaction window, set by prepareAlertCommand
	// only (never from a sender).
	DispatchedDaemonEpoch     string `json:"-"`
	DispatchedCompactionCount int    `json:"-"`
	AlertID                   string `json:"alert_id"`
	ReplyID                   string `json:"reply_id"`
	Title                     string `json:"title"`
	Message                   string `json:"message"`
	Urgency                   string `json:"urgency"`
	Topic                     string `json:"topic"`
	AlarmID                   string `json:"alarm_id"`
	CreatedAt                 string `json:"created_at"`
	Workspace                 string `json:"workspace,omitempty"`
	Worktree                  string `json:"worktree,omitempty"`
	Branch                    string `json:"branch,omitempty"`
	SessionLabel              string `json:"session_label,omitempty"`
	Harness                   string `json:"harness,omitempty"`
}

type AlertDelivery struct {
	Channel     string `json:"channel"`
	Status      string `json:"status"`
	DeliveredTo int    `json:"delivered_to"`
}

type AlertDispatchResult struct {
	AlertID       string          `json:"alert_id"`
	Status        string          `json:"status"`
	DeliveredTo   int             `json:"delivered_to"`
	Channels      []AlertDelivery `json:"channels"`
	Urgency       string          `json:"urgency"`
	AlarmDisarmed bool            `json:"alarm_disarmed"`
}

type UserAlertSink interface {
	Channel() string
	Deliver(ctx context.Context, alert UserAlert) (AlertDelivery, error)
}

type AlertRoutePolicy interface {
	Select(alert UserAlert, sinks []UserAlertSink) []UserAlertSink
}

type FanOutAlertPolicy struct{}

func (FanOutAlertPolicy) Select(_ UserAlert, sinks []UserAlertSink) []UserAlertSink {
	return sinks
}

// UserAlertRouter snapshots its registry before calling external policies and
// sinks, so a delivery can register another channel without holding its lock.
type UserAlertRouter struct {
	mu     sync.RWMutex
	sinks  []UserAlertSink
	policy AlertRoutePolicy
	now    func() time.Time
}

func NewUserAlertRouter(clock ...func() time.Time) *UserAlertRouter {
	now := time.Now
	if len(clock) > 0 && clock[0] != nil {
		now = clock[0]
	}
	return &UserAlertRouter{policy: FanOutAlertPolicy{}, now: now}
}

func (r *UserAlertRouter) Register(sink UserAlertSink) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sinks = append(r.sinks, sink)
}

func (r *UserAlertRouter) SetPolicy(policy AlertRoutePolicy) {
	if policy == nil {
		policy = FanOutAlertPolicy{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.policy = policy
}

func (r *UserAlertRouter) Dispatch(ctx context.Context, alert UserAlert) (AlertDispatchResult, error) {
	if alert.AlertID == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return AlertDispatchResult{}, fmt.Errorf("generate alert ID: %w", err)
		}
		alert.AlertID = hex.EncodeToString(id[:])
	}
	if alert.CreatedAt == "" {
		alert.CreatedAt = r.now().UTC().Format(time.RFC3339)
	}
	if alert.Urgency == "" {
		alert.Urgency = "normal"
	}
	r.mu.RLock()
	policy, sinks := r.policy, append([]UserAlertSink(nil), r.sinks...)
	r.mu.RUnlock()
	selected := policy.Select(alert, sinks)
	result := AlertDispatchResult{AlertID: alert.AlertID, Urgency: alert.Urgency, Channels: make([]AlertDelivery, 0, len(selected))}
	if len(selected) == 0 {
		return result, errors.New("no user alert channels selected")
	}
	var failures []error
	succeeded := false
	for _, sink := range selected {
		delivery, err := sink.Deliver(ctx, alert)
		delivery.Channel = sink.Channel()
		if err != nil {
			delivery.Status, delivery.DeliveredTo = "failed", 0
			failures = append(failures, fmt.Errorf("%s: %w", delivery.Channel, err))
		} else {
			succeeded = true
			result.DeliveredTo += delivery.DeliveredTo
		}
		result.Channels = append(result.Channels, delivery)
	}
	if !succeeded {
		return result, fmt.Errorf("all user alert channels failed: %w", errors.Join(failures...))
	}
	result.Status = "queued"
	if result.DeliveredTo > 0 {
		result.Status = "delivered"
	}
	return result, nil
}

const (
	userAlertEvent        = "user-alert"
	userAlertDismissEvent = "user-alert-dismiss"
	userAlertCapacity     = 16
	userAlertTTL          = 30 * time.Minute
)

type pendingUserAlert struct {
	alert   UserAlert
	expires time.Time
}

type userAlertEventRecord struct {
	seq     uint64
	event   string
	payload []byte
}

type userAlertSubscription struct{ active bool }

// LocalDashboardSink keeps alerts and its bounded live event ring entirely in
// RAM. Replay and subscription share a lock to avoid a connect-time gap.
type LocalDashboardSink struct {
	mu      sync.Mutex
	now     func() time.Time
	pending []pendingUserAlert // acceptance order, oldest first
	seq     uint64
	ring    []userAlertEventRecord
	wake    chan struct{}
	subs    map[*userAlertSubscription]struct{}
}

func NewLocalDashboardSink(clock ...func() time.Time) *LocalDashboardSink {
	now := time.Now
	if len(clock) > 0 && clock[0] != nil {
		now = clock[0]
	}
	return &LocalDashboardSink{now: now}
}

func (*LocalDashboardSink) Channel() string { return "local-dashboard" }

func (s *LocalDashboardSink) pruneLocked() {
	now := s.now()
	kept := s.pending[:0]
	for _, entry := range s.pending {
		if now.Before(entry.expires) {
			kept = append(kept, entry)
		}
	}
	clear(s.pending[len(kept):])
	s.pending = kept
}

func (s *LocalDashboardSink) publishLocked(event string, payload []byte) int {
	s.seq++
	s.ring = append(s.ring, userAlertEventRecord{seq: s.seq, event: event, payload: payload})
	if len(s.ring) > userAlertCapacity {
		copy(s.ring, s.ring[len(s.ring)-userAlertCapacity:])
		clear(s.ring[userAlertCapacity:])
		s.ring = s.ring[:userAlertCapacity]
	}
	if s.wake != nil {
		close(s.wake)
	}
	s.wake = make(chan struct{})
	return len(s.subs)
}

func (s *LocalDashboardSink) Deliver(ctx context.Context, alert UserAlert) (AlertDelivery, error) {
	if err := ctx.Err(); err != nil {
		return AlertDelivery{}, err
	}
	payload, err := json.Marshal(alert)
	if err != nil {
		return AlertDelivery{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.pending = append(s.pending, pendingUserAlert{alert: alert, expires: s.now().Add(userAlertTTL)})
	if len(s.pending) > userAlertCapacity {
		copy(s.pending, s.pending[len(s.pending)-userAlertCapacity:])
		clear(s.pending[userAlertCapacity:])
		s.pending = s.pending[:userAlertCapacity]
	}
	n := s.publishLocked(userAlertEvent, payload)
	status := "queued"
	if n > 0 {
		status = "delivered"
	}
	return AlertDelivery{Channel: s.Channel(), Status: status, DeliveredTo: n}, nil
}

func (s *LocalDashboardSink) pendingLocked() []UserAlert {
	s.pruneLocked()
	alerts := make([]UserAlert, len(s.pending))
	for i, entry := range s.pending {
		alerts[i] = entry.alert
	}
	return alerts
}

func (s *LocalDashboardSink) Pending() []UserAlert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingLocked()
}

func (s *LocalDashboardSink) Dismiss(alertID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	found := false
	kept := s.pending[:0]
	for _, entry := range s.pending {
		if entry.alert.AlertID == alertID {
			found = true
		} else {
			kept = append(kept, entry)
		}
	}
	clear(s.pending[len(kept):])
	s.pending = kept
	// A repeated dismiss still informs other tabs which may hold a stale banner.
	payload, _ := json.Marshal(map[string]string{"alert_id": alertID})
	s.publishLocked(userAlertDismissEvent, payload)
	return found
}

func (s *LocalDashboardSink) subscribe() (uint64, []UserAlert, <-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wake == nil {
		s.wake = make(chan struct{})
	}
	if s.subs == nil {
		s.subs = make(map[*userAlertSubscription]struct{})
	}
	sub := &userAlertSubscription{active: true}
	s.subs[sub] = struct{}{}
	return s.seq, s.pendingLocked(), s.wake, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, sub)
	}
}

func (s *LocalDashboardSink) since(after uint64) (uint64, []userAlertEventRecord, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []userAlertEventRecord
	for _, rec := range s.ring {
		if rec.seq > after {
			events = append(events, rec)
		}
	}
	return s.seq, events, s.wake
}

type AlarmDisarmer func(replyID, alarmID string) (bool, error)

func (d *Daemon) initUserAlerts() {
	d.userAlertsOnce.Do(func() {
		d.userAlerts = NewUserAlertRouter()
		d.localAlertSink = NewLocalDashboardSink()
		d.userAlerts.Register(d.localAlertSink)
	})
}

func (d *Daemon) UserAlertRouter() *UserAlertRouter {
	d.initUserAlerts()
	return d.userAlerts
}

func (d *Daemon) LocalAlertSink() *LocalDashboardSink {
	d.initUserAlerts()
	return d.localAlertSink
}

// DispatchUserAlert disarms a one-shot alarm only after a channel accepted the
// alert. A disarm failure must not turn accepted delivery into a retry.
func (d *Daemon) DispatchUserAlert(ctx context.Context, alert UserAlert) (AlertDispatchResult, error) {
	var err error
	alert, err = d.prepareAlertCommand(alert)
	if err != nil {
		return AlertDispatchResult{}, err
	}
	alert = d.enrichUserAlert(alert)
	result, err := d.UserAlertRouter().Dispatch(ctx, alert)
	if err != nil {
		return result, err
	}
	condition := ""
	if alert.AlarmID != "" && (result.Status == "delivered" || result.Status == "queued") {
		condition = d.alertAlarmCondition(alert.ReplyID, alert.AlarmID)
		if disarm := d.alarmDisarmer.Load(); disarm != nil {
			result.AlarmDisarmed, err = (*disarm)(alert.ReplyID, alert.AlarmID)
		}
		if err != nil {
			result.AlarmDisarmed = false
			fmt.Fprintf(d.log, "dashboard: disarm user alarm %s: %v\n", alert.AlarmID, err)
		}
	}
	d.recordDispatchedAlert(alert, result, condition)
	return result, nil
}

// SetAlarmDisarmer binds the one-shot removal callback safely during dispatch.
func (d *Daemon) SetAlarmDisarmer(fn AlarmDisarmer) {
	if fn == nil {
		d.alarmDisarmer.Store(nil)
		return
	}
	d.alarmDisarmer.Store(&fn)
}

// enrichUserAlert reads only existing cache entries. In particular it must not
// resolve a repository, refresh the index, or start a Git watcher on a miss.
func (d *Daemon) enrichUserAlert(alert UserAlert) UserAlert {
	var session Session
	if d.index != nil {
		// Session() applies lifecycle callbacks; this path needs cached evidence only.
		d.index.mu.Lock()
		if entry := d.index.sessions[alert.ReplyID]; entry != nil {
			session = entry.session
		}
		d.index.mu.Unlock()
	}
	if alert.SessionLabel == "" {
		d.labelMu.RLock()
		alert.SessionLabel = d.labels[alert.ReplyID]
		d.labelMu.RUnlock()
		if alert.SessionLabel == "" {
			alert.SessionLabel = session.Label
		}
	}
	if alert.Title == "" {
		alert.Title = alert.SessionLabel
		if alert.Title == "" {
			alert.Title = alert.ReplyID
		}
	}
	workspaceRoot := session.Project
	if filepath.Base(session.GitCommonDir) == ".git" {
		workspaceRoot = filepath.Dir(session.GitCommonDir)
	}
	workspaceName := ""
	if workspaceRoot != "" {
		workspaceName = filepath.Base(workspaceRoot)
	}
	if alert.Workspace == "" {
		alert.Workspace = workspaceName
	}
	if alert.Worktree == "" && session.Project != "" && filepath.Clean(session.Project) != filepath.Clean(workspaceRoot) {
		name := filepath.Base(session.Project)
		if name != workspaceName && name != alert.Workspace {
			alert.Worktree = name
		}
	}
	if alert.Harness == "" {
		alert.Harness = session.Harness
	}
	if alert.Branch == "" {
		alert.Branch = session.Branch
		if d.git != nil && session.Project != "" {
			if badge := d.git.cachedBadge(session.Project); badge.State == gitOK {
				alert.Branch = badge.Branch
			}
		}
	}
	return alert
}
