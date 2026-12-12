//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

func TestInProcessCoreHolderWindowsToolhelpChildren(t *testing.T) {
	f := newInProcessHolderFixture(t)
	id, st, _ := f.spawn(t, "toolhelp")
	f.waitText(t, id, "READY")
	if st.PID != f.record.PID {
		t.Fatalf("controller PID=%d holder=%d", st.PID, f.record.PID)
	}
	// READY proves the payload is admitted; both the suspended cmd anchor and
	// the stdin-blocked payload stay alive until this test releases the job.
	tree, err := wsproctree.Snapshot([]int{f.record.PID})
	if err != nil {
		t.Fatal(err)
	}
	var anchor, payload int
	jobProcs := map[int]bool{}
	for _, proc := range tree {
		if proc.PID == f.record.PID || proc.PPID != f.record.PID {
			continue
		}
		switch {
		case strings.EqualFold(proc.Name, "cmd.exe"):
			anchor++
		case strings.EqualFold(proc.Name, filepath.Base(os.Args[0])):
			payload++
		default:
			t.Fatalf("unexpected holder child (no ws-mcp allowed): %+v", proc)
		}
		jobProcs[proc.PID] = true
	}
	if anchor != 1 || payload != 1 {
		t.Fatalf("anchor=%d payload=%d tree=%+v", anchor, payload, tree)
	}
	// Windows attaches a hidden console host to console images started with
	// CREATE_NO_WINDOW; it is OS infrastructure, not a ws self-spawn. Accept it
	// only directly beneath the identified anchor or payload.
	for _, proc := range tree {
		if proc.PID == f.record.PID || proc.PPID == f.record.PID {
			continue
		}
		if !jobProcs[proc.PPID] || !strings.EqualFold(proc.Name, "conhost.exe") {
			t.Fatalf("unexpected descendant: %+v tree=%+v", proc, tree)
		}
	}
	f.input(t, id, "release\n", true)
	f.waitState(t, id, "exited")
}
