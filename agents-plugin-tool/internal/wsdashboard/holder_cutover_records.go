package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	holderCutoverRecordLimit = 4 << 20
)

type holderCutoverRecord struct {
	SchemaVersion int               `json:"schema_version"`
	ReplyID       string            `json:"reply_id"`
	HolderID      string            `json:"holder_id"`
	HostPID       int               `json:"host_pid"`
	Lead          bool              `json:"lead"`
	TurnOpen      bool              `json:"turn_open"`
	DurableTurn   json.RawMessage   `json:"durable_turn"`
	DurableSteers []json.RawMessage `json:"durable_steers"`
	ClosedAt      string            `json:"closed_at"`
	HandedOffAt   string            `json:"handed_off_at"`
}

type holderCutoverRegistration struct {
	SchemaVersion  int    `json:"schema_version"`
	ReplyID        string `json:"reply_id"`
	Hosted         bool   `json:"hosted"`
	Agent          bool   `json:"agent"`
	HostPID        int    `json:"host_pid"`
	SharedHolderID string `json:"shared_holder_id"`
	HostStopped    bool   `json:"host_stopped"`
	HostStoppedAt  string `json:"host_stopped_at"`
	EndedAt        string `json:"ended_at"`
}

type holderCutoverStamp struct {
	size int64
	mod  time.Time
	id   wsstate.FileID
}

func (r holderCutoverRegistration) stopped() bool {
	return r.EndedAt != "" || r.HostStopped
}

func (r holderCutoverRegistration) timestampsValid() bool {
	return validHolderCutoverTimestamp(r.EndedAt) && validHolderCutoverTimestamp(r.HostStoppedAt)
}

// associated reports concrete registration evidence of a holder process or
// child, or a hosted spawn that has not settled into a durable stopped row.
// The Agent or Hosted flags alone describe history and are not evidence.
func (r holderCutoverRegistration) associated() bool {
	if r.HostPID != 0 || r.SharedHolderID != "" {
		return true
	}
	return r.Hosted && (!r.stopped() || !r.timestampsValid())
}

func validHolderCutoverTimestamp(value string) bool {
	if value == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

// preflightHolderCutoverRecords is the strict unconsented preflight: it
// stages the read-only cutover plan without consent and refuses. Recoverable
// dead-holder record cases wrap ErrCutoverHoldersActive so the caller can
// request --cutover-stop-holders consent; corruption (malformed/future/
// unreadable evidence) stays unresolved. It performs no persistent writes.
func preflightHolderCutoverRecords(ctx context.Context, dir string) error {
	_, err := planHolderCutoverRecords(ctx, dir, false)
	return err
}

func holderCutoverRecordAssociated(rec holderCutoverRecord) bool {
	return rec.HolderID != "" || rec.HostPID != 0
}

func validateHolderCutoverAssociation(id string, rec holderCutoverRecord, reg holderCutoverRegistration) error {
	if !validHolderCutoverTimestamp(rec.ClosedAt) || !validHolderCutoverTimestamp(rec.HandedOffAt) {
		return fmt.Errorf("holder association %s has an invalid record timestamp", id)
	}
	if rec.HostPID != 0 || reg.HostPID != 0 {
		return fmt.Errorf("holder association %s has an unresolved host process", id)
	}
	if reg.SharedHolderID != "" &&
		(!rec.Lead || !strings.HasPrefix(rec.HolderID, "gs-") || reg.SharedHolderID != rec.HolderID) {
		return fmt.Errorf("holder association %s has a conflicting shared holder", id)
	}
	if rec.TurnOpen || hasHolderCutoverDurableTurn(rec.DurableTurn) || len(rec.DurableSteers) != 0 {
		return fmt.Errorf("holder association %s has unresolved turn state", id)
	}
	if !reg.timestampsValid() {
		return fmt.Errorf("holder association %s has an invalid registration timestamp", id)
	}
	if !reg.stopped() {
		return fmt.Errorf("holder association %s has no durable stopped registration", id)
	}
	return nil
}

func hasHolderCutoverDurableTurn(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) != 0 && !bytes.Equal(trimmed, []byte("null"))
}

func statHolderCutoverRegular(path string) (holderCutoverStamp, bool, error) {
	info, err := wsstate.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return holderCutoverStamp{}, false, nil
	}
	if err != nil {
		return holderCutoverStamp{}, false, fmt.Errorf("unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return holderCutoverStamp{}, false, errors.New("unsafe: symbolic link")
	}
	if !info.Mode().IsRegular() {
		return holderCutoverStamp{}, false, errors.New("not a regular file")
	}
	stamp, err := wsstate.StatPath(path)
	if err != nil {
		return holderCutoverStamp{}, false, fmt.Errorf("unreadable: %w", err)
	}
	if stamp.ID == (wsstate.FileID{}) {
		return holderCutoverStamp{}, false, errors.New("file identity is unavailable")
	}
	return holderCutoverStamp{size: stamp.Size, mod: stamp.ModTime, id: stamp.ID}, true, nil
}

func sameHolderCutoverStamp(a, b holderCutoverStamp) bool {
	return a.id == b.id && a.size == b.size && a.mod.Equal(b.mod)
}
