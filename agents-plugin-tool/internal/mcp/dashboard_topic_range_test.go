package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestDashboardTopicRangeMemoDependencies(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	q := wsdashboard.TopicRangeQuery{Before: true, Cursor: 1000, Limit: 7}
	writeTicket(t, f.root, "todo", "261206-feat-range", "Range")
	mustWrite(t, f.root, "shots/range.png", "image-one")
	f.update(t, `<wb:topic name="A" tickets="261206-feat-range"><wb:panel title="plan">first ![image](shots/range.png)</wb:panel><wb:log>latest</wb:log></wb:topic>`)
	read := func() wsdashboard.TopicRange {
		t.Helper()
		out, ok := src.ReadTopicRange(reg, "en", "A", q)
		if !ok {
			t.Fatal("range missing")
		}
		return out
	}
	first := read()
	builds, hits, _ := historyProbe(src)
	if builds != 1 {
		t.Fatal(builds)
	}
	if next := read(); !reflect.DeepEqual(first, next) {
		t.Fatal("memo bytes changed")
	}
	if b, h, _ := historyProbe(src); b != builds || h != hits+1 {
		t.Fatal("unchanged range missed")
	}
	f.update(t, `<wb:topic name="A"><wb:log>changed</wb:log></wb:topic>`)
	second := read()
	if second.RowsHTML == first.RowsHTML {
		t.Fatal("board write did not invalidate")
	}
	builds, _, _ = historyProbe(src)
	root := filepath.Join(f.root, "ai-docs", "tickets")
	if err := os.MkdirAll(filepath.Join(root, "ready"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "todo", "261206-feat-range.md"), filepath.Join(root, "ready", "261206-feat-range.md")); err != nil {
		t.Fatal(err)
	}
	src.invalidateSession(reg)
	read()
	if b, _, _ := historyProbe(src); b != builds+1 {
		t.Fatal("ticket dependency did not invalidate range")
	}
	imageBefore := read()
	mustWrite(t, f.root, "shots/range.png", "a-longer-replacement-image")
	src.images.invalidateUnder(f.root)
	if imageAfter := read(); imageAfter.RowsHTML == imageBefore.RowsHTML {
		t.Fatal("image version did not invalidate range")
	}
	// A board incarnation change need not advance the authored Seq.
	var updateErr error
	if !f.s.sessions.boards.peekHeld(f.root, f.key, func(b *wswhiteboard.BoardDB) {
		updateErr = b.Update(func(s *wswhiteboard.State) error { s.LoadedAt = "2026-12-06T23:00:00Z"; return nil })
	}) || updateErr != nil {
		t.Fatal(updateErr)
	}
	third := read()
	if third.Incarnation == second.Incarnation || third.Revision != second.Revision {
		t.Fatal("incarnation/Seq mismatch")
	}
	src.ForgetSession(reg.ReplyID)
	src.history.mu.Lock()
	left := len(src.history.views)
	src.history.mu.Unlock()
	if left != 0 {
		t.Fatal("range memo survived session forgetting")
	}
}

// rangeFoldSource serves a closed and reopened board of topics t0.. with rows
// foldable events each, numbered board-wide in topic order. Its observer has
// counted nothing yet.
func rangeFoldSource(t *testing.T, topics, rows int) (*DashboardSessionSource, wsdashboard.Registration, *pageProjectionObserver) {
	t.Helper()
	f := newWhiteboardFixture(t)
	registry := f.s.sessions.boards
	dir := registry.dashboardDir
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	st := wswhiteboard.State{Seq: 12, LoadedAt: "2026-12-28T00:00:00Z"}
	for topic := range topics {
		doc := wswhiteboard.TopicDoc{Name: fmt.Sprint("t", topic)}
		for j := range rows {
			st.EntrySeq++
			doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprint("e", st.EntrySeq), Seq: 1, Kind: wswhiteboard.EntrySystem, Text: fmt.Sprint("row ", j)})
		}
		st.Topics = append(st.Topics, doc)
	}
	b, err := wswhiteboard.CreateBoardDB(f.pageDir(), &st, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	registry = NewWhiteboardStores(dir, nil)
	t.Cleanup(func() {
		if err := registry.Close(); err != nil {
			t.Error(err)
		}
	})
	observer := &pageProjectionObserver{}
	observer.reset()
	registry.options.Observe, registry.options.ObserveRows = observer.stage, observer.row
	return dashboardPageSource(t, nil, registry), wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}, observer
}

var rangeStubEntries = regexp.MustCompile(`data-entries="([^"]*)"`)

// rangeStubMembers returns the member entry IDs of every stub in rows.
func rangeStubMembers(out wsdashboard.TopicRange) [][]string {
	var stubs [][]string
	for _, m := range rangeStubEntries.FindAllStringSubmatch(string(out.RowsHTML), -1) {
		stubs = append(stubs, strings.Fields(m[1]))
	}
	return stubs
}

// foldVariants are five reads of the same rows that differ only in opt-ins:
// each has the cursor and limit an expansion must send.
func foldVariants() []wsdashboard.TopicRangeQuery {
	plain := wsdashboard.TopicRangeQuery{Before: true, Cursor: 351, Limit: 200}
	stubs, foldA, foldB, foldC := plain, plain, plain, plain
	stubs.Stubs = true
	foldA.FoldFirst, foldA.FoldLast = 151, 350
	foldB.FoldFirst, foldB.FoldLast = 251, 350
	foldC.FoldFirst, foldC.FoldLast = 151, 250
	return []wsdashboard.TopicRangeQuery{plain, stubs, foldA, foldB, foldC}
}

func checkFoldVariant(t *testing.T, q wsdashboard.TopicRangeQuery, out wsdashboard.TopicRange) {
	t.Helper()
	if q.FoldFirst == 0 {
		if out.Fold != nil || (len(rangeStubMembers(out)) > 0) != q.Stubs {
			t.Fatalf("%+v answered with fold %v and %d stubs", q, out.Fold, len(rangeStubMembers(out)))
		}
		return
	}
	want := wsdashboard.TopicRangeFold{First: fmt.Sprint("e", q.FoldFirst), Last: fmt.Sprint("e", q.FoldLast)}
	if out.Fold == nil || *out.Fold != want || out.FirstSeq == nil || *out.FirstSeq != q.FoldFirst || out.LastSeq == nil || *out.LastSeq != q.FoldLast ||
		out.Remaining != q.FoldFirst-1 || strings.Contains(string(out.RowsHTML), "data-stub") {
		t.Fatalf("%+v answered %+v %v..%v", q, out.Fold, out.FirstSeq, out.LastSeq)
	}
}

func TestDashboardTopicRangeFoldMemoSeparation(t *testing.T) {
	src, reg, _ := rangeFoldSource(t, 2, 400)
	answers := map[string]bool{}
	first := make([]wsdashboard.TopicRange, len(foldVariants()))
	for i, q := range foldVariants() {
		out, ok := src.ReadTopicRange(reg, "en", "t0", q)
		if !ok {
			t.Fatalf("%+v refused", q)
		}
		if b, h, _ := historyProbe(src); b != i+1 || h != 0 {
			t.Fatalf("%+v builds=%d hits=%d", q, b, h)
		}
		checkFoldVariant(t, q, out)
		first[i], answers[string(out.RowsHTML)] = out, true
	}
	if len(answers) != len(first) {
		t.Fatalf("%d different bodies for %d queries", len(answers), len(first))
	}
	// Every variant is still held after the others were stored.
	for i, q := range foldVariants() {
		if out, ok := src.ReadTopicRange(reg, "en", "t0", q); !ok || !reflect.DeepEqual(out, first[i]) {
			t.Fatalf("%+v changed on a second read", q)
		}
		if b, h, _ := historyProbe(src); b != len(first) || h != i+1 {
			t.Fatalf("%+v second read builds=%d hits=%d", q, b, h)
		}
	}
	// t1 holds e401..e800; t0's pair and an oversized pair name no fold there.
	refused := foldVariants()[2]
	oversized := wsdashboard.TopicRangeQuery{Before: true, Cursor: 751, Limit: 200, FoldFirst: 501, FoldLast: 750}
	for range 2 {
		for _, q := range []wsdashboard.TopicRangeQuery{refused, oversized} {
			if out, ok := src.ReadTopicRange(reg, "en", "t1", q); ok {
				t.Fatalf("%+v served %+v", q, out)
			}
		}
	}
	if _, ok := src.ReadTopicRange(reg, "en", "absent", refused); ok {
		t.Fatal("fold of an unknown topic served")
	}
	if b, h, _ := historyProbe(src); b != len(first) || h != len(first) {
		t.Fatalf("a refused fold was built or remembered: builds=%d hits=%d", b, h)
	}
}

func TestDashboardTopicRangeFoldFlightSeparation(t *testing.T) {
	src, reg, _ := rangeFoldSource(t, 1, 400)
	queries := foldVariants()
	n := int32(len(queries))
	entered, waiters, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var renders, waits atomic.Int32
	src.SetTopicHistoryObserver(func(stage string) {
		switch stage {
		case "topic-history-render":
			if renders.Add(1) == n {
				close(entered)
			}
			<-release
		case "topic-history-wait":
			if waits.Add(1) == n {
				close(waiters)
			}
		}
	})
	type answer struct {
		query int
		out   wsdashboard.TopicRange
		ok    bool
	}
	results := make(chan answer, 2*n)
	var wg sync.WaitGroup
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	read := func() {
		for i, q := range queries {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, ok := src.ReadTopicRange(reg, "en", "t0", q)
				results <- answer{i, out, ok}
			}()
		}
	}
	// No variant may join another's flight: all render at the same time.
	read()
	wstestutil.WaitSignal(t, "every variant reached its own render", entered)
	// Every repeat joins the flight of its own query.
	read()
	wstestutil.WaitSignal(t, "every repeat joined a flight", waiters)
	once.Do(func() { close(release) })
	wg.Wait()
	close(results)
	first := make([]*wsdashboard.TopicRange, n)
	for got := range results {
		if !got.ok {
			t.Fatalf("%+v refused", queries[got.query])
		}
		checkFoldVariant(t, queries[got.query], got.out)
		if first[got.query] == nil {
			first[got.query] = &got.out
		} else if !reflect.DeepEqual(*first[got.query], got.out) {
			t.Fatalf("%+v flight answers differ", queries[got.query])
		}
	}
	if b, _, _ := historyProbe(src); renders.Load() != n || waits.Load() != n || b != int(n) {
		t.Fatalf("renders=%d waits=%d builds=%d, want %d each", renders.Load(), waits.Load(), b, n)
	}
}

func TestDashboardTopicRangeFoldColdMissBound(t *testing.T) {
	src, reg, observer := rangeFoldSource(t, 3, 1800)
	q := wsdashboard.TopicRangeQuery{Before: true, Cursor: 1801, Limit: 200, Stubs: true}
	out, ok := src.ReadTopicRange(reg, "en", "t0", q)
	if !ok || out.FirstSeq == nil || *out.FirstSeq != 1001 || out.LastSeq == nil || *out.LastSeq != 1800 || out.Remaining != 1000 {
		t.Fatalf("cold stubs %v..%v remaining %d %t", out.FirstSeq, out.LastSeq, out.Remaining, ok)
	}
	observer.check(t, 800)
	stubs := rangeStubMembers(out)
	var sizes []int
	var ids []string
	for _, members := range stubs {
		sizes = append(sizes, len(members))
		ids = append(ids, members...)
	}
	// The newest 50 rows are the live batch, which folds on its own.
	if !slices.Equal(sizes, []int{150, 200, 200, 200, 50}) {
		t.Fatalf("stub sizes %v", sizes)
	}
	for i, id := range ids {
		if id != fmt.Sprint("e", 1001+i) {
			t.Fatalf("member %d is %s", i, id)
		}
	}
	observer.reset()
	if again, ok := src.ReadTopicRange(reg, "en", "t0", q); !ok || !reflect.DeepEqual(again, out) {
		t.Fatal("cached stubs changed")
	}
	observer.check(t, 0)
	// An expansion decodes the members of its stub and nothing else.
	fold := wsdashboard.TopicRangeQuery{Before: true, Cursor: 1351, Limit: 200, FoldFirst: 1151, FoldLast: 1350}
	if members := stubs[1]; members[0] != "e1151" || members[len(members)-1] != "e1350" {
		t.Fatalf("stub holds %s..%s", members[0], members[len(members)-1])
	}
	observer.reset()
	got, ok := src.ReadTopicRange(reg, "en", "t0", fold)
	if !ok {
		t.Fatal("cold fold refused")
	}
	checkFoldVariant(t, fold, got)
	observer.check(t, 200)
	if rows := strings.Count(string(got.RowsHTML), `class="wb-entry`); rows != 200 {
		t.Fatalf("expansion holds %d rows", rows)
	}
	// Hidden rows could thin 201 stored rows to a legal fold, so that pair is
	// refused only after decoding its own span.
	fold.FoldFirst = 1150
	observer.reset()
	if _, ok := src.ReadTopicRange(reg, "en", "t0", fold); ok {
		t.Fatal("201 members served")
	}
	observer.check(t, 201)
	// More than 800 stored rows, or another topic's, are refused undecoded.
	observer.reset()
	fold.FoldFirst = 550
	if _, ok := src.ReadTopicRange(reg, "en", "t0", fold); ok {
		t.Fatal("801 stored rows served")
	}
	if _, ok := src.ReadTopicRange(reg, "en", "t1", fold); ok {
		t.Fatal("another topic's fold served")
	}
	observer.check(t, 0)
}

func TestDashboardTopicRangeColdMissBound(t *testing.T) {
	f := newWhiteboardFixture(t)
	registry := f.s.sessions.boards
	dir := registry.dashboardDir
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	st := wswhiteboard.State{Seq: 12, LoadedAt: "2026-12-06T00:00:00Z"}
	for topic := 0; topic < 3; topic++ {
		doc := wswhiteboard.TopicDoc{Name: fmt.Sprint("t", topic)}
		for j := 0; j < 1800; j++ {
			st.EntrySeq++
			doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprint("e", st.EntrySeq), Seq: 1, Kind: wswhiteboard.EntrySystem, Text: fmt.Sprint("row ", j)})
		}
		st.Topics = append(st.Topics, doc)
	}
	b, err := wswhiteboard.CreateBoardDB(f.pageDir(), &st, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	registry = NewWhiteboardStores(dir, nil)
	t.Cleanup(func() {
		if err := registry.Close(); err != nil {
			t.Error(err)
		}
	})
	observer := &pageProjectionObserver{}
	observer.reset()
	registry.options.Observe, registry.options.ObserveRows = observer.stage, observer.row
	src := dashboardPageSource(t, nil, registry)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	q := wsdashboard.TopicRangeQuery{Before: true, Cursor: 1801, Limit: 17}
	out, ok := src.ReadTopicRange(reg, "en", "t0", q)
	if !ok || out.FirstSeq == nil || *out.FirstSeq != 1784 || out.Remaining != 1783 {
		t.Fatalf("cold range %+v %t", out, ok)
	}
	observer.check(t, 17)
	observer.reset()
	again, ok := src.ReadTopicRange(reg, "en", "t0", q)
	if !ok || !reflect.DeepEqual(again, out) {
		t.Fatal("cache answer changed")
	}
	observer.check(t, 0)
	if _, ok := src.ReadTopicRange(wsdashboard.Registration{ReplyID: "absent", Project: f.root}, "en", "t0", q); ok {
		t.Fatal("unknown session read")
	}
}
