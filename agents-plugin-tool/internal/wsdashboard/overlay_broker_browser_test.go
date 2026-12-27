//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestOverlayBrokerBrowser(t *testing.T) { testOverlayBrokerBrowser(t, false) }

func TestOverlayBrokerPairedBrowser(t *testing.T) { testOverlayBrokerBrowser(t, true) }

func testOverlayBrokerBrowser(t *testing.T, paired bool) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) { o.noGitBadge = false })
	if !paired {
		// The shell reads lock and alert summaries. The paired variant stays
		// unbound: its load sensitivity is tracked separately.
		bindGitPageServices(t, f)
	}
	gitPageHistory(t, f.project, 1, 1)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	const view = "<ws:view><v:mermaid title=\"Broker live diagram\">\nsequenceDiagram\n participant Alice\n participant Bob\n Alice->>Bob: Hello\n <v:node for=\"Alice\" title=\"Alice\">Full viewport detail.</v:node>\n</v:mermaid></ws:view>"
	st := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{Name: "Overlay", Body: "Broker regression", Entries: []wswhiteboard.Entry{
		{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Live panel", Text: view},
	}}}}
	if paired {
		st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: "e3", Seq: 1, Kind: wswhiteboard.EntryAgent, Role: wswhiteboard.EntryRoleReply, ForPanel: "p1", ForEntry: "e1", Text: "Paired summary"})
	}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.boards["livesession"] = st
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 1, Board: regions, References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "Overlay regression"}, {Kind: wslive.RingReply, Text: view}}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	// Append a genuine later version of the same panel; the browser applies it
	// through the normal stream/morph path while the top modal remains open.
	st.Seq = 2
	st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: "e2", Seq: 2, Kind: wswhiteboard.EntryPanel, PanelID: "p1", Recap: "Replaced panel", Text: strings.ReplaceAll(view, "Hello", "AppendedVersion")})
	if paired {
		st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: "e4", Seq: 2, Kind: wswhiteboard.EntryAgent, Role: wswhiteboard.EntryRoleReply, ForPanel: "p1", ForEntry: "e2", Text: "Updated paired summary"})
	}
	next, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "livesession"}))
	if err != nil {
		t.Fatal(err)
	}
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 2, Board: next})
		f.d.Index().Refresh()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	script := "testdata/overlay-broker.browser.cjs"
	if paired {
		script = "testdata/overlay-broker-paired.browser.cjs"
	}
	out, err := exec.CommandContext(ctx, "node", script, f.base, updates.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("overlay broker Chromium: %v", err)
	}
}
