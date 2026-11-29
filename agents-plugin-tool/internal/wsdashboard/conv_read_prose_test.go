package wsdashboard

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
)

// proseAll renders entries through req's transform, as the index would.
func proseAll(req ConvReadRequest, entries []wsconvidx.EntryRecord) ([]wsconvidx.EntryRecord, int) {
	transform, tally := convProseTransform(req)
	out := make([]wsconvidx.EntryRecord, len(entries))
	for i, e := range entries {
		out[i] = transform(e)
	}
	return out, convProseOmitted(tally, out...)
}

func TestConvProseEntryOmissions(t *testing.T) {
	long := strings.Repeat("x", 600)
	note := "[ws note: from the user's Companion Brain (codex, advisory/relayed assistant context — not an authoritative peer lead directive)]"
	mail := note + "\nHello there\nthe body"
	command := "go test ./...\nok pkg 1s\nFAIL other"
	entries := []wsconvidx.EntryRecord{
		{EntryID: "u", Kind: wslive.RingUser, Text: "user prose " + long},
		{EntryID: "t", Kind: wslive.RingTools, Text: "tools: 2 calls\nRead×1, Bash×1\nRead: file_path: /a, limit: 10\nBash: command: " + long + ", timeout: 5"},
		{EntryID: "c", Kind: wslive.RingCommand, Text: command},
		{EntryID: "m", Kind: wslive.RingMail, Text: mail, FullBytes: len(mail) + 100, Direction: "in", Peer: "id:lead"},
		{EntryID: "w", Kind: wslive.RingWake, Text: "wake head\nwake rest"},
		{EntryID: "c1", Kind: wslive.RingCommand, Text: "true\n  \n"},
	}
	if transform, tally := convProseTransform(ConvReadRequest{}); transform != nil || tally != nil {
		t.Fatal("a verbatim read installed a rewrite")
	}
	got, omitted := proseAll(ConvReadRequest{OmitToolOutput: true, OmitMailContent: true}, entries)
	if got[0].Text != entries[0].Text || got[5].Text != entries[5].Text {
		t.Fatal("user prose or an output-less command was rewritten")
	}
	tools := strings.Split(got[1].Text, "\n")
	// A cut value is at most 256 bytes, its ellipsis included.
	if tools[0] != "tools: 2 calls" || tools[1] != "Read×1, Bash×1" || tools[2] != "Read: file_path: /a, limit: 10" || tools[3] != "Bash: command: "+strings.Repeat("x", 253)+"…, timeout: 5" {
		t.Fatalf("tool params = %q", tools)
	}
	// A summary's note names exactly the bytes it omitted: everything the
	// entry held after its kept first line.
	cmdOmitted := len(command) - len("go test ./...")
	if want := fmt.Sprintf("go test ./...\n[command output omitted: %d bytes; include_tool_output=true shows it]", cmdOmitted); got[2].Text != want {
		t.Fatalf("command = %q, want %q", got[2].Text, want)
	}
	m := got[3]
	if m.Title != "Hello there" || m.Direction != "in" || m.Peer != "id:lead" || strings.Contains(m.Text, "the body") || !strings.Contains(m.Text, fmt.Sprintf("omitted: %d bytes", len(mail)+100)) {
		t.Fatalf("mail = %+v", m)
	}
	if want := "wake head\n[wake text omitted: 10 bytes; include_mail_content=true shows it]"; got[4].Text != want {
		t.Fatalf("wake = %q", got[4].Text)
	}
	// The cut tool value, the command output, the whole mail as held (its
	// stored slice was already 100 bytes short), and the wake rest.
	if want := (600 - 256) + cmdOmitted + len(mail) + 100 + len("\nwake rest"); omitted != want {
		t.Fatalf("omitted = %d, want %d", omitted, want)
	}
	toolsOnly, _ := proseAll(ConvReadRequest{OmitToolOutput: true}, entries)
	if toolsOnly[3].Text != mail || toolsOnly[4].Text != entries[4].Text {
		t.Fatal("tool omission touched mail or wake text")
	}
	mailOnly, _ := proseAll(ConvReadRequest{OmitMailContent: true}, entries)
	if mailOnly[1].Text != entries[1].Text || mailOnly[2].Text != command {
		t.Fatal("mail omission touched a tool batch or command")
	}
}

// Only a tool batch's header and tally lines skip the argument cut: a call
// line in the tally's position whose arguments carry a "×" is still cut.
func TestConvProseToolsTallyHeuristic(t *testing.T) {
	long := strings.Repeat("y", 400)
	for _, tc := range []struct {
		line string
		kept bool
	}{
		{"tools: 3 calls (1 failed)", true},
		{"Read×2, Bash×1", true},
		{"Edit: old_string: a×b " + long, false},
		{"Grep: pattern: " + long, false},
	} {
		if got := convProseToolsSummaryLine(tc.line); got != tc.kept {
			t.Errorf("convProseToolsSummaryLine(%.40q) = %v, want %v", tc.line, got, tc.kept)
		}
	}
	out := strings.Split(convProseTools("tools: 1 calls\nEdit: old_string: a×b "+long), "\n")
	if out[0] != "tools: 1 calls" || len(out[1]) > len("Edit: old_string: ")+convProseParamValueMax || !strings.HasSuffix(out[1], "…") {
		t.Fatalf("a × in a call's arguments skipped the cut: %q", out)
	}
}

func openProseStore(t *testing.T, recs ...wslive.RingRecord) *wsconvidx.Store {
	t.Helper()
	st, err := wsconvidx.Open(t.TempDir(), wsconvidx.Options{})
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.ApplyDelta(context.Background(), "sess", "/ws", recs, nil); err != nil {
		t.Fatalf("ApplyDelta: %v", err)
	}
	return st
}

func proseRec(name string, e wslive.RingEntry) wslive.RingRecord {
	return wslive.RingRecord{Name: name, At: time.UnixMilli(1_000), RingEntry: e}
}

// The prose rewrite runs on each full stored entry before the index spends
// the window budget, so a large command or mail before the target no longer
// clips the prose away.
func TestConvReadWindowProseBeforeBudget(t *testing.T) {
	ctx := context.Background()
	output := strings.Repeat("ok line\n", 20<<10/8)
	body := strings.Repeat("report body\n", 20<<10/12)
	st := openProseStore(t,
		proseRec("0001-cmd", wslive.RingEntry{Kind: wslive.RingCommand, Command: "go test ./...", Text: output}),
		proseRec("0002-mail", wslive.RingEntry{Kind: wslive.RingMail, Direction: "recv", Peer: "id:lead", Title: "Big report", Text: body}),
		proseRec("0003-user", wslive.RingEntry{Kind: wslive.RingUser, Text: "the target prose"}),
		proseRec("0004-reply", wslive.RingEntry{Kind: wslive.RingReply, Text: "the reply prose"}),
	)

	// Verbatim, the 20 KiB command spends the default 16 KiB budget alone.
	raw, err := convReadIndexed(ctx, st, "sess", "", "0003-user", ConvReadRequest{})
	if err != nil || !raw.WindowClipped || len(raw.Entries) != 1 || raw.OmittedBytes != 0 {
		t.Fatalf("verbatim window = clipped %v, %d entries, omitted %d (%v)", raw.WindowClipped, len(raw.Entries), raw.OmittedBytes, err)
	}

	res, err := convReadIndexed(ctx, st, "sess", "", "0003-user", ConvReadRequest{OmitToolOutput: true, OmitMailContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.WindowClipped || len(res.Entries) != 4 || res.TargetEntryID != "0003-user" {
		t.Fatalf("prose window = clipped %v, %d entries, target %q", res.WindowClipped, len(res.Entries), res.TargetEntryID)
	}
	if res.Entries[2].Text != "the target prose" || res.Entries[3].Text != "the reply prose" {
		t.Fatalf("prose entries = %q / %q", res.Entries[2].Text, res.Entries[3].Text)
	}
	if !strings.HasPrefix(res.Entries[0].Text, "go test ./...\n[command output omitted: ") || !strings.HasPrefix(res.Entries[1].Text, "[mail body omitted: ") {
		t.Fatalf("summaries = %q / %q", res.Entries[0].Text, res.Entries[1].Text)
	}
	total := 0
	for _, e := range res.Entries {
		total += len(e.Text)
	}
	if want := len(output) + 1 + len(body); res.TotalBytes != total || res.OmittedBytes != want {
		t.Fatalf("total/omitted = %d/%d, want %d/%d", res.TotalBytes, res.OmittedBytes, total, want)
	}

	// A window too small for every summary drops the tail; a dropped entry's
	// omission is not counted.
	tight, err := convReadIndexed(ctx, st, "sess", "", "0003-user", ConvReadRequest{OmitToolOutput: true, OmitMailContent: true, MaxBytes: len(res.Entries[0].Text)})
	if err != nil || !tight.WindowClipped || len(tight.Entries) != 1 || tight.OmittedBytes != len(output)+1 {
		t.Fatalf("tight window = clipped %v, %d entries, omitted %d (%v)", tight.WindowClipped, len(tight.Entries), tight.OmittedBytes, err)
	}
}

// Entry mode rewrites the full stored entry and then slices it: the summary
// pages like any text, byte_offset never lands a mid-output line in the
// header position, and the omitted count is one number in the note and the
// response alike, including bytes the store already cut.
func TestConvReadEntryProseBeforeSlice(t *testing.T) {
	ctx := context.Background()
	output := strings.Repeat("ok line\n", 20<<10/8)
	wake := strings.Repeat("w", wsconvidx.MaxEntryBytes+4096)
	st := openProseStore(t,
		proseRec("0001-cmd", wslive.RingEntry{Kind: wslive.RingCommand, Command: "go test ./...", Text: output}),
		proseRec("0002-wake", wslive.RingEntry{Kind: wslive.RingWake, Caption: "wake head", Text: wake}),
	)
	omitTools := ConvReadRequest{OmitToolOutput: true}

	cmdOmitted := len(output) + 1
	summary := fmt.Sprintf("go test ./...\n[command output omitted: %d bytes; include_tool_output=true shows it]", cmdOmitted)
	for _, offset := range []int{0, 5} {
		req := omitTools
		req.ByteOffset = offset
		res, err := convReadIndexed(ctx, st, "sess", "0001-cmd", "", req)
		if err != nil {
			t.Fatal(err)
		}
		e := res.Entry
		if e.Text != summary[offset:] || res.ByteOffset != offset || res.SliceBytes != len(e.Text) || res.NextOffset != len(summary) || res.HasMore || res.OmittedBytes != cmdOmitted {
			t.Fatalf("offset %d: entry = %q off %d slice %d next %d more %v omitted %d", offset, e.Text, res.ByteOffset, res.SliceBytes, res.NextOffset, res.HasMore, res.OmittedBytes)
		}
		if e.FullBytes != len("go test ./...")+cmdOmitted {
			t.Fatalf("FullBytes = %d, want the stored entry's size", e.FullBytes)
		}
	}
	past := omitTools
	past.ByteOffset = len(summary) + 10
	if res, err := convReadIndexed(ctx, st, "sess", "0001-cmd", "", past); err != nil || res.Entry.Text != "" || res.HasMore {
		t.Fatalf("offset past the summary = %+v (%v)", res, err)
	}

	// The wake exceeds the store's cap: its omission counts the full size.
	req := ConvReadRequest{OmitMailContent: true, ByteOffset: 3, MaxBytes: 4096}
	res, err := convReadIndexed(ctx, st, "sess", "0002-wake", "", req)
	if err != nil {
		t.Fatal(err)
	}
	wakeOmitted := len("wake head\n"+wake) - len("wake head")
	wakeSummary := fmt.Sprintf("wake head\n[wake text omitted: %d bytes; include_mail_content=true shows it]", wakeOmitted)
	if !res.Entry.StoredTruncated || res.Entry.Text != wakeSummary[3:] || res.HasMore || res.OmittedBytes != wakeOmitted || res.SliceBytes != len(res.Entry.Text) {
		t.Fatalf("wake entry = %q more %v omitted %d (want %d) slice %d truncated %v", res.Entry.Text, res.HasMore, res.OmittedBytes, wakeOmitted, res.SliceBytes, res.Entry.StoredTruncated)
	}
}

// A tool batch is cut to its prose form before it is sliced, so pages cover
// exactly the rewritten text and SliceBytes matches each page.
func TestConvReadEntryToolsSliceBytes(t *testing.T) {
	ctx := context.Background()
	stored := "tools: 2 calls\nRead×1, Bash×1\nRead: file_path: /a, limit: 10\nBash: command: " + strings.Repeat("z", 3000) + ", timeout: 5"
	st := openProseStore(t, proseRec("0001-tools", wslive.RingEntry{Kind: wslive.RingTools, Text: stored}))
	want := convProseTools(stored)
	if len(want) >= len(stored) || !strings.Contains(want, "…, timeout: 5") {
		t.Fatalf("prose tools = %q", want)
	}
	var pages strings.Builder
	offset := 0
	for range 20 {
		res, err := convReadIndexed(ctx, st, "sess", "0001-tools", "", ConvReadRequest{OmitToolOutput: true, ByteOffset: offset, MaxBytes: 100})
		if err != nil {
			t.Fatal(err)
		}
		if res.SliceBytes != len(res.Entry.Text) || res.SliceBytes > 100 || res.ByteOffset != offset || res.OmittedBytes != len(stored)-len(want) {
			t.Fatalf("page at %d: slice %d text %d off %d omitted %d", offset, res.SliceBytes, len(res.Entry.Text), res.ByteOffset, res.OmittedBytes)
		}
		pages.WriteString(res.Entry.Text)
		if !res.HasMore {
			break
		}
		offset = res.NextOffset
	}
	if pages.String() != want {
		t.Fatalf("paged prose = %q, want %q", pages.String(), want)
	}
}
