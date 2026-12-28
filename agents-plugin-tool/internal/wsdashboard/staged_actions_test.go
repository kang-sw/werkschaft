package wsdashboard

import (
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stagedReplaySource counts the replays the daemon asks of its source.
type stagedReplaySource struct {
	SessionSource
	calls  *atomic.Int32
	replay func() error
}

func (s stagedReplaySource) ReplayStagedActions(reg Registration) error {
	if reg.ReplyID != "livesession" {
		return errors.New("a session without staged actions was replayed")
	}
	s.calls.Add(1)
	return s.replay()
}

// stagedMarker journals one delivered message's action in dir's livesession.
func stagedMarker(t *testing.T, dir string, accept bool) {
	t.Helper()
	inbox := sessionInbox(dir, "livesession")
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"go"}, StagedActions: stagedStamp("plan", true, "board-1")}, time.Now()); err != nil {
		t.Fatal(err)
	}
	records, err := wsinbox.Drain(inbox)
	if err != nil || len(records) != 1 {
		t.Fatalf("claimed %d records, err %v", len(records), err)
	}
	if err := wsinbox.PrepareStagedActions(inbox, records); err != nil {
		t.Fatal(err)
	}
	if accept {
		if err := wsinbox.AcceptStagedActions(inbox, []string{records[0].ID()}); err != nil {
			t.Fatal(err)
		}
	}
}

func startStagedReplayFixture(t *testing.T, accept bool, replay func() error) (*pageFixture, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	f := startPageFixture(t, func(o *DaemonOptions) {
		stagedMarker(t, o.Dir, accept)
		o.Sessions = stagedReplaySource{SessionSource: o.Sessions, calls: calls, replay: replay}
	})
	return f, calls
}

// A daemon start replays what the last one accepted, once for each session:
// neither a failed replay nor later index changes start another.
func TestStagedActionStartupReplayRunsOnce(t *testing.T) {
	f, calls := startStagedReplayFixture(t, true, func() error { return errors.New("board unavailable") })
	wstestutil.Wait(t, "the startup replay", func() (bool, string) { return calls.Load() > 0, "not replayed" })
	for range 3 {
		f.d.sessionChanged("livesession")
		f.d.sessionHydrated("livesession")
	}
	f.d.stagedReplays.wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("replayed %d times", got)
	}
}

// A message may still be on its way to the harness: its marker stays.
func TestStagedActionStartupLeavesPreparedMarkers(t *testing.T) {
	f, calls := startStagedReplayFixture(t, false, func() error { return nil })
	f.d.sessionChanged("livesession")
	f.d.stagedReplays.wg.Wait()
	ids, err := wsinbox.PreparedStagedActionIDs(sessionInbox(f.dir, "livesession"))
	if err != nil || len(ids) != 1 || calls.Load() != 0 {
		t.Fatalf("markers %q, err %v, %d replays", ids, err, calls.Load())
	}
}

func TestStagedActionReplayEndsBeforeClose(t *testing.T) {
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var ended atomic.Bool
	f, calls := startStagedReplayFixture(t, true, func() error {
		close(entered)
		<-release
		ended.Store(true)
		return nil
	})
	wstestutil.WaitSignal(t, "the startup replay", entered)
	go func() {
		defer close(closed)
		f.d.Close()
		if !ended.Load() {
			t.Error("Close did not wait for the replay")
		}
	}()
	refusing := func() bool {
		f.d.stagedReplays.mu.Lock()
		defer f.d.stagedReplays.mu.Unlock()
		return f.d.stagedReplays.closed
	}
	wstestutil.Wait(t, "Close to reach the replays", func() (bool, string) { return refusing(), "still admitting" })
	f.d.stagedReplays.forget("livesession")
	if f.d.stagedReplays.begin("livesession") {
		t.Error("a replay started during Close")
	}
	close(release)
	wstestutil.WaitSignal(t, "Close", closed)
	if got := calls.Load(); got != 1 {
		t.Fatalf("replayed %d times", got)
	}
}

func TestStagedActionReplaySkipsAgentsAndForgets(t *testing.T) {
	calls := new(atomic.Int32)
	source := agentSessions{inner: stagedReplaySource{calls: calls, replay: func() error { return nil }}}
	d := &Daemon{dir: t.TempDir(), source: source}
	stagedMarker(t, d.dir, true)
	replay := func(agent bool) int32 {
		d.scheduleStagedReplay(Registration{ReplyID: "livesession", Agent: agent})
		d.stagedReplays.wg.Wait()
		return calls.Load()
	}
	if got := replay(true); got != 0 {
		t.Fatalf("an agent conversation was replayed %d times", got)
	}
	replay(false)
	if got := replay(false); got != 1 {
		t.Fatalf("replayed %d times", got)
	}
	// A session that left the index and came back is looked at again.
	d.stagedReplays.forget("livesession")
	if got := replay(false); got != 2 {
		t.Fatalf("replayed %d times after the drop", got)
	}
}

func TestStagedActionFailuresReachSessionView(t *testing.T) {
	failures := []wsinbox.StagedActionFailure{{EntryID: "one", Topic: "plan", Reason: "store", Retrying: true}, {EntryID: "two", Topic: "gone", On: true, Reason: "missing"}}
	hosted := liveSession("hosted", "/proj", testNow)
	hosted.Hosted = true
	for name, session := range map[string]Session{
		"hosted":  hosted,
		"adapter": liveSession("adapter", "/proj", testNow),
		"ended":   endedSession("ended", "/proj", testNow),
	} {
		for _, board := range []bool{false, true} {
			v := buildSessionView(pageInputs{Session: session, Now: testNow, WhiteboardCapable: board,
				Page: PageContent{HasBoard: board, StagedActionFailures: failures}})
			if !reflect.DeepEqual(v.StagedActionFailures, failures) {
				t.Errorf("%s with board %v: %+v", name, board, v.StagedActionFailures)
			}
		}
		if v := buildSessionView(pageInputs{Session: session, Now: testNow}); v.StagedActionFailures != nil {
			t.Errorf("%s: %+v without a failure", name, v.StagedActionFailures)
		}
	}
}
