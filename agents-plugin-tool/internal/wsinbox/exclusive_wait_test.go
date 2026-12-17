package wsinbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Freeze the fields used by these notices and the exec classifier at
// 19f17cbae121 (inbox.go and exec.go). Reusing Entry would hide tag drift.
type baselineWaitEnvelope struct {
	SchemaVersion int      `json:"schemaVersion"`
	Parts         []string `json:"parts,omitempty"`
	SentAt        int64    `json:"sentAt,omitempty"`
	Steer         bool     `json:"steer,omitempty"`
	EventID       string   `json:"eventId,omitempty"`
	SystemNotice  bool     `json:"systemNotice,omitempty"`
}

func (e baselineWaitEnvelope) execID() string {
	rest, ok := strings.CutPrefix(e.EventID, "exec:")
	if !ok {
		return ""
	}
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func TestExclusiveWaitT0Envelopes(t *testing.T) {
	const job = "exec_queued"
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name, key, body, execID string
		system                  bool
	}{
		{"reminder", "system:exec:exec_queued:exclusive-wait-nudge:3", "[ws exec] exec_queued still queued after 95m. Use ws/exec.stop and resubmit without exclusive: true.", "", true},
		{"exit", "exec:exec_queued:exit", "[ws exec] exec_queued exited with code 0.", job, false},
		{"user-stop", "exec:exec_queued:stopped-by-user", "[ws exec] exec_queued was stopped after 2s.", job, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// New writer, baseline reader.
			dir := t.TempDir()
			name, _, err := Send(dir, Entry{Parts: []string{tc.body}, Steer: true, EventID: tc.key, SystemNotice: tc.system}, now)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			var old baselineWaitEnvelope
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			if old.SchemaVersion != 1 || old.SentAt != now.UnixMilli() || !old.Steer || old.SystemNotice != tc.system ||
				old.EventID != tc.key || old.execID() != tc.execID || !slices.Equal(old.Parts, []string{tc.body}) {
				t.Fatalf("baseline read = %+v, exec ID %q", old, old.execID())
			}

			// Re-serialize through the old schema into a fresh inbox. The
			// current reader must recover the same key before and after drain.
			reopened := t.TempDir()
			raw, err = json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(reopened, name), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, read := range []func(string) ([]Record, error){Held, DrainSteer, Drained} {
				rows, err := read(reopened)
				if err != nil || len(rows) != 1 {
					t.Fatalf("reopened records = %+v, %v", rows, err)
				}
				e := rows[0].Entry
				if e.EventID != tc.key || e.SystemNotice != tc.system || !e.Steer || e.SentAt != old.SentAt {
					t.Fatalf("reopened entry = %+v", e)
				}
				if got, ok := e.ExecNotice(); got != tc.execID || ok != (tc.execID != "") {
					t.Fatalf("ExecNotice = %q, %v", got, ok)
				}
				if tc.system {
					msgs, ok := ParseUserMessages(e.Text())
					if !ok || len(msgs) != 1 || msgs[0].At == "" || msgs[0].Text != tc.body {
						t.Fatalf("system notice replay = %q", e.Text())
					}
				} else if b, ok := ParseExecBlock(e.Text()); !ok || b.ID != job || b.Body != tc.body {
					t.Fatalf("terminal replay = %q", e.Text())
				}
				if ids, err := EventIDs(reopened); err != nil || !slices.Equal(ids, []string{tc.key}) {
					t.Fatalf("recovered IDs = %q, %v", ids, err)
				}
			}
		})
	}
}
