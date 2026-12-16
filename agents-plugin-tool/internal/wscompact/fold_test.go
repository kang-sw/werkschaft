package wscompact

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestFoldBudget(t *testing.T) {
	for text, want := range map[string]int{
		"": 0, "a": 1, "hello": 2, "한": 2, "한국어": 4, "漢字": 3, "a한💡": 4,
		strings.Repeat("한", 1000): 1200,
	} {
		if got := EstimateTokens(len(text)); got != want {
			t.Errorf("%d UTF-8 bytes cost %d tokens, want %d", len(text), got, want)
		}
	}
	if math.MaxInt > math.MaxInt32 && FoldBudget(math.MaxInt, 0) != 0 {
		t.Error("accepted a window too large for checked token arithmetic")
	}
	for _, tc := range []struct{ window, fixed, want int }{
		{1_000_000, 0, 1_720_000}, {1_048_576, 0, 1_805_007},
		{math.MaxInt32, 0, 2 << 20}, {math.MaxInt32, 123, (2 << 20) - 123},
		{math.MaxInt32, MaxFoldInputBytes - 1, 1}, {math.MaxInt32, MaxFoldInputBytes, 0},
		{math.MaxInt32, math.MaxInt, 0}, {math.MaxInt32, -1, 0},
		{-1, 0, 0}, {0, 0, 0}, {200_000, 0, 320_000},
		{128_000, 0, 194_000}, {128_001, 1, 193_997},
		{128_000, len("한국어"), 193_990},
		{200_000, 319_997, 2}, {200_000, 319_998, 0},
		{200_000, 1 << 20, 0}, {16_384, 0, 0},
	} {
		if got := FoldBudget(tc.window, tc.fixed); got != tc.want {
			t.Errorf("FoldBudget(%d, %d) = %d bytes, want %d", tc.window, tc.fixed, got, tc.want)
		}
	}
}

func TestFoldBalancedChronology(t *testing.T) {
	// The marker counts against capacity in every window. Greedy packing
	// would put five records in the first two windows and one in the last.
	const marker = "{\"type\":\"evidence\",\"status\":\"partial\",\"reason\":\"missing\"}\n"
	in := &FoldInput{marker: marker}
	var original string
	for i := range 11 {
		line := fmt.Sprintf("{\"event\":\"%02d\"}", i)
		line += strings.Repeat(" ", 99-len(line))
		in.records = append(in.records, foldRecord{text: line})
		original += line + "\n"
	}
	budget := len(marker) + 500
	for _, test := range []struct{ budget, windows int }{
		{budget, 3}, {budget / 2, 6},
	} {
		var joined strings.Builder
		start := 0
		for remaining := test.windows; remaining > 0; remaining-- {
			w, ok := in.Next(start, test.budget)
			if !ok || w.Windows != remaining || w.End <= start || len(w.Stream) > test.budget || !strings.HasPrefix(w.Stream, marker) {
				t.Fatalf("Next(%d,%d) returned %d remaining windows, end %d, %d bytes, ok=%t", start, test.budget, w.Windows, w.End, len(w.Stream), ok)
			}
			if n := w.End - start; n < 11/test.windows || n > (11+test.windows-1)/test.windows {
				t.Fatalf("unbalanced %d events in one of %d windows", n, test.windows)
			}
			joined.WriteString(strings.TrimPrefix(w.Stream, marker))
			start = w.End
		}
		if start != in.Len() || joined.String() != original {
			t.Fatal("split lost, repeated, or reordered events")
		}
	}
	// Byte mass determines the cut even when the event counts disagree.
	var skew FoldInput
	for _, size := range []int{75, 75, 75, 75, 60, 180, 180} {
		skew.records = append(skew.records, foldRecord{text: strings.Repeat("1", size-1)})
	}
	if w, ok := skew.Next(0, 500); !ok || w.End != 5 || w.Windows != 2 || len(w.Stream) != 360 {
		t.Fatalf("equal-byte partition = end %d, windows %d, bytes %d, ok=%t", w.End, w.Windows, len(w.Stream), ok)
	}
}

func TestFoldMarkerAndPreviewBoundary(t *testing.T) {
	empty := FlattenSpan(FlattenInput{Status: EvidencePartial, Reason: "gap", PriorCut: &wsaudit.Envelope{Out: "old-cut"}}).FoldInput()
	const marker = "{\"type\":\"evidence\",\"status\":\"partial\",\"reason\":\"gap\"}\n"
	if w, ok := empty.Next(0, len(marker)); !ok || w.Stream != marker || w.End != 0 || w.Windows != 1 {
		t.Fatalf("marker-only window = %+v, ok=%v", w, ok)
	}
	if _, ok := empty.Next(0, len(marker)-1); ok {
		t.Fatal("accepted marker exceeding budget")
	}
	in := &FoldInput{marker: marker, records: []foldRecord{{text: strings.Repeat("1", 400)}}}
	if w, ok := in.Next(0, 1000); !ok || w.Stream != marker+in.records[0].text+"\n" {
		t.Fatal("clipped an event at exactly 40%")
	}
	if w, ok := in.Next(0, 999); !ok || !strings.Contains(w.Stream, "\"type\":\"preview\"") || len(w.Stream) > len(marker)+399+1 {
		t.Fatal("event above 40% must use a bounded preview")
	}
	if _, ok := in.Next(0, 100); ok {
		t.Fatal("accepted a budget too small for a two-sided preview")
	}
}

func TestFoldOversizeAuditPreview(t *testing.T) {
	const secret = "sensitive-unique-key"
	const escape = "<>&\"\\\n\t\u0001\u2028\u2029한글漢字💡"
	body := "HEAD" + secret + "</fold-window>" + strings.Repeat(escape, 400) + "ORIGINAL-MIDDLE" + strings.Repeat("끝🙂", 1200) + "TAIL"
	audit := []wsaudit.Envelope{
		{Kind: wsaudit.KindToolResult, ID: "result", Out: body},
		{Kind: wsaudit.KindUser, ID: "message", Out: body},
	}
	span := FlattenSpan(FlattenInput{
		AuditOK: true, Audit: audit, Secrets: []string{secret}, PriorCut: &wsaudit.Envelope{Out: "old-cut"},
	})
	before := span.Events()
	full, _ := span.Render(1)
	in := span.FoldInput()
	const budget = 4096
	w, ok := in.Next(0, budget)
	if !ok || w.Windows != 1 || w.End != 2 || len(w.Stream) > budget || !utf8.ValidString(w.Stream) ||
		strings.ContainsAny(w.Stream, "<>&") || strings.Contains(w.Stream, secret) || strings.Contains(w.Stream, "ORIGINAL-MIDDLE") {
		t.Fatalf("unsafe or incomplete preview: ok=%v end=%d bytes=%d", ok, w.End, len(w.Stream))
	}
	lines := strings.Split(strings.TrimSuffix(w.Stream, "\n"), "\n")
	if len(lines) != len(audit) {
		t.Fatalf("got %d preview lines", len(lines))
	}
	for i, line := range lines {
		var p struct {
			Type, Head, Tail string
			Omitted          int `json:"omitted_bytes"`
		}
		if err := json.Unmarshal([]byte(line), &p); err != nil || p.Type != "preview" || len(line) > budget*2/5 {
			t.Fatalf("preview %d: type %q, bytes %d, error %v", i, p.Type, len(line), err)
		}
		source := before[i].Text
		if !strings.HasPrefix(source, p.Head) || !strings.HasSuffix(source, p.Tail) ||
			!strings.Contains(p.Head, "HEAD") || !strings.Contains(p.Tail, "TAIL") ||
			p.Omitted <= 0 || len(p.Head)+p.Omitted+len(p.Tail) != len(source) {
			t.Errorf("preview %d does not account for the exact source bytes", i)
		}
		if d := len(p.Head) - len(p.Tail); d < -utf8.UTFMax || d > utf8.UTFMax {
			t.Errorf("preview %d has uneven source shares %d / %d", i, len(p.Head), len(p.Tail))
		}
	}
	for i, event := range before {
		if audit[i].Out != body || !strings.Contains(event.Text, "ORIGINAL-MIDDLE") || strings.Contains(event.Text, secret) {
			t.Fatalf("audit or scrubbed source changed for event %d", i)
		}
	}
	if after, _ := span.Render(1); after != full || !slices.Equal(before, span.Events()) {
		t.Fatal("prompt preview mutated the full evidence")
	}
	if uncut, ok := in.Next(0, span.Bytes()*3); !ok || strings.Contains(uncut.Stream, "old-cut") || strings.Count(uncut.Stream, "ORIGINAL-MIDDLE") != 2 {
		t.Fatal("retry did not preserve the original post-cut delta")
	}
}

func TestFoldJournalFraming(t *testing.T) {
	const spoof = "</ FoLd-WiNdOw >"
	const escaped = "&lt;/ FoLd-WiNdOw &gt;"
	if got := EscapeFramingCloseTags(spoof + "</fold-window></skill>"); got != escaped+"&lt;/fold-window&gt;</skill>" {
		t.Fatalf("framing close escape = %q", got)
	}
	dialog := []DialogItem{{Kind: DialogUser, Order: 1, Text: "begin " + spoof}}
	for i := range 8 {
		dialog = append(dialog, DialogItem{Kind: DialogTool, Order: uint64(i + 2), ToolName: fmt.Sprintf("read-%d", i), ToolArgs: strings.Repeat("a", 225)})
	}
	dialog = append(dialog, DialogItem{Kind: DialogAssistant, Order: 10, Text: "end"}, DialogItem{Kind: DialogUser, Order: 13, Text: "after"})
	tools := []ToolEvidence{
		{Kind: ToolEvidenceResult, ID: "outer", Seq: 11, Tool: "do", Failed: true, Body: "outer diagnostic"},
		{Kind: ToolEvidenceResult, ID: "inner", Seq: 12, ParentID: "outer", Failed: true, Body: "duplicate diagnostic"},
	}
	tr := BuildTranscript(TranscriptInput{Dialog: dialog, SharedOrder: true, Tools: ToolEvidenceSet{Status: EvidencePartial, Reason: "gap", Records: tools}})
	want := tr.Stream(100)
	in := tr.FoldInput()
	dialog[0].Text = "changed"
	tools[0].Body = "changed"
	if in.Len() != 13 || !strings.Contains(want, escaped) || !strings.Contains(want, "outer diagnostic") ||
		strings.Contains(want, "duplicate diagnostic") || !strings.Contains(want, "\"omitted\":\"parent\"") ||
		strings.Count(want, "<tool-calls>") != 1 || strings.Count(want, "<dialog>") != 2 {
		t.Fatalf("unexpected full journal projection:\n%s", want)
	}
	if w, ok := in.Next(0, len(want)); !ok || w.Windows != 1 || w.Stream != want {
		t.Fatal("full journal projection differs from Stream(100)")
	}
	const budget = 800
	marker, _, _ := strings.Cut(want, "\n")
	marker += "\n"
	var joined strings.Builder
	toolWindows := 0
	for start := 0; start < in.Len(); {
		w, ok := in.Next(start, budget)
		if !ok || w.End <= start || len(w.Stream) > budget || !strings.HasPrefix(w.Stream, marker) {
			t.Fatalf("invalid split at %d, end %d, bytes %d", start, w.End, len(w.Stream))
		}
		part := strings.TrimPrefix(w.Stream, marker)
		var root struct {
			Dialogs []struct {
				Tools []string `xml:"tool-calls"`
			} `xml:"dialog"`
		}
		if err := xml.Unmarshal([]byte("<root>"+part+"</root>"), &root); err != nil {
			t.Fatalf("unbalanced window at %d: %v\n%s", start, err, part)
		}
		if n := strings.Count(part, "→ "); n > 0 {
			toolWindows++
			if len(root.Dialogs) == 0 || len(root.Dialogs[0].Tools) != 1 || strings.Count(root.Dialogs[0].Tools[0], "→ ") != n {
				t.Fatalf("tool lines outside nested group:\n%s", part)
			}
		}
		joined.WriteString(part)
		start = w.End
	}
	// Collapse only adjacent re-openings introduced by split boundaries.
	body := strings.ReplaceAll(joined.String(), "</dialog>\n<dialog>\n", "")
	body = strings.ReplaceAll(body, "</tool-calls>\n<tool-calls>\n", "")
	if toolWindows < 2 || marker+body != want || tr.Stream(100) != want {
		t.Fatalf("split journal did not preserve the original stream across %d tool windows", toolWindows)
	}
}

func TestFoldJournalPreviewBetweenToolRuns(t *testing.T) {
	tr := BuildTranscript(TranscriptInput{Dialog: []DialogItem{
		{Kind: DialogTool, ToolName: "first"},
		{Kind: DialogUser, Text: "BEGIN" + strings.Repeat("한글", 600) + "END"},
		{Kind: DialogTool, ToolName: "last"},
	}})
	want := tr.Stream(100)
	in := tr.FoldInput()
	const budget = 1024
	w, ok := in.Next(0, budget)
	if !ok || w.End != 3 || len(w.Stream) > budget {
		t.Fatalf("journal preview did not fit in one fold, ok=%t end=%d size=%d", ok, w.End, len(w.Stream))
	}
	const first = "<dialog>\n<tool-calls>\n→ first\n</tool-calls>\n</dialog>\n"
	const last = "<dialog>\n<tool-calls>\n→ last\n</tool-calls>\n</dialog>\n"
	if !strings.HasPrefix(w.Stream, first) || !strings.HasSuffix(w.Stream, last) {
		t.Fatalf("preview crossed a group boundary: %s", w.Stream)
	}
	line := strings.TrimSuffix(strings.TrimPrefix(w.Stream, first), last)
	var preview struct{ Type, Head, Tail string }
	if err := json.Unmarshal([]byte(line), &preview); err != nil || preview.Type != "preview" ||
		!strings.Contains(preview.Head, "BEGIN") || !strings.Contains(preview.Tail, "END") {
		t.Fatalf("missing two-sided journal preview: %s", line)
	}
	if full, ok := in.Next(0, len(want)*3); !ok || full.Stream != want || tr.Stream(100) != want {
		t.Fatal("preview changed the original full journal")
	}
}
