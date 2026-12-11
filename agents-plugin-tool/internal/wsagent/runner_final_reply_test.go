// Final reply accumulation tests: a harness emits a turn's final text as
// several KindReply{Final:true} blocks (a report before a tool call, then a
// sign-off); the turn reply must keep every block, not just the last one.

package wsagent

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestFinalReplyAccumulateBlocks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		blocks []string
		want   string
	}{
		{"single block verbatim", []string{"the whole report"}, "the whole report"},
		{"single padded block verbatim", []string{"  padded  "}, "  padded  "},
		{"report plus sign-off", []string{"long report body\n\nwith detail", "sign-off"}, "long report body\n\nwith detail\n\nsign-off"},
		{"three blocks", []string{"first", "second", "third"}, "first\n\nsecond\n\nthird"},
		{"empty blocks ignored", []string{"kept", "", "  ", "\t"}, "kept"},
		{"empty leading blocks ignored", []string{"", " \n ", "kept"}, "kept"},
		{"all empty stays empty", []string{"", "  "}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{}
			for _, b := range tc.blocks {
				c.accumulateFinalReply(b)
			}
			if c.reply != tc.want {
				t.Fatalf("reply = %q, want %q", c.reply, tc.want)
			}
		})
	}
}

// finalReplyFixture builds a bare conversation over a temporary session dir
// the way the transcript hot-path tests do: a runner with a frozen clock and
// a live writer whose snapshot writes are stubbed, so handle() can be driven
// directly on the test goroutine.
func finalReplyFixture(t *testing.T) *conv {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "session")
	r := NewRunner(Options{Dir: dir, Now: func() time.Time { return time.Unix(1000, 0) }, Log: io.Discard})
	c := &conv{r: r, dir: dir, rec: Record{ReplyID: "final-reply", WSKey: "key", Root: dir}}
	c.live = newLiveWriter(dir, "key", "claude", r.opts.Now, io.Discard)
	slot := &idleSnapshotSlot{}
	c.live.slot = slot
	c.live.wake = slot.RingAppended
	c.live.writeSnapshotFile = func(string, []byte, os.FileMode) error { return nil }
	return c
}

func finalReplyEvent(text string) Event {
	return Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
}

// TestHandleAccumulatesFinalReplyBlocks drives the event path a worker's
// turn-end report takes: the final blocks of one turn must all reach the
// turn reply, and an empty or whitespace final (a harness that emits one per
// message item) must never erase what the turn already accumulated.
func TestHandleAccumulatesFinalReplyBlocks(t *testing.T) {
	c := finalReplyFixture(t)
	c.handle(Event{TurnStart: true})
	c.handle(finalReplyEvent("report: all checks pass"))
	c.handle(finalReplyEvent(""))
	c.handle(finalReplyEvent("   \n  "))
	c.handle(finalReplyEvent("sign-off: done"))
	want := "report: all checks pass\n\nsign-off: done"
	if c.reply != want {
		t.Fatalf("reply = %q, want %q", c.reply, want)
	}
}

// TestHandleTurnStartClearsPriorReply proves the accumulated reply is a
// per-turn value: a new turn begins with an empty reply, so the prior turn's
// blocks never bleed into its report.
func TestHandleTurnStartClearsPriorReply(t *testing.T) {
	c := finalReplyFixture(t)
	c.handle(Event{TurnStart: true})
	c.handle(finalReplyEvent("prior turn report"))
	c.handle(finalReplyEvent("prior turn sign-off"))
	if c.reply == "" {
		t.Fatal("fixture: first turn accumulated no reply")
	}
	// The turn ends outside handle (endTurn closes it); the next beginTurn
	// sees a closed turn and resets the reply.
	c.setStatus(func() { c.turn = false })
	c.handle(Event{TurnStart: true})
	if c.reply != "" {
		t.Fatalf("prior turn reply leaked into the new turn: %q", c.reply)
	}
	c.handle(finalReplyEvent("new turn report"))
	if c.reply != "new turn report" {
		t.Fatalf("reply = %q, want %q", c.reply, "new turn report")
	}
}

// TestHandleReplayedPreTurnFinalsSkipChildReply covers the replay edge a
// child record carries: replayed final blocks at or before the record's
// TurnStartSeq belong to an earlier turn and must not accumulate into the
// reply the rejoin rebuilds, while blocks after it still do.
func TestHandleReplayedPreTurnFinalsSkipChildReply(t *testing.T) {
	c := finalReplyFixture(t)
	c.rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: "parent"}
	c.rec.TurnStartSeq = 5
	c.handle(Event{Replay: true, Seq: 3, Live: &wslive.Event{Kind: wslive.KindReply, Text: "stale pre-turn", Final: true}})
	if c.reply != "" {
		t.Fatalf("replayed pre-turn final accumulated: %q", c.reply)
	}
	c.handle(Event{Replay: true, Seq: 7, Live: &wslive.Event{Kind: wslive.KindReply, Text: "post-turn block", Final: true}})
	c.handle(Event{Replay: true, Seq: 8, Live: &wslive.Event{Kind: wslive.KindReply, Text: "sign-off", Final: true}})
	want := "post-turn block\n\nsign-off"
	if c.reply != want {
		t.Fatalf("reply = %q, want %q", c.reply, want)
	}
}