package mcp

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardNudgeAbsentMemoryAndPoke(t *testing.T) {
	t.Parallel()

	n := NewWhiteboardNudges(filepath.Join(t.TempDir(), "dashboard"), nil, io.Discard)
	defer n.Close()
	target := nudgeTarget{"absent-memory-lead", t.TempDir()}
	nudgeWriteJSON(t, n.dirs().partPath(target.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	if err := wsdashboard.WriteRegistration(n.dir, wsdashboard.Registration{SchemaVersion: 1, ReplyID: wsmailbox.ReplyID(target.key), Project: target.root, HarnessPID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var clock, calls atomic.Int64
	clock.Store(start.UnixNano())
	n.now = func() time.Time { calls.Add(1); return time.Unix(0, clock.Load()) }
	processed := make(chan struct{}, 8)
	n.tickets = func(string) wswhiteboard.TicketResolver { processed <- struct{}{}; return nil }
	waitTurn := func(want int64) {
		t.Helper()
		wstestutil.Wait(t, fmt.Sprintf("scheduler turn calls >= %d", want), func() (bool, string) {
			got := calls.Load()
			return got >= want, fmt.Sprintf("calls=%d want=%d", got, want)
		})
	}
	n.Start()
	waitTurn(3)
	select {
	case <-processed:
	default:
		t.Fatal("cold identity was not probed")
	}
	if _, err := (wswhiteboard.FolderStore{Dir: n.stores.boardDirForKey(target.key)}).Open(&wswhiteboard.State{}); err != nil {
		t.Fatal(err)
	}
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	n.changed <- struct{}{}
	waitTurn(5)
	select {
	case <-processed:
		t.Fatal("recovery reprobed known absent board")
	default:
	}
	n.Poke(n.cache, target.root, target.key)
	waitTurn(7)
	select {
	case <-processed:
	default:
		t.Fatal("poke did not reprobe absent board")
	}
	if err := n.stores.use(target.root, target.key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			t.Error("poke did not open newly present board")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWhiteboardNudgeProbeErrorRemainsUnknown(t *testing.T) {
	t.Parallel()

	n := NewWhiteboardNudges(filepath.Join(t.TempDir(), "dashboard"), nil, io.Discard)
	defer n.Close()
	if err := n.stores.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	next, presence := n.processBoard(nudgeTarget{"error-lead", t.TempDir()}, now)
	if presence != nudgeUnknown || !next.Equal(now.Add(n.interval)) {
		t.Fatalf("failed probe: presence=%v next=%v", presence, next)
	}
}

func TestWhiteboardNudgeSafetyScanCadenceAndMissedPoke(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	f.n.ShareSessionRecords(caches)
	cache := caches.cache(f.n.dirs())
	start := time.Now()
	var clock, calls atomic.Int64
	clock.Store(start.UnixNano())
	f.n.now = func() time.Time {
		calls.Add(1)
		return time.Unix(0, clock.Load())
	}
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="executor" eta_minutes="10"/></wb:topic>`, start)
	var reads atomic.Int64
	f.n.read = func(path string, newValue func() any) ([]byte, any, error) {
		reads.Add(1)
		return readRecordFile(path, newValue)
	}
	processed := make(chan struct{}, 8)
	f.n.tickets = func(string) wswhiteboard.TicketResolver { processed <- struct{}{}; return nil }
	waitCalls := func(want int64) {
		t.Helper()
		wstestutil.Wait(t, fmt.Sprintf("scheduler turn calls >= %d", want), func() (bool, string) {
			got := calls.Load()
			return got >= want, fmt.Sprintf("calls=%d want=%d", got, want)
		})
	}
	f.n.Start()
	defer f.n.Close()
	wstestutil.WaitSignal(t, "startup board processed", processed)
	waitCalls(3)
	beforeReads := reads.Load()
	if beforeReads == 0 {
		t.Fatal("startup did not read key identity")
	}
	beforeValidations := cache.lineageIndex().stats().validations
	if beforeValidations == 0 {
		t.Fatal("startup did not validate lineage index")
	}
	// No scheduled deadline is due yet. Merely waking the scheduler at the
	// former 30-second cadence must not rediscover every key or board.
	clock.Store(start.Add(30 * time.Second).UnixNano())
	f.n.changed <- struct{}{}
	waitCalls(5)
	select {
	case <-processed:
		t.Fatal("idle board processed at 30 seconds")
	default:
	}
	if reads.Load() != beforeReads {
		t.Fatal("idle wake reread key files")
	}
	if cache.lineageIndex().stats().validations != beforeValidations {
		t.Fatal("idle wake rediscovered the key store")
	}
	// An external transaction whose poke was lost is still recovered by the
	// five-minute safety scan, even though its old deadline was ten minutes.
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="replacement" eta_minutes="1"/></wb:topic>`, start)
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	f.n.changed <- struct{}{}
	wstestutil.WaitSignal(t, "safety scan recovered missed poke board", processed)
	waitCalls(7)
	if cache.lineageIndex().stats().validations <= beforeValidations {
		t.Fatal("safety scan did not rediscover boards")
	}
	t.Log("idle discovery cadence: 10 scans / 5 minutes -> 1; exact deadlines and explicit pokes remain separate")
}

func TestWhiteboardNudgeRefreshUsesLiveBoard(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	start := time.Now().Truncate(time.Second)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="first" eta_minutes="10"/></wb:topic>`, start)
	first := f.n.process(f.target, start)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="second" eta_minutes="1"/></wb:topic>`, start)
	second := f.n.process(f.target, start)
	if !first.Equal(start.Add(10*time.Minute)) || !second.Equal(start.Add(time.Minute)) {
		t.Fatalf("live board deadlines: first=%v second=%v", first, second)
	}
}
