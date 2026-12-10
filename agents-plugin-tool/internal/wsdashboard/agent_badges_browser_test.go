//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type fixedBadgeResolver struct{ badge wswhiteboard.AgentBadge }

func (r fixedBadgeResolver) AgentStatus(string) (wswhiteboard.AgentBadge, bool) {
	return r.badge, true
}

// sseBadgeBrowserSource wraps relationPageFake so each status transition records
// a real wb:log entry in TopicView while keeping AgentBadge populated, allowing
// SSE board-topics updates to push live topic changes with live agent presentation.
type sseBadgeBrowserSource struct {
	*relationPageFake
	mu    sync.Mutex
	board wswhiteboard.State
	now   time.Time
}

func newSSEBadgeBrowserSource(rel *relationPageFake) *sseBadgeBrowserSource {
	s := &sseBadgeBrowserSource{
		relationPageFake: rel,
		now:              time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC),
	}
	_ = s.recordStatus("running")
	return s
}

func (s *sseBadgeBrowserSource) envLocked() wswhiteboard.Env {
	return wswhiteboard.Env{
		RelatableAgent: func(id string) bool { return id == "boardsession" },
		Now:            s.now,
	}
}

func (s *sseBadgeBrowserSource) recordStatus(status string) []string {
	s.relationPageFake.setStatus(status)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(time.Second)
	if status == "running" {
		s.board = wswhiteboard.State{}
		_, probs := wswhiteboard.Apply(&s.board, `<wb:topic name="work" label="Work"><wb:relate agent="id:boardsession" role="review"/><wb:log>agent state: running</wb:log></wb:topic>`, s.envLocked())
		return probs
	}
	_, probs := wswhiteboard.Apply(&s.board, `<wb:topic name="work"><wb:log>agent state: `+status+`</wb:log></wb:topic>`, s.envLocked())
	return probs
}

func (s *sseBadgeBrowserSource) ReadPage(reg Registration) (PageContent, bool, error) {
	page, ok, err := s.relationPageFake.ReadPage(reg)
	if !ok || err != nil || reg.ReplyID != "livesession" {
		return page, ok, err
	}
	badge := wswhiteboard.AgentBadge{
		ReplyID: "boardsession",
		Role:    "review",
		Label:   "Reviewer",
		Status:  page.BoardAgentStamp,
		Model:   "model-1",
		Tier:    "large",
	}
	if badge.Status == "idle" {
		badge.Status, badge.Holding, badge.Alive = "done", true, true
	}
	s.mu.Lock()
	view := wswhiteboard.BuildView(&s.board, wswhiteboard.ViewInput{
		Layout:  wswhiteboard.LayoutFull,
		ReplyID: reg.ReplyID,
		Agents:  fixedBadgeResolver{badge: badge},
	})
	s.mu.Unlock()
	page.Board, err = wswhiteboard.RenderRegions(view)
	return page, ok, err
}

func TestTopicAgentBadgeSSEBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
	var source *sseBadgeBrowserSource
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = newSSEBadgeBrowserSource(&relationPageFake{pageFake: o.Sessions.(*pageFake), status: "running"})
		o.Sessions = source
	})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probs := source.recordStatus(r.URL.Query().Get("value")); len(probs) > 0 {
			http.Error(w, strings.Join(probs, "; "), http.StatusBadRequest)
			return
		}
		f.d.broker.wake(liveDep("related"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/agent-badges-sse.browser.cjs", f.base, control.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("agent badge SSE Chromium: %v", err)
	}
}
