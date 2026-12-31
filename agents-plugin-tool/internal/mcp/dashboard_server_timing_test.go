package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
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
		var boardMetric string
		for _, metric := range strings.Split(timing.String(), ", ") {
			if strings.HasPrefix(metric, "board;") {
				boardMetric = metric
			}
		}
		if !strings.HasSuffix(boardMetric, `;desc="`+want+`"`) {
			t.Fatalf("want %s: %s", want, timing)
		}
	}
	read("miss")
	read("hit")
	assets, err := wsdevassets.Open(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(assets)
	t.Cleanup(func() { wsdevassets.Revert() })
	read("miss")
	read("hit")
	wsdevassets.Swap(assets)
	read("miss")
	read("hit")
}
