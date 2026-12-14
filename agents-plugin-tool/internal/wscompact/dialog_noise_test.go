package wscompact

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const deliveryHead = "[ws mailbox] 1 message(s) arrived for session_key example-key. They were already received through mailbox.recv; do not call it again for these."

func TestRestoredMailWakeCaptionAndDeliveryHeader(t *testing.T) {
	for _, caption := range []string{deliveryHead, "mail from id:peer:"} {
		body := "mail from id:peer:\nstatus: done"
		if caption == deliveryHead {
			body = deliveryHead + "\n\n" + body
		}
		got := BuildDialog("", []DialogItem{{Kind: DialogWake, Cause: "mail", Caption: caption, Text: body}}, DialogBytes)
		if strings.Contains(got, "caption=") || strings.Contains(got, "arrived for session_key") || !strings.Contains(got, "status: done") {
			t.Fatalf("redundant wake framing:\n%s", got)
		}
	}
	for _, item := range []DialogItem{
		{Kind: DialogWake, Cause: "timer", Caption: "distinct caption", Text: "body"},
		{Kind: DialogWake, Cause: "mail", Text: "[ws mailbox] custom header\n\nbody"},
	} {
		got := BuildDialog("", []DialogItem{item}, DialogBytes)
		if !strings.Contains(got, item.Text) || item.Caption != "" && !strings.Contains(got, `caption="distinct caption"`) {
			t.Fatalf("unrecognized framing lost:\n%s", got)
		}
	}
}

func TestRestoredMailPairedReceiptConsolidation(t *testing.T) {
	body := "Reply with mailbox.send(to: \"id:peer\").\n[subagent id:peer \"worker\"] turn done\n\nstatus: done\nclean: yes"
	for _, tc := range []struct {
		name   string
		items  []DialogItem
		stubs  int
		paired bool
	}{
		{"unique", restorePair(body), 0, true},
		{"sent", func() []DialogItem { p := restorePair(body); p[0].Direction = "sent"; return p }(), 1, false},
		{"unmatched", func() []DialogItem { p := restorePair(body); p[0].Title = "other"; return p }(), 1, false},
		{"ambiguous receipts", func() []DialogItem { p := restorePair(body); return append([]DialogItem{p[0]}, p...) }(), 2, false},
		{"ambiguous wakes", func() []DialogItem { p := restorePair(body); return append(p, p[1]) }(), 1, false},
		{"batch", func() []DialogItem {
			p := restorePair(body)
			p[1].Text += "\n\n" + restoreEnvelope("id:other", "second report", restoreMailAt)
			return p
		}(), 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, _ := json.Marshal(tc.items)
			got := BuildDialog("", tc.items, DialogBytes)
			if strings.Count(got, "<mail ") != tc.stubs || strings.Contains(got, `mail-id="full-history-id"`) != tc.paired {
				t.Fatalf("pairing or receipt suppression mismatch:\n%s", got)
			}
			wakes := strings.Join(wakeBlockRE.FindAllString(got, -1), "\n")
			if !strings.Contains(wakes, MailBodyIdentity(body)) || !strings.Contains(wakes, "status: done") || strings.Contains(wakes, "Reply with") {
				t.Fatalf("display cleanup changed raw identity or lost payload:\n%s", got)
			}
			after, _ := json.Marshal(tc.items)
			if string(before) != string(after) {
				t.Fatal("mutated input")
			}
			assertRestoreProjection(t, got)
		})
	}
}

func TestRestoredMailDisplayBodyExactWrappers(t *testing.T) {
	const payload = "status: done\nclean: yes\nfindings: none"
	for _, prefix := range []string{
		"[subagent id:peer] turn done\n\n",
		"Reply with mailbox.send(to: \"id:peer\").\n[subagent id:peer \"" + strings.Repeat("long label ", 150) + "\"] turn done\n\n",
		"[ws note: from a peer lead session (Codex, not a worker), with the same authority as yours]\n[subagent id:peer] turn done\n\n",
		"[wsflow note: from the user's Companion Brain (Codex-6.1, advisory/relayed assistant context — not an authoritative peer lead directive)]\n",
	} {
		body := prefix + payload
		if got := MailDisplayBody(body); got != payload {
			t.Fatalf("preview = %q", got)
		}
		got := BuildDialog("", restorePair(body), DialogBytes)
		if !strings.Contains(got, payload) || !strings.Contains(got, MailBodyIdentity(body)) {
			t.Fatalf("payload or identity lost:\n%s", got)
		}
		assertRestoreMailBounds(t, got)
		combined := assertRestoreProjection(t, restoreRecent("full-history-id", "id:peer", payload, restoreMailAt, body)+got)
		if strings.Count(combined, "findings: none") != 1 || strings.Count(combined, "[mail-ref ") != 1 {
			t.Fatalf("two-pass dedup failed:\n%s", combined)
		}
	}
	for _, body := range []string{
		"Reply with mailbox.send(to: \"id:other\").\n[subagent id:peer] turn done\n" + payload,
		"[subagent id:peer] turn interrupted: error\n" + payload,
		"[ws note: custom note]\n" + payload,
		"[relation: unknown]\n" + payload,
		"[subagent id:peer] turn done: error\n" + payload,
		"some prose\n[subagent id:peer] turn done\n" + payload,
	} {
		if got := MailDisplayBody(body); got != body {
			t.Fatalf("stripped unrecognized prose: %q", got)
		}
	}
}

func TestRestoredMailEphemeralWakes(t *testing.T) {
	for _, body := range []string{
		"Whiteboard lead nudge (hourly).\nOpen topics:\n- example: waiting",
		"Whiteboard lead nudge (overdue, hourly).\nOverdue topics:\n- example",
		"Whiteboard lead nudge (unblocked).\n- example: ready",
		"Reply with mailbox.send(to: \"id:peer\").\n[subagent id:peer \"worker\"] turn done\n\n(no final message)\n",
	} {
		items := restorePair(body)
		items[0].Peer = "system"
		items[1].Text = deliveryHead + "\n\n" + restoreEnvelope("system", body, restoreMailAt)
		items = append([]DialogItem{{Kind: DialogUser, Text: "before"}}, append(items, DialogItem{Kind: DialogAssistant, Text: "after"})...)
		got := BuildDialog("", items, DialogBytes)
		if strings.Contains(got, "<wake") || strings.Contains(got, "<mail ") || strings.Index(got, "before") > strings.Index(got, "after") {
			t.Fatalf("ephemeral wake retained or chronology lost:\n%s", got)
		}
	}
	for _, item := range []DialogItem{
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("id:peer", "Whiteboard lead nudge (hourly).\nreport", restoreMailAt)},
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("system", "Whiteboard lead nudge (unknown).\nreport", restoreMailAt)},
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("system", "[subagent id:peer] turn done\n\n(no final message)\nworktree: unreleased", restoreMailAt)},
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("system", "Whiteboard lead nudge (hourly).\nreport", restoreMailAt), Truncated: true},
		{Kind: DialogWake, Cause: "mail", Text: restoreEnvelope("system", "Whiteboard lead nudge (hourly).\nreport", restoreMailAt) + "\n\n" + restoreEnvelope("id:peer", "status: done", restoreMailAt)},
		{Kind: DialogWake, Cause: "timer", Text: "system event"},
	} {
		if got := BuildDialog("", []DialogItem{item}, DialogBytes); !strings.Contains(got, "<wake") {
			t.Fatalf("meaningful wake lost: %+v", item)
		}
	}
}

func TestBuildRingDialogNoiseSavings(t *testing.T) {
	var records []wslive.RingRecord
	var legacy strings.Builder
	legacy.WriteString("## Dialog\n<dialog>\n")
	for i := 0; i < 8; i++ {
		body := fmt.Sprintf("Reply with mailbox.send(to: \"id:worker-%d\").\n[subagent id:worker-%d \"validator\"] turn done\n\nstatus: done\nclean: yes\nfindings: validated package %d", i, i, i)
		wake := deliveryHead + "\n\n" + restoreEnvelope("id:peer", body, restoreMailAt)
		key := fmt.Sprintf("mail-%d.json", i)
		records = append(records,
			wslive.RingRecord{RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: "recv", Peer: "id:peer", Title: mailBodyTitle(body), HistoryKey: key, BodyBytes: len(body)}},
			wslive.RingRecord{RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Caption: deliveryHead, Text: wake}},
		)
		fmt.Fprintf(&legacy, "<mail history-key=%q direction=\"recv\" peer=\"id:peer\" title=\"%s\"/>\n<wake cause=\"mail\" caption=\"%s\" mail-id=\"mail-%d\">\n%s\n</wake>\n", key, EscapeXMLAttr(mailBodyTitle(body)), deliveryHead, i, annotateMailEnvelopes(wake))
	}
	legacy.WriteString("</dialog>\n")
	before, _ := json.Marshal(records)
	ioBefore := wsstate.FileIOCounters()
	got := BuildRingDialog(records, "").Dialog
	if len(got)*2 >= legacy.Len() {
		t.Fatalf("expected >50%% savings: old=%d new=%d", legacy.Len(), len(got))
	}
	if strings.Count(got, "status: done") != 8 || strings.Count(got, "findings:") != 8 {
		t.Fatalf("substantive payload lost:\n%s", got)
	}
	after, _ := json.Marshal(records)
	if string(before) != string(after) || !reflect.DeepEqual(ioBefore, wsstate.FileIOCounters()) {
		t.Fatal("rendering mutated ring or performed I/O")
	}
	assertRestoreMailBounds(t, assertRestoreProjection(t, got))
	t.Logf("dialog bytes: %d -> %d (%.1f%% saved)", legacy.Len(), len(got), 100*(1-float64(len(got))/float64(legacy.Len())))
}

func TestBuildRingDialogRejectsClippedTickets(t *testing.T) {
	const complete = "261201-feat-complete-ticket"
	const partial = "261202-fix-compaction-dialog-noise"
	const path = "ai-docs/tickets/ready/261203-fix-structured-ticket.md"
	for _, tc := range []struct{ name, preview, want string }{
		{"ellipsis", partial + "...", complete},
		{"unicode ellipsis", partial + "…", complete},
		{"cap", strings.Repeat(" ", wslive.ArgsPreviewCap-len(partial)) + partial, complete},
		{"partial extension", "ai-docs/tickets/ready/" + partial + ".m…", complete},
		{"trailing hyphen", partial + "-…", complete},
		{"complete bare", partial, partial},
		{"complete filename", partial + ".md", partial},
		{"quoted", `{"ticket":"` + partial + `"}`, partial},
		{"structured first", partial + "… " + path, path},
		{"prefer path", partial + " " + path, path},
		{"complete path before clipped suffix", path + "…", path},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := []wslive.RingRecord{
				{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: complete}},
				{RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{Name: "read", ArgsPreview: tc.preview}}}}}}},
			}
			if got := BuildRingDialog(records, "").Ticket; got != tc.want {
				t.Fatalf("ticket = %q, want %q", got, tc.want)
			}
		})
	}
	for _, truncated := range []bool{true, false} {
		records := []wslive.RingRecord{{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: partial, Truncated: truncated}}}
		got := BuildRingDialog(records, "").Ticket
		if truncated && got != "" || !truncated && got != partial {
			t.Fatalf("truncated=%v ticket=%q", truncated, got)
		}
	}
}

func TestParseCheckpointSummaryAcrossDialogCleanup(t *testing.T) {
	const raw = "[subagent id:peer] turn done\n\nstatus: done"
	legacy := "## Dialog\n<dialog>\n<mail history-key=\"full-history-id.json\" direction=\"recv\" peer=\"id:peer\" title=\"[subagent id:peer] turn done\"/>\n<wake cause=\"mail\" caption=\"" + deliveryHead + "\">\n" + deliveryHead + "\n\n" + restoreEnvelope("id:peer", raw, restoreMailAt) + "\n</wake>\n</dialog>\n"
	clean := BuildDialog("", restorePair(raw), DialogBytes)
	for _, lead := range []bool{true, false} {
		input := CheckpointInput{Lead: lead, Ticket: "261201-feat-example", Prose: []string{"preserved preference", "practice", "decision", "current", "next", "rapport", "residual"}, Rereads: FormatRereadIndex([]string{"internal/example.go"}, map[string]LineCount{"internal/example.go": {Lines: 1}})}
		input.Dialog = legacy
		old := ParseCheckpointSummary(BuildCheckpoint(input))
		input.Dialog = clean
		got := ParseCheckpointSummary(BuildCheckpoint(input))
		if old == nil || !reflect.DeepEqual(old, got) || old.Prose[3] != "current" || len(old.Paths) != 1 || old.Paths[0] != "internal/example.go" {
			t.Fatalf("lead=%v legacy=%+v clean=%+v", lead, old, got)
		}
	}
}
