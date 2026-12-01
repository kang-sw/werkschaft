package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func (s *holdBoardSource) UserCloseBoardTopic(reg Registration, topic, incarnation string) (wswhiteboard.UserCloseResult, bool, error) {
	s.mu.Lock()
	b := s.boards[reg.ReplyID]
	s.mu.Unlock()
	if b == nil {
		return wswhiteboard.UserCloseResult{}, false, nil
	}
	result, err := b.UserCloseTopic(topic, incarnation, time.Now())
	return result, true, err
}

type closeNoticeProbe struct {
	stubAgentHost
	mu      sync.Mutex
	notices []string
	wakes   int
}

func (a *closeNoticeProbe) QueueBoardNotice(replyID, incarnation, topic, label string, revision uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.notices = append(a.notices, fmt.Sprintf("%s/%s/%s/%s/%d", replyID, incarnation, topic, label, revision))
}

func (a *closeNoticeProbe) InboxChanged(string) { a.mu.Lock(); a.wakes++; a.mu.Unlock() }

func TestBoardCloseRoute(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="design" label="Design"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add></wb:topic>`)
	dir := t.TempDir()
	project := t.TempDir()
	register(t, dir, "closesession", project, time.Now())
	register(t, dir, "noboardsess", project, time.Now())
	source := &holdBoardSource{boards: map[string]*wswhiteboard.BoardDB{"closesession": b}}
	host := &closeNoticeProbe{}
	d := startIndexedDaemon(t, dir, source, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true; o.Agents = host })
	base := endpointURL(d.Endpoint(), "")
	waitFor(t, "close session indexed", func() bool {
		s, ok := d.Index().Session("closesession")
		_, noBoard := d.Index().Session("noboardsess")
		return ok && noBoard && s.HasBoard
	})
	url := base + "/s/closesession/board/close"
	boardStream := openSSE(t, base+"/s/closesession/events?frame=1")
	waitRegionHolding(t, boardStream, regionBoard, `class="btn mini wb-topic-close"`)
	if code, _ := get(t, url); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d", code)
	}
	for _, tt := range []struct {
		name, rid, origin, body string
		status                  int
	}{
		{"cross origin", "closesession", "http://evil.example", `{"topic":"design","incarnation":""}`, 403},
		{"unknown session", "unknown", base, `{"topic":"design","incarnation":""}`, 404},
		{"no board", "noboardsess", base, `{"topic":"design","incarnation":""}`, 404},
		{"missing token", "closesession", base, `{"topic":"design"}`, 400},
		{"null token", "closesession", base, `{"topic":"design","incarnation":null}`, 400},
		{"missing topic", "closesession", base, `{"incarnation":""}`, 400},
		{"blank topic", "closesession", base, `{"topic":" ","incarnation":""}`, 400},
		{"wrong type", "closesession", base, `{"topic":1,"incarnation":""}`, 400},
		{"invalid json", "closesession", base, `{`, 400},
		{"too large", "closesession", base, strings.Repeat("x", boardCloseBodyLimit+1), 413},
		{"stale board", "closesession", base, `{"topic":"design","incarnation":"old"}`, 409},
		{"unknown topic", "closesession", base, `{"topic":"absent","incarnation":""}`, 404},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, _, raw := postJSON(t, base+"/s/"+tt.rid+"/board/close", tt.origin, tt.body)
			if code != tt.status {
				t.Fatalf("status = %d: %s, want %d", code, raw, tt.status)
			}
		})
	}
	// The daemon's localhost middleware also protects this new write route.
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"topic":"design","incarnation":""}`))
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", resp.StatusCode)
	}
	before := b.Revision()
	for i := 0; i < 2; i++ {
		code, headers, raw := postJSON(t, url, base, `{"topic":"design","incarnation":""}`)
		var result wswhiteboard.UserCloseResult
		if code != http.StatusOK || json.Unmarshal([]byte(raw), &result) != nil || result.Changed != (i == 0) {
			t.Fatalf("close %d = %d %s", i, code, raw)
		}
		if headers.Get("Cache-Control") != "no-store" {
			t.Fatal("close must not be cached")
		}
		if result.Topic != "design" || result.Label != "Design" || result.Revision != before+1 {
			t.Fatalf("result = %+v", result)
		}
	}
	waitFor(t, "index refresh without polling", func() bool { s, _ := d.Index().Session("closesession"); return s.CountPolicy == 0 })
	waitRegionHolding(t, boardStream, regionBoard, "Topic closed by user.")
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.notices) != 1 || host.wakes != 0 {
		t.Fatalf("notices=%v wakes=%d", host.notices, host.wakes)
	}
	held, err := wsinbox.Held(wsinbox.Dir(filepath.Join(dir, "sessions", "closesession")))
	if err != nil || len(held) != 0 {
		t.Fatalf("close created inbox entries: %v %v", held, err)
	}
}

type closeErrorSource struct{ *holdBoardSource }

func (s closeErrorSource) UserCloseBoardTopic(Registration, string, string) (wswhiteboard.UserCloseResult, bool, error) {
	return wswhiteboard.UserCloseResult{}, true, errors.New("forced write failure")
}

func TestBoardCloseWriteFailure(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="t"><wb:log>text</wb:log></wb:topic>`)
	d, _, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{"sessone": b})
	host := &closeNoticeProbe{}
	// This local handler isolates a storage failure without mutating a live
	// daemon's source or runner while its background readers are running.
	handler := &Daemon{index: d.index, source: closeErrorSource{&holdBoardSource{}}, agents: host, log: io.Discard}
	req := httptest.NewRequest(http.MethodPost, "http://local/s/sessone/board/close", strings.NewReader(`{"topic":"t","incarnation":""}`))
	req.Header.Set("Origin", "http://local")
	w := httptest.NewRecorder()
	handler.handleBoardClose(w, req, "sessone")
	if w.Code != http.StatusInternalServerError || len(host.notices) != 0 || host.wakes != 0 {
		t.Fatalf("failed close = %d %v", w.Code, host)
	}
}
