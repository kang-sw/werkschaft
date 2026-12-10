package wsagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestRetiredPiPurgeFailureSurvivesRestartAndRetry(t *testing.T) {
	t.Parallel()
	const id = "pihistorypurge"
	dir, checkout := t.TempDir(), t.TempDir()
	session := wsdashboard.SessionDir(dir, id)
	archive := filepath.Join(dir, retiredPiHistoryDir, id)
	rec := Record{ReplyID: id, Backend: BackendPi, Lead: true, Root: checkout, WSKey: "fixture", ClosedAt: "2026-01-01T00:00:00Z"}
	if err := writeRecord(session, rec); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(session), []wslive.RingEntry{{Kind: "reply", Text: "purge fixture"}}); err != nil {
		t.Fatal(err)
	}
	createRetiredPiArchives(t, session, archive)
	blocked := errors.New("archive removal blocked")
	start := func(fail bool) *Runner {
		r := NewRunner(Options{Dir: dir, removeRetiredPiArchive: func(path string) error {
			if fail && path == archive {
				return blocked
			}
			return os.RemoveAll(path)
		}})
		t.Cleanup(r.Close)
		r.Start(nil)
		return r
	}
	start(false).Close()
	// A partial directory can still have an ended registration in the
	// dashboard but has no runner record that can identify its archive.
	if err := os.Remove(recordPath(session)); err != nil {
		t.Fatal(err)
	}
	first := start(true)
	if _, err := first.Get(id); !errors.Is(err, errUnknown) {
		t.Fatalf("partial session loaded as an intact runner record: %v", err)
	}
	if err := first.PrepareWorktreeHistoryPurge(checkout, map[string]bool{id: true}); !errors.Is(err, blocked) {
		t.Fatalf("purge error = %v, want %v", err, blocked)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("archive should still exist after failed removal: %v", err)
	}
	first.Close()
	// A rollback can remove the live registry while the pending archive
	// persists. Startup must skip restoration in this state.
	if err := os.RemoveAll(session); err != nil {
		t.Fatal(err)
	}
	second := start(false)
	if second.piPurges != nil {
		t.Fatal("startup loaded pending purge intents")
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("startup completed a pending purge: %v", err)
	}
	if _, err := second.Transcript(id); !errors.Is(err, errUnknown) {
		t.Fatalf("purged history reappeared at startup: %v", err)
	}
	if err := second.PrepareWorktreeHistoryPurge(checkout, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(archive); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retried archive still exists: %v", err)
	}
	second.CompleteWorktreeHistoryPurge(checkout)
	second.Close()
	third := start(false)
	if third.piPurges != nil {
		t.Fatal("startup loaded purge intents")
	}
	if err := third.PrepareWorktreeHistoryPurge(checkout, nil); err != nil {
		t.Fatal(err)
	}
	if len(third.piPurges) != 0 {
		t.Fatalf("completed deletion left pending state: %v", third.piPurges)
	}
	if _, err := third.Transcript(id); !errors.Is(err, errUnknown) {
		t.Fatalf("purged history reappeared after completion: %v", err)
	}
}

func TestRetiredPiPurgeDoesNotRearchiveWhileCheckoutRemovalIsPending(t *testing.T) {
	t.Parallel()
	const id = "pihistorypending"
	dir, checkout := t.TempDir(), t.TempDir()
	session := wsdashboard.SessionDir(dir, id)
	archive := filepath.Join(dir, retiredPiHistoryDir, id)
	ended := map[string]bool{id: true}
	rec := Record{ReplyID: id, Backend: BackendPi, Lead: true, Root: checkout, WSKey: "fixture", ClosedAt: "2026-01-01T00:00:00Z"}
	if err := writeRecord(session, rec); err != nil {
		t.Fatal(err)
	}
	start := func() *Runner {
		r := NewRunner(Options{Dir: dir})
		t.Cleanup(r.Close)
		r.Start(nil)
		return r
	}
	createRetiredPiArchives(t, session, archive)
	first := start()
	if err := first.PrepareWorktreeHistoryPurge(checkout, ended); err != nil {
		t.Fatal(err)
	}
	// Git failed after archive removal, so the checkout and live registry
	// stay available for a retry across the daemon restart.
	first.Close()
	second := start()
	if _, err := os.Stat(archive); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successor rearchived the history pending checkout removal: %v", err)
	}
	if state, err := second.Get(id); err != nil || state.Status != StatusClosed {
		t.Fatalf("history before retry = %+v, %v", state, err)
	}
	if err := second.PrepareWorktreeHistoryPurge(checkout, ended); err != nil {
		t.Fatal(err)
	}
	second.ForgetClosed(id)
	if err := os.RemoveAll(session); err != nil {
		t.Fatal(err)
	}
	second.CompleteWorktreeHistoryPurge(checkout)
	if len(second.piPurges) != 0 {
		t.Fatalf("completed deletion left pending state: %v", second.piPurges)
	}
}

func TestRetiredPiHoldersKeepRunning(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	holders := newFakeHolders(t)
	const session = "legacypihistory"
	recordHolder := holders.add(holderSession{Kind: holderKindLead, ReplyID: session, Label: "custom-profile"})
	orphan := holders.add(holderSession{Kind: holderKindPiWorker, ReplyID: "legacy-orphan"})
	customOrphan := holders.add(holderSession{Kind: holderKindLead, ReplyID: "lead-orphan", Label: "custom-profile"})
	knownBackend := holders.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendPi, ReplyID: "other-orphan"})
	ordinaryOrphan := holders.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: "claude-orphan"})
	sessionDir := wsdashboard.SessionDir(dir, session)
	rec := Record{ReplyID: session, Root: dir, WSKey: "fixture", Profile: "custom-profile", Backend: BackendPi, HolderID: recordHolder, Lead: true, TurnOpen: true}
	if err := writeRecord(sessionDir, rec); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(sessionDir), []wslive.RingEntry{{Kind: "reply", Text: "retained Pi output"}}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(Options{Dir: dir, Holders: holders})
	t.Cleanup(r.Close)
	r.Start(nil)
	<-r.rejoined

	st, err := r.Get(session)
	if err != nil || st.Status != StatusClosed || st.Backend != BackendPi || st.ClosedAt == "" || st.ResumeCommand != "" {
		t.Fatalf("retired conversation = %+v, %v", st, err)
	}
	retained, err := readRecord(sessionDir)
	if err != nil || retained.Backend != BackendPi || retained.HolderID != recordHolder || retained.TurnOpen {
		t.Fatalf("retained record = %+v, %v", retained, err)
	}
	history, err := r.Transcript(session)
	if err != nil || len(history) != 1 || history[0].Text != "retained Pi output" {
		t.Fatalf("retained transcript = %+v, %v", history, err)
	}
	for name, run := range map[string]func() (State, error){
		"reopen":  func() (State, error) { return r.Reopen(session) },
		"wake":    func() (State, error) { return r.Send(session, "wake") },
		"handoff": func() (State, error) { return r.HandOff(session) },
	} {
		if _, err := run(); !errors.Is(err, errPiRetired) {
			t.Errorf("%s = %v, want retirement refusal", name, err)
		}
	}
	for _, id := range []string{recordHolder, orphan, customOrphan, knownBackend} {
		status, err := holders.Status(id)
		if err != nil || status.Child.State != "running" {
			t.Errorf("Pi holder %s = %+v, %v", id, status, err)
		}
	}
	if _, err := holders.Status(ordinaryOrphan); !errors.Is(err, wsholder.ErrDetached) {
		t.Errorf("ordinary orphan holder was not swept: %v", err)
	}
}

func TestRetiredPiRealHolderSurvivesStartup(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	for _, tt := range []struct {
		name string
		meta holderSession
	}{
		{"worker", holderSession{Kind: holderKindPiWorker, ReplyID: "legacy-orphan"}},
		{"custom lead", holderSession{Kind: holderKindLead, ReplyID: "lead-orphan", Label: "custom-profile"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			python := lookPython(t)
			manager := wsholdertest.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName), Python: python})
			t.Cleanup(manager.Close)
			host := manager
			meta, err := json.Marshal(tt.meta)
			if err != nil {
				t.Fatal(err)
			}
			id, err := manager.Launch(meta)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = manager.Stop(id) })
			child, err := host.Spawn(id, wsholder.SpawnSpec{Mode: "pipe", Argv: []string{python, "-c", "import sys; sys.stdin.read()"}, Cwd: dir})
			if err != nil {
				t.Fatal(err)
			}

			r := NewRunner(Options{Dir: dir, Holders: host})
			t.Cleanup(r.Close)
			r.Start(nil)
			<-r.rejoined

			status, err := host.Status(id)
			if err != nil || status.Child.State != "running" || status.Child.PID != child.PID {
				t.Fatalf("legacy holder child = %+v, %v", status.Child, err)
			}
		})
	}
}

func TestRetiredPiHolderBlocksWorktreeUntilExit(t *testing.T) {
	dir, checkout := t.TempDir(), t.TempDir()
	holders := newFakeHolders(t)
	const session = "boundpihistory"
	holder := holders.add(holderSession{Kind: holderKindPiWorker, ReplyID: session})
	rec := Record{
		ReplyID: session, Backend: BackendPi, HolderID: holder,
		Root: t.TempDir(), Cwd: checkout, WSKey: "fixture", Profile: "custom-profile", Parent: &leadParent,
	}
	if err := writeRecord(wsdashboard.SessionDir(dir, session), rec); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir, Holders: holders})
	t.Cleanup(r.Close)
	r.Start(nil)
	wait(t, "holder scan", r.rejoined)
	if st, err := r.Get(session); err != nil || st.Status != StatusClosed {
		t.Fatalf("retired history = %+v, %v", st, err)
	}
	bound := r.ActiveChildrenInWorktree(checkout)
	if len(bound) != 1 || bound[0].Address != AgentAddress(session) ||
		!bound[0].Live || bound[0].State == AgentClosed || bound[0].BoundBeforeRelease {
		t.Fatalf("release and reuse guard inputs for the live holder = %+v", bound)
	}
	holders.exit(holder, 0)
	if bound := r.ActiveChildrenInWorktree(checkout); len(bound) != 0 {
		t.Fatalf("exited holder still occupies the worktree: %+v", bound)
	}
}

func TestRetiredPiDescriptorOccupiesCheckoutUntilExit(t *testing.T) {
	dir, checkout := t.TempDir(), t.TempDir()
	holders := newFakeHolders(t)
	const session = "descriptorpi"
	cwd := filepath.Join(checkout, "pkg")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	holder := holders.add(holderSession{
		Kind: holderKindPiWorker, ReplyID: session, Cwd: cwd,
	})
	rec := Record{
		ReplyID: session, Backend: BackendPi, Cwd: checkout,
		WSKey: "fixture", Profile: "custom-profile", Parent: &leadParent,
	}
	if err := writeRecord(wsdashboard.SessionDir(dir, session), rec); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir, Holders: holders})
	t.Cleanup(r.Close)
	if !r.WorktreePiOccupied(checkout) {
		t.Fatal("unchecked inventory was taken for vacancy")
	}
	r.Start(nil)
	wait(t, "holder scan", r.rejoined)
	bound := r.ActiveChildrenInWorktree(checkout)
	if len(bound) != 1 || bound[0].Address != AgentAddress(session) || !bound[0].Live {
		t.Fatalf("live descriptor's release and reuse binding = %+v", bound)
	}
	if !r.WorktreePiOccupied(checkout) || r.WorktreePiOccupied(t.TempDir()) {
		t.Fatal("dashboard occupancy did not match the live descriptor's checkout")
	}
	holders.exit(holder, 0)
	holders.mu.Lock()
	holders.incomplete = true
	holders.mu.Unlock()
	if !r.WorktreePiOccupied(checkout) {
		t.Fatal("incomplete inventory was taken for vacancy")
	}
	holders.mu.Lock()
	holders.incomplete = false
	holders.mu.Unlock()
	if r.WorktreePiOccupied(checkout) {
		t.Fatal("exited descriptor still blocks dashboard deletion")
	}
}
