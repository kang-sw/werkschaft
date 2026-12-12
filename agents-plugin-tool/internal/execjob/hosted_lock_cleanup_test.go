package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"time"
)

func TestHostedRemoteCleanupProofWritesOnlyAtTerminalOrLateAck(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "before_exit", true: "after_exit"}[late], func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
			if err != nil {
				t.Fatal(err)
			}
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "remote", "build", "builder"
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()
			raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
			if late {
				fx.holders.exit(v.HolderID, 0)
			}
			before := cleanupPutCount(fx.store)
			if err = fx.h.RecordRemoteCleanup("builder", "build", "remote", raw); err != nil {
				t.Fatal(err)
			}
			if !late && cleanupPutCount(fx.store) != before {
				t.Fatal("running proof caused extra I/O")
			}
			if !late {
				fx.holders.exit(v.HolderID, 0)
			}
			row, ok := fx.store.row(v.ID)
			if !ok || row.RemoteCleanupState != RemoteCleanupAcked {
				t.Fatalf("row=%+v", row)
			}
			before = cleanupPutCount(fx.store)
			if err = fx.h.RecordRemoteCleanup("builder", "build", "remote", raw); err != nil {
				t.Fatal(err)
			}
			if cleanupPutCount(fx.store) != before {
				t.Fatal("duplicate ack wrote unchanged state")
			}
			if got := fx.h.LockSurvivors(); len(got) != 0 {
				t.Fatalf("survivors=%+v", got)
			}
		})
	}
}

func TestHostedPreSpawnRemoteRejectionKeepsDurableProof(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	req := HostedLaunch{Async: true}
	req.Lock = &LockSpec{Profile: "builder", Lane: "build"}
	fx.h.opts.LockBinary = "/native/ws-mcp"
	req.BindJob = func(string) error { return errors.New("reject before holder launch") }
	v, err := fx.launch(context.Background(), nil, req)
	if err == nil || v.ID == "" {
		t.Fatalf("view=%+v err=%v", v, err)
	}
	row, ok := fx.store.row(v.ID)
	if !ok || !row.RemoteCleanupProven() || row.RemoteCleanupState != RemoteCleanupNeverStarted {
		t.Fatalf("row=%+v", row)
	}
	if got := fx.h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("survivors=%+v", got)
	}
}

func TestHostedRemoteCleanupRequiresExactIdentityAndRecognizedProof(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "remote", "build", "builder"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	fx.holders.exit(v.HolderID, 0)
	for _, input := range []struct{ profile, lane, domain, raw string }{
		{"other", "build", "remote", `{"cleanup_acknowledged":true}`},
		{"builder", "other", "remote", `{"cleanup_acknowledged":true}`},
		{"builder", "build", "other", `{"cleanup_acknowledged":true}`},
		{"builder", "build", "remote", `{"cleanup_acknowledged":false,"cleanup_state":"unknown"}`},
	} {
		if err = fx.h.RecordRemoteCleanup(input.profile, input.lane, input.domain, json.RawMessage(input.raw)); err != nil {
			t.Fatal(err)
		}
		if row, _ := fx.store.row(v.ID); row.RemoteCleanupState != "" {
			t.Fatalf("invalid proof accepted: %+v", row)
		}
		if got := fx.h.LockSurvivors(); len(got) != 1 {
			t.Fatalf("unproven survivors=%+v", got)
		}
	}
}

// Legacy schema rows receive an empty default rather than inferred cleanup.
func TestHostedRemoteCleanupColumnDefaultsToUnproven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	s, err := OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	row := HostedJobRow{ID: "legacy", Owner: "lead", Argv: []string{"payload"}, State: HostedLost,
		LockDomain: "remote", LockLane: "build", LockProfile: "builder"}
	if err = s.Put(row); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("ALTER TABLE exec_jobs DROP COLUMN remote_cleanup_state"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.Load()
	if err != nil || len(rows) != 1 || rows[0].RemoteCleanupState != "" {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func cleanupPutCount(s *memHostedStore) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.puts
}

func TestHostedRemoteCleanupFailedWriteStaysUnprovenAndRetries(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "remote", "build", "builder"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	fx.holders.exit(v.HolderID, 0)
	fx.store.beforePut = func(row HostedJobRow) {
		if row.RemoteCleanupState == RemoteCleanupAcked {
			if got := fx.h.LockSurvivors(); len(got) != 1 {
				t.Errorf("proof visible before durable write: %+v", got)
			}
		}
	}
	fx.store.mu.Lock()
	fx.store.failPut = func(HostedJobRow) bool { return true }
	fx.store.mu.Unlock()
	raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
	if err = fx.h.RecordRemoteCleanup("builder", "build", "remote", raw); err == nil {
		t.Fatal("failed store accepted")
	}
	if got := fx.h.LockSurvivors(); len(got) != 1 {
		t.Fatalf("failed store lost survivor: %+v", got)
	}
	fx.store.mu.Lock()
	fx.store.failPut = nil
	fx.store.mu.Unlock()
	if err = fx.h.RecordRemoteCleanup("builder", "build", "remote", raw); err != nil {
		t.Fatal(err)
	}
	if got := fx.h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("retried proof not published: %+v", got)
	}
	if row, _ := fx.store.row(v.ID); row.RemoteCleanupState != RemoteCleanupAcked {
		t.Fatalf("proof not stored: %+v", row)
	}
}
