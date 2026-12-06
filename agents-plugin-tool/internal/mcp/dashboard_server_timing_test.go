package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestDashboardServerTimingBoardMemo(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="t"><wb:body>timing</wb:body></wb:topic>`)
	read := func(want string) {
		t.Helper()
		timing := &wsdashboard.ServerTiming{}
		_, ok, err := src.ReadPageLangTiming(reg, "", timing)
		if err != nil || !ok {
			t.Fatalf("read: %v %v", ok, err)
		}
		if !strings.Contains(timing.String(), `desc="`+want+`"`) {
			t.Fatalf("want %s: %s", want, timing)
		}
	}
	read("miss")
	read("miss") // first render has no validated watch stamp
	read("hit")
	assets, err := wsdevassets.Open(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	wswhiteboard.SetDevAssets(assets)
	t.Cleanup(func() { wswhiteboard.SetDevAssets(nil) })
	read("dev-bypass")
}
