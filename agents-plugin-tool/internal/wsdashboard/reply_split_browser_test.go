//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestReplySplitNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "testdata/reply-split.test.cjs")
}

// A disposable daemon serves the real page, live stream and Copy route. The
// control listener lets the browser advance the reply one observable tick at a time.
func TestReplySplitBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	const rid = "splitfixture"
	const first, tail, finalTail = "**First**", "_Second_", "_Second bubble_"
	const separator = "\n<ws:split/>\n"
	dir, project, start := t.TempDir(), t.TempDir(), time.Now()
	writeTestReg(t, dir, Registration{
		ReplyID: rid, Project: project, Harness: "claude", Hosted: true,
		RegisteredAt: start.UTC().Format(time.RFC3339), HeartbeatAt: start.UTC().Format(time.RFC3339),
	})
	snapshot := func(text string) *wslive.Snapshot {
		lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
		if text != "" {
			lead.Phase = wslive.PhaseReplying
			lead.TurnStartedAt = start.UnixMilli()
			lead.Reply = &wslive.Reply{Text: text, StartedAt: start.UnixMilli()}
		}
		return &wslive.Snapshot{
			SchemaVersion: 1, ReplyID: rid, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(),
			HeartbeatMs: 300000, Lead: lead,
		}
	}
	writeSnapshot(t, dir, rid, snapshot(first))
	session := SessionDir(dir, rid)
	ring := wslive.RingDir(session)
	if err := wslive.AppendRing(ring, []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Reply in two parts"},
		// Keep the split reply between completed replies: first and tail replies
		// intentionally stay visible in Whiteboard only mode.
		{Kind: wslive.RingReply, Text: "Earlier reply"},
		{Kind: wslive.RingTurn, Reason: "completed"},
	}); err != nil {
		t.Fatal(err)
	}
	host := &stubWhiteboardAgentHost{project: project, meta: map[string]AgentSessionMeta{
		rid: {Hosted: true, Active: true, WhiteboardOnlyRev: 1},
	}}
	src := newPageFake()
	src.setPage(rid, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "Reply fixture")})
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.Agents, o.noGitBadge = host, true
	})
	waitFor(t, "reply fixture indexed", func() bool { _, ok := d.Index().Session(rid); return ok && d.Index().Loaded() })

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var text string
		switch r.URL.Path {
		case "/split":
			text = first + separator + tail
		case "/grow":
			text = first + separator + finalTail
		case "/finish":
			if err := wslive.AppendRing(ring, []wslive.RingEntry{
				{Kind: wslive.RingReply, Text: first + separator + finalTail},
				{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, DurationMs: 2000, Reason: "completed"},
				{Kind: wslive.RingReply, Text: "Later reply"},
				{Kind: wslive.RingTurn, Reason: "completed"},
			}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		d.snapshots.SetLive(dir, rid, *snapshot(text))
		if r.URL.Path == "/finish" {
			d.broker.wake(ringDep(rid))
		}
		d.broker.wake(liveDep(rid))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/reply-split.browser.cjs", endpointURL(d.Endpoint(), "/s/"+rid), control.URL)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("split reply in Chromium: %v", err)
	}
}
