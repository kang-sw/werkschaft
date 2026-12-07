package wsdashboard

import (
	"encoding/json"
	"html/template"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestLazyBoardDigestWindowAndWireParity(t *testing.T) {
	page := windowBoardPage(t, windowBoardState(t, 24, 3, 14, 20), "boardsession")
	for _, theme := range []string{"", "light", "dark"} {
		units := NewBoardUnits(page.BoardUnits.regions)
		view := SessionView{ReplyID: "boardsession", HasBoard: true, BoardUnits: units, Theme: theme}
		regions, board, err := renderSessionRegionsWithBoard(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := regions[regionBoard]
		raw := string(wswhiteboard.ThemeFrames(page.Board.Board, theme))
		old := splitBoardTopics(raw)
		if old == nil || r.HTML != "" || r.lazy == nil || r.Hash != newRegion(raw).Hash || units.SerializationCount() != 0 {
			t.Fatal("live region is not lazy or digest differs")
		}
		if old.shell != board.shell || strings.Join(old.order, "\n") != strings.Join(board.order, "\n") {
			t.Fatal("shell/order mismatch")
		}
		for _, key := range old.order {
			if board.topics[key] != old.topics[key] {
				t.Fatalf("topic/data-th mismatch: %s", key)
			}
		}
		for _, anchor := range []string{"", "topic-012", "topic-023", "missing"} {
			start := boardWindowStart(board, anchor, frameBoardSpan)
			want, ok := windowBoard(raw, old, start, frameBoardSpan)
			if !ok {
				t.Fatal("oracle did not window")
			}
			win := frameWindowRegions(regions, nil, board, anchor)
			if win[regionBoard].Hash != r.Hash || string(win[regionBoard].HTML) != want {
				t.Fatal("window differs from aggregate oracle")
			}
			if _, err := renderSessionPageData(sessionPageData{SessionView: view, Frame: true, regions: win}); err != nil {
				t.Fatal(err)
			}
		}
		if units.SerializationCount() != 0 {
			t.Fatal("framed page serialized aggregate")
		}
		// A modern stream with a held baseline takes the delta path before
		// constructing any default full-region event.
		sink := &railRowsSink{}
		state := &boardTopicState{previous: old}
		d := &Daemon{stats: &streamStats{}}
		if sent, ok := d.sendRegions(sink, regionSet{regionBoard: r}, map[string]string{}, state, board, nil); !sent || !ok {
			t.Fatal("delta send failed")
		}
		wantDelta, _ := json.Marshal(boardTopicsEvent{Hash: r.Hash, Order: old.order, Topics: []boardTopic{}})
		if len(sink.events) != 1 || sink.events[0].name != "board-topics" || sink.events[0].data != string(wantDelta) || units.SerializationCount() != 0 {
			t.Fatal("delta bytes differ or serialize aggregate")
		}
		// Legacy wire demand is byte-identical and memoized under races.
		legacy := &railRowsSink{}
		if sent, ok := d.sendRegions(legacy, regionSet{regionBoard: r}, map[string]string{}, nil, board, nil); !sent || !ok {
			t.Fatal("legacy send failed")
		}
		wantLegacy, _ := json.Marshal(regionEvent{Name: regionBoard, Hash: newRegion(raw).Hash, HTML: raw})
		if len(legacy.events) != 1 || legacy.events[0].data != string(wantLegacy) {
			t.Fatal("legacy region event bytes differ")
		}
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if units.HTML(theme) != template.HTML(raw) {
					t.Error("memoized HTML differs")
				}
			}()
		}
		wg.Wait()
		if units.SerializationCount() != 1 {
			t.Fatal("aggregate was serialized more than once")
		}
		// A shell change still selects the existing full-region fallback.
		fallback := &boardTopicState{previous: &boardTopics{shell: "old shell"}}
		name, data := fallback.event(r, board)
		body, _ := json.Marshal(data)
		if name != "region" || string(body) != string(wantLegacy) {
			t.Fatal("shell-change fallback changed bytes")
		}
	}
}

func TestLazyBoardChangedTopicDeltaParity(t *testing.T) {
	first, next := topicUnitPage(t, 9, false), topicUnitPage(t, 9, true)
	for _, theme := range []string{"", "light", "dark"} {
		before := first.BoardUnits.rendered(theme)
		after := next.BoardUnits.rendered(theme)
		oldBefore := splitBoardTopics(string(wswhiteboard.ThemeFrames(first.Board.Board, theme)))
		oldAfter := splitBoardTopics(string(wswhiteboard.ThemeFrames(next.Board.Board, theme)))
		s := &boardTopicState{previous: before.topics}
		old := &boardTopicState{previous: oldBefore}
		name, data := s.event(after.region, after.topics)
		oldName, oldData := old.event(newRegion(string(wswhiteboard.ThemeFrames(next.Board.Board, theme))), oldAfter)
		a, _ := json.Marshal(data)
		b, _ := json.Marshal(oldData)
		if name != oldName || name != "board-topics" || string(a) != string(b) {
			t.Fatal("changed-topic delta differs")
		}
		if next.BoardUnits.SerializationCount() != 0 {
			t.Fatal("topic delta serialized aggregate")
		}
	}
}

// Compare allocation bytes, not elapsed time: a fixed-size window and delta
// must avoid the large themed aggregate/hash copies even with cached topics.
func TestLazyBoardAllocationBound(t *testing.T) {
	page := windowBoardPage(t, windowBoardState(t, 36), "boardsession")
	measure := func(legacy bool) testing.BenchmarkResult {
		return testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				units := NewBoardUnits(page.BoardUnits.regions)
				r := units.rendered("light")
				if legacy {
					raw := string(wswhiteboard.ThemeFrames(page.Board.Board, "light"))
					full := newRegion(raw)
					_, _ = windowBoard(string(full.HTML), r.topics, 0, frameBoardSpan)
				} else {
					_ = frameWindowRegions(regionSet{regionBoard: r.region}, nil, r.topics, "")
					_, _ = (&boardTopicState{previous: r.topics}).event(r.region, r.topics)
					if units.SerializationCount() != 0 {
						b.Fatal("live aggregate serialization")
					}
				}
			}
		})
	}
	live, old := measure(false), measure(true)
	t.Logf("live %d B/op, legacy %d B/op", live.AllocedBytesPerOp(), old.AllocedBytesPerOp())
	if live.AllocedBytesPerOp()*4 >= old.AllocedBytesPerOp()*3 {
		t.Fatal("live allocation is not at least 25% below legacy")
	}
}

func TestLazyBoardSmallFrameAvoidsCanonicalSerialization(t *testing.T) {
	page := topicUnitPage(t, 2, false)
	r := page.BoardUnits.rendered("")
	win := frameWindowRegions(regionSet{regionBoard: r.region}, nil, r.topics, "")
	if win[regionBoard].content() != wswhiteboard.ThemeFrames(page.Board.Board, "") || page.BoardUnits.SerializationCount() != 0 {
		t.Fatal("small frame must assemble response pieces without serializing canonical board")
	}
}
