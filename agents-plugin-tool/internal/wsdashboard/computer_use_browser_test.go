//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

type computerUseBrowserHost struct {
	*stubWhiteboardAgentHost
	statusMu  sync.Mutex
	installed bool
}

func (h *computerUseBrowserHost) ComputerUseStatus(context.Context) wscomputeruse.Status {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	return h.status()
}

func (h *computerUseBrowserHost) status() wscomputeruse.Status {
	if h.installed {
		return wscomputeruse.Status{Available: true, Version: "0.2.1", Path: "/fixture/cache/gotto-hando"}
	}
	return wscomputeruse.Status{Error: "fixture: binary missing"}
}

func (h *computerUseBrowserHost) InstallComputerUse(context.Context) (wscomputeruse.Status, error) {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	h.installed = true
	return h.status(), nil
}

// TestComputerUseBrowserAcceptance exercises the shipped module route and real
// composer/menu/Settings glue in Chromium. Only desktop binary execution and
// lead HTTP replies are fixtures; no desktop-control executable is launched.
func TestComputerUseBrowserAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("browser acceptance starts a dashboard listener and Chromium")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: "workflow.lang", Type: "string", Default: "English"},
		{Key: "computer_use.gotto_hando_path", Type: "string", Default: "", GlobalOnly: true},
		{Key: "computer_use.gotto_hando_mirror_url", Type: "string", Default: "", GlobalOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend := &ConfigBackend{
		Catalog: catalog,
		Options: wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()},
		Session: func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
			return wsconfigservice.SessionLayer{}, nil, "", true
		},
	}
	host := &computerUseBrowserHost{stubWhiteboardAgentHost: &stubWhiteboardAgentHost{
		meta: map[string]AgentSessionMeta{
			"livesession":  {Hosted: true, Active: true, Backend: "codex"},
			"boardsession": {Hosted: true, IsChild: true, Active: true, Backend: "codex"},
		},
	}}
	fixture := startComposerFixture(t, func(o *DaemonOptions) {
		o.Agents = host
		o.Config = backend
	})
	reg, err := ReadRegistration(fixture.dir, "boardsession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	reg.ParentReplyID = "livesession"
	if err := WriteRegistration(fixture.dir, reg); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, fixture.dir, "boardsession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	fixture.d.Index().Refresh()
	waitFor(t, "child registration published", func() bool {
		session, ok := fixture.d.Index().Session("boardsession")
		return ok && session.ParentReplyID == "livesession"
	})
	code, body := get(t, fixture.base+"/computer-use.mjs")
	if code != 200 || !strings.Contains(body, "mountComputerUseToggle") {
		t.Fatalf("build frontend before browser acceptance: module route = %d", code)
	}
	// The browser owns request barriers and joins all routes before closing.
	// This outer budget is a failure bound, not an ordering assertion.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/computer-use.browser.cjs", fixture.base)
	cmd.Env = append(os.Environ(), "WS_COMPUTER_USE_APPROVED_PATH="+filepath.Join(t.TempDir(), "gotto-hando"))
	output, err := cmd.CombinedOutput()
	t.Log(string(output))
	if err != nil {
		t.Fatalf("Computer Use Chromium acceptance: %v", err)
	}
}
