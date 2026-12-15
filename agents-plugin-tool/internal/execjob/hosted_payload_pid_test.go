package execjob

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The shared fake supplies holder lifecycle; this wrapper supplies admission
// status and the attachment-swap boundary independently of live audit events.
type payloadPIDHolders struct {
	*fakeExecHolders
	payload  atomic.Int64
	childPID atomic.Int64
	replay   func(string)
}

func (f *payloadPIDHolders) List() wsholder.Listing {
	l := f.fakeExecHolders.List()
	for i := range l.Holders {
		if c := l.Holders[i].Child; c != nil {
			c.PayloadPID = int(f.payload.Load())
			c.PID = int(f.childPID.Load())
		}
	}
	return l
}
func (f *payloadPIDHolders) ReplayRestored(_ context.Context, id string) error {
	if f.replay != nil {
		f.replay(id)
	}
	return nil
}

type payloadPIDStore struct {
	*SQLiteHostedStore
	full, meta atomic.Int64
}

func (s *payloadPIDStore) Put(r HostedJobRow) error { s.full.Add(1); return s.SQLiteHostedStore.Put(r) }
func (s *payloadPIDStore) PutMeta(r HostedJobRow) error {
	s.meta.Add(1)
	return s.SQLiteHostedStore.PutMeta(r)
}

type payloadPIDFixture struct {
	t       *testing.T
	path    string
	row     HostedJobRow
	holders *payloadPIDHolders
	store   *payloadPIDStore
	h       *Hosted
}

func newPayloadPIDFixture(t *testing.T, pid int, finished bool) *payloadPIDFixture {
	t.Helper()
	f := &payloadPIDFixture{t: t, path: filepath.Join(t.TempDir(), "exec.db"), holders: &payloadPIDHolders{fakeExecHolders: newFakeExecHolders()}}
	f.row = hostedStoreRunningRow("exec_payload-pid-test", time.Now().UnixMilli())
	f.row.Owner, f.row.Gen = "lead", 3
	f.row.HolderID, f.row.LockDomain = "gc-0123456789abcdef0123456789abcdef-1", "local"
	f.row.PayloadPID = pid
	f.row.Tails[StreamStdout] = []byte("durable preview")
	f.row.Written[StreamStdout] = int64(len(f.row.Tails[StreamStdout]))
	if finished {
		code := 0
		f.row.State, f.row.ExitCode, f.row.EndedAt = HostedExited, &code, time.Now().UnixMilli()
	}
	s := hostedStoreTestOpen(t, f.path)
	if err := s.Put(f.row); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	session, err := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: f.row.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.holders.live[f.row.HolderID] = session
	f.holders.spawned[f.row.HolderID] = wsholder.SpawnSpec{}
	f.holders.replay = func(id string) {
		f.h.HolderEvent(id, wsholder.Event{Event: "exec_replay_begin"})
		f.h.HolderEvent(id, wsholder.Event{Event: "exec_replay_done"})
	}
	t.Cleanup(func() {
		if f.h != nil {
			_ = f.h.Close()
		}
	})
	return f
}
func (f *payloadPIDFixture) open() {
	f.t.Helper()
	s, err := OpenHostedStore(f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	f.store = &payloadPIDStore{SQLiteHostedStore: s}
	h, err := NewHosted(HostedOptions{Holders: f.holders, Store: f.store, Sessions: newFakeExecSessions(), ExitDir: filepath.Dir(f.path), RetireRetryMin: time.Millisecond, RetireRetryMax: 4 * time.Millisecond})
	if err != nil {
		_ = s.Close()
		f.t.Fatal(err)
	}
	f.h = h
	f.holders.mu.Lock()
	f.holders.sink = h
	f.holders.mu.Unlock()
}
func (f *payloadPIDFixture) restart() {
	f.t.Helper()
	if err := f.h.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
	f.h.Start()
}
func (f *payloadPIDFixture) assertPID(pid int) {
	f.t.Helper()
	v, err := f.h.Get("lead", f.row.ID)
	if err != nil || v.PayloadPID != pid {
		f.t.Fatalf("view=%+v err=%v want payload=%d", v, err, pid)
	}
	if v.State == HostedRunning && v.PID != f.row.PID {
		f.t.Fatalf("holder PID = %d, want %d independent of payload %d", v.PID, f.row.PID, pid)
	}
	wstestutil.Wait(f.t, "payload persisted", func() (bool, string) {
		rows, err := f.store.LoadMeta()
		if err != nil {
			return false, err.Error()
		}
		for _, r := range rows {
			if r.ID == f.row.ID {
				return r.PayloadPID == pid, fmt.Sprintf("payload=%d", r.PayloadPID)
			}
		}
		return false, "row missing"
	})
}
func (f *payloadPIDFixture) write() {
	f.t.Helper()
	if _, err := f.h.Write("lead", f.row.ID, []byte("queued input"), false); err != nil {
		f.t.Fatal(err)
	}
}

func TestHostedPayloadPIDLiveMetadata(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	f.open()
	f.h.Start()
	f.write()
	full, meta := f.store.full.Load(), f.store.meta.Load()
	f.h.HolderEvent(f.row.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 4321})
	f.assertPID(4321)
	if n := f.store.meta.Load() - meta; n != 1 {
		t.Fatalf("metadata writes=%d", n)
	}
	for _, pid := range []int{4321, 0, -1} {
		f.h.HolderEvent(f.row.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: pid})
	}
	if f.store.meta.Load() != meta+1 || f.store.full.Load() != full {
		t.Fatal("duplicate admission rewrote metadata or preview")
	}
	tails, err := f.store.LoadTails(f.row.ID)
	if err != nil || string(tails[StreamStdout]) != "durable preview" {
		t.Fatalf("preview=%q err=%v", tails[StreamStdout], err)
	}
	f.write()
	f.restart()
	f.assertPID(4321)
	f.write()
}
func TestHostedPayloadPIDAdmittedBeforeRestart(t *testing.T) {
	for _, finished := range []bool{false, true} {
		t.Run(fmt.Sprintf("finished=%v", finished), func(t *testing.T) {
			f := newPayloadPIDFixture(t, 4321, finished)
			f.open()
			f.h.Start()
			f.assertPID(4321)
			f.restart()
			f.assertPID(4321)
			v, err := f.h.Get("lead", f.row.ID)
			if err != nil || (v.State == HostedExited) != finished {
				t.Fatalf("restored=%+v err=%v", v, err)
			}
		})
	}
}
func TestHostedPayloadPIDDisconnectedAdmissionFromStatus(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	// Admission had no subscriber: List is the only source of its identity.
	f.holders.payload.Store(4321)
	f.open()
	f.h.Start()
	f.assertPID(4321)
	f.restart()
	f.assertPID(4321)
}
func TestHostedPayloadPIDQueuedAcrossRestart(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	f.open()
	f.h.Start()
	f.write()
	f.restart()
	f.assertPID(0)
	f.write()
	f.h.HolderEvent(f.row.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 4321})
	f.assertPID(4321)
	f.write()
	f.restart()
	f.assertPID(4321)
}
func TestHostedPayloadPIDDuringRecovery(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	f.open()
	// No replay has begun; admission must still persist.
	f.h.HolderEvent(f.row.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 4321})
	f.assertPID(4321)
	f.h.Start()
	f.assertPID(4321)
	f.restart()
	f.assertPID(4321)
}
func TestHostedPayloadPIDPostListSwapBufferedExit(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	f.holders.replay = func(id string) {
		// List saw zero and the audit event was lost during attachment swap.
		f.holders.payload.Store(4321)
		f.h.HolderEvent(id, wsholder.Event{Event: "exec_replay_begin"})
		code := 7
		f.h.HolderEvent(id, wsholder.Event{Event: "exit", ExitCode: &code})
		v, err := f.h.Get("lead", f.row.ID)
		if err != nil || v.State != HostedRunning {
			t.Fatalf("exit not buffered: %+v %v", v, err)
		}
		f.h.HolderEvent(id, wsholder.Event{Event: "exec_replay_done", PayloadPID: 4321})
	}
	f.open()
	f.h.Start()
	f.assertPID(4321)
	v, err := f.h.Get("lead", f.row.ID)
	if err != nil || v.State != HostedExited || v.ExitCode == nil || *v.ExitCode != 7 {
		t.Fatalf("exit=%+v err=%v", v, err)
	}
	f.restart()
	f.assertPID(4321)
}
func TestHostedPayloadPIDIncompleteCensusRetry(t *testing.T) {
	f := newPayloadPIDFixture(t, 0, false)
	session := f.holders.live[f.row.HolderID]
	delete(f.holders.live, f.row.HolderID)
	f.holders.incomplete = true
	f.open()
	f.h.Start()
	f.assertPID(0)
	f.holders.mu.Lock()
	f.holders.onScan = func() {
		f.holders.mu.Lock()
		defer f.holders.mu.Unlock()
		f.holders.live[f.row.HolderID] = session
		f.holders.incomplete = false
		f.holders.payload.Store(4321)
	}
	f.holders.mu.Unlock()
	wstestutil.Wait(t, "reconcile admission", func() (bool, string) {
		v, err := f.h.Get("lead", f.row.ID)
		return err == nil && v.PayloadPID == 4321, fmt.Sprintf("view=%+v err=%v", v, err)
	})
	f.assertPID(4321)
	f.restart()
	f.assertPID(4321)
}

// Model a crash after the admission event persists but before Spawn hands its
// result to the launcher. The reopened store must recover stdin readiness.
func TestHostedPayloadPIDAdmissionBeforeSpawnHandoff(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%v", retry), func(t *testing.T) {
			f := newPayloadPIDFixture(t, 0, false)
			s := hostedStoreTestOpen(t, f.path)
			f.row.PID = 0
			if err := s.Put(f.row); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			f.open()
			f.h.HolderEvent(f.row.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 4321})
			f.assertPID(4321)
			if err := f.h.Close(); err != nil {
				t.Fatal(err)
			}
			f.holders.payload.Store(4321)
			f.holders.childPID.Store(4242)
			session := f.holders.live[f.row.HolderID]
			if retry {
				delete(f.holders.live, f.row.HolderID)
				f.holders.incomplete = true
			}
			f.open()
			f.h.Start()
			if retry {
				f.holders.mu.Lock()
				f.holders.onScan = func() {
					f.holders.mu.Lock()
					defer f.holders.mu.Unlock()
					f.holders.live[f.row.HolderID] = session
					f.holders.incomplete = false
				}
				f.holders.mu.Unlock()
			}
			wstestutil.Wait(t, "both identities persisted", func() (bool, string) {
				rows, err := f.store.LoadMeta()
				if err != nil {
					return false, err.Error()
				}
				for _, r := range rows {
					if r.ID == f.row.ID {
						return r.PID == 4242 && r.PayloadPID == 4321, fmt.Sprintf("row=%+v", r)
					}
				}
				return false, "missing row"
			})
			f.row.PID = 4242
			f.assertPID(4321)
			f.write()
			if n := f.store.meta.Load(); n != 1 {
				t.Fatalf("recovery writes=%d, want 1", n)
			}
			f.holders.childPID.Store(9999)
			f.restart()
			f.assertPID(4321)
			f.write()
		})
	}
}

// Restore without Start: no replay or remote wake may supply admission state.
func TestHostedPayloadPIDRestoredRemoteHoldLockView(t *testing.T) {
	for _, pid := range []int{0, 4321} {
		t.Run(fmt.Sprintf("payload=%d", pid), func(t *testing.T) {
			f := newPayloadPIDFixture(t, pid, false)
			f.row.LockProfile, f.row.LockMode, f.row.LockLane = "build", "hold", "heavy"
			s := hostedStoreTestOpen(t, f.path)
			if err := s.Put(f.row); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			f.open()
			for _, state := range []string{"default", "missing", "queued", "running", "syncing", "fetching", "done", "stopped"} {
				var projector LockProjector
				position := 0
				switch state {
				case "default":
				case "queued":
					projector, position = &testLockProjector{}, 2
				default:
					projector = &outcomeProjector{state: state}
				}
				f.h.opts.Locks = projector
				v, err := f.h.Get("lead", f.row.ID)
				want := state
				if state == "default" || state == "missing" {
					want = "queued"
				}
				if pid > 0 && want == "queued" {
					want, position = "running", 0
				}
				if err != nil || v.LockState != want || v.QueuePosition != position || v.PayloadPID != pid || v.PID != f.row.PID {
					t.Fatalf("projector=%s view=%+v err=%v want state=%s position=%d", state, v, err, want, position)
				}
			}
			rows, err := f.store.LoadMeta()
			if err != nil || len(rows) != 1 || rows[0].PayloadPID != pid || f.store.meta.Load() != 0 {
				t.Fatalf("view changed durable identity: rows=%+v err=%v writes=%d", rows, err, f.store.meta.Load())
			}
		})
	}
}
