package wsgit

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateDiffOutputAtOrUnderLimitUnchanged(t *testing.T) {
	for _, size := range []int{0, 1, DiffOutputByteLimit - 1, DiffOutputByteLimit} {
		output := strings.Repeat("x", size)
		got, truncated, total := TruncateDiffOutput(output)
		if got != output || truncated || total != 0 {
			t.Errorf("size %d: changed=%v truncated=%v total=%d; want unchanged, false, 0", size, got != output, truncated, total)
		}
	}
}

func TestTruncateDiffOutputClipsWithNotice(t *testing.T) {
	output := strings.Repeat("payload line with \"quotes\" and \\ backslashes\n", 3000)
	got, truncated, total := TruncateDiffOutput(output)
	if !truncated {
		t.Fatal("large output was not truncated")
	}
	if total != len(output) {
		t.Fatalf("total = %d, want the original %d", total, len(output))
	}
	if len(got) > DiffOutputByteLimit {
		t.Fatalf("clipped length %d exceeds the %d byte limit", len(got), DiffOutputByteLimit)
	}
	if !strings.Contains(got, "... [truncated: showing ") || !strings.Contains(got, fmt.Sprintf("of %d bytes", total)) {
		t.Fatalf("notice missing from clipped output:\n%s", got[max(0, len(got)-160):])
	}
	marker := strings.Index(got, "\n... [truncated: showing ")
	if marker < 0 {
		t.Fatalf("clipped output does not end with the notice:\n%s", got[max(0, len(got)-160):])
	}
	shown := got[:marker]
	if !strings.HasPrefix(output, shown) {
		t.Fatal("clipped content is not a prefix of the original output")
	}
	if len(shown) < DiffOutputByteLimit-256 {
		t.Fatalf("clip kept only %d of the allowed %d bytes", len(shown), DiffOutputByteLimit)
	}
	if !utf8.ValidString(got) {
		t.Fatal("clipped output is not valid UTF-8")
	}
}

func TestTruncateDiffOutputMultibyteRunesStayValid(t *testing.T) {
	output := strings.Repeat("한글 diff 라인 with quotes \"and\" backslashes \\\n", 2000)
	got, truncated, _ := TruncateDiffOutput(output)
	if !truncated {
		t.Fatal("large multibyte output was not truncated")
	}
	if len(got) > DiffOutputByteLimit {
		t.Fatalf("clipped length %d exceeds the %d byte limit", len(got), DiffOutputByteLimit)
	}
	if !utf8.ValidString(got) {
		t.Fatal("clip split a UTF-8 rune")
	}
}

func TestClipDiffBoundary(t *testing.T) {
	// A budget landing mid-rune rewinds to the rune start.
	if cut := clipDiffBoundary("aaaaébbbb", 5); cut != 4 {
		t.Errorf("mid-rune cut = %d, want 4", cut)
	}
	// A line break within the final 128 bytes wins over the raw budget.
	near := strings.Repeat("x", 100) + "\n" + strings.Repeat("y", 400)
	if cut := clipDiffBoundary(near, 105); cut != 101 {
		t.Errorf("near-newline cut = %d, want 101", cut)
	}
	// A line break farther than 128 bytes back does not; the cut stays at
	// the budget (on a rune boundary).
	far := strings.Repeat("x", 100) + "\n" + strings.Repeat("y", 400)
	if cut := clipDiffBoundary(far, 350); cut != 350 {
		t.Errorf("far-newline cut = %d, want 350", cut)
	}
	if cut := clipDiffBoundary("abc", 99); cut != 3 {
		t.Errorf("budget past the end = %d, want 3", cut)
	}
	if cut := clipDiffBoundary("abc", 0); cut != 0 {
		t.Errorf("zero budget = %d, want 0", cut)
	}
}

func TestTruncateDiffResultDenseEscapesStayUnderJSONLimit(t *testing.T) {
	// Control bytes encode as \u00XX (6 bytes each) and quotes/backslashes
	// double, so a dense-escape diff must shrink below the raw cap until the
	// whole encoded result fits the JSON ceiling.
	output := strings.Repeat("\"\\\n\x01\x02\x03 end\n", 4000)
	result := DiffResult{Mode: "full", Paths: []string{"dense.txt"}, Output: output}
	got := TruncateDiffResult(result)
	if !got.Truncated || got.OutputBytes != len(output) {
		t.Fatalf("truncated=%v output_bytes=%d; want true, %d", got.Truncated, got.OutputBytes, len(output))
	}
	if size := encodedDiffSize(got); size > DiffJSONByteLimit {
		t.Errorf("encoded size %d exceeds the %d byte JSON ceiling", size, DiffJSONByteLimit)
	}
	if !utf8.ValidString(got.Output) {
		t.Fatal("clipped output is not valid UTF-8")
	}
	if !strings.Contains(got.Output, "... [truncated: showing ") {
		t.Error("output lacks the truncation notice")
	}
}

func TestTruncateDiffResultNormalDiffKeepsRawCap(t *testing.T) {
	// A large low-escape diff keeps the full raw cap: its encoding fits the
	// JSON ceiling without shrinking further.
	output := strings.Repeat("plain diff line without escapes\n", 3000)
	got := TruncateDiffResult(DiffResult{Mode: "full", Output: output})
	if !got.Truncated || got.OutputBytes != len(output) {
		t.Fatalf("truncated=%v output_bytes=%d; want true, %d", got.Truncated, got.OutputBytes, len(output))
	}
	if len(got.Output) < DiffOutputByteLimit-256 {
		t.Errorf("normal diff over-shrunk to %d raw bytes, want ~%d", len(got.Output), DiffOutputByteLimit)
	}
	if size := encodedDiffSize(got); size > DiffJSONByteLimit {
		t.Errorf("encoded size %d exceeds the %d byte JSON ceiling", size, DiffJSONByteLimit)
	}
}

func TestTruncateDiffResultSmallDenseShrinksAndPassthrough(t *testing.T) {
	// Under the raw cap but dense with control bytes: the raw cap alone
	// cannot save the encoded response.
	dense := strings.Repeat("\x01", 8000)
	got := TruncateDiffResult(DiffResult{Mode: "full", Output: dense})
	if !got.Truncated || got.OutputBytes != len(dense) {
		t.Fatalf("truncated=%v output_bytes=%d; want true, %d", got.Truncated, got.OutputBytes, len(dense))
	}
	if len(got.Output) >= len(dense) {
		t.Errorf("output shrank from %d to %d; want a smaller clip", len(dense), len(got.Output))
	}
	if size := encodedDiffSize(got); size > DiffJSONByteLimit {
		t.Errorf("encoded size %d exceeds the %d byte JSON ceiling", size, DiffJSONByteLimit)
	}
	// A result within both bounds passes through untouched.
	small := TruncateDiffResult(DiffResult{Mode: "full", Output: "hello\n"})
	if small.Truncated || small.OutputBytes != 0 || small.Output != "hello\n" {
		t.Errorf("small result changed: %+v", small)
	}
}
