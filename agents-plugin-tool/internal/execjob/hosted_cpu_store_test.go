package execjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedCPUStoreV1MigrationAndOldWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exec.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(hostedStoreSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	// A schema-1 writer supplies only the original required columns.
	const oldInsert = `INSERT INTO exec_jobs (id,legacy,owner,gen,tool,root,cwd,argv,command,shell,holder_id,pid,state,exit_code,signal,error,started_at,ended_at,notify,notice,stdin_bytes,written_combined,written_stdout,written_stderr,tail_combined,tail_stdout,tail_stderr) VALUES ('exec_old',0,'lead',3,'exec.run','/repo','/repo','["fixture"]','','','h',1,'running',NULL,NULL,'',1,0,0,'',0,0,0,0,NULL,NULL,NULL)`
	if _, err = db.Exec(oldInsert); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s := hostedStoreTestOpen(t, path)
	var version int
	if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	columns, err := s.db.Query("PRAGMA table_info(exec_jobs)")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for columns.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def sql.NullString
		if err := columns.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			t.Fatal(err)
		}
		switch name {
		case "cpu_time_ns", "cpu_demoted", "exec_locked_available":
			found[name] = true
			if typ != "INTEGER" || notnull != 1 || !def.Valid || def.String != "0" {
				t.Fatalf("column %s type=%s null=%d default=%+v", name, typ, notnull, def)
			}
		}
	}
	if err := columns.Err(); err != nil {
		t.Fatal(err)
	}
	if err := columns.Close(); err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 {
		t.Fatalf("columns=%v", found)
	}

	rows, err := s.Load()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	row := rows[0]
	if row.CPUAdvisory != (cpubudget.Advisory{}) || row.ExecLockedAvailable {
		t.Fatalf("old defaults=%+v", row)
	}
	row.CPUAdvisory = cpubudget.Advisory{CPUTime: 23456789012, Demoted: true}
	row.ExecLockedAvailable = true
	row.Tails[StreamCombined] = []byte("retained output")
	if err = s.Put(row); err != nil {
		t.Fatal(err)
	}
	meta := row
	meta.Tails = [3][]byte{}
	meta.CPUAdvisory.CPUTime++
	if err = s.PutMeta(meta); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE exec_jobs SET state=?, ended_at=? WHERE id=?", HostedExited, 3000, row.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := hostedStoreTestOpen(t, path)
	rows, err = reopened.Load()
	if err != nil || len(rows) != 1 || rows[0].CPUAdvisory != meta.CPUAdvisory || !rows[0].ExecLockedAvailable || rows[0].State != HostedExited || !reflect.DeepEqual(rows[0].Tails, row.Tails) {
		t.Fatalf("old writer/reopen=%+v err=%v", rows, err)
	}
	metas, err := reopened.LoadMeta()
	if err != nil || len(metas) != 1 || metas[0].CPUAdvisory != meta.CPUAdvisory || !metas[0].ExecLockedAvailable {
		t.Fatalf("metadata=%+v err=%v", metas, err)
	}
	for _, tail := range metas[0].Tails {
		if tail != nil {
			t.Fatal("metadata eagerly loaded output")
		}
	}
}

type hostedCPUStatusHolders struct {
	*fakeExecHolders
	advisory *cpubudget.Advisory
	replay   func(string)
}

func (h *hostedCPUStatusHolders) List() wsholder.Listing {
	list := h.fakeExecHolders.List()
	for i := range list.Holders {
		if list.Holders[i].Child != nil {
			list.Holders[i].Child.CPUAdvisory = h.advisory
		}
	}
	return list
}
func (h *hostedCPUStatusHolders) ReplayRestored(_ context.Context, id string) error {
	if h.replay != nil {
		h.replay(id)
	}
	return nil
}

func TestHostedCPURestoreUnlockedStatusAndReplay(t *testing.T) {
	for _, source := range []string{"status", "before_replay", "replay_exit", "persisted"} {
		t.Run(source, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "jobs.db")
			store := hostedStoreTestOpen(t, path)
			row := hostedStoreRunningRow("exec_cpu_restore", time.Now().UnixMilli())
			row.Owner, row.Gen = "lead", 3
			row.HolderID = "gc-0123456789abcdef0123456789abcdef-1"
			row.Tails[StreamStdout] = []byte("retained preview")
			row.Written[StreamStdout] = int64(len(row.Tails[StreamStdout]))
			advisory := cpubudget.Advisory{CPUTime: 24 * time.Second, Demoted: true}
			if source == "persisted" {
				row.CPUAdvisory = advisory
			}
			if err := store.Put(row); err != nil {
				t.Fatal(err)
			}
			holders := &hostedCPUStatusHolders{fakeExecHolders: newFakeExecHolders()}
			session, err := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: row.ID})
			if err != nil {
				t.Fatal(err)
			}
			holders.live[row.HolderID] = session
			holders.spawned[row.HolderID] = wsholder.SpawnSpec{}
			if source == "status" {
				holders.advisory = &advisory
			}
			var h *Hosted
			holders.replay = func(id string) {
				if source == "before_replay" {
					h.HolderEvent(id, wsholder.Event{Event: "cpu_advisory", CPUAdvisory: &advisory})
				}
				h.HolderEvent(id, wsholder.Event{Event: "exec_replay_begin"})
				if source == "replay_exit" {
					zero := 0
					h.HolderEvent(id, wsholder.Event{Event: "exit", ExitCode: &zero, CPUAdvisory: &advisory})
				}
				h.HolderEvent(id, wsholder.Event{Event: "exec_replay_done"})
			}
			h, err = NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), ExitDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			holders.sink = h
			h.Start()
			wstestutil.Wait(t, "CPU restore completed", func() (bool, string) {
				v, err := h.Get("lead", row.ID)
				return err == nil && v.CPUAdvisory == advisory, fmt.Sprintf("%+v %v", v, err)
			})
			v, err := h.Get("lead", row.ID)
			if err != nil || v.CPUAdvisory != advisory || v.LockDomain != "" || (source == "replay_exit" && v.State != HostedExited) {
				t.Fatalf("restored=%+v err=%v", v, err)
			}
			wstestutil.Wait(t, "recovered CPU metadata durable", func() (bool, string) {
				rows, err := store.LoadMeta()
				return err == nil && len(rows) == 1 && rows[0].CPUAdvisory == advisory, fmt.Sprintf("%+v %v", rows, err)
			})
			if source != "replay_exit" {
				tails, err := store.LoadTails(row.ID)
				if err != nil || string(tails[StreamStdout]) != "retained preview" {
					t.Fatalf("preview=%q err=%v", tails, err)
				}
			}
		})
	}
}

func TestHostedCPULazyMetadataPreservesPreview(t *testing.T) {
	raw := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "jobs.db"))
	row := hostedStoreRunningRow("exec_cpu_lazy", time.Now().UnixMilli())
	row.Owner, row.Gen = "lead", 3
	row.Tails[StreamStdout] = []byte("untouched preview")
	row.Written[StreamStdout] = int64(len(row.Tails[StreamStdout]))
	if err := raw.Put(row); err != nil {
		t.Fatal(err)
	}
	store := &countedHostedStore{SQLiteHostedStore: raw}
	holders := newFakeExecHolders()
	session, err := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: row.ID})
	if err != nil {
		t.Fatal(err)
	}
	holders.live[row.HolderID] = session
	holders.spawned[row.HolderID] = wsholder.SpawnSpec{}
	h, err := NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), ExitDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	holders.sink = h
	h.Start()
	if n := store.tails.Load(); n != 0 {
		t.Fatalf("startup loaded %d output tails", n)
	}
	advisory := cpubudget.Advisory{CPUTime: 23 * time.Second, Demoted: true}
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "cpu_advisory", CPUAdvisory: &advisory})
	if n := store.tails.Load(); n != 0 {
		t.Fatalf("metadata hydrated %d output tails", n)
	}
	metas, err := raw.LoadMeta()
	if err != nil || len(metas) != 1 || metas[0].CPUAdvisory != advisory {
		t.Fatalf("durable metadata=%+v err=%v", metas, err)
	}
	tails, err := raw.LoadTails(row.ID)
	if err != nil || !reflect.DeepEqual(tails, row.Tails) {
		t.Fatalf("metadata overwrote preview: %q err=%v", tails, err)
	}
}
