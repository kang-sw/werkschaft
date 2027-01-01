package execjob

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func coldInventoryCheck(t *testing.T, s *SQLiteColdOutputStore, want int64) {
	t.Helper()
	if got := s.retainedColdBytes(); got != want {
		t.Fatalf("retained bytes=%d, want %d", got, want)
	}
	var stored int64
	coldCheck(t, s.db.QueryRow(`SELECT COALESCE(SUM(size),0) FROM exec_output_chunks`).Scan(&stored))
	if stored != want {
		t.Fatalf("stored bytes=%d, want %d", stored, want)
	}
}

func TestColdInventoryMutations(t *testing.T) {
	s, _, _ := coldFixture(t)
	coldInventoryCheck(t, s, 0)
	a := coldTestChunk("a", 0, bytes.Repeat([]byte("x"), 4096))
	b := coldTestChunk("a", coldChunkBytes, []byte("tail"))
	c := coldTestChunk("b", 0, []byte("other"))
	coldCheck(t, s.PutChunks([]ColdChunk{a, b, c}))
	coldInventoryCheck(t, s, 4105)
	loaded, ok, err := s.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, err)
	if !ok || loaded.Meta.CompressedSize >= loaded.Meta.Size {
		t.Fatal("fixture must distinguish uncompressed bytes from compressed size")
	}
	// Each replacement sees preceding writes to the same key in this batch.
	a = coldTestChunk("a", 0, []byte("short"))
	coldCheck(t, s.PutChunks([]ColdChunk{a, coldTestChunk("a", 0, []byte("replacement")), a}))
	coldInventoryCheck(t, s, 14)
	coldCheck(t, s.PutChunks(nil))
	coldCheck(t, s.TouchJobs([]string{"a", "b", "missing"}, 123))
	coldInventoryCheck(t, s, 14)
	coldCheck(t, s.DeleteChunk(b.Meta.ChunkKey))
	coldInventoryCheck(t, s, 10)
	coldCheck(t, s.DeleteChunk(b.Meta.ChunkKey))
	coldCheck(t, s.DeleteChunk(ChunkKey{"missing", 0}))
	coldInventoryCheck(t, s, 10)
	coldCheck(t, s.DeleteJobs([]string{"a", "a", "missing"}))
	coldInventoryCheck(t, s, 5)
	coldCheck(t, s.DeleteJobs([]string{"b", "b"}))
	coldInventoryCheck(t, s, 0)
}

func TestColdInventoryRollbackAndRetry(t *testing.T) {
	s, _, _ := coldFixture(t)
	a := coldTestChunk("a", 0, []byte("original"))
	b := coldTestChunk("b", 0, []byte("keep"))
	coldCheck(t, s.PutChunks([]ColdChunk{a, b}))
	if err := s.PutChunks([]ColdChunk{coldTestChunk("a", 0, []byte("replacement")), coldTestChunk("bad", 0, nil)}); err == nil {
		t.Fatal("accepted invalid second chunk")
	}
	coldInventoryCheck(t, s, 12)
	loaded, ok, err := s.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, err)
	if !ok || string(loaded.Records[0].Data) != "original" {
		t.Fatal("rolled-back replacement changed payload")
	}
	_, err = s.db.Exec(`CREATE TEMP TRIGGER reject_b BEFORE DELETE ON exec_output_chunks WHEN OLD.job_id='b' BEGIN SELECT RAISE(ABORT,'fixture delete rejected'); END`)
	coldCheck(t, err)
	if err := s.DeleteJobs([]string{"a", "b"}); err == nil {
		t.Fatal("delete trigger did not abort batch")
	}
	coldInventoryCheck(t, s, 12)
	_, err = s.db.Exec(`DROP TRIGGER reject_b`)
	coldCheck(t, err)
	aborted := errors.New("fixture rollback")
	// Exercise a rolled-back delta and a fresh retry delta on real transactions.
	s.mu.Lock()
	err = s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		if err := deleteColdChunks(tx, delta, `job_id=?`, "a"); err != nil {
			return err
		}
		if got := s.retainedColdBytes(); got != 12 {
			t.Errorf("uncommitted deletion published %d bytes", got)
		}
		return aborted
	})
	s.mu.Unlock()
	if !errors.Is(err, aborted) {
		t.Fatalf("rollback error=%v", err)
	}
	coldInventoryCheck(t, s, 12)
	attempts := 0
	s.mu.Lock()
	err = s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		attempts++
		if err := deleteColdChunks(tx, delta, `job_id=?`, "a"); err != nil {
			return err
		}
		if got := s.retainedColdBytes(); got != 12 {
			t.Errorf("transaction attempt %d published %d bytes before commit", attempts, got)
		}
		if attempts == 1 {
			return errors.New("SQLITE_BUSY")
		}
		return nil
	})
	s.mu.Unlock()
	coldCheck(t, err)
	if attempts != 2 {
		t.Fatalf("attempts=%d, want 2", attempts)
	}
	coldInventoryCheck(t, s, 4)
}

func TestColdInventoryGCPartialFailure(t *testing.T) {
	s, _, _ := coldFixture(t)
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("orphan", 0, []byte("orphan")), coldTestChunk("kept", 0, []byte("retained"))}))
	_, err := s.db.Exec(`CREATE TEMP TRIGGER reject_kept BEFORE DELETE ON exec_output_chunks WHEN OLD.job_id='kept' BEGIN SELECT RAISE(ABORT,'fixture capacity delete rejected'); END`)
	coldCheck(t, err)
	result, err := s.GC(ColdGCPolicy{Live: map[string]struct{}{"kept": {}}, Cap: 1, LowWater: 1})
	if err == nil || !strings.Contains(err.Error(), "fixture capacity delete rejected") {
		t.Fatalf("GC error=%v", err)
	}
	if !reflect.DeepEqual(result.DroppedJobs, []string{"orphan"}) {
		t.Fatalf("committed GC deletions=%+v", result)
	}
	coldInventoryCheck(t, s, 8)
	_, err = s.db.Exec(`DROP TRIGGER reject_kept`)
	coldCheck(t, err)
	_, err = s.GC(ColdGCPolicy{Live: map[string]struct{}{}})
	coldCheck(t, err)
	coldInventoryCheck(t, s, 0)
}

func TestColdInventorySeedFailureIsNonfatal(t *testing.T) {
	s, _, path := coldFixture(t)
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("a", 0, []byte("a")), coldTestChunk("b", 0, []byte("b"))}))
	// Only the diagnostic SUM overflows; schema and payloads remain readable.
	_, err := s.db.Exec(`UPDATE exec_output_chunks SET size=?`, int64(math.MaxInt64))
	coldCheck(t, err)
	coldCheck(t, s.Close())
	var logs []string
	reopened, err := OpenColdOutputStore(path, ColdStoreOptions{Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	coldCheck(t, err)
	defer reopened.Close()
	if len(logs) != 1 || !strings.Contains(logs[0], "overflow") {
		t.Fatalf("seed failure diagnostics=%q", logs)
	}
	if got := reopened.retainedColdBytes(); got != 0 {
		t.Fatalf("unavailable seed=%d", got)
	}
	chunk, ok, err := reopened.LoadChunk(ChunkKey{"a", 0})
	coldCheck(t, err)
	if !ok || string(chunk.Records[0].Data) != "a" {
		t.Fatal("seed failure disabled cold reads")
	}
	if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("diagnostic failure quarantined store: %v", err)
	}
	coldCheck(t, reopened.PutChunks([]ColdChunk{coldTestChunk("new", 0, []byte("usable"))}))
	coldCheck(t, reopened.DeleteChunk(ChunkKey{"a", 0}))
	coldCheck(t, reopened.DeleteJobs([]string{"b"}))
	if got := reopened.retainedColdBytes(); got != 0 || len(logs) != 1 {
		t.Fatalf("unavailable total=%d diagnostics=%q", got, logs)
	}
	chunk, ok, err = reopened.LoadChunk(ChunkKey{"new", 0})
	coldCheck(t, err)
	if !ok || string(chunk.Records[0].Data) != "usable" {
		t.Fatal("seed failure disabled cold writes")
	}
	coldCheck(t, reopened.Close())
	recovered, err := OpenColdOutputStore(path, ColdStoreOptions{})
	coldCheck(t, err)
	defer recovered.Close()
	coldInventoryCheck(t, recovered, 6)
}

func TestColdInventoryRestoreBeforeHydration(t *testing.T) {
	s, _, path := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: -1})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEADtail"))
	r.Seal(j)
	r.CloseCold()
	coldCheck(t, s.Close())
	reopened, err := OpenColdOutputStore(path, ColdStoreOptions{})
	coldCheck(t, err)
	t.Cleanup(func() { reopened.Close() })
	coldInventoryCheck(t, reopened, 8)
	hydrations := 0
	r2 := spillRings(t, reopened, RingOptions{RAMBytes: -1, Hydrate: func(id string) (ColdHydration, error) {
		hydrations++
		metas, err := reopened.ChunkMetas(id)
		return ColdHydration{Metas: metas}, err
	}})
	k := r2.NewRestoredJob("job", [3]int64{8, 8, 0})
	if k.hydrated || k.head != nil || k.roll != nil || hydrations != 0 || r2.committedBytes != 0 {
		t.Fatal("restored job eagerly hydrated or charged cumulative puts")
	}
	k.TailResident(StreamCombined, 100)
	coldInventoryCheck(t, reopened, 8)
	if hydrations != 0 {
		t.Fatal("inventory required hydration")
	}
	if got := k.Tail(StreamCombined, 100); string(got.Data) != "HEADtail" || hydrations != 1 {
		t.Fatalf("lazy payload=%q hydrations=%d", got.Data, hydrations)
	}
	r2.Flush()
	coldInventoryCheck(t, reopened, 8)
}

func TestColdInventoryResumeDeleteOrdering(t *testing.T) {
	for _, gcFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("gc-first=%t", gcFirst), func(t *testing.T) {
			s, _, path := coldFixture(t)
			r := spillRings(t, s, RingOptions{RAMBytes: -1, TailChunks: 8})
			j := r.NewJob("job")
			r.Append(j, StreamStdout, []byte("HEAD1111222233334444"))
			r.Seal(j)
			r.CloseCold()
			coldCheck(t, s.Close())
			reopened, err := OpenColdOutputStore(path, ColdStoreOptions{})
			coldCheck(t, err)
			t.Cleanup(func() { reopened.Close() })
			coldInventoryCheck(t, reopened, 20)
			metas, err := reopened.ChunkMetas("job")
			coldCheck(t, err)
			r2 := spillRings(t, reopened, RingOptions{RAMBytes: -1})
			entered, gate := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			t.Cleanup(release)
			r2.writer.enqueue(&spillOp{run: func(ColdOutputStore) error {
				close(entered)
				<-gate
				return nil
			}})
			wstestutil.WaitSignal(t, "writer parked before resume deletes", entered)
			r2.ResumeJob("job", [3]int64{20, 20, 0}, metas, nil)
			policy := ColdGCPolicy{Live: map[string]struct{}{"job": {}}, Running: map[string]struct{}{"job": {}}}
			if gcFirst {
				_, err = r2.GCNow(policy)
				coldCheck(t, err)
				coldInventoryCheck(t, reopened, 20)
			}
			release()
			r2.Flush()
			coldInventoryCheck(t, reopened, 12)
			if !gcFirst {
				_, err = r2.GCNow(policy)
				coldCheck(t, err)
				coldInventoryCheck(t, reopened, 12)
			}
			metas, err = reopened.ChunkMetas("job")
			coldCheck(t, err)
			if len(metas) != 3 || metas[0].Start != 0 || metas[1].Start != 12 || metas[2].Start != 16 || r2.committedBytes != 0 {
				t.Fatalf("resume retained=%+v cumulative=%d", metas, r2.committedBytes)
			}
		})
	}
}

func TestColdInventoryPublicationDuringGC(t *testing.T) {
	s, now, _ := coldFixture(t)
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("orphan", 0, []byte("orphan")), coldTestChunk("keep", 0, []byte("head"))}))
	before, after := make(chan struct{}), make(chan struct{})
	continueBefore, continueAfter := make(chan struct{}), make(chan struct{})
	var beforeOnce, afterOnce sync.Once
	releaseBefore := func() { beforeOnce.Do(func() { close(continueBefore) }) }
	releaseAfter := func() { afterOnce.Do(func() { close(continueAfter) }) }
	s.opts.Now = func() time.Time {
		close(before)
		<-continueBefore
		return *now
	}
	s.opts.Logf = func(string, ...any) {
		close(after)
		<-continueAfter
	}
	done := make(chan struct{})
	var gcErr error
	go func() {
		defer close(done)
		_, gcErr = s.GC(ColdGCPolicy{Live: map[string]struct{}{"keep": {}}, Running: map[string]struct{}{"keep": {}}, Cap: 1, LowWater: 1})
	}()
	t.Cleanup(func() {
		releaseBefore()
		releaseAfter()
		wstestutil.WaitSignal(t, "GC joined", done)
	})
	for _, stage := range []struct {
		name    string
		entered chan struct{}
		release func()
		want    int64
	}{{"before delete", before, releaseBefore, 10}, {"after commit", after, releaseAfter, 4}} {
		wstestutil.WaitSignal(t, stage.name, stage.entered)
		if s.mu.TryLock() {
			s.mu.Unlock()
			t.Fatal("GC barrier did not hold store mutex")
		}
		read := make(chan struct{})
		var got int64
		go func() { got = s.retainedColdBytes(); close(read) }()
		// Cleanup releases both GC barriers before joining a blocked reader.
		t.Cleanup(func() {
			releaseBefore()
			releaseAfter()
			wstestutil.WaitSignal(t, "inventory reader joined", read)
		})
		wstestutil.WaitSignal(t, "inventory read while GC holds mutex", read)
		if got != stage.want {
			t.Fatalf("%s: retained=%d, want %d", stage.name, got, stage.want)
		}
		stage.release()
	}
	wstestutil.WaitSignal(t, "GC completed", done)
	coldCheck(t, gcErr)
	coldInventoryCheck(t, s, 4)
}
