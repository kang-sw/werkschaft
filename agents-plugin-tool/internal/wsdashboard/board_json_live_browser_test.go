//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Real dashboard assets and the real SSE/WS handlers, with only source state and
// event corruption controlled by the browser fixture.
func TestBoardJSONLiveBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	for _, transport := range []string{"ws", "sse"} {
		t.Run(transport, func(t *testing.T) {
			var source *boardJSONPageFake
			f := startPageFixture(t, func(o *DaemonOptions) {
				source = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
				o.Sessions = source
			})
			st := &wswhiteboard.State{}
			var mu sync.Mutex
			counts := map[string]int{}
			tick := 0
			set := func(op string) {
				mu.Lock()
				defer mu.Unlock()
				tick++
				apply := func(xml string) {
					if _, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{Now: time.Date(2026, 12, 1, 0, tick, 0, 0, time.UTC)}); len(problems) > 0 {
						t.Errorf("apply: %v", problems)
					}
				}
				var view wswhiteboard.View
				if strings.HasPrefix(op, "ov-") {
					order := []string{"alpha", "beta", "gamma"}
					switch op {
					case "ov-base":
						st = &wswhiteboard.State{}
						// Separate batches put the first replies behind real lazy gaps.
						for _, name := range []string{"alpha", "beta"} {
							apply(fmt.Sprintf(`<wb:topic name="%s"><wb:reply>%s older reply</wb:reply></wb:topic>`, name, name))
							apply(fmt.Sprintf(`<wb:topic name="%s"><wb:reply>%s newer reply</wb:reply></wb:topic>`, name, name))
						}
						apply(`<wb:topic name="alpha" label="Alpha Base"><wb:reply>Alpha live reply</wb:reply><wb:add class="policy"><wb:title>Alpha choice base</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
						apply(`<wb:topic name="beta" label="Beta Base"><wb:reply>Beta live reply</wb:reply></wb:topic>`)
						apply(`<wb:topic name="gamma" label="Gamma Base"><wb:log>Gamma history one</wb:log><wb:log>Gamma history two</wb:log></wb:topic>`)
					case "ov-alpha-beta":
						apply(`<wb:topic name="alpha" label="Alpha Live"><wb:log>Alpha live delta</wb:log></wb:topic>`)
						apply(`<wb:topic name="beta" label="Beta Live"><wb:log>Beta live delta</wb:log></wb:topic>`)
					case "ov-alpha":
						apply(`<wb:topic name="alpha" label="Alpha Only"><wb:log>Alpha only delta</wb:log></wb:topic>`)
					case "ov-beta":
						apply(`<wb:topic name="beta" label="Beta Only"><wb:log>Beta only delta</wb:log></wb:topic>`)
					case "ov-permute":
						order = []string{"gamma", "alpha", "beta"}
					case "ov-shell":
						apply(`<wb:topic name="gamma"><wb:add class="technical"><wb:title>Gamma ack shell</wb:title></wb:add></wb:topic>`)
					case "ov-alpha-card":
						apply(`<wb:topic name="alpha"><wb:log>Alpha card revision</wb:log></wb:topic>`)
						if len(st.Items) == 0 {
							t.Errorf("ov-alpha-card: no item")
							break
						}
						st.Items[0].Title = fmt.Sprintf("Alpha choice %d", tick)
						st.Items[0].Options = []string{fmt.Sprintf("Canonical %d", tick), "B"}
						st.Items[0].Changed = st.Seq
					case "ov-history-beta":
						apply(`<wb:topic name="beta" label="Beta History"><wb:log>Beta history delta</wb:log></wb:topic>`)
					case "ov-history-alpha":
						apply(`<wb:topic name="alpha" label="Alpha History"><wb:log>Alpha history delta</wb:log></wb:topic>`)
					case "ov-add-delta":
						apply(`<wb:topic name="delta" label="Delta Added"><wb:log>Delta arrived</wb:log></wb:topic>`)
						order = []string{"gamma", "alpha", "beta", "delta"}
					default:
						t.Errorf("unknown overview op %q", op)
					}
					// A pure order change also needs a new event revision.
					if op == "ov-permute" {
						st.Seq++
					}
					db, err := wswhiteboard.CreateBoardDB(t.TempDir(), st, wswhiteboard.BoardDBOptions{})
					if err != nil {
						t.Errorf("overview history: %v", err)
						return
					}
					t.Cleanup(func() { db.Close() })
					f.src.mu.Lock()
					f.src.ranges = map[string]*wswhiteboard.BoardDB{"boardsession": db}
					f.src.mu.Unlock()
					view = wswhiteboard.BuildView(st, wswhiteboard.ViewInput{ReplyID: "boardsession", Location: time.UTC, LazyHistory: true, Observe: func(s string) { counts[s]++ }})
					view.Lang = "en"
					byName := map[string]wswhiteboard.TopicView{}
					for _, topic := range view.Topics {
						byName[topic.Name] = topic
					}
					ordered := make([]wswhiteboard.TopicView, 0, len(order))
					for _, name := range order {
						if topic, ok := byName[name]; ok {
							ordered = append(ordered, topic)
							delete(byName, name)
						}
					}
					for _, topic := range view.Topics {
						if _, ok := byName[topic.Name]; ok {
							ordered = append(ordered, topic)
							delete(byName, topic.Name)
						}
					}
					view.Topics = ordered
					for i := range view.Topics {
						if view.Topics[i].Name == "alpha" {
							view.Topics[i].Doc = "Stable mounted document"
							view.Topics[i].BodyUpdatedAt = "2026-12-01T00:00:00Z"
						}
					}
				} else {
					xml := fmt.Sprintf(`<wb:topic name="alpha"><wb:log>mutation %d</wb:log></wb:topic>`, tick)
					if op == "reset" {
						st = &wswhiteboard.State{}
						xml = `<wb:topic name="alpha" label="Alpha"><wb:add class="policy"><wb:title>Live choice</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add><wb:log>initial</wb:log></wb:topic>`
					}
					switch op {
					case "extras":
						for i := 1; i <= 3; i++ {
							apply(fmt.Sprintf(`<wb:topic name="untouched-%d"><wb:log>Static %d</wb:log></wb:topic>`, i, i))
						}
					case "panel", "transfer":
						xml = fmt.Sprintf(`<wb:topic name="alpha"><wb:panel name="report" recap="%s">Report revision %d</wb:panel></wb:topic>`, op, tick)
					}
					apply(xml)
					if revision, ok := strings.CutPrefix(op, "revise-"); ok {
						st.Items[0].Title = "Revised choice " + revision
						if revision == "X" {
							// Keep the second option stable while the first option's
							// canonical text changes under a focused pressed control.
							st.Items[0].Options = []string{"Canonical X", "B"}
						}
					}
					if op == "legacy" {
						st.Items[0].Options = []string{"Legacy X", "B"}
					}
					if op == "settle" {
						st.Items[0].Status = wswhiteboard.StatusAnswered
						st.Items[0].Answer = "a"
						st.Items[0].Settled = 1
						st.SettleSeq = 1
					}
					if op == "delete" {
						st.Items = nil
					}
					// Keep alpha's log batch together in the editor cases.
					for i := range st.Topics {
						if st.Topics[i].Name != "alpha" {
							continue
						}
						for j := range st.Topics[i].Entries {
							st.Topics[i].Entries[j].Seq = st.Seq
						}
					}
					view = wswhiteboard.BuildView(st, wswhiteboard.ViewInput{ReplyID: "boardsession", Location: time.UTC, LazyHistory: true, Observe: func(s string) { counts[s]++ }})
					view.Lang = "en"
					for i := range view.Topics {
						if view.Topics[i].Name == "alpha" {
							view.Topics[0], view.Topics[i] = view.Topics[i], view.Topics[0]
							break
						}
					}
					view.Topics[0].Doc = "Stable mounted document"
					// A log update does not mutate the independently authored document.
					view.Topics[0].BodyUpdatedAt = "2026-12-01T00:00:00Z"
					if op != "reset" {
						view.Topics[0].Label = fmt.Sprintf("Alpha %d", tick)
						view.Topics[0].State = &wswhiteboard.TopicState{Value: wswhiteboard.StateResearching, Owner: "worker", ETAMinutes: int64(tick)}
						view.Topics[0].RelatedTopics = []wswhiteboard.TopicRelation{{Topic: "beta", Label: fmt.Sprintf("Beta %d", tick), Role: "dependency"}}
					}
				}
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
			set("reset")
			legacy := startPageFixture(t)
			initial, _, _ := f.src.ReadPage(Registration{ReplyID: "boardsession"})
			initial.BoardProjection = nil
			legacy.src.setPage("boardsession", initial)
			legacy.d.index.Nudge("boardsession", legacy.project)
			legacy.d.index.Settle()
			controls := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("op") {
				case "probe":
					mu.Lock()
					defer mu.Unlock()
					_ = json.NewEncoder(w).Encode(counts)
				case "legacy":
					// Reuse the existing legacy update path with a changed choice;
					// the browser must not turn the pressed control into a hold.
					set("legacy")
					page, _, _ := f.src.ReadPage(Registration{ReplyID: "boardsession"})
					page.BoardProjection = nil
					legacy.src.setPage("boardsession", page)
					legacy.d.index.Nudge("boardsession", legacy.project)
					legacy.d.index.Settle()
					w.WriteHeader(204)
				case "fail":
					source.fail.Store(true)
					set("append")
					w.WriteHeader(204)
				default:
					source.fail.Store(false)
					set(r.URL.Query().Get("op"))
					w.WriteHeader(204)
				}
			}))
			defer controls.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, node, "testdata/board-json-live.browser.cjs", f.base, controls.URL, transport, legacy.base)
			out, err := cmd.CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("live board JSON %s: %v", transport, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if counts["render/topic-html"] != 0 {
				t.Fatalf("topic HTML rendered: %v", counts)
			}
		})
	}
}
