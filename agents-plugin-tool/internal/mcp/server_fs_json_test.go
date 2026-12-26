package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdo"
)

func readFSJSON(t *testing.T, fx *fsFixture, args map[string]any) fsReadJSONResult {
	t.Helper()
	args["format"] = "json"
	text, failed := fx.call("fs.read", args)
	if failed {
		t.Fatalf("fs.read JSON failed: %s", text)
	}
	var result fsReadJSONResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("fs.read JSON: %v: %s", err, text)
	}
	return result
}

func TestFSReadJSONLosslessContinuation(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	for _, tc := range []struct {
		name, content string
		budget        int
		first         string
		firstResume   *int
		totalLines    int
	}{
		{"CRLF", "aa\r\nbbb\r\n\r\nlast", 8, "aa\r\n", nil, 4},
		// Byte 6 is inside 界, so a 6-byte budget must split at byte 4.
		{"split rune", "aaaa界bcdefgh\r\nnext\n", 6, "aaaa", intPointer(4), 2},
		{"trailing newline", "a\nb\n", 2, "a\n", nil, 2},
		{"empty", "", 8, "", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mustWrite(t, fx.root, "chunk.txt", tc.content)
			resolvedPath, err := filepath.EvalSymlinks(filepath.Join(fx.root, "chunk.txt"))
			if err != nil {
				t.Fatal(err)
			}
			offset, byteOffset := 0, 0
			var assembled strings.Builder
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.content)))
			for page := 0; ; page++ {
				if page > len(tc.content)+1 {
					t.Fatal("continuation did not advance")
				}
				r := readFSJSON(t, fx, map[string]any{"path": "chunk.txt", "offset": offset, "byte_offset": byteOffset, "max_bytes": tc.budget})
				if r.Path != resolvedPath || r.Offset != offset || r.ByteOffset != byteOffset || r.TotalLines != tc.totalLines || r.SHA256 != hash {
					t.Fatalf("metadata: %+v", r)
				}
				if !utf8.ValidString(r.Content) || len(r.Content) > tc.budget {
					t.Fatalf("chunk exceeds byte budget or corrupts UTF-8: %q", r.Content)
				}
				wantTouched := strings.Count(r.Content, "\n")
				if len(r.Content) > 0 && !strings.HasSuffix(r.Content, "\n") {
					wantTouched++
				}
				if r.LinesReturned != wantTouched {
					t.Fatalf("lines touched: %+v", r)
				}
				if page == 0 && (r.Content != tc.first || !reflect.DeepEqual(r.NextByteOffset, tc.firstResume)) {
					t.Fatalf("first split: %+v", r)
				}
				assembled.WriteString(r.Content)
				if !r.Truncated {
					if r.NextOffset != nil || r.NextByteOffset != nil {
						t.Fatalf("completed chunk has continuation: %+v", r)
					}
					break
				}
				if r.NextOffset == nil || r.Content == "" {
					t.Fatalf("missing progress: %+v", r)
				}
				offset, byteOffset = *r.NextOffset, 0
				if r.NextByteOffset != nil {
					if offset != r.Offset {
						t.Fatalf("intra-line cursor changed line: %+v", r)
					}
					byteOffset = *r.NextByteOffset
				}
			}
			if assembled.String() != tc.content {
				t.Fatalf("lossy reassembly: %q, want %q", assembled.String(), tc.content)
			}
		})
	}
}

func intPointer(value int) *int { return &value }

func TestFSReadJSONLimitsAndBounds(t *testing.T) {
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "many.txt", strings.Repeat("x\r\n", 2101))
	r := readFSJSON(t, fx, map[string]any{"path": "many.txt", "limit": 2001})
	if r.LinesReturned != 2001 || r.Content != strings.Repeat("x\r\n", 2001) || r.NextOffset == nil || *r.NextOffset != 2001 || r.NextByteOffset != nil {
		t.Fatalf("JSON line limit: %+v", r)
	}
	r = readFSJSON(t, fx, map[string]any{"path": "many.txt"})
	if r.LinesReturned != 2101 || r.Truncated {
		t.Fatalf("JSON default line limit: %+v", r)
	}
	r = readFSJSON(t, fx, map[string]any{"path": "many.txt", "offset": 9999})
	if r.Content != "" || r.LinesReturned != 0 || r.Truncated || r.TotalLines != 2101 || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Repeat("x\r\n", 2101)))) {
		t.Fatalf("past EOF: %+v", r)
	}
	mustWrite(t, fx.root, "large.txt", strings.Repeat("x", 300000))
	for _, tc := range []struct{ requested, want int }{{0, 1}, {-5, 1}, {999999, 262144}} {
		r := readFSJSON(t, fx, map[string]any{"path": "large.txt", "max_bytes": tc.requested})
		if len(r.Content) != tc.want || r.NextByteOffset == nil || *r.NextByteOffset != tc.want {
			t.Fatalf("clamped budget %d: %d bytes, cursor %v", tc.requested, len(r.Content), r.NextByteOffset)
		}
	}
	r = readFSJSON(t, fx, map[string]any{"path": "large.txt"})
	if len(r.Content) != 65536 {
		t.Fatalf("default budget = %d", len(r.Content))
	}
	// Resume across the reader's 64 KiB buffer boundary.
	r = readFSJSON(t, fx, map[string]any{"path": "large.txt", "byte_offset": 70000, "max_bytes": 10})
	if r.ByteOffset != 70000 || len(r.Content) != 10 || r.NextByteOffset == nil || *r.NextByteOffset != 70010 {
		t.Fatalf("large intra-line cursor: %+v", r)
	}
	t.Run("scan cap", func(t *testing.T) {
		setCap(t, &fsReadScanBytes, 12)
		mustWrite(t, fx.root, "at-cap.txt", strings.Repeat("x", 12))
		r := readFSJSON(t, fx, map[string]any{"path": "at-cap.txt"})
		if len(r.Content) != 12 || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Repeat("x", 12)))) {
			t.Fatalf("exact scan cap: %+v", r)
		}
		text, failed := fx.call("fs.read", map[string]any{"path": "large.txt", "format": "json"})
		if !failed || !strings.Contains(text, "scan cap") {
			t.Fatalf("over scan cap: %v %q", failed, text)
		}
	})
}

func TestFSReadJSONRefusalsAndTextParity(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "a界\r\nb\n")
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"offset": -1}, "offset must not"},
		{map[string]any{"byte_offset": -1}, "byte_offset must not"},
		{map[string]any{"byte_offset": 2}, "UTF-8 rune boundary"},
		{map[string]any{"byte_offset": 6}, "outside the requested line"},
		{map[string]any{"offset": 1, "byte_offset": 2}, "outside the requested line"},
		{map[string]any{"offset": 2, "byte_offset": 1}, "0 at EOF"},
		{map[string]any{"byte_offset": 1, "max_bytes": 1}, "too small"},
	} {
		tc.args["path"], tc.args["format"] = "a.txt", "json"
		text, failed := fx.call("fs.read", tc.args)
		if !failed || !strings.Contains(text, tc.want) {
			t.Fatalf("refusal %v: %v %q", tc.args, failed, text)
		}
	}
	for _, content := range []string{"bad\xff\n", "binary\x00\n"} {
		mustWrite(t, fx.root, "bad.txt", content)
		text, failed := fx.call("fs.read", map[string]any{"path": "bad.txt", "format": "json"})
		if !failed || !(strings.Contains(text, "UTF-8") || strings.Contains(text, "binary file")) {
			t.Fatalf("non-text JSON: %v %q", failed, text)
		}
	}
	for _, format := range []string{"", "text"} {
		for _, param := range []string{"max_bytes", "byte_offset"} {
			args := map[string]any{"path": "a.txt", param: 0}
			if format != "" {
				args["format"] = format
			}
			text, failed := fx.call("fs.read", args)
			if !failed || !strings.Contains(text, "byte_offset and max_bytes require format: \"json\"") {
				t.Fatalf("text-only refusal: %v %q", failed, text)
			}
		}
	}
	defaultText, failed := fx.call("fs.read", map[string]any{"path": "a.txt"})
	explicitText, explicitFailed := fx.call("fs.read", map[string]any{"path": "a.txt", "format": "text"})
	if failed || explicitFailed || defaultText != "1\ta界\n2\tb\n" || explicitText != defaultText {
		t.Fatalf("legacy text changed: %v %v %q %q", failed, explicitFailed, defaultText, explicitText)
	}
	for _, tool := range []string{"fs.read", "fs.list"} {
		if shouldAutoInjectJSONFormat(tool) {
			t.Fatalf("%s must remain a string-returning tool", tool)
		}
	}
	// JSON is parsed for code mode only when explicitly requested.
	args := map[string]any{"session_key": fx.key, "path": "a.txt", "format": "json"}
	got := fx.s.invokeDoTool(context.Background(), json.RawMessage("1"), nil, fx.key, 1, "fs.read", args, wsdo.CallRequest{Step: 1, PauseTimer: func() {}, ResumeTimer: func() {}}, nil)
	object, ok := got.Value.(map[string]any)
	if got.Err != nil || !ok || object["content"] != "a界\r\nb\n" {
		t.Fatalf("code mode JSON: %+v", got)
	}
}

func TestDoFSReadDefaultBudgetKeepsJSONMetadata(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	// A quote-heavy template line is deliberately larger than the ws/do-safe
	// budget. Its repeated HTML attributes exercise JSON escaping without
	// making the test depend on a generated dashboard asset path.
	line := strings.Repeat(`<div class="card" data-kind="template" data-value="quoted">`, 1200)
	content := line + "\n" + strings.Repeat("<span class=\"row\">template\n</span>\n", 2000)
	mustWrite(t, fx.root, "template.html", content)
	wantHash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))

	// Omitted max_bytes inside ws/do reads the whole file losslessly (under
	// the 4 MiB ceiling); the script inspects it, since the outer return
	// stays capped.
	resp := runDo(t, fx.s, fx.key, `const r = ws.fs.read({path:"template.html",format:"json"});
return {len: r.content.length, tail: r.content.slice(-24), truncated: r.truncated, next: r.next_offset === undefined && r.next_byte_offset === undefined, lines: r.total_lines, returned: r.lines_returned, sha: r.sha256};`)
	result, ok := doValue(t, resp).(map[string]any)
	if !ok {
		t.Fatalf("omitted max_bytes result = %T", doValue(t, resp))
	}
	if result["truncated"] != false || result["next"] != true {
		t.Fatalf("omitted max_bytes result is truncated: %+v", result)
	}
	// The content is ASCII, so JS string length equals the byte length.
	if result["len"] != float64(len(content)) || result["tail"] != content[len(content)-24:] {
		t.Fatalf("omitted max_bytes content = %+v, want length %d", result, len(content))
	}
	if result["lines"] != float64(4001) || result["returned"] != float64(4001) {
		t.Fatalf("line metadata = %+v, want 4001 lines", result)
	}
	if result["sha"] != wantHash {
		t.Fatalf("sha256 = %v, want %s", result["sha"], wantHash)
	}
	resp = runDo(t, fx.s, fx.key, `return typeof ws.fs.read({path:"template.html"});`)
	if got := doValue(t, resp); got != "string" {
		t.Fatalf("text fs.read return type = %v, want string", got)
	}

	// An explicit 64 KiB budget remains available to scripts that consume the
	// object internally and return only a small derived value.
	resp = runDo(t, fx.s, fx.key, `const result = ws.fs.read({path:"template.html",format:"json",max_bytes:65536});
return [result.content.length, result.truncated, result.next_byte_offset];`)
	got, ok := doValue(t, resp).([]any)
	if !ok || len(got) != 3 || got[0] != float64(65536) || got[1] != true || got[2] != float64(65536) {
		t.Fatalf("explicit max_bytes result = %v", got)
	}

	// A non-positive budget is treated like an omitted budget inside ws/do.
	resp = runDo(t, fx.s, fx.key, `const result = ws.fs.read({path:"template.html",format:"json",max_bytes:0});
return [result.content.length, result.truncated];`)
	if got, ok := doValue(t, resp).([]any); !ok || len(got) != 2 || got[0] != float64(len(content)) || got[1] != false {
		t.Fatalf("zero max_bytes result = %v, want [%d false]", got, len(content))
	}

	// Direct MCP retains the established 64 KiB default.
	text, failed := fx.call("fs.read", map[string]any{"path": "template.html", "format": "json"})
	if failed {
		t.Fatalf("direct fs.read failed: %s", text)
	}
	var direct fsReadJSONResult
	if err := json.Unmarshal([]byte(text), &direct); err != nil {
		t.Fatalf("direct fs.read returned invalid JSON: %v", err)
	}
	if len(direct.Content) != 65536 || !direct.Truncated || direct.NextByteOffset == nil || *direct.NextByteOffset != 65536 || direct.SHA256 != wantHash {
		t.Fatalf("direct default changed: %+v", direct)
	}
}

func TestFSListJSONShapeGlobAndBounds(t *testing.T) {
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "docs/b.md", "bb")
	mustWrite(t, fx.root, "docs/a.md", "")
	mustWrite(t, fx.root, "docs/sub/a.txt", "inside")
	if err := os.Symlink("sub", filepath.Join(fx.root, "docs", "link")); err != nil {
		t.Logf("symlink unavailable: %v", err)
	} else {
		info, err := os.Lstat(filepath.Join(fx.root, "docs", "link"))
		if err != nil {
			t.Fatal(err)
		}
		text, failed := fx.call("fs.list", map[string]any{"path": "docs", "glob": "link", "format": "json"})
		// Lstat reports zero link size on Windows and target length on Unix.
		wantMetadata := fmt.Sprintf(`"is_dir":false,"is_symlink":true,"size":%d,"mtime":%q`, info.Size(), info.ModTime().UTC().Format(time.RFC3339))
		if failed || !strings.Contains(text, wantMetadata) {
			t.Fatalf("symlink Lstat metadata: %v %s", failed, text)
		}
	}
	text, failed := fx.call("fs.list", map[string]any{"path": "docs", "glob": "*.md", "format": "json"})
	resolvedPath, err := filepath.EvalSymlinks(filepath.Join(fx.root, "docs"))
	if err != nil {
		t.Fatal(err)
	}
	pathJSON, _ := json.Marshal(resolvedPath)
	aInfo, err := os.Lstat(filepath.Join(fx.root, "docs", "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	bInfo, err := os.Lstat(filepath.Join(fx.root, "docs", "b.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(
		`{"path":%s,"entries":[{"name":"a.md","is_dir":false,"is_symlink":false,"size":0,"mtime":%q},{"name":"b.md","is_dir":false,"is_symlink":false,"size":2,"mtime":%q}],"truncated":false}`,
		pathJSON,
		aInfo.ModTime().UTC().Format(time.RFC3339),
		bInfo.ModTime().UTC().Format(time.RFC3339),
	)
	if failed || text != want {
		t.Fatalf("glob listing: %v %s, want %s", failed, text, want)
	}
	text, failed = fx.call("fs.list", map[string]any{"path": "docs", "glob": "sub", "format": "json"})
	if failed || !strings.Contains(text, `"entries":[{"name":"sub","is_dir":true,"is_symlink":false}]`) {
		t.Fatalf("directory metadata: %v %s", failed, text)
	}
	text, failed = fx.call("fs.list", map[string]any{"path": "docs", "glob": "*.none", "format": "json"})
	if failed || !strings.Contains(text, `"entries":[],"truncated":false`) {
		t.Fatalf("empty listing: %v %s", failed, text)
	}
	for i := range 510 {
		mustWrite(t, fx.root, fmt.Sprintf("many/%04d-long-file-name.txt", i), "")
	}
	text, failed = fx.call("fs.list", map[string]any{"path": "many", "format": "json"})
	var list struct {
		Entries   []json.RawMessage `json:"entries"`
		Truncated bool              `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(text), &list); err != nil || failed || len(list.Entries) != 510 || list.Truncated || len(text) <= fsResultBudget {
		t.Fatalf("JSON uses scan cap, not text cap: %v %v, %d entries", failed, err, len(list.Entries))
	}
	setCap(t, &fsListScanEntries, 2)
	text, failed = fx.call("fs.list", map[string]any{"path": "many", "format": "json"})
	if err := json.Unmarshal([]byte(text), &list); err != nil || failed || len(list.Entries) != 2 || !list.Truncated {
		t.Fatalf("JSON scan cap: %v %v %s", failed, err, text)
	}
}

func TestFSGrepDirectTextLimit(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a", strings.Repeat("x\n", 101))
	args := map[string]any{"path": "a", "pattern": "x", "format": "text"}
	text, failed := fx.call("fs.grep", args)
	if failed || !strings.Contains(text, "[truncated: continue with offset=100]") || strings.Contains(text, "a:101:x") {
		t.Fatalf("default page: %s", text)
	}
	args["limit"] = 101
	text, failed = fx.call("fs.grep", args)
	if failed || !strings.Contains(text, "a:101:x") || strings.Contains(text, "truncated") || len(text) > 4096 {
		t.Fatalf("explicit limit: %s", text)
	}
	meta, ok := ToolCatalogMetadata("fs.grep")
	if !ok {
		t.Fatal("missing fs.grep metadata")
	}
	for _, desc := range []string{meta.WireDesc, meta.DocDescription} {
		for _, want := range []string{"defaults to 100 matches", "max 1000", "4 KiB"} {
			if !strings.Contains(desc, want) {
				t.Errorf("fs.grep description missing %q: %s", want, desc)
			}
		}
	}
}

func TestFSJSONDocumentationAndDoParity(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "needle\n")
	for _, tool := range []string{"fs.read", "fs.grep", "fs.glob", "fs.list"} {
		found := false
		for _, meta := range AllToolCatalogMetadata() {
			if meta.Name != tool {
				continue
			}
			found = true
			if meta.ReturnType != "string" || shouldAutoInjectJSONFormat(tool) {
				t.Fatalf("%s return contract", tool)
			}
			for _, param := range meta.Params {
				if param.Name == "format" && !strings.Contains(param.Description, "Direct MCP: JSON text; ws/do: object.") {
					t.Fatalf("%s documentation: %s", tool, param.Description)
				}
			}
		}
		if !found {
			t.Fatal(tool)
		}
		args := map[string]any{"session_key": fx.key, "path": ".", "format": "json"}
		if tool == "fs.read" {
			args["path"] = "a.txt"
		}
		if tool == "fs.glob" {
			args["pattern"] = "*.txt"
		}
		if tool == "fs.grep" {
			args["pattern"] = "needle"
		}
		text, failed := fx.call(tool, args)
		if failed || !json.Valid([]byte(text)) {
			t.Fatalf("%s direct JSON: %s", tool, text)
		}
		got := fx.s.invokeDoTool(context.Background(), json.RawMessage("1"), nil, fx.key, 1, tool, args, wsdo.CallRequest{Step: 1, PauseTimer: func() {}, ResumeTimer: func() {}}, nil)
		if _, ok := got.Value.(map[string]any); got.Err != nil || !ok {
			t.Fatalf("%s do JSON: %+v", tool, got)
		}
	}
}

// Direct text and tabular JSON answer the same code.symbols page: counts,
// next_offset, files, spans, and the (41)b text marker agree on a page
// filled by definitions, a page crossing into text, and a text-only page.
func TestCodeSymbolsTextAndJSONAgree(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "e.go", "package e\n\ntype Hello struct{}\n\nfunc (h Hello) Hello() {}\n\nfunc HelloWorld() {}\n\nfunc SayHello() {}\n")
	mustWrite(t, fx.root, "e.txt", "Hello from text\nno match\nHello again\n")
	fsSymbolCommit(t, fx.root)

	for _, page := range []struct{ offset, limit int }{{0, 2}, {3, 3}, {6, 10}, {12, 5}} {
		args := func() map[string]any {
			return map[string]any{"path": ".", "pattern": "Hello", "kind": "def", "offset": page.offset, "limit": page.limit}
		}
		js := fsSymbolCall(t, fx, args())
		text, failed := fx.call("code.symbols", args())
		if failed {
			t.Fatalf("page %+v text failed: %s", page, text)
		}
		head, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
		if !ok || !strings.HasPrefix(text, "---\nquery: \"Hello\"\nkind: [def]\n") {
			t.Fatalf("page %+v frontmatter:\n%s", page, text)
		}
		count := "not_counted"
		if js.TextCounted {
			count = fmt.Sprint(*js.Counts.Text)
		}
		wantCounts := fmt.Sprintf("counts: {confirmed: %d, exact: %d, candidates: %d, text: %s}", js.Counts.Confirmed, js.Counts.Exact, js.Counts.Candidates, count)
		if !strings.Contains(head, wantCounts) || js.Counts.Confirmed != 4 || js.Counts.Exact != 2 {
			t.Fatalf("page %+v counts: JSON %+v, text:\n%s", page, js.Counts, head)
		}
		if gotNext := strings.Contains(head, fmt.Sprintf("next_offset: %d\n", js.NextOffset)); gotNext != (js.NextOffset > 0) ||
			(js.NextOffset == 0 && strings.Contains(head, "next_offset:")) {
			t.Fatalf("page %+v next_offset %d, text:\n%s", page, js.NextOffset, head)
		}
		if strings.Contains(head, "index_status:") || js.IndexStatus != "" {
			t.Fatalf("page %+v healthy index reported a status:\n%s", page, head)
		}
		// Rows: one "  s-e  sig" (definition) or "  line: text" (text hit)
		// line per JSON row, grouped under @file.
		var spans []string
		file := ""
		for _, line := range strings.Split(body, "\n") {
			switch {
			case strings.HasPrefix(line, "@"):
				file = line[1:]
			case strings.HasPrefix(line, "  "):
				span := strings.TrimPrefix(line, "  ")
				span = span[:strings.IndexFunc(span, func(r rune) bool { return (r < '0' || r > '9') && r != '-' })]
				spans = append(spans, file+":"+span)
			}
		}
		var want []string
		for _, row := range js.Rows {
			span := fmt.Sprintf("%v-%v", row[1], row[2])
			if fsSymbolRowTier(row) == 3 {
				span = fmt.Sprint(row[1])
			}
			want = append(want, fsSymbolRowFile(js, row)+":"+span)
		}
		if fmt.Sprint(spans) != fmt.Sprint(want) {
			t.Fatalf("page %+v rows: text %q, JSON %q", page, spans, want)
		}
		if len(js.Rows) == 0 && !strings.Contains(body, "no matches.") {
			t.Fatalf("page %+v empty body:\n%s", page, body)
		}
		// (41)b: text skipped iff definitions filled the page; the footer
		// and the JSON marker say so, and the skip note stays visible.
		filled := page.offset+page.limit <= 4
		if js.TextCounted == filled || (js.Counts.Text != nil) == filled ||
			strings.Contains(body, "text not counted") != filled || slices.Contains(js.Notes, fsSymbolNoteTextSkipped) != filled {
			t.Fatalf("page %+v text marker: JSON %+v, text:\n%s", page, js, text)
		}
	}
}
