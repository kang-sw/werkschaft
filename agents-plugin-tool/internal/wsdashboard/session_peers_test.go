package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func sessionPeersFixture(t *testing.T) *Daemon {
	t.Helper()
	now := time.Now()
	d := &Daemon{dir: t.TempDir(), endpoint: Endpoint{Token: "peer-discovery-token"}, snapshots: &SnapshotCache{}}
	d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
	d.rail = &railLister{repos: map[string]railRepo{filepath.Clean("/repo"): {Read: true, Entries: []railWorktreeEntry{
		{Path: filepath.Clean("/repo"), Branch: "develop"}, {Path: filepath.Clean("/linked"), Branch: "topic"},
	}}}}
	d.snapshots.load = func(string) (parsedSnapshot, error) {
		t.Fatal("discovery read a snapshot file")
		return parsedSnapshot{}, nil
	}
	d.rail.read = func(string, []Registration) (RepoWorktrees, error) {
		t.Fatal("discovery scheduled Git")
		return RepoWorktrees{}, nil
	}
	add := func(id, root, parent string, edit func(*Session)) {
		reg := Registration{ReplyID: id, Project: filepath.Clean(root), GitCommonDir: filepath.Join("/repo", ".git"), Harness: "codex", Hosted: true, HeartbeatAt: now.Format(time.RFC3339), ParentReplyID: parent}
		s := Session{Registration: reg, Label: "label " + id}
		if edit != nil {
			edit(&s)
		}
		d.index.sessions[id] = &indexEntry{session: s}
		d.index.publishRowsForTest()
	}
	add("caller", "/repo", "", nil)
	add("same", "/repo", "", nil)
	add("cross", "/linked", "", nil)
	add("stopped", "/repo", "", func(s *Session) { s.HostStopped = true; s.HostExitReason = "stop" })
	add("hidden", "/repo", "", func(s *Session) { s.Hidden = true })
	add("closed", "/repo", "", func(s *Session) { s.EndedAt = now.Format(time.RFC3339) })
	add("unlisted", "/repo", "", func(s *Session) { s.Unlisted = true })
	add("outside", "/elsewhere", "", func(s *Session) { s.GitCommonDir = filepath.Join("/elsewhere", ".git") })
	add("child", "/repo", "caller", nil)
	add("sibling", "/linked", "caller", nil)
	add("cousin", "/repo", "same", nil)
	add("grandchild", "/repo", "child", nil)
	add("closedchild", "/repo", "caller", func(s *Session) { s.EndedAt = now.Format(time.RFC3339) })
	add("unlistedchild", "/repo", "caller", func(s *Session) { s.Unlisted = true })
	// Hosted live snapshots win over any file-backed evidence.
	d.snapshots.SetLive(d.dir, "same", wslive.Snapshot{Adapter: "codex", UpdatedAt: now.UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	d.snapshots.SetLive(d.dir, "cross", wslive.Snapshot{Adapter: "codex", UpdatedAt: now.UnixMilli(), Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}}})
	return d
}

func TestWorkspacePeersRootAndChildVisibility(t *testing.T) {
	d := sessionPeersFixture(t)
	for _, tc := range []struct {
		caller string
		want   []string
	}{
		{"caller", []string{"id:cross", "id:same", "id:stopped"}},
		{"child", []string{"id:caller", "id:sibling"}},
		{"grandchild", []string{"id:child"}},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			rows, err := d.WorkspacePeers(tc.caller)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, row := range rows {
				got = append(got, row.Mailbox)
				wantRole := ""
				if tc.caller != "caller" {
					wantRole = "sibling"
					if row.Mailbox == "id:caller" || tc.caller == "grandchild" {
						wantRole = "parent"
					}
				}
				if row.Role != wantRole {
					t.Fatalf("role: %+v, want %s", row, wantRole)
				}
				if row.Label == "" || row.Worktree == "" || row.Branch == "" || row.Harness != "codex" {
					t.Fatalf("incomplete peer: %+v", row)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("peers = %v, want %v", got, tc.want)
			}
			if tc.caller == "caller" {
				if rows[0].Status != "running" || rows[1].Status != "idle" || rows[2].Status != "stopped" {
					t.Fatalf("statuses = %+v", rows)
				}
				raw, _ := json.Marshal(rows)
				if strings.Contains(string(raw), `"role"`) {
					t.Fatalf("root roles must be omitted: %s", raw)
				}
			}
		})
	}
	// Runner lineage, including an older registration with no parent field,
	// takes precedence over presentation nesting and uses no key-store scan.
	d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{
		"child":   {ReplyID: "child", Parent: &AgentRecordParent{ReplyID: "caller"}},
		"sibling": {ReplyID: "sibling", Parent: &AgentRecordParent{ReplyID: "caller"}},
		"same":    {ReplyID: "same", Lead: true, ClosedAt: time.Now().Format(time.RFC3339)},
	}}
	d.index.sessions["child"].session.ParentReplyID = ""
	d.index.publishRowsForTest()
	rows, err := d.WorkspacePeers("child")
	if err != nil || len(rows) != 2 || rows[0].Role != "parent" || rows[1].Role != "sibling" {
		t.Fatalf("runner family = %+v, %v", rows, err)
	}
	rows, err = d.WorkspacePeers("caller")
	if err != nil || len(rows) != 2 {
		t.Fatalf("runner closure = %+v, %v", rows, err)
	}
	if calls := d.index.sessionsCalls.Load(); calls != 0 {
		t.Fatalf("peer/filter oracle allocated full Sessions %d times", calls)
	}
}

func TestWorkspacePeersCallerOwnsOutput(t *testing.T) {
	d := sessionPeersFixture(t)
	first, err := d.WorkspacePeers("caller")
	if err != nil || len(first) == 0 {
		t.Fatalf("peers=%+v err=%v", first, err)
	}
	want := append([]SessionPeer(nil), first...)
	first[0] = SessionPeer{Mailbox: "caller edit"}
	next, err := d.WorkspacePeers("caller")
	if err != nil || !reflect.DeepEqual(next, want) {
		t.Fatalf("caller edit leaked: peers=%+v err=%v", next, err)
	}
	d.index.sessions["cross"].session.Label = "new label"
	d.index.publishRowsForTest()
	latest, err := d.WorkspacePeers("caller")
	if err != nil || latest[0].Label != "new label" || !reflect.DeepEqual(next, want) {
		t.Fatalf("later projection changed caller-owned rows: next=%+v latest=%+v err=%v", next, latest, err)
	}
	if calls := d.index.sessionsCalls.Load(); calls != 0 {
		t.Fatalf("peers allocated full Sessions %d times", calls)
	}
}

func TestWorkspacePeersMemoryOnlyAndHTTPAuth(t *testing.T) {
	d := sessionPeersFixture(t)
	handler := d.Handler()
	request := func(method, requester, token, origin, peer, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+SessionPeersPath+"?requester="+requester, nil)
		req.RemoteAddr = peer
		if host != "" {
			req.Host = host
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	// Cold and repeated authenticated requests have zero instrumented file ops;
	// the machine route also skips the browser cookie's common stat baseline.
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 20 {
		res := request("GET", "caller", d.endpoint.Token, "", "127.0.0.1:1234", "")
		if res.Code != 200 || !strings.Contains(res.Body.String(), `"mailbox":"id:cross"`) {
			t.Fatalf("HTTP peers = %d %s", res.Code, res.Body)
		}
	}
	if got := wsstate.FileIOCounters()["file_io_total"] - before; got != 0 {
		t.Fatalf("file operations per 20 queries = %d, want 0", got)
	}
	t.Log("20 authenticated queries: file_io_total delta=0; snapshot loads=0; Git reads=0")
	for _, tc := range []struct {
		name, method, token, origin, peer, host string
		want                                    int
	}{
		{"missing bearer", "GET", "", "", "127.0.0.1:1234", "", 401},
		{"wrong bearer", "GET", "wrong", "", "127.0.0.1:1234", "", 401},
		{"browser origin", "GET", d.endpoint.Token, "http://127.0.0.1", "127.0.0.1:1234", "", 403},
		{"remote", "GET", d.endpoint.Token, "", "192.0.2.1:1234", "", 401},
		{"rebound host", "GET", d.endpoint.Token, "", "127.0.0.1:1234", "evil.example", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := request(tc.method, "caller", tc.token, tc.origin, tc.peer, tc.host)
			if res.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.want, res.Body)
			}
		})
	}
	req := httptest.NewRequest("POST", "http://127.0.0.1"+SessionPeersPath, nil)
	res := httptest.NewRecorder()
	d.handleSessionPeers(res, req)
	if res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", res.Code)
	}
	if res := request("GET", "bad/id", d.endpoint.Token, "", "127.0.0.1:1234", ""); res.Code != 400 {
		t.Fatalf("invalid requester = %d", res.Code)
	}
	if res := request("GET", "unknown", d.endpoint.Token, "", "127.0.0.1:1234", ""); res.Body.String() != "[]\n" {
		t.Fatalf("unknown requester = %s", res.Body)
	}
}

func TestWorkspacePeersPlainFoldersAndUnknownBranch(t *testing.T) {
	d := sessionPeersFixture(t)
	d.rail = nil
	d.workspaces = &workspaceStore{list: []storedWorkspace{{Path: filepath.Clean("/plain")}, {Path: filepath.Clean("/plain/nested")}}}
	for id, root := range map[string]string{"caller": "/plain/nested/a", "same": "/plain/nested/b", "cross": "/plain/other"} {
		s := &d.index.sessions[id].session
		s.Project, s.GitCommonDir = filepath.Clean(root), ""
		d.index.publishRowsForTest()
	}
	rows, err := d.WorkspacePeers("caller")
	if err != nil || len(rows) != 1 || rows[0].Mailbox != "id:same" || rows[0].Branch != "" {
		t.Fatalf("plain peers = %+v, %v", rows, err)
	}
}

func TestWorkspacePeersDetachedBranch(t *testing.T) {
	d := sessionPeersFixture(t)
	repo := d.rail.repos[filepath.Clean("/repo")]
	repo.Entries[1].Detached = true
	d.snapshots.SetLive(d.dir, "cross", wslive.Snapshot{Repo: &wslive.Repo{Branch: "old-branch"}})
	rows, err := d.WorkspacePeers("caller")
	if err != nil || len(rows) != 3 || rows[0].Mailbox != "id:cross" || rows[0].Branch != "" {
		t.Fatalf("detached peers = %+v, %v", rows, err)
	}
}

func TestWorkspacePeersRigStudioBidirectional(t *testing.T) {
	d := sessionPeersFixture(t)
	d.index.sessions["studio"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "studio", Project: "/packs/studio", Hosted: true, Unlisted: true, Harness: "codex"}}}
	d.index.publishRowsForTest()
	d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{"studio": {ReplyID: "studio", Lead: true, CompanionRole: "rig-studio"}}}
	for _, tc := range []struct {
		caller string
		want   []string
	}{
		{"caller", []string{"id:cross", "id:same", "id:stopped", "id:studio"}},
		{"studio", []string{"id:caller", "id:cross", "id:outside", "id:same"}},
		{"child", []string{"id:caller", "id:sibling"}},
	} {
		rows, err := d.WorkspacePeers(tc.caller)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, row := range rows {
			got = append(got, row.Mailbox)
			if row.Mailbox == "id:studio" && row.Role != "rig-studio" {
				t.Fatalf("Studio role: %+v", row)
			}
			if tc.caller == "studio" && row.Role != "dashboard-lead" {
				t.Fatalf("lead role: %+v", row)
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s peers = %v, want %v", tc.caller, got, tc.want)
		}
	}
	for _, edit := range []func(*Session){
		func(s *Session) { s.Hidden = true },
		func(s *Session) { s.EndedAt = time.Now().Format(time.RFC3339) },
	} {
		s := d.index.sessions["studio"].session
		edit(&d.index.sessions["studio"].session)
		d.index.publishRowsForTest()
		rows, _ := d.WorkspacePeers("caller")
		for _, row := range rows {
			if row.Mailbox == "id:studio" {
				t.Fatalf("inactive studio visible: %+v", row)
			}
		}
		d.index.sessions["studio"].session = s
		d.index.publishRowsForTest()
	}
	// The rail's input projection still excludes unlisted Studio sessions.
	if calls := d.index.sessionsCalls.Load(); calls != 0 {
		t.Fatalf("cross-project Rig Studio oracle allocated full Sessions %d times", calls)
	}
	d.snapshots.load = func(string) (parsedSnapshot, error) { return parsedSnapshot{}, nil }
	d.rail.read = func(string, []Registration) (RepoWorktrees, error) { return RepoWorktrees{}, nil }
	d.rail.pending = map[string]bool{}
	d.railBaseView(d.pages())
	if _, ok := d.railInputs.sessions["studio"]; ok {
		t.Fatal("Studio leaked into dashboard rail")
	}
}
