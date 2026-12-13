package wsclaudeimport

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func isolated(t *testing.T) string {
	t.Helper()
	// Canonical so resolved paths match on macOS (/var -> /private/var).
	d := wstestutil.CanonicalTempDir(t)
	for _, k := range []string{"HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, d)
	}
	return d
}
func writeRecord(t *testing.T, p, prompt, cwd string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"role": "user", "content": prompt}})
	if err := os.WriteFile(p, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}

type countedFS struct {
	fileSystem
	opens, dirs, infos, readBytes int
}
type countedFile struct {
	sourceFile
	fs *countedFS
}

func (f *countedFile) Read(b []byte) (int, error) {
	n, e := f.sourceFile.Read(b)
	f.fs.readBytes += n
	return n, e
}
func (f *countedFS) Open(p string) (sourceFile, error) {
	f.opens++
	v, e := f.fileSystem.Open(p)
	if e != nil {
		return nil, e
	}
	return &countedFile{v, f}, nil
}

type countedEntry struct {
	os.DirEntry
	fs *countedFS
}

func (e countedEntry) Info() (os.FileInfo, error) { e.fs.infos++; return e.DirEntry.Info() }
func (f *countedFS) ReadDir(p string) ([]os.DirEntry, error) {
	f.dirs++
	v, e := f.fileSystem.ReadDir(p)
	for i := range v {
		v[i] = countedEntry{v[i], f}
	}
	return v, e
}
func countIO(t *testing.T) *countedFS {
	t.Helper()
	old := fsys
	c := &countedFS{fileSystem: old}
	fsys = c
	t.Cleanup(func() { fsys = old })
	return c
}
func TestListOperationBounds(t *testing.T) {
	d := isolated(t)
	for i := 0; i < 500; i++ {
		writeRecord(t, filepath.Join(d, fmt.Sprintf("%08d.jsonl", i)), "hello", "")
	}
	c := countIO(t)
	l := NewLister(ListerOptions{})
	req := ListRequest{SourceDirs: []string{d}}
	r, e := l.List(context.Background(), req)
	if e != nil || r.Total != 500 || len(r.Items) != 8 || c.opens != 8 || c.dirs != 1 || c.infos != 500 {
		t.Fatalf("%+v %v counts=%+v", r, e, c)
	}
	c.opens = 0
	_, _ = l.List(context.Background(), req)
	if c.opens != 0 {
		t.Fatal(c.opens)
	}
	req.Page = 100
	r, _ = l.List(context.Background(), req)
	if len(r.Items) != 0 || r.Total != 500 {
		t.Fatal(r)
	}
	req.Page = -1
	req.PageSize = 100
	r, _ = l.List(context.Background(), req)
	if r.Page != 1 || r.PageSize != 50 || len(r.Items) != 50 {
		t.Fatal(r)
	}
	req.PageSize = -3
	r, _ = l.List(context.Background(), req)
	if len(r.Items) != 1 {
		t.Fatal(r)
	}
}
func TestListFilterAndCache(t *testing.T) {
	d := isolated(t)
	for i, s := range []string{"apple", "banana", "apple"} {
		writeRecord(t, filepath.Join(d, fmt.Sprintf("%08d.jsonl", i)), s, []string{d, "/elsewhere", ""}[i])
	}
	writeRecord(t, filepath.Join(d, "agent-ignore.jsonl"), "apple", d)
	os.WriteFile(filepath.Join(d, "ignore.txt"), nil, 0600)
	os.Mkdir(filepath.Join(d, "dir.jsonl"), 0700)
	now := time.Unix(100, 0)
	l := NewLister(ListerOptions{MaxEntries: 1, Now: func() time.Time { return now }})
	r, _ := l.List(context.Background(), ListRequest{SourceDirs: []string{d}, Workspace: d, VerifyCwd: true, Query: "APPLE"})
	if r.Total != 2 {
		t.Fatal(r)
	}
	if l.CacheStats().CapacityEvictions == 0 {
		t.Fatal(l.CacheStats())
	}
	now = now.Add(11 * time.Minute)
	if l.CacheStats().IdleEvictions != 1 {
		t.Fatal(l.CacheStats())
	}
	l = NewLister(ListerOptions{SearchScanCap: 1})
	r, _ = l.List(context.Background(), ListRequest{SourceDirs: []string{d}, Query: "apple"})
	if r.Total > 1 || !r.SearchTruncated {
		t.Fatal(r)
	}
	l = NewLister(ListerOptions{MaxBytes: 1})
	_, _ = l.List(context.Background(), ListRequest{SourceDirs: []string{d}})
	if l.CacheStats().BytesEvictions != 3 {
		t.Fatal(l.CacheStats())
	}
	l = NewLister(ListerOptions{})
	req := ListRequest{SourceDirs: []string{d}}
	_, _ = l.List(context.Background(), req)
	writeRecord(t, filepath.Join(d, "00000000.jsonl"), "changed longer", "")
	_, _ = l.List(context.Background(), req)
	if l.CacheStats().Misses != 4 {
		t.Fatal(l.CacheStats())
	}
}
func TestEmptyHeadAndSkipSymlink(t *testing.T) {
	d := isolated(t)
	os.WriteFile(filepath.Join(d, "emptyxxx.jsonl"), []byte("{broken}\n"), 0600)
	if e := os.Symlink(filepath.Join(d, "emptyxxx.jsonl"), filepath.Join(d, "linkedxx.jsonl")); e != nil {
		t.Log("symlink unavailable:", e)
	}
	r, e := NewLister(ListerOptions{}).List(context.Background(), ListRequest{SourceDirs: []string{d}})
	if e != nil || r.Total != 1 || r.Items[0].FirstPrompt != "" {
		t.Fatal(r, e)
	}
}
func TestParser(t *testing.T) {
	line := `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"secret"},{"type":"text","text":"ok"},{"type":"tool_use","name":"Read","input":{"huge":"ignored"}},{"type":"image","source":{"data":"aGVsbG8="}}]}}`
	r, ok := parseRecord([]byte(line))
	if !ok || r.Text != "ok\n[tool: Read]\n[image omitted]" {
		t.Fatal(r, ok)
	}
	for _, flag := range []string{"isMeta", "isSidechain"} {
		r, _ = parseRecord([]byte(`{"type":"user","` + flag + `":true,"message":{"content":"skip"}}`))
		if r.Text != "" {
			t.Fatal(r)
		}
	}
	r, _ = parseRecord([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":"result"}]}}`))
	if r.Text != "" || r.Blocks[0].Kind != "tool_result" {
		t.Fatal(r)
	}
	if _, ok = parseRecord([]byte("bad")); ok {
		t.Fatal("malformed")
	}
	if s := commandText("<command-name>/x</command-name><command-args>a</command-args>"); s != "/x a" {
		t.Fatal(s)
	}
	if s := commandText("<local-command-stdout>noise"); s != "" {
		t.Fatal(s)
	}
}
func TestPreviewBoundaries(t *testing.T) {
	d := isolated(t)
	p := filepath.Join(d, "sessionxx.jsonl")
	writeRecord(t, p, "small", "")
	r, e := Preview(p)
	if e != nil || r.TruncatedHead || len(r.Turns) != 1 {
		t.Fatal(r, e)
	}
	f, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString(strings.Repeat("x", PreviewTailBytes) + "\n")
	f.WriteString(`{"type":"assistant","message":{"content":[{"type":"image","source":{"data":"` + strings.Repeat("A", 30000) + `"}}]}}` + "\n")
	f.WriteString(`{"type":"user","message":{"content":"last"}}` + "\n")
	f.Close()
	c := countIO(t)
	r, e = Preview(p)
	if e != nil || !r.TruncatedHead || r.PreviewBytes != PreviewTailBytes || c.opens != 1 || c.dirs != 0 || c.readBytes > PreviewTailBytes || len(r.Turns) != 2 || r.Turns[1].Text != "last" || strings.Contains(r.Turns[0].Text, "AAAA") {
		t.Fatal(r, e, c)
	}
}

func TestHeadIgnoresCommandAndPartialLine(t *testing.T) {
	d := isolated(t)
	p := filepath.Join(d, "sessionxx.jsonl")
	content := `{"type":"user","message":{"content":"<command-name>/status</command-name>"}}` + "\n" +
		`{"type":"user","isCompactSummary":true,"message":{"content":"actual goal"}}` + "\n" +
		`{"type":"user","sessionId":"partial","message":{"content":"incomplete"}}`
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	h := readHead(p)
	if h.prompt != "actual goal" || h.id != "" {
		t.Fatal(h)
	}
}
func TestCacheConcurrent(t *testing.T) {
	d := isolated(t)
	p := filepath.Join(d, "sessionxx.jsonl")
	writeRecord(t, p, "goal", "")
	l := NewLister(ListerOptions{})
	done := make(chan struct{}, 20)
	for i := 0; i < 20; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			_, _ = l.List(context.Background(), ListRequest{SourceDirs: []string{d}})
			_ = l.CacheStats()
		}()
	}
	for i := 0; i < 20; i++ {
		<-done
	}
	if l.CacheStats().Entries != 1 {
		t.Fatal(l.CacheStats())
	}
}
