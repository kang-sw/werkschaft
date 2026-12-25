package mcp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Put one archived event in the inventory before StartDaemon opens the
// store. No hot copy exists that could satisfy an archive search by mistake.
func (f *boardRouteFixture) archive(t *testing.T) {
	t.Helper()
	dir := filepath.Join(f.dir, "audit-archive", f.lead)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(map[string]any{"t": "h", "v": 1, "session": f.lead, "state": map[string]any{"history": map[string]string{"generation": "older"}}}); err != nil {
		t.Fatal(err)
	}
	ev := wsaudit.Envelope{V: 1, ID: "archive-one", Seq: 1, Session: f.lead, At: at, Harness: wsagent.BackendClaude, Kind: wsaudit.KindToolResult, ModelSeen: true, Out: "boardproof archived " + f.key}
	if err := enc.Encode(map[string]any{"t": "e", "e": ev}); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("seg-%016d-%d-%032x.jsonl.gz", 1, at.UnixNano(), 1))
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *boardRouteFixture) history(t *testing.T, w *routedWorker) {
	t.Helper()
	audit := f.daemon.AuditStore()
	if audit == nil {
		t.Fatal("missing audit store")
	}
	if err := audit.WaitInventory(f.ctx); err != nil {
		t.Fatal(err)
	}
	ev := wsaudit.Envelope{V: 1, ID: "raw-two", Seq: 2, Session: f.lead, At: time.Now().UTC(), Harness: wsagent.BackendClaude, Kind: wsaudit.KindToolResult, ModelSeen: true, Out: "boardproof current " + f.key + " " + w.key}
	if err := audit.Append(f.ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := audit.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	ring := wslive.RingDir(wsdashboard.SessionDir(f.dir, f.lead))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: wslive.RingReply, Text: "boardproof retained " + f.key + " " + w.key}}); err != nil {
		t.Fatal(err)
	}
}

func (f *boardRouteFixture) startPublic(t *testing.T) (*routedWorker, *mcpResearchCall) {
	t.Helper()
	call := f.execute(t, f.ctx, executeArgs())
	start, ok := wstestutil.WaitSignalOr(t, "public executor launch", call.done, f.backend.started)
	if !ok {
		t.Fatalf("execute ended before dispatch: %+v", call.result)
	}
	wstestutil.WaitSignal(t, "public executor prompt", start.proc.inputSent)
	w := f.workerHello(t, start, false)
	w.request = w.latestRequest(t)
	f.waitPublicTurn(t, w)
	return w, call
}

// Send can signal the fake backend just before the runner records TurnOpen.
func (f *boardRouteFixture) waitPublicTurn(t *testing.T, w *routedWorker) {
	t.Helper()
	wstestutil.Wait(t, "open public board request", func() (bool, string) {
		rec, ok := f.host.RecordByReplyID(w.id)
		return ok && rec.TurnOpen && rec.BoardSidecarRequest == w.request, fmt.Sprintf("turn=%v request=%q", rec.TurnOpen, rec.BoardSidecarRequest)
	})
}

func (f *boardRouteFixture) finishPublic(t *testing.T, w *routedWorker, call *mcpResearchCall) {
	t.Helper()
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	text := mcpResearchText(t, call.await(t), false)
	// The executor's loose markdown is echoed verbatim in report; the
	// settlement fields around it stay exact.
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("public result is not JSON: %s (%v)", text, err)
	}
	plan, ok := got.Results["plan"]
	if got.Status != "noop" || got.RequestID != w.request || got.AgentID != "id:"+w.id ||
		got.Error != "" || got.BoardIndex != nil || len(got.Results) != 1 || !ok ||
		plan.Status != "noop" || plan.Error != "" || len(plan.IDs) != 0 || len(plan.Panels) != 0 || len(plan.Entries) != 0 {
		t.Fatalf("public result: %+v", got)
	}
	if got.Report != `{"plan":"noop"}` {
		t.Fatalf("public report = %q, want echoed loose markdown", got.Report)
	}
	f.awaitSettlement(t, w.executeWorker)
}

func checkBoardTranscriptsDenied(t *testing.T, s *Server, lead string) {
	t.Helper()
	names := sidecarListed(t, s)
	if names[transcriptReadTool] || names[transcriptSearchTool] {
		t.Errorf("stale discovery: %v", names)
	}
	for tool, args := range map[string]map[string]any{
		transcriptReadTool:   {"target": "id:" + lead, "source": "audit"},
		transcriptSearchTool: {"target": "id:" + lead, "query": "boardproof"},
	} {
		if !responseIsError(executeRPC(context.Background(), s, tool, args)) {
			t.Errorf("stale %s admitted", tool)
		}
	}
}

func checkBoardTranscriptCatalog(t *testing.T, s *Server, want bool) {
	t.Helper()
	key, entry, ok := s.connectionSessionEntry()
	block, _, _ := s.codeModeCatalog(key, entry, ok)
	for _, name := range []string{transcriptReadTool, transcriptSearchTool} {
		if strings.Contains(block, "ws."+name) != want {
			t.Fatalf("cached catalog %s visibility, want %v: %.500s", name, want, block)
		}
	}
}

func TestWhiteboardRouterTranscripts(t *testing.T) {
	for _, kind := range []string{"private", "public"} {
		t.Run(kind, func(t *testing.T) {
			f := newBoardRouteWithHistory(t, "sidecar-direct", true)
			other, err := f.host.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.host.SetWhiteboardSidecar(other.ID, true); err != nil {
				t.Fatal(err)
			}
			if _, err := f.host.SetUserMessagePreRouter(other.ID, true); err != nil {
				t.Fatal(err)
			}
			var w *routedWorker
			var call *mcpResearchCall
			if kind == "private" {
				w, _ = f.route(t, wsinbox.Entry{Parts: []string{"Which items are on this board?"}})
			} else {
				w, call = f.startPublic(t)
			}
			f.history(t, w)
			names := sidecarListed(t, w.Server)
			if !names[transcriptReadTool] || !names[transcriptSearchTool] {
				t.Fatalf("missing transcript discovery: %v", names)
			}
			checkBoardTranscriptCatalog(t, w.Server, true)
			target := "id:" + f.lead
			for _, tc := range []struct{ src, needle string }{{"audit", "archived"}, {"audit", "current"}, {"ring", "retained"}} {
				search := map[string]any{"target": target, "sources": []string{tc.src}, "query": "boardproof " + tc.needle, "format": "json"}
				raw := mcpResearchText(t, executeRPC(f.ctx, w.Server, transcriptSearchTool, search), false)
				var hits wsdashboard.TranscriptSearchResponse
				if err := json.Unmarshal([]byte(raw), &hits); err != nil || len(hits.Hits) != 1 || hits.Hits[0].Source != tc.src || !strings.Contains(hits.Hits[0].Snippet, tc.needle) {
					t.Fatalf("%s search: %s %v", tc.src, raw, err)
				}
				read := map[string]any{"target": target, "source": tc.src, "id": hits.Hits[0].ID}
				body := mcpResearchText(t, executeRPC(f.ctx, w.Server, transcriptReadTool, read), false)
				if !strings.Contains(body, "boardproof "+tc.needle) || strings.Contains(raw+body, f.key) || strings.Contains(raw+body, w.key) {
					t.Fatalf("lost %s evidence or exposed credentials", tc.needle)
				}
				for name, args := range map[string]map[string]any{transcriptSearchTool: search, transcriptReadTool: read} {
					args["target"] = "id:" + other.ID
					if !responseIsError(executeRPC(f.ctx, w.Server, name, args)) {
						t.Fatal("worker accessed unrelated opted-in Lead")
					}
					args["target"], args["session_key"] = target, f.key
					if !responseIsError(executeRPC(f.ctx, w.Server, name, args)) {
						t.Fatal("worker substituted Lead identity")
					}
				}
			}
			forged := w.hello
			forged.Conversation = other.ID
			checkBoardTranscriptsDenied(t, f.connectWorker(t, forged), f.lead)
			if kind == "private" {
				forged = w.hello
				forged.RouterExplore = false
				checkBoardTranscriptsDenied(t, f.connectWorker(t, forged), f.lead)
				w.proc.reply("Board checked.")
				f.settledCard(t, w)
			} else {
				policy, marker, markerNull := sidecarSQLState(t, w.sessions, w.key)
				if policy != f.key || markerNull || len(marker) == 0 {
					t.Fatalf("precondition sidecar marker policy=%q marker=%s null=%v", policy, marker, markerNull)
				}
				sessionTestExec(t, w.sessions, w.key, `UPDATE sessions SET board_sidecar = NULL WHERE key = ?`, w.key)
				checkBoardTranscriptsDenied(t, w.Server, f.lead)
				checkBoardTranscriptCatalog(t, w.Server, false)
				sessionTestExec(t, w.sessions, w.key, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, marker, w.key)
				if !sidecarListed(t, w.Server)[transcriptReadTool] {
					t.Fatal("restored marker ignored")
				}
				if err := f.host.BindBoardSidecar(f.key, w.key, "replacement-child-key"); err != nil {
					t.Fatal(err)
				}
				checkBoardTranscriptsDenied(t, w.Server, f.lead)
				if err := f.host.BindBoardSidecar(f.key, "replacement-child-key", w.key); err != nil {
					t.Fatal(err)
				}
				f.finishPublic(t, w, call)
			}
			checkBoardTranscriptsDenied(t, w.Server, f.lead)
			checkBoardTranscriptCatalog(t, w.Server, false)
			checkBoardTranscriptsDenied(t, f.connectWorker(t, w.hello), f.lead)
		})
	}
}

func TestWhiteboardRouterReuse(t *testing.T) {
	f := newBoardRouteFixture(t, "sidecar-direct")
	writer, call := f.startPublic(t)
	f.finishPublic(t, writer, call)
	checkBoardTranscriptsDenied(t, writer.Server, f.lead)

	call = f.execute(t, f.ctx, executeArgs())
	writer.next(t)
	f.waitPublicTurn(t, writer)
	if names := sidecarListed(t, writer.Server); !names[transcriptReadTool] || !names["whiteboard.update"] {
		t.Fatalf("reused worker tools: %v", names)
	}
	// Resolve the ordinary caller's board once, as dispatch would. Retain
	// the rewrite across settlement to exercise a late writer at Apply.
	key, entry, ok := writer.connectionSessionEntry()
	board, refusal := writer.sessionToolAccess("whiteboard.update", key, entry)
	if !ok || refusal != "" || board == nil || board.boardKey != f.key {
		t.Fatalf("public writer: %s", refusal)
	}
	update := func(id, label string) response {
		return writer.handleWhiteboardUpdate(json.RawMessage("1"), map[string]any{"session_key": board.boardKey, "commands": "intent " + id + " " + label + "\n" + executeCommands}, board)
	}
	mcpResearchText(t, update(writer.request, "plan"), false)
	writer.proc.reply(`{"plan":"done"}`)
	got := executeResult(t, call.await(t), false)
	if got.Status != "completed" || got.RequestID != writer.request || got.AgentID != "id:"+writer.id || !slices.Equal(got.Results["plan"].IDs, []int{41}) {
		t.Fatalf("reused public result: %+v", got)
	}
	f.awaitSettlement(t, writer.executeWorker)

	private, _ := f.route(t, wsinbox.Entry{Parts: []string{"List open checks on the whiteboard."}})
	checkBoardTranscriptsDenied(t, writer.Server, f.lead)
	before := f.boards.Revision(f.root, f.key)
	if text := mcpResearchText(t, update(private.request, "board"), true); !strings.Contains(text, "no longer active") {
		t.Fatalf("late writer: %s", text)
	}
	if f.boards.Revision(f.root, f.key) != before {
		t.Fatal("public worker wrote through private reservation")
	}
	text := mcpResearchText(t, executeRPC(f.ctx, private.Server, "whiteboard.query", map[string]any{}), false)
	if !strings.Contains(text, "First") {
		t.Fatal("private worker did not see public commit")
	}
	private.proc.reply("First is open.")
	f.settledCard(t, private)
	if rec, ok := f.host.RecordByReplyID(f.lead); !ok || rec.BoardSidecarKey != writer.key {
		t.Fatal("private route replaced persistent executor")
	}
	wstestutil.Wait(t, "release Lead for sidecar disable", func() (bool, string) {
		state, err := f.host.SetWhiteboardSidecar(f.lead, false)
		return err == nil && !state.WhiteboardSidecar, fmt.Sprint(err)
	})
	checkBoardTranscriptsDenied(t, writer.Server, f.lead)
	if names := sidecarListed(t, writer.Server); names["whiteboard.update"] || names["whiteboard.query"] {
		t.Fatalf("disabled board catalog: %v", names)
	}
	if !responseIsError(executeRPC(f.ctx, f.server, whiteboardExecuteTool, executeArgs())) || len(f.backend.snapshot()) != 2 {
		t.Fatal("disabled session admitted execute or woke Lead")
	}
}
