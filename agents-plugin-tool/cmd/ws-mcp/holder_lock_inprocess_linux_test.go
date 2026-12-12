//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

func TestInProcessCoreHolderLinuxChildrenDoNotStartWsMCP(t *testing.T) {
	f := newInProcessHolderFixture(t)
	running, _, _ := f.spawn(t, "linux-tree", "--exclusive")
	f.waitText(t, running, "READY")
	queued, _, domain := f.spawn(t, "linux-queued")
	f.waitQueued(t, queued, domain)
	// Both known boundaries are blocked: the admitted payload on stdin and the
	// queued anchor before Acquire. Assert the census now, without waiting for
	// an unwanted controller process to disappear.
	tree, err := wsproctree.Snapshot([]int{f.record.PID})
	if err != nil {
		t.Fatal(err)
	}
	direct := 0
	for _, proc := range tree {
		if proc.PID == f.record.PID {
			continue
		}
		image, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", proc.PID))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Clean(image) == filepath.Clean(f.bin) {
			t.Fatalf("self-spawn: %+v image=%s", proc, image)
		}
		if proc.PPID == f.record.PID {
			direct++
		}
	}
	if direct != 2 {
		t.Fatalf("expected running payload plus queued shell gate, tree=%+v", tree)
	}
	f.input(t, running, "release\n", true)
	f.waitText(t, queued, "READY")
	f.input(t, queued, "release\n", true)
	f.waitState(t, running, "exited")
	f.waitState(t, queued, "exited")
}
