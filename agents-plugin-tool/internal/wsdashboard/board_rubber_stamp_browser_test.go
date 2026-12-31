//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/websocket"
)

const stampRID = "stampbrowser"

// The browser drives a single session. Only the turn consumer is controlled:
// Send and Cancel use the on-disk inbox and acceptance replays its journal
// into the same SQLite board that supplies every rendered topic patch.
type stampBrowser struct {
	mu                    sync.Mutex
	board                 *wswhiteboard.BoardDB
	dir, inbox            string
	conn                  *websocket.Conn
	topics                boardTopicState
	theme, phase, claimed string
	failures              []wsinbox.StagedActionFailure
	transactions          int
	failCommit            bool
}

func TestBoardRubberStampBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("headless browser and isolated board")
	}
	wstestutil.RequirePlaywright(t)
	server := serveStampBrowser(t)
	// Extra topics can place the touch toolbar under the board dial.
	layoutServer := serveStampBrowser(t,
		`<wb:topic name="layout" label="Composer layout"><wb:log>Layout</wb:log></wb:topic>`,
		`<wb:topic name="overflow" label="Another long pending action that needs to scroll"><wb:log>Overflow</wb:log></wb:topic>`)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/board-rubber-stamp.browser.cjs", server.URL, layoutServer.URL).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// serveStampBrowser serves a fresh board holding one closed topic, the stamp
// topic and any extra commands; cleanup closes the stream, server and board.
func serveStampBrowser(t *testing.T, extra ...string) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	f := &stampBrowser{dir: filepath.Join(dir, "board"), inbox: wsinbox.Dir(dir), phase: "idle"}
	state := &wswhiteboard.State{LoadedAt: "2026-12-28T00:00:00.000Z"}
	for _, cmd := range append([]string{
		`<wb:topic name="done"><wb:log>완료</wb:log></wb:topic>`,
		`<wb:topic name="done"><wb:close result="완료"/></wb:topic>`,
		`<wb:topic name="topic-scenery" label="고정 패널 시너리 팝업 시 검정 화면 버그"><wb:log>검토 대기</wb:log></wb:topic>`,
	}, extra...) {
		if _, problems := wswhiteboard.Apply(state, cmd, wswhiteboard.Env{Now: time.Now()}); len(problems) != 0 {
			t.Fatal(problems)
		}
	}
	fault := errors.New("fixture commit refused")
	board, err := wswhiteboard.CreateBoardDB(f.dir, state, wswhiteboard.BoardDBOptions{
		Observe: func(stage string) {
			if stage == "transaction-begin" {
				f.transactions++
			}
		},
		Fault: func(stage string) error {
			if f.failCommit && stage == "transaction-before-commit" {
				return fault
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { board.Close() })
	f.board, f.transactions = board, 0
	mux := http.NewServeMux()
	mux.Handle("/s/"+stampRID+"/events", websocket.Handler(f.stream))
	mux.HandleFunc("/", f.serve)
	server := httptest.NewServer(mux)
	// Cleanups run last-first: the stream closes before the server waits on it.
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.conn != nil {
			f.conn.Close()
		}
	})
	return server
}

func (f *stampBrowser) render(mode string) (sessionPageData, error) {
	st := f.board.State()
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{ReplyID: stampRID, Layout: wswhiteboard.LayoutFull, RubberStamps: f.board.RubberStampTopics()})
	view.Lang = "ko"
	wb, err := wswhiteboard.RenderRegions(view)
	if err != nil {
		return sessionPageData{}, err
	}
	held, err := wsinbox.Held(f.inbox)
	if err != nil {
		return sessionPageData{}, err
	}
	v := SessionView{ReplyID: stampRID, Adapter: mode != "saved", SavedConversation: mode == "saved", Live: mode != "saved",
		HasBoard: true, Seq: st.Seq, Board: wb.Board, Panels: wb.Panels, Lang: "ko", Theme: f.theme, BoardIncarnation: st.LoadedAt,
		Conversation:         ConversationView{Lang: "ko", Phase: f.phase, Held: heldViewsWithSteer(held, "", stampRID, false)},
		StagedActionFailures: f.failures}
	if mode == "badges" || mode == "compact-badges" {
		v.Hosted = true
		v.Band.Context = &ContextBar{Known: true, Percent: 25, Fill: 25, FillWidth: "25.0", Tokens: "250 / 1K", Denom: 1000, UsedTokens: 250}
	}
	regions, err := renderSessionRegions(v, nil)
	return sessionPageData{SessionView: v, regions: regions, Compact: mode == "compact" || mode == "compact-badges", HideComposer: mode == "compact"}, err
}

func (f *stampBrowser) stream(c *websocket.Conn) {
	f.mu.Lock()
	f.conn = c
	f.topics = boardTopicState{}
	_, err := f.publish()
	f.mu.Unlock()
	if err != nil {
		return
	}
	for {
		var message string
		if websocket.Message.Receive(c, &message) != nil {
			return
		}
	}
}

func (f *stampBrowser) publish() (map[string]any, error) {
	page, err := f.render("")
	if err != nil {
		return nil, err
	}
	if f.conn == nil {
		return nil, errors.New("no session stream")
	}
	board, live := page.regions[regionBoard], page.regions[regionConvLive]
	next := splitBoardTopics(string(board.content()))
	event, data := f.topics.event(board, next)
	if err := websocket.JSON.Send(f.conn, map[string]any{"event": event, "data": data}); err != nil {
		return nil, err
	}
	f.topics.previous = next
	payload := regionEvent{Name: regionConvLive, Hash: live.Hash, HTML: string(live.content())}
	if err := websocket.JSON.Send(f.conn, map[string]any{"event": "region", "data": payload}); err != nil {
		return nil, err
	}
	return map[string]any{"board": board.Hash, "live": live.Hash, "event": event}, nil
}

func (f *stampBrowser) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/s/"+stampRID {
		f.theme = r.URL.Query().Get("theme")
		p, err := f.render(r.URL.Query().Get("mode"))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		html, err := renderSessionPageData(p)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, html)
		return
	}
	if data, ct, ok := wswhiteboard.FrameAsset(path.Base(r.URL.Path)); ok {
		w.Header().Set("Content-Type", ct)
		w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		fmt.Fprint(w, "{}")
		return
	}
	result, err := f.post(r)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	json.NewEncoder(w).Encode(result)
}

func (f *stampBrowser) post(r *http.Request) (any, error) {
	switch r.URL.Path {
	case "/s/" + stampRID + "/message":
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		req, status, msg := decodeMessage(raw)
		if status != 0 || req.BoardIncarnation == nil {
			return nil, fmt.Errorf("invalid message: %s", msg)
		}
		unlock, ok := wswhiteboard.LockBoardIncarnation(f.dir, *req.BoardIncarnation)
		if !ok {
			return nil, errors.New("wrong board")
		}
		defer unlock()
		name, _, err := wsinbox.Send(f.inbox, req.entry(true), time.Now())
		return messageAck(wsinbox.Record{Name: name}.ID(), false, req), err
	case "/s/" + stampRID + "/cancel":
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		d := Daemon{log: io.Discard}
		status, answer := d.inboxWrite(f.inbox, stampRID, "cancel", raw, time.Now())
		if status != http.StatusOK {
			return nil, fmt.Errorf("cancel: %v", answer)
		}
		return answer, nil
	case "/fixture/state":
		held, err := wsinbox.Held(f.inbox)
		return map[string]any{"transactions": f.transactions, "on": len(f.board.RubberStampTopics()) != 0, "held": len(held), "pending": wsinbox.HasStagedActions(f.inbox)}, err
	case "/fixture/claim":
		records, err := wsinbox.Drain(f.inbox)
		if err != nil || len(records) != 1 || f.claimed != "" {
			return nil, fmt.Errorf("claim %d entries: %v", len(records), err)
		}
		f.claimed = records[0].ID()
		return f.claimed, wsinbox.PrepareStagedActions(f.inbox, records)
	case "/fixture/accept", "/fixture/fail":
		if f.claimed == "" {
			return nil, errors.New("no claimed entry")
		}
		if err := wsinbox.AcceptStagedActions(f.inbox, []string{f.claimed}); err != nil {
			return nil, err
		}
		f.claimed = ""
		f.failCommit = r.URL.Path == "/fixture/fail"
		defer func() { f.failCommit = false }()
		fallthrough
	case "/fixture/retry":
		var applyErr error
		failures, err := wsinbox.ReplayStagedActionsWithReceipts(f.inbox, func(d wsinbox.StagedDelivery) []wsinbox.StagedActionFailure {
			var rows []wsinbox.StagedActionFailure
			rows, applyErr = f.board.ApplyStagedActions(d)
			return rows
		}, f.board.HasStagedReceipt)
		if err != nil {
			return nil, err
		}
		if (applyErr != nil) != f.failCommit {
			return nil, fmt.Errorf("commit fault requested %v, got %v", f.failCommit, applyErr)
		}
		f.failures = append(f.failures, failures...)
	case "/fixture/rename":
		_, problems, applied, err := f.board.Apply(`<wb:topic name="layout" label="Renamed composer layout with a very long title for narrow screens"/>`, wswhiteboard.Env{Now: time.Now()}, nil)
		if err != nil || !applied || len(problems) != 0 {
			return nil, fmt.Errorf("rename layout: %v %v", problems, err)
		}
	case "/fixture/execjobs":
		if f.conn == nil {
			return nil, errors.New("no session stream")
		}
		return struct{}{}, websocket.JSON.Send(f.conn, map[string]any{"event": "execjobs", "data": map[string]int{"rev": 1}})
	case "/fixture/busy":
		f.phase = "thinking"
	case "/fixture/idle":
		f.phase = "idle"
	case "/fixture/history":
		// Replay diagnostics arrive on later refreshes beside older failures.
		for _, reason := range []string{"unconfirmed", "superseded"} {
			f.failures = append(f.failures, wsinbox.StagedActionFailure{EntryID: reason, Topic: "topic-scenery", On: true, Reason: reason})
		}
	case "/fixture/publish":
	default:
		return struct{}{}, nil
	}
	return f.publish()
}
