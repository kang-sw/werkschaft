//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/websocket"
)

func TestDeliveredMessagesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("headless browser and isolated delivered-message pages")
	}
	wstestutil.RequirePlaywright(t)
	on, off := true, false
	topic := `Review "quoted" <topic> & neighbors`
	request := func(state *bool) string {
		return (wsinbox.StagedAction{Kind: wsinbox.ActionTopicRubberStamp, Topic: topic, On: state}).RequestLine()
	}
	// Retained historical bytes and current producer output share the same
	// fixture; the server can also accept Phase 2's system-message ring rows.
	var ring []wslive.RingRecord
	for i, text := range []string{
		request(&on),
		request(&off),
		`[User requested rubber-stamp ON for whiteboard topic "plan"]`,
		`[User requested rubber-stamp OFF (return to manual approval) for whiteboard topic "plan"]`,
		"neighbor before\n" + request(&on) + "\nneighbor after",
		request(nil),
		(wsinbox.StagedAction{Kind: "future_action", Topic: "future"}).RequestLine(),
		"ordinary neighboring user message",
	} {
		ring = append(ring, ringRecord(i+1, wslive.RingEntry{Kind: wslive.RingUser,
			Origin: wslive.OriginWhiteboard,
			Text:   (wsinbox.Entry{Parts: []string{text}, SentAt: testNow.UnixMilli()}).Text(),
		}))
	}
	server := serveDeliveredMessagesBrowser(t, ring)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/delivered-messages.browser.cjs", server.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// serveDeliveredMessagesBrowser renders a supplied retained ring through the
// real projection, templates and styles. Each request builds a fresh view;
// mode=history omits the live snapshot. No daemon, inbox consumer or board
// mutation is needed for this display-only fixture.
func serveDeliveredMessagesBrowser(t *testing.T, ring []wslive.RingRecord) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	connections := map[*websocket.Conn]bool{}
	mux := http.NewServeMux()
	mux.Handle("/s/self/events", websocket.Handler(func(c *websocket.Conn) {
		mu.Lock()
		connections[c] = true
		mu.Unlock()
		defer func() {
			c.Close()
			mu.Lock()
			delete(connections, c)
			mu.Unlock()
		}()
		for {
			var message string
			if websocket.Message.Receive(c, &message) != nil {
				return
			}
		}
	}))
	mux.HandleFunc("/fixture/entries", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ring)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/s/self" {
			if data, ct, ok := wswhiteboard.FrameAsset(path.Base(r.URL.Path)); ok {
				w.Header().Set("Content-Type", ct)
				w.Write(data)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "{}")
			return
		}
		in := pageInputs{Session: liveSession("self", "/fixture", testNow), Ring: ring, Now: testNow}
		if r.URL.Query().Get("mode") != "history" {
			in.Snapshot = liveSnap(testNow, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})
		}
		view := buildSessionView(in)
		view.Lang, view.Conversation.Lang = r.URL.Query().Get("lang"), r.URL.Query().Get("lang")
		view.Theme = r.URL.Query().Get("theme")
		regions, err := renderSessionRegions(view, newEntryCache())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		page, err := renderSessionPageData(sessionPageData{SessionView: view, regions: regions})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	// Close WebSockets first: httptest.Server.Close does not own hijacked
	// connections, and their handlers must finish before the fixture exits.
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for c := range connections {
			c.Close()
		}
	})
	return server
}
