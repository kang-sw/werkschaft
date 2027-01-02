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
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/websocket"
)

func TestBoardHoldPillBrowser(t *testing.T) { runBoardPillBrowser(t, "pill") }

func TestBoardInlineBadgeSync(t *testing.T) { runBoardPillBrowser(t, "badges") }

func TestBoardLatestFooterBrowser(t *testing.T) { runBoardPillBrowser(t, "latest") }

func TestBoardLiveOrderBrowser(t *testing.T) { runBoardPillBrowser(t, "order") }

func TestBoardLiveEditorsBrowser(t *testing.T) { runBoardPillBrowser(t, "editors") }

func TestBoardLiveDepartureBrowser(t *testing.T) { runBoardPillBrowser(t, "departure") }

func TestBoardLiveStableOrderBrowser(t *testing.T) { runBoardPillBrowser(t, "stable") }

func TestBoardLivePlacementBrowser(t *testing.T) { runBoardPillBrowser(t, "placement") }

// boardLiveOperations are the ordinary topic updates: each is accepted by the
// store and none may move its topic. %[1]s is the topic, %[2]d its first item.
var boardLiveOperations = map[string]string{
	"patch":      `<wb:patch id="%[2]d"><wb:title>Reworded choice</wb:title></wb:patch>`,
	"reply":      `<wb:topic name="%[1]s"><wb:reply>Live reply</wb:reply></wb:topic>`,
	"panel":      `<wb:topic name="%[1]s"><wb:panel recap="Live panel"><p>Live panel document.</p></wb:panel></wb:topic>`,
	"body":       `<wb:topic name="%[1]s"><wb:body>Live body</wb:body></wb:topic>`,
	"recap":      `<wb:topic name="%[1]s" recap="Live recap"/>`,
	"state":      `<wb:topic name="%[1]s"><wb:state value="waiting"/></wb:topic>`,
	"waiting_on": `<wb:topic name="%[1]s"><wb:state value="waiting" on="topic:T02"/></wb:topic>`,
	"relate":     `<wb:topic name="%[1]s"><wb:relate topic="related-topic" role="context"/><wb:relate agent="id:child"/></wb:topic>`,
}

// The pill matrix still exercises guarded HTML delivery. The other cases use
// real JSON snapshots and deltas over the same private WebSocket.
func runBoardPillBrowser(t *testing.T, scenario string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	artifacts := os.Getenv("WS_BOARD_HOLD_ARTIFACTS")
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
	var projection boardJSONState
	var removed map[string]bool
	var held []int
	var now time.Time
	keyed := scenario != "pill"
	module, data := boardJSONAsset()
	if keyed && len(data) == 0 {
		t.Fatal("board-json module missing")
	}
	apply := func(command string) error {
		_, problems := wswhiteboard.Apply(st, command, wswhiteboard.Env{Now: now, RelatableAgent: func(id string) bool { return id == "child" }})
		if len(problems) != 0 {
			return fmt.Errorf("fixture Apply: %v", problems)
		}
		return nil
	}
	// nudge sends the lead's notice through a real board store, which leaves
	// its receipt in the waiting topic.
	nudge := func() error {
		db, err := wswhiteboard.CreateBoardDB(filepath.Join(t.TempDir(), "board"), st, wswhiteboard.BoardDBOptions{})
		if err != nil {
			return err
		}
		defer db.Close()
		now = now.Add(2 * time.Hour)
		before, sent := st.EntrySeq, false
		if _, err := db.Notify("holdpill", now, func() bool { return true }, func(string) error { sent = true; return nil }, func() {}); err != nil {
			return err
		}
		next := db.State()
		if !sent || next == nil || next.EntrySeq <= before {
			return fmt.Errorf("the nudge left no receipt")
		}
		st = next
		return nil
	}
	reset := func(count int) error {
		st = &wswhiteboard.State{}
		now = time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
		topics = boardTopicState{}
		projection = boardJSONState{}
		removed = make(map[string]bool)
		held = nil
		for i := count; i > 0; i-- {
			command := fmt.Sprintf(`<wb:topic name="T%02d"><wb:log>Stable reading context for topic %02d.</wb:log><wb:log>Keep the visible review notes in place.</wb:log></wb:topic>`, i, i)
			if scenario == "latest" && i > 2 && i < count {
				// No other sticky footer at the column edge while T01 is docked.
				command = fmt.Sprintf(`<wb:topic name="T%02d"><wb:label>Reading context</wb:label></wb:topic>`, i)
			} else if i == 4 {
				command += `<wb:topic name="T04"><wb:panel recap="Reading panel"><p>Stable panel document.</p></wb:panel></wb:topic>`
			}
			if scenario == "latest" && i == 1 {
				// Keep the target below every scrollport, with T02's open
				// question below it to show the floating bottom capsule.
				for j := 1; j <= 24; j++ {
					command += fmt.Sprintf(`<wb:topic name="T01"><wb:reply>Reading note %d with enough detail to keep the discussion taller than the preview and the gallery pane.</wb:reply></wb:topic>`, j)
				}
			}
			// Reopening withdraws a topic's open questions, and their history rows
			// land above the reading line. The order case measures positions there.
			if i <= 2 && scenario != "order" {
				command += fmt.Sprintf(`<wb:topic name="T%02d"><wb:add class="policy"><wb:title>Review choice %d</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`, i, i)
			}
			if err := apply(command); err != nil {
				return err
			}
		}
		if scenario == "latest" {
			// Clear topic-creation system entries on T03..T20 so they carry no
			// LatestMessageEntry sticky footer while T01 is docked (no Body, so
			// later Apply calls never import a panel entry into them).
			for i := 3; i < count; i++ {
				name := fmt.Sprintf("T%02d", i)
				if idx := slices.IndexFunc(st.Topics, func(topic wswhiteboard.TopicDoc) bool { return topic.Name == name }); idx >= 0 {
					st.Topics[idx].Entries = nil
				}
			}
		}
		if scenario == "stable" {
			// Item-only topics stored before durable entries existed. (A stored
			// body would be imported as an entry by the next command.)
			for _, name := range []string{"T10", "T09"} {
				if err := apply(fmt.Sprintf(`<wb:topic name="%s"><wb:add class="technical"><wb:title>Legacy note</wb:title></wb:add></wb:topic>`, name)); err != nil {
					return err
				}
				st.Topics[slices.IndexFunc(st.Topics, func(topic wswhiteboard.TopicDoc) bool { return topic.Name == name })].Entries = nil
			}
		}
		if scenario == "badges" {
			for _, item := range st.Items {
				if item.Topic == "T01" {
					held = append(held, item.ID)
				}
			}
		}
		return nil
	}
	build := func() wswhiteboard.View {
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "holdpill", Held: held})
		view.Lang = "ko"
		// Model a topic leaving the served window without deleting its history.
		view.Topics = slices.DeleteFunc(view.Topics, func(v wswhiteboard.TopicView) bool { return removed[v.Name] })
		return view
	}
	render := func(adapter bool) (SessionView, regionSet, error) {
		view := build()
		wb, err := wswhiteboard.RenderRegions(view)
		if err != nil {
			return SessionView{}, nil, err
		}
		v := SessionView{ReplyID: "holdpill", Adapter: adapter, Live: true, HasBoard: true, Seq: st.Seq, Board: wb.Board, Panels: wb.Panels, Lang: "ko"}
		r, err := renderSessionRegions(v, nil)
		return v, r, err
	}
	publish := func() (string, error) {
		if keyed {
			_, next, err := wswhiteboard.ProjectBoard(build(), wswhiteboard.BoardJSONReuse{})
			if err != nil {
				return "", err
			}
			var resumed []string
			// An update no reader can see, such as a nudge receipt, sends nothing.
			if sent, ok := projection.send(&wsSink{ws: conn}, next, "", &resumed); !ok || !sent && projection.previous.Rev != next.Rev {
				return "", fmt.Errorf("board projection %s was not sent", next.Rev)
			}
			return next.Rev, nil
		}
		_, regions, err := render(true)
		if err != nil {
			return "", err
		}
		region := regions[regionBoard]
		next := splitBoardTopics(string(region.HTML))
		event, payload := topics.event(region, next)
		err = websocket.JSON.Send(conn, map[string]any{"event": event, "data": payload})
		topics.previous = next
		return region.Hash, err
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
		count := 25
		if scenario == "badges" || scenario == "latest" {
			count = 21
		} else if keyed || r.URL.Query().Has("document") {
			count = 10
		}
		if err := reset(count); err != nil {
			http.Error(w, err.Error(), 500)
		}
	})
	mux.HandleFunc("/s/holdpill", func(w http.ResponseWriter, r *http.Request) {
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
	mux.Handle("/s/holdpill/events", websocket.Handler(func(c *websocket.Conn) {
		mu.Lock()
		conn = c
		projection = boardJSONState{}
		_, err := publish()
		mu.Unlock()
		if err != nil {
			t.Errorf("initial board: %v", err)
			return
		}
		for {
			var incoming string
			if websocket.Message.Receive(c, &incoming) != nil {
				return
			}
		}
	}))
	mux.HandleFunc("/update", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "POST" || conn == nil {
			http.Error(w, "no private stream", 400)
			return
		}
		query := r.URL.Query()
		name := query.Get("topic")
		now = now.Add(time.Minute)
		if query.Has("rise") && slices.ContainsFunc(st.Topics, func(topic wswhiteboard.TopicDoc) bool { return topic.Name == name }) {
			// Reopen the topic through accepted commands; an unknown one is
			// created by its own operation below.
			for _, activity := range []string{`<wb:close/>`, `<wb:log>Reopened for review.</wb:log>`} {
				if err := apply(fmt.Sprintf(`<wb:topic name="%s">%s</wb:topic>`, name, activity)); err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
			}
		}
		switch op := query.Get("op"); op {
		case "disconnect":
			conn.Close()
			conn = nil
			return
		case "remove":
			removed[name] = true
		case "nudge":
			if err := nudge(); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		case "patch", "reply", "panel", "body", "recap", "state", "waiting_on", "relate":
			item := slices.IndexFunc(st.Items, func(item wswhiteboard.Item) bool { return item.Topic == name })
			id := 0
			if item >= 0 {
				id = st.Items[item].ID
			}
			if err := apply(fmt.Sprintf(boardLiveOperations[op], name, id)); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		case "ask":
			if err := apply(fmt.Sprintf(`<wb:topic name="%s"><wb:add class="policy"><wb:title>Inline choice %d</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`, name, st.Seq)); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		case "answer", "hold", "unhold":
			i := slices.IndexFunc(st.Items, func(item wswhiteboard.Item) bool {
				return item.Topic == name && item.Status == wswhiteboard.StatusOpen
			})
			if i < 0 {
				http.Error(w, "missing open ask", 400)
				return
			}
			id := st.Items[i].ID
			switch query.Get("op") {
			case "hold":
				held = append(held, id)
			case "unhold":
				held = slices.DeleteFunc(held, func(n int) bool { return n == id })
			case "answer":
				if err := apply(fmt.Sprintf(`<wb:answer id="%d" value="a">first choice</wb:answer>`, id)); err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
			}
		case "label":
			// Change a visible surface without changing the height of a topic.
			st.Seq++
			if st.Labels == nil {
				st.Labels = map[string]string{}
			}
			st.Labels[name] = fmt.Sprintf("%s live %d", name, st.Seq)
		default:
			command := fmt.Sprintf(`<wb:topic name="%s"><wb:log>Live review update %d.</wb:log></wb:topic>`, name, st.Seq)
			if query.Get("op") == "close" {
				command = fmt.Sprintf(`<wb:topic name="%s"><wb:close result="Reviewed"/></wb:topic>`, name)
			}
			if err := apply(command); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		}
		hash, err := publish()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		receipt := map[string]any{"hash": hash, "label": st.TopicLabel(name)}
		if keyed {
			receipt["order"] = projection.previous.Order
		}
		json.NewEncoder(w).Encode(receipt)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		base := path.Base(r.URL.Path)
		if keyed && base == module {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(data)
			return
		}
		if a, err := loadDashboardAssets(); err == nil {
			if file, ok := a.files[base]; ok {
				w.Header().Set("Content-Type", file.ctype)
				fmt.Fprint(w, file.body)
				return
			}
		}
		if data, ct, ok := wswhiteboard.FrameAsset(base); ok {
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
	cmd := exec.CommandContext(ctx, "node", "testdata/board-hold-pill.browser.cjs", server.URL, artifacts, scenario)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("board hold pill browser: %v", err)
	}
}
