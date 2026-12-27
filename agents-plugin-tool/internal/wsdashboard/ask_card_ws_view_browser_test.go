//go:build browser

package wsdashboard

import (
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// askCardViewWhy is one ask's wb:why: prose, and a view with a fact, a folded
// detail and an action, which an ask card must keep inert.
func askCardViewWhy(id int, prose, value string) string {
	return fmt.Sprintf(`%s %d

<ws:view>
<v:kv><v:row k="Value">%s %d</v:row></v:kv>
<v:deep summary="More %d">

Folded detail %d
</v:deep>
<ws:act name="demo.item.focus" item="12">Inert action %d</ws:act>
</ws:view>`, prose, id, value, id, id, id, id)
}

// Ask-card views on the real page: the projection, the board stream and the
// frame runtime are the shipped ones; only the board state is scripted.
func TestAskCardWSViewBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Sessions = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
	})

	st := &wswhiteboard.State{}
	tick := 0
	apply := func(xml string) {
		tick++
		if _, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{Now: time.Date(2026, 12, 1, 0, tick, 0, 0, time.UTC)}); len(problems) > 0 {
			t.Errorf("apply: %v", problems)
		}
	}
	add := func(id int, class, title string) {
		options := ""
		if class == wswhiteboard.ClassPolicy {
			options = `<wb:option>One</wb:option><wb:option>Two</wb:option>`
		}
		apply(fmt.Sprintf(`<wb:topic name="alpha"><wb:add class=%q><wb:title>%s</wb:title>%s<wb:why>%s</wb:why></wb:add></wb:topic>`,
			class, title, options, askCardViewWhy(id, "Prose", "first")))
	}
	// Item 1 is asked and answered three times, so its question, both earlier
	// answers and its settlement hold the view inside closed details. Items
	// 2 to 5 stay open, one per ask class.
	add(1, wswhiteboard.ClassPolicy, "Settled ask")
	for _, value := range []string{"a", "b", "a"} {
		apply(fmt.Sprintf(`<wb:answer id="1" value=%q>pick %s</wb:answer>`, value, value))
	}
	open := []string{wswhiteboard.ClassPolicy, wswhiteboard.ClassTechnical, wswhiteboard.ClassAnnounced, wswhiteboard.ClassCheck}
	for i, class := range open {
		add(i+2, class, "Open "+class)
	}

	var mu sync.Mutex
	var held []int
	publish := func(op string) {
		mu.Lock()
		defer mu.Unlock()
		revise := func(prose, value string) {
			for i := range st.Items {
				if item := &st.Items[i]; item.Status == wswhiteboard.StatusOpen {
					item.Title = "Open " + item.Class + " " + op
					item.Rationale = askCardViewWhy(item.ID, prose, value)
					item.Changed = st.Seq + 1
				}
			}
		}
		switch op {
		case "reset":
		case "prose":
			revise("Reworded", "first")
		case "view":
			revise("Reworded", "second")
		case "hold":
			held = []int{3, 4, 5}
		case "unhold":
			held = nil
		default:
			t.Errorf("unknown op %q", op)
			return
		}
		st.Seq++
		// Entries of the current update stay on the page instead of moving to
		// the lazily fetched history.
		for i := range st.Topics {
			for j := range st.Topics[i].Entries {
				st.Topics[i].Entries[j].Seq = st.Seq
			}
		}
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: "boardsession", Location: time.UTC, LazyHistory: true, Held: held})
		view.Lang = "en"
		regions, projection, err := wswhiteboard.ProjectBoard(view, wswhiteboard.BoardJSONReuse{})
		if err != nil {
			t.Errorf("project: %v", err)
			return
		}
		regions.Board = template.HTML(projection.AssembleBoardHTML())
		f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions, BoardProjection: projection})
		f.d.index.Nudge("boardsession", f.project)
		f.d.index.Settle()
	}
	publish("reset")
	controls := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publish(r.URL.Query().Get("op"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer controls.Close()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/ask-card-ws-view.browser.cjs", f.base, controls.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("ask-card views: %v", err)
	}
}
