package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func holderCutoverSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := fmt.Sprintf("%s %d %d", info.Mode(), info.Size(), info.ModTime().UnixNano())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			desc += " -> " + target
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			desc += " " + hex.EncodeToString(sum[:])
		}
		out[filepath.ToSlash(rel)] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func holderCutoverRecordJSON(t *testing.T, id string, overrides map[string]any) string {
	t.Helper()
	rec := map[string]any{
		"schema_version": 1,
		"reply_id":       id,
		"ws_session_key": "key-" + id,
		"root":           "/repo",
		"backend":        "claude",
		"holder_id":      "",
		"host_pid":       0,
		"lead":           false,
		"turn_open":      false,
		"durable_turn":   nil,
		"durable_steers": []any{},
		"closed_at":      "",
		"handed_off_at":  "",
		"unknown_member": "kept",
	}
	for k, v := range overrides {
		if v == nil {
			delete(rec, k)
		} else {
			rec[k] = v
		}
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func holderCutoverRegJSON(t *testing.T, id string, overrides map[string]any) string {
	t.Helper()
	reg := map[string]any{
		"schema_version":   1,
		"reply_id":         id,
		"hosted":           false,
		"agent":            true,
		"host_pid":         0,
		"shared_holder_id": "",
		"host_stopped":     false,
		"host_stopped_at":  "",
		"ended_at":         "",
	}
	for k, v := range overrides {
		if v == nil {
			delete(reg, k)
		} else {
			reg[k] = v
		}
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func holderCutoverWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holderCutoverWriteSession(t *testing.T, dir, id, record, registration string) {
	t.Helper()
	session := filepath.Join(dir, sessionsDirName, id)
	if record != "" {
		holderCutoverWriteFile(t, filepath.Join(session, "agent.json"), record)
	}
	if registration != "" {
		holderCutoverWriteFile(t, filepath.Join(session, registrationFileName), registration)
	}
}

func holderCutoverRequireError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want containing %q", contains)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %v, want containing %q", err, contains)
	}
}

func holderCutoverSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func holderCutoverValidAssociation(t *testing.T, dir, id string) {
	t.Helper()
	holderCutoverWriteSession(t, dir, id,
		holderCutoverRecordJSON(t, id, map[string]any{"holder_id": "gs-" + id, "lead": true}),
		holderCutoverRegJSON(t, id, map[string]any{
			"hosted":           true,
			"shared_holder_id": "gs-" + id,
			"host_stopped":     true,
			"host_stopped_at":  "2026-12-01T00:00:00Z",
			"ended_at":         "2026-12-01T00:00:01Z",
		}))
}

func holderCutoverWriteHostedExec(t *testing.T, dir, state string) {
	t.Helper()
	store, err := execjob.OpenHostedStore(filepath.Join(dir, "exec-jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(execjob.HostedJobRow{
		ID: "exec_fixture", Owner: "owner", Gen: 1, Tool: "exec.shell",
		Root: "/repo", Cwd: "/repo", Argv: []string{"true"}, HolderID: "h",
		PID: 42, State: state, StartedAt: 1700000000000,
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHolderCutoverRecordsHistoricalIgnoredAndEmpty(t *testing.T) {
	if err := preflightHolderCutoverRecords(nil, t.TempDir()); err != nil {
		t.Fatalf("nil context empty dir: %v", err)
	}
	if err := preflightHolderCutoverRecords(context.Background(), ""); err == nil {
		t.Fatal("empty dir accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := preflightHolderCutoverRecords(canceled, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v", err)
	}

	dir := t.TempDir()
	// Ordinary sleeping/parked historical registration: Agent only, not ended.
	holderCutoverWriteSession(t, dir, "sleeping",
		holderCutoverRecordJSON(t, "sleeping", nil),
		holderCutoverRegJSON(t, "sleeping", nil))
	// Historical hosted spawn already stopped with valid timestamps, no live ids.
	holderCutoverWriteSession(t, dir, "historic",
		holderCutoverRecordJSON(t, "historic", nil),
		holderCutoverRegJSON(t, "historic", map[string]any{
			"hosted":          true,
			"host_stopped":    true,
			"host_stopped_at": "2026-12-01T00:00:00Z",
			"ended_at":        "2026-12-01T00:00:01Z",
		}))
	// Non-session entries and invalid reply-id directories are ignored.
	if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "Not-Valid"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionsDirName, "loose.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := holderCutoverSnapshot(t, dir)
	if err := preflightHolderCutoverRecords(context.Background(), dir); err != nil {
		t.Fatalf("historical records: %v", err)
	}
	if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("historical preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("preflight created metadata database: %v", err)
	}
}

func TestHolderCutoverRecordsCompletedAssociations(t *testing.T) {
	t.Run("gs-shared-holder", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverValidAssociation(t, dir, "lead1")
		before := holderCutoverSnapshot(t, dir)
		if err := preflightHolderCutoverRecords(context.Background(), dir); err != nil {
			t.Fatalf("completed gs association: %v", err)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("association preflight changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("associated-record-includes-unassociated-stopped-reg", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}),
			holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": "2026-12-01T00:00:01Z"}))
		before := holderCutoverSnapshot(t, dir)
		if err := preflightHolderCutoverRecords(context.Background(), dir); err != nil {
			t.Fatalf("plain holder association: %v", err)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("association preflight changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
}

func TestHolderCutoverRecordsFailures(t *testing.T) {
	stoppedReg := func(id string, extra map[string]any) string {
		base := map[string]any{"ended_at": "2026-12-01T00:00:01Z"}
		for k, v := range extra {
			base[k] = v
		}
		return holderCutoverRegJSON(t, id, base)
	}
	cases := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		contains string
	}{
		{"record-without-registration", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha", holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}), "")
		}, "no authoritative registration"},
		{"registration-without-record", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha", "", holderCutoverRegJSON(t, "alpha", map[string]any{"hosted": true}))
		}, "no authoritative agent record"},
		{"record-host-pid", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "host_pid": 77}),
				stoppedReg("alpha", nil))
		}, "unresolved host process"},
		{"registration-host-pid", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}),
				stoppedReg("alpha", map[string]any{"host_pid": 77}))
		}, "unresolved host process"},
		{"shared-holder-not-lead", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "gs-alpha", "lead": false}),
				stoppedReg("alpha", map[string]any{"shared_holder_id": "gs-alpha"}))
		}, "conflicting shared holder"},
		{"shared-holder-not-gs", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "lead": true}),
				stoppedReg("alpha", map[string]any{"shared_holder_id": "h-alpha"}))
		}, "conflicting shared holder"},
		{"shared-holder-mismatch", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "gs-alpha", "lead": true}),
				stoppedReg("alpha", map[string]any{"shared_holder_id": "gs-other"}))
		}, "conflicting shared holder"},
		{"turn-open", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "turn_open": true}),
				stoppedReg("alpha", nil))
		}, "unresolved turn state"},
		{"durable-turn", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "durable_turn": map[string]any{"turn": 1}}),
				stoppedReg("alpha", nil))
		}, "unresolved turn state"},
		{"durable-steers", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "durable_steers": []any{map[string]any{"id": 1}}}),
				stoppedReg("alpha", nil))
		}, "unresolved turn state"},
		{"invalid-record-closed-at", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "closed_at": "yesterday"}),
				stoppedReg("alpha", nil))
		}, "invalid record timestamp"},
		{"invalid-record-handed-off", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "handed_off_at": "2026-13-40"}),
				stoppedReg("alpha", nil))
		}, "invalid record timestamp"},
		{"invalid-registration-timestamp", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}),
				holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": "not-a-time"}))
		}, "invalid registration timestamp"},
		{"unstopped-registration", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}),
				holderCutoverRegJSON(t, "alpha", nil))
		}, "no durable stopped registration"},
		{"malformed-record-member", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha",
				holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "durable_steers": "not-a-list"}),
				stoppedReg("alpha", nil))
		}, "malformed"},
		{"malformed-registration", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha", "", "{bad")
		}, "malformed"},
		{"registration-reply-id-mismatch", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha", "", holderCutoverRegJSON(t, "beta", map[string]any{"hosted": true}))
		}, "mismatched reply-id"},
		{"oversized-registration", func(t *testing.T, dir string) {
			holderCutoverWriteSession(t, dir, "alpha", "", strings.Repeat("x", holderCutoverRecordLimit+1))
		}, "exceeds size limit"},
		{"registration-directory", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "alpha", registrationFileName), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "not a regular file"},
		{"registration-symlink", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "alpha"), 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "reg.json")
			if err := os.WriteFile(target, []byte(holderCutoverRegJSON(t, "alpha", map[string]any{"hosted": true})), 0o600); err != nil {
				t.Fatal(err)
			}
			holderCutoverSymlink(t, target, filepath.Join(dir, sessionsDirName, "alpha", registrationFileName))
		}, "symbolic link"},
		{"session-symlink", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, sessionsDirName), 0o700); err != nil {
				t.Fatal(err)
			}
			holderCutoverSymlink(t, t.TempDir(), filepath.Join(dir, sessionsDirName, "alpha"))
		}, "symbolic link"},
		{"sessions-symlink", func(t *testing.T, dir string) {
			holderCutoverSymlink(t, t.TempDir(), filepath.Join(dir, sessionsDirName))
		}, "symbolic link"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			before := holderCutoverSnapshot(t, dir)
			err := preflightHolderCutoverRecords(context.Background(), dir)
			holderCutoverRequireError(t, err, tc.contains)
			if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("failure changed tree:\nbefore %v\nafter  %v", before, after)
			}
			if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(err) {
				t.Fatalf("failure created metadata database: %v", err)
			}
		})
	}
}

func TestPreflightHolderCutoverIntegrated(t *testing.T) {
	t.Run("empty-dir", func(t *testing.T) {
		dir := t.TempDir()
		before := holderCutoverSnapshot(t, dir)
		if err := preflightHolderCutover(nil, dir); err != nil {
			t.Fatalf("empty dashboard: %v", err)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("empty preflight changed tree:\nbefore %v\nafter  %v", before, after)
		}
		if err := preflightHolderCutover(context.Background(), ""); err == nil {
			t.Fatal("empty dir accepted")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := preflightHolderCutover(canceled, dir); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled preflight = %v", err)
		}
	})
	t.Run("valid-full-state", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverValidAssociation(t, dir, "lead1")
		holderCutoverWriteHostedExec(t, dir, execjob.HostedExited)
		before := holderCutoverSnapshot(t, dir)
		if err := preflightHolderCutover(context.Background(), dir); err != nil {
			t.Fatalf("valid preflight: %v", err)
		}
		if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("valid preflight changed tree:\nbefore %v\nafter  %v", before, after)
		}
		if _, err := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(err) {
			t.Fatalf("valid preflight created metadata database: %v", err)
		}
	})
	t.Run("failure-order-and-no-side-effects", func(t *testing.T) {
		dir := t.TempDir()
		holderCutoverWriteFile(t, filepath.Join(dir, "holders", "holder.json"), "{}")
		holderCutoverWriteFile(t, filepath.Join(dir, "holders-go", "unexpected"), "x")
		holderCutoverWriteSession(t, dir, "alpha",
			holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "turn_open": true}),
			holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": "2026-12-01T00:00:01Z"}))
		holderCutoverWriteHostedExec(t, dir, execjob.HostedRunning)

		checkUnchanged := func(name string, before map[string]string, err error) {
			t.Helper()
			if after := holderCutoverSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("%s changed tree:\nbefore %v\nafter  %v", name, before, after)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !os.IsNotExist(statErr) {
				t.Fatalf("%s created metadata database: %v", name, statErr)
			}
			_ = err
		}
		before := holderCutoverSnapshot(t, dir)
		err := preflightHolderCutover(context.Background(), dir)
		holderCutoverRequireError(t, err, "legacy holders")
		checkUnchanged("legacy failure", before, err)

		if err := os.Remove(filepath.Join(dir, "holders", "holder.json")); err != nil {
			t.Fatal(err)
		}
		before = holderCutoverSnapshot(t, dir)
		err = preflightHolderCutover(context.Background(), dir)
		holderCutoverRequireError(t, err, "Go holders")
		checkUnchanged("Go holder failure", before, err)

		if err := os.Remove(filepath.Join(dir, "holders-go", "unexpected")); err != nil {
			t.Fatal(err)
		}
		before = holderCutoverSnapshot(t, dir)
		err = preflightHolderCutover(context.Background(), dir)
		holderCutoverRequireError(t, err, "records")
		holderCutoverRequireError(t, err, "unresolved turn state")
		checkUnchanged("record failure", before, err)

		if err := os.RemoveAll(filepath.Join(dir, sessionsDirName)); err != nil {
			t.Fatal(err)
		}
		before = holderCutoverSnapshot(t, dir)
		err = preflightHolderCutover(context.Background(), dir)
		holderCutoverRequireError(t, err, "hosted exec")
		holderCutoverRequireError(t, err, "unresolved running holder association")
		checkUnchanged("hosted exec failure", before, err)
	})
}
