package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type boardDecisionPool string

func (boardDecisionPool) SupportsHarness(string) bool { return true }
func (p boardDecisionPool) Execute(context.Context, wsagent.EphemeralRequest) (string, error) {
	return fmt.Sprintf(`{"route":%q,"confidence":"high","mixed":false,"lead_delivery":"follow_up"}`, string(p)), nil
}

type boardRouteFixture struct {
	*executeRecovery
	daemon      *wsdashboard.Daemon
	lead, inbox string
	ctx         context.Context
}

// Reopen a real opted-in Lead under dashboard ownership. Both worker kinds
// use the HTTP token path, even though only the model process is scripted.
func newBoardRouteFixture(t *testing.T, target string) *boardRouteFixture {
	t.Helper()
	return newBoardRouteWithHistory(t, target, false)
}

func newBoardRouteWithHistory(t *testing.T, target string, archive bool) *boardRouteFixture {
	t.Helper()
	base := newExecuteRecovery(t)
	base.host.Close()
	base.closeStores()
	ctx, _ := wstestutil.WaitContext(t)
	f := &boardRouteFixture{executeRecovery: base, lead: wsmailbox.ReplyID(base.key), ctx: ctx}
	f.boards = NewWhiteboardStores(f.dir, nil)
	t.Cleanup(func() {
		drainMCPBackground(t)
		if err := f.boards.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := wsmailbox.ClosePersistent(); err != nil {
			t.Error(err)
		}
	})
	reg := f.opts.Backends[wsagent.BackendClaude]
	reg.Backend, reg.WorkerHTTPMCP = executeLeadBackend{f.backend}, true
	f.opts.Backends[wsagent.BackendClaude] = reg
	keys := NewAgentKeyStore(f.boards)
	f.opts.Keys, f.opts.LeadKeys, f.opts.Holders = keys, keys, lifecycleHolders{}
	f.opts.WhiteboardRevision = f.boards.Revision
	f.opts.BoardRouter = f.boards
	f.opts.RouterBoardIndex = f.boards
	f.opts.ReserveWhiteboardSidecarChange = f.boards.ReserveWhiteboardSidecarChange
	r := wsagent.NewRunner(f.opts)
	f.host = &exploreTestHost{Runner: r}
	var err error
	if archive {
		f.archive(t)
	}
	f.daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.dir, Home: f.opts.ExplicitHome, Agents: r, ScratchCapture: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.daemon.Close)
	if err := r.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWhiteboardOnly(f.lead, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetUserMessagePreRouter(f.lead, true); err != nil {
		t.Fatal(err)
	}
	f.server = NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: wsagent.BackendClaude, BoardOwner: true, Boards: f.boards,
		Conversation: f.lead, Agents: r, RecordReader: r, CallerBinding: r,
		Env: append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+f.key),
	})
	t.Cleanup(func() { f.server.Close(); joinDashboardNudges(t, f.server) })
	f.server.whiteboardExecuteTimer = f.clock.timer
	f.inbox, err = f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	r.SetUserRouter(boardDecisionPool(target), nil)
	return f
}

func (f *boardRouteFixture) connectWorker(t *testing.T, h wsdashboard.ProxyHello) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", BoardOwner: true, Boards: f.boards,
		Harness: h.Harness, Env: append(os.Environ(), EnvFromMap(h.Env)...), Conversation: h.Conversation,
		RouterExplore: h.RouterExplore, ExecCutover: h.ExecCutover, NativeReadsRemoved: h.NativeReadsRemoved,
		CallerBinding: f.host.Runner, RecordReader: f.host.Runner, Live: f.daemon,
		SessionRecords: f.boards.sessionRecords()})
	t.Cleanup(s.Close)
	return s
}

type routedWorker struct {
	*executeWorker
	hello wsdashboard.ProxyHello
	void  <-chan struct{}
}

func (f *boardRouteFixture) workerHello(t *testing.T, start mcpResearchStart, private bool) *routedWorker {
	t.Helper()
	session := start.spec.MCPSession
	if session == nil || session.Token == "" {
		t.Fatal("executor did not start with a worker token")
	}
	session.Started(nil, 123)
	h, void, ok := f.host.ResolveMCPToken(session.Token)
	key := h.Env[wsagent.EnvAgentSessionKey]
	if !ok || key == "" || h.RouterExplore != private || h.Conversation != wsmailbox.ReplyID(key) {
		t.Fatal("bad executor hello")
	}
	return &routedWorker{
		executeWorker: &executeWorker{Server: f.connectWorker(t, h), mcpResearchStart: start, key: key, id: h.Conversation},
		hello:         h, void: void,
	}
}

// The actor pin may legitimately decline between selects. Retry classification
// with the same unpublished record, outside PageInput's lock. CommitBoard runs
// just once, so a declined attempt cannot put a duplicate in the Lead inbox.
func (f *boardRouteFixture) route(t *testing.T, e wsinbox.Entry) (*routedWorker, wsinbox.Record) {
	t.Helper()
	e.User, e.Operator = true, true
	m, err := wsinbox.StageMessage(e, time.UnixMilli(1761200000123), false)
	if err != nil {
		t.Fatal(err)
	}
	var accepted wsdashboard.PageRoute
	id, routed, err := m.CommitBoard(f.inbox, true, func(rec wsinbox.Record) bool {
		wstestutil.Wait(t, "idle Lead accepts board request", func() (bool, string) {
			route := f.host.ClassifyPageInput(f.ctx, f.lead, rec.Entry)
			if route == nil {
				return false, "board target unavailable"
			}
			admit := route.Admit
			if m.Journaled() {
				admit = route.(wsdashboard.BoardPageRoute).AdmitBoard
			}
			err := f.host.PageInput(f.lead, func() bool {
				if admit(rec) {
					accepted = route
				}
				return false
			})
			if err != nil {
				t.Fatal(err)
			}
			return accepted != nil, "actor declined pin"
		})
		return true
	})
	if err != nil || !routed {
		t.Fatalf("route: %v %v", routed, err)
	}
	cards := f.host.RouterHistory(f.lead).Cards
	if len(cards) != 1 || cards[0].ID != id || cards[0].Status != "running" || cards[0].Agent != "whiteboard-executor" {
		t.Fatalf("T1: %+v", cards)
	}
	accepted.Start()
	var start mcpResearchStart
	wstestutil.Wait(t, "executor launch", func() (bool, string) {
		select {
		case start = <-f.backend.started:
			return true, ""
		default:
			card := f.host.RouterHistory(f.lead).Cards[0]
			if card.Status != "running" {
				t.Fatalf("launch failed: %+v", card)
			}
			return false, card.Status
		}
	})
	wstestutil.WaitSignal(t, "executor intent", start.proc.inputSent)
	w := f.workerHello(t, start, true)
	instructions, frame, ok := strings.Cut(start.proc.sent()[0], "\n\nrequest_id ")
	if !ok || !strings.Contains(instructions, "## Request scope") {
		t.Fatal("missing private request frame")
	}
	// The private prompt is sliced from the shipped executor prompt at its
	// Dispatch/End headings; lost anchors silently change the slice.
	for _, want := range []string{
		"## Dispatch and updates",
		"## End of dispatch",
		"Confirm mutable status or uncertain wording",
		"you own presentation",
		"never alter facts",
		"self-heal `<ws:view>` render errors",
		"begin_user_inputs",
		"keep `<wb:reply>` to 1–2 short sentences",
		"even if a lead intent loosely writes `\"reply\"`",
		"never resend/rewrite/duplicate to clear",
		"Author unsent content panel-first.",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("private prompt lost shipped executor text %q", want)
		}
	}
	if strings.Contains(instructions, "Reuse remembered board context across dispatches, and confirm") {
		t.Fatal("private prompt retained persistent-executor lifetime wording")
	}
	// The no-commit query-confirmation rule survives the private slice with
	// query-only wording; the private prompt bans whiteboard.explore.
	const noCommitRule = "Before ending a dispatch with no committed change, confirm current board state with at least one "
	// Direct-answer routes (no checkpoint) replace the End section entirely.
	_, ruleTail, hasRule := strings.Cut(instructions, noCommitRule)
	if direct := strings.Contains(instructions, "Give the user a direct answer"); direct == hasRule {
		t.Fatalf("no-commit rule present=%v on direct-answer route=%v", hasRule, direct)
	}
	if hasRule {
		rule, _, _ := strings.Cut(ruleTail, "\n")
		if !strings.Contains(rule, "whiteboard.query") || strings.Contains(rule, "explore") {
			t.Fatalf("private no-commit rule must be query-only: %q", rule)
		}
	}
	// The public executor's self-compaction timing rule lives in its
	// Surface section, before the Dispatch slice the private prompt
	// keeps; a private worker is always busy and must never compact.
	for _, banned := range []string{
		"On a standalone compaction reminder between dispatches",
		"make it the final tool call after all `whiteboard.update` writes",
		"Never compact mid-intent",
		"`compact`, plus owning lead",
	} {
		if strings.Contains(instructions, banned) {
			t.Fatalf("private prompt retained public compaction timing instruction %q", banned)
		}
	}
	if strings.Contains(instructions, "only a plain JSON object") {
		t.Fatal("private prompt retained strict-report wording")
	}
	if got := w.Server.preferDiagramKey(w.key); got != f.key {
		t.Fatalf("private executor diagram key = %q, want boardKey %q", got, f.key)
	}
	w.request = verifyLiteralIntentPrompt(t, "request_id "+frame, []string{"board"}, map[string]string{"board": m.Entry().Text()})
	return w, wsinbox.Record{Name: id + ".json", Entry: m.Entry()}
}

func (w *routedWorker) apply(commands string) response {
	return executeRPC(context.Background(), w.Server, "whiteboard.update", map[string]any{"commands": "intent " + w.request + " board\n" + commands})
}

func (f *boardRouteFixture) settledCard(t *testing.T, w *routedWorker) wsdashboard.RouterCard {
	t.Helper()
	wstestutil.WaitSignal(t, "private worker token retired", w.void)
	var card wsdashboard.RouterCard
	wstestutil.Wait(t, "board settlement and release", func() (bool, string) {
		card = f.host.RouterHistory(f.lead).Cards[0]
		f.boards.mu.Lock()
		defer f.boards.mu.Unlock()
		return card.Status != "running" && f.boards.executions[f.key] == nil, card.Status
	})
	// Dismissal follows the terminal status but precedes release; read again.
	card = f.host.RouterHistory(f.lead).Cards[0]
	if names := sidecarListed(t, w.Server); len(names) != 0 {
		t.Fatalf("retired catalog: %v", names)
	}
	if _, _, ok := f.host.ResolveMCPToken(w.spec.MCPSession.Token); ok {
		t.Fatal("token survived settlement")
	}
	return card
}

func (f *boardRouteFixture) entries(t *testing.T) []wswhiteboard.Entry {
	t.Helper()
	return inputEntries(t, &whiteboardFixture{s: f.server, key: f.key, root: f.root})
}

func TestWhiteboardRouterPre(t *testing.T) {
	for _, status := range []string{"completed", "noop", "partial", "refused", "failed", "interrupted"} {
		t.Run(status, func(t *testing.T) {
			f := newBoardRouteFixture(t, "sidecar-pre")
			const question = "Record the design decision."
			w, original := f.route(t, wsinbox.Entry{Parts: []string{question}, WhiteboardFirst: true, Chips: []wsinbox.Chip{{ID: "1", Answer: "a"}}})
			// Checkpoint routes retain the shipped loose-Markdown return.
			prompt := w.proc.sent()[0]
			for _, want := range []string{
				"`## Changes` — brief summary",
				"`## Editorial Notes` — optional",
				"`## Issues` — optional",
				"Record only explicit answers and requested mechanical board updates.",
			} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("checkpoint prompt lost %q", want)
				}
			}
			if !sidecarListed(t, w.Server)["whiteboard.update"] {
				t.Fatal("executor lacks update")
			}
			if status == "completed" {
				// The Explore attachment relation never extends to a board executor.
				if _, ok := f.host.RouterExploreLead(w.id, w.key); ok || w.Server.routerExploreAttachmentLead(w.key) != "" {
					t.Fatal("board executor gained the explorer attachment relation")
				}
				path := filepath.Join(f.inbox, "attachments", routerAttachmentText)
				fsCacheGuardWrite(t, path, routerAttachmentSecret)
				if text, failed := rigStudioCallTool(t, w.Server, "fs.read", map[string]any{"path": path}); !failed || strings.Contains(text, routerAttachmentSecret) {
					t.Fatalf("board executor read a Lead attachment: %s", text)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if got := executeResult(t, executeRPC(f.ctx, f.server, whiteboardExecuteTool, executeArgs()), true); !strings.Contains(got.Error, "busy") {
				t.Fatal(got)
			}
			if _, err := f.host.SetWhiteboardSidecar(f.lead, false); err == nil {
				t.Fatal("settings stole active reservation")
			}
			var more []wsinbox.Record
			if status == "partial" {
				m, err := wsinbox.StageMessage(wsinbox.Entry{User: true, Chips: []wsinbox.Chip{{ID: "99", Answer: "b"}}}, time.UnixMilli(original.Entry.SentAt+1234), true)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.host.PageInput(f.lead, func() bool {
					id, _, err := m.CommitBoard(f.inbox, true, nil)
					if err != nil {
						t.Fatal(err)
					}
					more = append(more, wsinbox.Record{Name: id + ".json", Entry: m.Entry()})
					return true
				}); err != nil {
					t.Fatal(err)
				}
			}
			if status == "refused" {
				mcpResearchText(t, w.apply(`<wb:patch id="99" status="invalid"/>`), true)
			}
			committed := status == "completed" || status == "partial" || status == "interrupted"
			if committed {
				mcpResearchText(t, w.apply(`<wb:topic name="design"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`), false)
				commands := `<wb:answer id="1" value="a">A</wb:answer>`
				if status == "partial" {
					commands += `<wb:patch id="1" status="invalid"/>`
				}
				mcpResearchText(t, w.apply(commands), status == "partial")
				entries := f.entries(t)
				if len(entries) < 2 {
					t.Fatalf("missing committed board prefix: %+v", entries)
				}
				stamps := stampList(t, entries[0])
				if entries[0].InputsFloor != original.ID() || len(stamps) != 1 ||
					stamps[0].InboxID != original.ID() || stamps[0].SentAt != original.Entry.SentAt ||
					!slices.Equal(stamps[0].ChipIDs, []string{"1"}) || stamps[0].Excerpt != question {
					t.Fatalf("wrong floor or origin: %+v, stamps=%+v", entries[0], stamps)
				}
				answer := entries[len(entries)-1]
				if answer.ItemID != 1 || answer.AnswerSentAt != original.Entry.Chips[0].SentAt || answer.AnswerSentAt == 0 || answer.Inputs != nil {
					t.Fatalf("wrong answer provenance: %+v", answer)
				}
				raw, err := os.ReadFile(filepath.Join(f.inbox, ".router-forward-"+original.ID()))
				var saved wsinbox.Entry
				if err != nil || json.Unmarshal(raw, &saved) != nil ||
					!strings.Contains(saved.Text(), "request_id: "+original.ID()) ||
					!strings.Contains(saved.Text(), "board: partial (01)") || strings.Contains(saved.Text(), w.request) {
					t.Fatalf("missing durable commit checkpoint: %s %v", raw, err)
				}
			}
			before := f.boards.Revision(f.root, f.key)
			if len(f.backend.snapshot()) != 1 {
				t.Fatal("Lead started before settlement")
			}
			wantStatus := status
			switch status {
			case "failed":
				w.proc.events <- wsagent.Event{TurnEnd: true, ModelFailure: "executor refused"}
			case "refused":
				wantStatus = "failed"
				w.proc.reply("Could not record it.")
			case "interrupted":
				wantStatus = "partial"
				w.interrupt()
			default:
				// Loose Markdown settles the private checkpoint from observed
				// commits; the prose itself never enters the durable record.
				w.proc.reply("Recorded.\n## Changes\n- Recorded the design decision.")
			}
			card := f.settledCard(t, w)
			if !strings.Contains(card.Answer, "status: "+wantStatus+"\nrequest_id: "+original.ID()) ||
				!strings.Contains(card.Answer, "board: "+wantStatus) || strings.Contains(card.Answer, w.request) ||
				strings.Contains(card.Answer, "report:") || strings.Contains(card.Answer, "## Changes") ||
				committed && !strings.Contains(card.Answer, "(01)") ||
				status == "interrupted" && !strings.Contains(card.Answer, "executor turn interrupted") {
				t.Fatalf("T2: %+v", card)
			}
			if card.Dismissed != (status == "completed" || status == "noop") {
				t.Fatalf("dismissal of %s card: %+v", status, card)
			}
			lead := f.process(t)
			body := lead.proc.sent()[0]
			original.Entry.Parts = append(original.Entry.Parts, "[sidecar-pre "+original.ID()+" "+card.Answer+"]")
			want := append([]wsinbox.Record{original}, more...)
			wstestutil.Wait(t, "Lead accepts original inbox IDs", func() (bool, string) {
				drained, err := wsinbox.Drained(f.inbox)
				return err == nil && reflect.DeepEqual(drained, want), fmt.Sprintf("%+v %v", drained, err)
			})
			for _, rec := range want {
				if strings.Count(body, rec.Entry.Text()) != 1 {
					t.Fatalf("missing or repeated %s in %s", rec.ID(), body)
				}
			}
			if lead.spec.Lead == nil || strings.Count(body, question) != 1 || strings.Count(body, card.Answer) != 1 ||
				strings.Contains(body, w.request) || f.boards.Revision(f.root, f.key) != before || len(f.backend.snapshot()) != 2 {
				t.Fatalf("replayed decision or board change: %s", body)
			}
			if n, err := wsinbox.RecoverRouterForwards(f.inbox); err != nil || n != 0 {
				t.Fatalf("duplicate forward: %d %v", n, err)
			}
		})
	}
}

func TestWhiteboardRouterDirect(t *testing.T) {
	for _, mode := range []string{"read", "oversized", "housekeeping"} {
		t.Run(mode, func(t *testing.T) {
			f := newBoardRouteFixture(t, "sidecar-direct")
			query := "What is on the whiteboard?"
			writable := mode == "housekeeping"
			if writable {
				query = "Clean up board formatting only."
			}
			w, rec := f.route(t, wsinbox.Entry{Parts: []string{query}})
			// Direct routes cut at End of dispatch: verbatim direct answer, no
			// dispatched-turn report template, and the mode's request scope.
			prompt := w.proc.sent()[0]
			wantScope := "This request is read-only. Never call whiteboard.update."
			if writable {
				wantScope = "Make only the requested formatting changes. Never decide, answer or close an item."
			}
			for _, want := range []string{
				"Give the user a direct answer with citations to the evidence.",
				"Omit JSON and status-only replies such as noop.",
				wantScope,
			} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("direct prompt lost %q", want)
				}
			}
			if strings.Contains(prompt, "`## Changes` — brief summary") {
				t.Fatal("direct prompt retained dispatched-turn report template")
			}
			names := sidecarListed(t, w.Server)
			if !names["whiteboard.query"] || !names["playbook.read"] || names["whiteboard.update"] != writable || names[whiteboardExploreTool] || names["mailbox.send"] {
				t.Fatalf("tools: %v", names)
			}
			// Authenticated private-router read: omit session_key (dispatch
			// fills it from this connection; w.rpc would mask that path).
			// The ephemeral router key holds no session override, so set
			// both knobs on the board parent: diagram must inherit from the
			// parent, while caller-local emoji must not (the public-executor
			// fixture covers the caller-emoji-on side). Lead-only blocks are
			// omitted whole; shared grammar plus the appended command
			// syntax remain; ws-view and recipes come from whiteboard-views.
			setRouterSession := func(key, item, value string) {
				t.Helper()
				res := f.server.sessionResolver(key, builtinConfigDefaults())
				if err := res.Set(item, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
					t.Fatalf("set %s for %q: %v", item, key, err)
				}
			}
			setRouterSession(f.key, wsconfig.ItemWorkflowPreferDiagram, "on")
			setRouterSession(f.key, wsconfig.ItemWorkflowWhiteboardLogEmoji, "on")
			wbBody := mcpResearchText(t, executeRPC(f.ctx, w.Server, "playbook.read", map[string]any{"name": "whiteboard"}), false)
			assertWhiteboardGuardSamples(t, "private-router read", wbBody, false, false)
			if n := strings.Count(wbBody, "## Command syntax"); n != 1 {
				t.Fatalf("private-router read command syntax sections = %d, want 1", n)
			}
			if !strings.Contains(wbBody, preferDiagramRule) || strings.Contains(wbBody, whiteboardLogEmojiRule) {
				t.Fatal("private-router read must inherit parent diagram but not parent emoji")
			}
			// The private router passes routerExploreRefusal's playbook.read
			// name gate for both names and gets the split views read.
			viewsRes := executeRPC(f.ctx, w.Server, "playbook.read", map[string]any{"name": whiteboardViewsPlaybookName})
			assertViewsSplit(t, "private-router", wbBody, mcpResearchText(t, viewsRes, false))
			assertSidecarReadsUnderHostCap(t, "private-router", wbBody, viewsRes)
			for _, name := range []string{"workflow_manual", "lead-ticket"} {
				refused := executeRPC(f.ctx, w.Server, "playbook.read", map[string]any{"name": name})
				if !responseIsError(refused) || !strings.Contains(doResponseText(refused), "tool unavailable to this read-only exploration worker") {
					t.Fatalf("private router admitted playbook.read(%q): %s", name, doResponseText(refused))
				}
			}
			mcpResearchText(t, executeRPC(f.ctx, w.Server, "whiteboard.query", map[string]any{}), false)
			const command = `<wb:topic name="design"><wb:panel name="plan" title="Steps">Formatted plan</wb:panel></wb:topic>`
			if writable {
				mcpResearchText(t, w.apply(command), false)
				if entry := f.entries(t)[0]; entry.InputsFloor != rec.ID() || entry.PanelID == "" {
					t.Fatalf("formatting update: %+v", entry)
				}
			} else {
				before := f.boards.Revision(f.root, f.key)
				if !responseIsError(w.apply(command)) {
					t.Fatal("read-only RPC wrote the board")
				}
				// Bypass discovery and dispatch. The very last check under
				// the board slot lock must reject an otherwise valid intent.
				w.refuseLiveApply(t, f.key, w.request, command, "read-only")
				if f.boards.Revision(f.root, f.key) != before {
					t.Fatal("read-only request changed the board")
				}
			}
			answer := "Design notes.\nSee plan.go:42 and https://example.org/plan."
			if mode == "oversized" {
				answer += "\n" + strings.Repeat("z", 9<<10) + "tail retained in history"
			}
			w.proc.reply(answer)
			card := f.settledCard(t, w)
			if card.Status != wsagent.TurnDone || card.Answer != answer || !slices.Equal(card.Citations, []string{"plan.go:42", "https://example.org/plan"}) || len(f.backend.snapshot()) != 1 {
				t.Fatalf("direct answer bytes=%d, citations=%v, starts=%d", len(card.Answer), card.Citations, len(f.backend.snapshot()))
			}
			if _, err := f.host.Send(f.lead, "Use that evidence."); err != nil {
				t.Fatal(err)
			}
			lead := f.process(t)
			body := lead.proc.sent()[0]
			for _, want := range []string{
				"T1 [" + rec.ID() + "]", "T2 [" + rec.ID() + "] whiteboard-executor", query,
				"Response:\n" + answer[:min(len(answer), 6<<10)] + "\n",
				"Citation: plan.go:42", "Citation: https://example.org/plan", "Use that evidence.",
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("missing passive handoff %.100q in %.480q", want, body)
				}
			}
			if strings.Contains(body, "tail retained") || strings.Contains(body, "router history ID "+rec.ID()) != (mode == "oversized") || strings.Contains(body, w.request) {
				t.Fatal("bad excerpt or private intent leaked")
			}
		})
	}
}

// Model a writer that already obtained the owner rewrite before the live
// admission check. No caller-supplied key goes through tools/call.
func (w *routedWorker) refuseLiveApply(t *testing.T, owner, request, command, reason string) {
	t.Helper()
	board := &subleadBoard{callerKey: w.key, boardKey: owner, sidecar: true}
	res := w.handleWhiteboardUpdate(json.RawMessage("1"), map[string]any{"session_key": owner, "commands": "intent " + request + " board\n" + command}, board)
	if text := mcpResearchText(t, res, true); !strings.Contains(text, reason) {
		t.Fatalf("unexpected refusal: %s", text)
	}
}

// A real bound EXCLUSIVE sessions.db is shared by the router boards, lead
// server and runner key store. Transcript authority must follow fresh SQL
// marker/policy evidence and the live binding, including after revocation,
// failed transfer and restoration.
func TestWhiteboardSidecarRouterTranscriptBinding(t *testing.T) {
	f := newBoardRouteWithHistory(t, "sidecar-direct", true)
	records := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, records.Close)
	if err := records.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	f.boards.ShareSessionRecords(records)
	f.server.sessions.records = records
	if keys, ok := f.opts.Keys.(*AgentKeyStore); ok {
		keys.ShareSessionRecords(records)
	}
	if keys, ok := f.opts.LeadKeys.(*AgentKeyStore); ok {
		keys.ShareSessionRecords(records)
	}

	w, call := f.startPublic(t)
	if !f.boards.BoundBoardSidecar(f.key, w.key) {
		t.Fatal("bound public executor has no SQL proof")
	}
	if names := sidecarListed(t, w.Server); !names[transcriptReadTool] || !names[transcriptSearchTool] {
		t.Fatalf("missing transcript discovery: %v", names)
	}
	checkBoardTranscriptCatalog(t, w.Server, true)
	f.history(t, w)
	search := map[string]any{"target": "id:" + f.lead, "sources": []string{"audit"}, "query": "boardproof current", "format": "json"}
	raw := mcpResearchText(t, executeRPC(f.ctx, w.Server, transcriptSearchTool, search), false)
	var hits wsdashboard.TranscriptSearchResponse
	if err := json.Unmarshal([]byte(raw), &hits); err != nil || len(hits.Hits) != 1 {
		t.Fatalf("bound transcript search = %s (%v)", raw, err)
	}

	policy, marker, markerNull := sidecarSQLState(t, f.server.sessions, w.key)
	if policy != f.key || markerNull {
		t.Fatalf("bound sidecar SQL state policy=%q marker=%s null=%v", policy, marker, markerNull)
	}

	// Revoking the SQL policy denies transcript access and the cached catalog.
	sessionTestExec(t, f.server.sessions, w.key, `UPDATE sessions SET policy_parent = '' WHERE key = ?`, w.key)
	if f.boards.BoundBoardSidecar(f.key, w.key) {
		t.Fatal("revoked policy still bound")
	}
	checkBoardTranscriptsDenied(t, w.Server, f.lead)
	checkBoardTranscriptCatalog(t, w.Server, false)

	// Restoring the SQL policy restores bound transcript authority.
	sessionTestExec(t, f.server.sessions, w.key, `UPDATE sessions SET policy_parent = ? WHERE key = ?`, policy, w.key)
	if !f.boards.BoundBoardSidecar(f.key, w.key) {
		t.Fatal("restored policy not bound")
	}
	if !sidecarListed(t, w.Server)[transcriptReadTool] {
		t.Fatal("restored policy ignored by discovery")
	}
	checkBoardTranscriptCatalog(t, w.Server, true)

	// A malformed marker revokes proof and denies binding transfer authority.
	sessionTestExec(t, f.server.sessions, w.key, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{malformed`), w.key)
	if f.boards.BoundBoardSidecar(f.key, w.key) {
		t.Fatal("malformed marker still bound")
	}
	checkBoardTranscriptsDenied(t, w.Server, f.lead)
	checkBoardTranscriptCatalog(t, w.Server, false)
	if err := f.host.BindBoardSidecar(f.key, w.key, "replacement-child-key"); err != nil {
		t.Fatal(err)
	}
	checkBoardTranscriptsDenied(t, w.Server, f.lead)
	checkBoardTranscriptCatalog(t, w.Server, false)
	if err := f.host.BindBoardSidecar(f.key, "replacement-child-key", w.key); err != nil {
		t.Fatal(err)
	}
	checkBoardTranscriptsDenied(t, w.Server, f.lead)
	checkBoardTranscriptCatalog(t, w.Server, false)

	// Restoring the immutable SQL marker restores transcript authority.
	sessionTestExec(t, f.server.sessions, w.key, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, marker, w.key)
	if !f.boards.BoundBoardSidecar(f.key, w.key) {
		t.Fatal("restored marker not bound")
	}
	if !sidecarListed(t, w.Server)[transcriptReadTool] || !sidecarListed(t, w.Server)[transcriptSearchTool] {
		t.Fatal("restored marker ignored by discovery")
	}
	checkBoardTranscriptCatalog(t, w.Server, true)
	raw = mcpResearchText(t, executeRPC(f.ctx, w.Server, transcriptSearchTool, search), false)
	hits = wsdashboard.TranscriptSearchResponse{}
	if err := json.Unmarshal([]byte(raw), &hits); err != nil || len(hits.Hits) != 1 {
		t.Fatalf("restored transcript search = %s (%v)", raw, err)
	}
	f.finishPublic(t, w, call)
}

func TestBoardRouteExecutionFinishClean(t *testing.T) {
	newRoute := func(t *testing.T, checkpoint func(string) error) *boardRouteExecution {
		t.Helper()
		p, _, _, err := parseBoardExecution("board-key", map[string]any{
			"intents": map[string]any{routerIntent: "Record the answer."}})
		if err != nil {
			t.Fatal(err)
		}
		route := &boardRouteExecution{stores: &WhiteboardStores{}, p: p, checkpoint: checkpoint}
		p.route = route
		return route
	}
	commit := func(p *boardExecution) {
		p.items[routerIntent].observe(wswhiteboard.Outcome{IDs: []int{1}}, true, nil, nil)
	}
	refuse := func(p *boardExecution) {
		p.items[routerIntent].observe(wswhiteboard.Outcome{}, false, []string{"refused"}, errWhiteboardRefused)
	}
	storageError := func(p *boardExecution) {
		p.items[routerIntent].observe(wswhiteboard.Outcome{}, false, nil, errors.New("disk full"))
	}
	done := wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Handled."}
	cases := []struct {
		name   string
		setup  []func(*boardExecution)
		turn   wsagent.TurnResult
		status string
		clean  bool
	}{
		{name: "completed", setup: []func(*boardExecution){commit}, turn: done, status: "completed", clean: true},
		{name: "noop", setup: []func(*boardExecution){func(p *boardExecution) { p.boardReadCalls = 1 }}, turn: done, status: "noop", clean: true},
		{name: "noop without board calls", turn: done, status: "noop", clean: true},
		{name: "noop with failed board calls", setup: []func(*boardExecution){func(p *boardExecution) { p.boardUnattributedUpdates = 1 }},
			turn: wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Handled.", ToolFailures: 2}, status: "noop", clean: true},
		{name: "partial", setup: []func(*boardExecution){commit, refuse}, turn: done, status: "partial"},
		{name: "refused", setup: []func(*boardExecution){refuse}, turn: done, status: "failed"},
		{name: "storage error", setup: []func(*boardExecution){storageError}, turn: done, status: "failed"},
		{name: "turn failed", turn: wsagent.TurnResult{Status: wsagent.TurnFailed}, status: "failed"},
		{name: "turn interrupted", turn: wsagent.TurnResult{Status: wsagent.TurnInterrupted}, status: "failed"},
		{name: "turn failed after commit", setup: []func(*boardExecution){commit}, turn: wsagent.TurnResult{Status: wsagent.TurnFailed}, status: "partial"},
		{name: "turn interrupted after commit", setup: []func(*boardExecution){commit}, turn: wsagent.TurnResult{Status: wsagent.TurnInterrupted}, status: "partial"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A checkpoint selects the sidecar-pre route.
			route := newRoute(t, func(string) error { return nil })
			for _, setup := range tc.setup {
				setup(route.p)
			}
			report, clean := route.Finish(tc.turn)
			if !strings.Contains(report, "status: "+tc.status) || clean != tc.clean {
				t.Fatalf("Finish = (%q, %v), want status %s, clean %v", report, clean, tc.status, tc.clean)
			}
		})
	}

	t.Run("repeat returns first result", func(t *testing.T) {
		for _, turns := range [][2]wsagent.TurnResult{
			{done, {Status: wsagent.TurnFailed}},
			{{Status: wsagent.TurnFailed}, done},
		} {
			route := newRoute(t, func(string) error { return nil })
			report, clean := route.Finish(turns[0])
			again, againClean := route.Finish(turns[1])
			if again != report || againClean != clean || clean != (turns[0].Status == wsagent.TurnDone) {
				t.Fatalf("repeat Finish = (%q, %v), first = (%q, %v)", again, againClean, report, clean)
			}
		}
	})
}
