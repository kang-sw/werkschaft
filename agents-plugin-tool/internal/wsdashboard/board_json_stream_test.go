package wsdashboard

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Extend the existing page/transport harness; legacy readers see ordinary HTML.
type boardJSONPageFake struct {
	*pageFake
	fail atomic.Bool
}

func (p *boardJSONPageFake) ReadPage(reg Registration) (PageContent, bool, error) {
	page, ok, err := p.pageFake.ReadPage(reg)
	page.BoardProjection = nil
	return page, ok, err
}
func (p *boardJSONPageFake) ReadPageBoardJSON(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	if p.fail.Load() {
		return PageContent{}, false, errors.New("fixture JSON failure")
	}
	return p.pageFake.ReadPage(reg)
}

func boardJSONPage(t *testing.T, log string, seq int) PageContent {
	t.Helper()
	st := &wswhiteboard.State{Seq: seq, Topics: []wswhiteboard.TopicDoc{{Name: "A", Body: "Stable document", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: log, At: "2026-12-01T00:00:00Z"}}}}}
	regions, board, err := wswhiteboard.ProjectBoard(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{LazyHistory: true}), wswhiteboard.BoardJSONReuse{})
	if err != nil {
		t.Fatal(err)
	}
	regions.Board = template.HTML(board.AssembleBoardHTML())
	return PageContent{HasBoard: true, Seq: seq, Board: regions, BoardProjection: board}
}

func boardJSONStreamEvent(t *testing.T, events <-chan sseEvent, stop func(sseEvent) bool) []sseEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	var all []sseEvent
	for {
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatalf("stream closed: %+v", all)
			}
			all = append(all, e)
			if stop(e) {
				return all
			}
		case <-timer.C:
			t.Fatalf("waiting for board event: %+v", all)
		}
	}
}
func isJSONOrLegacyBoard(e sseEvent) bool {
	return e.name == wswhiteboard.BoardJSONSnapshotEvent || e.name == wswhiteboard.BoardJSONDeltaEvent || e.name == "board-topics" || e.name == "region" && strings.Contains(e.data, `"name":"board"`)
}
func initialBoardEvents(t *testing.T, events <-chan sseEvent) []sseEvent {
	t.Helper()
	// The resumed handshake is written after all initial regions: absence of a
	// snapshot before it is a protocol assertion, independent of scheduler speed.
	return boardJSONStreamEvent(t, events, func(e sseEvent) bool { return e.name == "resumed" })
}
func boardEvents(all []sseEvent) []sseEvent {
	var out []sseEvent
	for _, e := range all {
		if isJSONOrLegacyBoard(e) {
			out = append(out, e)
		}
	}
	return out
}

func TestBoardJSONStreams(t *testing.T) {
	for _, transport := range []string{"sse", "ws"} {
		t.Run(transport, func(t *testing.T) {
			var source *boardJSONPageFake
			f := startPageFixture(t, func(o *DaemonOptions) {
				source = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
				o.Sessions = source
			})
			set := func(log string, seq int) PageContent {
				p := boardJSONPage(t, log, seq)
				f.src.setPage("boardsession", p)
				if !f.d.index.Nudge("boardsession", f.project) {
					t.Fatal("nudge refused")
				}
				f.d.index.Settle()
				return p
			}
			first := set("one", 2)
			open := func(query string) <-chan sseEvent {
				t.Helper()
				path := "/s/boardsession/events?regions=board,panels&topics=1&rowresume=board&theme=dark" + query
				if transport == "ws" {
					return openWS(t, f.base, path, f.base, true).events
				}
				return openSSE(t, f.base+path)
			}
			// The old opt-in retains the legacy full-region/topic-delta contract.
			old := open("")
			if got := boardEvents(initialBoardEvents(t, old)); len(got) != 1 || got[0].name != "region" {
				t.Fatalf("legacy initial: %+v", got)
			}
			live := open("&board_json_v1=1")
			initial := initialBoardEvents(t, live)
			got := boardEvents(initial)
			if len(got) != 1 || got[0].name != wswhiteboard.BoardJSONSnapshotEvent {
				t.Fatalf("JSON initial: %+v", initial)
			}
			var snapshot wswhiteboard.BoardJsonSnapshot
			if err := json.Unmarshal([]byte(got[0].data), &snapshot); err != nil {
				t.Fatal(err)
			}
			rev := boardJSONWireRev(first.BoardProjection.Rev, "dark")
			if snapshot.Rev != rev {
				t.Fatalf("wire revision %s != %s", snapshot.Rev, rev)
			}
			if !slices.ContainsFunc(initial, func(e sseEvent) bool { return e.name == "region" && strings.Contains(e.data, `"name":"panels"`) }) {
				t.Fatal("JSON mode suppressed panels")
			}
			var resumedStreams []<-chan sseEvent
			for _, query := range []string{
				"&board_json_v1=1&h=board.current",
				"&board_json_v1=1&board_json_rev=wrong",
				"&board_json_v1=1&board_json_rev=" + url.QueryEscape(rev),
			} {
				events := open(query)
				all := initialBoardEvents(t, events)
				boards := boardEvents(all)
				var resumed struct {
					Regions []string `json:"regions"`
				}
				if err := json.Unmarshal([]byte(all[len(all)-1].data), &resumed); err != nil {
					t.Fatal(err)
				}
				match := strings.Contains(query, url.QueryEscape(rev))
				if match {
					if len(boards) != 0 || !slices.Contains(resumed.Regions, wswhiteboard.BoardJSONRegion) {
						t.Fatalf("matched reconnect: %+v", all)
					}
					resumedStreams = append(resumedStreams, events)
				} else if len(boards) != 1 || boards[0].name != wswhiteboard.BoardJSONSnapshotEvent || slices.Contains(resumed.Regions, wswhiteboard.BoardJSONRegion) {
					t.Fatalf("uncertain reconnect: %+v", all)
				}
			}
			second := set("two", 3)
			next := boardEvents(boardJSONStreamEvent(t, live, isJSONOrLegacyBoard))[0]
			var delta wswhiteboard.BoardJsonDelta
			if next.name != wswhiteboard.BoardJSONDeltaEvent {
				t.Fatalf("mutation: %+v", next)
			}
			if err := json.Unmarshal([]byte(next.data), &delta); err != nil {
				t.Fatal(err)
			}
			if delta.BaseRev != rev || delta.Rev != boardJSONWireRev(second.BoardProjection.Rev, "dark") || len(delta.TopicUpserts) != 1 {
				t.Fatalf("delta chain: %+v", delta)
			}
			for _, events := range resumedStreams {
				if e := boardEvents(boardJSONStreamEvent(t, events, isJSONOrLegacyBoard))[0]; e != next {
					t.Fatalf("resumed delta %+v != %+v", e, next)
				}
			}
			if e := boardEvents(boardJSONStreamEvent(t, old, isJSONOrLegacyBoard))[0]; e.name != "board-topics" {
				t.Fatalf("legacy mutation %+v", e)
			}
			// A JSON source read error explicitly downgrades this connection.
			source.fail.Store(true)
			set("three", 4)
			if e := boardEvents(boardJSONStreamEvent(t, live, isJSONOrLegacyBoard))[0]; e.name != "region" {
				t.Fatalf("JSON error fallback %+v", e)
			}
			source.fail.Store(false)
			set("four", 5)
			if e := boardEvents(boardJSONStreamEvent(t, live, isJSONOrLegacyBoard))[0]; e.name != "board-topics" && e.name != "region" {
				t.Fatalf("sticky fallback %+v", e)
			}
		})
	}
}

func TestBoardJSONUnsupportedSourceStreams(t *testing.T) {
	for _, transport := range []string{"sse", "ws"} {
		t.Run(transport, func(t *testing.T) {
			f := startPageFixture(t)
			path := "/s/boardsession/events?regions=board&topics=1&board_json_v1=1&rowresume=board"
			var events <-chan sseEvent
			if transport == "ws" {
				events = openWS(t, f.base, path, f.base, true).events
			} else {
				events = openSSE(t, f.base+path)
			}
			got := boardEvents(initialBoardEvents(t, events))
			if len(got) != 1 || got[0].name != "region" {
				t.Fatalf("unsupported source did not ignore query: %+v", got)
			}
		})
	}
}

type boardJSONFlushSink struct {
	railRowsSink
	failFlush bool
}

func (s *boardJSONFlushSink) flush() error {
	if s.failFlush {
		return errors.New("fixture flush failure")
	}
	return nil
}

func TestBoardJSONWriteCommitAndThemeIsolation(t *testing.T) {
	first := boardJSONPage(t, "one", 1).BoardProjection
	next := boardJSONPage(t, "two", 2).BoardProjection
	third := boardJSONPage(t, "three", 3).BoardProjection
	original := mapsCloneJSON(t, first.Snapshot())
	state := &boardJSONState{initial: true}
	sink := &boardJSONFlushSink{}
	resumed := []string{}
	if sent, ok := state.send(sink, first, "dark", &resumed); !sent || !ok || state.previous != first {
		t.Fatal("initial send failed")
	}
	for _, failure := range []string{"event", "flush"} {
		sink.fail = failure == "event"
		sink.failFlush = failure == "flush"
		if _, ok := state.send(sink, next, "dark", &resumed); ok || state.previous != first {
			t.Fatal("failed write advanced baseline")
		}
	}
	sink.fail, sink.failFlush = false, false
	if sent, ok := state.send(sink, third, "dark", &resumed); !sent || !ok {
		t.Fatal("retry failed")
	}
	var delta wswhiteboard.BoardJsonDelta
	last := sink.events[len(sink.events)-1]
	if err := json.Unmarshal([]byte(last.data), &delta); err != nil {
		t.Fatal(err)
	}
	if delta.BaseRev != boardJSONWireRev(first.Rev, "dark") || delta.Rev != boardJSONWireRev(third.Rev, "dark") {
		t.Fatalf("failed delta baseline: %+v", delta)
	}
	count := len(sink.events)
	if sent, ok := state.send(sink, third, "dark", &resumed); sent || !ok || len(sink.events) != count {
		t.Fatal("unchanged board sent an event")
	}
	if !reflect.DeepEqual(original, mapsCloneJSON(t, first.Snapshot())) {
		t.Fatal("theming mutated canonical projection")
	}
	light := &boardJSONState{initial: true, resumeRev: boardJSONWireRev(first.Rev, "dark")}
	if sent, ok := light.send(sink, first, "light", &resumed); !sent || !ok {
		t.Fatal("different theme reused retained dictionary")
	}
	if len(resumed) != 0 {
		t.Fatal("unmatched theme resumed")
	}
}
func mapsCloneJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
