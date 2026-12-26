//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSettingsGearScopeBrowser serves two projects (the first with a linked
// worktree), two live sessions and an archived one, and has Chromium open
// every kind of settings gear from every kind of view. Requires Playwright and Chromium.
func TestSettingsGearScopeBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	d, root, second, linked := startSettingsGearScopeDaemon(t)
	runSettingsBrowserScript(t, "settings gear scope", "testdata/settings-gear-scope.browser.cjs", endpointURL(d.Endpoint(), ""),
		settingsID("workspace", root), settingsID("workspace", second), settingsID("worktree", root), settingsID("worktree", linked),
		"sessionone", "sessiontwo", "archivedone")
}

// TestSettingsSectionTabBrowser opens the same fixture's Settings in Chromium
// and checks that the section tab is written into the URL in place and kept
// across layer switches, with an unknown section falling back to the default
// account section.
func TestSettingsSectionTabBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	d, root, _, _ := startSettingsGearScopeDaemon(t)
	runSettingsBrowserScript(t, "settings section tab", "testdata/settings-section-tab.browser.cjs", endpointURL(d.Endpoint(), ""),
		settingsID("workspace", root), settingsID("worktree", root), "sessionone")
}

func runSettingsBrowserScript(t *testing.T, name string, script string, args ...string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", append([]string{script}, args...)...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("%s Chromium acceptance: %v", name, err)
	}
}

// startSettingsGearScopeDaemon serves two projects (the first with a linked
// worktree), two live sessions and an archived one, and returns the daemon with
// the first project's root, the second project's root and the linked worktree.
func startSettingsGearScopeDaemon(t *testing.T) (*Daemon, string, string, string) {
	t.Helper()
	base, oldRoot := worktreeRepo(t)
	root := filepath.Join(base, "devenv")
	if err := os.Rename(oldRoot, root); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "branch", "-m", "develop")
	linked := filepath.Join(base, "config-git-sync")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feat/config-git-sync", linked)
	second := filepath.Join(base, "my-app")
	gitRun(t, base, "init", "-q", "-b", "main", second)
	gitCommit(t, second, "a")

	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{{Key: "workflow.lang", Type: "string"}})
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), RepoRoot: root}
	repo, _ := wsconfig.RepoPath(opts)
	if err := os.MkdirAll(filepath.Dir(repo), 0o700); err != nil {
		t.Fatal(err)
	}
	opts.RepoRoot = ""
	backend := &ConfigBackend{
		Catalog: catalog, Options: opts,
		LoadCompanion: func() (CompanionConfig, error) { return CompanionConfig{}, nil },
		Session: func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
			return wsconfigservice.SessionLayer{Effective: map[string]string{}}, nil, "never-return-this-session-key", true
		},
	}

	// The real daemon always offers the Settings account section, which is the
	// one Settings opens on; the slot registry is the cheapest service that
	// enables it. Resolve PLAYWRIGHT_BROWSERS_PATH before isolating HOME so
	// Chromium still launches when the caller did not export it.
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("HOME", t.TempDir())
	accountSlots := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(accountSlots.Close)

	dir := filepath.Join(t.TempDir(), "dashboard")
	src := newPageFake()
	now := time.Now()
	for id, project := range map[string]string{"sessionone": root, "sessiontwo": linked, "archivedone": root} {
		reg := register(t, dir, id, project, now)
		reg.Hosted = true
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		src.setPage(id, PageContent{})
	}
	if err := WriteSessionHidden(dir, "archivedone", true); err != nil {
		t.Fatal(err)
	}
	d := startIndexedDaemon(t, dir, src, time.Hour, withWorkspaces(t), func(o *DaemonOptions) {
		o.Config, o.Worktrees, o.noGitBadge = backend, gitWorktreeSource{}, true
		o.AccountSlots = accountSlots
		seedPostCutoverFloor(t, o)
	})
	for _, path := range []string{root, second} {
		if _, err := d.workspaces.add(path, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.recordUserWorktree(root, linked, "feat/config-git-sync"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "gear scope test index", func() bool {
		_, ok := d.Index().Session("sessiontwo")
		return d.Index().Loaded() && ok
	})

	return d, root, second, linked
}
