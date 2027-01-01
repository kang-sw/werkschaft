package mcp

import (
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func budgetStore(m *topicHistoryMemo, key, board, name, html string) {
	m.store(key, board, nil, map[string]bool{"A": true, "B": true},
		map[string]topicHistoryEntry{name: {revision: board, html: template.HTML(html)}}, nil, "")
}

// Check conservation and both directions of the cache-owned LRU after each
// mutation. Re-measuring a copy also catches a stale per-view charge.
func budgetCheck(t *testing.T, m *topicHistoryMemo, order ...string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	total := 0
	for key, v := range m.views {
		copy := *v
		copy.measure(key)
		if copy.bytes != v.bytes {
			t.Fatalf("stale charge for %q: %d != %d", key, v.bytes, copy.bytes)
		}
		total += v.bytes
	}
	if m.bytes != total || total > m.byteLimit() || len(m.views) > topicHistoryMaxViews {
		t.Fatalf("residency: tracked=%d sum=%d cap=%d views=%d", m.bytes, total, m.byteLimit(), len(m.views))
	}
	var forward, backward []string
	var prev *topicHistoryLRU
	for n := m.oldest; n != nil; n = n.next {
		if len(forward) >= len(m.views) || n.prev != prev || m.lru[n.key] != n || m.views[n.key] == nil {
			t.Fatal("invalid forward LRU linkage or ownership")
		}
		forward = append(forward, n.key)
		prev = n
	}
	if prev != m.newest || len(m.lru) != len(m.views) || len(forward) != len(m.views) {
		t.Fatal("LRU cardinality/endpoints differ from views")
	}
	var next *topicHistoryLRU
	for n := m.newest; n != nil; n = n.prev {
		if len(backward) >= len(m.views) || n.next != next {
			t.Fatal("invalid backward LRU linkage")
		}
		backward = append(backward, n.key)
		next = n
	}
	slices.Reverse(backward)
	if next != m.oldest || !slices.Equal(forward, backward) || !slices.Equal(forward, order) {
		t.Fatalf("LRU order forward=%q backward=%q want=%q", forward, backward, order)
	}
}

func budgetReleased(t *testing.T, n *topicHistoryLRU) {
	t.Helper()
	if n == nil || n.key != "" || n.prev != nil || n.next != nil {
		t.Fatalf("removed node retained references: %+v", n)
	}
}

func budgetHit(m *topicHistoryMemo, key, board string) bool {
	_, ok := m.lookup(key, board, []string{"A"}, func(string) (string, bool) { return "", false },
		func(string) string { return "" }, func([]string) string { return "" })
	return ok
}

func TestDashboardTopicHistoryBudgetCharge(t *testing.T) {
	base := &topicHistoryView{}
	base.measure("")
	// View/LRU/memo slots + agent slice + three nested map containers.
	if base.bytes != 1024+64+3*256 {
		t.Fatalf("empty container allowance=%d", base.bytes)
	}
	cases := []struct {
		name  string
		edit  func(*topicHistoryView)
		extra int
	}{
		{"board", func(v *topicHistoryView) { v.board = "board" }, 2*5 + 16},
		{"stamp", func(v *topicHistoryView) { v.agentStamp = "stamp" }, 2*5 + 16},
		{"agent", func(v *topicHistoryView) { v.agents = []string{"id"} }, 32 + 2*2 + 16},
		{"ticket", func(v *topicHistoryView) { v.tickets = map[string]ticketDep{"ticket": {status: "todo", ok: true}} }, 256 + 2*6 + 16 + 2*4 + 16},
		{"known", func(v *topicHistoryView) { v.known = map[string]bool{"topic": true} }, 256 + 2*5 + 16},
		{"topic", func(v *topicHistoryView) {
			v.topics = map[string]topicHistoryEntry{"topic": {revision: "rev", html: "<img>", images: []imageDep{{path: "path", src: "src"}}}}
		},
			256 + 2*5 + 16 + 2*3 + 16 + 2*5 + 16 + 64 + 64 + 2*4 + 16 + 2*3 + 16},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := *base
			c.edit(&v)
			v.measure("")
			if v.bytes-base.bytes != c.extra {
				t.Fatalf("charge delta=%d want=%d", v.bytes-base.bytes, c.extra)
			}
		})
	}
	keyed := *base
	keyed.measure("memo-key")
	if keyed.bytes-base.bytes != 2*8+16 {
		t.Fatal("memo key omitted from charge")
	}
	a := &topicHistoryView{agents: make([]string, 1, 9), topics: map[string]topicHistoryEntry{"A": {images: make([]imageDep, 1, 7)}}}
	b := &topicHistoryView{agents: make([]string, 1, 1), topics: map[string]topicHistoryEntry{"A": {images: make([]imageDep, 1, 1)}}}
	a.measure("")
	b.measure("")
	if a.bytes-b.bytes != 8*32+6*64 {
		t.Fatal("unused slice capacity omitted from charge")
	}
}

func TestDashboardTopicHistoryBudgetConservationAndLRU(t *testing.T) {
	m := &topicHistoryMemo{}
	budgetStore(m, "a\x00en", "board", "A", "small")
	budgetStore(m, "b\x00en", "board", "A", "small")
	budgetStore(m, "c\x00en", "board", "A", "small")
	budgetCheck(t, m, "a\x00en", "b\x00en", "c\x00en")
	if !budgetHit(m, "a\x00en", "board") {
		t.Fatal("expected cache hit")
	}
	budgetCheck(t, m, "b\x00en", "c\x00en", "a\x00en")
	snapshot, node := m.current("a\x00en"), m.lru["a\x00en"]
	before := m.bytes
	budgetStore(m, "a\x00en", "board", "A", strings.Repeat("grow", 80))
	budgetReleased(t, node)
	if m.bytes <= before || string(snapshot.topics["A"].html) != "small" {
		t.Fatal("growth charge or snapshot immutability failed")
	}
	node = m.lru["a\x00en"]
	budgetStore(m, "a\x00en", "board", "A", "x")
	budgetReleased(t, node)
	if m.bytes >= before {
		t.Fatal("shrinking replacement did not release bytes")
	}
	budgetCheck(t, m, "b\x00en", "c\x00en", "a\x00en")
	nodes := []*topicHistoryLRU{m.lru["a\x00en"], m.lru["b\x00en"], m.lru["c\x00en"]}
	m.forget("b")
	budgetReleased(t, nodes[1])
	budgetCheck(t, m, "c\x00en", "a\x00en")
	m.forget("a")
	m.forget("c")
	for _, n := range nodes {
		budgetReleased(t, n)
	}
	budgetCheck(t, m)
	if m.bytes != 0 || m.current("a\x00en") != nil || snapshot.topics["A"].html != "small" {
		t.Fatal("forget did not empty cache or altered held snapshot")
	}
}

func TestDashboardTopicHistoryBudgetEviction(t *testing.T) {
	probe := &topicHistoryMemo{}
	budgetStore(probe, "a\x00en", "board", "A", "x")
	cost := probe.bytes
	candidate := map[string]topicHistoryEntry{"A": {html: "x", revision: strings.Repeat("r", 400)}}
	probe.store("c\x00en", "board", nil, map[string]bool{"A": true}, candidate, nil, "")
	m := &topicHistoryMemo{maxBytes: cost + probe.current("c\x00en").bytes}
	budgetStore(m, "a\x00en", "board", "A", "x")
	budgetStore(m, "b\x00en", "board", "A", "x")
	victim := m.lru["b\x00en"]
	budgetHit(m, "a\x00en", "board")
	// Tiny HTML, but a long revision alone exceeds the remaining budget.
	m.store("c\x00en", "board", nil, map[string]bool{"A": true}, candidate, nil, "")
	budgetReleased(t, victim)
	budgetCheck(t, m, "a\x00en", "c\x00en")
	// Independently exercise the entry cap and hit recency with a roomy budget.
	m = &topicHistoryMemo{}
	var order []string
	for i := 0; i < topicHistoryMaxViews; i++ {
		key := fmt.Sprintf("%02d\x00en", i)
		budgetStore(m, key, "board", "A", "x")
		order = append(order, key)
	}
	first := m.lru[order[0]]
	budgetHit(m, order[1], "board")
	budgetStore(m, "new\x00en", "board", "A", "x")
	budgetReleased(t, first)
	order = append(order[2:], order[1], "new\x00en")
	budgetCheck(t, m, order...)
}

func TestDashboardTopicHistoryBudgetTrimAndBypass(t *testing.T) {
	oldHTML, newHTML := strings.Repeat("o", 4096), strings.Repeat("n", 2048)
	probe := &topicHistoryMemo{}
	budgetStore(probe, "a\x00en", "old", "A", oldHTML)
	budgetStore(probe, "b\x00en", "old", "A", "x")
	m := &topicHistoryMemo{maxBytes: probe.bytes}
	budgetStore(m, "a\x00en", "old", "A", oldHTML)
	budgetStore(m, "b\x00en", "old", "A", "x")
	snapshot, node := m.current("a\x00en"), m.lru["a\x00en"]
	budgetStore(m, "a\x00en", "new", "B", newHTML)
	budgetReleased(t, node)
	budgetCheck(t, m, "b\x00en", "a\x00en")
	trimmed := m.current("a\x00en")
	if len(trimmed.topics) != 1 || string(trimmed.topics["B"].html) != newHTML ||
		len(snapshot.topics) != 1 || string(snapshot.topics["A"].html) != oldHTML || snapshot.gen != 1 {
		t.Fatal("trim changed a published snapshot or discarded current generation")
	}
	budgetHit(m, "b\x00en", "old")
	budgetCheck(t, m, "a\x00en", "b\x00en")
	node = m.lru["a\x00en"]
	budgetStore(m, "a\x00en", "huge", "B", strings.Repeat("x", m.maxBytes))
	budgetReleased(t, node)
	budgetCheck(t, m, "b\x00en")
	if m.current("a\x00en") != nil || string(trimmed.topics["B"].html) != newHTML {
		t.Fatal("oversized candidate served stale memo or mutated held view")
	}
	m.forget("b")
	budgetCheck(t, m)
}

func TestDashboardTopicHistoryBudgetKeyIsolation(t *testing.T) {
	m := &topicHistoryMemo{}
	keys := []string{"s\x00en", "s\x00ko", "s\x00en\x00tail\x007", "s\x00en\x00range"}
	for _, key := range keys {
		budgetStore(m, key, "board", "A", key)
	}
	budgetStore(m, "sibling\x00en", "board", "A", "unrelated")
	for _, key := range keys {
		if !budgetHit(m, key, "board") || string(m.current(key).topics["A"].html) != key {
			t.Fatal("language/mode keys contaminated each other")
		}
	}
	m.forget("s")
	budgetCheck(t, m, "sibling\x00en")
	m.forget("sibling")
	budgetCheck(t, m)
}

func TestDashboardTopicHistoryBudgetOversizedFlight(t *testing.T) {
	{
		f, src, reg, entry := hydrationFixture(t)
		q := hydrationRequests(entry)[0]
		oracle := dashboardPageSource(t, nil, f.s.sessions.boards)
		if _, ok := oracle.readTopicRequest(reg, "en", q); !ok {
			t.Fatal("oracle initial read failed")
		}
		var initialBytes int
		for _, v := range oracle.history.views {
			initialBytes += v.bytes
		}
		probe := &topicHistoryMemo{}
		budgetStore(probe, "unrelated\x00en", "board", "A", "x")
		src.history.maxBytes = initialBytes + probe.bytes + 1024
		read := func() hydrationAnswer {
			v, ok := src.ReadTopicHistory(reg, "en", q.Names, "")
			return hydrationAnswer{v, ok}
		}
		if !read().ok {
			t.Fatal("initial request failed")
		}
		var key string
		for k := range src.history.views {
			key = k
		}
		if key == "" {
			t.Fatal("small initial view was not admitted")
		}
		held, oldNode := src.history.current(key), src.history.lru[key]
		budgetStore(&src.history, "unrelated\x00en", "board", "A", "x")
		f.update(t, "<wb:topic name='A'><wb:panel id='p1' title='plan'>"+strings.Repeat("large-body ", 4000)+"</wb:panel></wb:topic>")
		expected, ok := oracle.readTopicRequest(reg, "en", q)
		if !ok {
			t.Fatal("oracle oversized read failed")
		}
		builds, _, _ := historyProbe(src)
		entered, waiting, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var publish, waited atomic.Int32
		src.SetTopicHistoryObserver(func(stage string) {
			if stage == "topic-history-publish" && publish.Add(1) == 1 {
				close(entered)
				<-release
			}
			if stage == "topic-history-wait" && waited.Add(1) == 1 {
				close(waiting)
			}
		})
		var once sync.Once
		var wg sync.WaitGroup
		results := make(chan hydrationAnswer, 2)
		start := func() {
			wg.Add(1)
			go func() { defer wg.Done(); results <- read() }()
		}
		t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
		start()
		wstestutil.WaitSignal(t, "oversized leader reached publication", entered)
		start()
		wstestutil.WaitSignal(t, "waiter joined oversized flight", waiting)
		once.Do(func() { close(release) })
		wg.Wait()
		close(results)
		for answer := range results {
			if !answer.ok || !reflect.DeepEqual(answer.frags, expected) {
				t.Fatal("caller or flight waiter answer differs from uncapped render")
			}
		}
		budgetReleased(t, oldNode)
		budgetCheck(t, &src.history, "unrelated\x00en")
		if src.history.current(key) != nil || held == nil {
			t.Fatal("oversized request retained stale current view")
		}
		if b, _, _ := historyProbe(src); b != builds+1 {
			t.Fatalf("coalesced oversized builds=%d want=%d", b, builds+1)
		}
		if !read().ok {
			t.Fatal("subsequent oversized read failed")
		}
		if b, _, _ := historyProbe(src); b != builds+2 {
			t.Fatal("persistently oversized request did not rebuild")
		}
		budgetCheck(t, &src.history, "unrelated\x00en")
	}
}

func TestDashboardTopicHistoryBudgetConcurrent(t *testing.T) {
	m := &topicHistoryMemo{maxBytes: 16000}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			for i := 0; i < 80; i++ {
				key := fmt.Sprintf("s%d\x00en", (i+g)%5)
				budgetStore(m, key, "board", "A", strings.Repeat("x", (i%4)*2000))
				budgetHit(m, key, "board")
				if v := m.current(key); v != nil {
					// Read the published payload outside mu while other
					// writers evict and replace its former resident.
					if v.board != "board" || v.topics["A"].revision != "board" {
						t.Error("snapshot changed concurrently")
					}
				}
				m.forget(fmt.Sprintf("s%d", (i+g+1)%5))
			}
		}(g)
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all memo mutations completed", done)
	for i := 0; i < 5; i++ {
		m.forget(fmt.Sprintf("s%d", i))
	}
	budgetCheck(t, m)
}
