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
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// browserAlarmService serves real armed alarms from two leads and records
// every cancellation the dashboard asks for; the browser script reads the
// record through the control server.
type browserAlarmService struct {
	*alarmTestService
	mu      sync.Mutex
	cancels []map[string]string
}

func (s *browserAlarmService) Cancel(r, id string) (bool, []wsalarm.Alarm, int64, error) {
	s.mu.Lock()
	s.cancels = append(s.cancels, map[string]string{"reply_id": r, "id": id})
	s.mu.Unlock()
	return s.alarmTestService.Cancel(r, id)
}

func (s *browserAlarmService) CancelAll(r string) (int, int64, error) {
	s.mu.Lock()
	s.cancels = append(s.cancels, map[string]string{"reply_id": r, "id": "*"})
	s.mu.Unlock()
	return s.alarmTestService.CancelAll(r)
}

func (s *browserAlarmService) recorded() []map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]string{}, s.cancels...)
}

// The topbar alarm-history popover on a real shell page, in Chromium: badge
// states, live SSE updates across tabs, filters, read-and-navigate, the
// closed-session hint, mark-all, history clear, armed-alarm cancel and the
// unbound store. WS_ALERT_HISTORY_SHOTS (absolute) keeps Dark/Light captures
// of the open popover beside the approved mockup's, plus side-by-side
// composites, for the visual comparison.
func TestAlertHistoryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_ALERT_HISTORY_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_ALERT_HISTORY_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261206", "topbar-alarm-history", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	// Both fixture sessions are open hosted leads, so the armed-row cancel
	// reaches DELETE /s/<reply_id>/alarms/<id> for its owning lead.
	for _, id := range []string{"livesession", "boardsession"} {
		reg, err := ReadRegistration(f.dir, id)
		if err != nil {
			t.Fatal(err)
		}
		reg.Hosted = true
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	f.d.Index().Refresh()
	waitFor(t, "both fixture sessions hosted", func() bool {
		live, ok1 := f.d.Index().Session("livesession")
		board, ok2 := f.d.Index().Session("boardsession")
		return ok1 && ok2 && live.Hosted && board.Hosted
	})

	store, err := wsalarm.Open(filepath.Join(t.TempDir(), wsalarm.StoreName), wsalarm.WithOnChange(f.d.UserAlarmsChanged))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	alarms := &browserAlarmService{alarmTestService: &alarmTestService{store: store}}
	for _, a := range []struct{ reply, cond string }{{"livesession", "build finishes on main"}, {"boardsession", "deploy reaches staging"}} {
		if _, _, _, err := alarms.Add(a.reply, a.cond); err != nil {
			t.Fatal(err)
		}
	}
	f.d.SetUserAlarms(alarms)
	t.Cleanup(func() { f.d.SetUserAlarms(nil) })

	history := bindTestAlertHistory(t, f.d)
	commands := &alertCommandService{f.svc, t.TempDir()}
	commands.launch = func(req ComposerLaunch) (ComposerJob, error) {
		commands.mu.Lock()
		defer commands.mu.Unlock()
		job := ComposerJob{ExecID: "alert-browser-job", State: "running", Async: true}
		commands.jobs[job.ExecID] = job
		return job, nil
	}
	f.d.SetComposerExec(commands)

	now := time.Now().UTC()
	ago := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339Nano) }
	for _, e := range []wsalerthistory.Entry{
		{AlertID: "e-cancelled", Kind: wsalerthistory.KindAlarmCancelled, ReplyID: "livesession", SessionLabel: "livesession", Worktree: "devenv", Branch: "main", AlarmID: "old1", Condition: "nightly e2e passes", Reason: wsalerthistory.ReasonUser, CreatedAt: ago(3 * time.Hour)},
		{AlertID: "e-fired", Kind: wsalerthistory.KindAlarmFired, ReplyID: "livesession", SessionLabel: "livesession", Worktree: "devenv", Branch: "main", AlarmID: "old2", Title: "CI is green", Message: "All checks passed on main.", Condition: "ci passes on main", CreatedAt: ago(70 * time.Minute), ReadAt: ago(60 * time.Minute)},
		{AlertID: "e-gone", Kind: wsalerthistory.KindCallUser, ReplyID: "gonesession", SessionLabel: "closed lead", Title: "Old question", Message: "This session has since closed.", CreatedAt: ago(40 * time.Minute)},
		{AlertID: "e-extra", Kind: wsalerthistory.KindCallUser, ReplyID: "livesession", SessionLabel: "livesession", Worktree: "devenv", Branch: "main", Title: "Status update", Message: "Phase 1 landed; Phase 2 is in review.", CreatedAt: ago(25 * time.Minute)},
		{AlertID: "e-normal", Kind: wsalerthistory.KindCallUser, ReplyID: "livesession", SessionLabel: "livesession", Worktree: "devenv", Branch: "main", Title: "Review requested", Message: "The draft plan is ready for a look.", CreatedAt: ago(14 * time.Minute)},
		{AlertID: "e-urgent", Kind: wsalerthistory.KindCallUser, Urgency: "alarm", ReplyID: "boardsession", SessionLabel: "boardsession", Worktree: "devenv", Branch: "impl/release", Topic: "release", Title: "Decision needed", Message: "The release notes need a final yes or no.", CreatedAt: ago(2 * time.Minute)},
	} {
		if _, changed, err := history.Record(e); err != nil || !changed {
			t.Fatalf("seed %s: changed=%t err=%v", e.AlertID, changed, err)
		}
	}

	// The control server lets the script dispatch server-side alerts, read
	// durable state and unbind the store while its pages stay open.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/state":
			entries := []wsalerthistory.Entry{}
			if h := f.d.alertHistory.Load(); h != nil {
				entries = append(entries, h.Snapshot().Entries...)
			}
			writeJSON(w, 200, map[string]any{"entries": entries, "cancels": alarms.recorded(), "armed": alarms.ListAll()})
		case "/dispatch":
			var alert UserAlert
			if err := json.NewDecoder(r.Body).Decode(&alert); err != nil {
				writeJSON(w, 400, map[string]any{"error": err.Error()})
				return
			}
			result, err := f.d.DispatchUserAlert(r.Context(), alert)
			if err != nil {
				writeJSON(w, 500, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, 200, result)
		case "/complete":
			commands.mu.Lock()
			z := 0
			commands.jobs["alert-browser-job"] = ComposerJob{ExecID: "alert-browser-job", State: "exited", Async: true, ExitCode: &z}
			commands.mu.Unlock()
			writeJSON(w, 200, map[string]any{"ok": true})
		case "/seed-old-commands":
			for _, id := range []string{"livesession", "boardsession"} {
				_, _, err := history.Record(wsalerthistory.Entry{AlertID: "old-" + id, Kind: wsalerthistory.KindCallUser, ReplyID: id, CreatedAt: ago(time.Hour), ReadAt: ago(time.Hour), OpenGen: 4, WorktreeRoot: commands.root, Command: &wsalerthistory.Command{Label: "Old command", Line: "true", Cwd: commands.root, Status: "pending"}})
				if err != nil {
					writeJSON(w, 500, map[string]any{"error": err.Error()})
					return
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true})
		case "/reopen-lead":
			commands.mu.Lock()
			commands.open = map[string]composerOpen{"boardsession": {gen: 5}, "livesession": {err: errors.New("lead closed")}}
			commands.mu.Unlock()
			f.d.AlertHistoryChanged()
			writeJSON(w, 200, map[string]any{"ok": true})
		case "/unbind":
			f.d.SetAlertHistory(nil)
			writeJSON(w, 200, map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer control.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/alert-history.browser.cjs", f.base, control.URL, shots, mockup).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium alarm-history popover: %v", err)
	}
}
