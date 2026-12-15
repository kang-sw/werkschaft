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
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardNudgeAbsentMemoryAndPoke(t *testing.T) {
	setupMailboxTestEnv(t)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	target := nudgeTarget{"absent-memory-lead", wstestutil.CanonicalTempDir(t)}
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

	mustClaimSessionDBKey(t, caches.sessionDB, target.key, sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Scope:         string(roleLead),
		Root:          target.root,
	}, "", nudgeNow)
	if err := wsdashboard.WriteRegistration(n.dir, wsdashboard.Registration{
		SchemaVersion: 1,
		ReplyID:       wsmailbox.ReplyID(target.key),
		Project:       target.root,
		HarnessPID:    os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}

	start := nudgeNow.Add(2 * time.Hour)
	var clock, calls, probes atomic.Int64
	clock.Store(start.UnixNano())
	n.now = func() time.Time {
		calls.Add(1)
		return time.Unix(0, clock.Load())
	}
	n.tickets = func(string) wswhiteboard.TicketResolver {
		probes.Add(1)
		return nil
	}

	n.Start()
	wstestutil.Wait(t, "cold identity probe turn", func() (bool, string) {
		c := calls.Load()
		return c >= 3, fmt.Sprintf("calls=%d", c)
	})
	if probes.Load() != 1 {
		t.Fatalf("cold identity probes = %d, want 1", probes.Load())
	}

	if _, err := (wswhiteboard.FolderStore{Dir: n.stores.boardDirForKey(target.key)}).Open(&wswhiteboard.State{}); err != nil {
		t.Fatal(err)
	}
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	n.changed <- struct{}{}
	wstestutil.Wait(t, "recovery scan turn", func() (bool, string) {
		c := calls.Load()
		return c >= 5, fmt.Sprintf("calls=%d", c)
	})
	if probes.Load() != 1 {
		t.Fatalf("recovery reprobed known absent board: probes=%d", probes.Load())
	}

	n.Poke(n.cache, target.root, target.key)
	wstestutil.Wait(t, "poke reprobe turn", func() (bool, string) {
		c := calls.Load()
		return c >= 7, fmt.Sprintf("calls=%d", c)
	})
	if probes.Load() != 2 {
		t.Fatalf("poke did not reprobe absent board: probes=%d", probes.Load())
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
	f, caches := newNudgeDBFixture(t)
	start := nudgeNow
	var clock, calls atomic.Int64
	clock.Store(start.UnixNano())
	f.n.now = func() time.Time {
		calls.Add(1)
		return time.Unix(0, clock.Load())
	}
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="executor" eta_minutes="10"/></wb:topic>`, start)

	missed := nudgeTarget{"missed-discovery-lead", wstestutil.CanonicalTempDir(t)}
	var targetVisits, missedVisits atomic.Int64
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		switch root {
		case f.target.root:
			targetVisits.Add(1)
		case missed.root:
			missedVisits.Add(1)
		}
		return nil
	}

	f.n.Start()
	wstestutil.Wait(t, "startup discovery turn", func() (bool, string) {
		c := calls.Load()
		return c >= 3, fmt.Sprintf("calls=%d", c)
	})
	if targetVisits.Load() != 1 {
		t.Fatalf("startup target visits = %d, want 1", targetVisits.Load())
	}

	// Claim an unpoked lead in sessions.db; a 30-second wake with no due
	// deadlines must not rediscover sessions.db or touch the filesystem.
	mustClaimSessionDBKey(t, caches.sessionDB, missed.key, sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Scope:         string(roleLead),
		Root:          missed.root,
	}, "", start)
	beforeIO := wsstate.FileIOCounters()
	clock.Store(start.Add(30 * time.Second).UnixNano())
	f.n.changed <- struct{}{}
	wstestutil.Wait(t, "30-second idle wake turn", func() (bool, string) {
		c := calls.Load()
		return c >= 5, fmt.Sprintf("calls=%d", c)
	})
	if targetVisits.Load() != 1 || missedVisits.Load() != 0 {
		t.Fatalf("idle 30s wake ran discovery/processing: target=%d missed=%d", targetVisits.Load(), missedVisits.Load())
	}
	if delta := recordIODelta(beforeIO, "read_dir") + recordIODelta(beforeIO, "stat") + recordIODelta(beforeIO, "lstat"); delta != 0 {
		t.Fatalf("idle wake touched filesystem: delta=%d", delta)
	}

	// An external transaction whose poke was lost is still recovered by the
	// five-minute safety scan, even though its old deadline was ten minutes.
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="replacement" eta_minutes="1"/></wb:topic>`, start)
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	f.n.changed <- struct{}{}
	wstestutil.Wait(t, "five-minute safety scan turn", func() (bool, string) {
		c := calls.Load()
		return c >= 7, fmt.Sprintf("calls=%d", c)
	})
	if targetVisits.Load() != 2 || missedVisits.Load() != 1 {
		t.Fatalf("safety scan missed updates: target=%d missed=%d", targetVisits.Load(), missedVisits.Load())
	}
	if len(f.queue(t)) != 1 {
		t.Fatalf("safety scan delivered %d nudges, want 1", len(f.queue(t)))
	}
	t.Log("idle discovery cadence: 10 scans / 5 minutes -> 1; exact deadlines and explicit pokes remain separate")
}

func TestWhiteboardNudgeRefreshUsesLiveBoard(t *testing.T) {
	f, _ := newNudgeDBFixture(t)
	start := time.Now().Truncate(time.Second)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="first" eta_minutes="10"/></wb:topic>`, start)
	first := f.n.process(f.target, start)
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/><wb:state value="implementing" owner="second" eta_minutes="1"/></wb:topic>`, start)
	second := f.n.process(f.target, start)
	if !first.Equal(start.Add(10*time.Minute)) || !second.Equal(start.Add(time.Minute)) {
		t.Fatalf("live board deadlines: first=%v second=%v", first, second)
	}
}
