package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestDashboardInboxDrainStagedActions(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		args  map[string]any
		steer bool
	}{
		"text":       {nil, false},
		"json":       {map[string]any{"format": "json"}, false},
		"steer only": {map[string]any{"steer_only": true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newParallelStagedStore(t, "alpha")
			f.send(t, wsinbox.Entry{Parts: []string{"ship it"}, Steer: tc.steer, StagedActions: []wsinbox.StagedAction{f.stamp("alpha", true)}})
			out, isError := directDrain(t, f.s, f.key, tc.args)
			if isError || !strings.Contains(out, "ship it") {
				t.Fatalf("drain: %s", out)
			}
			if tc.args["format"] == "json" && !json.Valid([]byte(out)) {
				t.Fatalf("invalid JSON: %s", out)
			}
			f.want(t, "drained", map[string]string{"alpha": "ship it"}, "alpha")
			if pages, nudges := f.pages.Load(), f.nudges.Load(); pages != 1 || nudges != 0 {
				t.Fatalf("%d page wakes and %d agent nudges, want 1 and 0", pages, nudges)
			}
			if wsinbox.HasStagedActions(f.inbox) {
				t.Fatal("the drain left accepted work")
			}
		})
	}
}

func TestDashboardInboxDrainStagedInterruptOnly(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	if _, _, err := wsinbox.Interrupt(f.inbox, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.send(t, wsinbox.Entry{Parts: []string{"ship it"}, StagedActions: []wsinbox.StagedAction{f.stamp("alpha", true)}})
	if out, isError := directDrain(t, f.s, f.key, map[string]any{"interrupt_only": true}); isError || strings.Contains(out, "ship it") {
		t.Fatalf("drain: %s", out)
	}
	f.want(t, "interrupt drained", nil)
	if held, err := wsinbox.Names(f.inbox); err != nil || len(held) != 1 {
		t.Fatalf("held %q, err %v", held, err)
	}
	if _, err := os.Stat(f.journalDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an interrupt drain touched the journal: %v", err)
	}
}

func TestDashboardInboxDrainStagedPlainMessage(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	f.evict(t)
	f.send(t, wsinbox.Entry{Parts: []string{"hello"}})
	if out, isError := directDrain(t, f.s, f.key, nil); isError || !strings.Contains(out, "hello") {
		t.Fatalf("drain: %s", out)
	}
	if _, err := os.Stat(f.journalDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a plain drain touched the journal: %v", err)
	}
	if f.boards.holdsDir(f.boards.boardDirForReplyID(f.reply)) || f.pages.Load() != 0 {
		t.Fatal("a plain drain opened the board or woke the page")
	}
}

// The text goes out although the journal takes nothing, and the next drain
// repeats what is left.
func TestDashboardInboxDrainStagedBrokenJournal(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true)))
	repair := f.breakJournal(t)
	f.send(t, wsinbox.Entry{Parts: []string{"stop"}, StagedActions: []wsinbox.StagedAction{f.stamp("alpha", false)}})
	if out, isError := directDrain(t, f.s, f.key, nil); isError || !strings.Contains(out, "stop") {
		t.Fatalf("drain: %s", out)
	}
	f.want(t, "revoked", nil)
	if !f.boards.staged.needsRetry(f.reply) {
		t.Fatal("the unstored revocation is not repeated")
	}
	repair()
	if out, isError := directDrain(t, f.s, f.key, nil); isError {
		t.Fatalf("empty drain: %s", out)
	}
	if f.boards.staged.needsRetry(f.reply) {
		t.Fatal("the next drain did not repeat the revocation")
	}
}

func TestStagedActionPageFailuresWithoutBoard(t *testing.T) {
	f := newStagedStoreFixture(t, newWhiteboardFixture(t))
	src := dashboardPageSource(t, nil, f.boards)
	reg := wsdashboard.Registration{ReplyID: f.reply, Project: f.root}
	before := readFingerprint(t, src, reg)
	if page := readPageOK(t, src, reg); page.StagedActionFailures != nil {
		t.Fatalf("failures %+v", page.StagedActionFailures)
	}
	id := f.prepared(t, "ship it", f.stamp("alpha", true))
	f.deliver(t, id)
	failed := readFingerprint(t, src, reg)
	if failed == before || readFingerprint(t, src, reg) != failed {
		t.Fatal("the failure did not move the fingerprint exactly once")
	}
	page := readPageOK(t, src, reg)
	if page.HasBoard || len(page.StagedActionFailures) != 1 || page.StagedActionFailures[0] != refusedStamp(id, "alpha", "missing") {
		t.Fatalf("board %v, failures %+v", page.HasBoard, page.StagedActionFailures)
	}
	src.ForgetSession(f.reply)
	f.wantFailures(t, "forgotten")
}

// A stamp and a failure reach a page that is already cached: the board
// revision stays, the session fingerprint moves.
func TestStagedActionMovesPageFingerprint(t *testing.T) {
	f := newStagedStoreFixture(t, newWhiteboardFixture(t), "alpha")
	src := dashboardPageSource(t, nil, f.boards)
	reg := wsdashboard.Registration{ReplyID: f.reply, Project: f.root}
	readPageOK(t, src, reg)
	plain, revision := readFingerprint(t, src, reg), f.boards.Revision(f.root, f.key)

	// The marker of a delivery that a crash cut off before its replay.
	f.accepted(t, "ship it", f.stamp("alpha", true))
	if err := src.ReplayStagedActions(reg); err != nil {
		t.Fatal(err)
	}
	f.want(t, "replayed", map[string]string{"alpha": "ship it"}, "alpha")
	stamped := readFingerprint(t, src, reg)
	id := f.prepared(t, "other", f.stamp("gone", true))
	f.deliver(t, id)
	failed := readFingerprint(t, src, reg)
	if stamped == plain || failed == stamped || f.boards.Revision(f.root, f.key) != revision {
		t.Fatalf("fingerprints %q, %q, %q", plain, stamped, failed)
	}
	page := readPageOK(t, src, reg)
	if !page.HasBoard || len(page.StagedActionFailures) != 1 || page.StagedActionFailures[0] != refusedStamp(id, "gone", "missing") {
		t.Fatalf("board %v, failures %+v", page.HasBoard, page.StagedActionFailures)
	}

	f.deliver(t, f.prepared(t, "stop", f.stamp("alpha", false)))
	src.ForgetSession(f.reply)
	if got := readFingerprint(t, src, reg); got != plain {
		t.Fatalf("fingerprint %q without a stamp or failure, want %q", got, plain)
	}
}
