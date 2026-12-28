package wsdashboard

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Four requests run at a time in all searches together, metadata included.
func TestSceneryPlacePoolParallel(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	first, second := m.open(), m.open()
	near, ground := placeTestMaps(0, 1), placeTestHeights(0, 7)
	holds := []*placeTestHold{m.net.hold(placeTestMetadata)}
	for _, tile := range append(ground, near...) {
		holds = append(holds, m.net.hold(placeTestKey(tile)))
	}
	m.must(placeTestLook(first, 1))
	m.must(placeTestLook(second, 1))
	one := m.start(context.Background(), placeTestBatch(first, 1, ground[0], ground[1], ground[2], near[0]))
	m.until("the first batch", func() bool { return m.active == 4 })
	two := m.start(context.Background(), placeTestBatch(second, 1, ground[3:]...))
	m.until("the second batch", func() bool { return len(m.queue) == 4 })
	if calls := m.net.total(); calls > 4 {
		t.Errorf("%d requests in 4 slots", calls)
	}
	for _, hold := range holds {
		close(hold.release)
	}
	m.wait("the first batch", nil, one)
	m.wait("the second batch", nil, two)
	m.quiet()
	if m.net.peak != 4 || m.net.total() != 9 {
		t.Errorf("%d requests, up to %d at a time", m.net.total(), m.net.peak)
	}
}

func TestSceneryPlacePoolBatches(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search, tiles := m.open(), placeTestHeights(0, 5)
	m.must(placeTestLook(search, 1))
	var running []<-chan placeTestResult
	var holds []*placeTestHold
	for _, tile := range tiles[:4] {
		hold := m.net.hold(placeTestKey(tile))
		running, holds = append(running, m.start(context.Background(), placeTestBatch(search, 1, tile))), append(holds, hold)
		wstestutil.WaitSignal(t, "a request", hold.arrived)
	}
	m.refuse("a fifth batch", errPlaceBatches, placeTestBatch(search, 1, tiles[4]))
	m.refuse("a sketch at work", errPlaceOrder, placeCommand{Op: "batch", Search: search, Generation: 1, SketchDone: true})
	for i, hold := range holds {
		close(hold.release)
		m.wait("a batch", nil, running[i])
	}
	m.must(placeTestBatch(search, 1, tiles[4]))
}

// Tiles that went to the disk come back from there, and hot ones without it.
func TestSceneryPlacePoolSpill(t *testing.T) {
	for name, change := range map[string]func(*placeLimits){
		"bytes":         func(l *placeLimits) { l.HotBytes = 350 },
		"entries":       func(l *placeLimits) { l.HotEntries = 3 },
		"nothing hot":   func(l *placeLimits) { l.HotBytes = 99 },
		"no hot places": func(l *placeLimits) { l.HotEntries = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			m := newPlaceTestSearches(t, change)
			search, tiles := m.open(), placeTestHeights(0, 8)
			for generation := range int64(4) {
				m.must(placeTestLook(search, generation+1))
				for _, from := range []int{0, 4} {
					for i, payload := range m.must(placeTestBatch(search, generation+1, tiles[from:][:4]...)).Batch {
						if tile := tiles[from+i]; !payload.Record.matches(payload.Bytes) || !bytes.Equal(payload.Bytes, placeTestBytes(tile, 100)) {
							t.Errorf("%v came back with other bytes", tile)
						}
					}
				}
				m.quiet()
			}
			if m.net.total() != len(tiles) {
				t.Errorf("%d requests for %d tiles", m.net.total(), len(tiles))
			}
			if files := m.files.files(t); len(files) > len(tiles) || len(files) < len(tiles)-3 {
				t.Errorf("%d staged files for %d tiles", len(files), len(tiles))
			}
			if hot := m.hot.Front(); hot != nil {
				for range cap(m.disk.slots) {
					m.disk.slots <- struct{}{} // no tile file can be read now
				}
				m.must(placeTestBatch(search, 4, hot.Value.(*placeHeld).key.Tile))
				for range cap(m.disk.slots) {
					<-m.disk.slots
				}
			}
			m.must(placeCommand{Op: "abort", Search: search})
			if files := m.files.files(t); len(files) != 0 || m.bytes != 0 || m.hot.Len() != 0 {
				t.Errorf("%d files and %d hot bytes stay", len(files), m.bytes)
			}
		})
	}
}

// A search gets a tile of another one from memory or disk, and keeps it when
// the other one ends.
func TestSceneryPlacePoolShared(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries = 2 })
	first, second, tiles := m.open(), m.open(), placeTestHeights(0, 4)
	m.must(placeTestLook(first, 1))
	m.must(placeTestBatch(first, 1, tiles...))
	m.must(placeTestLook(second, 1))
	m.must(placeTestBatch(second, 1, tiles...))
	m.must(placeCommand{Op: "close", Search: first})
	for _, payload := range m.must(placeTestBatch(second, 1, tiles...)).Batch {
		if !payload.Record.matches(payload.Bytes) {
			t.Errorf("%v came back with other bytes", payload.Record.Tile)
		}
	}
	m.quiet()
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.searches[second]; m.net.total() != 4 || s.requests != 0 || s.wire != 0 {
		t.Errorf("%d requests, and the second search counts %d", m.net.total(), s.requests)
	}
}

// Searches that overlap share the metadata only while it is on its way.
func TestSceneryPlacePoolMetadata(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	first, second, near := m.open(), m.open(), placeTestMaps(0, 1)[0]
	hold := m.net.hold(placeTestMetadata)
	m.must(placeTestLook(first, 1))
	m.must(placeTestLook(second, 1))
	one := m.start(context.Background(), placeTestBatch(first, 1, near))
	wstestutil.WaitSignal(t, "the metadata request", hold.arrived)
	two := m.start(context.Background(), placeTestBatch(second, 1, near))
	m.until("the second search", func() bool { return len(m.works[placeTestMetadata].users) == 2 })
	close(hold.release)
	m.wait("the first search", nil, one)
	m.wait("the second search", nil, two)
	if m.net.total() != 2 {
		t.Errorf("%d requests for one tile and its metadata", m.net.total())
	}
	m.must(placeCommand{Op: "close", Search: first})
	third := m.open()
	m.must(placeTestLook(third, 1))
	m.must(placeTestBatch(third, 1, near))
	if m.net.total() != 3 || m.net.count(near) != 1 {
		t.Errorf("%d requests, %d of them for the tile", m.net.total(), m.net.count(near))
	}
}

// A look counts what it asks for, whether or not that costs a request.
func TestSceneryPlacePoolLookLimits(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search, near, ground := m.open(), placeTestMaps(0, 4), placeTestHeights(0, 60)
	for generation := range int64(2) {
		generation++
		m.must(placeTestLook(search, generation))
		m.must(placeTestBatch(search, generation, near...))
		m.must(placeTestBatch(search, generation, ground[:4]...))
		m.refuse("the 13th lookup of a sketch", errPlaceRequests, placeTestBatch(search, generation, ground[4:8]...))
		m.must(placeTestBatch(search, generation, ground[4:7]...))
		m.must(placeCommand{Op: "batch", Search: search, Generation: generation, SketchDone: true})
		m.must(placeCommand{Op: "settle", Search: search, Generation: generation})
		for from := 7; from < 55; from += 4 {
			m.must(placeTestBatch(search, generation, ground[from:from+4]...))
		}
		m.refuse("the 61st lookup of a look", errPlaceRequests, placeTestBatch(search, generation, ground[55]))
	}
	if m.net.total() != 60 {
		t.Errorf("%d requests for 60 lookups made twice", m.net.total())
	}
}

// Every request counts, whatever became of it.
func TestSceneryPlacePoolRequestBudget(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.Requests = 6 })
	search, tiles := m.open(), placeTestHeights(0, 9)
	missing, failed, canceled := tiles[0], tiles[1], tiles[2]
	m.net.missing[placeTestKey(missing)] = true
	m.net.fails[placeTestKey(failed)] = errPlaceFetchBroken
	hold := m.net.hold(placeTestKey(canceled))
	m.must(placeTestLook(search, 1))
	m.must(placeTestBatch(search, 1, missing))
	m.refuse("a broken tile", errPlaceFetchBroken, placeTestBatch(search, 1, failed))
	m.must(placeTestLook(search, 2))
	old := m.start(context.Background(), placeTestBatch(search, 2, canceled))
	wstestutil.WaitSignal(t, "the request", hold.arrived)
	m.must(placeTestLook(search, 3))
	m.wait("the old look", errPlaceStale, old)
	m.must(placeTestBatch(search, 3, missing, tiles[3])) // a known gap costs nothing
	m.quiet()
	m.mu.Lock()
	if s := m.searches[search]; s.requests != 4 || s.wire != 400 || m.net.wire != 400 {
		t.Errorf("%d requests and %d bytes counted, %d bytes sent", s.requests, s.wire, m.net.wire)
	}
	m.mu.Unlock()
	m.refuse("three tiles with two requests left", errPlaceBudget, placeTestBatch(search, 3, tiles[4:7]...))
	if m.net.total() != 4 {
		t.Error("a batch beyond the budget was sent in part")
	}
	m.must(placeTestBatch(search, 3, tiles[4:6]...))
	m.must(placeTestLook(search, 4))
	m.refuse("a tile without a request left", errPlaceBudget, placeTestBatch(search, 4, tiles[6]))
	m.must(placeTestBatch(search, 4, missing, tiles[3], tiles[4], tiles[5]))
	if m.net.total() != 6 {
		t.Errorf("%d requests", m.net.total())
	}
}

// Requests wait until their largest reply fits beside those that run.
func TestSceneryPlacePoolByteBudget(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.TileBytes, l.WireBytes = 200, 650 })
	search, tiles := m.open(), placeTestHeights(0, 8)
	var holds []*placeTestHold
	for _, tile := range tiles[:3] {
		holds = append(holds, m.net.hold(placeTestKey(tile)))
	}
	m.must(placeTestLook(search, 1))
	batch := m.start(context.Background(), placeTestBatch(search, 1, tiles[:4]...))
	for _, hold := range holds {
		wstestutil.WaitSignal(t, "a request", hold.arrived)
	}
	m.until("the fourth request in the queue", func() bool { return m.active == 3 && len(m.queue) == 1 })
	for _, hold := range holds {
		close(hold.release)
	}
	m.wait("the batch", nil, batch)
	m.must(placeTestBatch(search, 1, tiles[4], tiles[5]))
	// 50 bytes are left, and the next tile needs 100.
	m.refuse("a tile larger than the rest", errPlaceBudget, placeTestBatch(search, 1, tiles[6]))
	m.must(placeTestLook(search, 2))
	m.refuse("a tile without a byte left", errPlaceBudget, placeTestBatch(search, 2, tiles[7]))
	m.must(placeTestBatch(search, 2, tiles[:4]...))
	m.quiet()
	if m.net.wire != 650 || m.net.largest > 650 || m.net.total() != 7 {
		t.Errorf("%d bytes in %d requests, and up to %d allowed", m.net.wire, m.net.total(), m.net.largest)
	}
}

func TestSceneryPlacePoolShutdown(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries = 1 })
	first, second, tiles := m.open(), m.open(), placeTestHeights(0, 8)
	m.must(placeTestLook(first, 1))
	m.must(placeTestBatch(first, 1, tiles[:4]...))
	m.must(placeTestLook(second, 1))
	var running []<-chan placeTestResult
	var holds []*placeTestHold
	for _, tile := range tiles[4:] {
		hold := m.net.hold(placeTestKey(tile))
		holds = append(holds, hold)
		running = append(running, m.start(context.Background(), placeTestBatch(second, 1, tile)))
		wstestutil.WaitSignal(t, "a request", hold.arrived)
	}
	var both sync.WaitGroup
	for range 2 {
		both.Add(1)
		go func() {
			defer both.Done()
			m.shutdown()
			if m.net.mu.Lock(); m.net.running != 0 {
				t.Errorf("shutdown ended with %d requests", m.net.running)
			}
			m.net.mu.Unlock()
		}()
	}
	both.Wait()
	for i, hold := range holds {
		wstestutil.WaitSignal(t, "a cancellation", hold.canceled)
		m.wait("a batch", errPlaceClosed, running[i])
	}
	m.refuse("opening after the end", errPlaceClosed, placeCommand{Op: "open"})
	m.refuse("a move after the end", errPlaceClosed, placeTestLook(first, 2))
	if files := m.files.files(t); len(files) != 0 || len(m.searches) != 0 {
		t.Errorf("%d files and %d searches stay", len(files), len(m.searches))
	}
	for _, timer := range m.clock.timers {
		if !timer.stopped && !timer.fired {
			t.Error("a timer still runs")
		}
	}
}
