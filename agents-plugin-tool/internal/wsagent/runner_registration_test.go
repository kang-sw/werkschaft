package wsagent

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRunnerStartupReconcilesClosedRegistration(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	closedAt := now.Add(-time.Hour).Format(time.RFC3339)
	exitCode := 7
	rows := map[string]wsdashboard.Registration{}
	for _, id := range []string{"repairlead", "repairworker", "stamped", "terminal", "unrelated"} {
		rec := Record{ReplyID: id, WSKey: "fixture", Root: root, Backend: BackendClaude,
			Lead: id != "repairworker", CreatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), ClosedAt: closedAt}
		if id != "unrelated" {
			if err := writeRecord(wsdashboard.SessionDir(dir, id), rec); err != nil {
				t.Fatal(err)
			}
		}
		row := registration(rec, now)
		row.SchemaVersion, row.EndedAt = 1, ""
		row.HostExitCode, row.HostExitReason, row.HostStoppedAt = &exitCode, "retained exit", closedAt
		row.GitCommonDir, row.LastCallAt = root, closedAt
		if id == "stamped" {
			row.EndedAt = now.Add(-30 * time.Minute).Format(time.RFC3339)
		}
		if id == "terminal" || id == "unrelated" {
			row.Hosted, row.Agent = false, false
		}
		if err := wsdashboard.WriteRegistration(dir, row); err != nil {
			t.Fatal(err)
		}
		rows[id] = row
	}
	history := filepath.Join(wsdashboard.SessionDir(dir, "repairlead"), "history.jsonl")
	const retainedHistory = "retained conversation history\n"
	if err := os.WriteFile(history, []byte(retainedHistory), 0o600); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	infos := map[string]os.FileInfo{}
	for id := range rows {
		path := wsdashboard.RegistrationPath(dir, id)
		var err error
		before[id], err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		infos[id], err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := NewRunner(Options{Dir: dir})
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Agents: r, Sessions: hostedPageSessions{}, PollInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	eventually(t, "startup registration reconciliation", func() bool {
		for _, id := range []string{"repairlead", "repairworker"} {
			row, err := wsdashboard.ReadRegistration(dir, id)
			if err != nil || row.EndedAt != closedAt {
				return false
			}
		}
		return true
	})
	for id, expected := range rows {
		if id == "repairlead" || id == "repairworker" {
			expected.EndedAt = closedAt
		}
		actual, err := wsdashboard.ReadRegistration(dir, id)
		if err != nil || !reflect.DeepEqual(actual, expected) {
			t.Fatalf("%s registration: got %+v, want %+v (err=%v)", id, actual, expected, err)
		}
		if id == "repairlead" || id == "repairworker" {
			if rec, ok := r.RecordByReplyID(id); !ok || rec.ClosedAt != closedAt {
				t.Fatalf("%s lost closed metadata: %+v, %v", id, rec, ok)
			}
			continue
		}
		path := wsdashboard.RegistrationPath(dir, id)
		raw, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(raw, before[id]) {
			t.Fatalf("%s registration changed: %s, err=%v", id, raw, err)
		}
		info, err := os.Stat(path)
		if err != nil || !os.SameFile(infos[id], info) || !info.ModTime().Equal(infos[id].ModTime()) {
			t.Fatalf("%s registration was touched: %v", id, err)
		}
	}
	if raw, err := os.ReadFile(history); err != nil || string(raw) != retainedHistory {
		t.Fatalf("history changed: %q, %v", raw, err)
	}
}

func TestClosedRegistrationReconciliationGuards(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	rec := Record{ReplyID: "closed", Root: root, Backend: BackendClaude, Lead: true, ClosedAt: "2026-12-01T00:00:00Z"}
	r := NewRunner(Options{Dir: dir})
	t.Cleanup(r.Close)
	r.loadClosed(rec)
	candidate := registration(rec, time.Now())
	candidate.SchemaVersion, candidate.EndedAt = 1, ""

	// These rows are rejected from the startup reader's existing evidence,
	// before acquiring a lock, statting a file, or reading another file.
	for _, kind := range []string{"stamped", "terminal", "unrelated", "otherproject", "otherharness"} {
		row := candidate
		switch kind {
		case "stamped":
			row.EndedAt = rec.ClosedAt
		case "terminal":
			row.Hosted, row.Agent = false, false
		case "unrelated":
			row.ReplyID = "unrelated"
		case "otherproject":
			row.Project = "another project"
		case "otherharness":
			row.Harness = BackendCodex
		}
		before := wsstate.FileIOCounters()["file_io_total"]
		got := r.ReconcileClosedRegistration(row)
		if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 || got != row {
			t.Fatalf("%s row: %d extra file operations, row=%+v", kind, ops, got)
		}
	}
	if err := wsdashboard.WriteRegistration(dir, candidate); err != nil {
		t.Fatal(err)
	}
	beforeRepair := wsstate.FileIOCounters()
	got := r.ReconcileClosedRegistration(candidate)
	expected := candidate
	expected.EndedAt = rec.ClosedAt
	if got != expected {
		t.Fatalf("repair changed more than EndedAt: got %+v, want %+v", got, expected)
	}
	afterRepair := wsstate.FileIOCounters()
	t.Logf("mismatch recovery instrumented operations: total=%d stat=%d read=%d temp=%d replace=%d (excludes flock and raw os operations)",
		afterRepair["file_io_total"]-beforeRepair["file_io_total"],
		afterRepair["file_io_stat"]-beforeRepair["file_io_stat"],
		afterRepair["file_io_read_file"]-beforeRepair["file_io_read_file"],
		afterRepair["file_io_create_temp"]-beforeRepair["file_io_create_temp"],
		afterRepair["file_io_atomic_replace"]-beforeRepair["file_io_atomic_replace"])
	beforeNoop := wsstate.FileIOCounters()["file_io_total"]
	if again := r.ReconcileClosedRegistration(got); again != got {
		t.Fatal("repair was not idempotent")
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - beforeNoop; ops != 0 {
		t.Fatalf("repaired registration made %d extra file operations", ops)
	}
	for _, kind := range []string{"stamped", "terminal", "missing", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			row := candidate
			if kind == "terminal" {
				row.Hosted, row.Agent = false, false
			} else {
				row.EndedAt = "2026-12-01T00:01:00Z"
			}
			if err := wsdashboard.WriteRegistration(dir, row); err != nil {
				t.Fatal(err)
			}
			path := wsdashboard.RegistrationPath(dir, row.ReplyID)
			if kind == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if kind == "unreadable" {
				if err := os.WriteFile(path, []byte("broken registration\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := wsstate.FileIOCounters()["file_io_atomic_replace"]
			got := r.ReconcileClosedRegistration(candidate)
			if writes := wsstate.FileIOCounters()["file_io_atomic_replace"] - before; writes != 0 {
				t.Fatalf("stale startup evidence overwrote %s registration", kind)
			}
			if kind == "terminal" || kind == "stamped" {
				if got != row {
					t.Fatalf("lost current %s row: got %+v, want %+v", kind, got, row)
				}
			}
		})
	}
}
