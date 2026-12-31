package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRegionSplitsProductionDemand(t *testing.T) {
	for _, producer := range []string{"stream", "switch"} {
		t.Run(producer, func(t *testing.T) {
			now := time.Now()
			f := startPageFixtureAt(t, now)
			page := f.src.page("livesession")
			page.Board = topicStreamBoard("a1", "", false)
			f.src.setPage("livesession", page)
			f.d.index.Nudge("livesession", f.project)
			f.d.index.Settle()
			appendUsers(t, f, "livesession", 0, 20)
			pages := f.d.pagesIn("en")
			if producer == "switch" {
				pages = f.d.fragmentReader("livesession", "en", false)
			}
			pages.now = func() time.Time { return now }
			var badges tierBadgeCache
			badges.close()
			pages.badges = &badges
			src := f.d.sessionPageSourceForReader(wsdevassets.Embedded(), nil, "livesession", "", pages)
			if producer == "switch" {
				src = f.d.switchReadSourceForReader(context.Background(), wsdevassets.Embedded(), nil, "livesession", "", nil, pages)
			}
			src.onDemand = true
			p := f.d.cache.acquire(src.key)
			defer f.d.cache.release(src.key, p)
			read := func() pageRender {
				if producer == "switch" {
					return f.d.cache.renderFresh(p, src)
				}
				pr, _ := f.d.cache.get(p, src, false)
				return pr
			}
			first := read() // No stream subscriber has existed yet.
			if !first.ok || first.err != nil || first.assetErr != nil || first.splits == nil {
				t.Fatalf("publication: ok=%v err=%v assets=%v", first.ok, first.err, first.assetErr)
			}
			cells := map[string]*regionSplit[keyedRows]{regionTree: first.splits.tree, regionEntries: first.splits.entries, regionPanels: first.splits.panels}
			for name, cell := range cells {
				if cell == nil || cell.computations.Load() != 0 {
					t.Fatalf("%s was missing or eager", name)
				}
				if _, done := cell.peek(); done {
					t.Fatalf("%s already computed", name)
				}
			}
			if first.splits.board == nil || first.splits.board.computations.Load() != 0 {
				t.Fatal("board was missing or eager")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := first.windowSplits(ctx, nil); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled window: %v", err)
			}
			if first.splits.entries.computations.Load() != 0 || first.splits.board.computations.Load() != 0 {
				t.Fatal("cancellation consumed a pending split")
			}
			window, err := first.windowSplits(context.Background(), nil)
			if err != nil || window.entries == nil || window.board == nil {
				t.Fatalf("first paint: %v", err)
			}
			if first.entries != nil || first.board != nil || cells[regionTree].computations.Load() != 0 || cells[regionPanels].computations.Load() != 0 {
				t.Fatal("window demand changed publication fields or split unrelated regions")
			}
			if !reflect.DeepEqual(window.entries, splitEntryRows(string(first.regions[regionEntries].HTML))) ||
				!reflect.DeepEqual(window.board, splitBoardTopics(string(first.regions[regionBoard].HTML))) {
				t.Fatal("first paint differs from canonical tokenizer")
			}
			paint := frameWindowRegions(first.regions, window.entries, window.board, "")
			if paint[regionEntries].HTML == first.regions[regionEntries].HTML || paint[regionEntries].Hash != first.regions[regionEntries].Hash {
				t.Fatal("first paint failed to window entries with the canonical hash")
			}
			// Concurrent consumers share the same result, including pending tree/panels.
			start, done := make(chan struct{}), make(chan struct{})
			results := make(chan error, 12)
			for i := 0; i < cap(results); i++ {
				go func() {
					<-start
					for name := range cells {
						got, err := first.keyedRows(context.Background(), name, nil)
						var want *keyedRows
						switch name {
						case regionEntries:
							want = splitEntryRows(string(first.regions[name].HTML))
						case regionTree:
							want = splitTreeRows(string(first.regions[name].HTML))
						case regionPanels:
							want = splitPanelRows(string(first.regions[name].HTML))
						}
						if err != nil || !reflect.DeepEqual(got, want) {
							results <- fmt.Errorf("%s mismatch: %v", name, err)
							return
						}
					}
					got, err := first.boardTopics(context.Background(), nil)
					if err == nil && got != window.board {
						err = errors.New("board result not shared")
					}
					results <- err
				}()
			}
			close(start)
			go func() {
				defer close(done)
				for i := 0; i < cap(results); i++ {
					if err := <-results; err != nil {
						t.Error(err)
					}
				}
			}()
			wstestutil.WaitSignal(t, "all split consumers completed", done)
			for name, cell := range cells {
				if _, computed := cell.peek(); !computed || cell.computations.Load() != 1 {
					t.Fatalf("%s did not compute exactly once", name)
				}
			}
			if first.splits.board.computations.Load() != 1 {
				t.Fatal("board did not compute exactly once")
			}
			for _, wake := range []string{liveDep("livesession"), "livesession"} {
				f.d.broker.wake(wake)
				next := read()
				if next.regions[regionEntries] != first.regions[regionEntries] {
					t.Fatalf("%s changed canonical entries HTML/hash", wake)
				}
				if next.splits == nil || next.splits.entries != first.splits.entries || next.splits.tree != first.splits.tree || next.splits.panels != first.splits.panels || next.splits.board != first.splits.board {
					t.Fatalf("%s discarded unchanged split cells", wake)
				}
				if rows, err := next.keyedRows(context.Background(), regionEntries, nil); err != nil || rows != window.entries || next.splits.entries.computations.Load() != 1 {
					t.Fatal("unchanged full/live publication repeated entry splitting")
				}
			}
			// A real later subscriber still receives the canonical, complete region.
			e := entryStreamEvent(t, openSSE(t, f.base+"/s/livesession/events?regions=entries&entryrows=1"))
			var full regionEvent
			if e.name != "region" || json.Unmarshal([]byte(e.data), &full) != nil || full.HTML != string(first.regions[regionEntries].HTML) || full.Hash != first.regions[regionEntries].Hash {
				t.Fatal("later subscriber lost the canonical entries")
			}
			request := httptest.NewRequest(http.MethodGet, "/s/livesession/board/topics?name=A", nil)
			response := httptest.NewRecorder()
			f.d.handleBoardTopics(response, request, "livesession")
			if response.Code != http.StatusOK {
				t.Fatalf("topics demand: %d %s", response.Code, response.Body)
			}
			entryRowsSetBodies(t, f, map[string]string{})
			next := read()
			if next.regions[regionEntries].Hash == first.regions[regionEntries].Hash || next.splits.entries == first.splits.entries {
				t.Fatal("entry dependency change retained the old split")
			}
			rows, err := next.keyedRows(context.Background(), regionEntries, nil)
			if err != nil || !reflect.DeepEqual(rows, splitEntryRows(string(next.regions[regionEntries].HTML))) || entryRowsRebuild(window.entries) != string(first.regions[regionEntries].HTML) {
				t.Fatal("invalidation changed held rows or lost tokenizer parity")
			}
		})
	}
}

func TestRegionSplitsNilAndIdentity(t *testing.T) {
	pr := (pageRender{regions: regionSet{regionEntries: newRegion("unknown entries"), regionBoard: newRegion(`<section class="topic" data-topic="a" data-th="h">`)}}).withSessionSplits(pageRender{})
	for i := 0; i < 2; i++ {
		if rows, err := pr.keyedRows(context.Background(), regionEntries, nil); rows != nil || err != nil {
			t.Fatalf("unknown entries: %v %v", rows, err)
		}
		if topics, err := pr.boardTopics(context.Background(), nil); topics != nil || err != nil {
			t.Fatalf("unknown board: %v %v", topics, err)
		}
	}
	if value, done := pr.splits.entries.peek(); !done || value != nil || pr.splits.entries.computations.Load() != 1 {
		t.Fatal("computed nil was treated as pending")
	}
	if value, done := pr.splits.board.peek(); !done || value != nil || pr.splits.board.computations.Load() != 1 {
		t.Fatal("computed nil board was treated as pending")
	}
	for _, r := range []renderedRegion{
		{HTML: pr.regions[regionEntries].HTML, Hash: "different"},
		{HTML: "different bytes", Hash: pr.regions[regionEntries].Hash},
	} {
		next := (pageRender{regions: regionSet{regionEntries: r}}).withSessionSplits(pr)
		if next.splits.entries == pr.splits.entries {
			t.Fatal("reuse requires both exact HTML and hash")
		}
	}
}

func TestRegionSplitsCancellationDuringDemand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() { // Release before joining even if an assertion fails.
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "canceled split consumer joined", done)
	}()
	raw := `<div class="centries"><div data-entry="a">A</div></div>`
	pr := (pageRender{regions: regionSet{regionEntries: newRegion(raw)}}).withEntrySplit(func(raw string) *keyedRows {
		close(entered)
		<-release
		return splitEntryRows(raw)
	})
	var canceled error
	go func() {
		defer close(done)
		_, canceled = pr.keyedRows(ctx, regionEntries, nil)
	}()
	wstestutil.WaitSignal(t, "split build entered", entered)
	cancel()
	close(release)
	wstestutil.WaitSignal(t, "canceled demand returned", done)
	if !errors.Is(canceled, context.Canceled) {
		t.Fatalf("in-flight cancellation: %v", canceled)
	}
	rows, err := pr.keyedRows(context.Background(), regionEntries, nil)
	if err != nil || rows == nil || entryRowsRebuild(rows) != raw || pr.splits.entries.computations.Load() != 1 {
		t.Fatal("canceled request poisoned the next consumer")
	}
}
