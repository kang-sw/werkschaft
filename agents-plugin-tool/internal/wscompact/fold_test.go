package wscompact

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"math/rand/v2"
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

// denseFoldText is deterministic base64 with all three character classes.
func denseFoldText(t *testing.T, n int, seed uint64) string {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	raw := make([]byte, n*3/4+3)
	for i := range raw {
		raw[i] = byte(rng.Uint32())
	}
	s := base64.StdEncoding.EncodeToString(raw)[:n]
	if !strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") || !strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyz") || !strings.ContainsAny(s, "0123456789") {
		t.Fatal("dense fixture lacks a character class")
	}
	return s
}

func TestEstimateTextTokens(t *testing.T) {
	prose := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 100)
	dense := strings.Repeat("aB1", 21) + "x" // 64 bytes
	slashed := strings.Repeat("Ab1/", 20)    // 80 bytes
	escaped := strings.ReplaceAll(slashed, "/", `\/`)
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"empty", "", 0},
		{"one byte", "a", 1},
		{"prose", prose, EstimateTokens(len(prose))},
		{"korean", "한국어", 9},
		{"korean run", strings.Repeat("한", 1000), 3000},
		{"dense 64", dense, (64*10 + 10) / 11},
		{"dense 63", dense[:63], EstimateTokens(63)},
		{"dense slash", slashed, (80*10 + 10) / 11},
		{"json escaped slash", escaped, (100*10 + 10) / 11},
		{"double escaped slash", strings.ReplaceAll(slashed, "/", `\\/`), (120*10 + 10) / 11},
		{"lowercase hex 64", strings.Repeat("0123456789abcdef", 4), EstimateTokens(64)},
		{"sha1 hex 40", strings.Repeat("deadbeef12", 4), EstimateTokens(40)},
		{"uuid", "123e4567-e89b-12d3-a456-426614174000", EstimateTokens(36)},
		{"uppercase uuid", "123E4567-E89B-12D3-A456-426614174000", EstimateTokens(36)},
		{"path", "/Users/Name/go/pkg/mod/github.com/Org/repo@v1.2.3/internal/File9.go", EstimateTokens(67)},
		{"trailing backslash", `abc\`, EstimateTokens(4)},
		{"broken escape", strings.Repeat("aB1", 11) + `\n` + strings.Repeat("aB1", 11), EstimateTokens(68)},
		// Two ASCII bytes and the space share one rounding: (3*2+4)/5 = 2.
		{"mixed", "x " + dense + " 한", 2 + 59 + 3},
	} {
		if got := EstimateTextTokens(tc.text); got != tc.want {
			t.Errorf("%s: EstimateTextTokens = %d, want %d", tc.name, got, tc.want)
		}
	}
	b64 := denseFoldText(t, 100_000, 1)
	if got, want := EstimateTextTokens(b64), (100_000*10+10)/11; got != want {
		t.Errorf("base64 run = %d tokens, want %d", got, want)
	}
	// Joined parts match the joined string, even when a part boundary splits
	// a dense run or the backslash of an escaped slash.
	joined := "x" + escaped + "한" + dense
	for _, cut := range []int{0, 1, 5, 9, 10, 40, len(joined) - 1, len(joined)} {
		if got, want := EstimateJoinedTextTokens(joined[:cut], joined[cut:]), EstimateTextTokens(joined); got != want {
			t.Errorf("split at %d: joined estimate %d, want %d", cut, got, want)
		}
	}
	if EstimateJoinedTextTokens("", "") != 0 || EstimateJoinedTextTokens("", "a") != 1 {
		t.Error("joined estimate of empty or one-byte parts")
	}
}

func TestFoldTokenBudget(t *testing.T) {
	for _, tc := range []struct{ window, fixed, want int }{
		{1_000_000, 0, 688_000}, {1_000_000, 687_999, 1}, {1_000_000, 688_000, 0},
		{1_000_000, 1 << 30, 0}, {1_000_000, -1, 0}, {128_000, 0, 77_600},
		{-1, 0, 0}, {0, 0, 0}, {16_384, 0, 0},
	} {
		if got := FoldTokenBudget(tc.window, tc.fixed); got != tc.want {
			t.Errorf("FoldTokenBudget(%d, %d) = %d, want %d", tc.window, tc.fixed, got, tc.want)
		}
	}
	if math.MaxInt > math.MaxInt32 && FoldTokenBudget(math.MaxInt, 0) != 0 {
		t.Error("accepted a window too large for checked token arithmetic")
	}
	// Pure ASCII fixed text matches the byte-only allowance at 2.5 B/tok.
	for _, fixed := range []int{0, 1, 4, 5, 999, 320_001} {
		text := strings.Repeat("w", fixed)
		if got, want := FoldTokenBudget(1_000_000, EstimateTextTokens(text))*5/2, FoldBudget(1_000_000, fixed); got != want {
			t.Errorf("ASCII fixed %d bytes: token capacity %d bytes, byte budget %d", fixed, got, want)
		}
	}
}

func newTestFoldInput(marker string, texts ...string) *FoldInput {
	in := &FoldInput{marker: marker}
	for _, text := range texts {
		in.records = append(in.records, newFoldRecord(text, foldJSON))
	}
	return in
}

// foldWindows plans every window of in from 0 under limits.
func foldWindows(t *testing.T, in *FoldInput, limits FoldLimits) []FoldWindow {
	t.Helper()
	var out []FoldWindow
	var joined strings.Builder
	for start := 0; start < in.Len(); {
		w, ok := in.NextLimits(start, limits)
		if !ok || w.End <= start || len(w.Stream) > limits.Bytes {
			t.Fatalf("NextLimits(%d, %+v) = end %d, %d bytes, ok=%t", start, limits, w.End, len(w.Stream), ok)
		}
		if limits.Tokens > 0 && EstimateTextTokens(w.Stream) > limits.Tokens {
			t.Fatalf("window at %d costs %d tokens over %d", start, EstimateTextTokens(w.Stream), limits.Tokens)
		}
		joined.WriteString(strings.TrimPrefix(w.Stream, in.marker))
		out = append(out, w)
		start = w.End
	}
	return out
}

func TestFoldLimitsASCIIMatchesBytes(t *testing.T) {
	const marker = "{\"type\":\"evidence\",\"status\":\"partial\",\"reason\":\"gap\"}\n"
	words := strings.Fields("alpha beta gamma delta wscompact/fold.go#L42 0123456789abcdef0123456789abcdef01234567 tool_result \"quoted\" <tag> 123e4567-e89b-12d3-a456-426614174000")
	var texts []string
	for i := range 400 {
		var line strings.Builder
		for j := range 40 + i*37%900 {
			line.WriteString(words[(i+j)%len(words)])
			line.WriteByte(' ')
		}
		texts = append(texts, line.String())
	}
	texts = append(texts[:200], append([]string{strings.Repeat("oversized ascii record ", 40_000)}, texts[200:]...)...)
	in := newTestFoldInput(marker, texts...)
	for _, window := range []int{1_000_000, 200_000, 64_000} {
		limits := FoldLimits{Bytes: FoldBudget(window, 0), Tokens: FoldTokenBudget(window, 0)}
		got := foldWindows(t, in, limits)
		want := foldWindows(t, in, FoldLimits{Bytes: limits.Bytes})
		if !slices.Equal(got, want) {
			t.Fatalf("window %d: token-aware ASCII planning made %d windows, byte-only %d", window, len(got), len(want))
		}
		if window == 1_000_000 && len(want) < 2 {
			t.Fatalf("fixture should need several windows, got %d", len(want))
		}
	}
}

func TestFoldLimitsSplitDenseDeltas(t *testing.T) {
	const window = 1_000_000
	limits := FoldLimits{Bytes: FoldBudget(window, 0), Tokens: FoldTokenBudget(window, 0)}
	korean := strings.Repeat("세션 요약 문장과 결정 사항, ", 2000)
	b64 := func(i int) string { return denseFoldText(t, 280_000, uint64(i+1)) }
	for _, tc := range []struct {
		name    string
		texts   []string
		windows int
	}{
		{"korean 1.5 MB", slices.Repeat([]string{`{"body":"` + korean + `"}`}, 21), 3},
		{"three base64 records", []string{
			`{"type":"tool_result","body":"` + b64(0) + `"}`,
			`{"type":"tool_result","body":"` + strings.ReplaceAll(b64(1), "/", `\/`) + `"}`,
			`{"type":"tool_result","body":"` + b64(2) + `"}`,
		}, 2},
	} {
		in := newTestFoldInput("", tc.texts...)
		total := 0
		for _, text := range tc.texts {
			total += len(text) + 1
		}
		if total > limits.Bytes || total < 800_000 {
			t.Fatalf("%s: fixture has %d bytes", tc.name, total)
		}
		if w, ok := in.Next(0, limits.Bytes); !ok || w.Windows != 1 {
			t.Fatalf("%s: byte-only planning should keep one window", tc.name)
		}
		got := foldWindows(t, in, limits)
		if len(got) != tc.windows || got[0].Windows != tc.windows {
			t.Fatalf("%s: %d windows (projected %d), want %d", tc.name, len(got), got[0].Windows, tc.windows)
		}
		for _, w := range got {
			if strings.Contains(w.Stream, `"type":"preview"`) {
				t.Fatalf("%s: record under both preview caps was previewed", tc.name)
			}
		}
	}
}

func TestFoldDensePreviewTokenCap(t *testing.T) {
	const window = 1_000_000
	limits := FoldLimits{Bytes: FoldBudget(window, 0), Tokens: FoldTokenBudget(window, 0)}
	record := `{"type":"tool_result","body":"HEAD ` + denseFoldText(t, 600_000, 7) + ` TAIL"}`
	in := newTestFoldInput("", record)
	if len(record) > limits.Bytes*2/5 {
		t.Fatal("record must fit the byte preview cap")
	}
	w, ok := in.NextLimits(0, limits)
	if !ok || w.End != 1 {
		t.Fatalf("dense record window: end %d ok=%t", w.End, ok)
	}
	line := strings.TrimSuffix(w.Stream, "\n")
	var p struct {
		Type, Head, Tail string
		Omitted          int `json:"omitted_bytes"`
	}
	if err := json.Unmarshal([]byte(line), &p); err != nil || p.Type != "preview" ||
		!strings.HasPrefix(record, p.Head) || !strings.HasSuffix(record, p.Tail) || len(p.Head)+p.Omitted+len(p.Tail) != len(record) {
		t.Fatalf("dense record needs a two-sided preview: %v", err)
	}
	if got, cap := EstimateTextTokens(line), limits.Tokens*2/5; got > cap || got < cap*9/10 {
		t.Fatalf("preview costs %d tokens, want just under the %d-token cap", got, cap)
	}
	if plain, ok := in.Next(0, limits.Bytes); !ok || strings.Contains(plain.Stream, `"preview"`) {
		t.Fatal("byte-only planning should keep the record whole")
	}
}

// The incremental preview measurement must equal a scan of the rendered
// line, including escapes, invalid UTF-8 and reverse-grown dense tails.
func TestFoldPreviewFifthsMatchRenderedLine(t *testing.T) {
	escapes := "<>&\"\\\n\t\r\b\f\u0001\u2028\u2029한글漢字💡\xff" + `\/` + `\\/`
	dense := denseFoldText(t, 3000, 11)
	for i, text := range []string{
		strings.Repeat(escapes, 300),
		dense + strings.Repeat(escapes, 20) + dense,
		strings.ReplaceAll(dense, "/", `\/`) + "\n" + strings.ReplaceAll(dense, "/", `\\/`),
		strings.Repeat("한", 2000) + dense,
	} {
		r := newFoldRecord(text, foldJSON)
		for _, tokens := range []int{0, 400, 900, 2500} {
			in := &FoldInput{}
			c, _ := in.caps(FoldLimits{Bytes: 6000, Tokens: tokens})
			_, size, fifths, p := r.project(c)
			if size < 0 || p.OmittedBytes == 0 {
				t.Fatalf("text %d tokens %d: expected a preview", i, tokens)
			}
			var out strings.Builder
			p.write(&out)
			if out.Len() != size || textFifths(out.String()) != fifths || fifths > c.tokLimit {
				t.Fatalf("text %d tokens %d: measured %d bytes %d fifths, rendered %d bytes %d fifths (cap %d)",
					i, tokens, size, fifths, out.Len(), textFifths(out.String()), c.tokLimit)
			}
		}
	}
}
