//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestBoardDisclosurePersistenceBrowser exercises all four Phase 2 disclosure
// persistence scenarios end-to-end against real board JSON/SSE updates,
// BoardDB lazy entry hydration, in-place swapSession, same-tab reload, and
// offscreen virtualization/eviction in headless Chromium.
func TestBoardDisclosurePersistenceBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	wsdevassets.Revert()

	var source *boardJSONPageFake
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
		o.Sessions = source
	})
	now := time.Now()
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
	})
	addLivePeer(t, f)
	peer, ok := f.d.Index().Session("livepeer")
	if !ok {
		t.Fatal("livepeer missing from fixture")
	}
	peer.Harness = "pi"
	if err := WriteRegistration(f.dir, peer.Registration); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, f.dir, "livepeer", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
	})

	source.mu.Lock()
	if source.ranges == nil {
		source.ranges = map[string]*wswhiteboard.BoardDB{}
	}
	source.mu.Unlock()

	publishBoard := func(rid string, st *wswhiteboard.State) {
		t.Helper()
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
			Layout:      wswhiteboard.LayoutFull,
			ReplyID:     rid,
			Location:    time.UTC,
			LazyHistory: true,
		})
		view.Lang = "en"
		regions, proj, err := wswhiteboard.ProjectBoard(view, wswhiteboard.BoardJSONReuse{})
		if err != nil {
			t.Fatalf("ProjectBoard(%s): %v", rid, err)
		}
		regions.Board = template.HTML(proj.AssembleBoardHTML())
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		var frozen wswhiteboard.State
		if err := json.Unmarshal(raw, &frozen); err != nil {
			t.Fatal(err)
		}
		db, err := wswhiteboard.CreateBoardDB(t.TempDir(), &frozen, wswhiteboard.BoardDBOptions{})
		if err != nil {
			t.Fatalf("CreateBoardDB(%s): %v", rid, err)
		}
		t.Cleanup(func() { db.Close() })
		source.mu.Lock()
		source.ranges[rid] = db
		source.boards[rid] = &frozen
		source.mu.Unlock()
		source.setPage(rid, PageContent{
			HasBoard:        true,
			Seq:             st.Seq,
			Board:           regions,
			BoardProjection: proj,
		})
		f.d.index.Nudge(rid, f.project)
		f.d.index.Settle()
	}

	day := now.Add(-time.Hour).UTC()
	step := 0
	apply := func(st *wswhiteboard.State, xml string) {
		t.Helper()
		step++
		if _, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{Now: day.Add(time.Duration(step) * time.Minute)}); len(problems) != 0 {
			t.Fatalf("Apply(%s): %v", xml, problems)
		}
	}

	// Build Session A (livesession) initial board.
	// Order matters for Scenario 2: live-md + live-doc sit at the top; spacer
	// pushes offscreen-def and offscreen-exp cleanly outside the 1200px viewport
	// while remaining mounted (not yet virtualized).
	stA := &wswhiteboard.State{}
	apply(stA, `<wb:topic name="live-md" label="Live MD"><wb:panel name="md" recap="MD v1">MD-V1-BODY-MARKER</wb:panel></wb:topic>`)
	apply(stA, `<wb:topic name="live-doc" label="Live Doc"><wb:panel name="docp" recap="Doc v1"><ws:view><v:kv><v:row k="Kind">DocFrameV1</v:row></v:kv></ws:view></wb:panel></wb:topic>`)
	apply(stA, `<wb:topic name="swap-details" label="Swap Details"><wb:add class="technical"><wb:title>Swap item A</wb:title><wb:why>SWAP-ITEM-A-CTX</wb:why></wb:add></wb:topic>`)
	apply(stA, fmt.Sprintf(`<wb:answer id="%d" value="ok">Settled item A</wb:answer>`, stA.Items[len(stA.Items)-1].ID))
	apply(stA, `<wb:topic name="closing-a" label="Closing Topic"><wb:body>Closing body text</wb:body><wb:add class="technical"><wb:title>Closing item A</wb:title><wb:why>CLOSE-ITEM-A-CTX</wb:why></wb:add></wb:topic>`)
	apply(stA, fmt.Sprintf(`<wb:answer id="%d" value="ok">Settled closing item A</wb:answer>`, stA.Items[len(stA.Items)-1].ID))
	apply(stA, `<wb:topic name="unviewed-a" label="Unviewed Topic"><wb:panel name="unv" recap="Unviewed">UNVIEWED-DEFAULT-BODY</wb:panel></wb:topic>`)
	// Moderately tall spacer topics push offscreen-def/offscreen-exp below the viewport.
	for i := 0; i < 6; i++ {
		pad := strings.Repeat(fmt.Sprintf("Spacer %d paragraph line for viewport separation.\n\n", i), 4)
		apply(stA, fmt.Sprintf(`<wb:topic name="spacer-%d" label="Spacer %d"><wb:body>%s</wb:body></wb:topic>`, i, i, pad))
	}
	apply(stA, `<wb:topic name="offscreen-def" label="Offscreen Default"><wb:panel name="odef" recap="ODef v1">ODEF-V1-BODY-MARKER</wb:panel></wb:topic>`)
	apply(stA, `<wb:topic name="offscreen-exp" label="Offscreen Explicit"><wb:panel name="oexp" recap="OExp v1">OEXP-V1-BODY-MARKER</wb:panel></wb:topic>`)
	// Extra topics below so scrolling to the end virtualizes live-md (Scenario 4).
	for i := 0; i < 14; i++ {
		pad := strings.Repeat(fmt.Sprintf("Tail %d paragraph for virtualization.\n\n", i), 3)
		apply(stA, fmt.Sprintf(`<wb:topic name="tail-%d" label="Tail %d"><wb:body>%s</wb:body></wb:topic>`, i, i, pad))
	}
	publishBoard("livesession", stA)

	// Build Session B (livepeer) board reusing identical topic/panel names to
	// prove dynamic data-rid scoping prevents cross-session key collisions.
	stB := &wswhiteboard.State{}
	apply(stB, `<wb:topic name="swap-details" label="Swap Details B"><wb:add class="technical"><wb:title>Swap item B</wb:title><wb:why>SWAP-ITEM-B-CTX</wb:why></wb:add></wb:topic>`)
	apply(stB, fmt.Sprintf(`<wb:answer id="%d" value="ok">Settled item B</wb:answer>`, stB.Items[len(stB.Items)-1].ID))
	apply(stB, `<wb:topic name="live-md" label="Live MD B"><wb:panel name="md" recap="B MD v1">B-MD-V1-BODY-MARKER</wb:panel></wb:topic>`)
	apply(stB, `<wb:topic name="live-md"><wb:panel name="md" recap="B MD v2">B-MD-V2-BODY-MARKER</wb:panel></wb:topic>`)
	publishBoard("livepeer", stB)

	ids := map[string]string{}
	recordIDs := func(prefix string, st *wswhiteboard.State) {
		for _, topic := range st.Topics {
			for _, e := range topic.Entries {
				if e.Kind != wswhiteboard.EntryPanel {
					continue
				}
				switch {
				case strings.Contains(e.Text, "MD-V1-BODY-MARKER") && prefix == "a":
					ids["aMdPanel"], ids["aMdV1"] = e.PanelID, e.ID
				case strings.Contains(e.Text, "DocFrameV1") && prefix == "a":
					ids["aDocPanel"], ids["aDocV1"] = e.PanelID, e.ID
				case strings.Contains(e.Text, "ODEF-V1-BODY-MARKER") && prefix == "a":
					ids["aOdefPanel"], ids["aOdefV1"] = e.PanelID, e.ID
				case strings.Contains(e.Text, "OEXP-V1-BODY-MARKER") && prefix == "a":
					ids["aOexpPanel"], ids["aOexpV1"] = e.PanelID, e.ID
				case strings.Contains(e.Text, "UNVIEWED-DEFAULT-BODY") && prefix == "a":
					ids["aUnvPanel"], ids["aUnvEntry"] = e.PanelID, e.ID
				case strings.Contains(e.Text, "B-MD-V1-BODY-MARKER") && prefix == "b":
					ids["bMdPanel"], ids["bMdV1"] = e.PanelID, e.ID
				}
			}
		}
		for _, it := range st.Items {
			if it.Topic == "swap-details" && prefix == "a" {
				ids["aSwapItem"] = fmt.Sprintf("settlement:%d", it.ID)
			}
			if it.Topic == "swap-details" && prefix == "b" {
				ids["bSwapItem"] = fmt.Sprintf("settlement:%d", it.ID)
			}
			if it.Topic == "closing-a" && prefix == "a" {
				ids["aCloseItem"] = fmt.Sprintf("settlement:%d", it.ID)
			}
		}
	}
	recordIDs("a", stA)
	recordIDs("b", stB)
	for _, k := range []string{"aMdPanel", "aMdV1", "aDocPanel", "aDocV1", "aOdefPanel", "aOdefV1", "aOexpPanel", "aOexpV1", "aUnvPanel", "aSwapItem", "aCloseItem", "bMdV1", "bSwapItem"} {
		if ids[k] == "" {
			t.Fatalf("missing fixture id %q in %v", k, ids)
		}
	}
	idJSON, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Query().Get("action") {
		case "update-s1":
			apply(stA, `<wb:topic name="live-md"><wb:panel name="md" recap="MD v2">MD-V2-BODY-MARKER</wb:panel></wb:topic>`)
			apply(stA, `<wb:topic name="live-doc"><wb:panel name="docp" recap="Doc v2"><ws:view><v:kv><v:row k="Kind">DocFrameV2</v:row></v:kv></ws:view></wb:panel></wb:topic>`)
			publishBoard("livesession", stA)
			w.WriteHeader(http.StatusNoContent)
		case "update-s2":
			apply(stA, `<wb:topic name="offscreen-def"><wb:panel name="odef" recap="ODef v2">ODEF-V2-BODY-MARKER</wb:panel></wb:topic>`)
			apply(stA, `<wb:topic name="offscreen-exp"><wb:panel name="oexp" recap="OExp v2">OEXP-V2-BODY-MARKER</wb:panel></wb:topic>`)
			publishBoard("livesession", stA)
			w.WriteHeader(http.StatusNoContent)
		case "close-topic":
			apply(stA, `<wb:topic name="closing-a"><wb:close result="done"/></wb:topic>`)
			publishBoard("livesession", stA)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	}))
	defer updates.Close()

	t.Logf("fixture ids: %s", idJSON)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))
	defer cancel()
	script := filepath.Join("testdata", "board-disclosure-persistence.browser.cjs")
	cmd := exec.CommandContext(ctx, node, script, f.base, updates.URL, string(idJSON))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium disclosure persistence: %v", err)
	}
}
