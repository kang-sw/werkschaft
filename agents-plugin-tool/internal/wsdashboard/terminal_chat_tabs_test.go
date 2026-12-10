package wsdashboard

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestTerminalChatTabsTemplateAndAssets(t *testing.T) {
	manager := newTermGoHub(t, filepath.Join(t.TempDir(), wsholder.DirName), 0)
	f := startPageFixture(t, lanMode, withHolders(manager))
	port := strconv.Itoa(f.d.Endpoint().Port)
	local := viewer{peer: "127.0.0.1:50000", host: "127.0.0.1:" + port, localCookie: true}
	lan := viewer{peer: "192.168.7.30:50000", host: "192.168.7.20:" + port, cookie: readLANToken(t, f.dir)}

	// The live column tabs (#ctabs and their add-terminal button) are retired:
	// the conversation gallery strip's + dot (#conv-tab-add) is the launcher.
	localPage := serve(f.d, local, "GET", "/s/livesession?frame=1", "").Body.String()
	if strings.Contains(localPage, `id="ctabs"`) || strings.Contains(localPage, `data-ctab-add-term`) {
		t.Error("live session page must not carry the retired #ctabs add-terminal button")
	}
	if scroll, add := strings.Index(localPage, `id="conv-tabs-scroll"`), strings.Index(localPage, `id="conv-tab-add"`); scroll < 0 || add < scroll {
		t.Errorf("live session page must carry the strip's + dot after its tab scroller (scroll=%d add=%d)", scroll, add)
	}

	lanPage := serve(f.d, lan, "GET", "/s/livesession?frame=1", "").Body.String()
	if strings.Contains(lanPage, `data-ctab-add-term`) {
		t.Error("LAN viewer page must omit #ctabs add-terminal button")
	}

	boardPage := serve(f.d, local, "GET", "/s/boardsession?frame=1", "").Body.String()
	if strings.Contains(boardPage, `data-ctab-add-term`) {
		t.Error("board-only/history page must omit #ctabs add-terminal button")
	}

	plain := startPageFixture(t, withHolders(newFakeHolders()))
	plainLocal := viewer{peer: "127.0.0.1:50000", host: "127.0.0.1:" + strconv.Itoa(plain.d.Endpoint().Port), localCookie: true}
	noTermPage := serve(plain.d, plainLocal, "GET", "/s/livesession?frame=1", "").Body.String()
	if strings.Contains(noTermPage, `data-ctab-add-term`) {
		t.Error("session page without terminals must omit #ctabs add-terminal button")
	}
}
