package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"testing"
)

func TestMailHierarchy(t *testing.T) {
	main := Registration{Project: "C:/Repos/app", GitCommonDir: "C:/Repos/app/.git"}
	linked := Registration{Project: "C:/trees/task", GitCommonDir: "C:/Repos/app/.git"}
	other := Registration{Project: "/other"}
	for _, tc := range []struct {
		name           string
		viewer, sender Registration
		branch, want   string
	}{
		{"other main", other, main, "develop", "app / develop / Worker"},
		{"other linked", other, linked, "topic", "app / topic (task) / Worker"},
		{"same repo", main, linked, "topic", "$(SameRepo) / topic (task) / Worker"},
		{"reverse", linked, main, "develop", "$(SameRepo) / develop (app) / Worker"},
		{"same tree", linked, linked, "topic", "$(SameWorktree) / Worker"},
		{"detached", main, linked, "", "$(SameRepo) / (task) / Worker"},
		{"windows case", Registration{Project: `c:\TREES\TASK\`}, linked, "", "$(SameWorktree) / Worker"},
		{"plain", main, other, "", "other / Worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mailHierarchy(tc.viewer, tc.sender, tc.branch, "Worker"); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestMailHierarchyUsesOnlyLoadedEvidence(t *testing.T) {
	d := sessionPeersFixture(t)
	for i := 0; i < 10; i++ {
		if got := d.MailHierarchy("/repo", "cross", "Worker"); got != "$(SameRepo) / topic (linked) / Worker" {
			t.Fatal(got)
		}
		if got := d.MailHierarchy("/repo", "same", ""); got != "$(SameWorktree) / label same" {
			t.Fatal(got)
		}
	}
}

func TestMailHierarchyDetachedRailBeatsStaleSnapshot(t *testing.T) {
	d := sessionPeersFixture(t)
	for root, repo := range d.rail.repos {
		for i := range repo.Entries {
			if repo.Entries[i].Branch == "topic" {
				repo.Entries[i].Detached = true
			}
		}
		d.rail.repos[root] = repo
	}
	d.snapshots.SetLive(d.dir, "cross", wslive.Snapshot{Repo: &wslive.Repo{Branch: "stale"}})
	if got := d.MailHierarchy("/repo", "cross", "Worker"); got != "$(SameRepo) / (linked) / Worker" {
		t.Fatal(got)
	}
}

func TestMailHierarchyEmptyAndBoundedLabels(t *testing.T) {
	reg := Registration{Project: "/plain"}
	if got := mailHierarchy(reg, reg, "", ""); got != "$(SameWorktree)" {
		t.Fatal(got)
	}
	got := mailHierarchy(reg, reg, "", strings.Repeat("\u754c", 40))
	if want := "$(SameWorktree) / " + strings.Repeat("\u754c", 32); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := mailHierarchy(reg, reg, "", ";]"); got != "$(SameWorktree)" {
		t.Fatal(got)
	}
}
