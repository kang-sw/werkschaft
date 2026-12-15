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
func migrationDashboard(t *testing.T, f *fakeSessionMigration, workspaces ...storedWorkspace) *Daemon {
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
