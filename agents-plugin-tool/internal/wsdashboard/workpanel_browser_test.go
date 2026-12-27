//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wsusercmd"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// workpanelNotes is the Workpanel fixture's notes source: four layers, one
// muted record, and a count of the forced (Refresh) reads.
type workpanelNotes struct {
	*pageFake
	mu        sync.Mutex
	refreshes int
}

func (s *workpanelNotes) ReadNotes(reg Registration, refresh bool) ([]NotesLayer, error) {
	s.mu.Lock()
	if refresh {
		s.refreshes++
	}
	s.mu.Unlock()
	at := time.Now().Add(-90 * time.Minute).UTC().Format(time.RFC3339)
	return []NotesLayer{
		{Layer: wsnote.LayerWorktree, Notes: []wsnote.Record{
			{Key: "wp.render-gate", Value: "Workpanel renders behind the gallery's sys page; keep the panels region single-owner.", Priority: 2, WrittenAt: at, Visible: true},
			{Key: "wp.scratch", Value: "muted scratch line", WrittenAt: at, Visible: false},
		}},
		{Layer: wsnote.LayerRepo, Notes: []wsnote.Record{
			{Key: "handoff", Value: "public repo handoff: the drawer's notes card retired into the Workpanel reference card.", Priority: 1, WrittenAt: at, Visible: true},
		}},
		{Layer: wsnote.LayerClone, Notes: []wsnote.Record{{Key: "clone.cache", Value: "clone-wide cache note", WrittenAt: at, Visible: true}}},
		{Layer: wsnote.LayerMachine, Notes: []wsnote.Record{{Key: "machine.path", Value: "machine-local toolchain path", WrittenAt: at, Visible: true}}},
	}, nil
}

type workpanelAgents struct{ stubWhiteboardAgentHost }

func (*workpanelAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"backend":"claude","status":"running","can_control":true,"process":true}`))
	})
}

// workpanelPublish renders livesession's working memory: a todo list with
// done of total finished, and an agenda tree whose first blob says agenda.
func workpanelPublish(t *testing.T, f *pageFixture, todo, agenda string, done, total int) {
	t.Helper()
	var rows []wswhiteboard.PanelRow
	for i := 0; i < total; i++ {
		state := "pending"
		if i < done {
			state = "done"
		}
		rows = append(rows, wswhiteboard.PanelRow{State: state, Text: fmt.Sprintf("%s step %02d", todo, i)})
	}
	tree := []wswhiteboard.TreeNode{
		wswhiteboard.JSONTree("agenda/", "implement", []byte(fmt.Sprintf(`{"phase":{"value":%q},"next":{"value":"Playwright spec"}}`, agenda))),
		wswhiteboard.JSONTree("agenda/", "review", []byte(`{"allocation":"lite","reviewer":"fresh"}`)),
	}
	view := wswhiteboard.BuildView(&wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{Name: "Plan", Body: "Workpanel fixture board", Changed: 1}}}, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, Panels: []wswhiteboard.Panel{
		{ID: "todo", Title: "Todo", Count: fmt.Sprintf("%d/%d", done, total), Rows: rows},
		{ID: "agenda", Title: "Agenda", Tree: tree},
	}})
	regions, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	p := f.src.page("livesession")
	p.Board = regions
	p.Seq++
	f.src.setPage("livesession", p)
	if !f.d.index.Nudge("livesession", f.project) {
		t.Fatal("nudge refused")
	}
	f.d.index.Settle()
}

// TestWorkpanelBrowser drives the gallery's Workpanel system page (Graybox
// B) in Chromium against a disposable daemon, in both themes with the
// gallery column wide (720px test preset) and narrow (380px), and
// an empty session: the panels region adopted into the page and kept live
// by the keyed merge, the container-query switch between the two-column
// memory and the [Todo | Agenda] segment, no horizontal overflow, the Notes
// tab (layer chips, search, muted toggle, expand, Refresh's POST, the LAN
// repo-only hint), the Manuals tab read once on demand and opening the file
// preview, the approval wait on the rail slot and the drawer handle, and the
// drawer slimmed to its worktree and holder cards. WS_WORKPANEL_SHOTS=<dir>
// keeps the captures beside the approved mockup's presets.
func TestWorkpanelBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, key := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME", "HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, filepath.Join(root, key))
	}
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	var notes *workpanelNotes
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Home = filepath.Join(root, "HOME")
		o.Worktrees = permUIWorktrees{}
		o.Holders = &stateFilterTerminalHost{newFakeHolders()}
		notes = &workpanelNotes{pageFake: o.Sessions.(*pageFake)}
		o.Sessions = notes
		// A hosted lead's page also reads /agents/<id>.
		o.Agents = &workpanelAgents{stubWhiteboardAgentHost{project: "", meta: map[string]AgentSessionMeta{"livesession": {Hosted: true}}}}
		o.Config, _ = workflowModeTestBackend(t)
	})
	bindGitPageServices(t, f)
	// A hosted page also reads the composer jobs, user commands and cron list.
	f.d.SetComposerExec(&composerFake{jobs: map[string]ComposerJob{}})
	sched := openCronScheduler(t, filepath.Join(t.TempDir(), wscron.StoreName), &cronTestClock{now: cronTestStart})
	t.Cleanup(func() {
		sched.SetOnChange(nil)
		_ = sched.Close()
	})
	sched.SetOnChange(f.d.CronChanged)
	f.d.SetCron(cronTestService{s: sched})
	commands, err := wsusercmd.Open(filepath.Join(t.TempDir(), wsusercmd.StoreName), f.d.UserCommandsChanged)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = commands.Close() })
	f.d.SetUserCommands(&usercmdFake{root: f.project, reg: commands})
	// The /exec routes answer only for a hosted lead with a bound service.
	f.d.SetExecJobs(&changesBrowserSvc{jobs: map[string]changesBrowserJob{}, counts: map[string]int{}, held: map[string]int{}, barriers: map[string]*changesBrowserBarrier{},
		gates: map[string]chan struct{}{}, taken: map[string]bool{}, from: map[string][]int64{}, quit: make(chan struct{})})
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "the hosted registration", func() bool {
		s, ok := f.d.Index().Session("livesession")
		return ok && s.Hosted
	})
	manuals := filepath.Join(f.project, "ai-docs", "manuals")
	if err := os.MkdirAll(manuals, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"dashboard-style.md": "---\nsummary: Dashboard visual tokens, density, and theme rules\n---\n# Dashboard style\n",
		"performance.md":     "---\nsummary: Hot-path rules: no polling, compositor-only animation\n---\n# Performance\n",
	} {
		if err := os.WriteFile(filepath.Join(manuals, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: []wslive.Agent{
			{ID: "impl", Label: "implementer", Status: wslive.StatusRunning, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		}}
	f.d.snapshots.SetLive(f.dir, "livesession", snap)
	var mu sync.Mutex
	todo, agenda, done := "initial", "spine fixed", 1
	workpanelPublish(t, f, todo, agenda, done, 4)
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		switch q.Get("op") {
		case "reset":
			todo, agenda, done = "initial", "spine fixed", 1
			workpanelPublish(t, f, todo, agenda, done, 4)
		case "todo":
			todo, done = q.Get("value"), done+1
			workpanelPublish(t, f, todo, agenda, done, 4)
		case "agenda":
			agenda = q.Get("value")
			workpanelPublish(t, f, todo, agenda, done, 4)
		case "permission", "clear":
			if q.Get("op") == "permission" {
				snap.Agents[0].Phase = wslive.PhasePermission
				snap.Agents[0].Permission = &wslive.Permission{ToolName: "Bash", ArgsPreview: "workpanel fixture approval"}
			} else {
				snap.Agents[0].Phase, snap.Agents[0].Permission = wslive.PhaseThinking, nil
			}
			f.d.snapshots.SetLive(f.dir, "livesession", snap)
			f.d.broker.wake(liveDep("livesession"))
		case "refreshes":
			notes.mu.Lock()
			n := notes.refreshes
			notes.mu.Unlock()
			fmt.Fprint(w, n)
			return
		default:
			http.Error(w, "unknown fixture update", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	shots := os.Getenv("WS_WORKPANEL_SHOTS")
	mockup, _ := filepath.Abs("../../../ai-docs/assets/mockups/261128/gallery-workpanel-b/index.html")
	if _, err := os.Stat(mockup); err != nil || shots == "" {
		mockup = ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/workpanel.browser.cjs", f.base, updates.URL, shots, mockup)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium workpanel: %v", err)
	}
}
