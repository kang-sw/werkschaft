package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The source deliberately rebuilds once after its first watch list capture.
// Observe every returned render instead of assuming stable pointer identity.
type unitsLiveSource struct {
	*DashboardSessionSource
	mu         sync.Mutex
	units      []*wsdashboard.BoardUnits
	aggregates int
}

func (s *unitsLiveSource) ReadPageLangTiming(reg wsdashboard.Registration, lang string, timing *wsdashboard.ServerTiming) (wsdashboard.PageContent, bool, error) {
	page, ok, err := s.DashboardSessionSource.ReadPageLangTiming(reg, lang, timing)
	s.mu.Lock()
	defer s.mu.Unlock()
	if page.Board.Board != "" {
		s.aggregates++
	}
	if page.BoardUnits != nil {
		s.units = append(s.units, page.BoardUnits)
	}
	return page, ok, err
}

func (s *unitsLiveSource) check(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aggregates != 0 || len(s.units) == 0 {
		t.Fatalf("aggregate renders=%d observed units=%d", s.aggregates, len(s.units))
	}
	for _, units := range s.units {
		if n := units.SerializationCount(); n != 0 {
			t.Fatalf("observed source render serialized aggregate %d times", n)
		}
	}
}

// The actual MCP source feeds the actual shared-page renderer, framed page,
// fragment route and topic stream. Its 5,520 history entries must not turn
// any of those canonical reads into an aggregate board serialization.
func TestDashboardUnitsLiveReadNeverSerializesAggregate(t *testing.T) {
	f := newWhiteboardFixture(t)
	if err := whiteboardFolder(f.root, f.key).Update(nil, func(s *wswhiteboard.State) error {
		for i := 0; i < 12; i++ {
			doc := wswhiteboard.TopicDoc{Name: fmt.Sprintf("live-%02d", i), Body: strings.Repeat("Window body. ", 300)}
			for j := 0; j < 460; j++ {
				s.EntrySeq++
				doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", s.EntrySeq),
					Kind: wswhiteboard.EntryAgent, Seq: j + 1, Text: fmt.Sprintf("history %d/%d", i, j), At: "2026-12-06T00:00:00Z"})
			}
			s.Topics = append(s.Topics, doc)
		}
		s.Seq = 460
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The first Apply imports every legacy Body into panel entries. Finish
	// that migration before the one-topic live-delta baseline.
	f.update(t, `<wb:topic name="live-00"><wb:log>fixture prepared</wb:log></wb:topic>`)
	dir := t.TempDir()
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.stateDir = func() (string, error) { return dir, nil }
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root, HeartbeatAt: time.Now().UTC().Format(time.RFC3339)}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	observed := &unitsLiveSource{DashboardSessionSource: src}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Version: "test", Sessions: observed, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	daemon.Index().Refresh()
	daemon.Index().Settle()
	page, ok, err := observed.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok || page.BoardUnits == nil || page.Board.Board != "" {
		t.Fatalf("live read: %v %v", ok, err)
	}
	base := fmt.Sprintf("http://127.0.0.1:%d/s/%s", daemon.Endpoint().Port, reg.ReplyID)
	cookie := dashboardCookieForTest(t, daemon)
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)
	get := func(path string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %s %v", path, resp.Status, err)
		}
		return string(body)
	}
	doc := get("?frame=1")
	hash := regexp.MustCompile(`id="r-board"[^>]*data-h="([^"]+)"`).FindStringSubmatch(doc)
	if len(hash) != 2 || !strings.Contains(doc, `data-wb-stub="1"`) {
		t.Fatal("framed page missing hash/stubs")
	}
	fragment := get("/fragment?frame=1")
	if !strings.Contains(fragment, "data-wb-stub") {
		t.Fatal("fragment missing window")
	}
	_ = get("/board/topics?name=live-00")
	unchanged, ok, err := observed.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok || unchanged.BoardUnits == nil {
		t.Fatalf("reread: %v %v", ok, err)
	}
	observed.check(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/events?frame=1&regions=board&topics=1&h=board."+hash[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	done := make(chan struct{})
	var event, payload string
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 4096), 4*1024*1024)
		name := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				name = strings.TrimPrefix(line, "event: ")
			}
			if (name == "region" || name == "board-topics") && strings.HasPrefix(line, "data: ") {
				event, payload = name, strings.TrimPrefix(line, "data: ")
				return
			}
		}
	}()
	t.Cleanup(func() { cancel(); resp.Body.Close(); wstestutil.WaitSignal(t, "topic stream stopped", done) })
	f.update(t, `<wb:topic name="live-00"><wb:log>changed-live-marker</wb:log></wb:topic>`)
	updated, ok, err := observed.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok || updated.Seq <= page.Seq {
		t.Fatalf("update did not reach source: seq %d -> %d, %v %v", page.Seq, updated.Seq, ok, err)
	}
	if !daemon.Index().Nudge(reg.ReplyID, f.root) {
		t.Fatal("update notification refused")
	}
	daemon.Index().Settle()
	// The fixture renders twelve 50-row topics under -race after a full
	// session-index fingerprint. Bound the positive publication wait by the
	// heavy integration budget, rather than the small-fixture default.
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		t.Fatalf("topic update not published: source seq %d -> %d", page.Seq, updated.Seq)
	}
	if event != "board-topics" {
		t.Fatalf("want topic delta, got %s: %.200s", event, payload)
	}
	var delta struct{ Topics []struct{ Key, HTML string } }
	if err := json.Unmarshal([]byte(payload), &delta); err != nil || len(delta.Topics) != 1 || delta.Topics[0].Key != "live-00" || !strings.Contains(delta.Topics[0].HTML, "changed-live-marker") {
		t.Fatalf("delta mismatch: %v %.200s", err, payload)
	}
	next, ok, err := observed.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok || next.Board.Board != "" || next.BoardUnits == nil {
		t.Fatalf("delta reread: %v %v", ok, err)
	}
	observed.check(t)
}
