package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Idle retention prunes a bundle without a board write. A page refresh must
// re-render the fallback at once: the board memo may not keep serving a frame
// whose mockup route now answers 404.
func TestWhiteboardMockupPrunedBundleRerendersFallbackOnRefresh(t *testing.T) {
	f := newWhiteboardFixture(t)
	// A clock a month ahead makes the closed topic's bundle eligible without
	// waiting; it applies to boards opened after this point.
	f.s.sessions.boards.options.Now = func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	mockDir := filepath.Join(f.root, "ai-docs", "assets", "mockups", "261126", "prune")
	if err := os.MkdirAll(mockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockDir, "index.html"), []byte(`<!DOCTYPE html><html><body><h1>Prune</h1></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.update(t, `<wb:topic name="Old"><wb:panel name="shot" recap="Pruned mockup" src="ai-docs/assets/mockups/261126/prune/index.html" /><wb:close result="done"/></wb:topic>`+
		`<wb:topic name="Live"><wb:log>keeps its memo unit</wb:log></wb:topic>`)

	src := NewDashboardSessionSource(f.s.sessions.boards)
	var evicted atomic.Value
	src.SetMockupEvictor(func(boardDir string) { evicted.Store(boardDir) })
	reg := wsdashboard.Registration{Project: f.root, ReplyID: wsmailbox.ReplyID(f.key)}
	render := func() string {
		t.Helper()
		page, ok, err := src.ReadPageLang(reg, "en")
		if err != nil || !ok || !page.HasBoard {
			t.Fatalf("ReadPageLang = (ok=%v hasBoard=%v err=%v)", ok, page.HasBoard, err)
		}
		return string(pageBoardHTML(page))
	}
	srcAttr := `data-mockup-src="/s/` + reg.ReplyID + `/board/mockup?entry=`
	if before := render(); !strings.Contains(before, srcAttr) {
		t.Fatalf("page before prune has no mockup frame: %s", before)
	}
	// A second read with nothing changed is memoized: same render.
	if again := render(); !strings.Contains(again, srcAttr) {
		t.Fatalf("memoized page lost the mockup frame")
	}

	var pruned int
	if !f.s.sessions.boards.peekHeld(f.root, f.key, func(b *wswhiteboard.BoardDB) {
		var err error
		if pruned, err = b.PruneMockups(); err != nil {
			t.Error(err)
		}
	}) {
		t.Fatal("board is not held")
	}
	if pruned != 1 {
		t.Fatalf("PruneMockups removed %d bundles, want 1", pruned)
	}
	if evicted.Load() == nil {
		t.Fatal("prune did not evict the daemon's decoded-bundle cache")
	}
	after := render()
	if strings.Contains(after, srcAttr) || !strings.Contains(after, "mockup-missing") {
		t.Fatalf("refresh after prune still serves the pruned frame: %s", after)
	}
}

func TestWhiteboardMockupEndToEndMCPAndDashboardSource(t *testing.T) {
	f := newWhiteboardFixture(t)
	mockDir := filepath.Join(f.root, "ai-docs", "assets", "mockups", "261126", "e2e")
	if err := os.MkdirAll(mockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockDir, "index.html"), []byte(`<!DOCTYPE html><html><head><link rel="stylesheet" href="app.css"></head><body><h1>E2E</h1></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockDir, "app.css"), []byte(`h1 { color: teal; }`), 0o644); err != nil {
		t.Fatal(err)
	}

	resp := f.call(t, "whiteboard.update", map[string]any{
		"session_key": f.key,
		"commands":    `<wb:topic name="Design"><wb:panel name="e2e" recap="E2E mockup" src="ai-docs/assets/mockups/261126/e2e/index.html" /></wb:topic>`,
	})
	if isToolError(resp) {
		t.Fatalf("whiteboard.update failed: %s", toolText(t, resp))
	}

	src := NewDashboardSessionSource(f.s.sessions.boards)
	var evicted string
	src.SetMockupEvictor(func(boardDir string) { evicted = boardDir })
	reg := wsdashboard.Registration{Project: f.root, ReplyID: wsmailbox.ReplyID(f.key)}

	page, ok, err := src.ReadPage(reg)
	if err != nil || !ok || !page.HasBoard {
		t.Fatalf("ReadPage = (ok=%v hasBoard=%v err=%v)", ok, page.HasBoard, err)
	}
	boardHTML := string(pageBoardHTML(page))
	if !strings.Contains(boardHTML, `data-mockup-src="/s/`+reg.ReplyID+`/board/mockup?entry=e1"`) {
		t.Fatalf("rendered board missing stable mockup src: %s", boardHTML)
	}
	if strings.Contains(boardHTML, "/fs/mock/") || strings.Contains(boardHTML, "allow-same-origin") {
		t.Fatalf("rendered board leaked /fs/mock/ or allow-same-origin")
	}

	meta, found, err := src.LookupMockup(reg, "e1")
	if err != nil || !found || meta.RootFile != "index.html" || meta.SHA256 == "" {
		t.Fatalf("LookupMockup = (%+v, %v, %v)", meta, found, err)
	}
	bundle, found, err := src.ReadMockupBundle(reg, "e1")
	if err != nil || !found || bundle.SHA256 != meta.SHA256 {
		t.Fatalf("ReadMockupBundle = (%+v, %v, %v)", bundle, found, err)
	}

	archiveBytes, ok, err := src.BoardArchive(reg)
	if err != nil || !ok || len(archiveBytes) == 0 {
		t.Fatalf("BoardArchive = (len=%d ok=%v err=%v)", len(archiveBytes), ok, err)
	}
	zipPath := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(zipPath, archiveBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	loadResp := f.call(t, "whiteboard.load", map[string]any{
		"session_key": f.key,
		"path":        zipPath,
	})
	if isToolError(loadResp) {
		t.Fatalf("whiteboard.load failed: %s", toolText(t, loadResp))
	}
	if evicted == "" {
		t.Fatalf("expected whiteboard.load to trigger SetMockupEvictor")
	}
	meta2, found, err := src.LookupMockup(reg, "e1")
	if err != nil || !found || meta2.SHA256 != meta.SHA256 {
		t.Fatalf("LookupMockup after load = (%+v, %v, %v)", meta2, found, err)
	}
}
