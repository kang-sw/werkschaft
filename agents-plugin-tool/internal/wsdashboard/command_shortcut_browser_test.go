//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wsusercmd"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	cmdTestLeadA = "livesession"
	cmdTestLeadB = "leadbeta000001"
	cmdTestMiniA = "minialpha00001"
	cmdTestMiniB = "minibeta000002"
	cmdTestBrain = "brainsession01"
)

type commandBrowserAgentHost struct {
	mu      sync.Mutex
	records map[string]AgentRecordSnapshot
	running map[string]bool
}

func (h *commandBrowserAgentHost) setRunning(id string, on bool) {
	h.mu.Lock()
	h.running[id] = on
	h.mu.Unlock()
}

func (h *commandBrowserAgentHost) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, AgentRoutePrefix+"/") {
			http.NotFound(w, r)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, AgentRoutePrefix+"/")
		if strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		h.mu.Lock()
		_, ok := h.records[id]
		running := h.running[id]
		h.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		status := "idle"
		if running {
			status = "running"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":          id,
			"status":      status,
			"process":     true,
			"can_control": true,
			"safe_stop":   true,
		})
	})
}

func (h *commandBrowserAgentHost) Start(func(string, string)) {}
func (h *commandBrowserAgentHost) InboxChanged(string)        {}
func (h *commandBrowserAgentHost) Close()                     {}

func (h *commandBrowserAgentHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rec, ok := h.records[id]
	return rec, ok
}

// commandBrowserExec adds the changes delta to the job fake, over an empty set.
type commandBrowserExec struct{ *execTreeFake }

func (s *commandBrowserExec) OpenTreeGeneration(id string) (uint64, error) { return s.Open(id) }

func (s *commandBrowserExec) HUDChanges(_ execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
	return execjob.HUDDelta{Cursor: "current", Reset: cursor != "current"}, nil
}

type commandBrowserMiniManager struct {
	mu      sync.Mutex
	dir     string
	host    *commandBrowserAgentHost
	daemon  *Daemon
	states  map[string]MiniChatState
	ctxPct  map[string]float64
	sendSeq int
	stopSeq int
}

func newCommandBrowserMiniManager(dir string, host *commandBrowserAgentHost) *commandBrowserMiniManager {
	return &commandBrowserMiniManager{
		dir:    dir,
		host:   host,
		states: map[string]MiniChatState{},
		ctxPct: map[string]float64{cmdTestMiniA: 42, cmdTestMiniB: 18},
	}
}

func (m *commandBrowserMiniManager) miniForLead(leadID string) string {
	if leadID == cmdTestLeadB {
		return cmdTestMiniB
	}
	return cmdTestMiniA
}

func (m *commandBrowserMiniManager) AvailableHarnesses() []string { return []string{"claude", "codex"} }

func (m *commandBrowserMiniManager) State(_ context.Context, leadID string) (MiniChatState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.states[leadID]
	st.LeadReplyID = leadID
	if st.MiniReplyID == "" {
		st.MiniReplyID = m.miniForLead(leadID)
		st.Active = true
	}
	st.AvailableHarnesses = m.AvailableHarnesses()
	if st.Resolved.Harness == "" {
		st.Resolved = MiniChatSelection{Harness: "claude", Model: "small"}
	}
	return st, nil
}

func (m *commandBrowserMiniManager) Ensure(ctx context.Context, leadID string) (MiniChatState, error) {
	m.mu.Lock()
	st := m.states[leadID]
	st.LeadReplyID = leadID
	st.MiniReplyID = m.miniForLead(leadID)
	st.Active = true
	m.states[leadID] = st
	m.mu.Unlock()
	return m.State(ctx, leadID)
}

func (m *commandBrowserMiniManager) writeMiniSnapshot(miniID string, running bool, replyText string, pct float64) error {
	now := time.Now().UnixMilli()
	tokens := int64(pct * 1000)
	p := pct
	lead := wslive.Lead{
		Activity: wslive.Activity{Phase: wslive.PhaseIdle},
	}
	if running {
		lead.Activity.Phase = wslive.PhaseReplying
		lead.Activity.PhaseStartedAt = now
		lead.TurnStartedAt = now
		if replyText != "" {
			lead.Reply = &wslive.Reply{Text: replyText, StartedAt: now}
		}
	}
	snap := &wslive.Snapshot{
		SchemaVersion: 1,
		ReplyID:       miniID,
		Adapter:       "pi",
		UpdatedAt:     now,
		HeartbeatMs:   3600000,
		Lead:          lead,
		Usage: &wslive.Usage{
			Context: &wslive.UsageContext{
				Tokens:  &tokens,
				Window:  100000,
				Percent: &p,
			},
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	path := wslive.SnapshotPath(SessionDir(m.dir, miniID))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", raw, 0o644); err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(path+".tmp", path); err != nil {
		return err
	}
	m.host.setRunning(miniID, running)
	if m.daemon != nil {
		m.daemon.snapshots.SetLive(m.dir, miniID, *snap)
		m.daemon.broker.wake(liveDep(miniID))
	}
	return nil
}

func (m *commandBrowserMiniManager) Send(ctx context.Context, leadID, prompt string) (MiniChatState, error) {
	st, err := m.Ensure(ctx, leadID)
	if err != nil {
		return MiniChatState{}, err
	}
	m.mu.Lock()
	m.sendSeq++
	seq := m.sendSeq
	st.Running = true
	m.states[leadID] = st
	pct := m.ctxPct[st.MiniReplyID]
	m.mu.Unlock()

	if err := wslive.AppendRing(wslive.RingDir(SessionDir(m.dir, st.MiniReplyID)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: prompt},
	}); err != nil {
		return MiniChatState{}, err
	}
	if m.daemon != nil {
		m.daemon.broker.wake(ringDep(st.MiniReplyID))
	}
	streamText := "Live streaming token alpha-" + string(rune('0'+seq%10)) + " for: " + prompt
	if err := m.writeMiniSnapshot(st.MiniReplyID, true, streamText, pct); err != nil {
		return MiniChatState{}, err
	}
	return m.State(ctx, leadID)
}

func (m *commandBrowserMiniManager) Stop(_ context.Context, leadID string) error {
	m.mu.Lock()
	st := m.states[leadID]
	if st.MiniReplyID == "" {
		st.MiniReplyID = m.miniForLead(leadID)
	}
	m.stopSeq++
	st.Running = false
	m.states[leadID] = st
	pct := m.ctxPct[st.MiniReplyID]
	m.mu.Unlock()
	return m.writeMiniSnapshot(st.MiniReplyID, false, "", pct)
}

func (m *commandBrowserMiniManager) SetHarness(ctx context.Context, leadID, h, p, model, e string) (MiniChatState, error) {
	m.mu.Lock()
	st := m.states[leadID]
	st.Explicit = MiniChatSelection{Harness: h, Provider: p, Model: model, Effort: e}
	st.Resolved = st.Explicit
	m.states[leadID] = st
	m.mu.Unlock()
	return m.State(ctx, leadID)
}

func (m *commandBrowserMiniManager) CloseForLead(context.Context, string) error { return nil }
func (m *commandBrowserMiniManager) IsMiniSession(id string) bool {
	return id == cmdTestMiniA || id == cmdTestMiniB
}
func (m *commandBrowserMiniManager) MiniOwnerOf(id string) (string, bool) {
	switch id {
	case cmdTestMiniA:
		return cmdTestLeadA, true
	case cmdTestMiniB:
		return cmdTestLeadB, true
	default:
		return "", false
	}
}
func (m *commandBrowserMiniManager) VerifyMiniOwnership(owner, id string) error {
	actual, ok := m.MiniOwnerOf(id)
	if !ok || actual != owner {
		return errors.New("ownership mismatch")
	}
	return nil
}

func TestCommandShortcutAndMiniFrameBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	wsdevassets.Revert()

	host := &commandBrowserAgentHost{
		records: map[string]AgentRecordSnapshot{},
		running: map[string]bool{},
	}
	var mini *commandBrowserMiniManager
	backend := companionSettingsBackend(t, CompanionConfig{
		Level:                CompanionLevelOff,
		Enabled:              false,
		Director:             "rules",
		AgentCooldownSeconds: 30,
		AgentHourlyCap:       20,
	})
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Config = backend
		o.Sessions = &ticketMapFake{pageFake: o.Sessions.(*pageFake)}
		for _, id := range []string{cmdTestLeadA, cmdTestLeadB, cmdTestMiniA, cmdTestMiniB, cmdTestBrain} {
			rec := AgentRecordSnapshot{ReplyID: id, Root: o.Dir, Lead: true, Backend: "claude"}
			if id == cmdTestMiniA || id == cmdTestMiniB {
				rec.CompanionRole = miniAssistantRole
			}
			host.records[id] = rec
		}
		mini = newCommandBrowserMiniManager(o.Dir, host)
		o.Agents = host
		o.OnAgentsReady = func(d *Daemon) {
			mini.daemon = d
			d.SetMiniAssistant(mini, nil)
		}
	})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{
			ReplyID:     cmdTestBrain,
			PersonaName: "Mika",
			Harness:     "claude",
			Model:       "small",
			Ready:       true,
		}, nil
	})

	// Wire standard hosted command/job services using existing package test fakes
	// so hosted session pages do not hit 503/404 on /composer-exec, /user-commands, or /exec/jobs.
	f.d.SetComposerExec(&composerFake{jobs: map[string]ComposerJob{}})
	// The shell, the schedule strip and the exec model read locks, cron and
	// the exec changes delta.
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.d.SetLockService(nil)
		if err := projection.Close(); err != nil {
			t.Error(err)
		}
	})
	f.d.SetLockService(wakeLockService{projection})
	sched := openCronScheduler(t, filepath.Join(t.TempDir(), wscron.StoreName), &cronTestClock{now: cronTestStart})
	t.Cleanup(func() {
		sched.SetOnChange(nil)
		_ = sched.Close()
	})
	sched.SetOnChange(f.d.CronChanged)
	f.d.SetCron(cronTestService{s: sched})
	f.d.SetExecJobs(&commandBrowserExec{&execTreeFake{execJobsFake: &execJobsFake{
		jobs: map[string][]execjob.HostedSummary{},
		out:  map[string]execjob.HostedOutput{},
	}}})
	ucReg, err := wsusercmd.Open(filepath.Join(t.TempDir(), wsusercmd.StoreName), f.d.UserCommandsChanged)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ucReg.Close() })
	f.d.SetUserCommands(&usercmdFake{root: f.project, reg: ucReg})
	alarmStore, err := wsalarm.Open(filepath.Join(t.TempDir(), "alarms.sqlite"), wsalarm.WithOnChange(f.d.UserAlarmsChanged))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alarmStore.Close() })
	f.d.SetUserAlarms(&alarmTestService{store: alarmStore})

	// Seed a real ticket stub so GET /s/<rid>/tickets/graph succeeds natively.
	ticketDir := filepath.Join(f.project, "ai-docs", "tickets", "ready")
	if err := os.MkdirAll(ticketDir, 0755); err != nil {
		t.Fatal(err)
	}
	const sampleTicket = "---\ntitle: Command shortcut map node\nstatus: ready\n---\n\n# Context\nSample ticket node for Chromium acceptance.\n"
	if err := os.WriteFile(filepath.Join(ticketDir, "261207-sample-map-node.md"), []byte(sampleTicket), 0644); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	for _, id := range []string{cmdTestLeadA, cmdTestLeadB, cmdTestMiniA, cmdTestMiniB, cmdTestBrain} {
		writeTestReg(t, f.dir, Registration{
			ReplyID:      id,
			Project:      f.project,
			Hosted:       true,
			Harness:      "claude",
			RegisteredAt: stampFor(now),
			HeartbeatAt:  stampFor(now),
		})
	}

	const boardView = "<ws:view><v:mermaid title=\"Command frame diagram\">\nsequenceDiagram\n participant User\n participant Shell\n User->>Shell: Toggle\n <v:node for=\"Shell\" title=\"Shell\">Owner detail.</v:node>\n</v:mermaid></ws:view>"
	const miniView = "<ws:view><v:mermaid title=\"Mini broker diagram\">\nsequenceDiagram\n participant Mini\n participant Broker\n Mini->>Broker: Zoom\n <v:node for=\"Broker\" title=\"Broker\">Mini fullscreen detail.</v:node>\n</v:mermaid></ws:view>"

	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{
		Name: "CommandContext",
		Body: "Doc frame shortcut host",
		Entries: []wswhiteboard.Entry{
			{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Shortcut diagram", Text: boardView},
		},
	}}}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: cmdTestLeadA}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.boards[cmdTestLeadA] = st
	f.src.setPage(cmdTestLeadA, PageContent{
		HasBoard:     true,
		Seq:          1,
		Board:        regions,
		References:   wswhiteboard.NewReferenceLookup(st),
		BoardTargets: BoardNavigationTargets(st),
	})
	f.src.setPage(cmdTestLeadB, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "Lead Beta board content")})
	f.src.setPage(cmdTestBrain, PageContent{})
	f.src.setPage(cmdTestMiniA, PageContent{})
	f.src.setPage(cmdTestMiniB, PageContent{})

	writeSnapshot(t, f.dir, cmdTestLeadA, &wslive.Snapshot{SchemaVersion: 1, ReplyID: cmdTestLeadA, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000})
	writeSnapshot(t, f.dir, cmdTestLeadB, &wslive.Snapshot{SchemaVersion: 1, ReplyID: cmdTestLeadB, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000})
	writeSnapshot(t, f.dir, cmdTestBrain, &wslive.Snapshot{SchemaVersion: 1, ReplyID: cmdTestBrain, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000})
	if err := mini.writeMiniSnapshot(cmdTestMiniA, false, "", 42); err != nil {
		t.Fatal(err)
	}
	if err := mini.writeMiniSnapshot(cmdTestMiniB, false, "", 18); err != nil {
		t.Fatal(err)
	}

	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, cmdTestLeadA)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Lead Alpha question"},
		{Kind: wslive.RingReply, Text: "Lead Alpha reply\n\n" + boardView},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, cmdTestLeadB)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Lead Beta question"},
		{Kind: wslive.RingReply, Text: "Lead Beta reply"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, cmdTestBrain)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Brain compact prompt"},
		{Kind: wslive.RingReply, Text: "Brain compact reply"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, cmdTestMiniA)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Alpha mini question unique-alpha-01"},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 2,
			Tools: []wslive.ToolTally{{Name: "Read", Calls: 2}},
			Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{
				{Name: "Read", ArgsPreview: "command_assets.go"},
				{Name: "Read", ArgsPreview: "mini_chat_routes.go"},
			}}},
		}},
		{Kind: wslive.RingReply, Text: "Alpha mini answer unique-alpha-02\n\n" + miniView},
		{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 2, DurationMs: 420},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, cmdTestMiniB)), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Beta mini question unique-beta-01"},
		{Kind: wslive.RingReply, Text: "Beta mini answer unique-beta-02"},
		{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 180},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "all command browser sessions indexed", func() bool {
		for _, id := range []string{cmdTestLeadA, cmdTestLeadB, cmdTestMiniA, cmdTestMiniB, cmdTestBrain} {
			if _, ok := f.d.Index().Session(id); !ok {
				return false
			}
		}
		return true
	})

	// Control plane for live streaming, turn settle, digest mail, and post-reconnect updates.
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := r.URL.Query().Get("rid")
		if rid == "" {
			rid = cmdTestMiniA
		}
		text := r.URL.Query().Get("text")
		switch r.URL.Path {
		case "/mini/stream":
			if text == "" {
				text = "Live streaming token alpha-stream"
			}
			mini.mu.Lock()
			pct := mini.ctxPct[rid]
			mini.mu.Unlock()
			if err := mini.writeMiniSnapshot(rid, true, text, pct); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/mini/settle":
			if text == "" {
				text = "Settled live reply alpha-live-03"
			}
			mini.mu.Lock()
			mini.ctxPct[rid] = 55
			mini.mu.Unlock()
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, rid)), []wslive.RingEntry{
				{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
					Calls:   1,
					Tools:   []wslive.ToolTally{{Name: "Grep", Calls: 1}},
					Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{Name: "Grep", ArgsPreview: "WsMiniFrameBridge"}}}},
				}},
				{Kind: wslive.RingReply, Text: text},
				{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 310},
			}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			f.d.broker.wake(ringDep(rid))
			if err := mini.writeMiniSnapshot(rid, false, "", 55); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/mini/digest":
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, rid)), []wslive.RingEntry{
				{Kind: wslive.RingMail, Direction: wslive.MailSent, Peer: "id:" + cmdTestLeadA, Title: "Mini digest to lead", HistoryKey: "digest-1.json"},
			}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			f.d.broker.wake(ringDep(rid))
			w.WriteHeader(http.StatusNoContent)
		case "/mini/post-reconnect":
			if text == "" {
				text = "Post-reconnect live message alpha-04"
			}
			if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, rid)), []wslive.RingEntry{
				{Kind: wslive.RingReply, Text: text},
			}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			f.d.broker.wake(ringDep(rid))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrl.Close()

	cfgBytes, err := json.Marshal(map[string]any{
		"base":  f.base,
		"ctrl":  ctrl.URL,
		"leadA": cmdTestLeadA,
		"leadB": cmdTestLeadB,
		"miniA": cmdTestMiniA,
		"miniB": cmdTestMiniB,
		"brain": cmdTestBrain,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/command-shortcut.browser.cjs", string(cfgBytes)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("command shortcut and mini frame Chromium: %v", err)
	}
}
