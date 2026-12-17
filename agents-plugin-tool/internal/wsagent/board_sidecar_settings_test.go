package wsagent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func allowBoardModeChange(string) (func(), error) { return func() {}, nil }

func TestBoardSidecarHTTP(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	post := func(path string, args map[string]any, status int) reply {
		t.Helper()
		res := h.route(localBrowser, http.MethodPost, "/agents"+path, args)
		if res.status != status {
			t.Fatalf("%s: %d %s, want %d", path, res.status, res.body, status)
		}
		return res
	}
	check := func(res reply, want bool) State {
		t.Helper()
		st := decodeState(t, res)
		if st.ID == "" || !st.Lead || st.Process || st.WhiteboardSidecar != want || strings.Contains(res.body, `"whiteboard_sidecar"`) != want || h.record(st.ID).BoardSidecarEnabled != want {
			t.Fatalf("processless lead, sidecar=%v: %s", want, res.body)
		}
		return st
	}
	for _, path := range []string{"/leads", "/leads/permission"} {
		body := map[string]any{"root": h.root, "harness": BackendClaude}
		if path == "/leads/permission" {
			body["permission_level"] = "read-only"
		}
		legacy := check(post(path, body, 201), false)
		for _, invalid := range []any{nil, 1, "true"} {
			body["whiteboard_sidecar"] = invalid
			post(path, body, 400)
		}
		body["whiteboard_sidecar"] = true
		enabled := check(post(path, body, 201), true)
		if path == "/leads/permission" && enabled.PermissionLevel != PermissionReadOnly {
			t.Fatal("lost explicit permission")
		}
		settings := "/" + legacy.ID + "/settings"
		for _, invalid := range []map[string]any{{"whiteboard_sidecar": nil}, {"whiteboard_sidecar": "yes"}, {"whiteboard_sidecar": true, "model": "other"}} {
			post(settings, invalid, 400)
		}
		if got := h.state(legacy.ID); got.WhiteboardSidecar || got.Model != legacy.Model {
			t.Fatal("invalid settings partially committed")
		}
		for _, viewer := range []viewer{lanBrowser, localClient} {
			if r := h.route(viewer, http.MethodPost, "/agents"+settings, map[string]any{"whiteboard_sidecar": true}); r.status != 403 && r.status != 404 {
				t.Fatalf("unauthorized settings: %d", r.status)
			}
		}
		check(post(settings, map[string]any{"whiteboard_sidecar": true}, 200), true)
		check(post(settings, map[string]any{"model": "sonnet"}, 200), true)
		h.restart()
		wstestutil.WaitSignal(t, "holder scan after restart", h.runner.rejoined)
		check(h.route(localBrowser, http.MethodGet, "/agents/"+legacy.ID, nil), true)
		check(post(settings, map[string]any{"whiteboard_sidecar": false}, 200), false)
		check(h.route(localBrowser, http.MethodGet, "/agents/"+enabled.ID, nil), true)
	}
	post("", map[string]any{"root": h.root, "profile": "worker", "whiteboard_sidecar": true}, 400)
}

func TestBoardSidecarSubordinates(t *testing.T) {
	h := newLeadHarness(t)
	var card atomic.Bool
	h.opts.CardBound = func(string) bool { return card.Load() }
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	lead := h.lead(BackendClaude, LeadOptions{})
	child := Record{SchemaVersion: recordSchemaVersion, ReplyID: "ordinaryworker", WSKey: "ordinary-key", Root: h.root, Profile: "worker", Backend: BackendClaude, Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}}
	h.runner.mu.Lock()
	h.runner.closed[child.ReplyID] = child
	h.runner.mu.Unlock()
	for _, id := range []string{child.ReplyID, lead.ID} {
		card.Store(id == lead.ID)
		res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]bool{"whiteboard_sidecar": true})
		var denied *requestError
		_, err := h.runner.SetWhiteboardSidecar(id, true)
		if res.status != 403 || !errors.As(err, &denied) || denied.status != 403 {
			t.Fatalf("subordinate %s: HTTP %d, runner %v", id, res.status, err)
		}
	}
	if h.record(lead.ID).BoardSidecarEnabled {
		t.Fatal("card-bound lead gained executor")
	}
}

func TestBoardSidecarClone(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.SessionMigration = &fakeMigrationStores{boards: map[string]string{}, agendas: map[string]string{}, attachments: map[string][]string{}}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
	h.send(id, "clone source")
	holder := h.holder(id)
	wstestutil.Wait(t, "source receives input", func() (bool, string) { return len(h.userInputs(holder)) == 1, holder })
	h.holders.out(holder, stateLine(HarnessRunning), initLine("clone-source", "auto"), replyLine("u1", "reply"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	h.quiesce(id)
	src := h.record(id)
	if err := h.runner.BindBoardSidecar(src.WSKey, "", "private-child"); err != nil {
		t.Fatal(err)
	}
	result, err := h.runner.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{SourceReplyID: id, Mode: wsdashboard.MigrationClone, TargetRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	dst := h.record(result.ReplyID)
	if dst.WSKey == src.WSKey || dst.BoardSidecarEnabled || dst.BoardSidecarKey != "" || h.state(dst.ReplyID).WhiteboardSidecar || !h.state(id).WhiteboardSidecar || h.record(id).BoardSidecarKey != "private-child" {
		t.Fatal("clone inherited opt-in or moved executor authority")
	}
}

func TestBoardSidecarRollback(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	r := env.runner
	r.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	id := env.createLead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
	c := r.resident(id)
	if err := r.BindBoardSidecar(c.record().WSKey, "", "private-child"); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("injected sidecar write failure")
	c.do(func() { c.onPersistRecord = func(Record) error { return failure } })
	_, err := r.SetWhiteboardSidecar(id, false)
	c.do(func() { c.onPersistRecord = nil })
	if !errors.Is(err, failure) {
		t.Fatalf("persist failure: %v", err)
	}
	check := func(sid string) {
		t.Helper()
		st, err := r.Get(id)
		disk := env.diskRecord(id)
		if err != nil || !st.WhiteboardSidecar || st.Process || !c.record().BoardSidecarEnabled || !disk.BoardSidecarEnabled || disk.BoardSidecarKey != "private-child" || disk.SessionID != sid {
			t.Fatalf("rollback lost original mode or identity: %v", err)
		}
	}
	check("")
	env.sendAndSettle(id, "before failure", env.claude, "prior-session")
	env.claude.mu.Lock()
	env.claude.failStartAt = 2
	env.claude.emitSpawned = true
	env.claude.mu.Unlock()
	if _, err := r.SetWhiteboardSidecar(id, false); err == nil || !strings.Contains(err.Error(), "simulated target start failure") {
		t.Fatalf("rotation failure: %v", err)
	}
	check("prior-session")
	env.claude.mu.Lock()
	env.claude.failStartAt = 0
	env.claude.mu.Unlock()
	env.sendAndSettle(id, "resume", env.claude, "prior-session")
	starts, _, _ := env.claude.snapshot()
	if len(starts) != 2 || starts[1].SessionID != "prior-session" {
		t.Fatal("failed rotation did not resume the old context")
	}
}

func TestBoardSidecarProcesslessAdvisory(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	first := true
	id := h.lead(BackendClaude, LeadOptions{WhiteboardFirst: &first}).ID
	c := h.runner.resident(id)
	for _, on := range []bool{true, false} {
		c.do(func() { c.passive.putAdvisory(c.openGen(), boardAdvisory(!on), 0, false) })
		if _, err := h.runner.SetWhiteboardSidecar(id, on); err != nil {
			t.Fatal(err)
		}
		var input string
		c.do(func() { input = c.turnInput("wake", false); c.passive.ack(c.passiveTook) })
		if strings.Count(input, boardAdvisory(on)) != 1 || strings.Contains(input, boardAdvisory(!on)) || c.passive.advisoryPending() {
			t.Fatalf("wrong one-shot guidance on toggle %v: %q", on, input)
		}
	}
}

func TestBoardSidecarIdleRefresh(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	r := env.runner
	r.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	r.opts.WhiteboardRevision = func(string, string) uint64 { return 1 }
	id := env.createLead(BackendClaude, LeadOptions{Model: "sonnet", Effort: "high", PermissionMode: "plan", PluginIsolation: "isolated"}).ID
	const quote = "transcript keeps whiteboard.update and <wb:panel>"
	env.sendAndSettle(id, quote, env.claude, "prior-session")
	before := env.diskRecord(id)
	c := r.resident(id)
	for i, on := range []bool{true, false} {
		if _, err := r.SetWhiteboardOnly(id, true); err != nil {
			t.Fatal(err)
		}
		c.do(func() { c.passive.putAdvisory(c.openGen(), boardAdvisory(!on), 0, false) })
		env.claude.setOnStart(func() {
			if st, err := r.Get(id); err != nil || st.WhiteboardSidecar == on || env.diskRecord(id).BoardSidecarEnabled == on {
				t.Errorf("published new sidecar mode before launch commit: %v", err)
			}
		})
		st, err := r.SetWhiteboardSidecar(id, on)
		env.claude.setOnStart(nil)
		if err != nil || !st.Process || st.WhiteboardSidecar != on {
			t.Fatalf("toggle %v: %v process=%v mode=%v", on, err, st.Process, st.WhiteboardSidecar)
		}
		after := env.diskRecord(id)
		if after.BoardSidecarEnabled != on || after.PendingCompaction == nil || after.SessionID != "" || after.Profile != before.Profile || after.Backend != before.Backend || after.WSKey != before.WSKey || after.Model != before.Model || after.Effort != before.Effort || after.PermissionMode != before.PermissionMode || after.PluginIsolation != before.PluginIsolation {
			t.Fatal("lost checkpoint, mode, identity or launch options")
		}
		if _, err := r.SetWhiteboardSidecar(id, on); err != nil {
			t.Fatal(err)
		}
		starts, _, _ := env.claude.snapshot()
		if len(starts) != i+2 || starts[i+1].SessionID != "" {
			t.Fatal("expected exactly one fresh context per change")
		}
		raw, err := os.ReadFile(starts[i+1].Instructions)
		if err != nil || strings.Contains(string(raw), "<ws:view") == on {
			t.Fatalf("view instructions not refreshed: %v", err)
		}
		p := env.claude.latest()
		_, audits := p.audits()
		if len(audits) != 1 || audits[0].Meta["trigger_path"] != "whiteboard_sidecar" {
			t.Fatal("missing board switch checkpoint")
		}
		if _, err := r.send(id, "next interaction", false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "next interaction", func() (bool, string) {
			return strings.Contains(joinedSends(p), "next interaction"), "waiting for replacement process"
		})
		got := joinedSends(p)
		if i == 0 && !strings.Contains(got, quote) {
			t.Error("checkpoint lost user transcript")
		}
		// CompactEnd drops the old reminder. A later missed write must arm a new one.
		directive := whiteboardFirstDirective
		if on {
			directive = "Verify whiteboard.execute is available"
		}
		if strings.Contains(got, "<ws-advisory>") || !strings.Contains(got, directive) {
			t.Errorf("stale advisory or missing directive after toggle %v", on)
		}
		if _, err := r.SetWhiteboardSidecar(id, !on); !errors.Is(err, ErrConversationBusy) || env.diskRecord(id).BoardSidecarEnabled != on {
			t.Fatalf("busy toggle: %v", err)
		}
		p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: strings.Repeat("Plain text.", 20), Final: true}}
		p.events <- Event{TurnEnd: true}
		wstestutil.Wait(t, "replacement idle", func() (bool, string) {
			state, err := r.Get(id)
			return err == nil && state.Status == StatusIdle, string(state.Status)
		})
		var reminder string
		c.do(func() { reminder = c.turnInput("wake", false); c.passive.ack(c.passiveTook) })
		if strings.Count(reminder, boardAdvisory(on)) != 1 || strings.Contains(reminder, boardAdvisory(!on)) {
			t.Errorf("new no-write reminder after toggle %v: %q", on, reminder)
		}
	}
}

func TestBoardSidecarAmbient(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			c, v, _ := squadTestConv()
			c.rec.Backend = backend
			c.rec.WhiteboardOnly = true
			c.rec.BoardSidecarEnabled = true
			check := func(got string) {
				t.Helper()
				if !strings.Contains(got, "whiteboard.execute") || strings.Count(got, "<ws-ambient>") != 1 || strings.Contains(got, "wb:") || strings.Contains(got, "whiteboard.update") || strings.Contains(got, "whiteboard.query") || strings.Contains(got, "<ws:view") {
					t.Fatalf("unexpected guidance: %q", got)
				}
			}
			check(c.turnInput("input", true))
			c.compactionAmbientSettled(true)
			check(c.steerWithDirective("steer", []wsinbox.Record{{Entry: wsinbox.Entry{EventID: "event"}}}))
			if c.r.durableProcess(backend) {
				return
			}
			p := &fakeProc{}
			c.proc = fakeSteerProc{p}
			c.turn = true
			v.LeaderID = "next"
			c.steerSquadLive()
			steers, _ := p.steered()
			if len(steers) != 1 {
				t.Fatalf("got %d squad steers", len(steers))
			}
			check(steers[0])
		})
	}
}
