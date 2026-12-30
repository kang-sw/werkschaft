package mcp

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func newResidencyNudges(t *testing.T, count int) (*WhiteboardNudges, []nudgeTarget) {
	t.Helper()
	stores, root := newResidencyStores(t)
	n := NewWhiteboardNudges(stores.dashboardDir, nil, io.Discard, stores)
	t.Cleanup(n.Close)
	records := NewSessionRecordCaches()
	t.Cleanup(func() {
		if err := records.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := records.BindSessions(n.cache); err != nil {
		t.Fatal(err)
	}
	n.ShareSessionRecords(records)
	stores.ShareSessionRecords(records)
	targets := make([]nudgeTarget, count)
	for i := range count {
		target := nudgeTarget{fmt.Sprintf("residency-lead-%03d", i), root}
		targets[i] = target
		mustClaimSessionDBKey(t, records.sessionDB, target.key, sessionKeyRecord{
			SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: root,
			Harness: "pi", HarnessSession: "fixture-session", HarnessCwd: root,
		}, "", nudgeNow)
		if err := wsdashboard.WriteRegistration(n.dir, wsdashboard.Registration{
			SchemaVersion: 1, ReplyID: wsmailbox.ReplyID(target.key), Project: root,
			Harness: "pi", HarnessPID: os.Getpid(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	return n, targets
}

func residencyProcess(t *testing.T, n *WhiteboardNudges, target nudgeTarget, now time.Time) time.Time {
	t.Helper()
	next, presence := n.processBoard(target, now)
	if presence != nudgePresent {
		t.Fatalf("processBoard presence=%v target=%s", presence, target.key)
	}
	if _, ok := n.checks[target]; !ok {
		t.Fatal("processBoard failed to publish a successful check")
	}
	if next.IsZero() {
		return time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return next
}

func residencyRecover(n *WhiteboardNudges, boards map[nudgeTarget]time.Time) map[nudgeTarget]bool {
	presence := make(map[nudgeTarget]nudgePresence, len(boards))
	for target := range boards {
		presence[target] = nudgePresent
	}
	return n.recoverSchedule(maps.Clone(boards), boards, presence, nil)
}

func residencyEvictMirrors(t *testing.T, stores *WhiteboardStores, root string) {
	t.Helper()
	for i := range whiteboardClosedMirrorCap {
		target := nudgeTarget{fmt.Sprintf("residency-filler-%03d", i), root}
		residencySeed(t, stores, target, `<wb:topic name="Filler"><wb:log>fill mirror capacity</wb:log></wb:topic>`)
		residencyExpire(t, stores, target)
	}
}

func TestWhiteboardResidencyTicketUnionStatusAndOKOutsideAdmission(t *testing.T) {
	n, targets := newResidencyNudges(t, 1)
	target := targets[0]
	const noticeStem, hygieneOnlyStem = "261101-feat-notice", "261101-feat-hygiene"
	residencySeed(t, n.stores, target, `<wb:topic name="Notice" tickets="`+noticeStem+`"><wb:log>notice activity</wb:log><wb:state value="waiting" on="ticket:`+noticeStem+`"/><wb:add class="check"><wb:title>Notice check</wb:title></wb:add></wb:topic><wb:topic name="Hygiene" tickets="`+hygieneOnlyStem+`"><wb:log>hygiene activity</wb:log><wb:state value="discussing"/><wb:add class="check"><wb:title>Hygiene check</wb:title></wb:add></wb:topic>`)
	statuses := map[string]memoTicketStatus{noticeStem: {"ready", true}, hygieneOnlyStem: {"todo", true}}
	probes := map[string]int{}
	n.tickets = func(string) wswhiteboard.TicketResolver {
		return nudgeTicketFunc(func(stem string) (string, bool) {
			probes[stem]++
			// Reentrant admission plus a board accessor would deadlock under
			// either lock. It is also a real read, not a lock-state inspection.
			n.stores.peekHeld(target.root, target.key, func(board *wswhiteboard.BoardDB) { board.Revision() })
			status := statuses[stem]
			return status.status, status.ok
		})
	}
	checkNow := nudgeNow.Add(hygieneWindow)
	boards := map[nudgeTarget]time.Time{target: residencyProcess(t, n, target, checkNow)}
	check := n.checks[target]
	if !maps.Equal(check.tickets, statuses) {
		t.Fatalf("notice/hygiene ticket union=%v want=%v", check.tickets, statuses)
	}
	if probes[noticeStem] != 1 || probes[hygieneOnlyStem] != 1 {
		t.Fatalf("shared process probes=%v", probes)
	}
	residencyExpire(t, n.stores, target)
	for pass := range 3 {
		before := maps.Clone(probes)
		if refresh := residencyRecover(n, boards); len(refresh) != 0 {
			t.Fatalf("unchanged pass %d refreshed %v", pass, refresh)
		}
		for stem := range statuses {
			if probes[stem] != before[stem]+1 {
				t.Fatalf("recovery did not really probe %s: %v -> %v", stem, before, probes)
			}
		}
		// The resolver's held-only competing read must leave closed boards
		// closed, while processBoard probes proved both locks were available.
		if current := n.stores.recoverySnapshot(target.root, target.key); current.storeChangeSeq != check.storeChangeSeq {
			t.Fatal("ticket probe read advanced mutation sequence")
		}
		residencyWantCounters(t, n.stores, 0, 0, 1, 0)
	}
	for _, changed := range []memoTicketStatus{{"ready", false}, {"done", false}} {
		statuses[noticeStem] = changed
		if !residencyRecover(n, boards)[target] {
			t.Fatalf("ticket observation change to %+v was ignored", changed)
		}
		boards[target] = residencyProcess(t, n, target, checkNow)
		if n.checks[target].tickets[noticeStem] != changed {
			t.Fatal("processed check retained stale status/ok")
		}
		residencyExpire(t, n.stores, target)
	}
	statuses[hygieneOnlyStem] = memoTicketStatus{"todo", false}
	if !residencyRecover(n, boards)[target] {
		t.Fatal("hygiene-only ticket ok change was ignored")
	}
}

func TestWhiteboardResidencyUnchangedTicketsStayClosedAndDueReopens(t *testing.T) {
	n, targets := newResidencyNudges(t, 1)
	target := targets[0]
	residencySeed(t, n.stores, target, `<wb:topic name="Work"><wb:log>waiting activity</wb:log><wb:state value="waiting" on="ticket:261101-feat-dependency"/></wb:topic>`)
	probes := 0
	n.tickets = func(string) wswhiteboard.TicketResolver {
		return nudgeTicketFunc(func(string) (string, bool) { probes++; return "ready", true })
	}
	boards := map[nudgeTarget]time.Time{target: residencyProcess(t, n, target, nudgeNow)}
	deadline := boards[target]
	residencyExpire(t, n.stores, target)
	for pass := range 3 {
		before := probes
		if refresh := residencyRecover(n, boards); len(refresh) != 0 {
			t.Fatalf("unchanged closed ticket refreshed on pass %d: %v", pass, refresh)
		}
		if probes != before+1 {
			t.Fatal("unchanged recovery skipped genuine TicketStatus probe")
		}
		if boards[target] != deadline {
			t.Fatal("recovery lost exact due deadline")
		}
		residencyWantCounters(t, n.stores, 0, 0, 1, 0)
	}
	mailed := 0
	n.mailer = func() func(string, string, time.Time) error {
		return func(string, string, time.Time) error { mailed++; return nil }
	}
	// Match run's separate deadline branch: a due board is processed even
	// when unchanged evidence correctly leaves it out of refresh.
	if deadline.IsZero() || deadline.Year() == 9999 {
		t.Fatal("waiting board has no due notice")
	}
	residencyProcess(t, n, target, deadline)
	if mailed == 0 {
		t.Fatal("due notice did not reopen and deliver")
	}
	if got := residencySource(n.stores).Counters()["whiteboard_reopens"]; got != 1 {
		t.Fatalf("due reopen count=%d", got)
	}
}

func TestWhiteboardResidencyOverflowBoundedRecoveryConverges(t *testing.T) {
	const count = 144
	if !(count > whiteboardClosedMirrorCap && whiteboardClosedMirrorCap > whiteboardIdleSlotCap) {
		t.Fatal("fixture does not overflow both residency caps")
	}
	n, targets := newResidencyNudges(t, count)
	boards := make(map[nudgeTarget]time.Time, count)
	for _, target := range targets {
		residencySeed(t, n.stores, target, residencyAskTopic)
	}
	// Every check observes the completed creation burst. Later creations
	// would legitimately leave earlier checks with uncertain newer mutations.
	residencyWaitTrim(t, n.stores)
	for _, target := range targets {
		boards[target] = residencyProcess(t, n, target, nudgeNow)
		residencyExpire(t, n.stores, target)
	}
	for pass := range 3 {
		if refresh := residencyRecover(n, boards); len(refresh) != 0 {
			t.Fatalf("overflow alone refreshed %d boards on pass %d", len(refresh), pass)
		}
	}
	for _, target := range targets {
		residencyUse(t, n.stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, true); return err })
		residencyExpire(t, n.stores, target)
	}
	// Displace every mutated roster mirror with actual unrelated board
	// admissions, so the pass must spend its unknown-miss budget.
	residencyEvictMirrors(t, n.stores, targets[0].root)
	knownTarget := targets[len(targets)-1]
	residencyUse(t, n.stores, knownTarget, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, false); return err })
	residencyExpire(t, n.stores, knownTarget)
	evaluated := map[nudgeTarget]bool{}
	passes := 0
	for ; passes < 9; passes++ {
		uncertain := map[nudgeTarget]bool{}
		knownChanges := map[nudgeTarget]bool{}
		for _, target := range targets {
			current, checked := n.stores.recoverySnapshot(target.root, target.key), n.checks[target]
			if current.known && (current.revision != checked.revision || current.mutatedAtSeq > checked.storeChangeSeq) {
				knownChanges[target] = true
			} else if current.highWater > checked.storeChangeSeq && !(current.known && current.baselineAtSeq <= checked.storeChangeSeq) {
				uncertain[target] = true
			}
		}
		refresh := residencyRecover(n, boards)
		if len(refresh) == 0 {
			break
		}
		unknownCount := 0
		for target := range refresh {
			if evaluated[target] {
				t.Fatalf("pass %d repeated already checked %s", passes+1, target.key)
			}
			if uncertain[target] {
				unknownCount++
			} else if !knownChanges[target] {
				t.Fatalf("refresh without mutation evidence: %s", target.key)
			}
		}
		if unknownCount != min(whiteboardRecoveryMissBatch, len(uncertain)) {
			t.Fatalf("pass %d uncertain=%d eligible=%d budget=%d", passes+1, unknownCount, len(uncertain), whiteboardRecoveryMissBatch)
		}
		for target := range knownChanges {
			if !refresh[target] {
				t.Fatalf("pass %d delayed known mutation %s behind unknown budget", passes+1, target.key)
			}
		}
		// Assert deterministic sorted selection independently of map iteration.
		remaining := make([]nudgeTarget, 0, len(uncertain))
		// Fixture keys are ascending zero-padded numbers under one root;
		// the expected order does not reuse the production comparator.
		for _, target := range targets {
			if uncertain[target] {
				remaining = append(remaining, target)
			}
		}
		for _, target := range remaining[:min(len(remaining), whiteboardRecoveryMissBatch)] {
			if !refresh[target] {
				t.Fatalf("pass %d skipped earlier uncertain board %s", passes+1, target.key)
			}
		}
		for _, target := range targets {
			if refresh[target] {
				boards[target] = residencyProcess(t, n, target, nudgeNow)
				evaluated[target] = true
				residencyExpire(t, n.stores, target)
			}
		}
		n.stores.mu.Lock()
		mirrors, slots := len(n.stores.closedMirrors), len(n.stores.slots)
		n.stores.mu.Unlock()
		if mirrors > whiteboardClosedMirrorCap || slots != 0 {
			t.Fatalf("pass %d mirrors=%d slots=%d", passes+1, mirrors, slots)
		}
	}
	if len(evaluated) != count {
		t.Fatalf("after %d passes evaluated %d/%d boards", passes, len(evaluated), count)
	}
	for pass := range 3 {
		if refresh := residencyRecover(n, boards); len(refresh) != 0 {
			t.Fatalf("settled pass %d repeated %d unchanged boards", pass, len(refresh))
		}
	}
	t.Logf("checked roster=%d mirror cap=%d idle cap=%d convergence passes=%d; uncertain budget=%d", count, whiteboardClosedMirrorCap, whiteboardIdleSlotCap, passes, whiteboardRecoveryMissBatch)
}

func TestWhiteboardResidencyOverflowReadOnlyWakePreservesMutationFence(t *testing.T) {
	for _, lostMutation := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost-mutation-%v", lostMutation), func(t *testing.T) {
			n, targets := newResidencyNudges(t, 1)
			target := targets[0]
			// All unrelated writes predate the scheduler check. Reopening
			// these existing fillers later displaces mirrors without writes.
			residencyEvictMirrors(t, n.stores, target.root)
			residencySeed(t, n.stores, target, residencyAskTopic)
			boards := map[nudgeTarget]time.Time{target: residencyProcess(t, n, target, nudgeNow)}
			old := n.checks[target]
			if lostMutation {
				residencyUse(t, n.stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, true); return err })
			}
			residencyExpire(t, n.stores, target)
			for i := range whiteboardClosedMirrorCap {
				filler := nudgeTarget{fmt.Sprintf("residency-filler-%03d", i), target.root}
				residencyUse(t, n.stores, filler, func(*whiteboardSlot) error { return nil })
				residencyExpire(t, n.stores, filler)
			}
			missing := n.stores.recoverySnapshot(target.root, target.key)
			if missing.known || (missing.highWater > old.storeChangeSeq) != lostMutation {
				t.Fatalf("fixture lost incorrect mutation evidence: check=%+v current=%+v", old, missing)
			}
			if refresh := residencyRecover(n, boards); refresh[target] != lostMutation {
				t.Fatalf("closed mirror miss refresh=%v lost mutation=%v", refresh[target], lostMutation)
			}
			if n.stores.holdsDir(n.stores.boardDirForKey(target.key)) {
				t.Fatal("recovery snapshot reopened the overflowed board")
			}
			// LeadWakeNotice really reopens and stamps through peekHygiene,
			// without replacing the scheduler-owned old check.
			if _, err := n.LeadWakeNotice(wsmailbox.ReplyID(target.key), nudgeNow); err != nil {
				t.Fatal(err)
			}
			read := n.stores.recoverySnapshot(target.root, target.key)
			if !read.known || !read.hygieneKnown || read.hygiene == old.hygiene || read.storeChangeSeq != missing.storeChangeSeq || read.mutatedAtSeq != 0 {
				t.Fatalf("read-only wake invented a mutation: before=%+v after=%+v", missing, read)
			}
			if got := n.checks[target]; got.storeChangeSeq != old.storeChangeSeq || got.hygiene != old.hygiene {
				t.Fatal("wake changed scheduler-owned check")
			}
			refresh := residencyRecover(n, boards)
			if lostMutation && !refresh[target] {
				t.Fatal("wake baseline suppressed an actual hygiene mutation predating mirror eviction")
			}
			// A changed RAM hygiene epoch alone is not a known mutation.
			if read.mutatedAtSeq > old.storeChangeSeq || read.revision != old.revision {
				t.Fatal("read-only wake reported a known board mutation")
			}
			if !lostMutation && refresh[target] {
				t.Fatal("read-only wake spuriously refreshed unchanged board")
			}
			boards[target] = residencyProcess(t, n, target, nudgeNow)
			residencyExpire(t, n.stores, target)
			if refresh := residencyRecover(n, boards); len(refresh) != 0 {
				t.Fatal("successful reconciliation repeated unchanged refresh")
			}
			residencyUse(t, n.stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, !lostMutation); return err })
			residencyExpire(t, n.stores, target)
			if !residencyRecover(n, boards)[target] {
				t.Fatal("subsequent hygiene write collided with a previous RAM-counter baseline")
			}
		})
	}
}

func TestWhiteboardResidencyPreflightRejectsStaleCallbacksAndChecks(t *testing.T) {
	for _, change := range []string{"mutation", "reopen"} {
		t.Run(change, func(t *testing.T) {
			n, targets := newResidencyNudges(t, 1)
			target := targets[0]
			residencySeed(t, n.stores, target, residencyAskTopic)
			residencyProcess(t, n, target, nudgeNow)
			tickets := &memoTicketResolver{seen: map[string]memoTicketStatus{}}
			_, unchanged, err := n.peekHygiene(target, nudgeNow, nil, tickets)
			if err != nil || unchanged == nil {
				t.Fatalf("peekHygiene: callback=%v err=%v", unchanged != nil, err)
			}
			if change == "mutation" {
				residencyUse(t, n.stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, true); return err })
			} else {
				residencyExpire(t, n.stores, target)
				residencyUse(t, n.stores, target, func(*whiteboardSlot) error { return nil })
			}
			called := false
			if err := unchanged(func(*wswhiteboard.BoardDB) error { called = true; return nil }); !errors.Is(err, errNudgeBoardChanged) || called {
				t.Fatalf("stale callback ran=%v err=%v", called, err)
			}
		})
	}
}

func TestWhiteboardResidencyConcurrentWakeDoesNotAcknowledgeStalePreflight(t *testing.T) {
	n, targets := newResidencyNudges(t, 1)
	target := targets[0]
	residencySeed(t, n.stores, target, residencyAskTopic)
	residencySeed(t, n.stores, target, `<wb:topic name="Work"><wb:state value="waiting" on="ticket:261101-feat-gate"/></wb:topic>`)
	residencyProcess(t, n, target, nudgeNow)
	// A concurrent wake check during a blocked ticket preflight must neither
	// overwrite scheduler evidence nor allow that preflight to acknowledge
	// a mutation it did not evaluate.
	before := n.checks[target]
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	n.tickets = func(string) wswhiteboard.TicketResolver {
		return nudgeTicketFunc(func(string) (string, bool) {
			once.Do(func() { close(entered) })
			<-release
			return "ready", true
		})
	}
	var presence nudgePresence
	go func() { defer close(done); _, presence = n.processBoard(target, nudgeNow) }()
	var releaseOnce sync.Once
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "blocked preflight cleanup", done)
	})
	wstestutil.WaitSignal(t, "ticket preflight paused outside admission", entered)
	residencyUse(t, n.stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, true); return err })
	if _, _, err := n.peekHygiene(target, nudgeNow, nil, &memoTicketResolver{seen: map[string]memoTicketStatus{}}); err != nil {
		t.Fatal(err)
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "stale preflight rejected", done)
	if presence != nudgeUnknown {
		t.Fatalf("stale preflight presence=%v", presence)
	}
	if got := n.checks[target]; got.storeChangeSeq != before.storeChangeSeq || got.hygiene != before.hygiene {
		t.Fatal("stale preflight replaced scheduler check")
	}
	boards := map[nudgeTarget]time.Time{target: nudgeNow.Add(time.Hour)}
	if !residencyRecover(n, boards)[target] {
		t.Fatal("concurrent read check swallowed unprocessed mutation")
	}
	delete(boards, target)
	residencyRecover(n, boards)
	if len(n.checks) != 0 {
		t.Fatal("recovery retained check outside active roster")
	}
}
