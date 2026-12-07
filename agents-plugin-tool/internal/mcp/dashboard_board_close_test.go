package mcp

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestDashboardBoardUserCloseRefreshWithoutNudge(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="alpha" label="Alpha"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add></wb:topic><wb:topic name="beta"><wb:log>Keep</wb:log></wb:topic>`)
	var callbacks atomic.Int32
	f.s.sessions.boards.SetChanged(func(_, _ string) { callbacks.Add(1) })
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	before, ok, err := src.ReadSession(reg)
	if err != nil || !ok {
		t.Fatalf("ReadSession = %v %v", ok, err)
	}
	page := readPageOK(t, src, reg)
	result, hasBoard, err := src.UserCloseBoardTopic(reg, "alpha", page.BoardIncarnation)
	if err != nil || !hasBoard || !result.Changed {
		t.Fatalf("close = %+v %v %v", result, hasBoard, err)
	}
	if callbacks.Load() != 0 {
		t.Fatalf("close invoked changed callback (nudges.Poke): %d", callbacks.Load())
	}
	if got := f.s.sessions.boards.Revision(f.root, f.key); got != result.Revision {
		t.Fatalf("published revision = %d, want %d", got, result.Revision)
	}
	after, ok, err := src.ReadSession(reg)
	if err != nil || !ok || after.CountPolicy != 0 || after.NonLiveFingerprint == before.NonLiveFingerprint {
		t.Fatalf("stale session after close: %+v %v %v", after, ok, err)
	}
	page = readPageOK(t, src, reg)
	if !strings.Contains(string(pageBoardHTML(page)), "Topic closed by user.") {
		t.Fatal("board memo served stale open topic")
	}
	again, hasBoard, err := src.UserCloseBoardTopic(reg, "alpha", page.BoardIncarnation)
	if err != nil || !hasBoard || again.Changed || again.Revision != result.Revision || callbacks.Load() != 0 {
		t.Fatalf("repeat close = %+v %v %v callbacks=%d", again, hasBoard, err, callbacks.Load())
	}
	// Other writes must retain the normal callback, so agent-driven board
	// changes continue to re-evaluate existing unblock/overdue nudges.
	f.update(t, `<wb:topic name="beta"><wb:log>Next</wb:log></wb:topic>`)
	if callbacks.Load() != 1 {
		t.Fatalf("ordinary update lost changed callback: %d", callbacks.Load())
	}
}
