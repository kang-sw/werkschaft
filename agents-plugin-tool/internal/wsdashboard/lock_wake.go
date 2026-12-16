package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/kang-sw/devenv/internal/wslock"
)

const LockWakePath = "/locks/wake"

// LockWakeBody describes a controller transition for the daemon's transient view.
type LockWakeBody struct {
	ProfileFingerprint string `json:"profile_fingerprint,omitempty"`

	GuardReason  string              `json:"guard_reason,omitempty"`
	GuardProcess string              `json:"guard_process,omitempty"`
	Domain       string              `json:"domain"`
	Lane         string              `json:"lane"`
	Event        string              `json:"event"`
	PID          int                 `json:"pid,omitempty"`
	ETA          string              `json:"eta,omitempty"`
	Profile      string              `json:"profile,omitempty"`
	Notice       string              `json:"notice,omitempty"`
	Remote       json.RawMessage     `json:"remote,omitempty"`
	Outcome      string              `json:"outcome,omitempty"`
	ExitCode     *int                `json:"exit_code,omitempty"`
	Signal       string              `json:"signal,omitempty"`
	EnqueuedAt   int64               `json:"enqueued_at,omitempty"`
	StartedAt    int64               `json:"started_at,omitempty"`
	FinishedAt   int64               `json:"finished_at,omitempty"`
	TimeoutSec   int                 `json:"timeout_sec,omitempty"`
	Command      string              `json:"command,omitempty"`
	Cwd          string              `json:"cwd,omitempty"`
	SyncDirs     []string            `json:"sync_dirs,omitempty"`
	FetchPaths   []string            `json:"fetch_paths,omitempty"`
	FetchStatus  *wslock.FetchStatus `json:"fetch_status,omitempty"`
	Tier         string              `json:"tier,omitempty"`
	BaseCapacity int                 `json:"base_capacity,omitempty"`
	Capacity     int                 `json:"capacity,omitempty"`
	Slot         int                 `json:"slot,omitempty"`
	Slots        []int               `json:"slots,omitempty"`
	Exclusive    bool                `json:"exclusive,omitempty"`
	Priority     string              `json:"priority,omitempty"`
	JobBreakaway bool                `json:"job_breakaway,omitempty"`
	// Lane is always the effective pool lane. RequestedLane/LaneFallback are
	// additive and set only when an undeclared CLI lane fell back to "default".
	RequestedLane string `json:"requested_lane,omitempty"`
	LaneFallback  bool   `json:"lane_fallback,omitempty"`
}

// SendLockWake uses the machine-wake bearer path: loopback only, no Origin.
// Callers bound the context and ignore all errors, including an older daemon's
// 404 response. Delivery never grants lock admission or releases a lease.
func SendLockWake(ctx context.Context, client *http.Client, ep Endpoint, body LockWakeBody) error {
	if ep.Port <= 0 {
		return fmt.Errorf("endpoint has no port")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL(ep, LockWakePath), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("lock wake: status %d", resp.StatusCode)
	}
	return nil
}
