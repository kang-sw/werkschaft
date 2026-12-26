//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestUnifiedCardPageZeroBrowser is the unified card dashboard's
// non-regression run of Page 0 (ticket 261204 Verification, browser items) in
// Chromium (unified-card.browser.cjs) on the gallery fixture, with a claude
// adapter that lists /compact, two running agents, a 400-entry ring and a
// reply streamed on request. At 1600x900 the reply follows the bottom, two
// board topics move into one conversation tab and split there, a reply
// streamed while that tab shows is followed when Page 0 returns, Page 0's
// reading offset and composer draft survive the tab round trip, an older
// history page lands with the reader's row held, /compact is picked and sent,
// a plain message is sent, and the agents island opens and closes. At 900x900
// the board, a system page, the user tab and a pinned page are selected from
// the strip (the page shown in the one column, never away, with no second
// rail) and the composer and island still work on Page 0's return. At
// 1280x900 two columns and the board gallery's overlay; at 1600 the docked
// toolbar Files sheet covers the conversation column and an explicit "tabs"
// layout is one column. Brain compact shows Page 0 alone whatever page the
// full layout selected, and a saved conversation keeps its tab bar.
// WS_L5_SHOTS=<dir> also writes the live and mockup captures for the visual
// comparison (1600x900 and 900x900, both themes).
func TestUnifiedCardPageZeroBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	// The two running agents below make the page fetch the exec HUD routes.
	f.d.SetExecJobs(&changesService{
		execTreeFake: &execTreeFake{execJobsFake: &execJobsFake{}, trees: map[string][]ExecTreeNode{
			"livesession": {{ID: "livesession", Label: "root"}},
		}},
		read: func(_ execjob.HUDScope, cursor string) (execjob.HUDDelta, error) {
			return execjob.HUDDelta{Cursor: "1", Reset: cursor != "1"}, nil
		},
	})

	// The ring: 400 entries of varying height, so older pages load on wheel.
	entries := make([]wslive.RingEntry, 0, 400)
	for i := 0; i < 400; i++ {
		if i%2 == 0 {
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("Turn #%03d question", i)})
			continue
		}
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Turn #%03d answer\n\n%s", i, strings.Repeat("A paragraph that wraps over a few lines in the conversation pane. ", 1+i%4*3))})
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), entries); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	agent := func(id, label string) wslive.Agent {
		a := wslive.Agent{ID: id, Label: label, Status: wslive.StatusRunning, Model: "sonnet-5.5", StartedAt: now - 60000}
		a.Phase, a.TurnStartedAt = wslive.PhaseThinking, now-60000
		return a
	}
	snap := func(reply string) wslive.Snapshot {
		s := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
			Commands: []wslive.SlashCommand{{Name: "compact", Source: "builtin"}},
			Agents:   []wslive.Agent{agent("a1", "explore-ui"), agent("a2", "worker-css")},
			Lead:     wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}}
		if reply != "" {
			s.Lead = wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: reply}}
		}
		return s
	}
	f.d.snapshots.SetLive(f.dir, "livesession", snap(""))
	f.d.broker.wake(liveDep("livesession"))
	// Each request streams a reply of n paragraphs ending in TAIL-<stage>.
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stage := r.URL.Query().Get("stage")
		n, ok := map[string]int{"first": 30, "away": 44}[stage]
		if !ok {
			http.Error(w, "unknown fixture stage", http.StatusBadRequest)
			return
		}
		var text strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&text, "Streamed paragraph %02d of the unified card fixture reply, long enough to wrap in the pane.\n\n", i)
		}
		text.WriteString("TAIL-" + stage)
		f.d.snapshots.SetLive(f.dir, "livesession", snap(text.String()))
		f.d.broker.wake(liveDep("livesession"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()

	// The saved (history) conversation page, served on its own.
	session := liveSession("self", "/proj", testNow)
	v := buildSessionView(pageInputs{Session: session, Ring: []wslive.RingRecord{ringRecord(1, dashboardEffect("saved only"))}, Now: testNow})
	regions, err := renderSessionRegions(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := renderSessionPage(v, regions, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if !v.SavedConversation {
		t.Fatal("fixture is not a saved conversation")
	}
	savedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, saved)
	}))
	defer savedSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/unified-card.browser.cjs")
	cmd.Env = append(os.Environ(), "UC_BASE="+f.base, "UC_UPDATES="+updates.URL, "UC_SAVED="+savedSrv.URL)
	if os.Getenv("WS_L5_SHOTS") != "" {
		mockup, _ := filepath.Abs("../../../ai-docs/assets/mockups/261204/unified-card-dashboard/index.html")
		if _, err := os.Stat(mockup); err == nil {
			cmd.Env = append(cmd.Env, "UC_MOCKUP="+mockup)
		}
	}
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	t.Log(out.String())
	if err != nil {
		t.Fatalf("unified card Page 0 Chromium: %v", err)
	}
}
