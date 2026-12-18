package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

type fakeSessionMigration struct {
	ready       SessionMigrationReadiness
	inspections int
	requests    []SessionMigrationRequest
	bounded     bool
	err         error
}

func (f *fakeSessionMigration) SessionMigrationReadiness(_ context.Context, id string) (SessionMigrationReadiness, error) {
	f.inspections++
	ready := f.ready
	ready.SourceReplyID = id
	return ready, nil
}

func (f *fakeSessionMigration) ExecuteSessionMigration(ctx context.Context, req SessionMigrationRequest) (SessionMigrationResult, error) {
	f.requests = append(f.requests, req)
	_, f.bounded = ctx.Deadline()
	return SessionMigrationResult{ReplyID: "dest", Mode: req.Mode, Root: req.TargetRoot, SourceRetired: req.Mode == MigrationMove}, f.err
}

const migrationOrigin = "http://127.0.0.1:8080"

func migrationHTTP(d *Daemon, path, method, peer, origin, body, lang string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	d.workspaceRoutes(mux)
	r := httptest.NewRequest(method, migrationOrigin+path, strings.NewReader(body))
	r.RemoteAddr = peer
	r.Header.Set("Origin", origin)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestSessionMigrationRouteGates(t *testing.T) {
	const local = "127.0.0.1:5000"
	const valid = `{"reply_id":"lead","mode":"clone","target_root":"/folder"}`
	for _, path := range []string{"/rail/sessions/migrate", "/rail/sessions/migrate/preview"} {
		for _, tc := range []struct {
			name, method, peer, origin, body string
			want                             int
		}{
			{"disabled", "POST", local, migrationOrigin, valid, 404},
			{"LAN", "POST", "192.168.0.2:5000", migrationOrigin, valid, 404},
			{"method", "GET", local, migrationOrigin, valid, 405},
			{"origin", "POST", local, "http://other.example", valid, 403},
			{"missing origin", "POST", local, "", valid, 403},
			{"JSON", "POST", local, migrationOrigin, "{", 400},
			{"size", "POST", local, migrationOrigin, strings.Repeat(" ", workspaceBodyLimit+1), 413},
			{"id", "POST", local, migrationOrigin, `{"reply_id":"../bad"}`, 400},
		} {
			t.Run(strings.TrimPrefix(path, "/rail/sessions/")+"/"+tc.name, func(t *testing.T) {
				f := &fakeSessionMigration{}
				d := &Daemon{}
				if tc.name != "disabled" {
					d.sessionMigration = f
				}
				w := migrationHTTP(d, path, tc.method, tc.peer, tc.origin, tc.body, "en")
				if w.Code != tc.want || f.inspections != 0 || len(f.requests) != 0 {
					t.Fatalf("response %d %s, want %d before any bridge call, bridge %+v", w.Code, w.Body, tc.want, f)
				}
			})
		}
	}
}

// Seed only cached rail state. No Git subprocess, listener or lister goroutine.
func migrationDashboard(t *testing.T, f SessionMigrationBridge, workspaces ...storedWorkspace) *Daemon {
	t.Helper()
	dir := t.TempDir()
	sandboxHome(t, dir)
	d := &Daemon{
		dir: dir, index: NewIndex(IndexOptions{}), sessionMigration: f,
		workspaces: &workspaceStore{list: workspaces}, layout: openRailLayoutStore(dir),
		rail: newRailLister(nil, nil, nil), broker: newBroker(&streamStats{}),
	}
	d.tierBadges.close()
	return d
}

func migrationPost(t *testing.T, d *Daemon, path string, body migrationBody, status int) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := migrationHTTP(d, path, "POST", "127.0.0.1:5000", migrationOrigin, string(raw), "ko")
	if w.Code != status {
		t.Fatalf("%s %s = %d %s, want %d", path, raw, w.Code, w.Body, status)
	}
	return w.Body.String()
}

func TestSessionMigrationRouteDaemonWiring(t *testing.T) {
	sandboxHome(t, t.TempDir())
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
		o.SessionMigration = &fakeSessionMigration{ready: SessionMigrationReadiness{Ineligible: MigrationNotHosted}}
	})
	code, _, raw := postJSON(t, f.base+sessionMigrationPreviewRoute, f.base, `{"reply_id":"livesession"}`)
	var got SessionMigrationReadiness
	if err := json.Unmarshal([]byte(raw), &got); err != nil || code != 200 || got.SourceReplyID != "livesession" || got.Ineligible != MigrationNotHosted {
		t.Fatalf("preview through daemon = %d %s (%v)", code, raw, err)
	}
}

func TestSessionMigrationRoutePreview(t *testing.T) {
	base := t.TempDir()
	path := func(name string) string { return filepath.Join(base, name) }
	plain, repo, linked, empty := path("plain"), path("repo"), path("linked"), path("empty")
	f := &fakeSessionMigration{ready: SessionMigrationReadiness{
		SourceRoot: plain, Label: "My lead", Eligible: true, CloneReady: true,
		MoveBlockers: []SessionMigrationBlocker{{Kind: BlockExec, Count: 2}},
	}}
	d := migrationDashboard(t, f,
		storedWorkspace{Path: plain}, storedWorkspace{Path: repo, Repo: true},
		storedWorkspace{Path: linked, Repo: true}, storedWorkspace{Path: empty, Repo: true})
	d.rail.repos[repo] = railRepo{Read: true, Entries: []railWorktreeEntry{
		{Path: repo, Branch: "main"}, {Path: path("topic"), Branch: "feature"}, {Path: path("pending")}, {Path: path("rejected")},
	}}
	d.rail.repos[linked] = railRepo{Read: true, Entries: []railWorktreeEntry{
		{Path: path("a")}, {Path: path("z")},
	}}
	d.rail.repos[empty] = railRepo{Read: true}
	doc := emptyLayout()
	doc.WorkspaceOrder = []string{plain, repo, linked, empty}
	doc.Workspaces[repo] = &railLayoutWS{WorktreeOrder: []string{path("topic"), repo}}
	doc.Workspaces[linked] = &railLayoutWS{WorktreeOrder: []string{path("z"), path("a")}}
	replaceLayoutForTest(t, d.layout, doc)
	if _, err := d.layout.mutateAdmissions(func([]railAdmissionRecord) ([]railAdmissionRecord, error) {
		return []railAdmissionRecord{
			{Repository: repo, Path: path("topic"), State: "admitted", Origin: "user"},
			{Repository: repo, Path: path("rejected"), State: "rejected", Origin: "detected"},
			{Repository: linked, Path: path("a"), State: "admitted", Origin: "user"},
			{Repository: linked, Path: path("z"), State: "admitted", Origin: "user"},
		}, nil
	}); err != nil {
		t.Fatal(err)
	}

	preview := func(source string) []migrationTarget {
		t.Helper()
		f.ready.SourceRoot = source
		raw := migrationPost(t, d, sessionMigrationPreviewRoute, migrationBody{ReplyID: "lead"}, 200)
		var got struct {
			SessionMigrationReadiness
			Targets []migrationTarget `json:"targets"`
		}
		want := f.ready
		want.SourceReplyID = "lead"
		if err := json.Unmarshal([]byte(raw), &got); err != nil || !reflect.DeepEqual(got.SessionMigrationReadiness, want) || len(got.Targets) != 4 {
			t.Fatalf("preview = %s (%v)", raw, err)
		}
		return got.Targets
	}
	got := preview(plain)
	want := []migrationTarget{
		{Workspace: plain, Name: "plain", Current: true, Disabled: "no_target"},
		{Workspace: repo, Name: "repo", Repo: true, Default: repo, Worktrees: &[]migrationWorktree{
			{Path: path("topic"), Branch: "feature"}, {Path: repo, Branch: "main", Primary: true},
		}},
		{Workspace: linked, Name: "linked", Repo: true, Default: path("z"), Worktrees: &[]migrationWorktree{
			{Path: path("z")}, {Path: path("a")},
		}},
		{Workspace: empty, Name: "empty", Repo: true, Disabled: "no_target", Worktrees: &[]migrationWorktree{}},
	}
	if !reflect.DeepEqual(got, want) {
		raw, _ := json.Marshal(got)
		t.Fatalf("unexpected preview targets %s", raw)
	}
	got = preview(repo)
	if got[0].Default != plain || got[0].Current || got[0].Worktrees != nil || got[1].Default != path("topic") || !(*got[1].Worktrees)[1].Current {
		t.Fatalf("current primary or plain folder = %+v", got)
	}
	for _, root := range []string{repo, linked, path("pending"), path("rejected")} {
		migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: root}, 400)
	}
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: path("a")}, 200)
	// The worktree was offered at preview but has now left the live list.
	d.rail.repos[linked] = railRepo{Read: true}
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: path("a")}, 400)
	if len(f.requests) != 1 || f.requests[0].TargetRoot != path("a") {
		t.Fatalf("executed %+v", f.requests)
	}
}

func TestSessionMigrationRouteExecute(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	f := &fakeSessionMigration{}
	d := migrationDashboard(t, f, storedWorkspace{Path: source}, storedWorkspace{Path: target})
	// An indexed hosted root avoids a second lease scan at execution.
	reg := Registration{ReplyID: "lead", Project: source, Hosted: true, Unlisted: true}
	d.index.mu.Lock()
	d.index.putEntryLocked(reg.ReplyID, &indexEntry{session: Session{Registration: reg}})
	d.index.mu.Unlock()
	for _, body := range []migrationBody{
		{ReplyID: "lead", Mode: "copy", TargetRoot: target},
		{ReplyID: "lead", Mode: MigrationClone, TargetRoot: "relative"},
		{ReplyID: "lead", Mode: MigrationMove, TargetRoot: filepath.Join(target, "other")},
		{ReplyID: "lead", Mode: MigrationMove, TargetRoot: source},
	} {
		migrationPost(t, d, sessionMigrationRoute, body, 400)
	}
	if len(f.requests) > 0 {
		t.Fatalf("invalid request reached runner: %+v", f.requests)
	}
	for i, mode := range []SessionMigrationMode{MigrationMove, MigrationClone} {
		before := d.broker.current()
		raw := migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: mode, TargetRoot: target + "/unused/.."}, 200)
		var got struct {
			ReplyID string               `json:"reply_id"`
			Mode    SessionMigrationMode `json:"mode"`
			Root    string               `json:"root"`
			Retired *bool                `json:"source_retired"`
			URL     string               `json:"url"`
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got.ReplyID != "dest" || got.Mode != mode || got.Root != target || got.Retired == nil || *got.Retired != (mode == MigrationMove) || got.URL != "/s/dest" {
			t.Fatalf("execute = %s (%v)", raw, err)
		}
		want := SessionMigrationRequest{SourceReplyID: "lead", Mode: mode, TargetRoot: target}
		if f.inspections != 0 || len(f.requests) != i+1 || f.requests[i] != want || !f.bounded || d.broker.unchangedSince([]string{railListRepoKey}, before) {
			t.Fatalf("expected bounded execution of %+v and a rail wake, got %+v", want, f)
		}
	}
}

type migrationHTTPError int

func (e migrationHTTPError) Error() string   { return "request failed" }
func (e migrationHTTPError) HTTPStatus() int { return int(e) }

type fakeSessionMigrationJobs struct {
	mu          sync.Mutex
	ready       SessionMigrationReadiness
	inspections int
	admitted    []SessionMigrationRequest
	executed    []SessionMigrationRequest
	bounded     bool
	err         error
	result      SessionMigrationResult
	views       []SessionMigrationView
	admitViews  []SessionMigrationView
	wake        func()
}

func (f *fakeSessionMigrationJobs) SessionMigrationReadiness(_ context.Context, id string) (SessionMigrationReadiness, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspections++
	ready := f.ready
	ready.SourceReplyID = id
	return ready, nil
}

func (f *fakeSessionMigrationJobs) ExecuteSessionMigration(_ context.Context, req SessionMigrationRequest) (SessionMigrationResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.executed = append(f.executed, req)
	return SessionMigrationResult{ReplyID: "dest", Mode: req.Mode, Root: req.TargetRoot, SourceRetired: req.Mode == MigrationMove}, f.err
}

func (f *fakeSessionMigrationJobs) AdmitSessionMigration(ctx context.Context, req SessionMigrationRequest) (SessionMigrationResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.admitted = append(f.admitted, req)
	_, f.bounded = ctx.Deadline()
	if f.err != nil {
		return SessionMigrationResult{}, f.err
	}
	res := f.result
	if res.ReplyID == "" {
		res = SessionMigrationResult{ReplyID: "dest", Mode: req.Mode, Root: req.TargetRoot, JobID: "job-1", Status: MigrationPreparing}
	}
	if res.Mode == "" {
		res.Mode = req.Mode
	}
	if res.Root == "" {
		res.Root = req.TargetRoot
	}
	if len(f.admitViews) > 0 {
		f.views = append([]SessionMigrationView(nil), f.admitViews...)
	}
	return res, nil
}

func (f *fakeSessionMigrationJobs) SessionMigrationViews() []SessionMigrationView {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SessionMigrationView(nil), f.views...)
}

func (f *fakeSessionMigrationJobs) SetSessionMigrationWake(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wake = fn
}

func (f *fakeSessionMigrationJobs) setReady(ready SessionMigrationReadiness) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready = ready
}

func (f *fakeSessionMigrationJobs) setViews(views ...SessionMigrationView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.views = append([]SessionMigrationView(nil), views...)
}

func (f *fakeSessionMigrationJobs) setResult(res SessionMigrationResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.result = res
}

func (f *fakeSessionMigrationJobs) setAdmitViews(views ...SessionMigrationView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.admitViews = append([]SessionMigrationView(nil), views...)
}

func (f *fakeSessionMigrationJobs) wakeNow() {
	f.mu.Lock()
	fn := f.wake
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fakeSessionMigrationJobs) snapshot() (inspections int, admitted, executed []SessionMigrationRequest, bounded bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inspections, append([]SessionMigrationRequest(nil), f.admitted...), append([]SessionMigrationRequest(nil), f.executed...), f.bounded
}

func TestSessionMigrationRouteJobsBridgeAdmission(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	f := &fakeSessionMigrationJobs{ready: SessionMigrationReadiness{SourceRoot: source, Eligible: true, CloneReady: true, MoveReady: true}}
	d := migrationDashboard(t, f, storedWorkspace{Path: source}, storedWorkspace{Path: target})
	before := d.broker.current()
	gen := d.migrationGen.Load()
	raw := migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationClone, TargetRoot: target}, 200)
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatalf("admission response %s: %v", raw, err)
	}
	for _, key := range []string{"reply_id", "mode", "root", "source_retired", "url", "job_id", "status"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("admission response %s lacks %q", raw, key)
		}
	}
	if fields["reply_id"] != "dest" || fields["mode"] != string(MigrationClone) || fields["root"] != target || fields["url"] != "/s/dest" || fields["job_id"] != "job-1" || fields["status"] != MigrationPreparing || fields["source_retired"] != false {
		t.Fatalf("admission response = %s", raw)
	}
	inspections, admitted, executed, bounded := f.snapshot()
	want := SessionMigrationRequest{SourceReplyID: "lead", Mode: MigrationClone, TargetRoot: target}
	if inspections != 1 || len(admitted) != 1 || admitted[0] != want || len(executed) != 0 || !bounded || d.broker.unchangedSince([]string{railListRepoKey}, before) || d.migrationGen.Load() <= gen {
		t.Fatalf("admission bridge=%+v inspections=%d bounded=%v gen=%d->%d", admitted, inspections, bounded, gen, d.migrationGen.Load())
	}
	// Move admission stays non-blocking and does not claim retirement yet.
	f.setResult(SessionMigrationResult{ReplyID: "movedest", Mode: MigrationMove, Root: target, JobID: "job-2", Status: MigrationPreparing, SourceRetired: false})
	raw = migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: target}, 200)
	var moveFields map[string]any
	if err := json.Unmarshal([]byte(raw), &moveFields); err != nil {
		t.Fatalf("move admission response %s: %v", raw, err)
	}
	if moveFields["reply_id"] != "movedest" || moveFields["mode"] != string(MigrationMove) || moveFields["root"] != target || moveFields["url"] != "/s/movedest" || moveFields["job_id"] != "job-2" || moveFields["status"] != MigrationPreparing || moveFields["source_retired"] != false {
		t.Fatalf("move admission response = %s", raw)
	}
	_, admitted, executed, _ = f.snapshot()
	if len(admitted) != 2 || len(executed) != 0 {
		t.Fatalf("admitted=%+v executed=%+v", admitted, executed)
	}
}

func TestSessionMigrationRouteLegacySyncResponseShape(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	f := &fakeSessionMigration{}
	d := migrationDashboard(t, f, storedWorkspace{Path: source}, storedWorkspace{Path: target})
	f.ready.SourceRoot = source
	raw := migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationClone, TargetRoot: target}, 200)
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatalf("sync response %s: %v", raw, err)
	}
	for _, key := range []string{"reply_id", "mode", "root", "source_retired", "url"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("sync response %s lacks legacy field %q", raw, key)
		}
	}
	for _, key := range []string{"job_id", "status"} {
		if _, ok := fields[key]; ok {
			t.Errorf("sync response %s unexpectedly has %q", raw, key)
		}
	}
}

func TestSessionMigrationRoutePreviewJobsAndCurrentClone(t *testing.T) {
	base := t.TempDir()
	plain, repo, linked := filepath.Join(base, "plain"), filepath.Join(base, "repo"), filepath.Join(base, "linked")
	f := &fakeSessionMigrationJobs{ready: SessionMigrationReadiness{SourceRoot: plain, Eligible: true, CloneReady: true}}
	f.setViews(SessionMigrationView{JobID: "job-preview", SourceReplyID: "lead", ReplyID: "dest", Root: plain, Status: MigrationSummarizing, Mode: MigrationClone})
	d := migrationDashboard(t, f, storedWorkspace{Path: plain}, storedWorkspace{Path: repo, Repo: true})
	d.rail.repos[repo] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: repo, Branch: "main"}, {Path: linked, Branch: "topic"}}}
	doc := emptyLayout()
	doc.WorkspaceOrder = []string{plain, repo}
	replaceLayoutForTest(t, d.layout, doc)
	if _, err := d.layout.mutateAdmissions(func([]railAdmissionRecord) ([]railAdmissionRecord, error) {
		return []railAdmissionRecord{{Repository: repo, Path: linked, State: "admitted", Origin: "user"}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	preview := func(source string) (SessionMigrationReadiness, []migrationTarget, bool) {
		t.Helper()
		f.setReady(SessionMigrationReadiness{SourceRoot: source, Eligible: true, CloneReady: true})
		raw := migrationPost(t, d, sessionMigrationPreviewRoute, migrationBody{ReplyID: "lead"}, 200)
		var got struct {
			SessionMigrationReadiness
			Targets      []migrationTarget `json:"targets"`
			CurrentClone bool              `json:"current_clone"`
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("preview %s: %v", raw, err)
		}
		return got.SessionMigrationReadiness, got.Targets, got.CurrentClone
	}
	ready, targets, currentClone := preview(plain)
	if ready.JobID != "job-preview" || ready.Status != MigrationSummarizing || !currentClone {
		t.Fatalf("plain preview readiness=%+v current_clone=%v", ready, currentClone)
	}
	if targets[0].Workspace != plain || !targets[0].Current || targets[0].Default != "" || targets[0].Disabled != "no_target" {
		t.Fatalf("plain current target = %+v", targets[0])
	}
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationClone, TargetRoot: plain}, 200)
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: plain}, 400)

	ready, targets, currentClone = preview(linked)
	if !currentClone {
		t.Fatalf("repo worktree preview current_clone=false targets=%+v", targets)
	}
	if targets[1].Workspace != repo || targets[1].Worktrees == nil {
		t.Fatalf("repo target = %+v", targets[1])
	}
	foundCurrent := false
	for _, wt := range *targets[1].Worktrees {
		if wt.Path == linked && wt.Current {
			foundCurrent = true
		}
	}
	if !foundCurrent {
		t.Fatalf("repo preview lacks current worktree %s: %+v", linked, targets[1].Worktrees)
	}
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationClone, TargetRoot: linked}, 200)
	migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: linked}, 400)
	_, admitted, executed, _ := f.snapshot()
	if len(admitted) != 2 || admitted[0].TargetRoot != plain || admitted[1].TargetRoot != linked || admitted[0].Mode != MigrationClone || admitted[1].Mode != MigrationClone || len(executed) != 0 {
		t.Fatalf("same-root admission reached bridge as %+v executed=%+v", admitted, executed)
	}
	if ready.SourceRoot != linked {
		t.Fatalf("preview source root = %q, want %q", ready.SourceRoot, linked)
	}
}

func TestSessionMigrationRouteErrors(t *testing.T) {
	target := t.TempDir()
	f := &fakeSessionMigration{ready: SessionMigrationReadiness{SourceRoot: t.TempDir()}}
	d := migrationDashboard(t, f, storedWorkspace{Path: target})
	body := migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: target}
	for _, refusal := range []*SessionMigrationRefusal{
		{Blockers: []SessionMigrationBlocker{{Kind: BlockChildren, Count: 1, Items: []string{"kid"}}, {Kind: BlockTurn}}},
		{Blockers: []SessionMigrationBlocker{{Kind: BlockMailCapacity, Count: 201}}},
		{Ineligible: MigrationRetired, Blockers: []SessionMigrationBlocker{}},
	} {
		f.err = fmt.Errorf("wrapped: %w", refusal)
		raw := migrationPost(t, d, sessionMigrationRoute, body, 409)
		var got struct {
			Error      string
			Ineligible string
			Blockers   []SessionMigrationBlocker
		}
		code := refusal.Ineligible
		if code == "" {
			code = refusal.Blockers[0].Kind
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Error != wsi18n.T("ko", "js.rail.mig."+code) || got.Ineligible != refusal.Ineligible || !reflect.DeepEqual(got.Blockers, refusal.Blockers) {
			t.Fatalf("refusal = %s (%v)", raw, err)
		}
	}
	for _, status := range []int{400, 409} {
		f.err = fmt.Errorf("wrapped: %w", migrationHTTPError(status))
		if raw := migrationPost(t, d, sessionMigrationRoute, body, status); strings.TrimSpace(raw) != "request failed" {
			t.Fatalf("status error = %s", raw)
		}
	}
	f.err = errors.New("private failure")
	if raw := migrationPost(t, d, sessionMigrationRoute, body, 500); strings.TrimSpace(raw) != wsi18n.T("ko", "rail.mig.failed") {
		t.Fatalf("server error = %s", raw)
	}
}

func TestSessionMigrationRouteClientKeys(t *testing.T) {
	for _, lang := range wsi18n.Languages() {
		client := wsi18n.ClientTable(lang.Code)
		for _, code := range []string{MigrationUnknown, MigrationNotHosted, MigrationChild, MigrationCompanion, MigrationClosed, MigrationRetired,
			BlockTurn, BlockCompacting, BlockHolding, BlockTransition, BlockApprovals, BlockMail, BlockMailCapacity, BlockChildren, BlockExec, BlockExecUnbound, BlockWorktree, "no_target"} {
			if text := client["js.rail.mig."+code]; text == "" || text != migrationReason(lang.Code, code) {
				t.Errorf("%s missing migration reason %s", lang.Code, code)
			}
		}
		capText := client["js.rail.mig."+BlockMailCapacity]
		if capText == client["js.rail.mig."+BlockMail] || !strings.Contains(capText, "200") {
			t.Errorf("%s mail_capacity text %q must carry distinct 200-message drain remedy (mail=%q)", lang.Code, capText, client["js.rail.mig."+BlockMail])
		}
	}
}

func TestSessionMigrationMailCapacityPreviewAndRefusal(t *testing.T) {
	target := t.TempDir()
	f := &fakeSessionMigration{
		ready: SessionMigrationReadiness{
			SourceRoot:   t.TempDir(),
			Eligible:     true,
			CloneReady:   true,
			MoveReady:    false,
			MoveBlockers: []SessionMigrationBlocker{{Kind: BlockMailCapacity, Count: 201}},
		},
		err: &SessionMigrationRefusal{
			Blockers: []SessionMigrationBlocker{{Kind: BlockMailCapacity, Count: 201}},
		},
	}
	d := migrationDashboard(t, f, storedWorkspace{Path: target})

	previewRaw := migrationPost(t, d, sessionMigrationPreviewRoute, migrationBody{ReplyID: "lead"}, 200)
	var gotPreview SessionMigrationReadiness
	if err := json.Unmarshal([]byte(previewRaw), &gotPreview); err != nil {
		t.Fatal(err)
	}
	if !gotPreview.CloneReady || gotPreview.MoveReady || !reflect.DeepEqual(gotPreview.MoveBlockers, f.ready.MoveBlockers) {
		t.Fatalf("preview = %+v, want clone_ready=true move_ready=false move_blockers=%+v", gotPreview, f.ready.MoveBlockers)
	}

	execRaw := migrationPost(t, d, sessionMigrationRoute, migrationBody{ReplyID: "lead", Mode: MigrationMove, TargetRoot: target}, 409)
	var gotRefusal struct {
		Error      string                    `json:"error"`
		Ineligible string                    `json:"ineligible"`
		Blockers   []SessionMigrationBlocker `json:"blockers"`
	}
	if err := json.Unmarshal([]byte(execRaw), &gotRefusal); err != nil {
		t.Fatal(err)
	}
	wantErr := wsi18n.T("ko", "js.rail.mig."+BlockMailCapacity)
	if gotRefusal.Error != wantErr || gotRefusal.Ineligible != "" || !reflect.DeepEqual(gotRefusal.Blockers, f.ready.MoveBlockers) {
		t.Fatalf("409 refusal = %+v, want error=%q blockers=%+v", gotRefusal, wantErr, f.ready.MoveBlockers)
	}
}
