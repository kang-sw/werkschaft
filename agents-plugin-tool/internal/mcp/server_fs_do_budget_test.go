package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
)

// fsDoBudgetLines writes n numbered lines of width bytes (newline excluded)
// to rel and returns the file content and the text fs.read reply for it.
func fsDoBudgetLines(t *testing.T, root, rel string, n, width int) (string, string) {
	t.Helper()
	var content, reply strings.Builder
	for i := 1; i <= n; i++ {
		head := fmt.Sprintf("line %d ", i)
		line := head + strings.Repeat("x", max(0, width-len(head)))
		content.WriteString(line + "\n")
		fmt.Fprintf(&reply, "%d\t%s\n", i, line)
	}
	mustWrite(t, root, rel, content.String())
	return content.String(), reply.String()
}

// doMap runs code inside ws/do and returns its object result.
func doMap(t *testing.T, fx *fsFixture, code string) map[string]any {
	t.Helper()
	value := doValue(t, runDo(t, fx.s, fx.key, code))
	result, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("ws/do result = %T %v", value, value)
	}
	return result
}

func TestDoFSReadTextReturnsWholeFileLosslessly(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	// 2500 lines of 600 bytes: past the 200-line default, the 2000-line
	// clamp, the 512-byte line cut and the 4 KiB text budget (~1.5 MiB).
	_, want := fsDoBudgetLines(t, fx.root, "big.txt", 2500, 600)
	lines := strings.Split(strings.TrimSuffix(want, "\n"), "\n")

	got := doMap(t, fx, `const s = ws.fs.read({path:"big.txt"});
const lines = s.split("\n");
return {type: typeof s, len: s.length, last: lines[lines.length - 2], count: lines.length - 1, cut: s.includes("line cut")};`)
	if got["type"] != "string" || got["len"] != float64(len(want)) || got["count"] != float64(2500) ||
		got["last"] != lines[len(lines)-1] || got["cut"] != false {
		t.Fatalf("ws/do text read = %+v, want %d bytes in 2500 lines", got, len(want))
	}

	// An explicit window past the direct 2000-line clamp is returned whole,
	// keeping its continuation footer.
	got = doMap(t, fx, `const s = ws.fs.read({path:"big.txt", offset: 100, limit: 2300});
const lines = s.split("\n").filter(x => /^\d+\t/.test(x));
return {first: lines[0], count: lines.length, tail: lines[lines.length - 1], more: s.endsWith("continue with offset=2400]\n")};`)
	if got["first"] != lines[100] || got["count"] != float64(2300) || got["tail"] != lines[2399] || got["more"] != true {
		t.Fatalf("ws/do text window = %+v", got)
	}

	// Direct MCP keeps the 4 KiB budget and the line cut.
	text, failed := fx.call("fs.read", map[string]any{"path": "big.txt"})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, "line cut at") || !strings.Contains(text, "continue with offset=") {
		t.Fatalf("direct text read changed: %v %d bytes %q", failed, len(text), text[:min(len(text), 200)])
	}
}

func TestDoFSReadJSONWindowAndExplicitSlice(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	content, _ := fsDoBudgetLines(t, fx.root, "mid.txt", 300, 511) // 150 KiB

	got := doMap(t, fx, `const r = ws.fs.read({path:"mid.txt", format:"json"});
return {len: r.content.length, tail: r.content.slice(-16), truncated: r.truncated, lines: r.total_lines, returned: r.lines_returned};`)
	if got["len"] != float64(len(content)) || got["tail"] != content[len(content)-16:] || got["truncated"] != false ||
		got["lines"] != float64(300) || got["returned"] != float64(300) {
		t.Fatalf("ws/do JSON read = %+v, want %d bytes", got, len(content))
	}

	// max_bytes authorizes a truncated slice, cut at a line boundary.
	got = doMap(t, fx, `const r = ws.fs.read({path:"mid.txt", format:"json", max_bytes: 100000});
return {len: r.content.length, truncated: r.truncated, next: r.next_offset};`)
	if got["len"] != float64(195*512) || got["truncated"] != true || got["next"] != float64(195) {
		t.Fatalf("ws/do max_bytes slice = %+v", got)
	}

	// A line window carries no byte intent: returned whole with its continuation.
	got = doMap(t, fx, `const r = ws.fs.read({path:"mid.txt", format:"json", offset: 10, limit: 250});
return {len: r.content.length, truncated: r.truncated, next: r.next_offset};`)
	if got["len"] != float64(250*512) || got["truncated"] != true || got["next"] != float64(260) {
		t.Fatalf("ws/do JSON window = %+v", got)
	}
}

func TestDoFSReadOverCeilingFailsClosed(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	content, _ := fsDoBudgetLines(t, fx.root, "huge.txt", 4500, 1023) // 4.5 MB
	ceiling := fmt.Sprint(wsdo.DefaultCallPayloadBytes)

	got := doMap(t, fx, `const out = {};
try { ws.fs.read({path:"huge.txt"}); out.text = "returned"; } catch (e) { out.text = String(e.message); }
try { ws.fs.read({path:"huge.txt", format:"json"}); out.json = "returned"; } catch (e) { out.json = String(e.message); }
const r = ws.fs.read({path:"huge.txt", format:"json", offset: 4000, limit: 10});
out.window = [r.content.length, r.next_offset];
const s = ws.fs.read({path:"huge.txt", format:"json", max_bytes: 10000000});
out.slice = [s.content.length, s.truncated];
return out;`)
	text, _ := got["text"].(string)
	for _, want := range []string{"fs.read", "exceeds " + ceiling, "nothing was returned", "offset/limit (lines)", "max_bytes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text over ceiling = %q, want %q", text, want)
		}
	}
	jsonText, _ := got["json"].(string)
	for _, want := range []string{fmt.Sprintf("payload of %d bytes", len(content)), "exceeds " + ceiling, "offset/byte_offset/limit", "max_bytes"} {
		if !strings.Contains(jsonText, want) {
			t.Fatalf("JSON over ceiling = %q, want %q", jsonText, want)
		}
	}
	if fmt.Sprint(got["window"]) != fmt.Sprint([]any{float64(10 * 1024), float64(4010)}) {
		t.Fatalf("JSON window of an oversized file = %v", got["window"])
	}
	// An explicit max_bytes above the ceiling clamps to it.
	if slice, _ := got["slice"].([]any); len(slice) != 2 || slice[0] != float64(4096*1024) || slice[1] != true {
		t.Fatalf("clamped max_bytes slice = %v", got["slice"])
	}
}

func TestDoFSGrepLiftsLineCutsAndFailsClosed(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	long := "needle " + strings.Repeat("y", 5000)
	mustWrite(t, fx.root, "long.txt", "a\n"+long+"\nb\n"+long+"\n")

	got := doMap(t, fx, `const t = ws.fs.grep({path:"long.txt", pattern:"needle"});
const j = ws.fs.grep({path:"long.txt", pattern:"needle", format:"json"});
const c = ws.fs.grep({path:"long.txt", pattern:"needle", before: 1, format:"text"});
const tt = typeof t === "string" ? t : "";
return {text: tt.length, textCut: tt.includes("line cut"), json: j.matches.map(m => m.text.length), jsonNotes: j.notes || [], context: c.length, contextCut: c.includes("cut")};`)
	if got["text"].(float64) < 2*float64(len(long)) || got["textCut"] != false ||
		fmt.Sprint(got["json"]) != fmt.Sprint([]any{float64(len(long)), float64(len(long))}) ||
		len(got["jsonNotes"].([]any)) != 0 || got["context"].(float64) < 2*float64(len(long)) || got["contextCut"] != false {
		t.Fatalf("ws/do grep = %+v", got)
	}

	// Direct MCP keeps both cuts.
	text, failed := fx.call("fs.grep", map[string]any{"path": "long.txt", "pattern": "needle"})
	if failed || !strings.Contains(text, "line cut at 512") {
		t.Fatalf("direct grep changed: %v %q", failed, text)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "long.txt", "pattern": "needle", "format": "json"})
	if failed || !strings.Contains(text, "line cut at 4096") {
		t.Fatalf("direct JSON grep changed: %v %q", failed, text[:min(len(text), 300)])
	}

	// 100 matches of 45 KB exceed the ceiling inside the default page.
	var huge strings.Builder
	for i := 0; i < 100; i++ {
		huge.WriteString("needle " + strings.Repeat("z", 45000) + "\n")
	}
	mustWrite(t, fx.root, "huge.txt", huge.String())
	got = doMap(t, fx, `const out = {};
try { ws.fs.grep({path:"huge.txt", pattern:"needle"}); out.text = "returned"; } catch (e) { out.text = String(e.message); }
try { ws.fs.grep({path:"huge.txt", pattern:"needle", format:"json"}); out.json = "returned"; } catch (e) { out.json = String(e.message); }
out.page = ws.fs.grep({path:"huge.txt", pattern:"needle", limit: 50, format:"json"}).matches.length;
return out;`)
	for _, key := range []string{"text", "json"} {
		msg, _ := got[key].(string)
		if !strings.Contains(msg, "fs.grep") || !strings.Contains(msg, "exceeds") || !strings.Contains(msg, "limit/offset") {
			t.Fatalf("%s grep over ceiling = %q", key, msg)
		}
	}
	if got["page"] != float64(50) {
		t.Fatalf("narrowed grep page = %v", got["page"])
	}
}

func TestDoFSGrepContextLines(t *testing.T) {
	fx := newFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	mustWrite(t, fx.root, "c.txt", "l1\nl2\nl3\nl4\nhit\nl6\nl7\nl8\nl9\n")

	got := doMap(t, fx, `const t = ws.fs.grep({path:"c.txt", pattern:"hit", context_lines: 1});
const o = ws.fs.grep({path:"c.txt", pattern:"hit", context_lines: 2, before: 0});
const j = ws.fs.grep({path:"c.txt", pattern:"hit", context_lines: 1, after: 2, format:"json"});
const m = j.matches[0];
return {text: t, override: o, before: m.before.map(x => x.text), after: m.after.map(x => x.text)};`)
	if got["text"] != "c.txt-4-l4\nc.txt:5:hit\nc.txt-6-l6\n" || got["override"] != "c.txt:5:hit\nc.txt-6-l6\nc.txt-7-l7\n" ||
		fmt.Sprint(got["before"]) != "[l4]" || fmt.Sprint(got["after"]) != "[l6 l7]" {
		t.Fatalf("ws/do context_lines = %+v", got)
	}

	// Runtime non-integers fail the ws/do schema preflight before the handler.
	got = doMap(t, fx, `const out = {};
for (const v of ["1", 1.5, null]) {
  try { ws.fs.grep({path:"c.txt", pattern:"hit", context_lines: v}); out[String(v)] = "returned"; } catch (e) { out[String(v)] = String(e.message); }
}
return out;`)
	for _, key := range []string{"1", "1.5", "null"} {
		msg, _ := got[key].(string)
		if !strings.Contains(msg, "fs.grep: invalid arguments; the tool did not run.") || !strings.Contains(msg, "context_lines: expected integer") {
			t.Fatalf("ws/do context_lines %s = %q", key, msg)
		}
	}
}

func TestDoFSListAndGlobLiftTextBudgets(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	for i := 0; i < 600; i++ {
		mustWrite(t, fx.root, fmt.Sprintf("many/entry-with-a-longer-name-%04d.txt", i), "")
	}

	got := doMap(t, fx, `const l = ws.fs.list({path:"many"});
const g = ws.fs.glob({path:"many", pattern:"*.txt", limit: 500});
const gt = typeof g === "string" ? g : JSON.stringify(g);
return {listLines: l.split("\n").filter(x => x.endsWith(".txt")).length, listTrunc: l.includes("truncated"),
  globType: typeof g, globLines: gt.split("\n").filter(x => x.endsWith(".txt")).length, globNext: gt.includes("continue with offset=500")};`)
	if got["listLines"] != float64(600) || got["listTrunc"] != false {
		t.Fatalf("ws/do list = %+v", got)
	}
	if got["globType"] != "string" || got["globLines"] != float64(500) || got["globNext"] != true {
		t.Fatalf("ws/do glob text page = %+v", got)
	}

	// Direct MCP keeps the 4 KiB text budgets.
	text, failed := fx.call("fs.list", map[string]any{"path": "many"})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, "truncated: showing") {
		t.Fatalf("direct list changed: %v %d bytes", failed, len(text))
	}
	text, failed = fx.call("fs.glob", map[string]any{"path": "many", "pattern": "*.txt", "limit": 500})
	if failed || len(text) > fsResultBudget || strings.Contains(text, "continue with offset=500") {
		t.Fatalf("direct glob changed: %v %d bytes", failed, len(text))
	}
}

// fs.list and fs.glob cannot reach 4 MiB under their scan and page caps in a
// test tree, so a small ceiling exercises their fail-closed paths directly.
func TestFSListAndGlobFailClosedOverSmallCeiling(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := 0; i < 50; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%02d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lim := fsLimits{inDo: true, budget: wsdo.CallBudget{MaxPayloadBytes: 200}}
	check := func(label, tool, narrowing string, err error) {
		t.Helper()
		if !errors.Is(err, wsdo.ErrPayloadCeiling) || !strings.Contains(err.Error(), tool+":") || !strings.Contains(err.Error(), narrowing) {
			t.Fatalf("%s over ceiling: %v", label, err)
		}
	}
	_, err := fsList(lim, nil, root, "")
	check("list text", "fs.list", "glob", err)
	_, err = fsListJSON(lim, nil, root, "")
	check("list JSON", "fs.list", "glob", err)
	_, err = fsGlob(lim, nil, root, "*.txt", true, 0, 200, false)
	check("glob text", "fs.glob", "limit/offset", err)
	_, err = fsGlob(lim, nil, root, "*.txt", true, 0, 200, true)
	check("glob JSON", "fs.glob", "limit/offset", err)

	// The same small ceiling admits a narrowed request.
	if text, err := fsList(lim, nil, root, "file-0*"); err != nil || strings.Count(text, "\n") != 10 {
		t.Fatalf("narrowed list = %q, %v", text, err)
	}
}
