package wsagent

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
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
	// Enough well-formed IDs to outgrow what this record's texts can justify.
	many := make([]string, rec.stagedInputLimit()/len(stagedTestID(0)))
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
		"oversized":     `{"pad":"` + strings.Repeat("x", rec.stagedInputLimit()) + `",` + stamp[1:],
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

// Every store keeps all its links over a restart, however many there are. The
// last entry is the one that revokes, so a cut tail would lose an OFF.
func TestStagedInputsKeepEveryLink(t *testing.T) {
	// Enough for the stamp to outgrow the fixed allowance in every store.
	const n = 12000
	ids, texts := make([]string, n), make([]string, n)
	for i := range n {
		ids[i], texts[i] = stagedTestID(i), "x"
	}
	off := false
	texts[n-1] = wsinbox.StagedAction{Kind: wsinbox.ActionTopicRubberStamp, Topic: "topic", On: &off}.RequestLine()
	for name, fill := range map[string]func(*Record){
		"turn": func(rec *Record) {
			rec.DurableTurn = &durableTurnInput{ID: "turn", Text: strings.Join(texts, "\n"), stagedIDs: newStagedIDList(ids)}
		},
		"durable steers": func(rec *Record) {
			for i, id := range ids {
				rec.DurableSteers = append(rec.DurableSteers, durableSteer{ID: fmt.Sprintf("report-%032d", i), Text: texts[i], stagedIDs: newStagedIDList([]string{id})})
			}
		},
		"confirmed steers": func(rec *Record) {
			for i, id := range ids {
				rec.Steered = append(rec.Steered, steeredReport{Text: texts[i], Seq: i + 1, stagedIDs: []string{id}})
			}
		},
		"lead steer inputs": func(rec *Record) {
			rec.Steered = []steeredReport{{Text: strings.Join(texts, "\n\n"), Seq: 1}}
			for i, id := range ids {
				rec.Steered[0].Queued = append(rec.Steered[0].Queued, QueuedInput{Text: texts[i], stagedIDs: []string{id}})
			}
		},
		"queue": func(rec *Record) {
			for i, id := range ids {
				rec.Queued = append(rec.Queued, QueuedInput{Text: texts[i], stagedIDs: []string{id}})
			}
		},
		"reports": func(rec *Record) {
			rec.Reports = texts
			for i, id := range ids {
				rec.stagedReports = append(rec.stagedReports, stagedReport{At: i, Text: texts[i], IDs: []string{id}})
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := Record{ReplyID: "many", Backend: BackendClaude}
			fill(&rec)
			if size := len(rec.stagedInputs()); size <= stagedSpareBytes {
				t.Fatalf("stamp of %d bytes fits the fixed allowance", size)
			}
			indented, err := json.MarshalIndent(rec, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			for form, raw := range map[string]json.RawMessage{"compact": mustJSON(t, rec), "indented": indented} {
				var got Record
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				if kept := got.undeliveredStagedIDs(); !slices.Equal(kept, ids) {
					t.Fatalf("%s: kept %d of %d links, last entry kept: %t", form, len(kept), n, slices.Contains(kept, ids[n-1]))
				}
			}
		})
	}
}

// Repeats and malformed IDs never reach the stamp, and never cost a valid ID.
func TestStagedInputsUniqueIDsPerOwner(t *testing.T) {
	a, b := stagedTestID(1), stagedTestID(2)
	rec := Record{
		ReplyID: "repeats", Backend: BackendClaude,
		DurableTurn: &durableTurnInput{ID: "turn", Text: "same", stagedIDs: newStagedIDList([]string{a, "invalid", a, b})},
		Queued: []QueuedInput{
			{Text: "same", stagedIDs: []string{b, b}},
			{Text: "same", stagedIDs: []string{"invalid"}},
		},
	}
	check := func(where string, got Record) {
		t.Helper()
		checkStagedIDs(t, where+" turn", got.DurableTurn.stagedIDs.list(), []string{a, b})
		checkStagedIDs(t, where+" queue", got.Queued[0].stagedIDs, []string{b})
		checkStagedIDs(t, where+" invalid", got.Queued[1].stagedIDs, nil)
	}
	raw := string(rec.stagedInputs())
	if strings.Count(raw, a) != 1 || strings.Count(raw, b) != 2 || strings.Contains(raw, "invalid") {
		t.Fatalf("stamp = %s", raw)
	}
	check("written", stagedReopen(t, rec))

	// A stamp that does hold them still links each valid ID once.
	turn := rec.DurableTurn.stagedIDs.list()
	links := []stagedLink{{IDs: rec.Queued[0].stagedIDs}, {At: 1, IDs: rec.Queued[1].stagedIDs}}
	stamp := stagedInputStamp{
		Turn:  &stagedOwner{IDs: turn, Fingerprint: rec.stagedTurnFingerprint(turn)},
		Queue: &stagedList{Links: links, Fingerprint: rec.stagedListFingerprint("queue", rec.Queued, links)},
	}
	rec.StagedInputs = mustJSON(t, stamp)
	rec.restoreStagedInputs()
	check("read", rec)
}

// A stamp far larger than the inputs left beside it, as after an older writer
// took a long queue, costs only the links whose input is gone. The same stamp on
// an unrelated record links nothing.
func TestStagedInputsUnrelatedStamp(t *testing.T) {
	rec := Record{
		ReplyID: "stale", Backend: BackendClaude,
		DurableSteers: []durableSteer{{ID: "s", Text: "x", stagedIDs: newStagedIDList([]string{stagedTestID(0)})}},
	}
	for i := range 2000 {
		rec.Queued = append(rec.Queued, QueuedInput{Text: "x", stagedIDs: []string{stagedTestID(i + 1)}})
	}
	raw := rec.stagedInputs()

	taken := Record{ReplyID: "stale", Backend: BackendClaude, DurableSteers: []durableSteer{{ID: "s", Text: "x"}}, StagedInputs: raw}
	taken.restoreStagedInputs()
	checkStagedIDs(t, "queue taken", taken.undeliveredStagedIDs(), []string{stagedTestID(0)})

	other := Record{ReplyID: "other", Backend: BackendClaude, DurableSteers: []durableSteer{{ID: "s", Text: "x"}}, Queued: []QueuedInput{{Text: "x"}}, StagedInputs: raw}
	other.restoreStagedInputs()
	checkStagedIDs(t, "other record", other.undeliveredStagedIDs(), nil)
	if len(other.Queued) != 1 || other.StagedInputs != nil {
		t.Fatalf("unrelated stamp changed the record: %+v", other)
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

// noticeAndText returns the delivered envelopes of an exec notice and of a user
// message behind it.
func noticeAndText(t *testing.T, text string) []livePart {
	t.Helper()
	parts := recordParts([]wsinbox.Record{
		{Name: "1.json", Entry: wsinbox.Entry{
			Parts: []string{sampleExecNotice("exec_1", "go vet ./...", "ok")}, Steer: true,
			EventID: "exec:exec_1:exit", SentAt: 1700000000000,
		}},
		{Name: "2.json", Entry: wsinbox.Entry{Parts: []string{text}, User: true, SentAt: 1700000000000}},
	})
	if len(parts) != 2 || !parts[0].Exec || parts[1].Exec {
		t.Fatalf("parts = %+v, want a notice and a text", parts)
	}
	return parts
}

// One batch keeps the order, links each text's IDs to its first element that is
// not an exec notice, drops stale links, and leaves other Record copies alone.
func TestStagedInputsReportBatch(t *testing.T) {
	notice := noticeAndText(t, "b")[0].Text
	var rec Record
	rec.appendReports([]string{"old"}, []string{stagedTestID(1)})
	rec.appendReports([]string{"replaced"}, []string{stagedTestID(2)})
	// Spare capacity would let an append write into the slices the copies share.
	rec.Reports = slices.Grow(rec.Reports, 16)
	rec.stagedReports = slices.Grow(rec.stagedReports, 16)
	before, stale := rec, rec
	stale.Reports = []string{"old", "other"}

	ids := []string{stagedTestID(4), stagedTestID(5)}
	var batch reportBatch
	batch.add([]string{"a"}, []string{stagedTestID(3)})
	batch.add([]string{notice, "b"}, ids)
	batch.add([]string{"plain"}, nil)
	batch.add(nil, []string{stagedTestID(6)})
	ids[0] = "changed"
	left, right := rec, rec
	left.appendReportBatch(batch)
	right.appendReports([]string{"c"}, []string{stagedTestID(7)})
	stale.appendReportBatch(batch)

	check := func(what string, rec Record, reports []string, at []int, ids ...string) {
		t.Helper()
		if !slices.Equal(rec.Reports, reports) {
			t.Fatalf("%s: reports = %q, want %q", what, rec.Reports, reports)
		}
		var got []int
		for _, s := range rec.stagedReports {
			got = append(got, s.At)
		}
		if !slices.Equal(got, at) {
			t.Fatalf("%s: linked elements = %v, want %v", what, got, at)
		}
		checkStagedIDs(t, what, rec.reportStagedIDs(), ids)
	}
	old := []string{"old", "replaced"}
	check("batch", left, append(slices.Clone(old), "a", notice, "b", "plain"), []int{0, 1, 2, 4},
		stagedTestID(1), stagedTestID(2), stagedTestID(3), stagedTestID(4), stagedTestID(5))
	check("second copy", right, append(slices.Clone(old), "c"), []int{0, 1, 2},
		stagedTestID(1), stagedTestID(2), stagedTestID(7))
	check("stale link", stale, []string{"old", "other", "a", notice, "b", "plain"}, []int{0, 2, 4},
		stagedTestID(1), stagedTestID(3), stagedTestID(4), stagedTestID(5))
	for what, rec := range map[string]Record{"source": rec, "earlier copy": before} {
		check(what, rec, old, []int{0, 1}, stagedTestID(1), stagedTestID(2))
	}
}

// Many steers requeued at once give the same reports and links as one append
// per steer, on the durable and on the native path.
func TestStagedInputsRequeueMany(t *testing.T) {
	const steers = 100
	c, _ := newQueuedMailWorker(t, ProcessExternal, nil)
	var want Record
	want.appendReports([]string{"earlier"}, []string{stagedTestID(1)})
	durable := want
	if err := c.update(func(rec *Record) { rec.appendReports([]string{"earlier"}, []string{stagedTestID(1)}) }); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range steers {
		text := fmt.Sprintf("steer %d", i)
		if i%3 == 0 {
			text = partsText(noticeAndText(t, text))
		}
		var linked []string
		if i%4 != 0 {
			linked = []string{stagedTestID(2*i + 2), stagedTestID(2*i + 3)}
			ids = append(ids, linked...)
		}
		durable.DurableSteers = append(durable.DurableSteers,
			durableSteer{ID: fmt.Sprintf("s%d", i), Text: text, stagedIDs: newStagedIDList(linked)})
		c.steered = append(c.steered, steeredReport{Text: text, stagedIDs: linked})
		want.appendReports(splitReportTexts(text), linked)
	}
	if len(want.Reports) != 1+steers+34 {
		t.Fatalf("reports = %d: the notices were not split off", len(want.Reports))
	}
	requeueDurableSteers(&durable)
	c.requeueSteered()
	for what, rec := range map[string]Record{"durable": durable, "native": c.record(), "stored": queuedMailSnapshot(t, c)} {
		if !slices.Equal(rec.Reports, want.Reports) || !reflect.DeepEqual(rec.stagedReports, want.stagedReports) {
			t.Fatalf("%s: %d reports with %d links, want %d with %d", what,
				len(rec.Reports), len(rec.stagedReports), len(want.Reports), len(want.stagedReports))
		}
		checkStagedIDs(t, what, rec.undeliveredStagedIDs(), append([]string{stagedTestID(1)}, ids...))
	}
}

func TestStagedInputsConsumed(t *testing.T) {
	a, b, c, d := stagedTestID(1), stagedTestID(2), stagedTestID(3), stagedTestID(4)
	queue := []QueuedInput{
		{Text: "1", stagedIDs: []string{b, a}}, {Text: "2"},
		{Text: "3", stagedIDs: []string{a, c}}, {Text: "4", stagedIDs: []string{d}},
	}
	rest := queue[3:]
	consumed := consumedStagedIDs(queue, rest)
	checkStagedIDs(t, "all", appendStagedIDs(nil, consumed), []string{b, a, c})
	checkStagedIDs(t, "behind older ones", appendStagedIDs([]string{c}, consumed), []string{c, b, a})
	checkStagedIDs(t, "queue", queuedStagedIDs(queue), []string{b, a, a, c, d})
	checkStagedIDs(t, "nothing taken", consumedStagedIDs(rest, rest), nil)
}

// Conversations without staged actions pay nothing on the paths each loop step
// and each input takes.
func TestStagedInputsNoActionsNoAllocation(t *testing.T) {
	c, _ := newQueuedMailWorker(t, ProcessExternal, nil)
	c.r.opts.StagedActions = func(string, []string, []wsinbox.StagedDelivery) error { return nil }
	c.staged.quiet = true
	queue := []QueuedInput{{Text: "one"}, {Text: "two"}}
	recs := []wsinbox.Record{{Name: "plain.json", Entry: wsinbox.Entry{Parts: []string{"plain"}}}}
	if n := testing.AllocsPerRun(100, func() {
		c.prepareStaged(recs)
		c.acceptStaged(consumedStagedIDs(queue, queue[1:]))
		c.retryStaged()
		c.settleStaged()
	}); n != 0 {
		t.Fatalf("allocations = %v, want none", n)
	}
}
