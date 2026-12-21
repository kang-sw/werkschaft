package execjob

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func hostedPreflightSnapshot(t *testing.T, dir string) map[string]string {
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
		desc := info.Mode().String() + " " + fmt.Sprint(info.Size())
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

func hostedPreflightRequireError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want containing %q", contains)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %v, want containing %q", err, contains)
	}
}

func hostedPreflightSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func hostedPreflightStore(t *testing.T, dir string) *SQLiteHostedStore {
	t.Helper()
	store, err := OpenHostedStore(filepath.Join(dir, hostedPreflightDBName))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func hostedPreflightWALHasStaleTail(t *testing.T, wal []byte) bool {
	t.Helper()
	if len(wal) < 32 {
		t.Fatal("WAL header truncated")
	}
	pageSize := binary.BigEndian.Uint32(wal[8:12])
	frameSize := 24 + int(pageSize)
	if (len(wal)-32)%frameSize != 0 {
		t.Fatalf("WAL size %d is not frame aligned", len(wal))
	}
	for off := 32; off < len(wal); off += frameSize {
		if string(wal[off+8:off+16]) != string(wal[16:24]) {
			return true
		}
	}
	return false
}

func hostedPreflightRow(id, state string) HostedJobRow {
	return HostedJobRow{
		ID: id, Owner: "reply-owner", Gen: 1, Tool: "exec.shell",
		Root: "/repo", Cwd: "/repo", Argv: []string{"true"}, HolderID: "holder-" + id,
		PID: 42, State: state, StartedAt: 1700000000000,
	}
}

func TestPreflightHostedExecMissingAndEmpty(t *testing.T) {
	// Missing state directory and missing database are empty and never created.
	missingDir := filepath.Join(t.TempDir(), "missing")
	if err := PreflightHostedExec(context.Background(), missingDir); err != nil {
		t.Fatalf("missing state dir: %v", err)
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("preflight created state directory: %v", err)
	}
	state := t.TempDir()
	before := hostedPreflightSnapshot(t, state)
	if err := PreflightHostedExec(nil, state); err != nil {
		t.Fatalf("missing database: %v", err)
	}
	if after := hostedPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("missing database changed:\nbefore %v\nafter  %v", before, after)
	}
	if err := PreflightHostedExec(context.Background(), ""); err == nil {
		t.Fatal("empty state dir accepted")
	}
	if err := PreflightHostedExecDB(context.Background(), ""); err == nil {
		t.Fatal("empty db path accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := PreflightHostedExec(canceled, state); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preflight = %v", err)
	}
}

func TestPreflightHostedExecCleanStoreAndStates(t *testing.T) {
	state := t.TempDir()
	store := hostedPreflightStore(t, state)
	for _, row := range []HostedJobRow{
		hostedPreflightRow("exec_exited", HostedExited),
		hostedPreflightRow("exec_stopped", HostedStopped),
		hostedPreflightRow("exec_failed", HostedFailed),
		hostedPreflightRow("exec_lost", HostedLost),
		hostedPreflightRow("exec_timeout", HostedTimedOut),
	} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before := hostedPreflightSnapshot(t, state)
	if err := PreflightHostedExec(context.Background(), state); err != nil {
		t.Fatalf("terminal store: %v", err)
	}
	if after := hostedPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("terminal preflight changed store:\nbefore %v\nafter  %v", before, after)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(filepath.Join(state, hostedPreflightDBName+suffix)); !os.IsNotExist(err) {
			t.Fatalf("read-only preflight created %s sidecar: %v", suffix, err)
		}
	}

	t.Run("running-row", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_running", HostedRunning)); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		before := hostedPreflightSnapshot(t, dir)
		err := PreflightHostedExec(context.Background(), dir)
		hostedPreflightRequireError(t, err, "unresolved running holder association")
		if !errors.Is(err, ErrCutoverRunning) {
			t.Fatalf("running refusal = %v, want ErrCutoverRunning", err)
		}
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("running refusal changed store:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("unknown-state", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_unknown", "mystery")); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		err := PreflightHostedExec(context.Background(), dir)
		hostedPreflightRequireError(t, err, "unknown job state")
	})
}

func TestPreflightHostedExecSchemaAndCorruption(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		contains string
	}{
		{"newer-schema", func(t *testing.T, dir string) {
			store := hostedPreflightStore(t, dir)
			if _, err := store.db.Exec(`PRAGMA user_version=2`); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}, "newer schema version"},
		{"unsupported-schema", func(t *testing.T, dir string) {
			store := hostedPreflightStore(t, dir)
			if _, err := store.db.Exec(`PRAGMA user_version=0`); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}, "unsupported schema version"},
		{"missing-table", func(t *testing.T, dir string) {
			store := hostedPreflightStore(t, dir)
			if _, err := store.db.Exec(`DROP TABLE exec_jobs`); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}, "missing exec_jobs table"},
		{"missing-column", func(t *testing.T, dir string) {
			store := hostedPreflightStore(t, dir)
			if _, err := store.db.Exec(`DROP TABLE exec_jobs`); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(`CREATE TABLE exec_jobs(id TEXT PRIMARY KEY)`); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}, "missing column state"},
		{"corrupt-database", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, hostedPreflightDBName), []byte("not a sqlite database"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			before := hostedPreflightSnapshot(t, dir)
			err := PreflightHostedExec(context.Background(), dir)
			hostedPreflightRequireError(t, err, tc.contains)
			if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("failure changed store:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

func TestPreflightHostedExecSidecarSafety(t *testing.T) {
	t.Run("sidecar-without-database", func(t *testing.T) {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, hostedPreflightDBName+suffix), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := hostedPreflightSnapshot(t, dir)
			err := PreflightHostedExec(context.Background(), dir)
			hostedPreflightRequireError(t, err, "sidecar exists without a database")
			if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("%s refusal changed tree:\nbefore %v\nafter  %v", suffix, before, after)
			}
		}
	})
	t.Run("non-empty-journal", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_done", HostedExited)); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, hostedPreflightDBName+"-journal"), []byte("rollback"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := hostedPreflightSnapshot(t, dir)
		err := PreflightHostedExec(context.Background(), dir)
		hostedPreflightRequireError(t, err, "non-empty rollback journal")
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("journal refusal changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("wal-without-shm", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_done", HostedExited)); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, hostedPreflightDBName+"-wal"), []byte("wal"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := PreflightHostedExec(context.Background(), dir)
		hostedPreflightRequireError(t, err, "WAL and SHM sidecars must exist together")
	})
	t.Run("symlinks", func(t *testing.T) {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			t.Run("suffix"+suffix, func(t *testing.T) {
				dir := t.TempDir()
				store := hostedPreflightStore(t, dir)
				if err := store.Put(hostedPreflightRow("exec_done", HostedExited)); err != nil {
					t.Fatal(err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, hostedPreflightDBName+suffix)
				if suffix == "" {
					target := filepath.Join(t.TempDir(), "real.db")
					if err := os.Rename(path, target); err != nil {
						t.Fatal(err)
					}
					hostedPreflightSymlink(t, target, path)
				} else {
					target := filepath.Join(t.TempDir(), "sidecar")
					if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
						t.Fatal(err)
					}
					hostedPreflightSymlink(t, target, path)
				}
				err := PreflightHostedExec(context.Background(), dir)
				hostedPreflightRequireError(t, err, "symbolic link")
			})
		}
	})
}

func TestPreflightHostedExecReadsPassiveRecycledWAL(t *testing.T) {
	dir := t.TempDir()
	store := hostedPreflightStore(t, dir)
	defer store.Close()
	if _, err := store.db.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if err := store.Put(hostedPreflightRow(fmt.Sprintf("exec_old_%d", i), HostedExited)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(hostedPreflightRow("exec_after_recycle", HostedExited)); err != nil {
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(filepath.Join(dir, hostedPreflightDBName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	if !hostedPreflightWALHasStaleTail(t, walBytes) {
		t.Fatal("fixture WAL has no stale recycled tail")
	}
	before := hostedPreflightSnapshot(t, dir)
	if err := PreflightHostedExec(context.Background(), dir); err != nil {
		t.Fatalf("preflight over recycled WAL: %v", err)
	}
	if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("recycled WAL preflight changed store:\nbefore %v\nafter  %v", before, after)
	}
}

func TestPreflightHostedExecSeesUncheckpointedWAL(t *testing.T) {
	t.Run("terminal-visible", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_terminal", HostedExited)); err != nil {
			t.Fatal(err)
		}
		// Keep the writer open so the committed row remains in the WAL.
		if _, err := os.Stat(filepath.Join(dir, hostedPreflightDBName+"-wal")); err != nil {
			t.Fatalf("expected live WAL sidecar: %v", err)
		}
		before := hostedPreflightSnapshot(t, dir)
		if err := PreflightHostedExec(context.Background(), dir); err != nil {
			t.Fatalf("preflight over live WAL: %v", err)
		}
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("live WAL preflight changed store:\nbefore %v\nafter  %v", before, after)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("running-visible", func(t *testing.T) {
		dir := t.TempDir()
		store := hostedPreflightStore(t, dir)
		if err := store.Put(hostedPreflightRow("exec_live_running", HostedRunning)); err != nil {
			t.Fatal(err)
		}
		before := hostedPreflightSnapshot(t, dir)
		err := PreflightHostedExec(context.Background(), dir)
		hostedPreflightRequireError(t, err, "unresolved running holder association")
		if !errors.Is(err, ErrCutoverRunning) {
			t.Fatalf("live WAL running refusal = %v, want ErrCutoverRunning", err)
		}
		if after := hostedPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("live WAL refusal changed store:\nbefore %v\nafter  %v", before, after)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	})
}
