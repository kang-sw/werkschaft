//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestRailAckRollupBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium acceptance")
	}
	wstestutil.RequirePlaywright(t)
	base, root := worktreeRepo(t)
	linked := filepath.Join(base, "ack-work")
	gitRun(t, root, "worktree", "add", "-q", "-b", "ack-work", linked)
	dir := t.TempDir()
	src := newPageFake()
	now := time.Now()
	first := &wswhiteboard.State{Items: []wswhiteboard.Item{
		{ID: 1, Class: wswhiteboard.ClassPolicy, Status: wswhiteboard.StatusOpen},
		{ID: 2, Class: wswhiteboard.ClassTechnical, Status: wswhiteboard.StatusOpen},
		{ID: 3, Class: wswhiteboard.ClassAnnounced, Status: wswhiteboard.StatusOpen},
	}}
	second := &wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 4, Class: wswhiteboard.ClassAnnounced, Status: wswhiteboard.StatusOpen}}}
	set := func(id string, state *wswhiteboard.State, held []int, fingerprint string) {
		src.set(id, SessionData{HasBoard: true, CountPolicy: state.OpenAskCountExcluding(held), OpenAskIDs: state.OpenAskIDs(), OpenUnheldAskIDs: state.OpenAskIDsExcluding(held), CountUnheldAcks: state.OpenAckCountExcluding(held), OpenAckIDs: state.OpenAckIDsExcluding(held), Fingerprint: fingerprint})
	}
	for _, id := range []string{"ackfirst", "acksecond"} {
		register(t, dir, id, linked, now)
		src.setPage(id, PageContent{HasBoard: true, Board: boardRegions(t, "ack rollup")})
	}
	register(t, dir, "ackhost", root, now)
	src.setPage("ackhost", PageContent{HasBoard: true, Board: boardRegions(t, "host")})
	set("ackfirst", first, []int{3}, "first")
	set("acksecond", second, nil, "second")
	d := startIndexedDaemon(t, dir, src, time.Hour, withWorkspaces(t), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Worktrees = gitWorktreeSource{}
		o.noGitBadge = true
	})
	if _, err := d.workspaces.add(root, false); err != nil {
		t.Fatal(err)
	}
	if err := d.recordUserWorktree(root, linked, "ack-work"); err != nil {
		t.Fatal(err)
	}
	d.Index().Refresh()
	release := d.rail.watch()
	defer release()
	waitFor(t, "ack rollup root indexed", func() bool {
		for _, ws := range d.railView(d.pages()).Workspaces {
			for _, wt := range ws.AdmittedWorktrees() {
				if samePath(wt.Path, linked) && len(wt.Sessions) == 2 {
					return true
				}
			}
		}
		return false
	})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		set("ackfirst", first, []int{2, 3}, "held")
		d.Index().RefreshSession("ackfirst")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	cfg, _ := json.Marshal(map[string]string{"base": endpointURL(d.Endpoint(), ""), "control": control.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/rail-ack.browser.cjs", string(cfg)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium ack rollup: %v", err)
	}
}
