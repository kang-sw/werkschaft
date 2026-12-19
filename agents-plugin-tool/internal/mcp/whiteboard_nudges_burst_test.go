package mcp

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func newNudgeDBFixture(t *testing.T) (*nudgeFixture, *SessionRecordCaches) {
	t.Helper()
	setupMailboxTestEnv(t)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	target := nudgeTarget{"nudge-terminal-lead", wstestutil.CanonicalTempDir(t)}
	n := NewWhiteboardNudges(dir, nil, io.Discard)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, func() error {
		n.Close()
		return caches.Close()
	})
	if err := caches.BindSessions(n.cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	n.ShareSessionRecords(caches)
	rec := sessionKeyRecord{
		SchemaVersion:  sessionRecordSchemaVersion,
		Scope:          string(roleLead),
		Root:           target.root,
		Harness:        "pi",
		HarnessSession: "native-session",
		HarnessCwd:     target.root,
	}
	row := wsdashboard.Registration{
		SchemaVersion: 1,
		ReplyID:       wsmailbox.ReplyID(target.key),
		Project:       target.root,
		Harness:       "pi",
		HarnessPID:    os.Getpid(),
		HeartbeatAt:   "2000-01-01T00:00:00Z",
		EndedAt:       "2000-01-01T00:00:00Z",
	}
	mustClaimSessionDBKey(t, caches.sessionDB, target.key, rec, "", nudgeNow)
	if err := wsdashboard.WriteRegistration(n.dir, row); err != nil {
		t.Fatal(err)
	}
	f := &nudgeFixture{n: n, target: target, row: row, record: rec}
	f.board(t, `<wb:topic name="Work"><wb:log>summary</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`, nudgeNow)
	return f, caches
}

func TestWhiteboardNudgeBurstTargetsOnlyPokedBoards(t *testing.T) {
	f, caches := newNudgeDBFixture(t)
	unrelated := nudgeTarget{"unrelated-burst-key", wstestutil.CanonicalTempDir(t)}
	unrelatedRec := f.record
	unrelatedRec.Root = unrelated.root
	mustClaimSessionDBKey(t, caches.sessionDB, unrelated.key, unrelatedRec, "", nudgeNow)
	unrelatedID := wsmailbox.ReplyID(unrelated.key)

	fixedNow := nudgeNow.Add(2 * time.Hour)
	var calls atomic.Int64
	f.n.now = func() time.Time {
		calls.Add(1)
		return fixedNow
	}

	var mu sync.Mutex
	visits := map[string]int{}
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		mu.Lock()
		visits[root]++
		mu.Unlock()
		return nil
	}
	visitCount := func(root string) int {
		mu.Lock()
		defer mu.Unlock()
		return visits[root]
	}

	var unrelatedProbes atomic.Int64
	f.n.SetRegistrationLookup(func(id string) (wsdashboard.Registration, bool) {
		if id == unrelatedID {
			unrelatedProbes.Add(1)
		}
		return wsdashboard.Registration{}, false
	})

	f.n.Start()
	wstestutil.Wait(t, "startup discovery settled", func() (bool, string) {
		c := calls.Load()
		return c >= 3, fmt.Sprintf("calls=%d", c)
	})
	beforeUnrelatedVisits := visitCount(unrelated.root)
	beforeUnrelatedProbes := unrelatedProbes.Load()
	if beforeUnrelatedVisits == 0 || beforeUnrelatedProbes == 0 {
		t.Fatalf("startup did not discover unrelated key: visits=%d probes=%d", beforeUnrelatedVisits, beforeUnrelatedProbes)
	}
	beforeTargetVisits := visitCount(f.target.root)

	added := nudgeTarget{"new-burst-lead", wstestutil.CanonicalTempDir(t)}
	mustClaimSessionDBKey(t, caches.sessionDB, added.key, sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Scope:         string(roleLead),
		Root:          added.root,
	}, "", nudgeNow)
	if _, err := whiteboardFolder(added.root, added.key).Open(&wswhiteboard.State{}); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		f.n.Poke(f.n.cache, f.target.root, f.target.key)
	}
	f.n.Poke(f.n.cache, added.root, added.key)

	wstestutil.Wait(t, "poked boards processed", func() (bool, string) {
		tv := visitCount(f.target.root)
		av := visitCount(added.root)
		c := calls.Load()
		return tv > beforeTargetVisits && av >= 1 && c >= 5 && c%2 == 1, fmt.Sprintf("target=%d added=%d calls=%d", tv, av, c)
	})
	if got := visitCount(unrelated.root); got != beforeUnrelatedVisits {
		t.Fatalf("pokes revisited unrelated board: %d -> %d", beforeUnrelatedVisits, got)
	}
	if got := unrelatedProbes.Load(); got != beforeUnrelatedProbes {
		t.Fatalf("pokes reprobed unrelated registration: %d -> %d", beforeUnrelatedProbes, got)
	}
}

func TestWhiteboardNudgePokeDuringDiscoveryRetainsNewBoard(t *testing.T) {
	f, caches := newNudgeDBFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)

	added := nudgeTarget{"during-discovery-lead", wstestutil.CanonicalTempDir(t)}
	addedProcessed := make(chan struct{})
	var addedOnce sync.Once
	var blocked atomic.Bool
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		if root == f.target.root && blocked.CompareAndSwap(false, true) {
			close(entered) // startup discovery has finished and drained pending
			<-release
		}
		if root == added.root {
			addedOnce.Do(func() { close(addedProcessed) })
		}
		return nil
	}

	f.n.Start()
	wstestutil.WaitSignal(t, "discovery barrier entered", entered)

	mustClaimSessionDBKey(t, caches.sessionDB, added.key, sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Scope:         string(roleLead),
		Root:          added.root,
	}, "", nudgeNow)
	if _, err := whiteboardFolder(added.root, added.key).Open(&wswhiteboard.State{}); err != nil {
		t.Fatal(err)
	}
	f.n.Poke(f.n.cache, added.root, added.key)
	releaseOnce()

	wstestutil.WaitSignal(t, "poke during discovery retained", addedProcessed)
}

func TestWhiteboardNudgeRecoveryIsIndependentOfPokes(t *testing.T) {
	f, caches := newNudgeDBFixture(t)
	start := nudgeNow.Add(2 * time.Hour)
	var clock, calls atomic.Int64
	clock.Store(start.UnixNano())
	f.n.now = func() time.Time {
		calls.Add(1)
		return time.Unix(0, clock.Load())
	}
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/></wb:topic>`, start)

	late := nudgeTarget{"recovery-unpoked-lead", wstestutil.CanonicalTempDir(t)}
	var targetVisits, lateVisits atomic.Int64
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		switch root {
		case f.target.root:
			targetVisits.Add(1)
		case late.root:
			lateVisits.Add(1)
		}
		return nil
	}

	f.n.Start()
	wstestutil.Wait(t, "startup discovery turn", func() (bool, string) {
		c, v := calls.Load(), targetVisits.Load()
		return c >= 3 && v == 1, fmt.Sprintf("calls=%d targetVisits=%d", c, v)
	})

	// Claim an unpoked lead after startup; the poke turn must not discover it,
	// while the scheduled recovery turn must discover it on time.
	mustClaimSessionDBKey(t, caches.sessionDB, late.key, sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Scope:         string(roleLead),
		Root:          late.root,
	}, "", start)

	clock.Store(start.Add(whiteboardNudgeRecoveryInterval - time.Minute).UnixNano())
	f.n.Poke(f.n.cache, f.target.root, f.target.key)
	wstestutil.Wait(t, "targeted poke turn", func() (bool, string) {
		c, v := calls.Load(), targetVisits.Load()
		return c >= 5 && v == 2, fmt.Sprintf("calls=%d targetVisits=%d", c, v)
	})
	if got := lateVisits.Load(); got != 0 {
		t.Fatalf("poke turn discovered unpoked lead: lateVisits=%d", got)
	}

	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	f.n.changed <- struct{}{}
	wstestutil.Wait(t, "scheduled recovery turn", func() (bool, string) {
		c, lv := calls.Load(), lateVisits.Load()
		return c >= 7 && lv == 1, fmt.Sprintf("calls=%d lateVisits=%d", c, lv)
	})
	if got := targetVisits.Load(); got != 2 {
		t.Fatalf("recovery discarded unchanged board's future deadline: targetVisits=%d, want 2", got)
	}
}
