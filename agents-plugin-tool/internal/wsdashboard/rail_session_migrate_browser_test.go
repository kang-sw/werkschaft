//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// railMigrateTestPlan fixes one synthetic async admission outcome per source.
type railMigrateTestPlan struct {
	destination string
	job         string
	label       string
	legacy      bool
	refuse      bool
}

// railMigrateTestBridge is the synthetic SessionMigrationJobs seam: it admits
// immediately into a deterministic paused preparing view and only advances when
// the browser harness drives the control server. The daemon installs its real
// broker wake callback through SetSessionMigrationWake, so every transition
// travels over the real rail stream.
type railMigrateTestBridge struct {
	mu       sync.Mutex
	roots    map[string]string
	labels   map[string]string
	plans    map[string]railMigrateTestPlan
	views    []SessionMigrationView
	wake     func()
	admitted []SessionMigrationRequest
}

func (b *railMigrateTestBridge) SessionMigrationReadiness(_ context.Context, id string) (SessionMigrationReadiness, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return SessionMigrationReadiness{
		SourceReplyID: id, SourceRoot: b.roots[id], Label: b.labels[id],
		Eligible: true, CloneReady: true, MoveReady: true,
	}, nil
}

func (b *railMigrateTestBridge) AdmitSessionMigration(_ context.Context, req SessionMigrationRequest) (SessionMigrationResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan := b.plans[req.SourceReplyID]
	b.admitted = append(b.admitted, req)
	if plan.refuse {
		return SessionMigrationResult{}, &SessionMigrationRefusal{Ineligible: BlockTransition}
	}
	if plan.legacy {
		return SessionMigrationResult{ReplyID: plan.destination, Mode: req.Mode, Root: req.TargetRoot}, nil
	}
	view := SessionMigrationView{
		JobID: plan.job, SourceReplyID: req.SourceReplyID, ReplyID: plan.destination,
		Root: req.TargetRoot, Label: plan.label, Status: MigrationPreparing, Mode: req.Mode,
	}
	next := make([]SessionMigrationView, 0, len(b.views)+1)
	for _, existing := range b.views {
		if existing.JobID != plan.job {
			next = append(next, existing)
		}
	}
	b.views = append(next, view)
	return SessionMigrationResult{
		ReplyID: plan.destination, Mode: req.Mode, Root: req.TargetRoot,
		JobID: plan.job, Status: MigrationPreparing,
	}, nil
}

func (b *railMigrateTestBridge) ExecuteSessionMigration(ctx context.Context, req SessionMigrationRequest) (SessionMigrationResult, error) {
	return b.AdmitSessionMigration(ctx, req)
}

func (b *railMigrateTestBridge) SessionMigrationViews() []SessionMigrationView {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]SessionMigrationView(nil), b.views...)
}

func (b *railMigrateTestBridge) SetSessionMigrationWake(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wake = fn
}

func (b *railMigrateTestBridge) setViews(views []SessionMigrationView) {
	b.mu.Lock()
	b.views = append([]SessionMigrationView(nil), views...)
	b.mu.Unlock()
}

func (b *railMigrateTestBridge) wakeNow() {
	b.mu.Lock()
	fn := b.wake
	b.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (b *railMigrateTestBridge) requests() []SessionMigrationRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]SessionMigrationRequest(nil), b.admitted...)
}

type railMigrateControlView struct {
	JobID         string               `json:"job_id"`
	SourceReplyID string               `json:"source_reply_id"`
	ReplyID       string               `json:"reply_id"`
	Root          string               `json:"root"`
	Label         string               `json:"label"`
	Status        string               `json:"status"`
	Mode          SessionMigrationMode `json:"mode"`
	Fallback      bool                 `json:"fallback"`
	UpdatedAt     int64                `json:"updated_at"`
}

func seedRailMigrateSession(dir string, src *pageFake, id, root, label string, now time.Time) error {
	reg := Registration{
		ReplyID: id, Project: root, Harness: "claude", Hosted: true,
		RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now),
	}
	if err := WriteRegistration(dir, reg); err != nil {
		return err
	}
	if err := writeSessionLabel(SessionDir(dir, id), label); err != nil {
		return err
	}
	snap := &wslive.Snapshot{
		SchemaVersion: 1, ReplyID: id, Adapter: "claude",
		UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := os.WriteFile(wslive.SnapshotPath(SessionDir(dir, id)), raw, 0o600); err != nil {
		return err
	}
	src.putPage(id, PageContent{})
	src.set(id, SessionData{Fingerprint: now.String(), SnapshotUpdatedAt: now})
	return nil
}

func newRailMigrateControl(t *testing.T, d *Daemon, src *pageFake, dir string, bridge *railMigrateTestBridge) *httptest.Server {
	t.Helper()
	writeErr := func(w http.ResponseWriter, err error) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/views", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Views []railMigrateControlView `json:"views"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, err)
			return
		}
		views := make([]SessionMigrationView, 0, len(body.Views))
		for _, v := range body.Views {
			updated := v.UpdatedAt
			if updated == 0 && migrationStatusTerminal(v.Status) {
				updated = time.Now().UnixMilli()
			}
			views = append(views, SessionMigrationView{
				JobID: v.JobID, SourceReplyID: v.SourceReplyID, ReplyID: v.ReplyID,
				Root: v.Root, Label: v.Label, Status: v.Status, Mode: v.Mode,
				Fallback: v.Fallback, UpdatedAt: updated,
			})
		}
		bridge.setViews(views)
		bridge.wakeNow()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			ReplyID string `json:"reply_id"`
			Root    string `json:"root"`
			Label   string `json:"label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, err)
			return
		}
		if err := seedRailMigrateSession(dir, src, body.ReplyID, body.Root, body.Label, time.Now()); err != nil {
			writeErr(w, err)
			return
		}
		if err := d.setSessionLabel(body.ReplyID, body.Label); err != nil {
			writeErr(w, err)
			return
		}
		d.Index().Refresh()
		if _, ok := d.Index().PeekSession(body.ReplyID); !ok {
			writeErr(w, fmt.Errorf("destination %s was not indexed", body.ReplyID))
			return
		}
		bridge.wakeNow()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/retire", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			ReplyID string `json:"reply_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, err)
			return
		}
		if err := RemoveRegistration(dir, body.ReplyID); err != nil {
			writeErr(w, err)
			return
		}
		d.Index().Refresh()
		if _, ok := d.Index().PeekSession(body.ReplyID); ok {
			writeErr(w, fmt.Errorf("source %s was not retired from the index", body.ReplyID))
			return
		}
		bridge.wakeNow()
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// TestRailSessionMigrateBrowser renders the real dashboard against a synthetic
// SessionMigrationJobs bridge whose paused fold advances only through the
// control server. It exercises the unified Clone modal, async admission without
// navigation, broker-driven preparing/summarizing rail and placeholder updates,
// refresh survival, active destination handoff, Move-source completion in place,
// terminal failure/cancellation and refusal handling, absence of polling or a
// dedicated status route, and the legacy synchronous URL fallback.
func TestRailSessionMigrateBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	// WS_RAIL_CAPTURE_DIR is the existing allowlisted rail capture directory;
	// when set, the harness saves a screenshot of each migration state.
	shots := os.Getenv("WS_RAIL_CAPTURE_DIR")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_RAIL_CAPTURE_DIR must be absolute")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	dir, sourceRoot, crossRoot := t.TempDir(), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	src := newPageFake()
	now := time.Now()
	sources := map[string]struct{ label string }{
		"samelead":    {"Same Lead"},
		"crosslead":   {"Cross Lead"},
		"movelead":    {"Move Lead"},
		"faillead":    {"Failed Lead"},
		"cancellead":  {"Canceled Lead"},
		"refuselead":  {"Refused Lead"},
		"legacylead":  {"Legacy Lead"},
		"refusedlead": {"Unused"},
	}
	delete(sources, "refusedlead")
	for id, meta := range sources {
		if err := seedRailMigrateSession(dir, src, id, sourceRoot, meta.label, now); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	// The legacy synchronous fixture navigates straight to a destination that
	// the old daemon already published before answering.
	if err := seedRailMigrateSession(dir, src, "legacydest", crossRoot, "Legacy Destination", now); err != nil {
		t.Fatalf("seed legacy destination: %v", err)
	}
	bridge := &railMigrateTestBridge{
		roots:  map[string]string{},
		labels: map[string]string{},
		plans: map[string]railMigrateTestPlan{
			"samelead":   {destination: "inplacesame", job: "same-job", label: "Same Lead Clone"},
			"crosslead":  {destination: "crossdest", job: "cross-job", label: "Cross Lead Copy"},
			"movelead":   {destination: "movedest", job: "move-job", label: "Move Lead Moved"},
			"faillead":   {destination: "faildest", job: "fail-job", label: "Failed Lead"},
			"cancellead": {destination: "canceldest", job: "cancel-job", label: "Canceled Lead"},
			"refuselead": {refuse: true},
			"legacylead": {destination: "legacydest", legacy: true},
		},
	}
	for id, meta := range sources {
		bridge.roots[id] = sourceRoot
		bridge.labels[id] = meta.label
	}
	d := startIndexedDaemon(t, dir, src, time.Hour, withWorkspaces(t), func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
		o.noGitBadge = true
		o.SessionMigration = bridge
		seedPostCutoverFloor(t, o)
	})
	for _, root := range []string{sourceRoot, crossRoot} {
		if _, err := d.workspaces.add(root, false); err != nil {
			t.Fatalf("add workspace %s: %v", root, err)
		}
	}
	for id, meta := range sources {
		if err := d.setSessionLabel(id, meta.label); err != nil {
			t.Fatalf("label %s: %v", id, err)
		}
	}
	if err := d.setSessionLabel("legacydest", "Legacy Destination"); err != nil {
		t.Fatalf("label legacydest: %v", err)
	}
	d.Index().Refresh()
	d.broker.wake(railListRepoKey)
	waitIDs := make([]string, 0, len(sources)+1)
	for id := range sources {
		waitIDs = append(waitIDs, id)
	}
	waitIDs = append(waitIDs, "legacydest")
	wstestutil.Wait(t, "rail migration fixture sessions indexed", func() (bool, string) {
		if !d.Index().Loaded() {
			return false, "index not loaded"
		}
		for _, id := range waitIDs {
			if _, ok := d.Index().PeekSession(id); !ok {
				return false, "missing " + id
			}
		}
		return true, ""
	})
	base := endpointURL(d.Endpoint(), "")
	control := newRailMigrateControl(t, d, src, dir, bridge)
	cfg, err := json.Marshal(map[string]string{
		"source_root": sourceRoot,
		"cross_root":  crossRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/rail-session-migrate.browser.cjs", base, control.URL, shots, string(cfg))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rail session migration browser: %v", err)
	}
	got := bridge.requests()
	want := []SessionMigrationRequest{
		{SourceReplyID: "samelead", Mode: MigrationClone, TargetRoot: sourceRoot},
		{SourceReplyID: "crosslead", Mode: MigrationClone, TargetRoot: crossRoot},
		{SourceReplyID: "movelead", Mode: MigrationMove, TargetRoot: crossRoot},
		{SourceReplyID: "faillead", Mode: MigrationClone, TargetRoot: sourceRoot},
		{SourceReplyID: "cancellead", Mode: MigrationClone, TargetRoot: sourceRoot},
		{SourceReplyID: "refuselead", Mode: MigrationClone, TargetRoot: sourceRoot},
		{SourceReplyID: "legacylead", Mode: MigrationClone, TargetRoot: crossRoot},
	}
	if len(got) != len(want) {
		t.Fatalf("admitted requests = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("admitted request %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
