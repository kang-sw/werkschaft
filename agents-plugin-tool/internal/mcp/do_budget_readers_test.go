package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// Inner ws/do budget contract for the tools whose only opt-in is narrowing
// (git.search, rationale.query, session.list_user_commands, web.fetch): the
// whole payload up to the ceiling, otherwise a fail-closed error naming the
// size and the tool's narrowing arguments. Direct calls keep their caps.

// doBudgetCtx is the context a ws/do inner dispatch carries; max <= 0 selects
// the production ceiling.
func doBudgetCtx(max int) context.Context {
	return wsdo.WithCallBudget(context.Background(), wsdo.CallBudget{MaxPayloadBytes: max})
}

// assertCeilingError checks a fail-closed reply: an isError result naming the
// tool, the ceiling and every wanted fragment.
func assertCeilingError(t *testing.T, resp response, tool string, max int, wants ...string) {
	t.Helper()
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("%s over the ceiling returned %d bytes instead of failing closed", tool, len(text))
	}
	for _, want := range append([]string{tool + ": ", fmt.Sprintf("exceeds %d bytes", max), "nothing was returned"}, wants...) {
		if !strings.Contains(text, want) {
			t.Errorf("%s ceiling error lacks %q: %q", tool, want, text)
		}
	}
}

func TestDoGitSearchLosslessAndFailsClosed(t *testing.T) {
	f := newGitSearchFixture(t)
	t.Setenv("WS_MCP_ALLOWED_TOOLS", gitSearchTool+",do")
	line := strings.Repeat("x", 99) + "\n"
	mid := strings.Repeat(line, 1500) // 150 KB, past the 64 KiB direct cap
	mustWrite(t, f.repo, "mid.txt", mid)
	var huge strings.Builder
	for huge.Len() <= wsdo.DefaultCallPayloadBytes {
		huge.WriteString(line)
	}
	mustWrite(t, f.repo, "huge.txt", huge.String())
	runGit(t, f.repo, "add", "mid.txt", "huge.txt")
	runGit(t, f.repo, "commit", "-qm", "large")
	show := func(ctx context.Context, rev string) response {
		f.id++
		return f.s.handleGitSearch(ctx, json.RawMessage(fmt.Sprint(f.id)), map[string]any{
			"session_key": f.key, "repo": f.repo, "command": "show", "revisions": []any{rev},
		})
	}

	resp := show(doBudgetCtx(0), "HEAD:mid.txt")
	if text := doResponseText(resp); responseIsError(resp) || text != mid {
		t.Fatalf("inner git.search = %d bytes (error=%v), want the whole %d-byte blob", len(text), responseIsError(resp), len(mid))
	}
	// The same read from a script, asserted in the script.
	value, ok := doValue(t, runDo(t, f.s, f.key, `const r = ws.git.search({repo: `+fmt.Sprintf("%q", f.repo)+`, command: "show", revisions: ["HEAD:mid.txt"]});
return {len: r.length, cut: r.includes("[output truncated")};`)).(map[string]any)
	if !ok || value["len"] != float64(len(mid)) || value["cut"] != false {
		t.Fatalf("ws/do git.search = %v, want %d whole bytes", value, len(mid))
	}
	assertCeilingError(t, show(doBudgetCtx(0), "HEAD:huge.txt"), gitSearchTool, wsdo.DefaultCallPayloadBytes,
		"more than", "paths, revisions, or options such as --max-count=<n>")

	// Direct calls keep the 64 KiB cap and its notice.
	if got := f.mustSearch(t, map[string]any{"repo": f.repo, "command": "show", "revisions": []any{"HEAD:mid.txt"}}); !strings.Contains(got, "[output truncated at 64 KiB") || len(got) > gitSearchOutputCap+512 {
		t.Fatalf("direct git.search changed: %d bytes", len(got))
	}
}

// rationaleBudgetServer gives each ticket one decision in its own thread.
func rationaleBudgetServer(t *testing.T, n int, quote string) (*Server, string) {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	commitDated(t, root, "2026-01-01", "seed", map[string]string{"seed.txt": "seed"})
	for i := 0; i < n; i++ {
		mustWrite(t, root, fmt.Sprintf("ai-docs/tickets/todo/260701-feat-lossless-%02d.md", i), "---\ntitle: Lossless\n---\n# Lossless\n\n## Decisions\n- "+quote+"\n")
	}
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return server, key
}

func TestDoRationaleQueryLiftsByteBudgetAndTextCut(t *testing.T) {
	const width = 6000
	s, key := rationaleBudgetServer(t, 30, strings.Repeat("d", width)) // ~180 KB of record text
	value, ok := doValue(t, runDo(t, s, key, `const r = ws.rationale.query({detail: "full", limit: 100});
const texts = r.threads.flatMap(th => th.records.map(x => x.text));
const s = ws.rationale.query({detail: "full", limit: 100, format: "text"});
return {records: texts.length, min: Math.min(...texts.map(x => x.length)), truncated: r.truncated, omitted: r.omitted.join("|"), bytes: JSON.stringify(r).length, text: typeof s, footer: s.includes("by byte budget")};`)).(map[string]any)
	if !ok {
		t.Fatalf("ws/do result = %T, want object", value)
	}
	if value["records"] != float64(30) || value["min"] != float64(width) || value["truncated"] != false || value["omitted"] != "" {
		t.Fatalf("inner rationale.query = %v, want 30 whole %d-byte records", value, width)
	}
	if bytes, _ := value["bytes"].(float64); bytes <= 128<<10 {
		t.Fatalf("inner rationale.query JSON is %v bytes; the fixture must pass 128 KiB", value["bytes"])
	}
	if value["text"] != "string" || value["footer"] != false {
		t.Fatalf("inner text rationale.query = %v, want an unbudgeted string", value)
	}

	// Check the exact inner ceiling, including the JSON newline, and
	// require a narrowing error with no partial payload one byte below it.
	for _, format := range []string{"json", "text"} {
		// Handler calls receive numbers as decoded JSON values.
		args := map[string]any{"session_key": key, "detail": "full", "limit": float64(100), "format": format}
		read := func(max int) response {
			return s.handleRationaleQuery(doBudgetCtx(max), json.RawMessage("1"), args, nil)
		}
		whole := doResponseText(read(0))
		if len(whole) < 30*width || strings.Count(whole, strings.Repeat("d", width)) != 30 {
			t.Fatalf("%s expected 30 whole quotes, got %d bytes", format, len(whole))
		}
		if exact := read(len(whole)); responseIsError(exact) || doResponseText(exact) != whole {
			t.Fatalf("%s failed exact fit at %d bytes", format, len(whole))
		}
		max := len(whole) - 1
		over := read(max)
		assertCeilingError(t, over, "rationale.query", max, "limit, paths, or a narrower query")
		if strings.Contains(doResponseText(over), "260701-feat-lossless") || strings.Contains(doResponseText(over), "dddd") {
			t.Fatalf("%s leaked a partial payload", format)
		}

		// Direct full detail keeps the 32 KiB budget and the JSON text cut.
		direct := toolText(t, callToolOnce(t, s, 2, "rationale.query", args))
		checkRationaleTicketBudget(t, format, direct, 30, 30, 32768)
		if format == "json" {
			quote := decodeRationalePage(t, direct).Threads[0].Records[0].Text
			if len(quote) != 4096 || !strings.HasSuffix(quote, "…") {
				t.Fatalf("direct full JSON quote: %d bytes, want 4096 with ellipsis", len(quote))
			}
		}
	}
}

func TestDoUserCommandListLosslessAndFailsClosed(t *testing.T) {
	f := newUserCommandFixture(t)
	for i := 0; i < 18; i++ { // ~150 KB of cards
		if _, _, err := f.host.Register("lead", wsusercmd.Input{ID: fmt.Sprintf("card%02d", i), Label: "Card", Line: strings.Repeat("x", wsusercmd.MaxLine), Prompt: strings.Repeat("p", wsusercmd.MaxPrompt)}); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := f.host.Commands("lead")
	raw, _ := json.Marshal(all)
	if len(raw) <= 128<<10 {
		t.Fatalf("fixture is %d bytes; want over 128 KiB", len(raw))
	}
	value, ok := doValue(t, runDo(t, f.s, f.key, `const r = ws.session.list_user_commands();
return {array: Array.isArray(r), bytes: JSON.stringify(r).length, last: r[r.length - 1].id};`)).(map[string]any)
	if !ok || value["array"] != true || value["bytes"] != float64(len(raw)) || value["last"] != all[len(all)-1].ID {
		t.Fatalf("inner list = %v, want the whole %d-byte array", value, len(raw))
	}

	// The registry caps commands per scope far below 4 MiB, so a small
	// budget stands in for the ceiling; the list has no narrowing arguments.
	for _, args := range []map[string]any{{"format": "json"}, {}} {
		resp := f.s.handleUserCommandTool(doBudgetCtx(32<<10), json.RawMessage("1"), listUserCommandsTool, args)
		assertCeilingError(t, resp, listUserCommandsTool, 32<<10, "it has no chunking arguments")
	}
}

func TestDoWebFetchLosslessAndFailsClosed(t *testing.T) {
	t.Parallel()

	mid := strings.Repeat("가나다라abcd\n", 10000) // 160 KB
	huge := strings.Repeat("0123456789abcdef\n", (wsdo.DefaultCallPayloadBytes/17)+1024)
	fetchOpts, closeTarget := newTestPublicFetchTarget(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		body := mid
		if r.URL.Path == "/huge" {
			body = huge
		}
		_, _ = w.Write([]byte(body))
	})
	defer closeTarget()
	fetchOpts.MaxResponseBytes = 8 << 20 // let the raw download pass the ceiling
	s := NewServerWithOptions(ServerOptions{
		Root:          t.TempDir(),
		Version:       "test",
		Env:           []string{},
		Conversation:  "conv-werk",
		CallerBinding: stubCallerBinding{backend: wsagent.BackendWerk},
	})
	s.webFetchOpts = fetchOpts

	resp := s.callWebFetch(doBudgetCtx(0), json.RawMessage("1"), map[string]any{"url": "http://public.example/mid"})
	text := doResponseText(resp)
	if responseIsError(resp) || strings.Count(text, "가나다라abcd") != 10000 || strings.Contains(text, "bytes truncated") {
		t.Fatalf("inner web.fetch = %d bytes (error=%v), want the whole page", len(text), responseIsError(resp))
	}
	assertCeilingError(t, s.callWebFetch(doBudgetCtx(0), json.RawMessage("2"), map[string]any{"url": "http://public.example/huge"}),
		"web.fetch", wsdo.DefaultCallPayloadBytes, "it has no chunking arguments")

	// Direct calls keep the 48 KiB output cap.
	direct, failed, _ := invokeToolRaw(t, s, "web.fetch", map[string]any{"url": "http://public.example/mid"})
	if failed || len(direct) > 48<<10 || !strings.Contains(direct, "bytes truncated") {
		t.Fatalf("direct web.fetch changed: failed=%v %d bytes", failed, len(direct))
	}
}

func TestDoRationaleQueryCompactDefault(t *testing.T) {
	s, key := rationaleBudgetServer(t, 30, strings.Repeat("界", 2000))
	for _, format := range []string{"json", "text"} {
		// Measure the handler payload before ws/do parses JSON into an object.
		args := map[string]any{"session_key": key, "format": format}
		resp := s.handleRationaleQuery(doBudgetCtx(0), json.RawMessage("1"), args, nil)
		raw := doResponseText(resp)
		checkRationaleTicketBudget(t, format, raw, 30, 12, 4096)

		code := `return ws.rationale.query({format:"text"});`
		var want any = raw
		if format == "json" {
			code = `return ws.rationale.query({});`
			if err := json.Unmarshal([]byte(raw), &want); err != nil {
				t.Fatal(err)
			}
		}
		if got := doValue(t, runDo(t, s, key, code)); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s ws/do differs from compact response: %v", format, got)
		}
	}
}
