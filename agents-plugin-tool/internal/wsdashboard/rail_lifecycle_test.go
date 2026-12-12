package wsdashboard

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type railHistoryMeta map[string]AgentSessionMeta

func (m railHistoryMeta) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	meta, found := m[replyID]
	return meta, found
}

func TestRailRetiredPiHasNoDeletionCountdown(t *testing.T) {
	endedAt := testNow.Add(-time.Hour)
	ended := stampFor(endedAt)
	meta := railHistoryMeta{"handedoff": {Backend: "pi"}}
	for _, reg := range []Registration{
		{ReplyID: "retiredlead", Harness: "pi", Hosted: true, HeartbeatAt: ended, EndedAt: ended},
		{ReplyID: "retiredworker", Harness: "pi", Agent: true, HeartbeatAt: ended, EndedAt: ended},
		{ReplyID: "handedoff", Harness: "pi", HeartbeatAt: ended, EndedAt: ended},
	} {
		row := railRow(railInput{Session: Session{Registration: reg}, AgentMeta: meta}, false, testNow)
		if row.DeleteAt != 0 {
			t.Errorf("%s has deletion deadline %d, want none for retained Pi history", row.ReplyID, row.DeleteAt)
		}
	}
	standalone := Registration{ReplyID: "standalone", Harness: "pi", HeartbeatAt: ended, EndedAt: ended}
	row := railRow(railInput{Session: Session{Registration: standalone}, AgentMeta: meta}, false, testNow)
	if want := endedAt.Add(RegistryRetention).UnixMilli(); row.DeleteAt != want {
		t.Errorf("standalone terminal deletion deadline = %d, want %d", row.DeleteAt, want)
	}
}

// TestRailLifecycle pins row placement and the distinction between
// heartbeat liveness, a stopped process, and deletion by the user.
func TestRailLifecycle(t *testing.T) {
	now := testNow
	beat := stampFor(now)
	old := stampFor(now.Add(-36 * time.Hour))
	in := func(reg Registration, hidden bool) railInput {
		reg.Project, reg.Harness, reg.RegisteredAt = "/w/repo", "claude", old
		return railInput{Session: Session{Registration: reg, Hidden: hidden}, Repo: "/w/repo", CanRevive: true}
	}
	sessions := []railInput{
		in(Registration{ReplyID: "activeon", Hosted: true, HeartbeatAt: beat}, false),
		in(Registration{ReplyID: "asleep", Hosted: true, HeartbeatAt: beat, HostStopped: true, HostExitReason: "stop"}, false),
		in(Registration{ReplyID: "archived", Hosted: true, HeartbeatAt: beat, HostStopped: true, HostExitReason: "stop"}, true),
		// A stale archived lead stays archived; its open record exempts it
		// from the prune.
		in(Registration{ReplyID: "stalearch", Hosted: true, HeartbeatAt: old}, true),
		in(Registration{ReplyID: "deleted", Hosted: true, HeartbeatAt: old, EndedAt: old}, true),
		in(Registration{ReplyID: "terminal", HeartbeatAt: old}, false),
		in(Registration{ReplyID: "terminalexit", HeartbeatAt: old, EndedAt: old}, false),
		in(Registration{ReplyID: "hostexit", Hosted: true, HeartbeatAt: beat, HostStopped: true, HostExitReason: "child_exited"}, false),
		// The holder can keep running while its heartbeat ages during sleep.
		in(Registration{ReplyID: "openstale", Hosted: true, HeartbeatAt: old}, false),
	}
	repos := map[string]railRepo{"/w/repo": {Read: true, Entries: []railWorktreeEntry{{Path: "/w/repo", Branch: "main"}}}}
	view := buildRailView(sessions, repos, nil, now)
	splitRailArchived(&view)
	wt := view.Workspaces[0].Worktrees[0]
	ids := func(rows []RailRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.ReplyID)
		}
		return out
	}
	if got := strings.Join(ids(wt.Sessions), ","); got != "activeon,asleep,hostexit,openstale" {
		t.Errorf("unfolded rows = %s", got)
	}
	if got := strings.Join(ids(wt.Archived), ","); got != "archived,stalearch" {
		t.Errorf("archived rows = %s, want archived,stalearch", got)
	}
	if got := strings.Join(ids(wt.Ended), ","); got != "deleted,terminal,terminalexit" {
		t.Errorf("deleted rows = %s, want deleted,terminal,terminalexit", got)
	}
	if view.Live != 3 || view.Workspaces[0].Live != 3 {
		t.Errorf("live counts = %d/%d, want 3 live registrations", view.Live, view.Workspaces[0].Live)
	}
	byID := map[string]RailRow{}
	for _, list := range [][]RailRow{wt.Sessions, wt.Archived, wt.Ended} {
		for _, r := range list {
			byID[r.ReplyID] = r
		}
	}
	if r := byID["archived"]; !r.Archived || r.Live || !r.Stopped() || r.Revive != "" || r.DeleteAt != 0 {
		t.Errorf("archived row = %+v, want archived, asleep, not live, no revive, no prune time", r)
	}
	if r := byID["asleep"]; r.Archived || !r.Stopped() {
		t.Errorf("asleep row = %+v, want stopped and not archived", r)
	}
	wantDel := now.Add(-36 * time.Hour).Add(RegistryRetention).UnixMilli()
	if r := byID["deleted"]; r.Archived || r.Lifecycle != SessionPendingDeletion || r.DeleteAt != wantDel {
		t.Errorf("deleted row = %+v, want pending deletion with prune time %d", r, wantDel)
	}
	for _, id := range []string{"terminal", "terminalexit"} {
		if r := byID[id]; r.Lifecycle != SessionPendingDeletion || r.DeleteAt != wantDel {
			t.Errorf("%s = %+v, want pending deletion with countdown", id, r)
		}
	}
	if r := byID["hostexit"]; r.Lifecycle != SessionStopped || r.DeleteAt != 0 {
		t.Errorf("hostexit = %+v, want stopped without a deletion countdown", r)
	}
	if r := byID["openstale"]; r.Live || r.Lifecycle != SessionActiveOn || r.DeleteAt != 0 {
		t.Errorf("stale hosted row = %+v, want active lifecycle without a live heartbeat", r)
	}

	// A terminal heartbeat refresh moves the session back to the regular list.
	sessions[5].Session.HeartbeatAt = beat
	recovered := buildRailView(sessions, repos, nil, now)
	if got := strings.Join(ids(recovered.Workspaces[0].Worktrees[0].Sessions), ","); got != "activeon,asleep,hostexit,openstale,terminal" {
		t.Errorf("unfolded rows after heartbeat recovery: %s", got)
	}

	region, err := renderRailRegion(view, "ko")
	if err != nil {
		t.Fatal(err)
	}
	html := string(region.HTML)
	for _, want := range []string{
		`<span class="rficons" role="group"`,
		`class="rfh" data-k="arch" data-label="보관" aria-haspopup="dialog" aria-expanded="false" title="보관된 세션 2개" aria-label="보관된 세션 2개" data-count="2" data-empty="0"><svg class="i" aria-hidden="true"><use href="#i-archive"/></svg><span class="d-rfh-sub" aria-hidden="true">2</span></button>`,
		`class="rfh" data-k="del" data-label="삭제됨" aria-haspopup="dialog" aria-expanded="false" title="삭제된 세션 3개" aria-label="삭제된 세션 3개" data-count="3" data-empty="0"><svg class="i" aria-hidden="true"><use href="#i-trash"/></svg><span class="d-rfh-sub" aria-hidden="true">3</span></button>`,
		`<div class="rended" data-k="arch"><div class="rsessions"><div class="rs ended stopped archived hosted-row" data-rid="archived"`,
		`<div class="rended" data-k="del"><div class="rsessions"><div class="rs ended" data-rid="deleted"`,
		`<div class="rs stopped hosted-row" data-rid="hostexit"`,
		`<span class="rstate">중단됨</span>`,
		`class="drarch unarch" data-act="unhide" title="보관 해제 · 잠듦으로 돌아감, 쌓인 메일 전달"`,
		`<time class="when del" data-ms="` + strconv.FormatInt(wantDel, 10) + `" data-f="del"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rail lacks %q", want)
		}
	}
	activeRow, _, _ := strings.Cut(strings.SplitN(html, `data-rid="activeon"`, 2)[1], `data-rid="asleep"`)
	if !strings.Contains(activeRow, `class="drstop d-stop-unsafe" data-safe="0" data-hold-mode="radial" title="중지 · 길게 눌러 실행 중인 프로세스 종료"`) {
		t.Errorf("an active hosted row lacks its stop button:\n%s", activeRow)
	}
	if strings.Contains(activeRow, "drarch") {
		t.Errorf("an active hosted row must not offer hover archive:\n%s", activeRow)
	}
	asleepRow, _, _ := strings.Cut(strings.SplitN(html, `data-rid="asleep"`, 2)[1], `data-rid="hostexit"`)
	if strings.Contains(asleepRow, "drstop") || strings.Contains(asleepRow, "drarch") {
		t.Errorf("an asleep hosted row must not offer hover stop or archive:\n%s", asleepRow)
	}
	termRow := strings.SplitN(html, `data-rid="terminal"`, 2)[1]
	termRow, _, _ = strings.Cut(termRow, `<div class="rs`)
	if strings.Contains(termRow, "drarch") || strings.Contains(termRow, "drstop") {
		t.Errorf("a terminal row offers archive or stop:\n%s", termRow)
	}

	// Both header icons remain interactive even when one list is empty.
	plain := RailView{Workspaces: []RailWorkspace{{Name: "repo", Path: "/w/repo", Repo: true, Worktrees: []RailWorktree{{Path: "/w/repo", Ended: []RailRow{{ReplyID: "gone"}}}}}}}
	region, err = renderRailRegion(plain, "en")
	if err != nil {
		t.Fatal(err)
	}
	if html := string(region.HTML); !strings.Contains(html, `data-k="arch" data-label="Archived" aria-haspopup="dialog" aria-expanded="false" title="0 archived" aria-label="0 archived" data-count="0" data-empty="1">`) || !strings.Contains(html, `data-k="del" data-label="Deleted" aria-haspopup="dialog" aria-expanded="false" title="1 deleted" aria-label="1 deleted" data-count="1" data-empty="0"`) {
		t.Errorf("both header icons must expose their counts without being disabled:\n%s", html)
	}
}

func TestRailLifecycleDragMarkup(t *testing.T) {
	repo := filepath.Clean("/w/repo")
	emptyFold := RailView{
		Workspaces: []RailWorkspace{{
			Name: "repo",
			Path: repo,
			Repo: true,
			Worktrees: []RailWorktree{{
				Path:   repo,
				Branch: "main",
				Sessions: []RailRow{
					{
						ReplyID:         "act",
						Live:            true,
						Lifecycle:       SessionActiveOn,
						Hosted:          true,
						HasProcess:      true,
						BackgroundTasks: 1,
						Starred:         true,
					},
					{
						ReplyID:     "execown",
						Live:        true,
						Lifecycle:   SessionActiveOn,
						Hosted:      true,
						OwnExecJobs: 2,
					},
				},
			}},
		}},
	}
	emptyReg, err := renderRailRegion(emptyFold, "en")
	if err != nil {
		t.Fatal(err)
	}
	emptyHTML := string(emptyReg.HTML)
	if strings.Contains(emptyHTML, `class="rfold"`) || strings.Contains(emptyHTML, `class="rfh" disabled`) {
		t.Fatalf("header lifecycle controls must remain interactive without a bottom row: %s", emptyHTML)
	}
	if !strings.Contains(emptyHTML, `<span class="rficons" role="group"`) {
		t.Fatal("missing header lifecycle icon cluster")
	}
	if !strings.Contains(emptyHTML, `data-count="0" data-empty="1"`) {
		t.Fatalf("expected 0/0 fold to include data-empty=1:\n%s", emptyHTML)
	}
	actSlice, _, _ := strings.Cut(strings.SplitN(emptyHTML, `<div class="rs hosted-row" data-rid="act" data-asks="">`, 2)[1], `data-rid="execown"`)
	for _, want := range []string{`data-drag="1"`, `data-host="1"`, `data-proc="1"`, `data-bg="1"`} {
		if !strings.Contains(actSlice, want) {
			t.Errorf("act .drgrip missing %s:\n%s", want, actSlice)
		}
	}
	if strings.Contains(actSlice, `data-star-was=`) {
		t.Errorf("act .drgrip still carries retired data-star-was:\n%s", actSlice)
	}
	execSlice := strings.SplitN(emptyHTML, `data-rid="execown"`, 2)[1]
	if !strings.Contains(execSlice, `data-bg="1"`) || strings.Contains(execSlice, `data-proc="1"`) || strings.Contains(execSlice, `data-star-was="1"`) {
		t.Errorf("execown .drgrip mismatch:\n%s", execSlice)
	}

	full := RailView{
		Workspaces: []RailWorkspace{{
			Name: "repo",
			Path: repo,
			Repo: true,
			Worktrees: []RailWorktree{{
				Path:   repo,
				Branch: "main",
				Sessions: []RailRow{{
					ReplyID:   "parent",
					Live:      true,
					Lifecycle: SessionActiveOn,
					Hosted:    true,
					Children: []RailRow{{
						ReplyID:   "child",
						Live:      true,
						Lifecycle: SessionActiveOn,
						Child:     true,
						Group:     repo,
						Hosted:    true,
					}},
				}},
				Archived: []RailRow{{
					ReplyID:   "archstar",
					Lifecycle: SessionArchived,
					Archived:  true,
					Hosted:    true,
					Starred:   true,
				}},
				Ended: []RailRow{
					{
						ReplyID:   "delopen",
						Lifecycle: SessionPendingDeletion,
						Hosted:    true,
						Revive:    ReviveReopen,
					},
					{
						ReplyID:       "delblocked",
						Lifecycle:     SessionPendingDeletion,
						Revive:        ReviveTakeover,
						ReviveBlocked: ReviveNoSession,
					},
				},
			}},
		}},
	}
	fullReg, err := renderRailRegion(full, "en")
	if err != nil {
		t.Fatal(err)
	}
	fullHTML := string(fullReg.HTML)
	if !strings.Contains(fullHTML, `data-count="1" data-empty="0"`) {
		t.Errorf("non-empty fold must omit data-empty:\n%s", fullHTML)
	}
	if !strings.Contains(fullHTML, `<div class="rs ended stopped archived hosted-row" data-rid="archstar" data-asks=""><span class="drgrip" aria-hidden="true" data-drag="1" data-host="1">`) {
		t.Errorf("archstar div.rs + .drgrip markup mismatch:\n%s", fullHTML)
	}
	if !strings.Contains(fullHTML, `<div class="rs ended" data-rid="delopen" data-asks=""><span class="drgrip" aria-hidden="true" data-drag="1" data-host="1" data-revive="reopen">`) {
		t.Errorf("delopen div.rs + .drgrip markup mismatch:\n%s", fullHTML)
	}
	blockedSlice := strings.SplitN(fullHTML, `data-rid="delblocked"`, 2)[1]
	if !strings.Contains(blockedSlice, `data-revive="takeover" data-revive-blocked="nosession"`) || strings.Contains(strings.SplitN(blockedSlice, `<div class="drbody"`, 2)[0], `data-drag="1"`) {
		t.Errorf("delblocked .drgrip mismatch:\n%s", blockedSlice)
	}
}

type railArchiveCloseHost struct {
	mu      sync.RWMutex
	owned   map[string]bool
	records map[string]AgentRecordSnapshot
	notify  func(replyID, project string)
}

func (h *railArchiveCloseHost) Handler() http.Handler { return http.NotFoundHandler() }
func (h *railArchiveCloseHost) Start(notify func(replyID, project string)) {
	h.mu.Lock()
	h.notify = notify
	h.mu.Unlock()
}
func (h *railArchiveCloseHost) InboxChanged(string) {}
func (h *railArchiveCloseHost) Close()              {}
func (h *railArchiveCloseHost) OwnsLive(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.owned[id]
}
func (h *railArchiveCloseHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	rec, ok := h.records[id]
	return rec, ok
}

func TestRailArchivedHiddenStoppedHostedLeadMovesToEndedNotArchived(t *testing.T) {
	t.Run("classification", func(t *testing.T) {
		now := testNow
		beat := stampFor(now)
		ended := stampFor(now.Add(-5 * time.Minute))
		repoRoot := filepath.Clean("/w/repo")
		plainRoot := filepath.Clean("/w/plain")
		repos := map[string]railRepo{
			repoRoot: {Read: true, Entries: []railWorktreeEntry{{Path: repoRoot, Branch: "main"}}},
		}
		layout := &railLayoutDoc{
			SchemaVersion: railLayoutSchemaVersion,
			Workspaces: map[string]*railLayoutWS{
				repoRoot:  {Stars: []string{"archstop"}},
				plainRoot: {Stars: []string{"plainarch"}},
			},
		}
		for _, tc := range []struct {
			name     string
			root     string
			id       string
			reason   string
			findNode func(RailView) ([]RailRow, []RailRow, []RailRow)
		}{
			{
				name: "repo_stop", root: repoRoot, id: "archstop", reason: "stop",
				findNode: func(v RailView) ([]RailRow, []RailRow, []RailRow) {
					for _, ws := range v.Workspaces {
						if ws.Path == repoRoot {
							wt := ws.Worktrees[0]
							return wt.Sessions, wt.Ended, wt.Archived
						}
					}
					return nil, nil, nil
				},
			},
			{
				name: "repo_child_exited", root: repoRoot, id: "archstop", reason: "child_exited",
				findNode: func(v RailView) ([]RailRow, []RailRow, []RailRow) {
					for _, ws := range v.Workspaces {
						if ws.Path == repoRoot {
							wt := ws.Worktrees[0]
							return wt.Sessions, wt.Ended, wt.Archived
						}
					}
					return nil, nil, nil
				},
			},
			{
				name: "plain_folder_stop", root: plainRoot, id: "plainarch", reason: "stop",
				findNode: func(v RailView) ([]RailRow, []RailRow, []RailRow) {
					for _, ws := range v.Workspaces {
						if ws.Path == plainRoot {
							return ws.Sessions, ws.Ended, ws.Archived
						}
					}
					return nil, nil, nil
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				openReg := Registration{
					ReplyID:        tc.id,
					Project:        tc.root,
					Harness:        "claude",
					Hosted:         true,
					HeartbeatAt:    beat,
					RegisteredAt:   ended,
					HostStopped:    true,
					HostExitReason: tc.reason,
					HostStoppedAt:  ended,
				}
				closedReg := openReg
				closedReg.EndedAt = ended

				openView := buildRailView([]railInput{{Session: Session{Registration: openReg, Hidden: true}, Repo: func() string {
					if tc.root == repoRoot {
						return repoRoot
					}
					return ""
				}(), CanRevive: true}}, repos, nil, now)
				orderRailView(&openView, layout, railFactsOf(openView))
				splitRailArchived(&openView)
				_, openEnded, openArch := tc.findNode(openView)
				if len(openEnded) != 0 || len(openArch) != 1 || openArch[0].ReplyID != tc.id || !openArch[0].Archived || openArch[0].Lifecycle != SessionArchived {
					t.Fatalf("open archived stopped rows: ended=%+v arch=%+v", openEnded, openArch)
				}

				closedView := buildRailView([]railInput{{Session: Session{Registration: closedReg, Hidden: true}, Repo: func() string {
					if tc.root == repoRoot {
						return repoRoot
					}
					return ""
				}(), CanRevive: true}}, repos, nil, now)
				orderRailView(&closedView, layout, railFactsOf(closedView))
				splitRailArchived(&closedView)
				closedLive, closedEnded, closedArch := tc.findNode(closedView)
				if len(closedLive) != 0 || len(closedArch) != 0 || len(closedEnded) != 1 {
					t.Fatalf("closed archived stopped split: live=%+v ended=%+v arch=%+v", closedLive, closedEnded, closedArch)
				}
				row := closedEnded[0]
				if row.ReplyID != tc.id || row.Archived || row.InSessionList() || row.Lifecycle != SessionPendingDeletion || row.Revive != ReviveReopen {
					t.Fatalf("closed archived stopped row = %+v", row)
				}
				region, err := renderRailRegion(closedView, "en")
				if err != nil {
					t.Fatal(err)
				}
				markup := string(region.HTML)
				if strings.Contains(markup, `<div class="rended" data-k="arch">`) || strings.Contains(markup, `class="rs ended stopped archived`) {
					t.Fatalf("closed archived row leaked into archived markup:\n%s", markup)
				}
				delMarker := `<div class="rended" data-k="del"><div class="rsessions">`
				_, afterDel, hasDel := strings.Cut(markup, delMarker)
				if !hasDel || !strings.Contains(afterDel, `data-rid="`+tc.id+`"`) {
					t.Fatalf("closed archived row missing from ended fold:\n%s", markup)
				}
			})
		}
	})

	t.Run("daemon_sse_stream", func(t *testing.T) {
		const id = "archclosed"
		host := &railArchiveCloseHost{
			owned:   map[string]bool{id: true},
			records: map[string]AgentRecordSnapshot{id: {ReplyID: id, Lead: true}},
		}
		var project string
		f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
			baseReg, err := ReadRegistration(o.Dir, "livesession")
			if err != nil {
				t.Fatal(err)
			}
			project = baseReg.Project
			reg := Registration{
				ReplyID:        id,
				Project:        project,
				Harness:        "claude",
				Hosted:         true,
				HeartbeatAt:    stampFor(time.Now()),
				RegisteredAt:   stampFor(time.Now().Add(-time.Minute)),
				HostStopped:    true,
				HostExitReason: "stop",
				HostStoppedAt:  stampFor(time.Now().Add(-10 * time.Second)),
			}
			if err := WriteRegistration(o.Dir, reg); err != nil {
				t.Fatal(err)
			}
			if err := WriteSessionHidden(o.Dir, id, true); err != nil {
				t.Fatal(err)
			}
			o.Agents = host
		})
		if _, err := f.d.workspaces.add(project, false); err != nil {
			t.Fatal(err)
		}

		sse := openSSE(t, f.base+railEventsRoute+"?railrows=1")
		waitRailRegion := func(condition string, match func(string) bool) string {
			t.Helper()
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
			defer timer.Stop()
			for {
				select {
				case ev, ok := <-sse:
					if !ok {
						t.Fatalf("sse closed before %s", condition)
					}
					if ev.name != "region" {
						continue
					}
					var regEv regionEvent
					if err := json.Unmarshal([]byte(ev.data), &regEv); err != nil {
						t.Fatal(err)
					}
					if regEv.Name == regionRail && match(regEv.HTML) {
						return regEv.HTML
					}
				case <-timer.C:
					t.Fatalf("timed out waiting for %s", condition)
				}
			}
		}

		initialHTML := waitRailRegion("initial rail SSE region", func(html string) bool {
			return strings.Contains(html, `data-rid="`+id+`"`)
		})
		_, archSection, ok := strings.Cut(initialHTML, `<div class="rended" data-k="arch">`)
		if !ok || !strings.Contains(strings.SplitN(archSection, `<div class="rended" data-k="del">`, 2)[0], `data-rid="`+id+`"`) {
			t.Fatalf("initial SSE rail did not place hidden stopped lead in archived fold:\n%s", initialHTML)
		}

		closedAt := stampFor(time.Now())
		reg, err := ReadRegistration(f.dir, id)
		if err != nil {
			t.Fatal(err)
		}
		reg.EndedAt = closedAt
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		// Simulate runner CloseConversation: update closed record metadata, drop
		// live ownership, keep visibility.json hidden:true, and fire notify().
		host.mu.Lock()
		host.owned[id] = false
		host.records[id] = AgentRecordSnapshot{ReplyID: id, Lead: true, ClosedAt: closedAt}
		notify := host.notify
		host.mu.Unlock()
		if notify == nil {
			t.Fatal("daemon did not bind runner notify hook")
		}
		notify(id, project)

		updatedHTML := waitRailRegion("closed archived lead move to ended fold", func(html string) bool {
			_, afterDel, hasDel := strings.Cut(html, `<div class="rended" data-k="del">`)
			return hasDel && strings.Contains(afterDel, `data-rid="`+id+`"`)
		})
		if strings.Contains(updatedHTML, `<div class="rended" data-k="arch">`) {
			t.Fatalf("closed archived lead remained in archived fold over SSE:\n%s", updatedHTML)
		}
		if !strings.Contains(updatedHTML, `data-k="arch" data-label="Archived" aria-haspopup="dialog" aria-expanded="false" title="0 archived" aria-label="0 archived" data-count="0" data-empty="1"`) {
			t.Fatalf("archived count did not drop to 0:\n%s", updatedHTML)
		}
		if !strings.Contains(updatedHTML, `data-k="del" data-label="Deleted" aria-haspopup="dialog" aria-expanded="false" title="1 deleted" aria-label="1 deleted" data-count="1" data-empty="0"`) {
			t.Fatalf("ended count did not rise to 1:\n%s", updatedHTML)
		}
		if hidden, err := ReadSessionHidden(f.dir, id); err != nil || !hidden {
			t.Fatalf("visibility sidecar unexpectedly cleared: hidden=%v err=%v", hidden, err)
		}
		view := f.d.railView(f.d.pages())
		var foundInEnded, foundInArchived, foundInSessions bool
		checkGroup := func(sessions, ended, archived []RailRow) {
			for _, r := range ended {
				if r.ReplyID == id {
					foundInEnded = true
					if r.Archived || r.Lifecycle != SessionPendingDeletion || r.Revive != ReviveReopen {
						t.Fatalf("daemon rail ended row = %+v", r)
					}
				}
			}
			for _, r := range archived {
				if r.ReplyID == id {
					foundInArchived = true
				}
			}
			for _, r := range sessions {
				if r.ReplyID == id {
					foundInSessions = true
				}
			}
		}
		for _, ws := range view.Workspaces {
			checkGroup(ws.Sessions, ws.Ended, ws.Archived)
			for _, wt := range ws.Worktrees {
				checkGroup(wt.Sessions, wt.Ended, wt.Archived)
			}
		}
		if !foundInEnded || foundInArchived || foundInSessions {
			t.Fatalf("daemon rail classification: ended=%v archived=%v sessions=%v", foundInEnded, foundInArchived, foundInSessions)
		}
	})
}
