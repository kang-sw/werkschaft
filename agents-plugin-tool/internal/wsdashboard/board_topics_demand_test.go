package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type boardTopicsDemandGate struct {
	entered, release chan struct{}
}

type boardTopicsDemandSource struct {
	*pageFake
	gate atomic.Pointer[boardTopicsDemandGate]
	fail atomic.Bool
}

var errBoardTopicsDemandRead = errors.New("board topics fixture read unavailable")

func (s *boardTopicsDemandSource) ReadPage(reg Registration) (PageContent, bool, error) {
	page, ok, err := s.pageFake.ReadPage(reg)
	if gate := s.gate.Swap(nil); gate != nil {
		// Capture the old content before exposing the barrier, so a wake
		// during this read cannot silently become part of its publication.
		close(gate.entered)
		<-gate.release
	}
	if s.fail.Load() {
		return PageContent{}, false, errBoardTopicsDemandRead
	}
	return page, ok, err
}

func boardTopicsDemandFixture(t *testing.T) (*pageFixture, *boardTopicsDemandSource, *sharedPage, pageSource, *atomic.Int32) {
	t.Helper()
	var source *boardTopicsDemandSource
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &boardTopicsDemandSource{pageFake: o.Sessions.(*pageFake)}
		o.Sessions = source
	})
	// Only this cache's explicit wakes matter; the index and its background
	// notifications keep their own broker. No stream is started by this fixture.
	b, _ := manualWakeBroker()
	f.d.cache.broker = b
	f.d.cache.now = func() time.Time { return time.Unix(100, 0) }
	waits := new(atomic.Int32)
	f.d.cache.wait = func(delay time.Duration) {
		waits.Add(1)
		if delay != sseMinInterval {
			t.Errorf("cadence requested %s, want %s", delay, sseMinInterval)
		}
	}
	p, src := holdDemandPage(t, f.d, "boardsession")
	return f, source, p, src, waits
}

func boardTopicsDemandSet(f *pageFixture, hash string) {
	page := f.src.page("boardsession")
	page.Board = topicStreamBoard(hash, "", false)
	f.src.putPage("boardsession", page)
}

func boardTopicsDemandRequest(d *Daemon) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.handleBoardTopics(w, httptest.NewRequest(http.MethodGet, "/s/boardsession/board/topics?name=A", nil), "boardsession")
	return w
}

func boardTopicsDemandAnswer(t *testing.T, w *httptest.ResponseRecorder, hash string) {
	t.Helper()
	var answer boardTopicsJSON
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &answer) != nil || len(answer.Topics) != 1 {
		t.Fatalf("topics response = %d %s", w.Code, w.Body.String())
	}
	want := splitBoardTopics(string(topicStreamBoard(hash, "", false).Board)).topics["A"]
	if got := answer.Topics[0]; got.Name != "A" || got.Hash != want.Hash || got.HTML != want.HTML {
		t.Fatalf("topic = %+v, want %+v", got, want)
	}
}

func TestBoardTopicsOnDemandCoalescesAndPreservesPendingWake(t *testing.T) {
	f, source, p, src, waits := boardTopicsDemandFixture(t)
	boardTopicsDemandSet(f, "demand-initial")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-initial")
	initialReads := f.src.readCount("boardsession")
	boardTopicsDemandSet(f, "demand-flight")
	f.d.cache.broker.wake("boardsession")
	gate := &boardTopicsDemandGate{entered: make(chan struct{}), release: make(chan struct{})}
	source.gate.Store(gate)
	var release sync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	const callers = 4
	var answers [callers]*httptest.ResponseRecorder
	var done [callers]chan struct{}
	waiting := make(chan struct{}, callers)
	f.d.cache.onFlightWait = func() { waiting <- struct{}{} }
	start := func(i int) {
		done[i] = make(chan struct{})
		t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "topics caller joined", done[i]) })
		go func() { defer close(done[i]); answers[i] = boardTopicsDemandRequest(f.d) }()
	}
	start(0)
	wstestutil.WaitSignal(t, "on-demand read entered", gate.entered)
	for i := 1; i < callers; i++ {
		start(i)
		wstestutil.WaitSignal(t, "topics caller joined elected flight", waiting)
	}
	if got := f.src.readCount("boardsession"); got != initialReads+1 {
		t.Fatalf("overlapping callers performed %d reads, want %d", got, initialReads+1)
	}
	boardTopicsDemandSet(f, "demand-pending")
	f.d.cache.broker.wake("boardsession")
	unblock()
	for i := range callers {
		wstestutil.WaitSignal(t, "topics caller completed", done[i])
		boardTopicsDemandAnswer(t, answers[i], "demand-flight")
	}
	if got := f.src.readCount("boardsession"); got != initialReads+1 {
		t.Fatalf("coalesced requests performed %d reads, want %d", got, initialReads+1)
	}
	p.mu.Lock()
	publication := p.published()
	p.mu.Unlock()
	if f.d.cache.broker.unchangedSince(publication.r.deps, publication.at) {
		t.Fatal("wake during flight was swallowed")
	}
	sub, cancel := f.d.cache.broker.subscribe()
	defer cancel()
	f.d.cache.broker.follow(sub, publication.r.deps, publication.at)
	wstestutil.WaitSignal(t, "published watermark rearms pending wake", sub.ch)
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-pending")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-pending")
	if got := f.src.readCount("boardsession"); got != initialReads+2 || waits.Load() != 0 {
		t.Fatalf("pending pass: reads=%d want=%d cadence calls=%d want=0", got, initialReads+2, waits.Load())
	}
	// The same non-current publication still uses the ordinary SSE source's
	// cadence. The fixed clock makes this a wait-hook assertion, not an SLA.
	f.d.cache.broker.wake("boardsession")
	r, _ := f.d.cache.get(p, src, false)
	if r.err != nil || waits.Load() != 1 {
		t.Fatalf("SSE refresh: err=%v cadence calls=%d, want 1", r.err, waits.Load())
	}
}

func TestBoardTopicsOnDemandLastGoodAndRecovery(t *testing.T) {
	f, source, p, _, waits := boardTopicsDemandFixture(t)
	boardTopicsDemandSet(f, "demand-last-good")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-last-good")
	p.mu.Lock()
	goodRender := p.r
	p.mu.Unlock()
	good, err := goodRender.boardTopics(context.Background(), nil)
	if err != nil || good == nil {
		t.Fatalf("last good board: board=%v err=%v", good, err)
	}
	source.fail.Store(true)
	f.d.cache.broker.wake("boardsession")
	reads := f.src.readCount("boardsession")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-last-good")
	p.mu.Lock()
	failed, flight := p.published(), p.flight
	p.mu.Unlock()
	failed.r.board, err = failed.r.boardTopics(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(failed.r.err, errBoardTopicsDemandRead) || failed.r.board != good || flight != nil || f.src.readCount("boardsession") != reads+1 {
		t.Fatalf("failed refresh lost last good or flight cleanup: err=%v flight=%v", failed.r.err, flight)
	}
	source.fail.Store(false)
	boardTopicsDemandSet(f, "demand-recovered")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-recovered")
	p.mu.Lock()
	recovered := p.published()
	p.mu.Unlock()
	if recovered.r.err != nil || waits.Load() != 0 || f.src.readCount("boardsession") != reads+2 {
		t.Fatalf("recovery: err=%v cadence calls=%d reads=%d", recovered.r.err, waits.Load(), f.src.readCount("boardsession"))
	}
}

func TestBoardTopicsOnDemandFreshReadFollowsFlight(t *testing.T) {
	f, source, p, src, waits := boardTopicsDemandFixture(t)
	boardTopicsDemandSet(f, "demand-before-fresh")
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "demand-before-fresh")
	f.d.cache.broker.wake("boardsession")
	gate := &boardTopicsDemandGate{entered: make(chan struct{}), release: make(chan struct{})}
	source.gate.Store(gate)
	var release sync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	topicsDone, freshDone, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	f.d.cache.onFlightWait = func() { waiting <- struct{}{} }
	var answer *httptest.ResponseRecorder
	go func() { defer close(topicsDone); answer = boardTopicsDemandRequest(f.d) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "topics flight joined", topicsDone) })
	wstestutil.WaitSignal(t, "topics source held", gate.entered)
	reads := f.src.readCount("boardsession")
	var fresh pageRender
	go func() { defer close(freshDone); fresh = f.d.cache.renderFresh(p, src) }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "fresh read joined", freshDone) })
	wstestutil.WaitSignal(t, "fresh reader joins topics flight", waiting)
	boardTopicsDemandSet(f, "demand-own-fresh-read")
	unblock()
	wstestutil.WaitSignal(t, "fresh reader completed", freshDone)
	wstestutil.WaitSignal(t, "topics reader completed", topicsDone)
	boardTopicsDemandAnswer(t, answer, "demand-before-fresh")
	var err error
	fresh.board, err = fresh.boardTopics(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.err != nil || fresh.board == nil || fresh.board.topics["A"].Hash != "demand-own-fresh-read" || f.src.readCount("boardsession") != reads+1 || waits.Load() != 0 {
		t.Fatalf("fresh reader did not perform its own full read: err=%v reads=%d want=%d cadence=%d", fresh.err, f.src.readCount("boardsession"), reads+1, waits.Load())
	}
}

func TestColdPageOuterRefreshReusesInnerUnits(t *testing.T) {
	f, _, p, src, waits := boardTopicsDemandFixture(t)
	// MCP's board-render counter is tested in its own package. This source
	// models the retained inner memo by returning the same immutable units.
	page := topicUnitPage(t, 2, false)
	f.src.putPage("boardsession", page)
	cold, _ := f.d.cache.get(p, src, false)
	if cold.err != nil || !cold.ok || cold.board == nil {
		t.Fatalf("cold render: ok=%v err=%v", cold.ok, cold.err)
	}
	p.mu.Lock()
	initial := p.published()
	p.mu.Unlock()
	if initial.stampOK || !initial.checked.IsZero() {
		t.Fatal("outer cold publication unexpectedly has a validated stamp")
	}
	reads, generation := f.src.readCount("boardsession"), p.generation.Load()
	// A current ordinary read is already eligible; the first refresh tick
	// must reread once because the outer cold stamp is deliberately invalid.
	f.d.cache.get(p, src, false)
	if f.src.readCount("boardsession") != reads {
		t.Fatal("current ordinary hit reread the cold page")
	}
	refreshed, _ := f.d.cache.get(p, src, true)
	p.mu.Lock()
	next := p.published()
	p.mu.Unlock()
	if refreshed.err != nil || f.src.readCount("boardsession") != reads+1 || p.generation.Load() != generation+1 || !next.stampOK || next.checked.IsZero() {
		t.Fatalf("outer refresh: err=%v reads=%d stampOK=%v checked=%v", refreshed.err, f.src.readCount("boardsession"), next.stampOK, next.checked)
	}
	if refreshed.board != cold.board || refreshed.regions[regionBoard] != cold.regions[regionBoard] || refreshed.board != page.BoardUnits.rendered(src.key.theme).topics {
		t.Fatal("outer refresh rebuilt unchanged inner board units")
	}
	f.d.cache.get(p, src, true)
	if f.src.readCount("boardsession") != reads+1 || waits.Load() != 0 {
		t.Fatalf("validated refresh reread or throttled: reads=%d cadence=%d", f.src.readCount("boardsession"), waits.Load())
	}
}
