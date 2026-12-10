package wsalerthistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// Command is the inspectable one-shot definition and its durable execution state.
// Authority belongs to Entry, never to this client-visible payload.
type Command struct {
	Revision    uint64 `json:"revision"`
	Label       string `json:"label"`
	Line        string `json:"line"`
	Cwd         string `json:"cwd"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	ExecID      string `json:"exec_id,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Error       string `json:"error,omitempty"`
	ExecutedAt  string `json:"executed_at,omitempty"`
	Available   bool   `json:"available"`
}

// Definition strips all caller-supplied execution metadata and validates the
// same bounds as reusable user commands, without any filesystem access.
func (c Command) Definition() (Command, error) {
	out := Command{Label: strings.TrimSpace(c.Label), Line: c.Line, Cwd: strings.TrimSpace(c.Cwd), Description: strings.TrimSpace(c.Description)}
	for name, field := range map[string]struct {
		text string
		max  int
	}{"label": {out.Label, wsusercmd.MaxLabel}, "description": {out.Description, wsusercmd.MaxDescription}} {
		if !utf8.ValidString(field.text) || utf8.RuneCountInString(field.text) > field.max || strings.IndexFunc(field.text, unicode.IsControl) >= 0 {
			return Command{}, fmt.Errorf("command %s must be one line of valid text, at most %d characters", name, field.max)
		}
	}
	if out.Label == "" {
		return Command{}, errors.New("command label is required")
	}
	if err := wsusercmd.ValidateLine(out.Line); err != nil {
		return Command{}, err
	}
	if err := wsusercmd.ValidateCwdSyntax(c.Cwd); err != nil {
		return Command{}, err
	}
	return out, nil
}

func cloneEntry(e Entry) Entry {
	if e.Command != nil {
		c := *e.Command
		if c.ExitCode != nil {
			v := *c.ExitCode
			c.ExitCode = &v
		}
		e.Command = &c
	}
	return e
}

const commandColumns = ",cmd_json,cmd_status,cmd_exec_id,cmd_exit_code,cmd_error,cmd_executed_at,open_gen,worktree_root,dispatched_daemon_epoch,dispatched_compaction_count"

// Schema 1 readers use explicit columns and UPDATE only their own fields.
// Additive defaults preserve new state across a downgrade without a T3 bump.
func ensureExtensions(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info(alert_history)")
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid, nn, pk int
		var name, typ string
		var def any
		if err = rows.Scan(&cid, &name, &typ, &nn, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, col := range []struct{ name, typ string }{
		{"cmd_json", "TEXT NOT NULL DEFAULT ''"}, {"cmd_status", "TEXT NOT NULL DEFAULT ''"}, {"cmd_exec_id", "TEXT NOT NULL DEFAULT ''"}, {"cmd_exit_code", "INTEGER"}, {"cmd_error", "TEXT NOT NULL DEFAULT ''"}, {"cmd_executed_at", "TEXT NOT NULL DEFAULT ''"}, {"open_gen", "INTEGER NOT NULL DEFAULT 0"}, {"worktree_root", "TEXT NOT NULL DEFAULT ''"},
		// The dispatch-time compaction window; a legacy row reads as unavailable.
		{"dispatched_daemon_epoch", "TEXT NOT NULL DEFAULT ''"}, {"dispatched_compaction_count", "INTEGER NOT NULL DEFAULT -1"},
	} {
		if !have[col.name] {
			if _, err = tx.ExecContext(ctx, "ALTER TABLE alert_history ADD COLUMN "+col.name+" "+col.typ); err != nil {
				return err
			}
		}
	}
	// Reconcile in this same startup transaction so reconnecting tabs see a
	// newer revision even if conversion was published only in RAM.
	rows, err = tx.QueryContext(ctx, "SELECT alert_id,cmd_json FROM alert_history WHERE cmd_status='running'")
	if err != nil {
		return err
	}
	type recovery struct {
		id      string
		command Command
	}
	var recoveries []recovery
	for rows.Next() {
		var r recovery
		var raw string
		if err = rows.Scan(&r.id, &raw); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal([]byte(raw), &r.command); err != nil {
			rows.Close()
			return err
		}
		r.command.Revision = nextCommandRevision(r.command.Revision)
		recoveries = append(recoveries, r)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, r := range recoveries {
		if _, err = tx.ExecContext(ctx, "UPDATE alert_history SET cmd_json=?,cmd_status='lost',cmd_error='daemon restarted during execution' WHERE alert_id=?", commandJSON(&r.command), r.id); err != nil {
			return err
		}
	}
	return nil
}

func commandJSON(c *Command) string {
	if c == nil {
		return ""
	}
	raw, _ := json.Marshal(Command{Label: c.Label, Line: c.Line, Cwd: c.Cwd, Description: c.Description, Revision: c.Revision})
	return string(raw)
}

// Durable transitions use even revisions, reserving the next odd revision
// for the one async exec-id publication. Restart recovery advances beyond both
// without an extra WAL write for conversion.
func nextCommandRevision(revision uint64) uint64 { return (revision/2 + 1) * 2 }

// Lookup returns a private copy of live entry alertID from the published
// snapshot: no writer lock, no SQLite read.
func (s *Store) Lookup(alertID string) (Entry, bool) {
	return s.find(func(e *Entry) bool { return e.AlertID == alertID })
}

// CommandByExec returns a private copy of the live command entry whose run
// published exec job execID (at conversion in RAM, or with its durable
// completion), from the published snapshot: no writer lock, no SQLite read.
// It is the hot-path lookup of an exec completion notice, so it must stay
// memory-only.
func (s *Store) CommandByExec(execID string) (Entry, bool) {
	if execID == "" {
		return Entry{}, false
	}
	return s.find(func(e *Entry) bool { return e.Command != nil && e.Command.ExecID == execID })
}

func (s *Store) find(match func(*Entry) bool) (Entry, bool) {
	snap := s.published.Load()
	if snap == nil {
		return Entry{}, false
	}
	now := s.clock()
	for i := range snap.Entries {
		if e := &snap.Entries[i]; match(e) && !expired(*e, now) {
			return cloneEntry(*e), true
		}
	}
	return Entry{}, false
}

var ErrCommandConflict = errors.New("command is no longer pending")
var ErrCommandUnknown = errors.New("unknown alert command")

// ClaimCommand serializes the durable pending -> running transition. The
// returned entry is a private copy; duplicate requests perform no write.
func (s *Store) ClaimCommand(id string) (Entry, error) {
	return s.transitionCommand(id, "pending", Command{Status: "running"})
}

// CompleteCommand accepts only running commands, including explicit refusal
// rollback to pending. A terminal command cannot be executed a second time.
func (s *Store) CompleteCommand(id string, result Command) (Entry, error) {
	switch result.Status {
	case "succeeded", "failed", "lost", "expired", "pending":
	default:
		return Entry{}, errors.New("invalid command completion")
	}
	return s.transitionCommand(id, "running", result)
}

// UpdateCommandExec publishes async conversion in RAM. The claim is already
// durable; completion persists the exec id with its result in one WAL write.
// After restart an unfinished claim is lost regardless of its conversion id.
func (s *Store) UpdateCommandExec(id, execID string) (Entry, error) {
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return Entry{}, ErrStoreClosed
	}
	for i, old := range s.entries {
		if old.AlertID != id || expired(old, s.clock()) {
			continue
		}
		if old.Command == nil {
			return cloneEntry(old), ErrCommandUnknown
		}
		if old.Command.Status != "running" {
			return cloneEntry(old), ErrCommandConflict
		}
		if old.Command.ExecID == execID {
			return cloneEntry(old), nil
		}
		if old.Command.ExecID != "" {
			return cloneEntry(old), ErrCommandConflict
		}
		e := cloneEntry(old)
		e.Command.ExecID = execID
		e.Command.Revision++
		s.entries[i] = e
		s.publish()
		changed = true
		return cloneEntry(e), nil
	}
	return Entry{}, ErrCommandUnknown
}

func (s *Store) transitionCommand(id, from string, result Command) (Entry, error) {
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return Entry{}, ErrStoreClosed
	}
	for i, old := range s.entries {
		if old.AlertID != id || expired(old, s.clock()) {
			continue
		}
		if old.Command == nil {
			return cloneEntry(old), ErrCommandUnknown
		}
		if old.Command.Status != from {
			return cloneEntry(old), ErrCommandConflict
		}
		e := cloneEntry(old)
		c := e.Command
		if result.Status == "running" && result.ExecID != "" && c.ExecID == result.ExecID {
			return e, nil
		}
		c.Revision = nextCommandRevision(c.Revision)
		c.Status = result.Status
		c.Error = result.Error
		if result.ExecID != "" {
			c.ExecID = result.ExecID
		}
		if result.Status != "running" {
			c.ExitCode = nil
			if result.ExitCode != nil {
				code := *result.ExitCode
				c.ExitCode = &code
			}
			c.ExecutedAt = s.clock().UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
		}
		if result.Status == "pending" {
			c.ExecID = ""
			c.ExecutedAt = ""
		}
		if err := s.transaction(func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE alert_history SET cmd_json=?,cmd_status=?,cmd_exec_id=?,cmd_exit_code=?,cmd_error=?,cmd_executed_at=? WHERE alert_id=?", commandJSON(c), c.Status, c.ExecID, c.ExitCode, c.Error, c.ExecutedAt, id)
			return err
		}); err != nil {
			return Entry{}, err
		}
		s.entries[i] = e
		s.ops.Add(1)
		s.publish()
		changed = true
		return cloneEntry(e), nil
	}
	return Entry{}, ErrCommandUnknown
}

func commandValue(c *Command, key string) any {
	if c == nil {
		if key == "exit" {
			return nil
		}
		return ""
	}
	switch key {
	case "status":
		return c.Status
	case "exec":
		return c.ExecID
	case "exit":
		return c.ExitCode
	case "error":
		return c.Error
	default:
		return c.ExecutedAt
	}
}
