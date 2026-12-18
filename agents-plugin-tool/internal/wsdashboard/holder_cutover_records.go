package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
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

func preflightHolderCutoverRecords(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("holder cutover records: empty dashboard directory")
	}
	candidates, candidateStamps, err := scanHolderCutoverRegistrations(ctx, dir, nil)
	if err != nil {
		return err
	}
	records := make(map[string]holderCutoverRecord)
	recordIDs := make(map[string]bool)
	if err := wsmeta.VisitHolderRecords(ctx, dir, func(replyID string, raw json.RawMessage) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var rec holderCutoverRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("agent record %s is malformed", replyID)
		}
		if rec.ReplyID != replyID {
			return fmt.Errorf("agent record %s has a mismatched reply-id", replyID)
		}
		_, candidate := candidates[replyID]
		if !holderCutoverRecordAssociated(rec) && !candidate {
			return nil
		}
		if _, exists := records[replyID]; exists {
			return fmt.Errorf("agent record %s is ambiguous: repeated authoritative row", replyID)
		}
		records[replyID] = rec
		recordIDs[replyID] = true
		return nil
	}); err != nil {
		return fmt.Errorf("holder records: %w", err)
	}
	regsAfter, stampsAfter, err := scanHolderCutoverRegistrations(ctx, dir, recordIDs)
	if err != nil {
		return err
	}
	if !sameHolderCutoverRegistrations(candidates, candidateStamps, regsAfter, stampsAfter, recordIDs) {
		return errors.New("holder registrations changed while reading")
	}

	associated := make(map[string]bool, len(candidates)+len(records))
	for id := range candidates {
		associated[id] = true
	}
	for id := range records {
		associated[id] = true
	}
	ids := make([]string, 0, len(associated))
	for id := range associated {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, hasRec := records[id]
		if !hasRec {
			return fmt.Errorf("holder association %s has no authoritative agent record", id)
		}
		reg, hasReg := regsAfter[id]
		if !hasReg {
			return fmt.Errorf("holder association %s has no authoritative registration", id)
		}
		if err := validateHolderCutoverAssociation(id, rec, reg); err != nil {
			return err
		}
	}
	return nil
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

func scanHolderCutoverRegistrations(ctx context.Context, dir string, includeIDs map[string]bool) (map[string]holderCutoverRegistration, map[string]holderCutoverStamp, error) {
	regs := make(map[string]holderCutoverRegistration)
	stamps := make(map[string]holderCutoverStamp)
	sessionsPath := filepath.Join(dir, sessionsDirName)
	info, err := wsstate.Lstat(sessionsPath)
	if errors.Is(err, os.ErrNotExist) {
		return regs, stamps, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("holder registrations directory is unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errors.New("holder registrations directory is unsafe: symbolic link")
	}
	if !info.IsDir() {
		return nil, nil, errors.New("holder registrations directory is not a directory")
	}
	entries, err := wsstate.ReadDir(sessionsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("holder registrations directory is unreadable: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		name := entry.Name()
		sessionPath := filepath.Join(sessionsPath, name)
		sessionInfo, err := wsstate.Lstat(sessionPath)
		if err != nil {
			return nil, nil, fmt.Errorf("session entry is unreadable: %w", err)
		}
		if sessionInfo.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errors.New("holder sessions contain an unsafe symbolic link")
		}
		if !sessionInfo.IsDir() || !ValidReplyID(name) {
			continue
		}
		regPath := filepath.Join(sessionPath, registrationFileName)
		before, exists, err := statHolderCutoverRegular(regPath)
		if err != nil {
			return nil, nil, fmt.Errorf("registration %s: %w", name, err)
		}
		if !exists {
			continue
		}
		raw, err := wsstate.ReadFileOnce(regPath)
		if err != nil {
			return nil, nil, fmt.Errorf("registration %s is unreadable: %w", name, err)
		}
		if len(raw) > holderCutoverRecordLimit {
			return nil, nil, fmt.Errorf("registration %s is malformed: exceeds size limit", name)
		}
		after, exists, err := statHolderCutoverRegular(regPath)
		if err != nil {
			return nil, nil, fmt.Errorf("registration %s: %w", name, err)
		}
		if !exists || !sameHolderCutoverStamp(before, after) {
			return nil, nil, fmt.Errorf("registration %s is unstable: changed while reading", name)
		}
		var reg holderCutoverRegistration
		if err := json.Unmarshal(raw, &reg); err != nil {
			return nil, nil, fmt.Errorf("registration %s is malformed", name)
		}
		if reg.ReplyID == "" || reg.ReplyID != name {
			return nil, nil, fmt.Errorf("registration %s has a mismatched reply-id", name)
		}
		if reg.associated() || (includeIDs != nil && includeIDs[name]) {
			regs[name] = reg
			stamps[name] = before
		}
	}
	return regs, stamps, nil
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

func sameHolderCutoverRegistrations(before map[string]holderCutoverRegistration, beforeStamps map[string]holderCutoverStamp, after map[string]holderCutoverRegistration, afterStamps map[string]holderCutoverStamp, includeIDs map[string]bool) bool {
	for id, reg := range before {
		other, ok := after[id]
		if !ok || other != reg {
			return false
		}
		stampA, okA := beforeStamps[id]
		stampB, okB := afterStamps[id]
		if !okA || !okB || !sameHolderCutoverStamp(stampA, stampB) {
			return false
		}
	}
	for id := range after {
		if _, ok := before[id]; ok {
			continue
		}
		if !includeIDs[id] {
			return false
		}
	}
	return true
}
