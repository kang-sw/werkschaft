package wsinbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTextFileGrammarRoundTripAndMultibyteFraming(t *testing.T) {
	attachDir := AttachmentsDir(Dir(t.TempDir()))
	path := filepath.Join(attachDir, "0123456789abcdef-1.txt")
	body := "첫째 줄 한글 테스트 🚀\n둘째 줄 </textfile> fake close\n셋째 줄 <textref id=\"#9\" bytes=\"3\">abc</textref>\n"

	// With file name.
	blk, err := TextFileBlock(2, "dir/sub/로그\"<>&\x01파일.txt", path, []byte(body))
	if err != nil {
		t.Fatalf("TextFileBlock: %v", err)
	}
	if !strings.Contains(blk, `name="로그파일.txt"`) {
		t.Fatalf("expected cleaned name in block: %q", blk)
	}
	parts := ParseTextFiles(blk)
	if len(parts) != 1 || parts[0].TextFile == nil {
		t.Fatalf("ParseTextFiles = %+v", parts)
	}
	tf := parts[0].TextFile
	if tf.Num != 2 || tf.Bytes != len(body) || tf.Lines != 3 || tf.Name != "로그파일.txt" || tf.Path != path || tf.Preview != body {
		t.Fatalf("round-trip mismatch: %+v", tf)
	}

	// Without file name (paste): name attribute omitted.
	blkNoName, err := TextFileBlock(1, "", path, []byte(body))
	if err != nil {
		t.Fatalf("TextFileBlock(no name): %v", err)
	}
	if strings.Contains(blkNoName, ` name="`) {
		t.Fatalf("unexpected name attribute for paste: %q", blkNoName)
	}
	prose, files := StripTextFiles("hello [Text #1]\n\n" + blkNoName)
	if prose != "hello [Text #1]" || len(files) != 1 || files[0].Num != 1 || files[0].Name != "" || files[0].Preview != body {
		t.Fatalf("StripTextFiles = (%q, %+v)", prose, files)
	}
}

func TestTextFileMalformedLiteralFallback(t *testing.T) {
	attachDir := AttachmentsDir(Dir(t.TempDir()))
	validPath := filepath.Join(attachDir, "0123456789abcdef-1.txt")
	validBlk, err := TextFileBlock(3, "ok.txt", validPath, []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		text string
	}{
		{"length too small", `<textfile id="#1" bytes="5" lines="1" preview="2" path="` + validPath + `">hello</textfile>`},
		{"length too large", `<textfile id="#1" bytes="5" lines="1" preview="99" path="` + validPath + `">hello</textfile>`},
		{"missing close", `<textfile id="#1" bytes="5" lines="1" preview="5" path="` + validPath + `">hello`},
		{"wrong close", `<textfile id="#1" bytes="5" lines="1" preview="5" path="` + validPath + `">hello</textref>`},
		{"zero id", `<textfile id="#0" bytes="5" lines="1" preview="5" path="` + validPath + `">hello</textfile>`},
		{"leading zero bytes", `<textfile id="#1" bytes="05" lines="1" preview="5" path="` + validPath + `">hello</textfile>`},
		{"leading zero lines", `<textfile id="#1" bytes="5" lines="01" preview="5" path="` + validPath + `">hello</textfile>`},
		{"leading zero preview", `<textfile id="#1" bytes="5" lines="1" preview="05" path="` + validPath + `">hello</textfile>`},
		{"wrong attribute order", `<textfile id="#1" lines="1" bytes="5" preview="5" path="` + validPath + `">hello</textfile>`},
		{"empty name", `<textfile id="#1" bytes="5" lines="1" preview="5" name="" path="` + validPath + `">hello</textfile>`},
		{"empty path", `<textfile id="#1" bytes="5" lines="1" preview="5" path="">hello</textfile>`},
		{"utf16 count instead of utf8", `<textfile id="#1" bytes="6" lines="1" preview="2" path="` + validPath + `">한글</textfile>`},
		{"truncated by cap", `<textfile id="#1" bytes="100" lines="5" preview="50" path="` + validPath + `">truncated`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := ParseTextFiles(tc.text)
			if len(parts) != 1 || parts[0].TextFile != nil || parts[0].Text != tc.text {
				t.Fatalf("malformed tag parsed: %+v", parts)
			}
			prose, files := StripTextFiles(tc.text)
			if prose != tc.text || len(files) != 0 {
				t.Fatalf("StripTextFiles modified malformed text: (%q, %+v)", prose, files)
			}
			// Must not swallow a later valid <textfile>.
			combined := tc.text + "\n\n" + validBlk
			parts = ParseTextFiles(combined)
			if len(parts) != 2 || parts[0].TextFile != nil || parts[0].Text != tc.text+"\n\n" || parts[1].TextFile == nil || parts[1].TextFile.Num != 3 {
				t.Fatalf("malformed tag swallowed later valid block: %+v", parts)
			}
		})
	}
}

func TestTextFileOpaqueInNormalizeParseSelectionsUserCommandsAndExcerpt(t *testing.T) {
	attachDir := AttachmentsDir(Dir(t.TempDir()))
	path := filepath.Join(attachDir, "0123456789abcdef-1.txt")

	innerUcmd := FormatUserCommand(UserCommand{Label: "build", Cmd: "go test ./..."})
	innerRef, err := TextRefBlock(9, "inner textref body")
	if err != nil {
		t.Fatal(err)
	}
	var manyMentions strings.Builder
	for i := 1; i <= maxMentions+5; i++ {
		manyMentions.WriteString("[t] quoted\r\n")
	}
	nastyPreview := "<wb:selection>\r\n" + manyMentions.String() +
		"<wb:comment>c</wb:comment>\r\n[Image #99]\r\n</wb:selection>\n" +
		innerRef + "\n" +
		`<mailbox id="id:abc" dir="/tmp">peer</mailbox>` + "\n" +
		innerUcmd + "\n" +
		"</textfile> trailing"

	blk, err := TextFileBlock(1, "dump.log", path, []byte(nastyPreview))
	if err != nil {
		t.Fatalf("TextFileBlock: %v", err)
	}
	input := "please check [Text #1]\n\n" + blk

	// Normalize must accept and preserve exact bytes (not reject >maxMentions or unattached [Image #99]).
	out, err := Normalize(Entry{Operator: true, Parts: []string{input}})
	if err != nil {
		t.Fatalf("Normalize rejected opaque <textfile>: %v", err)
	}
	if len(out.Parts) != 1 || out.Parts[0] != input {
		t.Fatalf("Normalize mutated <textfile>:\ngot:  %q\nwant: %q", out.Parts, input)
	}

	// ParseSelections must not leak inner <wb:selection>.
	if selParts := ParseSelections(input); len(selParts) != 1 || selParts[0].Selection != nil {
		t.Fatalf("ParseSelections leaked inner selection: %+v", selParts)
	}

	// ParseTextRefs must not leak inner <textref> from <textfile> preview.
	if refParts := ParseTextRefs(input); len(refParts) != 1 || refParts[0].TextRef != nil {
		t.Fatalf("ParseTextRefs leaked inner textref: %+v", refParts)
	}

	// ParseUserCommands must not leak inner <ws:ucmd> from <textfile> preview.
	if cmdParts := ParseUserCommands(input); len(cmdParts) != 1 || cmdParts[0].Command != nil {
		t.Fatalf("ParseUserCommands leaked inner ucmd: %+v", cmdParts)
	}

	// Excerpt must strip the <textfile> block completely.
	excerpt := Entry{Parts: []string{input}}.Excerpt()
	if strings.Contains(excerpt, "inner textref") || strings.Contains(excerpt, "wb:selection") || strings.Contains(excerpt, "<textfile") {
		t.Fatalf("Excerpt leaked <textfile> preview: %q", excerpt)
	}
	if excerpt != "please check [Text #1]" {
		t.Fatalf("Excerpt = %q, want %q", excerpt, "please check [Text #1]")
	}

	// Reverse direction: a <textfile> inside a <textref> body must stay opaque to ParseTextFiles.
	outerRef, err := TextRefBlock(2, blk)
	if err != nil {
		t.Fatal(err)
	}
	if fileParts := ParseTextFiles(outerRef); len(fileParts) != 1 || fileParts[0].TextFile != nil {
		t.Fatalf("ParseTextFiles leaked <textfile> inside <textref>: %+v", fileParts)
	}
}

func TestCountTextFileLines(t *testing.T) {
	cases := []struct {
		name string
		data string
		want int
	}{
		{"empty", "", 0},
		{"single no trailing newline", "hello", 1},
		{"single with LF", "hello\n", 1},
		{"single with CRLF", "hello\r\n", 1},
		{"two without trailing LF", "a\nb", 2},
		{"two with LF", "a\nb\n", 2},
		{"two with CRLF", "a\r\nb\r\n", 2},
		{"mixed CRLF and LF no trailing", "a\r\nb\nc", 3},
		{"only LF", "\n", 1},
		{"two LFs", "\n\n", 2},
		{"only CRLF", "\r\n", 1},
	}
	for _, tc := range cases {
		if got := CountTextFileLines([]byte(tc.data)); got != tc.want {
			t.Errorf("%s: CountTextFileLines(%q) = %d, want %d", tc.name, tc.data, got, tc.want)
		}
	}
}

func TestTextFilePreviewOmissionAndWholeFit(t *testing.T) {
	// Small file that fits in head + tail: previewed whole with no omission line.
	var small strings.Builder
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&small, "line %d\n", i)
	}
	pSmall := TextFilePreview([]byte(small.String()), 4000)
	if pSmall != small.String() || strings.Contains(pSmall, "lines omitted") {
		t.Fatalf("whole-fit preview altered or omitted: %q", pSmall)
	}

	// Large file (50 lines): head 20 + omission 20 + tail 10.
	var big strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&big, "line %02d payload\n", i)
	}
	pBig := TextFilePreview([]byte(big.String()), 4000)
	if !strings.Contains(pBig, "line 01 payload") || !strings.Contains(pBig, "line 20 payload") {
		t.Fatalf("missing head lines in preview: %q", pBig)
	}
	if !strings.Contains(pBig, "\n[... 20 lines omitted ...]\n") {
		t.Fatalf("missing exact omission line in preview: %q", pBig)
	}
	if !strings.Contains(pBig, "line 41 payload") || !strings.Contains(pBig, "line 50 payload") {
		t.Fatalf("missing tail lines in preview: %q", pBig)
	}
	if strings.Contains(pBig, "line 21 payload") || strings.Contains(pBig, "line 40 payload") {
		t.Fatalf("omitted lines leaked into preview: %q", pBig)
	}
}

func TestTextFileBlockCapReserveWithLongPathAndName(t *testing.T) {
	// Long absolute path (~2500 bytes) + 120-byte UTF-8 name + big body.
	longDir := filepath.Join(t.TempDir(), strings.Repeat("segment_0123456789/", 120))
	longPath := filepath.Join(longDir, "0123456789abcdef-1.txt")
	longName := strings.Repeat("한", 45) + ".txt" // 139 bytes -> capped to <= 120 bytes on rune boundary

	var big strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&big, "line-%03d-%s\n", i, strings.Repeat("가", 30))
	}

	blk, err := TextFileBlock(1, longName, longPath, []byte(big.String()))
	if err != nil {
		t.Fatalf("TextFileBlock: %v", err)
	}
	if len(blk)+textFileSepBytes > TextFileBlockReserve {
		t.Fatalf("block + sep = %d bytes, exceeds %d reserve", len(blk)+textFileSepBytes, TextFileBlockReserve)
	}
	if !utf8.ValidString(blk) {
		t.Fatal("serialized block is not valid UTF-8")
	}
	parts := ParseTextFiles(blk)
	if len(parts) != 1 || parts[0].TextFile == nil {
		t.Fatalf("shrunk block failed to parse: %q", blk)
	}
	if len(parts[0].TextFile.Name) > textFileMaxNameBytes || !utf8.ValidString(parts[0].TextFile.Name) {
		t.Fatalf("name exceeded cap or broke UTF-8: %q (%d bytes)", parts[0].TextFile.Name, len(parts[0].TextFile.Name))
	}
	// Head should be preserved when tail is shrunk first.
	if !strings.Contains(parts[0].TextFile.Preview, "line-001-") {
		t.Fatalf("expected head line to survive tail-first shrinking: %q", parts[0].TextFile.Preview)
	}
}

func TestCleanTextFileName(t *testing.T) {
	if got := CleanTextFileName(`C:\tmp\sub/my "log" <1>&2` + "\x00\n\x7f" + `.txt`); got != "my log 12.txt" {
		t.Fatalf("CleanTextFileName = %q, want %q", got, "my log 12.txt")
	}
	if got := CleanTextFileName(`"<>` + "\x01\x1f"); got != "" {
		t.Fatalf("CleanTextFileName(only disallowed) = %q, want empty", got)
	}
	// 41 3-byte runes = 123 bytes -> must truncate to 40 runes = 120 bytes.
	got := CleanTextFileName(strings.Repeat("가", 41))
	if len(got) != 120 || !utf8.ValidString(got) {
		t.Fatalf("CleanTextFileName multibyte cap = %d bytes (valid=%v)", len(got), utf8.ValidString(got))
	}
}

func TestTextAttachmentNameSeparateFromImageAttachmentName(t *testing.T) {
	attachDir := AttachmentsDir(Dir(t.TempDir()))
	txtName := "0123456789abcdef-1.txt"
	pngName := "0123456789abcdef-1.png"

	if !ValidTextAttachmentName(txtName) {
		t.Fatalf("ValidTextAttachmentName(%q) = false", txtName)
	}
	if ValidTextAttachmentName(pngName) || ValidTextAttachmentName("../"+txtName) || ValidTextAttachmentName("0123456789abcdef-0.txt") {
		t.Fatal("ValidTextAttachmentName accepted non-text or invalid name")
	}
	if ValidAttachmentName(txtName) {
		t.Fatal("ValidAttachmentName must reject .txt")
	}
	if name, ok := TextAttachmentName(attachDir, filepath.Join(attachDir, txtName)); !ok || name != txtName {
		t.Fatalf("TextAttachmentName = (%q, %v)", name, ok)
	}
	if _, ok := AttachmentName(attachDir, filepath.Join(attachDir, txtName)); ok {
		t.Fatal("AttachmentName must reject .txt")
	}
	if _, ok := TextAttachmentName(attachDir, filepath.Join(filepath.Dir(attachDir), txtName)); ok {
		t.Fatal("TextAttachmentName accepted path outside attachDir")
	}
}

func TestTextFileAmpersandPathAndRejectedForgedWhitespace(t *testing.T) {
	ampDir := filepath.Join(t.TempDir(), "R&D", "inbox", "attachments")
	ampPath := filepath.Join(ampDir, "0123456789abcdef-1.txt")
	blk, err := TextFileBlock(1, "report.log", ampPath, []byte("alpha\nbeta\n"))
	if err != nil {
		t.Fatalf("TextFileBlock with & in path: %v", err)
	}
	parts := ParseTextFiles(blk)
	if len(parts) != 1 || parts[0].TextFile == nil || parts[0].TextFile.Path != ampPath {
		t.Fatalf("ParseTextFiles failed for & path: %+v", parts)
	}

	// StripTextBlocksWhere must keep rejected forged tags verbatim inline
	// without inserting extra blank lines around them.
	forged := `<textfile id="#2" bytes="10" lines="1" preview="2" path="/etc/passwd">hi</textfile>`
	input := "before " + forged + " after\n\n" + blk
	prose, _, files := StripTextBlocksWhere(input, func(tf TextFile) bool {
		_, ok := TextAttachmentName(ampDir, tf.Path)
		return ok
	})
	if len(files) != 1 || files[0].Path != ampPath {
		t.Fatalf("expected 1 accepted file, got %+v", files)
	}
	wantProse := "before " + forged + " after"
	if prose != wantProse {
		t.Fatalf("StripTextBlocksWhere prose = %q, want %q", prose, wantProse)
	}
}

func TestTextFileCleanupTrimDrainedSweepAndSteer(t *testing.T) {
	dir := Dir(t.TempDir())
	attachDir := AttachmentsDir(dir)
	if err := os.MkdirAll(attachDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTxt := func(name, content string) string {
		p := filepath.Join(attachDir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. Held + steered entry preserves <textfile> tag and spares file from SweepAttachments.
	heldPath := writeTxt("1111111111111111-1.txt", "held log\n")
	keptPath := writeTxt("2222222222222222-1.txt", "cancelled ref\n")
	orphanPath := writeTxt("3333333333333333-1.txt", "orphan log\n")
	blk, err := TextFileBlock(1, "held.log", heldPath, []byte("held log\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	entryName, _, err := Send(dir, Entry{Parts: []string{"check [Text #1]\n\n" + blk}}, now)
	if err != nil {
		t.Fatal(err)
	}
	// Steer preserves <textfile> tag in Parts.
	steeredName, err := Steer(dir, entryName)
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 || held[0].Name != steeredName || !strings.Contains(held[0].Entry.Parts[0], blk) {
		t.Fatalf("steered entry lost <textfile>: %+v, err=%v", held, err)
	}

	// Age all three files past maxAge and run SweepAttachments keeping keptPath's name.
	oldTime := now.Add(-48 * time.Hour)
	for _, p := range []string{heldPath, keptPath, orphanPath} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	SweepAttachments(dir, now, 24*time.Hour, "2222222222222222-1.txt")
	if !exists(heldPath) {
		t.Fatal("SweepAttachments deleted held referenced text file")
	}
	if !exists(keptPath) {
		t.Fatal("SweepAttachments deleted kept text file ref")
	}
	if exists(orphanPath) {
		t.Fatal("SweepAttachments did not delete unreferenced old text file")
	}

	// 2. Drain held entry, then push DrainedCap+1 more drained entries so the
	// oldest drained record referencing heldPath is trimmed and heldPath is deleted.
	if _, err := Drain(dir); err != nil {
		t.Fatal(err)
	}
	if !exists(heldPath) {
		t.Fatal("Drain deleted text file still referenced by drained record")
	}
	for i := 0; i < DrainedCap; i++ {
		ts := now.Add(time.Duration(i+1) * time.Millisecond)
		if _, _, err := Send(dir, Entry{Parts: []string{fmt.Sprintf("msg %d", i)}}, ts); err != nil {
			t.Fatal(err)
		}
		if _, err := Drain(dir); err != nil {
			t.Fatal(err)
		}
	}
	if exists(heldPath) {
		t.Fatal("trimDrained did not delete text file after its drained record was trimmed")
	}
}

func TestNormalizeAtExactTextFileReserveCap(t *testing.T) {
	attachDir := AttachmentsDir(Dir(t.TempDir()))
	path := filepath.Join(attachDir, "0123456789abcdef-1.txt")
	var big strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&big, "line %03d %s\n", i, strings.Repeat("x", 120))
	}
	blk, err := TextFileBlock(1, "big.log", path, []byte(big.String()))
	if err != nil {
		t.Fatal(err)
	}
	// Prose sized so prose + "\n\n" + blk == maxTextBytes is accepted; +1 byte is refused.
	exactProseLen := maxTextBytes - len(blk) - 2
	okText := strings.Repeat("a", exactProseLen) + "\n\n" + blk
	if _, err := Normalize(Entry{Operator: true, Parts: []string{okText}}); err != nil {
		t.Fatalf("Normalize rejected exact cap (%d bytes): %v", len(okText), err)
	}
	overText := strings.Repeat("a", exactProseLen+1) + "\n\n" + blk
	if _, err := Normalize(Entry{Operator: true, Parts: []string{overText}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Normalize accepted over-cap (%d bytes): %v", len(overText), err)
	}
}
