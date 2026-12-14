package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFSReadersKeepOversizedLinesAndResetBetweenFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	long := strings.Repeat("é", 70<<10) + " needle"
	content := long + "\r\nnext needle"
	mustWrite(t, root, "long.txt", content)
	path := filepath.Join(root, "long.txt")

	// Stop after the first long line, then reopen with a different offset.
	text, err := fsRead(fsLimits{}, nil, path, 0, 1)
	if err != nil || !strings.HasPrefix(text, "1\t"+fsCutLine(long)+"\n") || !strings.Contains(text, "more lines") {
		t.Fatalf("long text read: %q, %v", text, err)
	}
	text, err = fsRead(fsLimits{}, nil, path, 1, 1)
	if err != nil || text != "2\tnext needle\n" {
		t.Fatalf("read after early return: %q, %v", text, err)
	}

	text, err = fsReadJSON(fsLimits{}, nil, path, 0, 0, 0, 262144)
	if err != nil {
		t.Fatal(err)
	}
	var result fsReadJSONResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	if result.Content != content || result.TotalLines != 2 || result.Truncated || result.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(content))) {
		t.Fatalf("long JSON read: bytes=%d, lines=%d, truncated=%v, hash=%s", len(result.Content), result.TotalLines, result.Truncated, result.SHA256)
	}

	text, err = fsGrep(root, path, "needle", "")
	want := "long.txt:1:" + fsCutLine(long) + "\nlong.txt:2:next needle\n"
	if err != nil || text != want {
		t.Fatalf("long text grep: %q, %v", text, err)
	}
	text, err = fsGrepWithOptions(root, path, "needle", "", fsGrepOptions{mode: "count", jsonFormat: true})
	if err != nil {
		t.Fatal(err)
	}
	grep := decodeGrep(t, text)
	if grep.Files == nil || len(*grep.Files) != 1 || (*grep.Files)[0].Count == nil || *(*grep.Files)[0].Count != 2 {
		t.Fatalf("long count grep: %s", text)
	}

	// Binary sniffing and files mode both return with unread buffered bytes.
	// A later file must see only its own source, even when buffers are reused.
	mustWrite(t, root, "scan/a.bin", "\x00needle\nunread needle\n")
	mustWrite(t, root, "scan/b.txt", "needle\nunread needle\n")
	mustWrite(t, root, "scan/c.txt", "clean\n")
	scan := filepath.Join(root, "scan")
	text, err = fsGrepWithOptions(root, scan, "needle", "", fsGrepOptions{mode: "files", jsonFormat: true})
	if err != nil {
		t.Fatal(err)
	}
	grep = decodeGrep(t, text)
	if grep.Files == nil || len(*grep.Files) != 1 || (*grep.Files)[0].Path != "scan/b.txt" {
		t.Fatalf("grep after buffered early returns: %s", text)
	}
	text, err = fsGrep(root, scan, "needle", "")
	if err != nil || !strings.HasPrefix(text, "scan/b.txt:1:needle\nscan/b.txt:2:unread needle\n") || strings.Contains(text, "scan/c.txt:") {
		t.Fatalf("text grep after binary skip: %q, %v", text, err)
	}
}
