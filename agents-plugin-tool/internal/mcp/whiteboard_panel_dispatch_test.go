package mcp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPanelSourceDispatchRetainsCallerAuthority(t *testing.T) {
	_, root, base, lead := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	seedLeadBoard(t, s, lead, `<wb:topic name="t"><wb:log>seed</wb:log></wb:topic>`)
	a := mintSublead(t, s, root, lead, "a")
	b := mintSublead(t, s, root, lead, "b")
	own := acquireForTest(t, s, 1, a, base, "impl/test/a")
	sibling := acquireForTest(t, s, 2, b, base, "impl/test/b")
	descendant := acquireForTest(t, s, 3, own.WorkerKey, base, "impl/test/descendant")
	for _, acq := range []worktreeAcquireResult{own, sibling, descendant} {
		if err := os.WriteFile(filepath.Join(acq.Path, "panel.md"), []byte("snapshot"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i, tc := range []struct {
		caller, path string
		denied       bool
	}{
		{a, sibling.Path, true}, {a, own.Path, false}, {a, descendant.Path, false}, {lead, sibling.Path, false},
	} {
		commands := fmt.Sprintf(`<wb:topic name="t"><wb:panel recap="saved" src="%s"/></wb:topic>`, filepath.ToSlash(filepath.Join(tc.path, "panel.md")))
		result := callToolOnce(t, s, 10+i, "whiteboard.update", map[string]any{"session_key": tc.caller, "commands": commands})
		if toolIsError(t, result) != tc.denied {
			t.Fatalf("case %d: %s", i, result)
		}
		texts := boardTopicTexts(t, s, lead, "t")
		if tc.denied && len(texts) != 1 {
			t.Fatal("denied source mutated board")
		}
		if !tc.denied && !strings.Contains(strings.Join(texts, " "), "snapshot") {
			t.Fatal("snapshot missing from owner board")
		}
	}
}

func TestPanelSourceOrdinaryTextDoesNotEnumeratePool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX git execution spy")
	}
	_, root, _, lead := worktreeListServer(t)
	root = canonicalRootForTest(t, root)
	s := newTestBoardOwner(t, root, "test")
	seedLeadBoard(t, s, lead, `<wb:topic name="t"><wb:log>seed</wb:log></wb:topic>`)
	caller := mintSublead(t, s, root, lead, "a")
	warm := callToolOnce(t, s, 19, "whiteboard.update", map[string]any{"session_key": caller, "commands": `<wb:topic name="t"><wb:log>warm</wb:log></wb:topic>`})
	if toolIsError(t, warm) {
		t.Fatal(warm)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "called")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> '%s'
exec '%s' "$@" 
`, marker, git)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s.env = newProcEnv(os.Environ())
	if err := os.WriteFile(filepath.Join(root, "panel.md"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	fence := strings.Repeat(string(rune(96)), 3)
	for i, commands := range []string{
		`<wb:topic name="t"><wb:panel recap="text">src and &lt;img src="image.png"&gt;</wb:panel></wb:topic>`,
		`<wb:topic name="t"><wb:panel recap="code">` + "\n" + fence + "xml\n" + `<wb:panel src="/external/example.md"/>` + "\n" + fence + "\n" + `</wb:panel></wb:topic>`,
		`<wb:topic name="t"><wb:panel recap="relative" src="panel.md"/></wb:topic>`,
		fmt.Sprintf(`<wb:topic name="t"><wb:panel recap="local" src="%s"/></wb:topic>`, filepath.ToSlash(filepath.Join(root, "panel.md"))),
	} {
		result := callToolOnce(t, s, 20+i, "whiteboard.update", map[string]any{"session_key": caller, "commands": commands})
		if toolIsError(t, result) {
			t.Fatal(result)
		}
	}
	if data, err := os.ReadFile(marker); !os.IsNotExist(err) {
		t.Fatalf("ordinary sources enumerated worktrees: %q %v", data, err)
	}
}
