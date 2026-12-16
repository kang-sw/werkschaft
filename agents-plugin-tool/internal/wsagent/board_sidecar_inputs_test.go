package wsagent

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func newBoardSidecarLead(t *testing.T) (*conv, *uint64) {
	t.Helper()
	var rev uint64
	rec := Record{Lead: true, Backend: BackendClaude, Root: t.TempDir(), WSKey: "board-lead", WhiteboardOnly: true, BoardSidecarEnabled: true}
	rec.ReplyID = wsmailbox.ReplyID(rec.WSKey)
	c := &conv{rec: rec}
	c.r = &Runner{convs: map[string]*conv{rec.ReplyID: c}, opts: Options{
		WhiteboardRevision: func(_, _ string) uint64 { return rev },
	}}
	return c, &rev
}

func sidecarInteraction(t *testing.T, c *conv, id string) *BoardSidecarWarning {
	t.Helper()
	c.noteBoardSidecarInputs([]QueuedInput{{User: true, WhiteboardFirst: true, inboxIDs: []string{id}}})
	c.snapshotBoardRevision()
	ids, warning, resident := c.r.BoardSidecarInputs(c.rec.WSKey)
	if !resident || warning == nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("resident=%v warning=%v ids=%v", resident, warning, ids)
	}
	return warning
}

func checkSidecarAdvisory(t *testing.T, c *conv, want int) {
	t.Helper()
	input := c.turnInput("wake", false)
	if got := strings.Count(input, "<"+passiveAdvisoryBlockName+">"); got != want {
		t.Fatalf("got %d advisories, want %d in %q", got, want, input)
	}
	c.passive.ack(c.passiveTook)
	c.passiveTook = nil
}

func TestBoardSidecarWarningAfterLeadTurn(t *testing.T) {
	t.Run("before admission", func(t *testing.T) {
		c, _ := newBoardSidecarLead(t)
		sidecarInteraction(t, c, "first")
		c.stageWhiteboardNudge("", longReply)
		checkSidecarAdvisory(t, c, 1)
		checkSidecarAdvisory(t, c, 0)
	})
	for _, when := range []string{"no commit", "commit before turn end", "commit after turn end"} {
		t.Run(when, func(t *testing.T) {
			c, rev := newBoardSidecarLead(t)
			warning := sidecarInteraction(t, c, "first")
			warning.Admit()
			if when == "commit before turn end" {
				warning.Commit()
				*rev = 1
			}
			c.stageWhiteboardNudge("", longReply)
			c.noteBoardSidecarInputs(nil)
			checkSidecarAdvisory(t, c, 0)
			if when == "commit after turn end" {
				warning.Commit()
				*rev = 1
			}
			warning.Finish()
			if when == "no commit" {
				checkSidecarAdvisory(t, c, 1)
			}
			checkSidecarAdvisory(t, c, 0)
			if c.passive.advisoryPending() {
				t.Fatal("settled warning still pending")
			}
		})
	}
}

func TestBoardSidecarEarlierCommitDoesNotCreditNewTurn(t *testing.T) {
	for _, when := range []string{"before staging", "after staging"} {
		t.Run(when, func(t *testing.T) {
			c, rev := newBoardSidecarLead(t)
			first := sidecarInteraction(t, c, "first")
			first.Admit()
			c.stageWhiteboardNudge("", longReply)
			second := sidecarInteraction(t, c, "second")
			if first == second {
				t.Fatal("new user inherited pending warning")
			}
			checkSidecarAdvisory(t, c, 0)
			if when == "after staging" {
				c.stageWhiteboardNudge("", longReply)
			}
			first.Commit()
			*rev = 1
			first.Finish()
			if when == "before staging" {
				c.stageWhiteboardNudge("", longReply)
			}
			checkSidecarAdvisory(t, c, 1)
			checkSidecarAdvisory(t, c, 0)
		})
	}
}

func TestBoardSidecarInputsSteerAndPassiveWake(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	key := c.rec.WSKey
	first := sidecarInteraction(t, c, "original")
	first.Admit()
	c.noteBoardSidecarInputs([]QueuedInput{{inboxIDs: []string{"system"}}})
	ids, cell, _ := c.r.BoardSidecarInputs(key)
	if cell != first || !slices.Equal(ids, []string{"original"}) {
		t.Fatalf("passive wake replaced pending interaction: %v", ids)
	}
	ids[0] = "mutated"
	c.noteSteerWhiteboard([]wsinbox.Record{
		{Name: "notice.json", Entry: wsinbox.Entry{EventID: "exec"}},
		{Name: "steer.json", Entry: wsinbox.Entry{WhiteboardFirst: true}},
	})
	ids, cell, _ = c.r.BoardSidecarInputs(key)
	if cell == nil || cell == first || !slices.Equal(ids, []string{"original", "steer"}) {
		t.Fatalf("steer did not extend the owned input set: %v", ids)
	}
	first.Finish()
	c.noteBoardSidecarInputs([]QueuedInput{{User: true}})
	if ids, _, resident := c.r.BoardSidecarInputs(key); !resident || len(ids) != 0 {
		t.Fatalf("unidentified user input inherited history: %v", ids)
	}
}
