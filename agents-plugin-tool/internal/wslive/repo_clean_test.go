package wslive

import (
	"strings"
	"testing"
)

func TestCleanRepoSanitizesGitBadgeFields(t *testing.T) {
	got := CleanRepo(Repo{
		Folder: "wt\n\tname", Branch: "main", Upstream: "origin/main",
		Conflicted: -3, AddedLines: -10, DeletedLines: -1,
		OpState: "  merg\x00ing\r\n now  ",
	})
	if got.Conflicted != 0 || got.AddedLines != 0 || got.DeletedLines != 0 {
		t.Fatalf("negative counts survived: %+v", got)
	}
	if got.OpState != "merging now" || got.Folder != "wt name" {
		t.Fatalf("lines not cleaned: op=%q folder=%q", got.OpState, got.Folder)
	}
	long := strings.Repeat("가", RepoRunes+50)
	if capped := CleanRepo(Repo{OpState: long}); len([]rune(capped.OpState)) > RepoRunes+1 || capped.OpState == long {
		t.Fatalf("op state not capped: %d runes", len([]rune(capped.OpState)))
	}
	keep := CleanRepo(Repo{Conflicted: 2, AddedLines: 7, DeletedLines: 5, OpState: "rebasing"})
	if keep.Conflicted != 2 || keep.AddedLines != 7 || keep.DeletedLines != 5 || keep.OpState != "rebasing" {
		t.Fatalf("valid values altered: %+v", keep)
	}
}
