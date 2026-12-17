package wsinbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	binFixture     = `<file id="#7" bytes="3" name="도면.zip" path="/cache/dashboard/sessions/abc123/inbox/attachments/0123456789abcdef-1.bin"/>`
	binFixturePath = "/cache/dashboard/sessions/abc123/inbox/attachments/0123456789abcdef-1.bin"
)

func TestBinFileGrammar(t *testing.T) {
	want := BinFile{Num: 7, Bytes: 3, Name: "도면.zip", Path: binFixturePath}
	if got, n, ok := ParseBinFileAt(binFixture + "tail"); !ok || got != want || n != len(binFixture) {
		t.Fatalf("shared fixture parsed as %+v, consumed %d, ok=%v", got, n, ok)
	}
	// The parser accepts either platform's syntax. The serializer requires a
	// native absolute path, so supply the drive on Windows.
	path := filepath.VolumeName(t.TempDir()) + binFixturePath
	block, err := BinFileBlock(7, "folder/sub\\도<면>&\"\x01.zip", path, 3)
	if err != nil || block != strings.Replace(binFixture, binFixturePath, path, 1) {
		t.Fatalf("serialized %q, err=%v", block, err)
	}
	unnamed, err := BinFileBlock(9999, `dir/<&>"`, path, 0)
	if err != nil || unnamed != `<file id="#9999" bytes="0" path="`+path+`"/>` {
		t.Fatalf("unnamed empty file %q, err=%v", unnamed, err)
	}
	if f, n, ok := ParseBinFileAt(unnamed); !ok || n != len(unnamed) || f != (BinFile{Num: 9999, Path: path}) {
		t.Fatalf("empty file parsed as %+v, consumed %d, ok=%v", f, n, ok)
	}
	for _, bad := range []string{"", "relative.bin", path + "\xff", path + "\n", path + "\r", path + "\x00", path + `"`, path + "<", path + ">"} {
		if _, err := BinFileBlock(7, "", bad, 3); !errors.Is(err, ErrInvalid) {
			t.Errorf("path %q: %v", bad, err)
		}
	}
	for _, bad := range [][2]int{{0, 1}, {10000, 1}, {1, -1}} {
		if _, err := BinFileBlock(bad[0], "", path, bad[1]); !errors.Is(err, ErrInvalid) {
			t.Errorf("number/size %v: %v", bad, err)
		}
	}
}

func TestBinFileMalformedStaysLiteral(t *testing.T) {
	for _, change := range [][2]string{
		{"#7", "#"}, {"#7", "#0"}, {"#7", "#07"}, {"#7", "#10000"},
		{`bytes="3"`, `bytes="-1"`}, {`bytes="3"`, `bytes="03"`}, {`bytes="3"`, `bytes="9999999999999999999999999"`},
		{`id="#7" bytes="3"`, `bytes="3" id="#7"`}, {` name="도면.zip"`, ` name="a" name="b"`},
		{"도면.zip", ""}, {"도면.zip", "a/b"}, {"도면.zip", `a\b`}, {"도면.zip", "&"}, {"도면.zip", "\xff"}, {"도면.zip", strings.Repeat("도", 41)},
		{binFixturePath, ""}, {binFixturePath, "/bad\npath"}, {binFixturePath, "/bad\xff"}, {binFixturePath, "/bad<"},
		{`"/>`, `" extra="x"/>`}, {`"/>`, `">body</file>`}, {`"/>`, `"/`}, {` path="`, ` src="`},
	} {
		bad := strings.Replace(binFixture, change[0], change[1], 1)
		if _, n, ok := ParseBinFileAt(bad); ok || n != 0 {
			t.Errorf("consumed %d bytes of %q", n, bad)
		}
		prose, _, _, bins := StripAttachmentBlocksWhere(bad+"\n\n"+binFixture, nil, nil)
		if prose != bad || len(bins) != 1 || bins[0].Num != 7 {
			t.Errorf("lost literal or adjacent valid tag for %q: %q %+v", bad, prose, bins)
		}
	}
}

func TestBinFileReserve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "도면")
	base, err := BinFileBlock(1, "도면", path, 3)
	if err != nil {
		t.Fatal(err)
	}
	path += strings.Repeat("x", 4094-len(base))
	tag, err := BinFileBlock(1, "도면", path, 3)
	if err != nil || len(tag) != 4094 || len("\n\n"+tag) != TextFileBlockReserve {
		t.Fatalf("tag length=%d, err=%v", len(tag), err)
	}
	if f, n, ok := ParseBinFileAt(tag + "!"); !ok || n != 4094 || f.Path != path {
		t.Fatalf("boundary tag consumed %d, ok=%v", n, ok)
	}
	if _, err := BinFileBlock(1, "도면", path+"x", 3); !errors.Is(err, ErrInvalid) {
		t.Fatalf("4095-byte tag: %v", err)
	}
	over := strings.Replace(tag, path, path+"x", 1)
	if _, n, ok := ParseBinFileAt(over); ok || n != 0 {
		t.Error("parsed a 4095-byte tag")
	}
	text := strings.Repeat("p", (64<<10)-4096) + "\n\n" + tag
	if _, err := Normalize(Entry{Parts: []string{text}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Normalize(Entry{Parts: []string{"p" + text}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("64 KiB + 1: %v", err)
	}
}

func TestBinFileSessionNames(t *testing.T) {
	dir := AttachmentsDir(Dir(t.TempDir()))
	const name = "0123456789abcdef-1.bin"
	if got, ok := BinAttachmentName(dir, filepath.Join(dir, name)); !ok || got != name || ValidAttachmentName(name) || ValidTextAttachmentName(name) {
		t.Fatalf("binary name=%q ok=%v", got, ok)
	}
	for _, bad := range []string{"0123456789ABCDEF-1.bin", "0123456789abcde-1.bin", "0123456789abcdef-0.bin", "0123456789abcdef-01.bin", "0123456789abcdef-1.txt", name + ".png", "../" + name, `..\` + name} {
		if ValidBinaryAttachmentName(bad) {
			t.Errorf("accepted basename %q", bad)
		}
	}
	for _, bad := range []string{name, filepath.Join(filepath.Dir(dir), name), filepath.Join(dir, "sub", name), dir + filepath.FromSlash("/sub/../"+name), dir + filepath.FromSlash("/./"+name)} {
		if _, ok := BinAttachmentName(dir, bad); ok {
			t.Errorf("accepted path %q", bad)
		}
	}
}

func TestBinFileOpaqueBlocks(t *testing.T) {
	tag := strings.Replace(binFixture, "도면.zip", "[Image #9] [File #8]", 1)
	cmd := FormatUserCommand(UserCommand{Label: "test", Cmd: "go test"})
	group, err := SelectionBlock(Selection{Mentions: []Mention{{Topic: "topic", Text: "quoted"}}, Comment: "memo", Images: []int{9}})
	if err != nil {
		t.Fatal(err)
	}
	hidden := binFixture + "\n" + group + "\n" + cmd + "\n"
	ref, err := TextRefBlock(1, hidden)
	if err != nil {
		t.Fatal(err)
	}
	file, err := TextFileBlock(2, "", filepath.Join(t.TempDir(), "preview"), []byte(hidden))
	if err != nil {
		t.Fatal(err)
	}
	prose := "read [File #7]"
	input := strings.Join([]string{prose, ref, file, tag}, "\n\n")
	out, err := Normalize(Entry{Operator: true, Parts: []string{input}})
	if err != nil || !slices.Equal(out.Parts, []string{input}) {
		t.Fatalf("normalized parts=%q, err=%v", out.Parts, err)
	}
	if got := out.Excerpt(); got != prose {
		t.Fatalf("excerpt=%q", got)
	}
	got, refs, files, bins := StripAttachmentBlocksWhere(input, nil, nil)
	if got != prose || len(refs) != 1 || refs[0].Body != hidden || len(files) != 1 || files[0].Preview != hidden || len(bins) != 1 || bins[0].Name != "[Image #9] [File #8]" {
		t.Fatalf("prose=%q refs=%+v files=%+v bins=%+v", got, refs, files, bins)
	}
	if got, _, _, bins := StripAttachmentBlocksWhere(input, nil, func(BinFile) bool { return false }); got != prose+"\n\n"+tag || len(bins) != 0 {
		t.Fatalf("rejected tag=%q bins=%v", got, bins)
	}
	var opaque []string
	walkSelections(input, func(raw string, group bool, s *Selection) {
		if group && s == nil {
			opaque = append(opaque, raw)
		}
	})
	if !slices.Equal(opaque, []string{ref, file, tag}) {
		t.Fatalf("opaque groups=%q", opaque)
	}
	if parts := ParseSelections(input + "\n" + group); len(parts) != 2 || parts[0].Text != input+"\n" || parts[0].Selection != nil || parts[1].Selection == nil || parts[1].Text != group {
		t.Fatalf("selection boundary: %+v", parts)
	}
	if parts := ParseUserCommands(input + "\n" + cmd); len(parts) != 2 || parts[0].Text != input+"\n" || parts[0].Command != nil || parts[1].Command == nil || parts[1].Command.Cmd != "go test" {
		t.Fatalf("command boundary: %+v", parts)
	}
}

func TestBinFileSweepAndTrim(t *testing.T) {
	dir := Dir(t.TempDir())
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	write := func(name string, age time.Duration) string {
		t.Helper()
		path := attach(t, dir, name)
		stamp := now.Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const old = 25 * time.Hour
	first := write("0123456789abcdef-1.bin", old)
	shared := write("0123456789abcdef-2.bin", old)
	orphan := write("0123456789abcdef-3.bin", old)
	kept := write("0123456789abcdef-4.bin", old)
	edge := write("0123456789abcdef-5.bin", 24*time.Hour)
	unknown := write("unknown.bin", old)
	tag := func(n int, path string) string {
		t.Helper()
		b, err := BinFileBlock(n, "", path, 3)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// A copied tag inside a preview and an out-of-directory path do not pin a blob.
	ref, err := TextRefBlock(1, tag(3, orphan))
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{"see [File #1] [File #2]\n\n" + tag(1, first), tag(2, shared) + "\n\n" + ref + "\n\n" + tag(3, filepath.Join(dir, filepath.Base(orphan)))}
	name, _, err := Send(dir, Entry{Parts: parts}, now)
	if err != nil {
		t.Fatal(err)
	}
	steered, err := Steer(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	held, err := Held(dir)
	if err != nil || len(held) != 1 || held[0].Name != steered || !held[0].Entry.Steer || !slices.Equal(held[0].Entry.Parts, parts) {
		t.Fatalf("steered=%+v, err=%v", held, err)
	}
	SweepAttachments(dir, now, 24*time.Hour, filepath.Base(kept))
	if !exists(first) || !exists(shared) || exists(orphan) || !exists(kept) || !exists(edge) || !exists(unknown) {
		t.Fatal("sweep failed held, age, keep or basename checks")
	}
	claimed, err := ClaimInputs(dir, held)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v (%d records)", err, len(claimed))
	}
	SweepAttachments(dir, now, 24*time.Hour, filepath.Base(kept))
	if !exists(first) || !exists(shared) {
		t.Fatal("sweep deleted an in-flight claim's attachments")
	}
	if err := AcknowledgeClaims(dir, []string{steered}); err != nil {
		t.Fatal(err)
	}
	SweepAttachments(dir, now.Add(time.Hour), 24*time.Hour)
	if !exists(first) || !exists(shared) || exists(edge) || exists(kept) {
		t.Fatal("sweep failed drained or expiry checks")
	}
	for i := 1; i <= DrainedCap; i++ {
		body := "message"
		if i == 1 {
			body = "[File #1]\n\n" + tag(1, shared)
		}
		if _, _, err := Send(dir, Entry{Parts: []string{body}}, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := Drain(dir); err != nil {
			t.Fatal(err)
		}
		if i < DrainedCap && !exists(first) {
			t.Fatalf("premature trim after %d newer records", i)
		}
	}
	if exists(first) || !exists(shared) {
		t.Fatal("trim must delete only the last reference")
	}
}
