package wslive

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func ctxRec(n int, e RingEntry) RingRecord {
	return RingRecord{RingEntry: e, Name: fmt.Sprintf("%04d", n)}
}

func toolsEntry(calls ...ToolCallArgs) RingEntry {
	var in, out int
	for _, c := range calls {
		in += c.InBytes
		out += c.OutBytes
	}
	return RingEntry{Kind: RingTools, Tools: &ToolSummary{
		Calls: len(calls), InBytes: in, OutBytes: out,
		Batches: []ToolBatch{{Calls: len(calls), InBytes: in, OutBytes: out, CallArgs: calls}},
	}}
}

func TestCtxToolCategory(t *testing.T) {
	for name, want := range map[string]int{
		"mcp__ws__todo_add": ctxWS, "mcp_ws_note_query": ctxWS, "ws/tickets.query": ctxWS, "mcp__ws__git_commit": ctxWS,
		"mcp__ws__exec_shell": ctxExec, "mcp__ws__exec_run": ctxExec, "exec_shell": ctxExec, "ws/exec_run": ctxExec,
		"Bash": ctxExec, "run_command": ctxExec, "shell": ctxExec, "exec_command": ctxExec, "bash": ctxExec,
		"mcp__ws__mailbox_send": -1, "mcp_ws_mailbox_recv": -1, "mailbox_send": -1, "ws/mailbox.recv": -1,
		"Read": ctxFile, "read_file": ctxFile, "view_file": ctxFile, "view_file_outline": ctxFile,
		"view_code_item": ctxFile, "NotebookRead": ctxFile, "read": ctxFile,
		"Grep": ctxOther, "Edit": ctxOther, "mcp__other__thing": ctxOther,
	} {
		if got := ctxToolCategory(name); got != want {
			t.Errorf("ctxToolCategory(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestCtxEntryBytesAttributionAndDedup(t *testing.T) {
	raw := ctxEntryBytes(toolsEntry(
		ToolCallArgs{Name: "mcp__ws__todo_add", InBytes: 10, OutBytes: 90},
		ToolCallArgs{Name: "mcp__ws__exec_shell", InBytes: 5, OutBytes: 1000},
		ToolCallArgs{Name: "mcp__ws__mailbox_recv", OutBytes: 7777},
		ToolCallArgs{Name: "Read", InBytes: 20, OutBytes: 500},
		ToolCallArgs{Name: "Grep", OutBytes: 40},
	))
	want := [ctxCatN]int64{ctxWS: 100, ctxFile: 520, ctxExec: 1005, ctxOther: 40}
	if raw != want {
		t.Fatalf("raw = %v, want %v", raw, want)
	}
	// Batches past the summary's list count as other; mail and wake use the
	// larger of BodyBytes and Text; messages count their text.
	e := toolsEntry(ToolCallArgs{Name: "Read", OutBytes: 100})
	e.Tools.OutBytes += 300
	if raw := ctxEntryBytes(e); raw[ctxFile] != 100 || raw[ctxOther] != 300 {
		t.Fatalf("omitted-batch residual raw = %v", raw)
	}
	if raw := ctxEntryBytes(RingEntry{Kind: RingMail, BodyBytes: 900, Text: "short"}); raw[ctxMailbox] != 900 {
		t.Fatalf("mail raw = %v", raw)
	}
	if raw := ctxEntryBytes(RingEntry{Kind: RingWake, Text: "wake body"}); raw[ctxMailbox] != 9 {
		t.Fatalf("wake raw = %v", raw)
	}
	if raw := ctxEntryBytes(RingEntry{Kind: RingReply, Text: "hello"}); raw[ctxAgent] != 5 {
		t.Fatalf("reply raw = %v", raw)
	}
	if raw := ctxEntryBytes(RingEntry{Kind: RingCard}); raw != ([ctxCatN]int64{}) {
		t.Fatalf("card raw = %v", raw)
	}
}

func TestCtxBreakdownUncalibratedAndResidual(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 398))}),
		ctxRec(2, toolsEntry(ToolCallArgs{Name: "Read", OutBytes: 798})),
	}, nil)
	total := int64(1000)
	b := a.breakdown(total)
	if !b.HasData || b.Agent != 100 || b.File != 200 || b.Base != 700 {
		t.Fatalf("breakdown = %+v, want agent 100 file 200 base 700", b)
	}
	if b := a.breakdown(0); b.Base != 0 || b.Agent != 100 {
		t.Fatalf("unknown total = %+v", b)
	}
}

func TestCtxBreakdownCapsAtReportedTotal(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 4000))}),
		ctxRec(2, toolsEntry(ToolCallArgs{Name: "Bash", OutBytes: 4000})),
	}, nil)
	b := a.breakdown(1000) // estimates sum to 2000
	if b.Base != 0 || b.Agent+b.Exec != 1000 || b.Agent != 500 || b.Exec != 500 {
		t.Fatalf("capped breakdown = %+v, want 500/500, base 0", b)
	}
}

func TestCtxBreakdownCalibratesToTurnAddedTokens(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}),         // 100 est
		ctxRec(2, toolsEntry(ToolCallArgs{Name: "mcp__ws__todo_add", OutBytes: 400})), // 100 est
		ctxRec(3, RingEntry{Kind: RingTurn, AddedTokens: 400}),                        // scale 2
		ctxRec(4, RingEntry{Kind: RingReply, Text: string(make([]byte, 400))}),        // open turn: 100
		ctxRec(5, RingEntry{Kind: RingTurn}),                                          // no AddedTokens: (b+2)/4
		ctxRec(6, RingEntry{Kind: RingReply, Text: string(make([]byte, 400))}),        // open
	}, nil)
	b := a.breakdown(0)
	if b.Agent != 400 || b.WS != 200 {
		t.Fatalf("calibrated = %+v, want agent 100*2+100+100 = 400, ws 200", b)
	}
	// A turn far above the believable density keeps the raw estimate; the
	// rest stays unattributed.
	c := &ctxAcc{}
	c.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}),
		ctxRec(2, RingEntry{Kind: RingTurn, AddedTokens: 100_000}),
	}, nil)
	if b := c.breakdown(200_000); b.Agent != 100 || b.Base != 199_900 {
		t.Fatalf("out-of-range = %+v, want agent 100", b)
	}
	// Idempotent by name.
	c.apply([]RingRecord{ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))})}, nil)
	if b := c.breakdown(200_000); b.Agent != 100 {
		t.Fatalf("duplicate fold changed the sum: %+v", b)
	}
	// The trust window's edge: 3x calibrates, just above it does not.
	for added, want := range map[int64]int64{300: 300, 301: 100} {
		d := &ctxAcc{}
		d.apply([]RingRecord{
			ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}),
			ctxRec(2, RingEntry{Kind: RingTurn, AddedTokens: added}),
		}, nil)
		if b := d.breakdown(0); b.Agent != want {
			t.Fatalf("added %d: agent = %d, want %d", added, b.Agent, want)
		}
	}
}

// The first turn after a compaction is prompted with <ws-restore>, which the
// ring records separately from category bytes. Unattributed excess stays in
// Base while carryover fills Compaction without inflating other entries.
func TestCtxBreakdownRestoreTurnExcessStaysInBase(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingCompact}),
		ctxRec(2, toolsEntry(ToolCallArgs{Name: "mcp__ws__whiteboard_update", InBytes: 8000, OutBytes: 400})), // 2.1K est
		ctxRec(3, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "p", BodyBytes: 12_000}),               // 3K est
		ctxRec(4, RingEntry{Kind: RingTurn, AddedTokens: 71_608, CompactionBytes: 40_000}),
	}, nil)
	b := a.breakdown(120_000)
	if b.WS != 2100 || b.Mailbox != 3000 {
		t.Fatalf("restore turn inflated the entries: %+v, want ws 2100 mailbox 3000", b)
	}
	if b.Compaction != 10_000 || b.Base != 120_000-2100-3000-10_000 {
		t.Fatalf("excess left Base: %+v", b)
	}
}

// A received mail's line and its delivery wake carry one body: counted once,
// by the wake (the text the model read). Other wakes and outbound or standalone
// mail still count; an unmatched wake counts as is.
func TestCtxBreakdownMailAndMailWakeCountOnce(t *testing.T) {
	envelope := func(peer, body string) string {
		return "[ws mailbox] 1 message(s) arrived for session_key k. They were already received through mailbox.recv; do not call it again for these.\n\n" +
			"mail from " + peer + " (2026-11-29T05:00:00Z):\n" + body
	}
	wake := func(cause, text string) RingEntry {
		return RingEntry{Kind: RingWake, Cause: cause, Text: text, BodyBytes: len(text)}
	}
	body := string(make([]byte, 400))
	text := envelope("id:child", body)
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "id:child", BodyBytes: 400}),
		ctxRec(2, wake("mail", text)),
		ctxRec(3, RingEntry{Kind: RingMail, Direction: MailSent, Peer: "id:child", BodyBytes: 80}), // outbound: counted
		ctxRec(4, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "other", BodyBytes: 40}),    // standalone recv: counted
		ctxRec(5, wake("subagent_report", "report body "+string(make([]byte, 100)))),
		ctxRec(6, wake("background_exit", "exit "+string(make([]byte, 60)))),
		ctxRec(7, wake("monitor", string(make([]byte, 20)))),
	}, nil)
	want := int64((len(text)+2)/4 + (80+2)/4 + (40+2)/4 + (112+2)/4 + (65+2)/4 + (20+2)/4)
	if b := a.breakdown(0); b.Mailbox != want {
		t.Fatalf("mailbox = %d, want %d", b.Mailbox, want)
	}
	// A wake with no line to pair (a different sender) counts as is.
	c := &ctxAcc{}
	c.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "a", BodyBytes: 400}),
		ctxRec(2, wake("mail", envelope("b", body))),
	}, nil)
	if b := c.breakdown(0); b.Mailbox != int64((400+2)/4+(len(envelope("b", body))+2)/4) {
		t.Fatalf("unmatched wake: mailbox = %d", b.Mailbox)
	}
	// Anonymous mail: the wake names "unknown", the line's peer is "system".
	e := &ctxAcc{}
	anon := "mail from unknown:\n" + body
	e.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "system", BodyBytes: 400}),
		ctxRec(2, wake("mail", anon)),
	}, nil)
	if b := e.breakdown(0); b.Mailbox != int64((len(anon)+2)/4) {
		t.Fatalf("anonymous mail: mailbox = %d, want %d", b.Mailbox, (len(anon)+2)/4)
	}
	// A batch of two from one sender pairs each wake with its own line; the
	// pair of one delivery stays one after the line was calibrated.
	d := &ctxAcc{}
	m := envelope("s", body)
	d.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "s", BodyBytes: 400}),
		ctxRec(2, RingEntry{Kind: RingMail, Direction: MailRecv, Peer: "s", BodyBytes: 400}),
		ctxRec(3, wake("mail", m)),
		ctxRec(4, wake("mail", m)),
		ctxRec(5, RingEntry{Kind: RingTurn, AddedTokens: 2 * int64(len(m)) / 4}),
	}, nil)
	if b := d.breakdown(0); b.Mailbox != 2*int64(len(m))/4 {
		t.Fatalf("batch of two: mailbox = %d, want %d", b.Mailbox, 2*int64(len(m))/4)
	}
	// Evicting the zeroed line leaves the wake's count alone.
	d.apply(nil, []string{"0001", "0002"})
	if b := d.breakdown(0); b.Mailbox != 2*int64(len(m))/4 {
		t.Fatalf("after evicting paired lines: mailbox = %d", b.Mailbox)
	}
}

func TestCtxWakeMailPeer(t *testing.T) {
	for text, want := range map[string]string{
		"mail from a (2026-11-29T05:00:00Z):\nbody":                                       "a",
		"[ws mailbox] 1 message(s) arrived.\n\nmail from id:x (2026-11-29T05:00:00Z):\nb": "id:x",
		"[senders: a]\n\nmail from system:\nbody":                                         "system",
		"[ws mailbox] 1 message(s) arrived.\n[senders: a]\n\nmail from unknown:\nb":       "unknown",
	} {
		if got, ok := ctxWakeMailPeer(text); !ok || got != want {
			t.Errorf("ctxWakeMailPeer(%q) = %q, %v; want %q", text, got, ok, want)
		}
	}
	if _, ok := ctxWakeMailPeer("Whiteboard lead nudge (overdue)."); ok {
		t.Error("non-envelope wake parsed a peer")
	}
}

func TestCtxBreakdownCompactResetsAndFailedDoesNot(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}),
		ctxRec(2, RingEntry{Kind: RingCompact, CompactFailed: true}),
		ctxRec(3, RingEntry{Kind: RingReply, Text: string(make([]byte, 400))}),
	}, nil)
	if b := a.breakdown(0); b.Agent != 200 {
		t.Fatalf("failed compaction reset the window: %+v", b)
	}
	a.apply([]RingRecord{
		ctxRec(4, RingEntry{Kind: RingCompact}),
		ctxRec(5, RingEntry{Kind: RingMail, BodyBytes: 80}),
	}, nil)
	if b := a.breakdown(0); b.Agent != 0 || b.Mailbox != 20 || !b.HasData {
		t.Fatalf("after compaction = %+v, want only the mail", b)
	}
	// A straggler older than the compaction is ignored.
	a.apply([]RingRecord{ctxRec(2, RingEntry{Kind: RingReply, Text: string(make([]byte, 4000))})}, nil)
	if b := a.breakdown(0); b.Agent != 0 {
		t.Fatalf("pre-compaction straggler counted: %+v", b)
	}
	a.apply([]RingRecord{ctxRec(6, RingEntry{Kind: RingCompact})}, nil)
	if b := a.breakdown(500); b.HasData || b.Mailbox != 0 {
		t.Fatalf("empty window = %+v, want no data", b)
	}
}

func TestCtxBreakdownEvictionSubtractsAndClamps(t *testing.T) {
	a := &ctxAcc{}
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}),
		ctxRec(2, RingEntry{Kind: RingReply, Text: string(make([]byte, 800))}),
		ctxRec(3, RingEntry{Kind: RingTurn, AddedTokens: 600}),
	}, nil)
	if b := a.breakdown(0); b.Agent != 600 {
		t.Fatalf("before eviction = %+v", b)
	}
	a.apply(nil, []string{"0001", "9999", "0001"}) // unknown and repeated names are no-ops
	if b := a.breakdown(0); b.Agent != 400 {
		t.Fatalf("after evicting the user entry = %+v, want 400", b)
	}
	a.apply(nil, []string{"0002", "0003"})
	for c := range a.raw {
		if a.raw[c] != 0 || a.tok[c] != 0 {
			t.Fatalf("sums not zero after full eviction: %v %v", a.raw, a.tok)
		}
	}
	if b := a.breakdown(100); b.HasData || b.Agent != 0 || b.Base != 0 {
		t.Fatalf("empty = %+v", b)
	}
}

func TestCtxBreakdownZeroByteTelemetryHasNoData(t *testing.T) {
	a := &ctxAcc{}
	// An external adapter's tool rows carry no byte counts.
	a.apply([]RingRecord{
		ctxRec(1, RingEntry{Kind: RingTools, Tools: &ToolSummary{Calls: 3, Batches: []ToolBatch{{Calls: 3}}}}),
		ctxRec(2, RingEntry{Kind: RingTurn, AddedTokens: 5000}),
	}, nil)
	if b := a.breakdown(10_000); b.HasData || b.Base != 0 {
		t.Fatalf("zero-byte breakdown = %+v, want unavailable", b)
	}
}

// An old ring's close must not delete the accumulator a re-pin of the same dir
// seeded meanwhile (owner-token compare-and-delete), and appends racing seeds
// and closes stay consistent (-race).
func TestCtxBreakdownCloseKeepsReplacementOwner(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	old := &ringMem{dir: dir}
	old.ctx = seedCtxBreakdown(dir, []RingRecord{ctxRec(1, RingEntry{Kind: RingUser, BodyBytes: 400})})
	fresh := &ringMem{dir: dir}
	fresh.ctx = seedCtxBreakdown(dir, []RingRecord{ctxRec(1, RingEntry{Kind: RingUser, BodyBytes: 800})})
	_ = old.close() // the unpin of the first pin lands after the re-pin seeded
	if b := ContextBreakdownFor(dir, nil); b == nil || b.Agent != 200 {
		t.Fatalf("old close dropped the new accumulator: %+v", b)
	}
	_ = fresh.close()
	if b := ContextBreakdownFor(dir, nil); b != nil {
		t.Fatalf("owner close keeps a breakdown: %+v", b)
	}
}

func TestCtxBreakdownConcurrentAppendSeedClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				rm := &ringMem{dir: dir}
				rm.ctx = seedCtxBreakdown(dir, []RingRecord{ctxRec(1, RingEntry{Kind: RingUser, BodyBytes: 40})})
				observeCtxBreakdown(dir, []RingRecord{ctxRec(2+g*1000+i, RingEntry{Kind: RingReply, BodyBytes: 40})}, nil)
				_ = ContextBreakdownFor(dir, nil)
				observeCtxBreakdown(dir, nil, []string{ctxRec(2+g*1000+i, RingEntry{}).Name})
				_ = rm.close()
			}
		}(g)
	}
	wg.Wait()
}

// A pinned ring that has not loaded yet seeds on its first read, with no prior
// ReadRing call by the test.
func TestContextBreakdownForColdPinnedRingAfterFirstRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	e := RingEntry{Kind: RingUser, Text: string(make([]byte, 400))}
	e.ringStamp = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	if err := AppendRing(dir, []RingEntry{e}); err != nil {
		t.Fatal(err)
	}
	unpin := PinRing(dir)
	defer func() { _ = unpin() }()
	if b := ContextBreakdownFor(dir, nil); b != nil {
		t.Fatalf("a cold pin is not seeded yet: %+v", b)
	}
	if _, err := ReadRing(dir); err != nil {
		t.Fatal(err)
	}
	if b := ContextBreakdownFor(dir, nil); b == nil || b.Agent != 100 {
		t.Fatalf("after first read = %+v", b)
	}
}

// The ring lifecycle feeds the accumulator from RAM: records already in the
// ring at pin time are seeded once, appends fold, a compaction resets, and an
// unpinned ring has none.
func TestContextBreakdownForFollowsThePinnedRing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	base := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	entry := func(i int, e RingEntry) RingEntry {
		e.ringStamp = base.Add(time.Duration(i) * time.Second)
		return e
	}
	// Written unpinned (per-entry files), as before a daemon restart.
	if err := AppendRing(dir, []RingEntry{entry(1, RingEntry{Kind: RingUser, Text: string(make([]byte, 400))})}); err != nil {
		t.Fatal(err)
	}
	if got := ContextBreakdownFor(dir, nil); got != nil {
		t.Fatalf("unpinned ring has a breakdown: %+v", got)
	}
	unpin := PinRing(dir)
	defer func() { _ = unpin() }()
	if _, err := ReadRing(dir); err != nil { // the ring's one load seeds the accumulator
		t.Fatal(err)
	}
	if b := ContextBreakdownFor(dir, nil); b == nil || b.Agent != 100 {
		t.Fatalf("seeded = %+v, want agent 100", b)
	}
	if err := AppendRing(dir, []RingEntry{entry(2, RingEntry{Kind: RingReply, Text: string(make([]byte, 400))})}); err != nil {
		t.Fatal(err)
	}
	total := int64(1000)
	if b := ContextBreakdownFor(dir, &total); b.Agent != 200 || b.Base != 800 {
		t.Fatalf("after append = %+v", b)
	}
	if err := AppendRing(dir, []RingEntry{entry(3, RingEntry{Kind: RingCompact})}); err != nil {
		t.Fatal(err)
	}
	if b := ContextBreakdownFor(dir, &total); b.HasData {
		t.Fatalf("after compaction = %+v, want empty window", b)
	}
	_ = unpin()
	if got := ContextBreakdownFor(dir, nil); got != nil {
		t.Fatalf("closed ring keeps a breakdown: %+v", got)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}

func TestCtxCompactionCarryLifecycle(t *testing.T) {
	a := &ctxAcc{}
	records := []RingRecord{}
	fold := func(n int, e RingEntry, want int64) {
		t.Helper()
		r := ctxRec(n, e)
		records = append(records, r)
		a.apply([]RingRecord{r}, nil)
		b := a.breakdown(0)
		if b.Compaction != want || b.HasData != (want > 0) || b.Agent+b.File+b.Exec+b.WS+b.Mailbox+b.Other != 0 {
			t.Fatalf("entry %d: %+v, want compaction %d", n, b, want)
		}
	}
	fold(1, RingEntry{Kind: RingCompact, CompactionBytes: 400}, 100)
	fold(2, RingEntry{Kind: RingTurn, CompactionBytes: 4000}, 1000)
	fold(3, RingEntry{Kind: RingTurn, CompactionBytes: 1000}, 250)
	a.apply([]RingRecord{records[1]}, nil)
	if b := a.breakdown(0); b.Compaction != 250 {
		t.Fatalf("duplicate rolled back: %+v", b)
	}
	fold(4, RingEntry{Kind: RingCompact, CompactFailed: true, CompactionBytes: 9000}, 250)
	fold(5, RingEntry{Kind: RingCard, CompactionBytes: 800}, 200)
	dir := t.TempDir()
	seeded := seedCtxBreakdown(dir, records)
	defer dropCtxBreakdown(dir, seeded)
	if got, want := *seeded.breakdown(2000), *a.breakdown(2000); got != want {
		t.Fatalf("seed %+v != incremental %+v", got, want)
	}
	a.apply(nil, []string{"0001", "0002", "0003", "0005"})
	if b := a.breakdown(0); b.Compaction != 200 {
		t.Fatalf("eviction lost carry: %+v", b)
	}
	fold(6, RingEntry{Kind: RingCompact}, 0)
	fold(7, RingEntry{Kind: RingCompact, CompactionBytes: -4}, 0)
	a.apply([]RingRecord{ctxRec(5, RingEntry{Kind: RingTurn, CompactionBytes: 9999})}, nil)
	if b := a.breakdown(0); b.HasData {
		t.Fatalf("pre-floor entry counted: %+v", b)
	}
}

func TestCtxCompactionCalibrationAndCap(t *testing.T) {
	for _, added := range []int64{200, 10000} {
		plain, carry := &ctxAcc{}, &ctxAcc{}
		for _, a := range []*ctxAcc{plain, carry} {
			e := RingEntry{Kind: RingTurn, AddedTokens: added}
			if a == carry {
				e.CompactionBytes = 4000
			}
			a.apply([]RingRecord{ctxRec(1, RingEntry{Kind: RingUser, BodyBytes: 400}), ctxRec(2, e)}, nil)
		}
		for _, total := range []int64{0, 50, 250, 5000} {
			p, b := plain.breakdown(total), carry.breakdown(total)
			if p.Agent != b.Agent || p.WS != b.WS || p.File != b.File || p.Exec != b.Exec || p.Mailbox != b.Mailbox || p.Other != b.Other {
				t.Fatalf("calibration changed: %+v vs %+v", p, b)
			}
			want := int64(1000)
			if total > 0 {
				want = min(want, max(total-b.Agent, 0))
			}
			if b.Compaction != want || b.Base < 0 || (total > 0 && b.Base != max(total-b.Agent-want, 0)) {
				t.Fatalf("total %d: %+v", total, b)
			}
		}
	}
}
