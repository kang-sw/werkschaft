package wsdashboard

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestOverlayBrokerModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	const name = "ws-overlay-broker-classic.mjs"
	const body = "window.WsOverlayBroker = {registerFrame() {}};"
	if err := os.WriteFile(filepath.Join(gen, name), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, name); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	// The standalone viewer stays embedded even while the live broker differs.
	assets, err := wswhiteboard.ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Revert()
	embedded, err := wswhiteboard.ImageViewerAssets()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(assets.ViewerScript), []byte(body)) || assets != embedded {
		t.Fatal("standalone viewer followed the live broker")
	}
}

func TestOverlayBrokerBrowser(t *testing.T) { testOverlayBrokerBrowser(t, false) }

func TestOverlayBrokerPairedBrowser(t *testing.T) { testOverlayBrokerBrowser(t, true) }

func testOverlayBrokerBrowser(t *testing.T, paired bool) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) { o.noGitBadge = false })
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
