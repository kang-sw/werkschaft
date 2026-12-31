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
	// fixture. Expected content comes from the producers, not the projection.
	var ring []wslive.RingRecord
	var expected []map[string]any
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
		expected = append(expected, nil)
	}
	appendRow := func(entry wslive.RingEntry, want map[string]any) {
		ring = append(ring, ringRecord(len(ring)+1, entry))
		expected = append(expected, want)
	}
	systems := deliveredSystemFixtures(t)
	for _, tc := range systems {
		for _, wrapped := range []bool{false, true} {
			text := tc.text
			if wrapped {
				text = deliveredUserEnvelope(text)
			}
			appendRow(wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: text}, map[string]any{"name": tc.name, "systems": []deliveredSystem{tc.want}, "users": []string{}})
		}
	}
	for _, tc := range deliveredAlertFixtures() {
		for _, wrapped := range []bool{false, true} {
			appendRow(deliveredAlertRing(tc, wrapped), map[string]any{"name": tc.name, "alert": map[string]any{"id": tc.id, "command": tc.command, "output": tc.output, "context": tc.context, "diagnostic": tc.diagnostic}})
		}
	}
	appendRow(wslive.RingEntry{Kind: wslive.RingUser, Text: deliveredUserEnvelope("before\n" + systems[2].text + "\nafter")}, map[string]any{"name": "mixed system and prose", "systems": []deliveredSystem{systems[2].want}, "users": []string{"before\nafter"}})
	// Cron spans deliberately lack a ws:user At; both must still project.
	appendRow(wslive.RingEntry{Kind: wslive.RingUser, Text: systems[0].text + "\n\n" + systems[0].text}, map[string]any{"name": "multiple verbatim cron", "systems": []deliveredSystem{systems[0].want, systems[0].want}, "users": []string{}})
	malformed := "before\n<ws:cron broken>\nkeep <literal> & all bytes\nafter"
	appendRow(wslive.RingEntry{Kind: wslive.RingUser, Text: deliveredUserEnvelope(malformed)}, map[string]any{"name": "malformed cron fallback", "systems": []deliveredSystem{}, "users": []string{malformed}})
	untrusted := deliveredAlertRing(deliveredAlertFixtures()[0], true)
	untrusted.Kind, untrusted.Cause, untrusted.Source = wslive.RingUser, "", ""
	appendRow(untrusted, map[string]any{"name": "untrusted call_user", "systems": []deliveredSystem{}, "users": []string{untrusted.Text}})
	mismatched := deliveredAlertRing(deliveredAlertFixtures()[0], true)
	mismatched.Source = "exec_other"
	appendRow(mismatched, map[string]any{"name": "mismatched call_user", "fallback": mismatched.Text})
	server := serveDeliveredMessagesBrowser(t, ring, expected)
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
func serveDeliveredMessagesBrowser(t *testing.T, ring []wslive.RingRecord, expected []map[string]any) *httptest.Server {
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
	mux.HandleFunc("/fixture/expected", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(expected)
	})
	// Mirror the Copy route's read-only contract over this isolated ring.
	mux.HandleFunc("/s/self/entry", func(w http.ResponseWriter, r *http.Request) {
		for _, record := range ring {
			if record.Name == r.URL.Query().Get("key") && record.Kind == wslive.RingUser {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(entryTextAnswer{Blocks: userBlockTexts(record.Text), Truncated: record.Truncated})
				return
			}
		}
		http.NotFound(w, r)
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
