package wsagent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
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
		c.do(func() { input = c.turnInput("wake"); c.passive.ack(c.passiveTook) })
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
		c.do(func() { reminder = c.turnInput("wake"); c.passive.ack(c.passiveTook) })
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
			check(c.turnInput("input"))
			c.compactionAmbientSettled(true)
			check(c.steerWithDirective("steer"))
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

func TestBoardSidecarPrerequisiteCreation(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)

	cases := []struct {
		name               string
		whiteboardFirst    string
		whiteboardSidecar  string
		wantStatus         int
		wantWhiteboardOnly bool
		wantSidecar        bool
	}{
		{"omitted-default", "", "", http.StatusCreated, true, false},
		{"omitted-sidecar-false", "", "false", http.StatusCreated, true, false},
		{"omitted-sidecar-true", "", "true", http.StatusCreated, true, true},
		{"false-sidecar-omitted", "false", "", http.StatusCreated, false, false},
		{"false-sidecar-false", "false", "false", http.StatusCreated, false, false},
		{"false-sidecar-true", "false", "true", http.StatusBadRequest, false, false},
		{"true-sidecar-omitted", "true", "", http.StatusCreated, true, false},
		{"true-sidecar-false", "true", "false", http.StatusCreated, true, false},
		{"true-sidecar-true", "true", "true", http.StatusCreated, true, true},
	}
	for _, path := range []string{"/leads", "/leads/permission"} {
		for _, tc := range cases {
			t.Run(strings.TrimPrefix(path, "/")+"/"+tc.name, func(t *testing.T) {
				body := map[string]any{"root": h.root, "harness": BackendClaude}
				if path == "/leads/permission" {
					body["permission_level"] = "read-only"
				}
				switch tc.whiteboardFirst {
				case "false":
					body["whiteboard_first"] = false
				case "true":
					body["whiteboard_first"] = true
				}
				switch tc.whiteboardSidecar {
				case "false":
					body["whiteboard_sidecar"] = false
				case "true":
					body["whiteboard_sidecar"] = true
				}
				beforeList, beforeKeys := len(h.runner.List()), h.keys.n
				res := h.route(localBrowser, http.MethodPost, "/agents"+path, body)
				if res.status != tc.wantStatus {
					t.Fatalf("%s: %d %s, want %d", path, res.status, res.body, tc.wantStatus)
				}
				if tc.wantStatus != http.StatusCreated {
					if !strings.Contains(res.body, "whiteboard_sidecar requires whiteboard_first") {
						t.Fatalf("wrong rejection: %s", res.body)
					}
					if len(h.runner.List()) != beforeList || h.keys.n != beforeKeys {
						t.Fatal("rejected creation left a partial lead or key")
					}
					return
				}
				st := decodeState(t, res)
				if st.ID == "" || st.WhiteboardOnly != tc.wantWhiteboardOnly || st.WhiteboardSidecar != tc.wantSidecar {
					t.Fatalf("created state = %+v, want whiteboard_only=%v sidecar=%v", st, tc.wantWhiteboardOnly, tc.wantSidecar)
				}
				rec := h.record(st.ID)
				if rec.WhiteboardOnly != tc.wantWhiteboardOnly || rec.BoardSidecarEnabled != tc.wantSidecar {
					t.Fatalf("persisted record = whiteboard_only %v sidecar %v", rec.WhiteboardOnly, rec.BoardSidecarEnabled)
				}
				if len(h.runner.List()) != beforeList+1 {
					t.Fatalf("list grew by %d, want 1", len(h.runner.List())-beforeList)
				}
			})
		}
	}
}

func TestBoardSidecarPrerequisiteLive(t *testing.T) {
	h := permissionHarness(t)
	var reservationBusy atomic.Bool
	h.opts.ReserveWhiteboardSidecarChange = func(string) (func(), error) {
		if reservationBusy.Load() {
			return nil, errors.New("reserved")
		}
		return func() {}, nil
	}
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	first := true
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WhiteboardFirst: &first, Model: "sonnet"})
	if err != nil {
		t.Fatal(err)
	}
	id := st.ID
	if !st.WhiteboardOnly || st.WhiteboardSidecar {
		t.Fatalf("created lead = %+v", st)
	}
	if st, err = h.runner.SetWhiteboardSidecar(id, true); err != nil || !st.WhiteboardSidecar {
		t.Fatalf("enable sidecar: %+v, %v", st, err)
	}
	if _, err := h.runner.SetWhiteboardOnlyState(id, false); err != nil {
		t.Fatalf("disable whiteboard_only: %v", err)
	}
	if st = h.state(id); st.WhiteboardOnly || !st.WhiteboardSidecar {
		t.Fatalf("turning whiteboard_only off changed the opt-in: %+v", st)
	}
	if rec := h.record(id); rec.WhiteboardOnly || !rec.BoardSidecarEnabled {
		t.Fatalf("persisted opt-in changed: whiteboard_only=%v sidecar=%v", rec.WhiteboardOnly, rec.BoardSidecarEnabled)
	}
	// Idempotent enable retries remain available with whiteboard_only off.
	if st, err = h.runner.SetWhiteboardSidecar(id, true); err != nil || !st.WhiteboardSidecar || st.WhiteboardOnly {
		t.Fatalf("idempotent enable after whiteboard_only off: %+v, %v", st, err)
	}
	h.restart()
	wstestutil.WaitSignal(t, "holder scan after restart", h.runner.rejoined)
	if st = h.state(id); st.WhiteboardOnly || !st.WhiteboardSidecar || st.Model != "sonnet" {
		t.Fatalf("restored state = %+v", st)
	}
	if rec := h.record(id); rec.WhiteboardOnly || !rec.BoardSidecarEnabled || rec.Model != "sonnet" {
		t.Fatalf("restored record = whiteboard_only %v sidecar %v model %q", rec.WhiteboardOnly, rec.BoardSidecarEnabled, rec.Model)
	}
	if st, err = h.runner.SetWhiteboardSidecar(id, true); err != nil || !st.WhiteboardSidecar || st.WhiteboardOnly {
		t.Fatalf("idempotent enable after restart: %+v, %v", st, err)
	}
	// Idle disable remains available with whiteboard_only off, and is idempotent.
	if st, err = h.runner.SetWhiteboardSidecar(id, false); err != nil || st.WhiteboardSidecar {
		t.Fatalf("disable after whiteboard_only off: %+v, %v", st, err)
	}
	if st, err = h.runner.SetWhiteboardSidecar(id, false); err != nil || st.WhiteboardSidecar || h.record(id).BoardSidecarEnabled {
		t.Fatalf("idempotent disable after whiteboard_only off: %+v, %v", st, err)
	}

	// Busy admission rejects before any state change.
	if _, err := h.runner.SetWhiteboardOnlyState(id, true); err != nil {
		t.Fatal(err)
	}
	reservationBusy.Store(true)
	_, err = h.runner.SetWhiteboardSidecar(id, true)
	var busy *requestError
	if !errors.As(err, &busy) || busy.status != http.StatusConflict || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("reservation busy error = %v", err)
	}
	if st = h.state(id); st.WhiteboardSidecar || h.record(id).BoardSidecarEnabled {
		t.Fatal("busy admission changed sidecar state")
	}
	reservationBusy.Store(false)

	// Enabling with whiteboard_only off returns 409 and leaves the whole record untouched.
	if _, err := h.runner.SetWhiteboardOnlyState(id, false); err != nil {
		t.Fatal(err)
	}
	before := h.record(id)
	res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]any{"whiteboard_sidecar": true})
	if res.status != http.StatusConflict || !strings.Contains(res.body, "whiteboard_only") {
		t.Fatalf("enable without whiteboard_only = %d %s", res.status, res.body)
	}
	after := h.record(id)
	if string(mustJSON(t, before)) != string(mustJSON(t, after)) {
		t.Fatalf("rejected enable changed the record:\nbefore %s\nafter %s", mustJSON(t, before), mustJSON(t, after))
	}
	if st = h.state(id); st.WhiteboardSidecar || st.WhiteboardOnly || st.Process || st.Model != "sonnet" {
		t.Fatalf("rejected enable changed state: %+v", st)
	}
	_, err = h.runner.SetWhiteboardSidecar(id, true)
	if !errors.As(err, &busy) || busy.status != http.StatusConflict || !strings.Contains(err.Error(), "whiteboard_only") {
		t.Fatalf("direct prerequisite error = %v", err)
	}
}

func TestBoardSidecarBusyAdmission(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	first := true
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WhiteboardFirst: &first, WhiteboardSidecar: true})
	if err != nil {
		t.Fatal(err)
	}
	id := st.ID
	h.send(id, "hold")
	holder := h.holder(id)
	wstestutil.Wait(t, "turn input reaches holder", func() (bool, string) {
		return len(h.userInputs(holder)) == 1, "waiting for user input"
	})
	before := h.record(id)
	res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]any{"whiteboard_sidecar": false})
	if res.status != http.StatusConflict {
		t.Fatalf("busy sidecar disable = %d %s", res.status, res.body)
	}
	if after := h.record(id); !after.BoardSidecarEnabled || string(mustJSON(t, before)) != string(mustJSON(t, after)) {
		t.Fatal("busy rejection changed the record")
	}
	if _, err := h.runner.SetWhiteboardSidecar(id, false); !errors.Is(err, ErrConversationBusy) {
		t.Fatalf("direct busy disable = %v", err)
	}
	if st = h.state(id); !st.WhiteboardSidecar {
		t.Fatal("busy rejection changed the state")
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	if st, err = h.runner.SetWhiteboardSidecar(id, false); err != nil || st.WhiteboardSidecar {
		t.Fatalf("idle disable after busy turn: %+v, %v", st, err)
	}
}

// A bound live exec job refuses the setting even though board routing may run
// beside it.
func TestBoardSidecarBusyAdmissionLiveExec(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	id := h.lead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
	jobs := newFakeExecJobs()
	jobs.set(id, 1)
	h.runner.BindExecJobs(jobs)
	h.quiesce(id)
	if c := h.runner.resident(id); !c.boardModeBusy() || c.boardRouteBusy() {
		t.Fatal("live job must block mode changes only")
	}
	busy := func() bool {
		t.Helper()
		return decodeState(t, h.route(localBrowser, http.MethodGet, "/agents/"+id, nil)).WhiteboardSidecarBusy
	}
	if !busy() {
		t.Fatal("live job not projected as busy")
	}
	before := h.record(id)
	res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]any{"whiteboard_sidecar": false})
	if res.status != http.StatusConflict {
		t.Fatalf("disable beside a live job = %d %s", res.status, res.body)
	}
	if _, err := h.runner.SetWhiteboardSidecar(id, false); !errors.Is(err, ErrConversationBusy) {
		t.Fatalf("direct disable beside a live job = %v", err)
	}
	if after := h.record(id); string(mustJSON(t, before)) != string(mustJSON(t, after)) {
		t.Fatal("busy rejection changed the record")
	}
	jobs.set(id, 0)
	h.runner.ExecJobsChanged()
	h.quiesce(id)
	if busy() {
		t.Fatal("finished job still projected as busy")
	}
	if st, err := h.runner.SetWhiteboardSidecar(id, false); err != nil || st.WhiteboardSidecar {
		t.Fatalf("disable after the job ended: %+v, %v", st, err)
	}
}

type boardSidecarPooledResult struct {
	state State
	err   error
}

// Join the setting caller before the switch environment removes its stores,
// including when a pool/actor assertion fails.
func startBoardSidecarPooledToggle(t *testing.T, env *switchTestEnv, id string, on bool) <-chan boardSidecarPooledResult {
	t.Helper()
	result := make(chan boardSidecarPooledResult, 1)
	done := make(chan struct{})
	t.Cleanup(func() {
		env.runner.Close()
		wstestutil.WaitSignal(t, "sidecar setting caller joined", done)
	})
	go func() {
		defer close(done)
		st, err := env.runner.SetWhiteboardSidecar(id, on)
		result <- boardSidecarPooledResult{st, err}
	}()
	return result
}

func awaitBoardSidecarPooledToggle(t *testing.T, result <-chan boardSidecarPooledResult) boardSidecarPooledResult {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-result:
		return got
	case <-ctx.Done():
		t.Fatal("sidecar setting did not return")
		return boardSidecarPooledResult{}
	}
}

func boardSidecarPooledCalls(pool *controlledSummaryPool) int {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return len(pool.requests)
}

func assertBoardSidecarPooledCheckpoint(t *testing.T, env *switchTestEnv, id, marker string, on bool) wsaudit.Envelope {
	t.Helper()
	st, err := env.runner.Get(id)
	disk := env.diskRecord(id)
	_, audits := env.claude.latest().audits()
	if err != nil || st.WhiteboardSidecar != on || disk.BoardSidecarEnabled != on ||
		disk.SessionID != "" || len(audits) != 1 {
		t.Fatalf("setting/checkpoint: state=%+v disk=%+v audits=%d err=%v", st, disk, len(audits), err)
	}
	cut := audits[0]
	pc := disk.PendingCompaction
	if cut.Kind != wsaudit.KindCompaction || cut.Meta["trigger_path"] != "whiteboard_sidecar" ||
		!strings.Contains(cut.Out, marker) || wscompact.ParseCheckpointSummary(cut.Out) == nil ||
		pc == nil || pc.Stage != compactStageCompleted || pc.Resume || pc.ResumeInternal ||
		!pc.RestoreBundle || !strings.Contains(pc.Note, marker) || wscompact.ParseCheckpointSummary(pc.Note) == nil {
		t.Fatalf("missing committed prose/completed checkpoint: audit=%+v pending=%+v", cut, pc)
	}
	return cut
}

func TestBoardSidecarPooledAuthoredCheckpoint(t *testing.T) {
	for _, on := range []bool{true, false} {
		name, marker := "off", "pool authored OFF checkpoint"
		if on {
			name, marker = "on", "pool authored ON checkpoint"
		}
		t.Run(name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			r := env.runner
			r.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
			pool := newControlledSummaryPool()
			pool.raw = `{"current_work":"` + marker + `","next_step":"continue"}`
			close(pool.release)
			installPooledSummary(t, r, pool)
			window := &carryoverRotationWindow{}
			r.opts.AuditWindow = window
			id := env.createLead(BackendClaude, LeadOptions{WhiteboardSidecar: !on}).ID
			env.sendAndSettle(id, "new activity before "+name, env.claude, "prior-session")
			if _, err := r.SetWhiteboardOnly(id, true); err != nil {
				t.Fatal(err)
			}
			before := env.diskRecord(id)
			if st, err := r.SetWhiteboardSidecar(id, on); err != nil || st.WhiteboardSidecar != on {
				t.Fatalf("toggle %v: %+v, %v", on, st, err)
			}
			first := assertBoardSidecarPooledCheckpoint(t, env, id, marker, on)
			if calls := boardSidecarPooledCalls(pool); calls != 1 {
				t.Fatalf("pool calls=%d, want 1", calls)
			}
			if after := env.diskRecord(id); after.WSKey != before.WSKey || after.Backend != before.Backend || after.Profile != before.Profile {
				t.Fatal("rotation changed lead identity")
			}
			if on {
				// wsCompactProc keeps its cut in memory; expose that committed
				// cut through the normal prior-summary reader for zero-delta reuse.
				window.serve(first)
				if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
					t.Fatal(err)
				}
				assertBoardSidecarPooledCheckpoint(t, env, id, marker, false)
				if calls := boardSidecarPooledCalls(pool); calls != 1 {
					t.Fatalf("no-activity reverse toggle called pool: %d", calls)
				}
			}
		})
	}
}

func TestBoardSidecarPooledNoContextAndNoop(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	r := env.runner
	r.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	pool := newControlledSummaryPool()
	close(pool.release)
	installPooledSummary(t, r, pool)
	id := env.createLead(BackendClaude, LeadOptions{}).ID
	for _, on := range []bool{true, true, false} {
		if st, err := r.SetWhiteboardSidecar(id, on); err != nil || st.WhiteboardSidecar != on {
			t.Fatalf("processless toggle %v: %+v, %v", on, st, err)
		}
	}
	env.sendAndSettle(id, "activity before unchanged setting", env.claude, "prior-session")
	if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
		t.Fatal(err)
	}
	starts, _, _ := env.claude.snapshot()
	if len(starts) != 1 || boardSidecarPooledCalls(pool) != 0 || env.diskRecord(id).PendingCompaction != nil {
		t.Fatal("no-context/no-op setting compacted or replaced the holder")
	}
}

func TestBoardSidecarPooledFallback(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		name := "error"
		if unavailable {
			name = "unavailable"
		}
		t.Run(name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			r := env.runner
			r.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
			pool := newControlledSummaryPool()
			pool.err = errors.New("injected summary failure")
			close(pool.release)
			installPooledSummary(t, r, pool)
			if unavailable {
				r.SetCompactionSummary(CompactionSummaryWiring{})
			}
			id := env.createLead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
			const transcript = "unique mechanical fallback transcript"
			env.sendAndSettle(id, transcript, env.claude, "prior-session")
			if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
				t.Fatal(err)
			}
			cut := assertBoardSidecarPooledCheckpoint(t, env, id, transcript, false)
			calls := boardSidecarPooledCalls(pool)
			if unavailable && calls != 0 || !unavailable && calls == 0 {
				t.Fatalf("unavailable=%v pool calls=%d", unavailable, calls)
			}
			if strings.Contains(cut.Out, "pooled unique checkpoint") {
				t.Fatal("failed/unavailable pool supplied checkpoint prose")
			}
		})
	}
}

func TestBoardSidecarPooledReservationAndRollback(t *testing.T) {
	for _, outcome := range []string{"success", "launch", "audit"} {
		t.Run(outcome, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			r := env.runner
			var held atomic.Bool
			var releases atomic.Int32
			r.opts.ReserveWhiteboardSidecarChange = func(string) (func(), error) {
				if !held.CompareAndSwap(false, true) {
					return nil, errors.New("reserved")
				}
				return func() { held.Store(false); releases.Add(1) }, nil
			}
			pool := newControlledSummaryPool()
			installPooledSummary(t, r, pool)
			var retirementHeld atomic.Bool
			env.claude.onStopError = func() { retirementHeld.Store(held.Load() && releases.Load() == 0) }
			id := env.createLead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
			env.sendAndSettle(id, "activity before blocked transition", env.claude, "prior-session")
			c := r.resident(id)
			before := env.diskRecord(id)
			result := startBoardSidecarPooledToggle(t, env, id, false)
			awaitSummaryRequest(t, pool)
			var pending bool
			c.do(func() { pending = c.summaryPending != nil && !c.summaryPending.retired })
			if !pending || !held.Load() || releases.Load() != 0 {
				t.Fatal("off-actor inference lost its reservation/live source")
			}
			if _, err := r.SetWhiteboardSidecar(id, false); !errors.Is(err, ErrConversationBusy) {
				t.Fatalf("duplicate toggle: %v", err)
			}
			if release, err := r.opts.ReserveWhiteboardSidecarChange(before.WSKey); err == nil {
				release()
				t.Fatal("executor reservation admitted competing work")
			}
			starts, _, _ := env.claude.snapshot()
			_, audits := env.claude.latest().audits()
			disk := env.diskRecord(id)
			if len(starts) != 1 || len(audits) != 0 || disk.PendingCompaction != nil ||
				!c.record().BoardSidecarEnabled || !disk.BoardSidecarEnabled {
				t.Fatal("published/replaced before inference completed")
			}
			var launchHeld, launchUnpublished atomic.Bool
			env.claude.setOnStart(func() {
				launchHeld.Store(held.Load() && releases.Load() == 0)
				disk, err := readRecord(c.dir)
				st, stateErr := r.Get(id)
				launchUnpublished.Store(err == nil && stateErr == nil && disk.BoardSidecarEnabled && st.WhiteboardSidecar)
			})
			env.claude.mu.Lock()
			if outcome == "launch" {
				env.claude.failStartAt = 2
				env.claude.emitSpawned = true
			}
			failure := errors.New("injected audit commit failure")
			if outcome == "audit" {
				env.claude.failAuditErr = failure
			}
			env.claude.mu.Unlock()
			close(pool.release)
			got := awaitBoardSidecarPooledToggle(t, result)
			env.claude.setOnStart(nil)
			if held.Load() || releases.Load() != 1 || !retirementHeld.Load() {
				t.Fatalf("reservation after return: held=%v releases=%d", held.Load(), releases.Load())
			}
			// switchTestBackend rejects failStartAt before its onStart hook.
			if outcome != "launch" && (!launchHeld.Load() || !launchUnpublished.Load()) {
				t.Fatal("launch did not hold reservation and old published mode")
			}
			if outcome == "success" {
				if got.err != nil {
					t.Fatal(got.err)
				}
				assertBoardSidecarPooledCheckpoint(t, env, id, "pooled unique checkpoint", false)
				return
			}
			if outcome == "launch" && (got.err == nil || !strings.Contains(got.err.Error(), "simulated target start failure")) ||
				outcome == "audit" && !errors.Is(got.err, failure) {
				t.Fatalf("%s failure: %v", outcome, got.err)
			}
			for _, rec := range []Record{c.record(), env.diskRecord(id)} {
				if !rec.BoardSidecarEnabled || rec.WSKey != before.WSKey || rec.SessionID != before.SessionID ||
					rec.Backend != before.Backend || rec.Profile != before.Profile || rec.PendingCompaction != nil {
					t.Fatalf("rollback lost old mode/identity: %+v", rec)
				}
			}
			st, err := r.Get(id)
			if err != nil || !st.WhiteboardSidecar {
				t.Fatalf("rollback state: %+v, %v", st, err)
			}
			_, _, procs := env.claude.snapshot()
			for _, proc := range procs {
				if _, audits := proc.audits(); len(audits) != 0 {
					t.Fatal("failed transition committed checkpoint")
				}
			}
		})
	}
}

func TestBoardSidecarPooledCancellation(t *testing.T) {
	for _, kind := range []string{"interrupt", "close", "turn"} {
		t.Run(kind, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			r := env.runner
			var held atomic.Bool
			var releases atomic.Int32
			r.opts.ReserveWhiteboardSidecarChange = func(string) (func(), error) {
				held.Store(true)
				return func() { held.Store(false); releases.Add(1) }, nil
			}
			pool := newControlledSummaryPool()
			installPooledSummary(t, r, pool)
			id := env.createLead(BackendClaude, LeadOptions{WhiteboardSidecar: true}).ID
			old := env.sendAndSettle(id, "activity before cancellation", env.claude, "prior-session")
			c := r.resident(id)
			before := env.diskRecord(id)
			result := startBoardSidecarPooledToggle(t, env, id, false)
			awaitSummaryRequest(t, pool)
			c.do(func() {})
			if !held.Load() || releases.Load() != 0 {
				t.Fatal("blocked inference released reservation")
			}
			switch kind {
			case "interrupt":
				if _, _, err := r.Interrupt(id); err != nil {
					t.Fatal(err)
				}
			case "close":
				r.Close()
			case "turn":
				c.do(func() { c.apply(wslive.Event{Kind: wslive.KindTurnStart}) })
				close(pool.release)
			}
			got := awaitBoardSidecarPooledToggle(t, result)
			if !errors.Is(got.err, context.Canceled) {
				t.Fatalf("%s: %v, want context.Canceled", kind, got.err)
			}
			if kind != "turn" {
				wstestutil.WaitSignal(t, "pool inference canceled", pool.canceled)
			}
			if held.Load() || releases.Load() != 1 || boardSidecarPooledCalls(pool) != 1 {
				t.Fatal("cancellation leaked reservation or retried inference")
			}
			starts, _, _ := env.claude.snapshot()
			_, audits := old.audits()
			if len(starts) != 1 || len(audits) != 0 {
				t.Fatal("cancellation committed a checkpoint/replacement")
			}
			for _, rec := range []Record{c.record(), env.diskRecord(id)} {
				if !rec.BoardSidecarEnabled || rec.WSKey != before.WSKey || rec.SessionID != before.SessionID || rec.PendingCompaction != nil {
					t.Fatalf("cancellation changed old setting/context: %+v", rec)
				}
			}
		})
	}
}
