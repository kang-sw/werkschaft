//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/websocket"
)

// Full production dashboard and topic-delta stream with an isolated store.
// Close requests cross HTTP and publish authoritative rendered snapshots.
func TestBoardTopicCloseAdmissionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for isolated Chromium acceptance")
	}
	artifacts := os.Getenv("WS_BOARD_CLOSE_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	artifacts, err := filepath.Abs(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conn *websocket.Conn
	var st *wswhiteboard.State
	var topics boardTopicState
	count, failClose := 2, false
	apply := func(command string) error {
		_, problems := wswhiteboard.Apply(st, command, wswhiteboard.Env{Now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)})
		if len(problems) != 0 {
			return fmt.Errorf("fixture Apply: %v", problems)
		}
		return nil
	}
	reset := func() error {
		st = &wswhiteboard.State{}
		topics = boardTopicState{}
		for i := count; i > 0; i-- {
			command := fmt.Sprintf(`<wb:topic name="T%02d"><wb:log>Stable reading context.</wb:log><wb:panel recap="Exposed reading panel"><p>Keep this panel exposed during closure.</p></wb:panel></wb:topic>`, i)
			if err := apply(command); err != nil {
				return err
			}
		}
		for i := range st.Topics {
			var number int
			fmt.Sscanf(st.Topics[i].Name, "T%d", &number)
			st.Topics[i].Changed = 1000 - number
		}
		return nil
	}
	if err := reset(); err != nil {
		t.Fatal(err)
	}
	render := func(adapter bool) (SessionView, regionSet, error) {
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "closeadmission"})
		view.Lang = "en"
		wb, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			return SessionView{}, nil, err
		}
		v := SessionView{ReplyID: "closeadmission", Adapter: adapter, Live: true, HasBoard: true, Seq: st.Seq, Board: wb.Board, Panels: wb.Panels, Lang: "en", BoardIncarnation: "close-generation"}
		r, err := renderSessionRegions(v, nil)
		return v, r, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/reset", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "POST" {
			http.Error(w, "POST required", 405)
			return
		}
		if conn != nil {
			conn.Close()
			conn = nil
		}
		count = 2
		if r.URL.Query().Get("sole") == "1" {
			count = 1
		}
		failClose = r.URL.Query().Get("fail") == "1"
		if err := reset(); err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	mux.HandleFunc("/s/closeadmission", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		v, regions, err := render(r.URL.Query().Get("document") != "1")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		page, err := renderSessionPage(v, regions, false, "")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	})
	mux.Handle("/s/closeadmission/events", websocket.Handler(func(c *websocket.Conn) {
		mu.Lock()
		conn = c
		if c.Request().URL.Query().Get("topics") != "1" {
			mu.Unlock()
			c.Close()
			return
		}
		_, regions, err := render(true)
		if err == nil {
			region := regions[regionBoard]
			next := splitBoardTopics(string(region.HTML))
			event, data := topics.event(region, next)
			err = websocket.JSON.Send(c, map[string]any{"event": event, "data": data})
			topics.previous = next
		}
		mu.Unlock()
		if err != nil {
			return
		}
		for {
			var incoming string
			if websocket.Message.Receive(c, &incoming) != nil {
				return
			}
		}
	}))
	update := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "POST" || conn == nil {
			http.Error(w, "no private stream", 400)
			return
		}
		name := r.URL.Query().Get("topic")
		userClose := r.URL.Path == "/s/closeadmission/board/close"
		if userClose {
			var body struct {
				Topic       string `json:"topic"`
				Incarnation string `json:"incarnation"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Topic != "T01" || body.Incarnation != "close-generation" {
				http.Error(w, "bad close identity", 400)
				return
			}
			if failClose {
				http.Error(w, "fixture close refusal", 500)
				return
			}
			name = body.Topic
		}
		var changed int
		for _, topic := range st.Topics {
			if topic.Name == name {
				changed = topic.Changed
			}
		}
		command := fmt.Sprintf(`<wb:topic name="%s"><wb:log>Pending review update %d.</wb:log></wb:topic>`, name, st.Seq)
		if userClose || r.URL.Query().Get("close") == "1" {
			command = fmt.Sprintf(`<wb:topic name="%s"><wb:close result="Reviewed"/></wb:topic>`, name)
		}
		if err := apply(command); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		for i := range st.Topics {
			if st.Topics[i].Name == name {
				st.Topics[i].Changed = changed
				if r.URL.Query().Get("rise") == "1" {
					st.Topics[i].Changed = 2000 + st.Seq
				}
			}
		}
		_, regions, err := render(true)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		region := regions[regionBoard]
		next := splitBoardTopics(string(region.HTML))
		event, data := topics.event(region, next)
		if err := websocket.JSON.Send(conn, map[string]any{"event": event, "data": data}); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		topics.previous = next
		json.NewEncoder(w).Encode(map[string]any{"hash": region.Hash, "event": event})
	}
	mux.HandleFunc("/update", update)
	mux.HandleFunc("/s/closeadmission/board/close", update)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if data, ct, ok := wswhiteboard.FrameAsset(path.Base(r.URL.Path)); ok {
			w.Header().Set("Content-Type", ct)
			w.Write(data)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		if conn != nil {
			conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/board-topic-close-admission.browser.cjs", server.URL, artifacts)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("board topic close admission browser: %v", err)
	}
}
