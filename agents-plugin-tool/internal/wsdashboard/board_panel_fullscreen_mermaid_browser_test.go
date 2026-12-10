//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/websocket"
)

func TestBoardPanelFullscreenMermaidBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium panel fullscreen regression")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}

	panelMarkdown := `<ws:view>
<v:article title="Panel Fullscreen Article">
<v:beat num="01" title="Diagram Beat">
<v:lead>Lead text before the Mermaid diagram.</v:lead>

<v:mermaid height="340" title="Flow Diagram">
flowchart LR
  A[Start] --> B[End]
<v:scene title="Overview" focus="A,B"/>
<v:node for="A" title="Start">Entry node</v:node>
<v:node for="B" title="End">Exit node</v:node>
</v:mermaid>

Surrounding beat prose after diagram.
</v:beat>
<v:beat num="02" title="Plain Mermaid Beat">
<v:lead>Second beat contains a plain Mermaid block without node slots.</v:lead>

<v:mermaid height="340" title="Plain Diagram">
flowchart LR
  P[Plan] --> V[Verify]
</v:mermaid>

Trailing beat text stays visible.
</v:beat>
</v:article>
</ws:view>`
	updatedPanelMarkdown := strings.Replace(panelMarkdown, "A[Start] --> B[End]", "A[Updated] --> B[End]", 1)
	updatedPanelMarkdown = strings.Replace(updatedPanelMarkdown, "Surrounding beat prose after diagram.", "Surrounding beat prose after diagram.\n\nUpdated panel marker stays live.", 1)
	popupPanelMarkdown := strings.Replace(updatedPanelMarkdown, "Updated panel marker stays live.", "Updated panel marker stays live.\n\nUpdated panel marker stays live again.", 1)
	deferredPanelMarkdown := strings.Replace(updatedPanelMarkdown, "Updated panel marker stays live.", "Deferred panel marker stays pending.", 1)
	topicCardPanelMarkdown := strings.Replace(updatedPanelMarkdown, "Updated panel marker stays live.", "Topic card update remains pending.", 1)
	diagramPanelMarkdown := strings.Replace(popupPanelMarkdown, `for="A" title="Start"`, `for="A" title="RefreshedDiagram"`, 1)
	panelUpdates := []string{updatedPanelMarkdown, popupPanelMarkdown, diagramPanelMarkdown, deferredPanelMarkdown, topicCardPanelMarkdown}

	st := &wswhiteboard.State{
		Seq: 1,
		Topics: []wswhiteboard.TopicDoc{
			{
				Name:    "fullscreen-repro",
				Body:    "<p>Topic body summary.</p>",
				Changed: 1,
				Entries: []wswhiteboard.Entry{
					{
						ID:      "e1",
						Kind:    wswhiteboard.EntryPanel,
						PanelID: "p1",
						Recap:   "Article with Mermaid",
						Text:    panelMarkdown,
					},
				},
			},
		},
	}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Review board."}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "Ready."}),
	}

	mermaidName, mermaidData := wswhiteboard.MermaidAsset()
	katexName, katexData := wswhiteboard.KaTeXAsset()
	var mu sync.Mutex
	var conn *websocket.Conn
	var topics boardTopicState
	updateIndex := 0
	renderBoard := func() (renderedRegion, error) {
		wbView := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "wbfull"})
		wbView.Lang = "en"
		wbReg, err := wswhiteboard.RenderRegions(wbView)
		if err != nil {
			return renderedRegion{}, err
		}
		hView := historyView(ring, "", PageContent{}, sessionLookup{})
		v := SessionView{
			ReplyID:          "wbfull",
			Label:            "board-panel-fullscreen",
			Adapter:          true,
			Live:             true,
			HasBoard:         true,
			BoardIncarnation: "2026-12-02T00:00:00Z",
			Seq:              st.Seq,
			Board:            wbReg.Board,
			Panels:           wbReg.Panels,
			Conversation:     hView.Conversation,
			Lang:             "en",
			Theme:            "dark",
		}
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			return renderedRegion{}, err
		}
		return regions[regionBoard], nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/s/wbfull", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		wbView := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "wbfull"})
		wbView.Lang = "en"
		wbReg, err := wswhiteboard.RenderRegions(wbView)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		hView := historyView(ring, "", PageContent{}, sessionLookup{})
		v := SessionView{
			ReplyID:          "wbfull",
			Label:            "board-panel-fullscreen",
			Adapter:          true,
			Live:             true,
			HasBoard:         true,
			BoardIncarnation: "2026-12-02T00:00:00Z",
			Seq:              st.Seq,
			Board:            wbReg.Board,
			Panels:           wbReg.Panels,
			Conversation:     hView.Conversation,
			Lang:             "en",
			Theme:            "dark",
		}
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		page, err := renderSessionPage(v, regions, true, "xterm.js")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	mux.Handle("/s/wbfull/events", websocket.Handler(func(c *websocket.Conn) {
		mu.Lock()
		conn = c
		region, err := renderBoard()
		if err == nil {
			next := splitBoardTopics(string(region.HTML))
			name, data := topics.event(region, next)
			err = websocket.JSON.Send(c, map[string]any{"event": name, "data": data})
			topics.previous = next
		}
		mu.Unlock()
		if err != nil {
			return
		}
		var msg string
		for websocket.Message.Receive(c, &msg) == nil {
		}
	}))
	mux.HandleFunc("/s/wbfull/update", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodPost || conn == nil {
			http.Error(w, "live stream is not connected", http.StatusBadRequest)
			return
		}
		st.Seq++
		st.Topics[0].Changed = st.Seq
		switch r.URL.Query().Get("action") {
		case "unrelated":
			st.Topics = append(st.Topics, wswhiteboard.TopicDoc{Name: "unrelated", Body: "Other topic", Changed: st.Seq})
		case "sibling":
			st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", st.Seq), Kind: wswhiteboard.EntryPanel, PanelID: "p2", Text: "Sibling update"})
		case "remove":
			var retained []wswhiteboard.Entry
			for _, entry := range st.Topics[0].Entries {
				if entry.PanelID != "p1" {
					retained = append(retained, entry)
				}
			}
			st.Topics[0].Entries = retained
		default:
			// Reposts append versions, as wb:panel does; never mutate the old entry.
			st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{
				ID: fmt.Sprintf("e%d", st.Seq), Kind: wswhiteboard.EntryPanel,
				PanelID: "p1", Recap: "Article with Mermaid", Text: panelUpdates[updateIndex],
			})
			updateIndex++
		}
		region, err := renderBoard()
		if err == nil {
			next := splitBoardTopics(string(region.HTML))
			name, data := topics.event(region, next)
			err = websocket.JSON.Send(conn, map[string]any{"event": name, "data": data})
			topics.previous = next
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/s/wbfull/terminals", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"terminals":[],"folders":{"worktree":"/work","root":"/repo"}}`)
	})
	serveAsset := func(w http.ResponseWriter, r *http.Request) {
		base := path.Base(r.URL.Path)
		if name, data := textFileAsset(); name != "" && base == name {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if name, data := boardAuditAsset(); name != "" && base == name {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if name, data := boardJSONAsset(); name != "" && base == name {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if strings.HasSuffix(base, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			fmt.Fprint(w, "export {};")
			return
		}
		if a, err := loadDashboardAssets(); err == nil {
			if file, ok := a.files[base]; ok {
				w.Header().Set("Content-Type", file.ctype)
				_, _ = w.Write([]byte(file.body))
				return
			}
		}
		if base == mermaidName {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(mermaidData)
			return
		}
		if base == katexName {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(katexData)
			return
		}
		if data, ct, ok := wswhiteboard.FrameAsset(base); ok {
			w.Header().Set("Content-Type", ct)
			_, _ = w.Write(data)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}
	mux.HandleFunc("/s/wbfull/", serveAsset)
	mux.HandleFunc("/", serveAsset)

	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-panel-fullscreen-mermaid.browser.cjs", server.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("board panel fullscreen browser: %v\n%s", err, out)
	}
}
