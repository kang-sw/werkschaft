package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

func TestBoardSidecarQueuedInputLegacyRewrite(t *testing.T) {
	const id = "20261217T010203.000000000Z-abcdef01"
	const text = "private queued answer"
	c, _ := newBoardSidecarLead(t)
	rec := c.rec
	rec.Queued = []QueuedInput{
		{Command: &wsinbox.Command{Name: "cost"}},
		{User: true, Text: text, WhiteboardFirst: true, After: 7, inboxIDs: []string{id}},
	}
	raw := mustJSON(t, rec)
	var old preSidecarRecord
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(old.unknown["board_sidecar_queue"]), id) || strings.Count(string(raw), text) != 1 ||
		strings.Contains(string(mustJSON(t, rec.Queued)), id) {
		t.Fatalf("expected top-level delivery evidence without duplicated text: %s", raw)
	}
	old.Label = "old writer"
	reopen := func(t *testing.T, old preSidecarRecord) Record {
		t.Helper()
		var got Record
		if err := json.Unmarshal(mustJSON(t, old), &got); err != nil {
			t.Fatal(err)
		}
		if got.Label != old.Label || got.BoardSidecarQueue != nil || !got.BoardSidecarEnabled {
			t.Fatal("lost legacy edit or failed to consume queue stamp")
		}
		return got
	}
	c.rec = reopen(t, old)
	if state := c.r.QueuedInboxState(rec.ReplyID); !state.HasQueued || len(state.IDs) != 0 {
		t.Fatalf("recovery leaked into dashboard delivery evidence: %+v", state)
	}
	// A new writer consumes the command and checkpoints the remainder.
	_, _, c.rec.Queued = nextTurn(c.rec.Queued)
	if err := json.Unmarshal(mustJSON(t, c.rec), &c.rec); err != nil {
		t.Fatal(err)
	}
	c.noteBoardSidecarInputs(c.rec.Queued)
	if ids, _, _ := c.r.BoardSidecarInputs(rec.WSKey); !slices.Equal(ids, []string{id}) {
		t.Fatalf("legacy rewrite lost delivery: %v", ids)
	}
	c.rec.Queued = nil
	if strings.Contains(string(mustJSON(t, c.rec)), "board_sidecar_queue") {
		t.Fatal("delivered input left stale evidence")
	}

	for _, edit := range []string{"text", "coverage", "shift", "reorder", "id", "malformed"} {
		t.Run(edit, func(t *testing.T) {
			changed := old
			changed.Queued = slices.Clone(old.Queued)
			changed.unknown = maps.Clone(old.unknown)
			switch edit {
			case "text":
				changed.Queued[1].Text = "another answer"
			case "coverage":
				changed.Queued[1].After++
			case "shift":
				changed.Queued = changed.Queued[1:]
			case "reorder":
				slices.Reverse(changed.Queued)
			case "id":
				stamp := string(old.unknown["board_sidecar_queue"])
				changed.unknown["board_sidecar_queue"] = json.RawMessage(strings.Replace(stamp, id, "20261217T010204.000000000Z-abcdef02", 1))
			case "malformed":
				changed.unknown["board_sidecar_queue"] = json.RawMessage(`{"ids":false}`)
			}
			got := reopen(t, changed)
			if strings.Contains(string(mustJSON(t, got)), "board_sidecar_queue") || !slices.Equal(mustJSON(t, got.Queued), mustJSON(t, changed.Queued)) {
				t.Fatalf("stale delivery credited or legacy edit lost: %+v", got.Queued)
			}
		})
	}

	// Both released writers (v0.55.0 record.go:313-373 and v0.55.11
	// record.go:355-425) preserve unknown top-level members across a legacy
	// read-modify-write. Exercise the real on-disk store: HEAD writes the
	// record, an old writer rewrites an unrelated field through its legacy
	// codec, and a fresh HEAD read reopens the record from disk.
	for _, version := range []string{"v0.55.0", "v0.55.11"} {
		t.Run("store-reopen/"+version, func(t *testing.T) {
			dir := t.TempDir()
			sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
			if err := writeRecord(sessionDir, rec); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(recordPath(sessionDir))
			if err != nil {
				t.Fatal(err)
			}
			var old preSidecarRecord
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(old.unknown["board_sidecar_enabled"]), "true") || !strings.Contains(string(old.unknown["board_sidecar_queue"]), id) {
				t.Fatalf("legacy reader lost additive top-level members: %s", raw)
			}
			old.Label = "old writer " + version
			legacyRaw, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeFileAtomic(recordPath(sessionDir), append(legacyRaw, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			reopened, err := readRecord(sessionDir)
			if err != nil {
				t.Fatal(err)
			}
			if reopened.Label != old.Label || !reopened.BoardSidecarEnabled || !reopened.WhiteboardOnly {
				t.Fatalf("reopened record lost opt-in or legacy edit: label=%q sidecar=%v whiteboard_only=%v", reopened.Label, reopened.BoardSidecarEnabled, reopened.WhiteboardOnly)
			}
			if reopened.BoardSidecarQueue != nil || len(reopened.Queued) != 2 || !slices.Equal(reopened.Queued[1].boardInboxIDs, []string{id}) || reopened.Queued[1].Text != text {
				t.Fatalf("reopened record lost queued delivery: queue=%s queued=%+v", reopened.BoardSidecarQueue, reopened.Queued)
			}
		})
	}
}

func TestBoardSidecarActiveLegacyRewrite(t *testing.T) {
	for _, kind := range []string{"external", "durable"} {
		t.Run(kind, func(t *testing.T) {
			c, _ := newBoardSidecarLead(t)
			rec := c.rec
			rec.TurnStartedAt, rec.TurnStartSeq, rec.TurnMark = 111, 22, 3
			const prose = "private answer"
			if kind == "external" {
				rec.HolderID = "held"
			} else {
				rec.Backend, rec.TurnOpen = BackendWerk, true
				rec.DurableTurn = &durableTurnInput{ID: "active", Text: prose}
			}
			var ids []string
			for i := 0; i <= wsinbox.DrainedCap; i++ {
				ids = append(ids, fmt.Sprintf("20261217T010203.000000000Z-%08x", i))
			}
			c.publishBoardSidecarInputs(ids)
			rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
			var old preSidecarRecord
			if err := json.Unmarshal(mustJSON(t, rec), &old); err != nil {
				t.Fatal(err)
			}
			stamp := string(old.unknown["board_sidecar_active"])
			if !strings.Contains(stamp, ids[1]) || strings.Contains(stamp, ids[0]) || strings.Contains(stamp, prose) {
				t.Fatalf("invalid bounded top-level stamp %s", stamp)
			}
			old.Label = "legacy edit"
			old.HolderSeq++
			old.Sends++ // a later held input has not been delivered
			reopen := func(old preSidecarRecord) Record {
				t.Helper()
				var got Record
				if err := json.Unmarshal(mustJSON(t, old), &got); err != nil || got.Label != old.Label {
					t.Fatalf("reopen after old rewrite: %v label=%q", err, got.Label)
				}
				return got
			}
			got := reopen(old)
			if got.BoardSidecarActive == nil || !slices.Equal(got.BoardSidecarActive.IDs, ids[1:]) {
				t.Fatal("legacy writer lost the active tail")
			}
			for _, edit := range []string{"lead", "key", "backend", "holder", "time", "seq", "mark", "open", "closed", "generation", "turn", "id", "malformed", "disabled"} {
				changed := old
				changed.unknown = maps.Clone(old.unknown)
				switch edit {
				case "lead":
					changed.ReplyID = "other"
				case "key":
					changed.WSKey = "other"
				case "backend":
					changed.Backend = BackendCodex
				case "holder":
					changed.HolderID = "other"
				case "time":
					changed.TurnStartedAt++
				case "seq":
					changed.TurnStartSeq++
				case "mark":
					changed.TurnMark++
				case "open":
					changed.TurnOpen = !changed.TurnOpen
				case "closed":
					changed.ClosedAt = "2026-12-17T00:00:00Z"
				case "generation":
					changed.OpenGen++
				case "turn":
					changed.DurableTurn = &durableTurnInput{ID: "new", Text: prose}
				case "id":
					changed.unknown["board_sidecar_active"] = json.RawMessage(strings.Replace(stamp, ids[1], ids[0], 1))
				case "malformed":
					changed.unknown["board_sidecar_active"] = json.RawMessage(`{"ids":false}`)
				case "disabled":
					delete(changed.unknown, "board_sidecar_enabled")
				}
				if reopened := reopen(changed); reopened.BoardSidecarActive != nil || strings.Contains(string(mustJSON(t, reopened)), "board_sidecar_active") {
					t.Fatalf("retained stale evidence after %s", edit)
				}
			}
		})
	}
}

func TestBoardSidecarQueuedInputScope(t *testing.T) {
	const id = "20261217T010203.000000000Z-abcdef01"
	c, _ := newBoardSidecarLead(t)
	rec := c.rec
	rec.Queued = []QueuedInput{{User: true, Text: "answer", inboxIDs: []string{id}}}
	assertOmitted := func(rec Record) {
		t.Helper()
		if raw := string(mustJSON(t, rec)); strings.Contains(raw, "board_sidecar_queue") || strings.Contains(raw, id) {
			t.Fatalf("unexpected queue evidence: %s", raw)
		}
	}
	rec.BoardSidecarEnabled = false
	assertOmitted(rec)
	rec.BoardSidecarEnabled, rec.Lead = true, false
	assertOmitted(rec)
	rec.Lead, rec.Parent = true, &ParentRef{Kind: ParentConversation}
	assertOmitted(rec)
	rec.Parent = nil
	rec.Queued[0].User = false
	assertOmitted(rec)
	rec.Queued[0].User = true
	rec.Queued = append(rec.Queued, make([]QueuedInput, wsinbox.DrainedCap)...)
	assertOmitted(rec)
}

func TestBoardSidecarActiveWriteFailureReleasesHeldInput(t *testing.T) {
	c, p := newBoardSteerLead(t, "plain")
	c.rec.HolderID, c.rec.TurnOpen, c.turn = "held", false, false

	// Drive the loop synchronously, consuming each page send's only wake.
	send := func(text string) string {
		t.Helper()
		name, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
			Parts: []string{text}, User: true, WhiteboardFirst: true,
		}, c.r.opts.Now())
		if err != nil {
			t.Fatal(err)
		}
		c.r.InboxChanged(c.id)
		wstestutil.WaitSignal(t, "page send", c.inboxC)
		c.inboxChanged()
		return (wsinbox.Record{Name: name}).ID()
	}
	first := send("first question")
	next := send("held follow-up")
	saved := queuedMailSnapshot(t, c)
	if !c.turn || saved.TurnOpen || saved.BoardSidecarActive == nil || !slices.Equal(saved.BoardSidecarActive.IDs, []string{first}) {
		t.Fatalf("missing holder-backed first turn: open=%v stamp=%+v", saved.TurnOpen, saved.BoardSidecarActive)
	}
	if c.held != 1 || len(c.inboxC) != 0 || !strings.Contains(p.prompt, "first question") {
		t.Fatalf("follow-up must be held with no wake left: held=%d prompt=%q", c.held, p.prompt)
	}

	failed := false
	c.onPersistRecord = func(rec Record) error {
		if !failed && rec.BoardSidecarActive == nil {
			failed = true
			return errors.New("failed to retire active board inputs")
		}
		return nil
	}
	settled := c.settleC
	var callbacks int
	var successor chan struct{}
	c.r.opts.OnLeadTurnSettled = func(id string, snap LeadTurnSnapshot) {
		callbacks++
		successor = c.settleC
		if id != c.id || snap.TurnReply != longReply {
			t.Errorf("unexpected settlement for %q: %+v", id, snap)
		}
	}
	c.reply = longReply
	c.endTurn("", false)

	if !failed {
		t.Fatal("active stamp retirement never attempted")
	}
	if !c.turn || c.held != 0 || !strings.Contains(p.prompt, "held follow-up") || strings.Count(p.prompt, sidecarOnlyAdvisory) != 1 {
		t.Fatalf("turn end must submit the follow-up with one warning: held=%d callbacks=%d prompt=%q", c.held, callbacks, p.prompt)
	}
	wstestutil.WaitSignal(t, "first turn settlement", settled)
	saved = queuedMailSnapshot(t, c)
	if c.recordDirty || saved.BoardSidecarActive == nil || !slices.Equal(saved.BoardSidecarActive.IDs, []string{next}) {
		t.Fatalf("stale delivery after retry: dirty=%v stamp=%+v", c.recordDirty, saved.BoardSidecarActive)
	}
	if callbacks != 1 || c.settled.n != 1 || c.settleC != successor || c.pendingSettlement != nil {
		t.Fatalf("expected one completed settlement: callbacks=%d settled=%d pending=%+v", callbacks, c.settled.n, c.pendingSettlement)
	}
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
	recs := []wsinbox.Record{
		{Name: "notice.json", Entry: wsinbox.Entry{EventID: "exec"}},
		{Name: "steer.json", Entry: wsinbox.Entry{WhiteboardFirst: true}},
	}
	c.noteSteerWhiteboard(recs)
	if ids, cell, _ = c.r.BoardSidecarInputs(key); cell != first || !slices.Equal(ids, []string{"original"}) {
		t.Fatalf("pending steer took over the interaction: %v", ids)
	}
	c.acceptBoardSteer(c.boardSteerIDs(recs))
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

func TestBoardSidecarInputCacheLifetime(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	ids := make([]string, wsinbox.DrainedCap)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	c.publishBoardSidecarInputs(ids)
	deliveries, initial, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	// Publish a steer while the read is in flight. No conversation lock
	// should block the receipt, and the next snapshot must share the read.
	if len(deliveries) != len(ids) {
		t.Fatal("missing initial deliveries")
	}
	c.noteBoardSidecarInputs(nil)
	passive, warning, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	if warning == initial || !slices.Equal(passive, deliveries) {
		t.Fatal("passive wake must replace the settled warning and retain its inputs")
	}
	_, err := passive[1].Stamp(func() (BoardInputStamp, error) {
		c.acceptBoardSteer([]string{"new"})
		return BoardInputStamp{InboxID: ids[1]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	next, _, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	if len(next) != wsinbox.DrainedCap || !slices.Equal(next[:len(next)-1], deliveries[1:]) || next[len(next)-1].ID() != "new" {
		t.Fatal("steer did not retain exactly the bounded tail")
	}
	c.publishBoardSidecarInputs(ids[:2])
	reused, _, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	if len(reused) != 2 || reused[0] == deliveries[0] || reused[1] != deliveries[1] {
		t.Fatal("only continuously present IDs should retain their evidence")
	}
	if got, err := reused[1].Stamp(func() (BoardInputStamp, error) {
		return BoardInputStamp{}, errors.New("reread retained delivery")
	}); err != nil || got.InboxID != ids[1] {
		t.Fatalf("lost in-flight read: %+v, %v", got, err)
	}
}

func TestBoardSidecarInputsFailedHandoffRestoresEvidence(t *testing.T) {
	c, p := newBoardSteerLead(t, "plain")
	first := sidecarInteraction(t, c, "A")
	before, _, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	c.rec.Queued = []QueuedInput{{User: true, Text: "new answer", inboxIDs: []string{"B"}}}
	c.turn = false
	var during *BoardSidecarWarning
	c.proc = transcriptSendProbe{Process: p, send: func(string) error {
		during = boardSteerSnapshot(t, c, "B")
		return errors.New("send failed")
	}}
	c.kickInput()
	after, warning, _ := c.r.BoardSidecarDeliveries(c.rec.WSKey)
	if during == nil || warning != first || !slices.Equal(after, before) {
		t.Fatal("failed handoff lost prior delivery cells or warning")
	}
}
