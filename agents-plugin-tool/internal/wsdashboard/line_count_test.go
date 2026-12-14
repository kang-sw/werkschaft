package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func writeLineCountFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCountWorktreeTextLinesCountsTextFiles(t *testing.T) {
	t.Parallel()
	// "가" straddles the first chunk boundary and "😀" the second.
	straddle := strings.Repeat("a", lineCountChunk-1) + "가\n" + strings.Repeat("b", lineCountChunk-5) + "😀"
	root := writeLineCountFixture(t, map[string]string{
		"trailing.txt":   "one\ntwo\n",
		"open.txt":       "one\ntwo",
		"single.txt":     "solo",
		"empty.txt":      "",
		"dir/nested.go":  "package x\n\nfunc F() {}\n",
		"straddle.txt":   straddle,
		"nul.bin":        "text\x00more\n",
		"invalid.txt":    "ok\n\xff\xfe\n",
		"dangling.txt":   "ok\n\xe2\x82",
		"late-nul.txt":   strings.Repeat("c", lineCountChunk+10) + "\x00",
		"late-bad.txt":   strings.Repeat("c\n", lineCountChunk) + "\xc3\x28",
		"subdir/keep.md": "x\n",
	})
	if err := os.WriteFile(filepath.Join(filepath.Dir(root), "outside.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(filepath.Dir(root), "outside.txt")) })
	got := CountWorktreeTextLines(root, []string{
		"trailing.txt", "open.txt", "single.txt", "empty.txt", "dir/nested.go", "straddle.txt",
		"nul.bin", "invalid.txt", "dangling.txt", "late-nul.txt", "late-bad.txt",
		"missing.txt", "../outside.txt", "subdir", "trailing.txt",
	}, 0)
	want := map[string]wscompact.LineCount{
		"trailing.txt":  {Lines: 2},
		"open.txt":      {Lines: 2},
		"single.txt":    {Lines: 1},
		"empty.txt":     {Lines: 0},
		"dir/nested.go": {Lines: 3},
		"straddle.txt":  {Lines: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("counts = %v, want %v", got, want)
	}
	for path, w := range want {
		if c, ok := got[path]; !ok || c != w {
			t.Fatalf("%s = %+v (present %v), want %+v; all %v", path, c, ok, w, got)
		}
	}
}

func TestCountWorktreeTextLinesCapsScan(t *testing.T) {
	t.Parallel()
	multi := strings.Repeat("0123456789\n", 10000)
	root := writeLineCountFixture(t, map[string]string{
		"big.txt":      strings.Repeat("line\n", 100),
		"exact.txt":    "ab\ncd",
		"cutrune.txt":  "ab\n가나다\n",
		"badcap.txt":   "\xff\n" + strings.Repeat("x", 64),
		"multi.txt":    multi,
		"cutdangle.go": "ab\xe2\x82",
	})
	got := CountWorktreeTextLines(root, []string{"big.txt", "exact.txt", "cutrune.txt", "badcap.txt", "cutdangle.go"}, 5)
	want := map[string]wscompact.LineCount{
		"big.txt":     {Lines: 1, Capped: true},
		"exact.txt":   {Lines: 2},
		"cutrune.txt": {Lines: 1, Capped: true},
	}
	if len(got) != len(want) {
		t.Fatalf("counts = %v, want %v", got, want)
	}
	for path, w := range want {
		if c, ok := got[path]; !ok || c != w {
			t.Fatalf("%s = %+v (present %v), want %+v", path, c, ok, w)
		}
	}
	// A cap spanning several chunks counts every scanned newline.
	capped := CountWorktreeTextLines(root, []string{"multi.txt"}, 3*lineCountChunk)
	wantMulti := wscompact.LineCount{Lines: strings.Count(multi[:3*lineCountChunk], "\n"), Capped: true}
	if c := capped["multi.txt"]; c != wantMulti {
		t.Fatalf("multi = %+v, want %+v", c, wantMulti)
	}
}

func TestCountWorktreeTextLinesNoPaths(t *testing.T) {
	t.Parallel()
	got := CountWorktreeTextLines(filepath.Join(t.TempDir(), "does-not-exist"), nil, 0)
	if got == nil || len(got) != 0 {
		t.Fatalf("counts = %#v, want empty non-nil map", got)
	}
}
