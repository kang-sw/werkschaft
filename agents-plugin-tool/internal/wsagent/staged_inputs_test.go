package wsagent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func stagedTestID(n int) string {
	return fmt.Sprintf("20261228T010203.%09dZ-abcdef01", n)
}

// One link per owner, in undeliveredStagedIDs order, between unlinked inputs
// that repeat the same text.
func stagedOwnersRecord() (Record, []string) {
	var ids []string
	for i := range 7 {
		ids = append(ids, stagedTestID(i+1))
	}
	rec := Record{
		ReplyID: "staged-worker", Backend: BackendClaude, TurnStartSeq: 5, TurnStartedAt: 1000,
		LastTurnStartedAt: 1000, Drained: 9, TurnMark: 8,
		DurableTurn: &durableTurnInput{ID: "turn", Text: "same", stagedIDs: newStagedIDList(ids[:1])},
		DurableSteers: []durableSteer{
			{ID: "s0", Text: "same"},
			{ID: "s1", Text: "same", Clean: "clean", stagedIDs: newStagedIDList(ids[1:2])},
		},
		Steered: []steeredReport{
			{Text: "same", Seq: 1, stagedIDs: ids[2:3]},
			{Text: "same", Seq: 2, Queued: []QueuedInput{{Text: "same"}, {Text: "same", stagedIDs: ids[3:4]}}},
		},
		Queued: []QueuedInput{
			{Command: &wsinbox.Command{Name: "cost"}},
			{Text: "same", After: 3},
			{Text: "same", After: 3, stagedIDs: ids[4:6]},
		},
	}
	rec.appendReports([]string{"same"}, nil)
	rec.appendReports([]string{"same"}, ids[6:])
	return rec, ids
}

func stagedReopen(t *testing.T, v any) Record {
	t.Helper()
	var got Record
	if err := json.Unmarshal(mustJSON(t, v), &got); err != nil {
		t.Fatal(err)
	}
	if got.StagedInputs != nil {
		t.Fatal("stamp was not consumed")
	}
	return got
}

func reopenedStagedIDs(t *testing.T, v any) []string {
	t.Helper()
	rec := stagedReopen(t, v)
	return rec.undeliveredStagedIDs()
}

func checkStagedIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: staged IDs = %v, want %v", what, got, want)
	}
}

func TestStagedInputsRoundTripAllOwners(t *testing.T) {
	rec, ids := stagedOwnersRecord()
	checkStagedIDs(t, "live", rec.undeliveredStagedIDs(), ids)
	for _, nested := range []any{rec.DurableTurn, rec.DurableSteers, rec.Steered, rec.Queued, rec.Reports} {
		for _, id := range ids {
			if strings.Contains(string(mustJSON(t, nested)), id) {
				t.Fatalf("%T carries %s in nested data", nested, id)
			}
		}
	}
	// Two rounds: a restored record must stamp its links again.
	for range 2 {
		rec = stagedReopen(t, rec)
		checkStagedIDs(t, "all", rec.undeliveredStagedIDs(), ids)
		checkStagedIDs(t, "turn", rec.DurableTurn.stagedIDs.list(), ids[:1])
		checkStagedIDs(t, "other steer", rec.DurableSteers[0].stagedIDs.list(), nil)
		checkStagedIDs(t, "steer", rec.DurableSteers[1].stagedIDs.list(), ids[1:2])
		checkStagedIDs(t, "steered", rec.Steered[0].stagedIDs, ids[2:3])
		checkStagedIDs(t, "nested first", rec.Steered[1].Queued[0].stagedIDs, nil)
		checkStagedIDs(t, "nested", rec.Steered[1].allStagedIDs(), ids[3:4])
		checkStagedIDs(t, "queue head", queuedStagedIDs(rec.Queued[:2]), nil)
		checkStagedIDs(t, "queue", rec.Queued[2].stagedIDs, ids[4:6])
		checkStagedIDs(t, "reports", rec.reportStagedIDs(), ids[6:])
		if rec.stagedReports[0].At != 1 {
			t.Fatalf("report link moved: %+v", rec.stagedReports)
		}
		if in := rec.Queued[2]; len(in.inboxIDs)+len(in.boardInboxIDs) != 0 {
			t.Fatalf("staged IDs leaked into delivery evidence: %+v", in)
		}
	}
	rec.Queued[1].stagedIDs = ids[:1]
	checkStagedIDs(t, "repeated ID", rec.undeliveredStagedIDs(), ids)
}

func TestStagedInputsAbsentWithoutLinks(t *testing.T) {
	rec, _ := stagedOwnersRecord()
	rec.DurableTurn.stagedIDs = nil
	rec.DurableSteers[1].stagedIDs = nil
	rec.Steered[0].stagedIDs = nil
	rec.Steered[1].Queued[1].stagedIDs = nil
	rec.Queued[2].stagedIDs = nil
	rec.stagedReports = nil
	if raw := rec.stagedInputs(); raw != nil {
		t.Fatalf("stamp without links: %s", raw)
	}
	if strings.Contains(string(mustJSON(t, rec)), "staged_inputs") {
		t.Fatal("unlinked record gained a member")
	}
	checkStagedIDs(t, "none", rec.undeliveredStagedIDs(), nil)
}

// The frozen writer keeps the stamp while it edits, takes or replaces inputs.
// Only the owner it touched may lose links, and no input may gain one.
func TestStagedInputsOldWriter(t *testing.T) {
	rec, ids := stagedOwnersRecord()
	raw := mustJSON(t, rec)
	turn, steer, steered, queue, reports := ids[:1], ids[1:2], ids[2:4], ids[4:6], ids[6:]
	for _, tc := range []struct {
		name string
		edit func(*preSidecarRecord)
		want [][]string
	}{
		{"unrelated", func(r *preSidecarRecord) { r.Label = "old writer" }, [][]string{turn, steer, steered, queue, reports}},
		{"turn settled", func(r *preSidecarRecord) { r.DurableTurn = nil }, [][]string{steer, steered, queue, reports}},
		{"turn replaced", func(r *preSidecarRecord) { r.DurableTurn = &durableTurnInput{ID: "next", Text: "same"} }, [][]string{steer, steered, queue, reports}},
		{"other steer taken", func(r *preSidecarRecord) { r.DurableSteers = r.DurableSteers[1:] }, [][]string{turn, steer, steered, queue, reports}},
		{"steer replaced", func(r *preSidecarRecord) { r.DurableSteers[1].ID = "s2" }, [][]string{turn, steered, queue, reports}},
		{"steer text", func(r *preSidecarRecord) { r.DurableSteers[1].Text = "other" }, [][]string{turn, steered, queue, reports}},
		{"steered taken", func(r *preSidecarRecord) { r.Steered = r.Steered[1:] }, [][]string{turn, steer, queue, reports}},
		{"nested text", func(r *preSidecarRecord) { r.Steered[1].Queued[1].Text = "other" }, [][]string{turn, steer, queue, reports}},
		{"queue shifted", func(r *preSidecarRecord) { r.Queued = r.Queued[1:] }, [][]string{turn, steer, steered, reports}},
		{"queue taken and refilled", func(r *preSidecarRecord) {
			r.Queued = []QueuedInput{r.Queued[1], r.Queued[2], {Text: "same", After: 3}}
		}, [][]string{turn, steer, steered, reports}},
		{"queue text", func(r *preSidecarRecord) { r.Queued[1].Text = "other" }, [][]string{turn, steer, steered, reports}},
		{"report taken", func(r *preSidecarRecord) { r.Reports = r.Reports[1:] }, [][]string{turn, steer, steered, queue}},
		// The replacement is byte-identical, so only the turn boundary tells.
		{"identical replacement", func(r *preSidecarRecord) { r.TurnStartedAt, r.TurnStartSeq = 2000, 6 }, [][]string{turn, steer}},
		{"identical redrain", func(r *preSidecarRecord) { r.Drained++ }, [][]string{turn, steer}},
		{"other lead", func(r *preSidecarRecord) { r.ReplyID = "another" }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var old preSidecarRecord
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(old.unknown["staged_inputs"]), ids[0]) {
				t.Fatal("old writer lost the stamp")
			}
			tc.edit(&old)
			got := stagedReopen(t, old)
			checkStagedIDs(t, "restored", got.undeliveredStagedIDs(), slices.Concat(tc.want...))
			if !slices.Equal(mustJSON(t, got.Queued), mustJSON(t, old.Queued)) || !slices.Equal(got.Reports, old.Reports) || got.Label != old.Label {
				t.Fatal("restore changed the old writer's data")
			}
			// A dropped link stays dropped in the next write.
			checkStagedIDs(t, "rewritten", reopenedStagedIDs(t, got), slices.Concat(tc.want...))
		})
	}
}

func TestStagedInputsCorruptStamp(t *testing.T) {
	rec, ids := stagedOwnersRecord()
	var members map[string]json.RawMessage
	if err := json.Unmarshal(mustJSON(t, rec), &members); err != nil {
		t.Fatal(err)
	}
	stamp := string(members["staged_inputs"])
	many := make([]string, maxStagedInputIDs+1)
	for i := range many {
		many[i] = stagedTestID(i)
	}
	tooMany, _ := json.Marshal(stagedInputStamp{Turn: &stagedOwner{IDs: many, Fingerprint: rec.stagedTurnFingerprint(many)}})
	badID, _ := json.Marshal(stagedInputStamp{Turn: &stagedOwner{IDs: []string{"../x"}, Fingerprint: rec.stagedTurnFingerprint([]string{"../x"})}})
	badAt := []stagedLink{{At: 99, IDs: ids[:1]}, {At: -1, IDs: ids[:1]}, {At: 1, Input: 9, IDs: ids[:1]}, {At: 1, Input: -1, IDs: ids[:1]}}
	outside, _ := json.Marshal(stagedInputStamp{
		Steered: &stagedList{Links: badAt, Fingerprint: rec.stagedListFingerprint("steered", rec.Steered, badAt)},
		Queue:   &stagedList{Links: badAt[:2], Fingerprint: rec.stagedListFingerprint("queue", rec.Queued, badAt[:2])},
		Reports: &stagedList{Links: badAt[:2], Fingerprint: rec.stagedListFingerprint("reports", rec.Reports, badAt[:2])},
	})
	for name, raw := range map[string]string{
		"wrong type":    `{"queue":false}`,
		"not an object": `[1]`,
		"null":          `null`,
		"empty":         `{}`,
		"no print":      `{"turn":{"ids":["` + ids[0] + `"]}}`,
		"too many":      string(tooMany),
		"bad ID":        string(badID),
		"outside":       string(outside),
		"oversized":     `{"pad":"` + strings.Repeat("x", maxStagedInputBytes) + `",` + stamp[1:],
	} {
		t.Run(name, func(t *testing.T) {
			changed := maps.Clone(members)
			changed["staged_inputs"] = json.RawMessage(raw)
			got := stagedReopen(t, changed)
			checkStagedIDs(t, "corrupt", got.undeliveredStagedIDs(), nil)
			if len(got.Queued) != len(rec.Queued) || got.DurableTurn == nil {
				t.Fatal("corrupt stamp damaged the record")
			}
		})
	}
	// Changing an ID breaks only the owner that names it.
	changed := maps.Clone(members)
	changed["staged_inputs"] = json.RawMessage(strings.Replace(stamp, ids[0], stagedTestID(77), 1))
	checkStagedIDs(t, "forged ID", reopenedStagedIDs(t, changed), ids[1:])
}

func TestStagedInputsBoundedEncode(t *testing.T) {
	rec := Record{ReplyID: "bounded", Backend: BackendClaude}
	for i := range maxStagedInputIDs + 5 {
		rec.Queued = append(rec.Queued, QueuedInput{Text: "x", stagedIDs: []string{stagedTestID(i)}})
	}
	rec.DurableTurn = &durableTurnInput{ID: "turn", stagedIDs: newStagedIDList([]string{"invalid"})}
	if n := len(rec.stagedInputs()); n == 0 || n > maxStagedInputBytes {
		t.Fatalf("stamp bytes = %d", n)
	}
	got := reopenedStagedIDs(t, rec)
	if len(got) != maxStagedInputIDs || got[0] != stagedTestID(0) || got[len(got)-1] != stagedTestID(maxStagedInputIDs-1) {
		t.Fatalf("kept %d IDs", len(got))
	}
}

func TestStagedInputsReportsDoNotResurrect(t *testing.T) {
	id, next := stagedTestID(1), stagedTestID(2)
	var rec Record
	rec.appendReports([]string{"same"}, []string{id})
	before := rec
	checkStagedIDs(t, "taken", rec.takeReports(), []string{id})
	if rec.Reports != nil || rec.stagedReports != nil {
		t.Fatalf("take left %+v", rec)
	}
	rec.appendReports([]string{"same"}, nil)
	checkStagedIDs(t, "same text after take", rec.reportStagedIDs(), nil)

	// Other writers clear Reports without the helper.
	rec = before
	rec.Reports = nil
	checkStagedIDs(t, "cleared", rec.reportStagedIDs(), nil)
	rec.appendReports([]string{"same"}, nil)
	rec.appendReports([]string{"same"}, []string{next})
	checkStagedIDs(t, "same text after clear", rec.reportStagedIDs(), []string{next})
	checkStagedIDs(t, "earlier copy", before.reportStagedIDs(), []string{id})
}

func TestStagedInputsMigrationClone(t *testing.T) {
	rec, ids := stagedOwnersRecord()
	rec.StagedInputs = json.RawMessage(`{}`)
	out := cloneMigrationRecord(rec)
	checkStagedIDs(t, "clone", out.undeliveredStagedIDs(), ids)
	for _, owned := range [][]string{
		out.DurableTurn.stagedIDs.list(), out.DurableSteers[1].stagedIDs.list(), out.Steered[0].stagedIDs,
		out.Steered[1].Queued[1].stagedIDs, out.Queued[2].stagedIDs, out.stagedReports[0].IDs,
	} {
		owned[0] = "changed"
	}
	out.stagedReports[0].At = 0
	out.StagedInputs[0] = 'x'
	checkStagedIDs(t, "source", rec.undeliveredStagedIDs(), ids)
	if rec.stagedReports[0].At != 1 || string(rec.StagedInputs) != `{}` {
		t.Fatal("clone shares its stamp or report links")
	}
}

func TestStagedInputsAdmissionRetry(t *testing.T) {
	queued, reported, left := stagedTestID(1), stagedTestID(2), stagedTestID(3)
	c, p := newQueuedMailWorker(t, ProcessDurable, nil)
	rest := []QueuedInput{{Text: "later", stagedIDs: []string{left}}}
	if err := c.update(func(rec *Record) {
		rec.DurableTurn = nil
		rec.Queued = append([]QueuedInput{{Text: "now", stagedIDs: []string{queued}}}, rest...)
		rec.appendReports([]string{"report"}, []string{reported})
	}); err != nil {
		t.Fatal(err)
	}
	p.rejectPrompt = true
	committed, err := c.admitDurableTurn("now report", rest, 1, 1000, false, true, false, false)
	if !committed || err == nil {
		t.Fatalf("admission = %v, %v; want a committed turn with a refused prompt", committed, err)
	}
	check := func(where string, rec Record) {
		t.Helper()
		if len(rec.Queued) != 1 || len(rec.Reports) != 0 {
			t.Fatalf("%s: queue=%+v reports=%v", where, rec.Queued, rec.Reports)
		}
		checkStagedIDs(t, where+" turn", rec.DurableTurn.stagedIDs.list(), []string{queued, reported})
		checkStagedIDs(t, where, rec.undeliveredStagedIDs(), []string{queued, reported, left})
	}
	check("memory", c.record())
	// The retry after a restart has only the stored record.
	stored := queuedMailSnapshot(t, c)
	check("stored", stored)
	c.rec = stored
	p.rejectPrompt = false
	if err := c.submitDurableTurn(c.rec.DurableTurn); err != nil {
		t.Fatal(err)
	}
	if p.prompt != "now report" {
		t.Fatalf("retried prompt = %q", p.prompt)
	}
	check("retried", c.record())
}

func sendStagedSteer(t *testing.T, c *conv, text string, staged bool) string {
	t.Helper()
	entry := wsinbox.Entry{Parts: []string{text}, User: true, Steer: true, SentAt: 1700000000000}
	if staged {
		on := true
		entry.StagedActions = []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: "topic", On: &on}}
	}
	name, _, err := wsinbox.Send(c.inbox, entry, c.r.opts.Now())
	if err != nil {
		t.Fatal(err)
	}
	return (wsinbox.Record{Name: name}).ID()
}

// A lead steer that its turn never takes returns to the queue with its link.
func TestStagedInputsLeadSteer(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed"} {
		t.Run(transport, func(t *testing.T) {
			c, _ := newBoardSteerLead(t, transport)
			sendStagedSteer(t, c, "plain", false)
			c.steer()
			id := sendStagedSteer(t, c, "staged", true)
			c.steer()
			checkStagedIDs(t, "memory", c.rec.undeliveredStagedIDs(), []string{id})
			stored := queuedMailSnapshot(t, c)
			checkStagedIDs(t, "stored", stored.undeliveredStagedIDs(), []string{id})
			if len(stored.Queued) != 0 {
				t.Fatalf("steer still queued: %+v", stored.Queued)
			}
			if transport == "Werk" {
				if err := c.update(requeueDurableSteers); err != nil {
					t.Fatal(err)
				}
			} else {
				c.requeueSteered()
			}
			for where, rec := range map[string]Record{"memory": c.record(), "stored": queuedMailSnapshot(t, c)} {
				if len(rec.Queued) != 2 || len(rec.DurableSteers)+len(rec.Steered) != 0 {
					t.Fatalf("%s: requeued %+v", where, rec.Queued)
				}
				checkStagedIDs(t, where+" plain", rec.Queued[0].stagedIDs, nil)
				checkStagedIDs(t, where+" staged", rec.Queued[1].stagedIDs, []string{id})
			}
		})
	}
}

// A worker's untaken steer settles into Reports. The live record must publish
// the same links as the settlement write.
func TestStagedInputsWorkerSettlement(t *testing.T) {
	c, _ := newQueuedMailWorker(t, ProcessDurable, nil)
	id := sendStagedSteer(t, c, "staged", true)
	c.steer()
	if len(c.rec.DurableSteers) != 1 {
		t.Fatalf("durable steers = %+v", c.rec.DurableSteers)
	}
	checkStagedIDs(t, "steer", c.rec.DurableSteers[0].stagedIDs.list(), []string{id})
	if err := c.checkpointChildTurn(TurnResult{Status: TurnDone, mark: 1}, false, ""); err != nil {
		t.Fatal(err)
	}
	check := func(where string, rec Record) {
		t.Helper()
		if len(rec.Reports) != 1 || len(rec.DurableSteers) != 0 || rec.DurableTurn != nil {
			t.Fatalf("%s: reports=%v steers=%+v turn=%+v", where, rec.Reports, rec.DurableSteers, rec.DurableTurn)
		}
		checkStagedIDs(t, where, rec.reportStagedIDs(), []string{id})
	}
	check("settlement write", queuedMailSnapshot(t, c))
	check("memory", c.record())
	if err := c.update(func(rec *Record) { rec.Label = "later write" }); err != nil {
		t.Fatal(err)
	}
	check("later write", queuedMailSnapshot(t, c))
}

// Native worker steers requeue in order, and only the staged one keeps a link.
func TestStagedInputsWorkerRequeue(t *testing.T) {
	c, p := newQueuedMailWorker(t, ProcessExternal, nil)
	c.proc = &boardConfirmedProc{p}
	id := sendStagedSteer(t, c, "staged", true)
	c.steer()
	if len(c.steered) != 1 {
		t.Fatalf("steered = %+v", c.steered)
	}
	stored := queuedMailSnapshot(t, c)
	checkStagedIDs(t, "stored steer", stored.undeliveredStagedIDs(), []string{id})
	c.steered = append([]steeredReport{{Text: "plain"}}, c.steered...)
	c.requeueSteered()
	rec := queuedMailSnapshot(t, c)
	if len(rec.Reports) != 2 || len(rec.stagedReports) != 1 || rec.stagedReports[0].At != 1 {
		t.Fatalf("reports=%v links=%+v", rec.Reports, rec.stagedReports)
	}
	checkStagedIDs(t, "requeued", rec.reportStagedIDs(), []string{id})
}
