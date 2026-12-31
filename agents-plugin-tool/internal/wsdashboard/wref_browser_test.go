//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWrefProductionBrowser(t *testing.T) {
	runWrefBrowser(t, "production")
}

func TestWrefTopicBottomBrowser(t *testing.T) {
	runWrefBrowser(t, "topic-bottom")
}

// Synthetic retained state, real production page/render/history/navigation owners.
// Each target state gets an independent session so reload starts unmaterialized.
func runWrefBrowser(t *testing.T, suite string) {
	t.Helper()
	if testing.Short() {
		t.Skip("isolated browser fixture")
	}
	wstestutil.RequirePlaywright(t)
	artifacts := os.Getenv("WS_WREF_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	} else if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_WREF_ARTIFACTS must be absolute")
	}
	if suite == "topic-bottom" {
		artifacts = filepath.Join(artifacts, suite)
	}
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	refs := dashboardWrefs + ` <ws:wref q="999"/> <ws:wref topic="plan">긴 사용자 지정 한글 &amp; Unicode Ω label wrapping across prose</ws:wref> {{42}} {{p2}}` + "\n\n`<ws:wref q=\"42\"/>`"
	for _, mode := range []string{"open", "closed", "lazy"} {
		id := "wref" + mode
		register(t, f.dir, id, f.project, time.Now())
		st := dashboardWrefState()
		st.Seq = 1
		st.Items[0].Class = "technical"
		st.Items[0].Title = "Exact question target"
		st.Items[0].Status = "open"
		st.Items = append(st.Items, wswhiteboard.Item{ID: 99, Class: "policy", Topic: "source", Status: "open", Title: refs, Options: []string{"yes", "no"}})
		st.Topics[0].Entries = []wswhiteboard.Entry{{ID: "e8", Kind: wswhiteboard.EntryAgent, Text: "Exact entry target"}, {ID: "e9", Kind: wswhiteboard.EntryPanel, PanelID: "p2", Recap: "Exact panel target", Text: "Target body"}}
		if mode == "lazy" {
			for i := 10; i < 110; i++ {
				st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", i), Kind: wswhiteboard.EntryAgent, Text: fmt.Sprintf("History context %d", i)})
			}
		}
		if mode == "closed" {
			st.Items[0].Status = "done"
			st.ClosedTopics = []string{"plan"}
			for i := 0; i < 35; i++ {
				name := fmt.Sprintf("filler%d", i)
				st.Topics = append(st.Topics, wswhiteboard.TopicDoc{Name: name, Body: "closed context"})
				st.ClosedTopics = append(st.ClosedTopics, name)
			}
		}
		st.Topics = append(st.Topics, wswhiteboard.TopicDoc{Name: "source", Entries: []wswhiteboard.Entry{{ID: "e200", Kind: wswhiteboard.EntryAgent, Text: refs}, {ID: "e201", Kind: wswhiteboard.EntryPanel, PanelID: "p3", Recap: "Source iframe", Text: refs}}})
		board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: id, LazyHistory: true}))
		if err != nil {
			t.Fatal(err)
		}
		f.src.boards[id] = st
		f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board, References: wswhiteboard.NewReferenceLookup(st), BoardTargets: BoardNavigationTargets(st)})
		effects, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{{Kind: "log", Topic: "source", EntryID: "e200", Field: "text", After: refs}, {Kind: "panel", Topic: "source", EntryID: "e201", PanelID: "p3", Field: "payload", After: refs}})
		if !ok {
			t.Fatal("effects fixture")
		}
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: refs}, effects}); err != nil {
			t.Fatal(err)
		}
	}
	register(t, f.dir, "wrefboardless", f.project, time.Now())
	f.src.setPage("wrefboardless", PageContent{Seq: 1})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "wrefboardless")), []wslive.RingEntry{{Kind: wslive.RingReply, Text: dashboardWrefs}}); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true; o.Tracker = &fakeTracker{} })
	f.base = endpointURL(f.d.Endpoint(), "")
	if u, err := url.Parse(f.base); err != nil || u.Port() == "29417" {
		t.Fatal("fixture must use disposable port")
	}
	waitFor(t, "wref sessions indexed", func() bool { _, ok := f.d.Index().Session("wrefopen"); return ok })
	code, body := get(t, f.base+"/s/wrefopen?frame=1")
	if code != 200 || !strings.Contains(body, `class="msg fromlead"`) || !strings.Contains(body, `data-wb-nav="item-42"`) {
		t.Fatalf("served wref fixture preflight: status=%d: %.2000s", code, body)
	}
	// Serve the actual linked mockup files, including its CSS and script.
	mockup := httptest.NewServer(http.FileServer(http.Dir(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261201", "wb-wref-chips"))))
	defer mockup.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/wref-browser.cjs", f.base, mockup.URL, artifacts, suite)
	out, err := cmd.CombinedOutput()
	if writeErr := os.WriteFile(filepath.Join(artifacts, "browser.log"), out, 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	t.Log(strings.TrimSpace(string(out)))
	t.Logf("wref %s artifacts: %s", suite, artifacts)
	if err != nil {
		t.Fatalf("production wref browser: %v", err)
	}
}
