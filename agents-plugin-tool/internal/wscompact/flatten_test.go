package wscompact

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

func fixedFlatTime(sec int) time.Time {
	return time.Date(2026, 12, 13, 12, 0, sec, 0, time.UTC)
}

func TestFlattenSpanChronologicalMergeAndTieBreakStability(t *testing.T) {
	t0 := fixedFlatTime(10)
	t1 := fixedFlatTime(20)
	t2 := fixedFlatTime(30)
	t3 := fixedFlatTime(40)

	in := FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "a-user", Seq: 1, At: t0, Kind: wsaudit.KindUser, Out: "hello"},
			{ID: "a-think", Seq: 2, At: t1, Kind: wsaudit.KindThinking, Out: "reasoning"},
			{ID: "a-call", Seq: 3, At: t1, Kind: wsaudit.KindToolCall, Subkind: "Bash", CallID: "c1", In: `{"cmd":"ls"}`},
			{ID: "a-res", Seq: 4, At: t2, Kind: wsaudit.KindToolResult, Subkind: "Bash", CallID: "c1", Out: "ok"},
			{ID: "a-hook", Seq: 5, At: t2, Kind: wsaudit.KindHook, Subkind: "PreToolUse", Out: "allowed"},
			{ID: "a-rem", Seq: 6, At: t2, Kind: wsaudit.KindSystemReminder, Out: "<system-reminder>note</system-reminder>"},
			{ID: "a-sys", Seq: 7, At: t2, Kind: wsaudit.KindSystem, Subkind: "status", Out: `{"ok":true}`},
			{ID: "a-sub", Seq: 8, At: t3, Kind: wsaudit.KindSubagent, Subkind: "text", AgentID: "sub-1", Out: "sub reply"},
			{ID: "a-asst", Seq: 9, At: t3, Kind: wsaudit.KindAssistantText, Out: "done"},
		},
		Ring: []wslive.RingRecord{
			{Name: "r-mail.json", At: t0, RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "lead", Title: "hi", Text: "mail body"}},
			{Name: "r-wake.json", At: t1, RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Source: "mailbox", Caption: "woke", Text: "wake body"}},
			{Name: "r-cmd.json", At: t1, RingEntry: wslive.RingEntry{Kind: wslive.RingCommand, Command: "/status", Text: "ok"}},
			{Name: "r-card.json", At: t2, RingEntry: wslive.RingEntry{Kind: wslive.RingCard, Card: &wslive.CardRef{Store: "tk", Alias: "t1", Title: "Card"}}},
			{Name: "r-ui.json", At: t3, RingEntry: wslive.RingEntry{Kind: wslive.RingUI, UI: &wslive.UICommand{Op: wslive.UIFocus, Arg: "t1"}}},
			{Name: "r-wb.json", At: t3, RingEntry: wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Caption: "fx", Text: "wb effects"}},
		},
	}

	span := FlattenSpan(in)
	if !span.HasDelta() {
		t.Fatal("expected HasDelta() true")
	}

	got := span.Events()
	wantOrder := []struct {
		source string
		id     string
		kind   string
	}{
		// t0: audit before ring
		{FlatSourceAudit, "a-user", string(wsaudit.KindUser)},
		{FlatSourceRing, "r-mail.json", wslive.RingMail},
		// t1: audit (a-call) then ring (r-wake, r-cmd)
		{FlatSourceAudit, "a-call", string(wsaudit.KindToolCall)},
		{FlatSourceRing, "r-wake.json", wslive.RingWake},
		{FlatSourceRing, "r-cmd.json", wslive.RingCommand},
		// t2: audit (a-res, a-rem) then ring (r-card)
		{FlatSourceAudit, "a-res", string(wsaudit.KindToolResult)},
		{FlatSourceAudit, "a-rem", string(wsaudit.KindSystemReminder)},
		{FlatSourceRing, "r-card.json", wslive.RingCard},
		// t3: audit (a-asst) then ring (r-ui, r-wb)
		{FlatSourceAudit, "a-asst", string(wsaudit.KindAssistantText)},
		{FlatSourceRing, "r-ui.json", wslive.RingUI},
		{FlatSourceRing, "r-wb.json", wslive.RingWhiteboardEffects},
	}
	if len(got) != len(wantOrder) {
		t.Fatalf("got %d events, want %d", len(got), len(wantOrder))
	}
	sumBytes := 0
	for i, w := range wantOrder {
		if got[i].Source != w.source || got[i].ID != w.id || got[i].Kind != w.kind {
			t.Errorf("event[%d] = (%s, %s, %s), want (%s, %s, %s)", i, got[i].Source, got[i].ID, got[i].Kind, w.source, w.id, w.kind)
		}
		sumBytes += len(got[i].Text)
	}
	if span.Bytes() != sumBytes {
		t.Fatalf("Bytes() = %d, want %d", span.Bytes(), sumBytes)
	}

	// Mutating Events() slice must not mutate FlatSpan.
	got[0].Text = "mutated"
	again := span.Events()
	if again[0].Text == "mutated" {
		t.Fatal("Events() did not return an independent copy")
	}

	// Stream renders valid xml-jsonl framing.
	stream, omitted := span.Render(1)
	if omitted != nil {
		t.Fatalf("Render(1) returned unexpected omitted range: %+v", omitted)
	}
	if !strings.Contains(stream, "<dialog>") || !strings.Contains(stream, "</dialog>") {
		t.Fatalf("expected <dialog> framing in stream:\n%s", stream)
	}
	rows := transcriptRows(t, stream)
	if len(rows) != len(wantOrder) {
		t.Fatalf("parsed %d rows from stream, want %d\nstream:\n%s", len(rows), len(wantOrder), stream)
	}
}

func TestFlattenSpanModelSeenAuditFilter(t *testing.T) {
	large := strings.Repeat("r", 80<<10) + "outer result end"
	inner := map[string]any{"parent_tool": "do"}
	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "user", Kind: wsaudit.KindUser, In: "user text"},
			{ID: "assistant", Kind: wsaudit.KindAssistantText, Out: "assistant text"},
			{ID: "reminder", Kind: wsaudit.KindSystemReminder, Out: "reminder text"},
			{ID: "outer-call", Kind: wsaudit.KindToolCall, Subkind: "do", In: "outer script"},
			{ID: "inner-call", Kind: wsaudit.KindToolCall, Meta: inner, In: "hidden args"},
			{ID: "inner-result", Kind: wsaudit.KindToolResult, Meta: inner, Out: "hidden preview"},
			{ID: "do/call", Kind: wsaudit.KindToolCall, In: "hidden args"},
			{ID: "do/result", Kind: wsaudit.KindToolResult, Out: "hidden preview"},
			{ID: "outer-result", Kind: wsaudit.KindToolResult, Subkind: "do", Out: large},
			{ID: "native", Kind: wsaudit.KindToolResult, Meta: map[string]any{"parent_tool": "other"}, Out: "native result"},
			{ID: "cut", Kind: wsaudit.KindCompaction, Out: "checkpoint"},
			{ID: "summary", Kind: wsaudit.KindSystem, Subkind: "compact_summary", Out: "summary text"},
			{ID: "synthetic", Kind: wsaudit.KindSystem, Subkind: "synthetic_user", Out: "synthetic text"},
			{ID: "local", Kind: wsaudit.KindSystem, Subkind: "local_command", Out: "command text"},
			{ID: "request", Kind: wsaudit.KindSystem, Subkind: "request:session/request"},
			{ID: "update", Kind: wsaudit.KindSystem, Subkind: "available_commands_update"},
			{ID: "loss", Kind: wsaudit.KindSystem, Subkind: "audit_loss"},
			{ID: "status", Kind: wsaudit.KindSystem, Subkind: "status", ModelSeen: true},
			{ID: "raw", Kind: wsaudit.KindSystem},
			{ID: "hook", Kind: wsaudit.KindHook, ModelSeen: true},
			{ID: "sub", Kind: wsaudit.KindSubagent},
			{ID: "think", Kind: wsaudit.KindThinking},
			{ID: "other", Kind: wsaudit.KindOther},
			{ID: "unknown", Kind: "future"},
		},
	})
	want := []string{"user", "assistant", "reminder", "outer-call", "outer-result", "native", "cut", "summary", "synthetic", "local"}
	got := span.Events()
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Errorf("event %d = %q, want %q", i, got[i].ID, id)
		}
	}
	stream, _ := span.Render(1)
	if !strings.Contains(stream, large) || !strings.Contains(stream, "outer script") || strings.Contains(stream, "hidden") {
		t.Fatal("expected whole outer ws/do call and result without inner previews")
	}
}

func TestFlattenSpanRingPostCutSelection(t *testing.T) {
	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Ring: []wslive.RingRecord{
			{Name: "r1-pre.json", At: fixedFlatTime(1), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Text: "before first cut"}},
			{Name: "r2-cut1.json", At: fixedFlatTime(2), RingEntry: wslive.RingEntry{Kind: wslive.RingCompact, Trigger: "auto"}},
			{Name: "r3-between.json", At: fixedFlatTime(3), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Text: "between cuts"}},
			{Name: "r4-cut2.json", At: fixedFlatTime(4), RingEntry: wslive.RingEntry{Kind: wslive.RingCompact, Trigger: "manual"}},
			{Name: "r5-post-mail.json", At: fixedFlatTime(5), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Text: "after last cut"}},
			// A failed RingCompact after the last successful cut must NOT reset the cut boundary.
			{Name: "r6-failed-cut.json", At: fixedFlatTime(6), RingEntry: wslive.RingEntry{Kind: wslive.RingCompact, Trigger: "auto", CompactFailed: true}},
			{Name: "r7-post-wake.json", At: fixedFlatTime(7), RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "timer", Text: "wake after failed cut"}},
		},
	})

	events := span.Events()
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	if events[0].ID != "r5-post-mail.json" || events[1].ID != "r7-post-wake.json" {
		t.Fatalf("unexpected post-cut ring events: %+v", events)
	}
}

func TestFlattenSpanAuditOffFallbackAndAuditOnDedup(t *testing.T) {
	ring := []wslive.RingRecord{
		{Name: "r-cut.json", At: fixedFlatTime(1), RingEntry: wslive.RingEntry{Kind: wslive.RingCompact}},
		{Name: "r-user.json", At: fixedFlatTime(2), RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "ring user"}},
		{Name: "r-reply.json", At: fixedFlatTime(3), RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "ring reply"}},
		{Name: "r-tools.json", At: fixedFlatTime(4), RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Calls: 1, CallArgs: []wslive.ToolCallArgs{{Name: "Read", ArgsPreview: "a.go"}}}}}}},
		{Name: "r-turn.json", At: fixedFlatTime(5), RingEntry: wslive.RingEntry{Kind: wslive.RingTurn, Done: 1}},
		{Name: "r-perm.json", At: fixedFlatTime(6), RingEntry: wslive.RingEntry{Kind: wslive.RingPermissionDenied, PermissionDenial: &wslive.PermissionDenial{Tool: "Bash", Reason: "denied"}}},
		{Name: "r-failed-cmp.json", At: fixedFlatTime(7), RingEntry: wslive.RingEntry{Kind: wslive.RingCompact, CompactFailed: true, Text: "overflow"}},
		{Name: "r-mail.json", At: fixedFlatTime(8), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "worker", Text: "ring mail"}},
	}

	// AuditOK=false falls back to ALL post-cut ring kinds (even if Audit slice is non-empty).
	offSpan := FlattenSpan(FlattenInput{
		AuditOK: false,
		Audit:   []wsaudit.Envelope{{ID: "ignored-when-off", At: fixedFlatTime(2), Kind: wsaudit.KindUser, Out: "audit user"}},
		Ring:    ring,
		Status:  EvidenceUnavailable,
		Reason:  "audit-disabled",
	})
	offEvents := offSpan.Events()
	if len(offEvents) != 7 {
		t.Fatalf("AuditOK=false got %d events, want 7: %+v", len(offEvents), offEvents)
	}
	for i, ev := range offEvents {
		if ev.Source != FlatSourceRing {
			t.Fatalf("event[%d] source = %q, want ring", i, ev.Source)
		}
	}
	offStream, _ := offSpan.Render(1)
	if !strings.Contains(offStream, `"type":"evidence"`) || !strings.Contains(offStream, `"status":"unavailable"`) {
		t.Fatalf("expected evidence marker in stream:\n%s", offStream)
	}
	if !strings.Contains(offStream, "ring user") || !strings.Contains(offStream, "ring reply") || !strings.Contains(offStream, `"type":"tools"`) {
		t.Fatalf("expected ring fallback user/reply/tools in stream:\n%s", offStream)
	}

	// AuditOK=true drops ring kinds the audit captures (tools, turn, compact,
	// permission_denied) and keeps ring-only kinds. The capture policy never
	// stores user/assistant text, so the ring stays the dialog's source.
	onSpan := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit:   []wsaudit.Envelope{{ID: "a-1", At: fixedFlatTime(2), Kind: wsaudit.KindToolCall, Subkind: "Read", CallID: "c1", In: "a.go"}},
		Ring:    ring,
	})
	onEvents := onSpan.Events()
	if len(onEvents) != 4 {
		t.Fatalf("AuditOK=true got %d events, want 4: %+v", len(onEvents), onEvents)
	}
	if onEvents[0].ID != "a-1" || onEvents[1].ID != "r-user.json" || onEvents[2].ID != "r-reply.json" || onEvents[3].ID != "r-mail.json" {
		t.Fatalf("unexpected AuditOK=true events: %+v", onEvents)
	}
}

func TestFlattenSpanRenderHalvingAndOmittedRange(t *testing.T) {
	// 4 events of ~equal byte mass.
	payload := strings.Repeat("a", 400)
	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "e1", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: payload},
			{ID: "e2", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindAssistantText, Out: payload},
			{ID: "e3", Seq: 3, At: fixedFlatTime(3), Kind: wsaudit.KindToolCall, Subkind: "Read", CallID: "c3", In: payload},
			{ID: "e4", Seq: 4, At: fixedFlatTime(4), Kind: wsaudit.KindToolResult, Subkind: "Read", CallID: "c3", Out: payload},
		},
	})

	events := span.Events()
	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}

	// 1/1 keeps all; omitted is nil.
	s1, r1 := span.Render(1)
	if r1 != nil {
		t.Fatalf("Render(1) omitted = %+v, want nil", r1)
	}
	for _, ev := range events {
		if !strings.Contains(s1, ev.Text) {
			t.Fatalf("Render(1) missing event %s", ev.ID)
		}
	}

	// Invalid shares clamp to 1.
	for _, badShare := range []int{0, -1, 3, 8} {
		sb, rb := span.Render(badShare)
		if rb != nil || sb != s1 {
			t.Fatalf("Render(%d) did not clamp to Render(1)", badShare)
		}
	}

	// 1/2 keeps newest events within Bytes()/2.
	s2, r2 := span.Render(2)
	if r2 == nil {
		t.Fatal("Render(2) expected non-nil OmittedRange")
	}
	budget2 := span.Bytes() / 2
	// Compute expected cutoff using the exact byte-mass rule.
	expectedKept2 := 3
	cum := len(events[3].Text)
	for i := 2; i >= 0; i-- {
		if cum+len(events[i].Text) > budget2 {
			break
		}
		cum += len(events[i].Text)
		expectedKept2 = i
	}
	if r2.Count != expectedKept2 {
		t.Fatalf("Render(2) omitted Count = %d, want %d", r2.Count, expectedKept2)
	}
	if r2.FirstID != "e1" || r2.FirstSource != FlatSourceAudit || !r2.FirstAt.Equal(fixedFlatTime(1)) {
		t.Fatalf("Render(2) First mismatch: %+v", r2)
	}
	lastOmitted2 := events[expectedKept2-1]
	if r2.LastID != lastOmitted2.ID || r2.LastSource != lastOmitted2.Source || !r2.LastAt.Equal(lastOmitted2.At) {
		t.Fatalf("Render(2) Last mismatch: %+v vs %+v", r2, lastOmitted2)
	}
	if strings.Contains(s2, `"id":"e1"`) || !strings.Contains(s2, `"id":"e4"`) {
		t.Fatalf("Render(2) wrong events in stream:\n%s", s2)
	}

	// 1/4 keeps newest events within Bytes()/4 (at least newest whole).
	s4, r4 := span.Render(4)
	if r4 == nil {
		t.Fatal("Render(4) expected non-nil OmittedRange")
	}
	if r4.Count != 3 || r4.FirstID != "e1" || r4.LastID != "e3" || !r4.LastAt.Equal(fixedFlatTime(3)) {
		t.Fatalf("Render(4) omitted = %+v, want e1..e3 count 3", r4)
	}
	if !strings.Contains(s4, `"id":"e4"`) {
		t.Fatalf("Render(4) must keep newest event e4 whole:\n%s", s4)
	}

	// Verify byte-mass measurement vs count:
	// 1 huge older event (2000B) + 3 small newer events (100B each) -> Bytes() = ~2300+.
	// Render(2) budget is >1150B, so ALL 3 newer events fit easily inside 1/2 byte mass!
	hugeOld := strings.Repeat("x", 2000)
	smallNew := strings.Repeat("y", 50)
	massSpan := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "old-huge", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: hugeOld},
			{ID: "new-1", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindUser, Out: smallNew},
			{ID: "new-2", Seq: 3, At: fixedFlatTime(3), Kind: wsaudit.KindUser, Out: smallNew},
			{ID: "new-3", Seq: 4, At: fixedFlatTime(4), Kind: wsaudit.KindUser, Out: smallNew},
		},
	})
	mStream, mOmitted := massSpan.Render(2)
	if mOmitted == nil || mOmitted.Count != 1 || mOmitted.FirstID != "old-huge" || mOmitted.LastID != "old-huge" {
		t.Fatalf("byte-mass Render(2) omitted = %+v, want only old-huge omitted (count 1)", mOmitted)
	}
	if strings.Contains(mStream, hugeOld) || !strings.Contains(mStream, smallNew) {
		t.Fatalf("byte-mass Render(2) kept wrong events:\n%s", mStream)
	}
}

func TestFlattenSpanOversizedNewestEventKeptWhole(t *testing.T) {
	hugeNewest := strings.Repeat("z", 10<<10)
	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "old-1", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: "small older"},
			{ID: "new-huge", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindToolResult, Subkind: "Bash", CallID: "c1", Out: hugeNewest},
		},
	})

	stream, omitted := span.Render(4)
	if omitted == nil || omitted.Count != 1 || omitted.FirstID != "old-1" || omitted.LastID != "old-1" {
		t.Fatalf("expected old-1 omitted, got %+v", omitted)
	}
	if !strings.Contains(stream, hugeNewest) {
		t.Fatalf("oversized newest event was clipped or dropped (len=%d)", len(stream))
	}
	if strings.Contains(stream, "small older") {
		t.Fatal("expected old-1 to be omitted")
	}

	// Single event exceeding share still renders whole with omitted=nil.
	single := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "only", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: hugeNewest},
		},
	})
	sStream, sOmitted := single.Render(4)
	if sOmitted != nil {
		t.Fatalf("single event Render(4) omitted = %+v, want nil", sOmitted)
	}
	if !strings.Contains(sStream, hugeNewest) {
		t.Fatal("single oversized event was clipped")
	}
}

func TestFlattenSpanNoLegacyCapsOrPerRecordClipping(t *testing.T) {
	largeDialog := strings.Repeat("D", 24<<10)     // > 16 KiB DialogBytes
	largeToolResult := strings.Repeat("R", 80<<10) // > 64 KiB ToolBodyBudgetBytes & > 8 KiB ToolBodyPerOutputBytes
	largePrior := strings.Repeat("P", 32<<10)      // > 16 KiB prior output

	var audit []wsaudit.Envelope
	// > 512 records to ensure ToolRecordCap (128) and 512-record caps do not apply.
	for i := 1; i <= 600; i++ {
		audit = append(audit, wsaudit.Envelope{
			ID:      fmt.Sprintf("ev-%03d", i),
			Seq:     uint64(i),
			At:      fixedFlatTime(i),
			Kind:    wsaudit.KindToolCall,
			Subkind: "Read",
			CallID:  fmt.Sprintf("c-%03d", i),
			In:      `{"path":"file.go"}`,
		})
	}
	audit = append(audit,
		wsaudit.Envelope{ID: "ev-dialog", Seq: 601, At: fixedFlatTime(601), Kind: wsaudit.KindUser, Out: largeDialog},
		wsaudit.Envelope{ID: "ev-result", Seq: 602, At: fixedFlatTime(602), Kind: wsaudit.KindToolResult, Subkind: "Bash", CallID: "c-602", Out: largeToolResult},
		wsaudit.Envelope{ID: "hook", Kind: wsaudit.KindHook, Out: "hidden hook"},
		wsaudit.Envelope{ID: "thinking", Kind: wsaudit.KindThinking, Out: "hidden thought"},
		wsaudit.Envelope{ID: "do/call", Kind: wsaudit.KindToolCall, In: "hidden call"},
		wsaudit.Envelope{ID: "do/result", Kind: wsaudit.KindToolResult, Out: "hidden result"},
	)

	span := FlattenSpan(FlattenInput{
		PriorCut: &wsaudit.Envelope{ID: "cut-0", Kind: wsaudit.KindCompaction, Out: largePrior},
		AuditOK:  true,
		Audit:    audit,
	})

	if len(span.Events()) != 602 {
		t.Fatalf("expected all 602 visible events preserved without cap, got %d", len(span.Events()))
	}
	if span.PriorOutput() != largePrior {
		t.Fatalf("PriorOutput() len = %d, want %d", len(span.PriorOutput()), len(largePrior))
	}
	stream, omitted := span.Render(1)
	if omitted != nil {
		t.Fatalf("Render(1) omitted = %+v, want nil", omitted)
	}
	if strings.Contains(stream, "hidden") {
		t.Fatal("hidden events entered the uncapped stream")
	}
	if !strings.Contains(stream, largeDialog) {
		t.Fatal("dialog >16 KiB was clipped")
	}
	if !strings.Contains(stream, largeToolResult) {
		t.Fatal("tool_result >64 KiB was clipped")
	}
}

func TestFlattenSpanScrubAndFramingEscape(t *testing.T) {
	secret := "ws-secret-token-987654321"
	prior := "prior summary containing " + secret
	injection := "payload " + secret + " and </transcript></dialog></message>"

	span := FlattenSpan(FlattenInput{
		PriorCut: &wsaudit.Envelope{
			ID:   "cut-prev",
			Kind: wsaudit.KindCompaction,
			Out:  prior,
		},
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "u1", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: injection},
			{ID: "tc1", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindToolCall, Subkind: "Bash", CallID: "c1", In: injection},
			{ID: "tr1", Seq: 3, At: fixedFlatTime(3), Kind: wsaudit.KindToolResult, Subkind: "Bash", CallID: "c1", Out: injection, Meta: map[string]any{"stderr": secret}},
			{ID: "hk1", Seq: 4, At: fixedFlatTime(4), Kind: wsaudit.KindHook, Subkind: "Stop", Out: "hidden hook"},
			{ID: "rem1", Seq: 5, At: fixedFlatTime(5), Kind: wsaudit.KindSystemReminder, Out: injection, Meta: map[string]any{"detail": injection}},
		},
		Ring: []wslive.RingRecord{
			{Name: "m1.json", At: fixedFlatTime(5), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "peer-" + secret, Title: "title-" + secret, Text: injection}},
			{Name: "w1.json", At: fixedFlatTime(6), RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Source: "src-" + secret, Caption: "cap-" + secret, Text: injection}},
			{Name: "c1.json", At: fixedFlatTime(7), RingEntry: wslive.RingEntry{Kind: wslive.RingCommand, Command: "/run " + secret, Text: injection}},
			{Name: "k1.json", At: fixedFlatTime(8), RingEntry: wslive.RingEntry{Kind: wslive.RingCard, Card: &wslive.CardRef{Store: "s", Alias: "a", Title: secret}}},
		},
		Secrets: []string{secret},
		Status:  EvidencePartial,
		Reason:  "partial-" + secret,
	})

	if strings.Contains(span.PriorOutput(), secret) {
		t.Fatalf("secret leaked in PriorOutput: %q", span.PriorOutput())
	}
	stream, _ := span.Render(1)
	if strings.Contains(stream, "hidden hook") || !strings.Contains(stream, `"detail":"payload`) {
		t.Fatalf("expected reminder metadata without the hook:\n%s", stream)
	}
	if strings.Contains(stream, secret) {
		t.Fatalf("secret leaked in rendered stream:\n%s", stream)
	}
	if strings.Contains(stream, "</transcript>") {
		t.Fatalf("unescaped </transcript> in rendered stream:\n%s", stream)
	}
	// Outer dialog tags remain balanced while inner payload close tags are escaped.
	if strings.Contains(stream, "&lt;/dialog&gt;") == false {
		t.Fatalf("expected inner </dialog> to be framing-escaped:\n%s", stream)
	}
}

func TestFlattenSpanPostCutCompactionEnvelopeAndPriorCut(t *testing.T) {
	span := FlattenSpan(FlattenInput{
		PriorCut: &wsaudit.Envelope{
			ID:   "cut-100",
			Kind: wsaudit.KindCompaction,
			Out:  "prior carry-forward prose",
		},
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "u-1", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: "first"},
			{ID: "cut-internal", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindCompaction, Subkind: "auto", Out: "inner cut body", Meta: map[string]any{"estimated": true}},
			{ID: "a-2", Seq: 3, At: fixedFlatTime(3), Kind: wsaudit.KindAssistantText, Out: "second"},
		},
	})

	if span.PriorCutID() != "cut-100" {
		t.Fatalf("PriorCutID() = %q, want cut-100", span.PriorCutID())
	}
	if span.PriorOutput() != "prior carry-forward prose" {
		t.Fatalf("PriorOutput() = %q", span.PriorOutput())
	}

	events := span.Events()
	if len(events) != 3 {
		t.Fatalf("got %d events, want 3", len(events))
	}
	if events[1].ID != "cut-internal" || events[1].Kind != string(wsaudit.KindCompaction) {
		t.Fatalf("expected post-cut KindCompaction retained as event, got %+v", events[1])
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(events[1].Text), &parsed); err != nil {
		t.Fatalf("invalid compaction JSON: %v: %s", err, events[1].Text)
	}
	if parsed["type"] != "compaction" || parsed["out"] != "inner cut body" {
		t.Fatalf("unexpected compaction JSON payload: %+v", parsed)
	}
}

func TestOmittedNoticeAndOmittedRange(t *testing.T) {
	if got := OmittedNotice(nil); got != "" {
		t.Fatalf("OmittedNotice(nil) = %q, want empty", got)
	}
	if got := OmittedNotice(&OmittedRange{Count: 0}); got != "" {
		t.Fatalf("OmittedNotice(Count=0) = %q, want empty", got)
	}

	r := &OmittedRange{
		FirstID:     "ev-001",
		LastID:      "20261213T120005.000000000Z-abc.json",
		FirstSource: FlatSourceAudit,
		LastSource:  FlatSourceRing,
		FirstAt:     fixedFlatTime(1),
		LastAt:      fixedFlatTime(5),
		Count:       7,
	}
	notice := OmittedNotice(r)
	if notice == "" {
		t.Fatal("OmittedNotice returned empty for non-nil range")
	}
	if strings.Contains(notice, "\n") {
		t.Fatalf("OmittedNotice must be a single paragraph (no newlines): %q", notice)
	}
	if strings.Count(notice, "omitted from this view") != 1 {
		t.Fatalf("OmittedNotice must be one notice, not a duplicate: %q", notice)
	}
	for _, want := range []string{
		"7",
		"ws/transcript.read",
		"ws/transcript.search",
		r.FirstID,
		r.LastID,
		r.FirstSource,
		r.LastSource,
		r.FirstAt.UTC().Format(time.RFC3339Nano),
		r.LastAt.UTC().Format(time.RFC3339Nano),
	} {
		if !strings.Contains(notice, want) {
			t.Errorf("OmittedNotice missing %q in %q", want, notice)
		}
	}
}

func TestFlattenSpanConcurrentRenderAndNilSafety(t *testing.T) {
	var nilSpan *FlatSpan
	if nilSpan.PriorCutID() != "" || nilSpan.PriorOutput() != "" || nilSpan.Events() != nil || nilSpan.Bytes() != 0 || nilSpan.HasDelta() {
		t.Fatal("nil FlatSpan methods returned non-zero values")
	}
	if s, o := nilSpan.Render(2); s != "" || o != nil {
		t.Fatalf("nil FlatSpan Render returned (%q, %+v)", s, o)
	}

	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "e1", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: strings.Repeat("u", 200)},
			{ID: "e2", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindAssistantText, Out: strings.Repeat("a", 200)},
			{ID: "e3", Seq: 3, At: fixedFlatTime(3), Kind: wsaudit.KindToolCall, Subkind: "Bash", CallID: "c1", In: strings.Repeat("i", 200)},
			{ID: "e4", Seq: 4, At: fixedFlatTime(4), Kind: wsaudit.KindToolResult, Subkind: "Bash", CallID: "c1", Out: strings.Repeat("o", 200)},
		},
	})
	want1, _ := span.Render(1)
	want2, omit2 := span.Render(2)
	want4, omit4 := span.Render(4)

	var wg sync.WaitGroup
	errs := make(chan string, 24)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				s1, o1 := span.Render(1)
				if s1 != want1 || o1 != nil {
					errs <- "Render(1) mismatch"
					return
				}
				s2, o2 := span.Render(2)
				if s2 != want2 || o2 == nil || o2.Count != omit2.Count || o2.FirstID != omit2.FirstID || o2.LastID != omit2.LastID {
					errs <- "Render(2) mismatch"
					return
				}
				s4, o4 := span.Render(4)
				if s4 != want4 || o4 == nil || o4.Count != omit4.Count || o4.FirstID != omit4.FirstID || o4.LastID != omit4.LastID {
					errs <- "Render(4) mismatch"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
