package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Inner ws/do budget contract for the readers with a byte-cap argument
// (whiteboard.query, whiteboard.read_referenced, conv.read, exec.tail): an
// explicit cap clamps to the ceiling and still authorizes a truncated slice;
// an omitted cap reads up to the ceiling and fails closed instead of
// truncating (exec.tail keeps its 4 KiB default and range reporting). Direct
// calls keep their caps.

func TestDoWhiteboardQueryLosslessAndFailsClosed(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	why := strings.Repeat("w", 7500)
	for batch := 0; batch < 4; batch++ {
		var cmd strings.Builder
		cmd.WriteString(`<wb:topic name="a">`)
		for i := 0; i < 5; i++ {
			fmt.Fprintf(&cmd, `<wb:add class="technical"><wb:title>item %d</wb:title><wb:why>%s</wb:why></wb:add>`, batch*5+i, why)
		}
		cmd.WriteString(`</wb:topic>`)
		f.update(t, cmd.String())
	}
	query := func(ctx context.Context, extra map[string]any) response {
		args := map[string]any{"session_key": f.key, "topic": "a", "depth": "full"}
		for k, v := range extra {
			args[k] = v
		}
		f.id++
		return f.s.handleWhiteboardQuery(ctx, json.RawMessage(fmt.Sprint(f.id)), args, nil)
	}

	// 20 items of 7.5 KB (~150 KB) come back whole in one script call.
	value, ok := doValue(t, runDo(t, f.s, f.key, `const r = ws.whiteboard.query({topic: "a", depth: "full"});
return {len: r.length, items: r.split("w".repeat(7500)).length - 1, cut: r.includes("truncated:")};`)).(map[string]any)
	if !ok || value["items"] != float64(20) || value["cut"] != false || value["len"].(float64) < 140000 {
		t.Fatalf("ws/do whiteboard.query = %v, want all 20 items untruncated", value)
	}

	// Omitted max_bytes past the ceiling fails closed with the full size.
	assertCeilingError(t, query(doBudgetCtx(64<<10), nil), "whiteboard.query", 64<<10,
		"payload of 1", "limit/offset", "max_bytes for a truncated page")
	// An explicit max_bytes clamps to the ceiling and authorizes the cut page.
	for _, tc := range []struct{ ctxMax, maxBytes, want int }{{64 << 10, 200000, 64 << 10}, {0, 100000, 100000}} {
		resp := query(doBudgetCtx(tc.ctxMax), map[string]any{"max_bytes": float64(tc.maxBytes)})
		if text := doResponseText(resp); responseIsError(resp) || len(text) > tc.want || !strings.Contains(text, "truncated:") {
			t.Fatalf("explicit max_bytes %d: error=%v len=%d: %.600s", tc.maxBytes, responseIsError(resp), len(text), text)
		}
	}
	if resp := query(doBudgetCtx(0), map[string]any{"max_bytes": float64(1023)}); !responseIsError(resp) {
		t.Fatal("max_bytes below 1024 accepted inside ws/do")
	}
	// Count paging is a complete page, not a truncation.
	if resp := query(doBudgetCtx(64<<10), map[string]any{"limit": float64(3)}); responseIsError(resp) || !strings.Contains(doResponseText(resp), "next: offset=3") {
		t.Fatalf("count-paged query: %s", doResponseText(resp))
	}

	// Direct calls keep the 16 KiB default cap.
	direct := toolText(t, f.call(t, "whiteboard.query", map[string]any{"topic": "a", "depth": "full"}))
	if len(direct) > wswhiteboard.DefaultQueryMaxBytes || !strings.Contains(direct, "truncated:") {
		t.Fatalf("direct whiteboard.query changed: %d bytes", len(direct))
	}
}

func TestDoWhiteboardReadReferencedLosslessAndFailsClosed(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	// 150 KB in 3000 lines: past both the 64 KiB and 2000-line direct caps.
	text := strings.Repeat(strings.Repeat("r", 49)+"\n", 3000)
	mustWrite(t, f.root, "long.txt", text)
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "long.txt"}}})
	read := func(ctx context.Context, args map[string]any) response {
		args["session_key"] = key
		args["path"] = "long.txt"
		return f.s.callTool(ctx, doRequest(json.RawMessage("1"), whiteboardReadReferencedTool, args, nil))
	}
	decode := func(t *testing.T, resp response) boardReferencedText {
		t.Helper()
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
		var result boardReferencedText
		if err := json.Unmarshal([]byte(doResponseText(resp)), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	value, ok := doValue(t, runDo(t, f.s, key, `const o = ws.whiteboard.read_referenced({path: "long.txt", format: "json"});
return {len: o.content.length, lines: o.lines_returned, cut: !!o.truncated};`)).(map[string]any)
	if !ok || value["len"] != float64(len(text)) || value["lines"] != float64(3000) || value["cut"] != false {
		t.Fatalf("ws/do whiteboard.read_referenced = %v, want %d whole bytes", value, len(text))
	}
	if whole := decode(t, read(doBudgetCtx(0), map[string]any{"format": "json", "offset": 1000})); whole.Content != text[1000*50:] || whole.Truncated {
		t.Fatalf("inner window from offset 1000 = %d bytes truncated=%v", len(whole.Content), whole.Truncated)
	}

	assertCeilingError(t, read(doBudgetCtx(64<<10), map[string]any{}), whiteboardReadReferencedTool, 64<<10,
		"more than", "offset/byte_offset, or max_bytes for a truncated slice")
	if cut := decode(t, read(doBudgetCtx(64<<10), map[string]any{"format": "json", "max_bytes": 100000})); !cut.Truncated || len(cut.Content) > 64<<10 || cut.NextOffset == nil {
		t.Fatalf("explicit max_bytes over the ceiling: %d bytes truncated=%v", len(cut.Content), cut.Truncated)
	}
	if resp := read(doBudgetCtx(0), map[string]any{"max_bytes": 0}); !responseIsError(resp) {
		t.Fatal("max_bytes 0 accepted inside ws/do")
	}

	// Direct calls keep the 16 KiB default and the 1..65536 bound.
	if direct := decode(t, read(context.Background(), map[string]any{"format": "json"})); !direct.Truncated || len(direct.Content) > 16384 {
		t.Fatalf("direct read_referenced changed: %d bytes truncated=%v", len(direct.Content), direct.Truncated)
	}
	if !responseIsError(read(context.Background(), map[string]any{"max_bytes": 65537})) {
		t.Fatal("direct max_bytes 65537 accepted")
	}
}

// conv entries are clipped to 64 KiB at index time, so the lossless case is a
// window whose entries total more than 64 KiB; the fake host answers what the
// index would, and the handler forwards the ceiling (the index-side clamp is
// covered by wsconvidx and wsdashboard tests).
func TestDoConvReadCeilingAndFailsClosed(t *testing.T) {
	entryText := strings.Repeat("c", 60<<10)
	var entries []wsconvidx.EntryRecord
	for _, id := range []string{"1000-a", "1001-b", "1002-c"} {
		entries = append(entries, wsconvidx.EntryRecord{SessionID: "s1", EntryID: id, Kind: "reply", TS: 1700000000000, Text: entryText, FullBytes: len(entryText)})
	}
	window := wsdashboard.ConvReadResponse{SessionID: "s1", Mode: "window", Entries: entries, TotalBytes: 3 * len(entryText)}
	host := &fakeConvHost{access: map[string]bool{"lead-do": true}, readResp: window}
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "lead-do", Conv: host, ConvHistoryAccess: true})
	read := func(ctx context.Context, args map[string]any) response {
		args["session_id"] = "s1"
		return s.handleConvTool(ctx, json.RawMessage("1"), convReadTool, args, nil)
	}

	resp := read(doBudgetCtx(0), map[string]any{"around_entry_id": "1001-b"})
	if text := doResponseText(resp); responseIsError(resp) || strings.Count(text, entryText) != 3 {
		t.Fatalf("inner conv.read window = error %v, %d bytes", responseIsError(resp), len(text))
	}
	if got := host.lastRead; got.MaxBytesCeiling != wsdo.DefaultCallPayloadBytes || got.MaxBytes != wsdo.DefaultCallPayloadBytes {
		t.Fatalf("inner request = max %d ceiling %d, want both %d", got.MaxBytes, got.MaxBytesCeiling, wsdo.DefaultCallPayloadBytes)
	}

	// A clipped window or a partial entry slice fails closed when max_bytes is
	// omitted, and is returned when max_bytes was given.
	clipped := window
	clipped.WindowClipped = true
	partial := wsdashboard.ConvReadResponse{SessionID: "s1", Mode: "entry", Entry: &entries[0], SliceBytes: len(entryText), NextOffset: len(entryText), HasMore: true}
	for name, res := range map[string]wsdashboard.ConvReadResponse{"window": clipped, "entry": partial} {
		host.readResp = res
		args := map[string]any{"around_entry_id": "1001-b"}
		if name == "entry" {
			args = map[string]any{"entry_id": "1000-a"}
		}
		assertCeilingError(t, read(doBudgetCtx(100<<10), args), convReadTool, 100<<10,
			"more than", "byte_offset, context_before/context_after, or max_bytes for a truncated slice")
		args["max_bytes"] = 200000
		if resp := read(doBudgetCtx(100<<10), args); responseIsError(resp) || host.lastRead.MaxBytes != 100<<10 || host.lastRead.MaxBytesCeiling != 100<<10 {
			t.Fatalf("%s with explicit max_bytes: error=%v request=%+v", name, responseIsError(resp), host.lastRead)
		}
	}

	// Direct calls forward no ceiling and never fail closed.
	host.readResp = partial
	if resp := read(context.Background(), map[string]any{"entry_id": "1000-a"}); responseIsError(resp) || host.lastRead.MaxBytesCeiling != 0 || host.lastRead.MaxBytes != 0 {
		t.Fatalf("direct conv.read changed: error=%v request=%+v", responseIsError(resp), host.lastRead)
	}
}

func TestDoExecTailExplicitBytesPastDirectCap(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	data := strings.Repeat("0123456789abcde\n", 20000) // 320000 bytes, under the 1 MiB ring
	text, isErr := fx.call("exec.run", map[string]any{"exe": "cat", "stdin": data})
	if isErr || !strings.Contains(text, "status: exited 0") {
		t.Fatalf("launch = %v %s", isErr, text)
	}
	id := lineValue(t, execIDLine, text)
	for _, tc := range []struct {
		name, args string
		start, end int
	}{
		{"tail", `bytes: 200000`, len(data) - 200000, len(data)},
		{"forward", `from_byte: 1024, bytes: 200000`, 1024, 1024 + 200000},
		{"ceiling clamp", `bytes: 8388608`, 0, len(data)},
		{"default", ``, len(data) - 4096, len(data)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := fmt.Sprintf("========== output [%d, %d) ==========\n", tc.start, tc.end)
			code := fmt.Sprintf(`const r = await ws.exec.tail({exec_id: %q, %s});
const i = r.indexOf(%q);
return {body: i < 0 ? -1 : r.length - i - %d};`, id, tc.args, header, len(header))
			value, ok := doValue(t, runDo(t, fx.s, fx.key, code)).(map[string]any)
			if !ok || value["body"] != float64(tc.end-tc.start) {
				t.Fatalf("ws/do exec.tail(%s) = %v, want a %d-byte body after %q", tc.args, value, tc.end-tc.start, header)
			}
		})
	}

	// Pattern search lifts its byte cap the same way.
	direct, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "abc", "context_lines": 0, "bytes": 200000})
	if isErr || len(direct) > 70000 {
		t.Fatalf("direct search = %v, %d bytes", isErr, len(direct))
	}
	value, ok := doValue(t, runDo(t, fx.s, fx.key, fmt.Sprintf(`const r = await ws.exec.tail({exec_id: %q, pattern: "abc", context_lines: 0, bytes: 200000});
return {len: r.length};`, id))).(map[string]any)
	if !ok || value["len"].(float64) < float64(len(direct)+100000) {
		t.Fatalf("ws/do exec.tail search = %v, direct %d bytes", value, len(direct))
	}
}

// Launch previews stay as they are inside ws/do: a command writing more than
// the ceiling neither throws nor floods the script, and reports its job.
func TestDoExecLaunchLargeStdoutKeepsPreview(t *testing.T) {
	fx := newHostedExecFixture(t, 60*time.Second)
	assertDoLaunchPreview(t, fx, map[string]string{
		"exec.shell": `ws.exec.shell({cmd: CMD})`,
		"exec.run":   `ws.exec.run({exe: "sh", args: ["-c", CMD]})`,
	})
}

func TestDoExecLockedLargeStdoutKeepsPreview(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping ws-mcp binary build in -short mode")
	}
	binary := filepath.Join(t.TempDir(), "ws-mcp")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/ws-mcp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	fx := newLockedMCPFixture(t, binary)
	assertDoLaunchPreview(t, fx, map[string]string{"exec.locked": `ws.exec.locked({cmd: CMD})`})
}

func assertDoLaunchPreview(t *testing.T, fx *hostedExecFixture, launches map[string]string) {
	t.Helper()
	size := wsdo.DefaultCallPayloadBytes + 1<<20
	cmd := strconv.Quote(fmt.Sprintf("yes 0123456789abcde | head -c %d", size))
	for name, launch := range launches {
		code := `const r = await ` + strings.ReplaceAll(launch, "CMD", cmd) + `;
return {len: r.length, id: /^exec_id: exec_\S+$/m.test(r), running: /^status: running$/m.test(r), exited: r.includes("status: exited 0"), bytes: r.includes("(stdout ` + strconv.Itoa(size) + `,")};`
		resp := runDo(t, fx.s, fx.key, code)
		if responseIsError(resp) {
			t.Fatalf("ws/do %s threw: %s", name, doResponseText(resp))
		}
		value, ok := doValue(t, resp).(map[string]any)
		// A loaded (-race) machine may outlast the synchronous window; a running
		// preview is still a non-failing launch result carrying its exec_id.
		completed := value["exited"] == true && value["bytes"] == true
		if !ok || value["id"] != true || !(completed || value["running"] == true) || value["len"].(float64) > 70000 {
			t.Fatalf("ws/do %s = %v, want exec_id, exit 0, stdout %d and a bounded preview", name, value, size)
		}
	}
}
