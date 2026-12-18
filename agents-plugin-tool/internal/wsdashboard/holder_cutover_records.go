package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func (r holderCutoverRegistration) associated() bool {
	return r.Hosted || r.Agent || r.HostPID != 0 || r.SharedHolderID != ""
}

func (r holderCutoverRegistration) stopped() bool {
	if r.EndedAt != "" {
		return true
	}
	return r.HostStopped && r.HostStoppedAt != ""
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
	regs, stamps, err := scanHolderCutoverRegistrations(ctx, dir)
	if err != nil {
		return err
	}
	records := make(map[string]holderCutoverRecord)
	if err := wsmeta.VisitHolderRecords(ctx, dir, func(replyID string, raw json.RawMessage) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var rec holderCutoverRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("agent record %s is malformed", replyID)
		}
		if rec.ReplyID != replyID {
			return fmt.Errorf("agent record %s names reply-id %q", replyID, rec.ReplyID)
		}
		if _, exists := records[replyID]; exists {
			return fmt.Errorf("agent record %s is ambiguous: repeated authoritative row", replyID)
		}
		records[replyID] = rec
		return nil
	}); err != nil {
		return fmt.Errorf("holder records: %w", err)
	}
	regsAfter, stampsAfter, err := scanHolderCutoverRegistrations(ctx, dir)
	if err != nil {
		return err
	}
	if !sameHolderCutoverRegistrations(regs, stamps, regsAfter, stampsAfter) {
		return errors.New("holder registrations changed while reading")
	}

	associated := make(map[string]bool)
	for id, rec := range records {
		if rec.HolderID != "" || rec.HostPID != 0 {
			associated[id] = true
		}
	}
	for id, reg := range regs {
		if reg.associated() {
			associated[id] = true
		}
	}
	for id := range associated {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, hasRec := records[id]
		if !hasRec {
			return fmt.Errorf("holder association %s has no authoritative agent record", id)
		}
		reg, hasReg := regs[id]
		if !hasReg {
			return fmt.Errorf("holder association %s has no authoritative registration", id)
		}
		if rec.TurnOpen || hasHolderCutoverDurableTurn(rec.DurableTurn) || len(rec.DurableSteers) != 0 {
			return fmt.Errorf("holder association %s has unresolved turn state", id)
		}
		if !reg.stopped() {
			return fmt.Errorf("holder association %s has no durable stopped registration", id)
		}
	}
	return nil
}

func hasHolderCutoverDurableTurn(raw json.RawMessage) bool {
	trimmed := make([]byte, 0, len(raw))
	for _, b := range raw {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			trimmed = append(trimmed, b)
		}
	}
	if len(trimmed) == 0 {
		return false
	}
	return string(trimmed) != "null"
}

func scanHolderCutoverRegistrations(ctx context.Context, dir string) (map[string]holderCutoverRegistration, map[string]holderCutoverStamp, error) {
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
			return nil, nil, fmt.Errorf("session entry %s is unsafe: symbolic link", name)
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
			return nil, nil, fmt.Errorf("registration %s names reply-id %q", name, reg.ReplyID)
		}
		regs[name] = reg
		stamps[name] = before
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

func sameHolderCutoverRegistrations(a map[string]holderCutoverRegistration, aStamps map[string]holderCutoverStamp, b map[string]holderCutoverRegistration, bStamps map[string]holderCutoverStamp) bool {
	if len(a) != len(b) || len(aStamps) != len(bStamps) {
		return false
	}
	for id, reg := range a {
		other, ok := b[id]
		if !ok || other != reg {
			return false
		}
		stampA, okA := aStamps[id]
		stampB, okB := bStamps[id]
		if !okA || !okB || !sameHolderCutoverStamp(stampA, stampB) {
			return false
		}
	}
	return true
}
