package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func hydrationRequests(entry string) []topicReadRequest {
	return []topicReadRequest{
		{Mode: "full", Names: []string{"A"}},
		{Mode: "full", Target: "p1"},
		{Mode: "tail", Names: []string{"A"}, Tail: 7},
		{Mode: "range", Names: []string{"A"}, Range: wsdashboard.TopicRangeQuery{Before: true, Cursor: 100000, Limit: 7}},
		{Mode: "entry", Names: []string{"A"}, Entry: entry},
	}
}
func hydrationFixture(t *testing.T) (*whiteboardFixture, *DashboardSessionSource, wsdashboard.Registration, string) {
	t.Helper()
	f := newWhiteboardFixture(t)
	writeTicket(t, f.root, "todo", "261206-feat-hydration", "Hydration")
	mustWrite(t, f.root, "shots/hydration.png", "first-image")
	f.update(t, "<wb:topic name='A' tickets='261206-feat-hydration'><wb:body>![image](shots/hydration.png)</wb:body><wb:panel recap='plan'>first ![image](shots/hydration.png)</wb:panel><wb:log>first-log</wb:log></wb:topic><wb:topic name='B'><wb:log>unrelated</wb:log></wb:topic>")
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	_, _, rec, ok, err := src.lookupRecord(reg)
	if !ok || err != nil {
		t.Fatal(err)
	}
	for _, doc := range rec.Whiteboard.Topics {
		for _, e := range doc.Entries {
			if e.Kind == wswhiteboard.EntryPanel {
				return f, src, reg, e.ID
			}
		}
	}
	t.Fatal("fixture panel missing")
	return nil, nil, reg, ""
}

type hydrationAnswer struct {
	frags []wswhiteboard.TopicFragment
	ok    bool
}

func TestDashboardTopicFlightCoalescesEveryMode(t *testing.T) {
	for index := 0; index < 5; index++ {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			_, src, reg, entry := hydrationFixture(t)
			q := hydrationRequests(entry)[index]
			entered, waiters, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			var builds, waiting atomic.Int32
			src.SetTopicHistoryObserver(func(stage string) {
				if stage == "topic-history-render" && builds.Add(1) == 1 {
					close(entered)
					<-release
				}
				if stage == "topic-history-wait" && waiting.Add(1) == 15 {
					close(waiters)
				}
			})
			var wg sync.WaitGroup
			results := make(chan hydrationAnswer, 16)
			read := func() {
				defer wg.Done()
				v, ok := src.readTopicRequest(reg, "en", q)
				results <- hydrationAnswer{v, ok}
			}
			t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
			wg.Add(1)
			go read()
			wstestutil.WaitSignal(t, "first projection reached render", entered)
			for i := 0; i < 15; i++ {
				wg.Add(1)
				go read()
			}
			wstestutil.WaitSignal(t, "all identical misses joined flight", waiters)
			once.Do(func() { close(release) })
			wg.Wait()
			close(results)
			var first *hydrationAnswer
			for answer := range results {
				if !answer.ok {
					t.Fatal("missing flight answer")
				}
				if first == nil {
					copy := answer
					first = &copy
				} else if !reflect.DeepEqual(*first, answer) {
					t.Fatal("flight answers differ")
				}
			}
			if builds.Load() != 1 {
				t.Fatalf("projection+render runs=%d", builds.Load())
			}
			if b, _, _ := historyProbe(src); b != 1 {
				t.Fatalf("memo builds=%d", b)
			}
		})
	}
}
func TestDashboardTopicFlightNormalizedNamesAndOrder(t *testing.T) {
	_, src, reg, _ := hydrationFixture(t)
	q := topicReadRequest{Mode: "full", Names: []string{"A", "B", "A"}}
	reverse := topicReadRequest{Mode: "full", Names: []string{"B", "A"}}
	if q.normalized() != reverse.normalized() {
		t.Fatal("names do not normalize")
	}
	first, ok := src.readTopicRequest(reg, "en", q)
	second, ok2 := src.readTopicRequest(reg, "en", reverse)
	if !ok || !ok2 || len(first) != 2 || len(second) != 2 || first[0].Name != "A" || second[0].Name != "B" || first[0].HTML != second[1].HTML {
		t.Fatal("legacy order/duplicates changed")
	}
}
func TestDashboardTopicFlightRevisionIsolation(t *testing.T) {
	f, src, reg, _ := hydrationFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	var once sync.Once
	src.SetTopicHistoryObserver(func(stage string) {
		if stage == "topic-history-render" && count.Add(1) == 1 {
			close(entered)
			<-release
		}
	})
	old := make(chan hydrationAnswer, 1)
	var wg sync.WaitGroup
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, ok := src.ReadTopicHistory(reg, "en", []string{"A"}, "")
		old <- hydrationAnswer{v, ok}
	}()
	wstestutil.WaitSignal(t, "old generation captured", entered)
	f.update(t, "<wb:topic name='A'><wb:log>new-revision-marker</wb:log></wb:topic>")
	newer, ok := src.ReadTopicHistory(reg, "en", []string{"A"}, "")
	if !ok || len(newer) != 1 || !strings.Contains(string(newer[0].HTML), "new-revision-marker") {
		t.Fatal("new revision joined old flight")
	}
	once.Do(func() { close(release) })
	wg.Wait()
	earlier := <-old
	if !earlier.ok || len(earlier.frags) != 1 || strings.Contains(string(earlier.frags[0].HTML), "new-revision-marker") {
		t.Fatal("old projection changed")
	}
	final, ok := src.ReadTopicHistory(reg, "en", []string{"A"}, "")
	if !ok || !reflect.DeepEqual(final, newer) {
		t.Fatal("old flight poisoned current revision")
	}
}
func TestDashboardTopicFlightPanicReleasesWaiter(t *testing.T) {
	_, src, reg, _ := hydrationFixture(t)
	entered, waiting, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	var once sync.Once
	src.SetTopicHistoryObserver(func(stage string) {
		if stage == "topic-history-render" && count.Add(1) == 1 {
			close(entered)
			<-release
			panic("render-fixture")
		}
		if stage == "topic-history-wait" {
			close(waiting)
		}
	})
	panicResult := make(chan any, 1)
	var wg sync.WaitGroup
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { panicResult <- recover() }()
		src.ReadTopicHistory(reg, "en", []string{"A"}, "")
	}()
	wstestutil.WaitSignal(t, "panicking render entered", entered)
	result := make(chan hydrationAnswer, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, ok := src.ReadTopicHistory(reg, "en", []string{"A"}, "")
		result <- hydrationAnswer{v, ok}
	}()
	wstestutil.WaitSignal(t, "waiter joined panicking flight", waiting)
	once.Do(func() { close(release) })
	wg.Wait()
	if p := <-panicResult; p != "render-fixture" {
		t.Fatalf("panic=%v", p)
	}
	if got := <-result; !got.ok || len(got.frags) != 1 {
		t.Fatal("waiter did not recompute")
	}
	if count.Load() != 2 {
		t.Fatal("panic did not release flight")
	}
	src.history.mu.Lock()
	left := len(src.history.flights)
	src.history.mu.Unlock()
	if left != 0 {
		t.Fatal("flight leaked")
	}
}
func moveHydrationTicket(t *testing.T, root, from, to string) {
	t.Helper()
	base := filepath.Join(root, "ai-docs", "tickets")
	if err := os.MkdirAll(filepath.Join(base, to), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(base, from, "261206-feat-hydration.md"), filepath.Join(base, to, "261206-feat-hydration.md")); err != nil {
		t.Fatal(err)
	}
}
func TestDashboardTopicFlightRevalidatesCapturedDependencies(t *testing.T) {
	f, src, reg, _ := hydrationFixture(t)
	entered, waiting, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	var once sync.Once
	src.SetTopicHistoryObserver(func(stage string) {
		if stage == "topic-history-publish" && count.Add(1) == 1 {
			close(entered)
			<-release
		}
		if stage == "topic-history-wait" {
			close(waiting)
		}
	})
	var wg sync.WaitGroup
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	results := make(chan hydrationAnswer, 2)
	read := func() {
		defer wg.Done()
		v, ok := src.ReadTopicHistory(reg, "en", []string{"A"}, "")
		results <- hydrationAnswer{v, ok}
	}
	wg.Add(1)
	go read()
	wstestutil.WaitSignal(t, "first render captured dependencies", entered)
	wg.Add(1)
	go read()
	wstestutil.WaitSignal(t, "waiter joined captured render", waiting)
	moveHydrationTicket(t, f.root, "todo", "ready")
	src.invalidateSession(reg)
	once.Do(func() { close(release) })
	wg.Wait()
	close(results)
	ready := 0
	for answer := range results {
		if !answer.ok {
			t.Fatal("missing answer")
		}
		if strings.Contains(string(answer.frags[0].HTML), "data-status=\"ready\"") {
			ready++
		}
	}
	if ready != 1 || count.Load() != 2 {
		t.Fatalf("fresh answers=%d builds=%d", ready, count.Load())
	}
}
func TestDashboardTopicHydrationMemoEveryMode(t *testing.T) {
	for index := 0; index < 5; index++ {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			f, src, reg, entry := hydrationFixture(t)
			q := hydrationRequests(entry)[index]
			read := func() string {
				t.Helper()
				v, ok := src.readTopicRequest(reg, "en", q)
				if !ok || len(v) != 1 {
					t.Fatal("missing answer")
				}
				return string(v[0].HTML)
			}
			first := read()
			builds, _, _ := historyProbe(src)
			if second := read(); second != first {
				t.Fatal("hit changed bytes")
			}
			if b, _, _ := historyProbe(src); b != builds {
				t.Fatal("cache missed")
			}
			check := func(label string) {
				t.Helper()
				read()
				builds++
				if b, _, _ := historyProbe(src); b != builds {
					t.Fatalf("%s builds=%d want%d", label, b, builds)
				}
			}
			f.update(t, "<wb:topic name='A'><wb:panel id='p1' recap='plan'>changed ![image](shots/hydration.png)</wb:panel><wb:log>changed</wb:log></wb:topic>")
			check("board")
			moveHydrationTicket(t, f.root, "todo", "ready")
			src.invalidateSession(reg)
			check("ticket")
			before := read()
			mustWrite(t, f.root, "shots/hydration.png", "longer-replacement-image")
			src.images.invalidateUnder(f.root)
			check("image")
			if after := read(); after == before {
				t.Fatal("image dependency hidden")
			}
			var updateErr error
			if !f.s.sessions.boards.peekHeld(f.root, f.key, func(b *wswhiteboard.BoardDB) {
				updateErr = b.Update(func(s *wswhiteboard.State) error { s.LoadedAt = "2026-12-07T00:00:00Z"; return nil })
			}) || updateErr != nil {
				t.Fatal(updateErr)
			}
			check("incarnation")
			src.ForgetSession(reg.ReplyID)
			check("forget")
		})
	}
}
func TestDashboardTopicHydrationLegacyDifferential(t *testing.T) {
	f, src, reg, _ := hydrationFixture(t)
	f.update(t, "<wb:topic name='A'><wb:panel id='p1' recap='plan'>second version</wb:panel></wb:topic>")
	var closed strings.Builder
	for i := 0; i < 35; i++ {
		fmt.Fprintf(&closed, "<wb:topic name='closed%d'><wb:log>past %d</wb:log><wb:close result='done'/></wb:topic>", i, i)
	}
	f.update(t, closed.String())
	_, _, rec, ok, err := src.lookupRecord(reg)
	if !ok || err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "ko"} {
		in := servedViewInput(rec, reg.ReplyID)
		in.Agents = src.boardAgents(reg.ReplyID)
		view := wswhiteboard.BuildView(rec.Whiteboard, in)
		view.Lang = lang
		names := []string{"closed0", "A", "B"}
		want, err := wswhiteboard.RenderTopicFragments(view, names)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := src.ReadTopicHistory(reg, lang, names, "")
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s legacy bytes differ", lang)
		}
		target, ok := src.ReadTopicHistory(reg, lang, nil, "p1")
		if !ok || len(target) != 1 || target[0].HTML != want[1].HTML {
			t.Fatal("point target differs")
		}
	}
	if _, ok := src.ReadTopicTail(reg, "en", []string{"A"}, 50); !ok {
		t.Fatal("tail source")
	}
	if entry, ok := src.ReadTopicEntry(reg, "en", "A", "e999999"); ok || entry.Entry != "" {
		t.Fatal("unknown entry")
	}
}
