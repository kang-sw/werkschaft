package wsdashboard

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// The rail's Move/Clone drag and row menu refuse a Move-retired row by its
// grip's data-retired; a live hosted lead carries none.
func TestRailRowMarksRetiredGrip(t *testing.T) {
	repo := filepath.Clean("/w/repo")
	view := RailView{
		Workspaces: []RailWorkspace{{
			Name: "repo",
			Path: repo,
			Repo: true,
			Worktrees: []RailWorktree{{
				Path:   repo,
				Branch: "main",
				Sessions: []RailRow{{
					ReplyID:   "livelead",
					Live:      true,
					Lifecycle: SessionActiveOn,
					Hosted:    true,
				}},
				Ended: []RailRow{{
					ReplyID:   "movedsrc",
					Lifecycle: SessionPendingDeletion,
					Hosted:    true,
					Retired:   true,
				}},
			}},
		}},
	}
	reg, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(reg.HTML)
	grip := func(rid string) string {
		_, rest, ok := strings.Cut(html, `data-rid="`+rid+`"`)
		if !ok {
			t.Fatalf("row %s missing:\n%s", rid, html)
		}
		_, rest, _ = strings.Cut(rest, `<span class="drgrip"`)
		g, _, _ := strings.Cut(rest, ">")
		return g
	}
	if g := grip("movedsrc"); !strings.Contains(g, `data-host="1"`) || !strings.HasSuffix(g, ` data-retired="1"`) {
		t.Errorf("retired row grip = %q, want data-host and a trailing data-retired", g)
	}
	if g := grip("livelead"); strings.Contains(g, `data-retired`) || !strings.Contains(g, `data-host="1"`) {
		t.Errorf("live hosted lead grip = %q, want data-host without data-retired", g)
	}
}

func TestRailSessionMigrateTemplateGating(t *testing.T) {
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	const mod = "rail-session-migrate-test.mjs"
	const tag = `<script type="module" src="/s/` + mod + `"></script>`
	pageAssets := assets.data
	pageAssets.RailSessionMigrateFile = mod
	tmpl := assets.templateFor("en")

	render := func(name string, data any) string {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
			t.Fatalf("ExecuteTemplate(%q): %v", name, err)
		}
		return buf.String()
	}

	// session: emitted only for unframed SysOpen viewers.
	for _, tc := range []struct {
		name    string
		frame   bool
		sysOpen bool
		want    bool
	}{
		{"unframed local", false, true, true},
		{"framed local", true, true, false},
		{"unframed remote", false, false, false},
		{"framed remote", true, false, false},
	} {
		out := render("session", sessionPageData{
			SessionView: SessionView{ReplyID: "lead-1"},
			Assets:      pageAssets,
			SysOpen:     tc.sysOpen,
			Frame:       tc.frame,
		})
		if got := strings.Contains(out, tag); got != tc.want {
			t.Errorf("session (%s): has script=%v, want %v", tc.name, got, tc.want)
		}
	}

	// shell: emitted only for SysOpen viewers.
	for _, sysOpen := range []bool{true, false} {
		out := render("shell", shellPageData{
			Lang:    "en",
			Assets:  pageAssets,
			SysOpen: sysOpen,
			Src:     "/?frame=1",
		})
		if got := strings.Contains(out, tag); got != sysOpen {
			t.Errorf("shell (sysOpen=%v): has script=%v, want %v", sysOpen, got, sysOpen)
		}
	}

	// index: emitted only for unframed Local viewers.
	for _, tc := range []struct {
		name  string
		frame bool
		local bool
		want  bool
	}{
		{"unframed local", false, true, true},
		{"framed local", true, true, false},
		{"unframed remote", false, false, false},
		{"framed remote", true, false, false},
	} {
		out := render("index", indexPageData{
			IndexView: IndexView{Lang: "en"},
			Assets:    pageAssets,
			Local:     tc.local,
			Frame:     tc.frame,
		})
		if got := strings.Contains(out, tag); got != tc.want {
			t.Errorf("index (%s): has script=%v, want %v", tc.name, got, tc.want)
		}
	}
}
