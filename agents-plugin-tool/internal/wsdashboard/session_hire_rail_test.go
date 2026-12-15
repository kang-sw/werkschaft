package wsdashboard

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHiringRailPendingMemory(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = &hireFake{dir: o.Dir} })
	enableHiring(t, f.d, "livesession")
	p := requestHiring(t, f.d, "livesession")
	check := func(want int) {
		t.Helper()
		// The rail projection must remain usable while approval owns hireMu.
		f.d.hireMu.Lock()
		defer f.d.hireMu.Unlock()
		oldRead := f.d.hireRead
		f.d.hireRead = func() ([]HireProposal, error) { t.Error("rail read proposals file"); return nil, nil }
		defer func() { f.d.hireRead = oldRead }()
		view := f.d.railOrderedView(f.d.pages())
		found := false
		for _, w := range view.Workspaces {
			lists := [][]RailRow{w.Sessions, w.Ended}
			for _, wt := range w.Worktrees {
				lists = append(lists, wt.Sessions, wt.Ended)
			}
			for _, rows := range lists {
				for _, r := range rows {
					if r.ReplyID == "livesession" {
						found = true
						if !r.HireOn || r.HireLock != "" || len(r.HirePending) != want {
							t.Fatalf("row: %+v", r)
						}
					}
				}
			}
		}
		if !found {
			t.Fatal("requester missing")
		}
	}
	check(1)
	if res := hirePost(f.d, "/session-hire/"+p.ID+"/reject", `{}`); res.Code != 200 {
		t.Fatal(res.Body)
	}
	check(0)
}

func TestHiringRailProjectionAndHooks(t *testing.T) {
	f := startPageFixture(t)
	enableHiring(t, f.d, "livesession")
	f.d.hireMu.Lock()
	proposals := []HireProposal{{ID: "later", Requester: "livesession", Status: "pending", HireRequest: HireRequest{Reason: strings.Repeat("界", 60)}, CreatedAt: time.Unix(2, 0), ExpiresAt: time.Unix(9, 0)}, {ID: "first", Requester: "livesession", Status: "pending", HireRequest: HireRequest{Label: "spike"}, CreatedAt: time.Unix(1, 0)}}
	f.d.indexHirePending(proposals)
	// Keep hireLoop from replacing the fixture before its snapshot is copied.
	f.d.hirePendingMu.RLock()
	pending := append([]RailHirePending(nil), f.d.hirePending["livesession"]...)
	f.d.hirePendingMu.RUnlock()
	f.d.hireMu.Unlock()
	if pending[0].ID != "first" || len([]rune(pending[1].Label)) != 48 {
		t.Fatalf("pending %+v", pending)
	}
	row := RailRow{ReplyID: "livesession", HireOn: true, HirePending: pending}
	markup := renderNamed(t, "rrow", row)
	contains(t, "hire row", markup, `data-hire="on"`, `class="chip d-hire-root"`, `class="chip d-hire-chip"`, `data-hire-open="livesession"`, `data-hire-count="2"`, `role="img" title=`, `aria-label=`)
	if strings.Contains(markup, "d-hire-ghost") || strings.Contains(markup, "rkids") {
		t.Fatal("the row itself must not emit ghosts or a children box")
	}
	if strings.Contains(renderNamed(t, "rrow", RailRow{ReplyID: "other"}), "d-hire-") {
		t.Fatal("unrelated row has hiring controls")
	}
	for _, status := range []string{"approved", "rejected", "expired", "withdrawn"} {
		for i := range proposals {
			proposals[i].Status = status
		}
		f.d.hireMu.Lock()
		f.d.indexHirePending(proposals)
		f.d.hirePendingMu.RLock()
		count := len(f.d.hirePending["livesession"])
		f.d.hirePendingMu.RUnlock()
		f.d.hireMu.Unlock()
		if count != 0 {
			t.Fatal(status)
		}
	}
}

// A requester's pending ghosts share the one children box with its real
// children (ghosts first); a requester with only ghosts gets that box alone.
func TestHiringRailGhostsShareChildrenBox(t *testing.T) {
	ghosts := []RailHirePending{{ID: "g1", Label: "one", CreatedAt: 1000}, {ID: "g2", Label: "two", CreatedAt: 2000}}
	kid := RailRow{ReplyID: "kid", Child: true, Group: "/wt"}
	both := RailRow{ReplyID: "req", HireOn: true, HirePending: ghosts, HasChildren: true, Children: []RailRow{kid}}
	only := RailRow{ReplyID: "solo", HireOn: true, HirePending: ghosts[:1]}
	plain := RailRow{ReplyID: "plain"}
	markup := renderNamed(t, "rsessions", RailWorkspace{Path: "/w", Sessions: []RailRow{both, only, plain}})
	if n := strings.Count(markup, `class="rkids" data-parent="req"`); n != 1 {
		t.Fatalf("req children boxes: %d\n%s", n, markup)
	}
	box := markup[strings.Index(markup, `class="rkids" data-parent="req"`):]
	box = box[:strings.Index(box, "data-rid=\"solo\"")]
	g1, g2, k := strings.Index(box, `data-hire-id="g1"`), strings.Index(box, `data-hire-id="g2"`), strings.Index(box, `data-rid="kid"`)
	if !(0 < g1 && g1 < g2 && g2 < k) || strings.Count(box, "rkids") != 1 {
		t.Fatalf("ghosts must precede the real child inside one box:\n%s", box)
	}
	// the row's next sibling is the box; ghosts add no kid toggle or kid count
	if !strings.Contains(markup, `data-rid="req"`) || strings.Count(markup, `class="kidtog"`) != 1 {
		t.Fatalf("kidtog count: %s", markup)
	}
	solo := markup[strings.Index(markup, `class="rkids" data-parent="solo"`):]
	solo = solo[:strings.Index(solo, `data-rid="plain"`)]
	soloRow := markup[strings.Index(markup, `data-rid="solo"`):]
	soloRow = soloRow[:strings.Index(soloRow, `class="rkids"`)]
	if strings.Contains(solo, `data-rid="`) || strings.Contains(soloRow, `data-kids="1"`) || strings.Contains(soloRow, "kidtog") || !strings.Contains(solo, `data-hire-id="g1"`) {
		t.Fatalf("ghost-only box must hold only the ghost: %s", solo)
	}
	if strings.Contains(markup[strings.Index(markup, `data-rid="plain"`):], "rkids") {
		t.Fatal("plain row grew a children box")
	}
}

func TestHiringLockReasons(t *testing.T) {
	for _, tc := range []struct {
		live         bool
		meta         HiringMetadata
		parent, want string
	}{
		{false, HiringMetadata{Hired: true}, "p", "ended"}, {true, HiringMetadata{Hired: true}, "p", "hired"}, {true, HiringMetadata{}, "p", "nested"}, {true, HiringMetadata{}, "", ""},
	} {
		if got := hiringLock(tc.live, tc.meta, tc.parent); got != tc.want {
			t.Fatalf("%+v: %s", tc, got)
		}
	}
}

func TestHiringGETLocked(t *testing.T) {
	f := startPageFixture(t)
	enableHiring(t, f.d, "livesession")
	get := func(id, want string) {
		t.Helper()
		req := httptest.NewRequest("GET", "http://127.0.0.1/s/"+id+"/hiring", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		res := httptest.NewRecorder()
		localhostTestHandler(nil, f.d).ServeHTTP(res, req)
		var body map[string]any
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &body) != nil {
			t.Fatalf("GET: %d %s", res.Code, res.Body)
		}
		if want == "" {
			if _, ok := body["locked"]; ok {
				t.Fatal(body)
			}
		} else if body["locked"] != want {
			t.Fatal(body)
		}
	}
	get("livesession", "")
	if res := hirePost(f.d, "/s/livesession/hiring", `{"enabled":false}`); res.Code != 200 {
		t.Fatal(res.Body)
	}
	if res := hirePost(f.d, railLayoutRoute, `{"op":"attach","rid":"livesession","parent":"boardsession"}`); res.Code != 200 {
		t.Fatal(res.Body)
	}
	get("livesession", "nested")
	if err := f.d.writeHiringMetadata("boardsession", HiringMetadata{Hired: true}); err != nil {
		t.Fatal(err)
	}
	get("boardsession", "hired")
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.EndedAt = time.Now().UTC().Format(time.RFC3339)
	if err = WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.index.Refresh()
	get("livesession", "ended")
}
