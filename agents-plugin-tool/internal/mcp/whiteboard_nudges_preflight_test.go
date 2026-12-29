package mcp

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type nudgeTicketFunc func(string) (string, bool)

func (f nudgeTicketFunc) TicketStatus(stem string) (string, bool) { return f(stem) }

func TestWhiteboardNudgeTicketLookupOutsideBothLocks(t *testing.T) {
	f := newNudgeFixture(t)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting" on="ticket:261208-feat-example"/></wb:topic>`, nudgeNow)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	calls := 0
	f.n.tickets = func(string) wswhiteboard.TicketResolver {
		return nudgeTicketFunc(func(string) (string, bool) {
			calls++
			close(entered)
			<-release
			return "done", true
		})
	}
	go func() { defer close(done); f.n.process(f.target, nudgeNow) }()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "nudge process completion", done)
	})
	wstestutil.WaitSignal(t, "ticket resolver entry", entered)
	// The lookup is paused at its actual I/O boundary. A competing admitted
	// board read must complete while that lookup is still paused.
	readDone := make(chan struct{})
	var readErr error
	go func() {
		defer close(readDone)
		readErr = f.n.stores.use(f.target.root, f.target.key, nil, false, func(slot *whiteboardSlot) error {
			slot.board.Revision()
			return nil
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "competing board read cleanup", readDone)
	})
	wstestutil.WaitSignal(t, "board read during ticket lookup", readDone)
	if readErr != nil {
		t.Fatal(readErr)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "nudge delivery completion", done)
	if calls != 1 || len(f.queue(t)) != 1 {
		t.Fatalf("lookups=%d messages=%d, want one shared lookup and one message", calls, len(f.queue(t)))
	}
}

func TestWhiteboardNudgeTicketPreflightRejectsChangedBoard(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting" on="ticket:261208-feat-example"/></wb:topic>`, nudgeNow)
	f.n.tickets = func(string) wswhiteboard.TicketResolver {
		return nudgeTicketFunc(func(string) (string, bool) {
			// This admitted mutation is possible only outside slot.mu/b.mu.
			f.board(t, `<wb:topic name="Work"><wb:state value="waiting" on="exec:replacement"/></wb:topic>`, nudgeNow)
			return "done", true
		})
	}
	next, presence := f.n.processBoard(f.target, nudgeNow)
	if presence != nudgeUnknown || !next.Equal(nudgeNow.Add(f.n.interval)) || len(f.queue(t)) != 0 {
		t.Fatalf("stale ticket preflight: next=%v presence=%v messages=%d", next, presence, len(f.queue(t)))
	}
}

func TestWhiteboardNudgeIneligibleSkipsAdmissionAndRetriesAtRecovery(t *testing.T) {
	for _, name := range []string{"dead-process", "expired-key", "stopped-host"} {
		t.Run(name, func(t *testing.T) {
			f := newNudgeFixture(t)
			switch name {
			case "dead-process":
				f.n.alive = func(int) bool { return false }
			case "expired-key":
				if err := os.Remove(f.n.dirs().partPath(f.target.key, partKey)); err != nil {
					t.Fatal(err)
				}
			case "stopped-host":
				f.row.HostStopped = true
				f.save(t)
			}
			f.n.stores.mu.Lock()
			slot := f.n.stores.slots[f.n.stores.boardDirForKey(f.target.key)]
			f.n.stores.mu.Unlock()
			slot.mu.Lock()
			var once sync.Once
			done := make(chan struct{})
			var next time.Time
			var presence nudgePresence
			go func() { defer close(done); next, presence = f.n.processBoard(f.target, nudgeNow.Add(2*time.Hour)) }()
			t.Cleanup(func() {
				once.Do(slot.mu.Unlock)
				wstestutil.WaitSignal(t, "ineligible process cleanup", done)
			})
			wstestutil.WaitSignal(t, "ineligible process skips held admission lock", done)
			once.Do(slot.mu.Unlock)
			if presence != nudgeUnknown || !next.Equal(nudgeNow.Add(2*time.Hour+whiteboardNudgeRecoveryInterval)) || len(f.queue(t)) != 0 {
				t.Fatalf("ineligible process: next=%v presence=%v", next, presence)
			}
		})
	}
}

func TestWhiteboardNudgeDeliveryGateFreshlyRejectsRemovedRegistration(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	gate := f.n.deliveryGate(f.target)
	if !gate() {
		t.Fatal("delivery gate rejected the registered live lead")
	}

	// deliveryGate's preflight has already warmed ReadRegistration's two-second
	// lease. Remove the row as another process would; the final gate must bypass
	// that lease before it permits delivery.
	if err := os.Remove(wsdashboard.RegistrationPath(f.n.dir, f.row.ReplyID)); err != nil {
		t.Fatal(err)
	}
	if gate() {
		t.Fatal("delivery gate used a stale cached registration after removal")
	}
}

func TestWhiteboardNudgeRecoveryPreservesDeadlinesAndRefreshesDependencies(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	next := f.n.process(f.target, nudgeNow)
	presence := map[nudgeTarget]nudgePresence{f.target: nudgePresent}
	boards := map[nudgeTarget]time.Time{f.target: next}
	found := map[nudgeTarget]time.Time{f.target: {}}
	refresh := f.n.recoverSchedule(found, boards, presence, nil)
	if !found[f.target].Equal(next) || refresh[f.target] {
		t.Fatalf("unchanged board deadline lost: next=%v refresh=%v", found[f.target], refresh)
	}
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting" on="ticket:261208-feat-example"/></wb:topic>`, nudgeNow)
	found = map[nudgeTarget]time.Time{f.target: {}}
	if !f.n.recoverSchedule(found, boards, presence, nil)[f.target] || !found[f.target].Equal(next) {
		t.Fatal("missed poke was not detected by revision")
	}
	r := &waitingNudgeTickets{status: "ready"}
	f.n.tickets = func(string) wswhiteboard.TicketResolver { return r }
	f.n.process(f.target, nudgeNow)
	found = map[nudgeTarget]time.Time{f.target: {}}
	if f.n.recoverSchedule(found, boards, presence, nil)[f.target] || !found[f.target].Equal(next) {
		t.Fatal("unchanged ticket dependencies caused admission or lost their deadline")
	}
	if got := f.n.checks[f.target].tickets["261208-feat-example"]; got != (memoTicketStatus{"ready", true}) {
		t.Fatalf("ticket observation = %+v", got)
	}
	r.status = "done"
	if !f.n.recoverSchedule(found, boards, presence, nil)[f.target] || !found[f.target].Equal(next) {
		t.Fatal("ticket status change lost its prompt refresh or existing deadline")
	}
}
