package wsclaudeimport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func transcript(role, text string) string {
	b, _ := json.Marshal(map[string]any{"type": role, "sessionId": "session-first", "cwd": "/work", "message": map[string]any{"content": text}})
	return string(b) + "\n"
}
func TestPreprocessPacking(t *testing.T) {
	src := transcript("user", "FIRST GOAL")
	for i := 0; i < 100; i++ {
		src += transcript("assistant", strings.Repeat("中", 100))
	}
	src += transcript("user", "LATEST TURN")
	p, e := Preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{DigestBudgetBytes: 1024})
	if e != nil || len(p.Digest) > 1024 || !utf8.ValidString(p.Digest) || !strings.Contains(p.Digest, "FIRST GOAL") || !strings.Contains(p.Digest, "LATEST TURN") || p.Stats.ElidedTurns == 0 || !strings.Contains(p.Digest, "elided") {
		t.Fatalf("%+v %v", p, e)
	}
	if p.SessionID != "session-first" || p.Cwd != "/work" || p.FirstPrompt != "FIRST GOAL" {
		t.Fatal(p)
	}
}
func TestPreprocessFiltering(t *testing.T) {
	src := `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"SECRETTHINK","signature":"SECRETSIG"},{"type":"image","source":{"data":"SECRETBASE64"}},{"type":"tool_use","name":"Read","input":{"path":"hello.txt"}},{"type":"tool_result","content":"HEAD` + strings.Repeat("x", 8000) + `TAIL"}]}}` + "\n" +
		`{"type":"api-request-start","message":{"content":"TELEMETRY"}}` + "\n" + `{"type":"future","message":{"content":"UNKNOWN"}}` + "\n" + `{"type":"user","isSidechain":true,"message":{"content":"SIDECHAIN"}}` + "\n" + `{"type":"summary","summary":"COMPACT CONTEXT"}` + "\n"
	p, e := Preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{})
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"SECRETTHINK", "SECRETSIG", "SECRETBASE64", "TELEMETRY", "UNKNOWN", "SIDECHAIN"} {
		if strings.Contains(p.Digest, s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"HEAD", "TAIL", "middle omitted", "Read", "hello.txt", "COMPACT CONTEXT"} {
		if !strings.Contains(p.Digest, s) {
			t.Fatalf("missing %s in %s", s, p.Digest)
		}
	}
}
func TestPreprocessOversizeAndErrors(t *testing.T) {
	src := strings.Repeat("x", 5<<20) + "\n" + transcript("user", "after")
	p, e := Preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{LineCapBytes: 1024})
	if e != nil || p.Stats.OversizedLines != 1 || p.Stats.SkippedBytes != 5<<20+1 || !strings.Contains(p.Digest, "record omitted") {
		t.Fatalf("%+v %v", p, e)
	}
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = Preprocess(c, strings.NewReader(src), PreprocessOptions{}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e = preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{}, 64); !errors.Is(e, ErrSourceTooLarge) {
		t.Fatal(e)
	}
}
func TestSnapshotParts(t *testing.T) {
	for _, src := range []string{"", "a\nbb\ncccccccccc\ntail", "partial", "a\n"} {
		p, e := Preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{PartMaxBytes: 4})
		if e != nil {
			t.Fatal(e)
		}
		dir := t.TempDir()
		names, e := WriteSnapshotParts(context.Background(), strings.NewReader(src), p.Parts, dir)
		if e != nil {
			t.Fatal(e)
		}
		var out strings.Builder
		var offset int64
		for i, n := range names {
			r := p.Parts[i]
			if r.Offset != offset {
				t.Fatal(p.Parts)
			}
			offset += r.Length
			if i < len(names)-1 && src[offset-1] != '\n' {
				t.Fatal("split line")
			}
			b, e := os.ReadFile(filepath.Join(dir, n))
			if e != nil {
				t.Fatal(e)
			}
			out.Write(b)
			checkPrivate(t, filepath.Join(dir, n))
		}
		if out.String() != src {
			t.Fatal(out.String())
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != len(names) {
			t.Fatal(entries)
		}
	}
}
func TestSnapshotCleanup(t *testing.T) {
	dir := t.TempDir()
	_, e := WriteSnapshotParts(context.Background(), strings.NewReader("abc"), []PartRange{{0, 2}, {2, 5}}, dir)
	if !errors.Is(e, io.ErrUnexpectedEOF) {
		t.Fatal(e)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}
func checkPrivate(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	s, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if s.Mode().Perm() != 0600 {
		t.Fatal(s.Mode())
	}
}
func TestHandoffAndRender(t *testing.T) {
	dir := t.TempDir()
	h := NewHandoff(Preprocessed{SessionID: "id", Caveats: []string{"same"}}, Summary{GoalAndContext: "goal", Caveats: []string{"same"}}, dir, []string{SnapshotPartName(1)}, time.Unix(1, 0))
	if len(h.Caveats) != 1 || h.Decisions == nil {
		t.Fatal(h)
	}
	if e := WriteHandoff(dir, h); e != nil {
		t.Fatal(e)
	}
	checkPrivate(t, filepath.Join(dir, HandoffFileName))
	got, e := ReadHandoff(filepath.Join(dir, HandoffFileName))
	if e != nil || got.SourceSessionID != "id" {
		t.Fatal(got, e)
	}
	for route, want := range map[ReadRoute]string{ReadRouteNative: "harness's own", ReadRouteDirectFS: "ws/fs.read", ReadRouteCodeModeFS: "ws.fs.read({...}) inside the ws/do"} {
		s := RenderInstructions(h, dir, route)
		for _, v := range []string{want, "If that route is unavailable", "narrow line ranges", filepath.Join(dir, SnapshotPartName(1))} {
			if !strings.Contains(s, v) {
				t.Fatalf("missing %q: %s", v, s)
			}
		}
	}
	h.GoalAndContext = strings.Repeat("中", 100000)
	if s := RenderInstructions(h, dir, ReadRouteNative); len(s) > 64<<10 || !utf8.ValidString(s) {
		t.Fatal("render budget")
	}
	for _, name := range []string{"../evil", "a/b", "a\\b", "imported-claude-transcript.000.jsonl"} {
		h.SnapshotPaths = []string{name}
		b, _ := json.Marshal(h)
		os.WriteFile(filepath.Join(dir, HandoffFileName), b, 0600)
		if _, e := ReadHandoff(filepath.Join(dir, HandoffFileName)); e == nil {
			t.Fatal(name)
		}
	}
	h.SnapshotPaths = nil
	h.Version = 99
	b, _ := json.Marshal(h)
	os.WriteFile(filepath.Join(dir, HandoffFileName), b, 0600)
	if _, e := ReadHandoff(filepath.Join(dir, HandoffFileName)); e == nil {
		t.Fatal("version")
	}
}
func TestSummary(t *testing.T) {
	var schema struct{ Required []string }
	if e := json.Unmarshal(SummaryResponseSchema(), &schema); e != nil || len(schema.Required) != 6 {
		t.Fatal(schema, e)
	}
	good := `{"goal_and_context":" goal ","current_work":"work","decisions":[],"files_and_artifacts":[],"open_questions_or_next_steps":[],"caveats":[]}`
	for _, raw := range []string{good, "\x60\x60\x60json\n" + good + "\n\x60\x60\x60"} {
		s, e := ParseSummary(raw)
		if e != nil || s.GoalAndContext != "goal" || s.Caveats == nil {
			t.Fatal(s, e)
		}
	}
	for _, raw := range []string{"{}", "bad", strings.Replace(good, `"caveats":[]`, `"caveats":null`, 1), strings.Replace(good, `"current_work":"work"`, `"current_work":[]`, 1)} {
		if _, e := ParseSummary(raw); e == nil {
			t.Fatal(raw)
		}
	}
}

type repeatedByteReader struct{}

func (repeatedByteReader) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 'x'
	}
	return len(b), nil
}
func TestPreprocessScanCapCaveat(t *testing.T) {
	const n = FSReadScanCapBytes + 1
	p, e := Preprocess(context.Background(), io.LimitReader(repeatedByteReader{}, n), PreprocessOptions{LineCapBytes: 64})
	if e != nil || p.SourceSize != n || len(p.Parts) != 1 || p.Parts[0].Length != n || len(p.Caveats) != 1 || p.Stats.SkippedBytes != n {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestPreprocessFirstRealGoal(t *testing.T) {
	src := `{"type":"user","message":{"content":[{"type":"image","source":{"data":"blob"}}]}}` + "\n" + transcript("user", "real goal")
	p, e := Preprocess(context.Background(), strings.NewReader(src), PreprocessOptions{})
	if e != nil || p.FirstPrompt != "real goal" {
		t.Fatal(p, e)
	}
}
func TestPartPlanExactBoundaries(t *testing.T) {
	p, e := Preprocess(context.Background(), strings.NewReader("a\nbb\ncccccccccc\ntail"), PreprocessOptions{PartMaxBytes: 4})
	if e != nil {
		t.Fatal(e)
	}
	want := []PartRange{{0, 2}, {2, 3}, {5, 11}, {16, 4}}
	if len(p.Parts) != len(want) {
		t.Fatal(p.Parts)
	}
	for i, r := range want {
		if p.Parts[i] != r {
			t.Fatal(p.Parts)
		}
	}
}
func TestHandoffBoundedRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, HandoffFileName)
	if e := os.WriteFile(path, []byte(strings.Repeat(" ", (1<<20)+1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadHandoff(path); e == nil {
		t.Fatal("unbounded read")
	}
}
