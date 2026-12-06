package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const LockWakePath = "/locks/wake"

// LockWakeBody describes a controller transition for the daemon's transient view.
type LockWakeBody struct {
	Domain  string          `json:"domain"`
	Lane    string          `json:"lane"`
	Event   string          `json:"event"`
	PID     int             `json:"pid,omitempty"`
	ETA     string          `json:"eta,omitempty"`
	Profile string          `json:"profile,omitempty"`
	Notice  string          `json:"notice,omitempty"`
	Remote  json.RawMessage `json:"remote,omitempty"`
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
