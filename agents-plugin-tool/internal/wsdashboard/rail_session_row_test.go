package wsdashboard

import (
	"encoding/json"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRailSquadLeaderMarkup(t *testing.T) {
	for _, lang := range wsi18n.Languages() {
		for _, state := range []struct {
			name                          string
			leader, eligible, starred     bool
			hidden, archive, child, ended bool
		}{
			{name: "leader", leader: true, eligible: true},
			{name: "eligible-member", eligible: true},
			{name: "legacy-starred-member", eligible: true, starred: true},
			{name: "ineligible", starred: true},
			{name: "child", child: true, hidden: true, starred: true},
			{name: "archived", archive: true, starred: true},
			{name: "ended-stored-child", ended: true, hidden: true},
		} {
			t.Run(lang.Code+"/"+state.name, func(t *testing.T) {
				row := RailRow{
					ReplyID:       "row",
					Label:         `Lead <"A"> & Co`,
					Harness:       "pi",
					Live:          !state.ended && !state.archive,
					SquadLeader:   state.leader,
					SquadEligible: state.eligible,
					Starred:       state.starred,
					StarHidden:    state.hidden,
					Child:         state.child,
					Archived:      state.archive,
				}
				if state.ended {
					row.Lifecycle = SessionPendingDeletion
				} else if state.archive {
					row.Lifecycle = SessionArchived
				} else {
					row.Lifecycle = SessionActiveOn
				}
				view := RailView{Workspaces: []RailWorkspace{{Name: "project", Path: "/project", Sessions: []RailRow{row}}}}
				region, err := renderRailRegion(view, lang.Code)
				if err != nil {
					t.Fatal(err)
				}
				raw := string(region.HTML)
				for _, stale := range []string{`class="star"`, `class="hstar"`, `data-star=`, `data-star-was=`} {
					if strings.Contains(raw, stale) {
						t.Fatalf("stale favorite markup %q still rendered:\n%s", stale, raw)
					}
				}
				if strings.Contains(raw, `data-squad-leader="1"`) != state.leader {
					t.Fatalf("data-squad-leader mismatch for %+v:\n%s", state, raw)
				}
				if strings.Contains(raw, `data-squad-eligible="1"`) != state.eligible {
					t.Fatalf("data-squad-eligible mismatch for %+v:\n%s", state, raw)
				}
				wantStoredChild := state.hidden && !state.child
				if strings.Contains(raw, `data-stored-child="1"`) != wantStoredChild {
					t.Fatalf("data-stored-child mismatch (want %v):\n%s", wantStoredChild, raw)
				}
				if strings.Contains(raw, `class="sqb"`) {
					t.Fatalf("obsolete .sqb markup still rendered:\n%s", raw)
				}
				if strings.Contains(raw, `class="sq-ov"`) != state.leader {
					t.Fatalf("Squad Leader overlay visibility mismatch (want %v):\n%s", state.leader, raw)
				}
				if state.leader {
					wantAria := `aria-label="` + html.EscapeString(wsi18n.T(lang.Code, "rail.squad.leader")) + `"`
					wantTitle := `title="` + html.EscapeString(wsi18n.T(lang.Code, "rail.squad.leader.title")) + `"`
					if !strings.Contains(raw, wantAria) || !strings.Contains(raw, wantTitle) {
						t.Fatalf("Squad Leader badge lacks localized escaped label/tooltip:\nwant %s and %s\ngot:\n%s", wantAria, wantTitle, raw)
					}
				}
				// Escaped session label.
				if !strings.Contains(raw, `Lead &lt;&#34;A&#34;&gt; &amp; Co`) {
					t.Fatalf("session label not HTML-escaped:\n%s", raw)
				}
			})
		}
	}
}

func TestRailSquadLeaderTemplateScenarios(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	mkFixture := func(t *testing.T) (*pageFixture, string, string) {
		t.Helper()
		f := startPageFixture(t, withWorkspaces(t))
		wt2 := filepath.Join(filepath.Dir(f.project), "wt-second")
		if err := os.MkdirAll(wt2, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.workspaces.add(f.project, false); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.workspaces.add(wt2, false); err != nil {
			t.Fatal(err)
		}
		// Remove fixture's default sessions so each subtest controls the exact set.
		for _, id := range []string{"livesession", "boardsession"} {
			_ = os.RemoveAll(SessionDir(f.dir, id))
		}
		return f, f.project, wt2
	}
	regLead := func(t *testing.T, f *pageFixture, id, dir, label string, at time.Time, edit func(*Registration)) {
		t.Helper()
		reg := Registration{
			ReplyID:      id,
			Project:      dir,
			Harness:      "claude",
			Hosted:       true,
			RegisteredAt: stampFor(at),
			HeartbeatAt:  stampFor(now),
		}
		if edit != nil {
			edit(&reg)
		}
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		if label != "" {
			if err := f.d.setSessionLabel(id, label); err != nil {
				t.Fatal(err)
			}
		}
		f.src.putPage(id, PageContent{})
		f.src.set(id, SessionData{Fingerprint: at.String(), SnapshotUpdatedAt: now})
	}
	parseRail := func(t *testing.T, raw string) (leaders, eligible []string) {
		t.Helper()
		raw = regexp.MustCompile(`(?s)<template class="shp-source"[^>]*>.*?</template>`).ReplaceAllString(raw, "")
		reRow := regexp.MustCompile(`<div class="rs[^"]*" data-rid="([^"]+)"([^>]*)>`)
		for _, m := range reRow.FindAllStringSubmatch(raw, -1) {
			id, attrs := m[1], m[2]
			if strings.Contains(attrs, `data-squad-leader="1"`) {
				leaders = append(leaders, id)
			}
			if strings.Contains(attrs, `data-squad-eligible="1"`) {
				eligible = append(eligible, id)
			}
		}
		if n := strings.Count(raw, `class="sqb"`); n != 0 {
			t.Fatalf("obsolete .sqb count = %d, want 0\n%s", n, raw)
		}
		if n := strings.Count(raw, `class="sq-ov"`); n != len(leaders) {
			t.Fatalf(".sq-ov count = %d, data-squad-leader count = %d\n%s", n, len(leaders), raw)
		}
		for _, stale := range []string{`class="star"`, `class="hstar"`, `data-star=`, `data-star-was=`} {
			if strings.Contains(raw, stale) {
				t.Fatalf("stale star markup %q present:\n%s", stale, raw)
			}
		}
		return leaders, eligible
	}
	leadersAndEligible := func(t *testing.T, f *pageFixture, currentRid string) (leaders, eligible []string, htmlOut string) {
		t.Helper()
		f.d.Index().Refresh()
		f.d.squadDirty()
		pages := f.d.pagesIn("en")
		pages.now = func() time.Time { return now }
		view := f.d.railView(pages)
		reg, err := renderRailRegion(view, "en")
		if err != nil {
			t.Fatal(err)
		}
		htmlOut = string(reg.HTML)
		leaders, eligible = parseRail(t, htmlOut)
		if currentRid != "" {
			// Loading/viewing a different session page must not move the Squad Leader badge.
			code, pageHTML := get(t, f.base+"/s/"+currentRid)
			if code != http.StatusOK {
				t.Fatalf("GET /s/%s = %d", currentRid, code)
			}
			pageLeaders, pageEligible := parseRail(t, pageHTML)
			if strings.Join(pageLeaders, ",") != strings.Join(leaders, ",") || strings.Join(pageEligible, ",") != strings.Join(eligible, ",") {
				t.Fatalf("loading /s/%s shifted squad markers: page=(%v,%v) vs rail=(%v,%v)", currentRid, pageLeaders, pageEligible, leaders, eligible)
			}
		}
		return leaders, eligible, htmlOut
	}

	t.Run("one-session and parallel-mode on/off", func(t *testing.T) {
		wsstate.ClearParallelWorktreeModeCache()
		_, repoRoot := worktreeRepo(t)
		f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
			o.Worktrees = gitWorktreeSource{}
		})
		for _, id := range []string{"livesession", "boardsession"} {
			_ = os.RemoveAll(SessionDir(f.dir, id))
		}
		if _, err := f.d.workspaces.add(repoRoot, false); err != nil {
			t.Fatal(err)
		}
		regLead(t, f, "solo", repoRoot, "Solo <Lead>", now.Add(-2*time.Minute), func(r *Registration) {
			r.GitCommonDir = filepath.Join(repoRoot, ".git")
		})
		f.d.Index().Refresh()
		f.d.squadDirty()
		waitFor(t, "solo squad resolved", func() bool {
			_, ok := f.d.SquadFor("solo")
			return ok
		})
		// Parallel mode OFF
		leaders, eligible, raw := leadersAndEligible(t, f, "")
		if strings.Join(leaders, ",") != "solo" || strings.Join(eligible, ",") != "solo" {
			t.Fatalf("parallel OFF: leaders=%v eligible=%v", leaders, eligible)
		}
		if !strings.Contains(raw, `Solo &lt;Lead&gt;`) {
			t.Fatalf("label not escaped:\n%s", raw)
		}
		// Parallel mode ON
		body, _ := json.Marshal(map[string]any{"path": repoRoot, "enabled": true})
		if code, _, resp := postJSON(t, f.base+worktreeParallelModeRoute, f.base, string(body)); code != http.StatusOK {
			t.Fatalf("parallel-mode ON = %d %s", code, resp)
		}
		leadersOn, eligibleOn, _ := leadersAndEligible(t, f, "solo")
		if strings.Join(leadersOn, ",") != "solo" || strings.Join(eligibleOn, ",") != "solo" {
			t.Fatalf("parallel ON: leaders=%v eligible=%v", leadersOn, eligibleOn)
		}
	})

	t.Run("multi-worktree and page load cannot move badge", func(t *testing.T) {
		f, wt1, wt2 := mkFixture(t)
		regLead(t, f, "a1", wt1, "Alpha 1", now.Add(-4*time.Minute), nil)
		regLead(t, f, "a2", wt1, "Alpha 2", now.Add(-3*time.Minute), nil)
		regLead(t, f, "b1", wt2, "Beta 1", now.Add(-2*time.Minute), nil)
		regLead(t, f, "b2", wt2, "Beta 2", now.Add(-1*time.Minute), nil)
		// Loading /s/a2 or /s/b2 must never move the leader badge away from a1 and b1.
		leaders1, eligible1, _ := leadersAndEligible(t, f, "a2")
		leaders2, _, _ := leadersAndEligible(t, f, "b2")
		if strings.Join(leaders1, ",") != "a1,b1" || strings.Join(leaders2, ",") != "a1,b1" {
			t.Fatalf("multi-worktree leaders=%v / %v, want [a1 b1]", leaders1, leaders2)
		}
		if strings.Join(eligible1, ",") != "a1,a2,b1,b2" {
			t.Fatalf("eligible=%v, want [a1 a2 b1 b2]", eligible1)
		}
		// Promoting a2 via existing move op shifts badge authoritatively to a2.
		if code, _, body := postJSON(t, f.base+railLayoutRoute, f.base, `{"op":"move","rid":"a2","before":"a1"}`); code != http.StatusOK {
			t.Fatalf("move = %d %s", code, body)
		}
		leadersAfter, _, _ := leadersAndEligible(t, f, "a1")
		if strings.Join(leadersAfter, ",") != "a2,b1" {
			t.Fatalf("after move leaders=%v, want [a2 b1]", leadersAfter)
		}
	})

	t.Run("hidden and closed transfer leadership", func(t *testing.T) {
		f, wt1, _ := mkFixture(t)
		regLead(t, f, "l1", wt1, "Lead 1", now.Add(-3*time.Minute), nil)
		regLead(t, f, "l2", wt1, "Lead 2", now.Add(-2*time.Minute), nil)
		regLead(t, f, "l3", wt1, "Lead 3", now.Add(-1*time.Minute), nil)
		leaders, _, _ := leadersAndEligible(t, f, "")
		if strings.Join(leaders, ",") != "l1" {
			t.Fatalf("initial leaders=%v, want [l1]", leaders)
		}
		// Hide l1 -> leadership transfers to l2.
		if err := WriteSessionHidden(f.dir, "l1", true); err != nil {
			t.Fatal(err)
		}
		leaders, eligible, _ := leadersAndEligible(t, f, "")
		if strings.Join(leaders, ",") != "l2" || strings.Join(eligible, ",") != "l2,l3" {
			t.Fatalf("after hide l1: leaders=%v eligible=%v", leaders, eligible)
		}
		// End/close l2 -> leadership transfers to l3.
		regLead(t, f, "l2", wt1, "Lead 2", now.Add(-2*time.Minute), func(r *Registration) {
			r.EndedAt = stampFor(now)
		})
		leaders, eligible, _ = leadersAndEligible(t, f, "")
		if strings.Join(leaders, ",") != "l3" || strings.Join(eligible, ",") != "l3" {
			t.Fatalf("after close l2: leaders=%v eligible=%v", leaders, eligible)
		}
	})

	t.Run("empty and all-ineligible groups show no badge", func(t *testing.T) {
		f, wt1, wt2 := mkFixture(t)
		// wt1 has only an agent session and an ended session (all ineligible); wt2 is empty.
		regLead(t, f, "ag1", wt1, "Subagent", now.Add(-2*time.Minute), func(r *Registration) {
			r.Agent = true
		})
		regLead(t, f, "closed1", wt1, "Closed", now.Add(-3*time.Minute), func(r *Registration) {
			r.EndedAt = stampFor(now)
		})
		_ = wt2
		leaders, eligible, raw := leadersAndEligible(t, f, "")
		if len(leaders) != 0 || len(eligible) != 0 {
			t.Fatalf("empty/all-ineligible: leaders=%v eligible=%v\n%s", leaders, eligible, raw)
		}
	})
}

func TestRailRowWorkflowModeOverrideBadgeAndPlainFolderAttr(t *testing.T) {
	render := func(ws RailWorkspace) string {
		t.Helper()
		reg, err := renderRailRegion(RailView{Workspaces: []RailWorkspace{ws}, CanSpawn: true}, "en")
		if err != nil {
			t.Fatal(err)
		}
		return string(reg.HTML)
	}

	ws := RailWorkspace{
		Name: "plain-dir",
		Path: "/plain",
		Repo: false,
		Sessions: []RailRow{
			{ReplyID: "ov-van", Harness: "claude", Live: true, Lifecycle: SessionActiveOn, WorkflowModeActive: "vanilla", WorkflowModeOverride: true},
			{ReplyID: "ov-wsf", Harness: "claude", Live: true, Lifecycle: SessionActiveOn, WorkflowModeActive: "wsflow", WorkflowModeOverride: true},
			{ReplyID: "ov-fb", Harness: "claude", Live: true, Lifecycle: SessionActiveOn, WorkflowModeActive: "vanilla", WorkflowModeOverride: true, WorkflowModeFallback: true},
			{ReplyID: "norm", Harness: "claude", Live: true, Lifecycle: SessionActiveOn, WorkflowModeActive: "wsflow", WorkflowModeOverride: false},
		},
	}
	raw := render(ws)
	assertContains(t, "plain folder rnew attr", raw, []string{`class="rnew"`, `data-plain-folder="1"`}, nil)

	rowHTML := func(rid string) string {
		t.Helper()
		re := regexp.MustCompile(`<div class="rs[^"]*" data-rid="` + regexp.QuoteMeta(rid) + `"[\s\S]*?<template class="shp-source"`)
		m := re.FindString(raw)
		if m == "" {
			t.Fatalf("row %s not found in rail:\n%s", rid, raw)
		}
		return m
	}

	assertContains(t, "vanilla override rail row", rowHTML("ov-van"),
		[]string{
			`data-workflow-mode-override="1"`,
			`data-workflow-mode-active="vanilla"`,
			`class="chip wm-rail-badge wm-ov-vanilla"`,
			`data-workflow-mode-override-badge="vanilla"`,
			`General purpose`,
		},
		nil)
	assertContains(t, "wsflow override rail row", rowHTML("ov-wsf"),
		[]string{
			`data-workflow-mode-override="1"`,
			`data-workflow-mode-active="wsflow"`,
			`class="chip wm-rail-badge wm-ov-wsflow"`,
			`data-workflow-mode-override-badge="wsflow"`,
			`Full workflow`,
		},
		nil)
	assertContains(t, "fallback suppresses rail badge", rowHTML("ov-fb"),
		[]string{`data-workflow-mode-override="1"`},
		[]string{`wm-rail-badge`, `data-workflow-mode-override-badge`})
	assertContains(t, "default row omits override badge", rowHTML("norm"),
		nil,
		[]string{`data-workflow-mode-override`, `wm-rail-badge`, `data-workflow-mode-override-badge`})

	// Plain-folder attribute is absent on git-repo worktree .rnew buttons.
	gitRaw := render(RailWorkspace{
		Name:      "git-repo",
		Path:      "/repo",
		Repo:      true,
		Worktrees: []RailWorktree{{Path: "/repo", Branch: "main"}},
	})
	assertContains(t, "git worktree rnew lacks data-plain-folder", gitRaw,
		[]string{`class="rnew"`},
		[]string{`data-plain-folder="1"`})
}
