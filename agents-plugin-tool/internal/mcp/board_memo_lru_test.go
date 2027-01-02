package mcp

import (
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardMemoLRUEntriesAndJSONEntries(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>q one</wb:title></wb:add></wb:topic>`)

	// Populate both memos with the real "en" key. ReadPageBoardJSON requires
	// two calls to establish stampOK == true (the first call records the
	// baseline watch set; the second confirms it is stable).
	readPageOK(t, src, reg)
	if _, ok, err := src.ReadPageBoardJSON(reg, "en", nil); !ok || err != nil {
		t.Fatalf("first ReadPageBoardJSON failed: ok=%t err=%v", ok, err)
	}
	secondJSONPage, ok, err := src.ReadPageBoardJSON(reg, "en", nil)
	if !ok || err != nil || secondJSONPage.BoardProjection == nil {
		t.Fatalf("second ReadPageBoardJSON failed: ok=%t err=%v proj=%v", ok, err, secondJSONPage.BoardProjection)
	}

	// Capture keys and fill both maps to boardMemoMax with synthetic entries
	// whose lastUsed values are strictly ordered so "stale-00" is oldest and
	// "stale-01" is second oldest.
	var enKey, enJSONKey string
	src.boards.mu.Lock()
	for k := range src.boards.entries {
		enKey = k
	}
	for k := range src.boards.jsonEntries {
		enJSONKey = k
	}
	// Confirm stampOK == true on both entries so the subsequent lookup takes
	// the genuine cache-hit LRU promotion path instead of overwriting on miss.
	e := src.boards.entries[enKey]
	if !e.stampOK {
		src.boards.mu.Unlock()
		t.Fatal("expected entries[enKey].stampOK == true before LRU hit test")
	}
	e.lastUsed = 1
	src.boards.entries[enKey] = e
	je := src.boards.jsonEntries[enJSONKey]
	if !je.stampOK {
		src.boards.mu.Unlock()
		t.Fatal("expected jsonEntries[enJSONKey].stampOK == true after second ReadPageBoardJSON")
	}
	je.lastUsed = 1
	src.boards.jsonEntries[enJSONKey] = je

	for i := 0; i < boardMemoMax-1; i++ {
		k := fmt.Sprintf("stale-%02d\x00en", i)
		src.boards.entries[k] = boardMemoEntry{lastUsed: uint64(i + 2)}
		src.boards.jsonEntries[k] = boardJSONMemoEntry{lastUsed: uint64(i + 2)}
	}
	const seqFloor = uint64(boardMemoMax + 10)
	src.boards.accessSeq = seqFloor
	src.boards.mu.Unlock()

	// Cache hits must bump lastUsed on both entries and jsonEntries so
	// "stale-00" becomes the LRU eviction victim instead of the real "en" key.
	beforeRenders := boardRenders(src)
	readPageOK(t, src, reg)
	if boardRenders(src) != beforeRenders {
		t.Fatal("expected memo hit for en")
	}
	hitTiming := &wsdashboard.ServerTiming{}
	hitJSONPage, ok, err := src.ReadPageBoardJSON(reg, "en", hitTiming)
	if !ok || err != nil {
		t.Fatalf("expected json memo hit for en: ok=%t err=%v", ok, err)
	}
	if hitJSONPage.BoardProjection != secondJSONPage.BoardProjection {
		t.Fatal("ReadPageBoardJSON returned a new BoardProjection pointer instead of a memo hit")
	}
	var boardMetric string
	for _, metric := range strings.Split(hitTiming.String(), ", ") {
		if strings.HasPrefix(metric, "board;") {
			boardMetric = metric
		}
	}
	if !strings.HasSuffix(boardMetric, `;desc="hit"`) {
		t.Fatalf("expected board timing desc=\"hit\", got %q", hitTiming.String())
	}
	src.boards.mu.Lock()
	bumpedEntryUse := src.boards.entries[enKey].lastUsed
	bumpedJSONUse := src.boards.jsonEntries[enJSONKey].lastUsed
	src.boards.mu.Unlock()
	if bumpedEntryUse <= seqFloor {
		t.Fatalf("entries[enKey].lastUsed = %d, want > %d after cache hit", bumpedEntryUse, seqFloor)
	}
	if bumpedJSONUse <= seqFloor {
		t.Fatalf("jsonEntries[enJSONKey].lastUsed = %d, want > %d after cache hit", bumpedJSONUse, seqFloor)
	}

	// Inserting "ko" exceeds boardMemoMax: evicts "stale-00" and keeps "en" and "ko".
	if _, ok, err := src.ReadPageLang(reg, "ko"); !ok || err != nil {
		t.Fatalf("ReadPageLang(ko) failed: ok=%t err=%v", ok, err)
	}
	if _, ok, err := src.ReadPageBoardJSON(reg, "ko", nil); !ok || err != nil {
		t.Fatalf("ReadPageBoardJSON(ko) failed: ok=%t err=%v", ok, err)
	}

	src.boards.mu.Lock()
	defer src.boards.mu.Unlock()
	if got := len(src.boards.entries); got != boardMemoMax {
		t.Fatalf("entries len=%d, want %d", got, boardMemoMax)
	}
	if got := len(src.boards.jsonEntries); got != boardMemoMax {
		t.Fatalf("jsonEntries len=%d, want %d", got, boardMemoMax)
	}
	if _, ok := src.boards.entries["stale-00\x00en"]; ok {
		t.Fatal("entries did not evict oldest stale-00")
	}
	if _, ok := src.boards.jsonEntries["stale-00\x00en"]; ok {
		t.Fatal("jsonEntries did not evict oldest stale-00")
	}
	if _, ok := src.boards.entries[enKey]; !ok {
		t.Fatal("entries evicted recently hit en key")
	}
	if _, ok := src.boards.jsonEntries[enJSONKey]; !ok {
		t.Fatal("jsonEntries evicted recently hit en key")
	}
	if _, ok := src.boards.entries["stale-01\x00en"]; !ok {
		t.Fatal("entries evicted stale-01 instead of stale-00")
	}
	if _, ok := src.boards.jsonEntries["stale-01\x00en"]; !ok {
		t.Fatal("jsonEntries evicted stale-01 instead of stale-00")
	}

	// Deterministic tie-break on equal lastUsed picks lexicographically smallest key.
	tieMap := map[string]boardMemoEntry{
		"b": {lastUsed: 5},
		"a": {lastUsed: 5},
		"c": {lastUsed: 5},
	}
	evictOldestMemo(tieMap, func(e boardMemoEntry) uint64 { return e.lastUsed })
	if _, ok := tieMap["a"]; ok || len(tieMap) != 2 {
		t.Fatalf("tie-break did not evict smallest key 'a': %v", tieMap)
	}
}

func TestBoardMemoConcurrentHitBumpAndLRUEvictionRace(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>concurrent lru</wb:title></wb:add></wb:topic>`)

	// Warm "en" so both entries and jsonEntries have stampOK == true.
	readPageOK(t, src, reg)
	if _, ok, err := src.ReadPageBoardJSON(reg, "en", nil); !ok || err != nil {
		t.Fatalf("first ReadPageBoardJSON failed: ok=%t err=%v", ok, err)
	}
	if _, ok, err := src.ReadPageBoardJSON(reg, "en", nil); !ok || err != nil {
		t.Fatalf("second ReadPageBoardJSON failed: ok=%t err=%v", ok, err)
	}

	// Pre-fill both maps near boardMemoMax so concurrent language renders
	// immediately trigger LRU eviction while sibling goroutines hammer the
	// double-checked mutex hit-bump paths for "en".
	src.boards.mu.Lock()
	for i := 0; i < boardMemoMax-2; i++ {
		k := fmt.Sprintf("pad-%02d\x00en", i)
		src.boards.entries[k] = boardMemoEntry{lastUsed: uint64(i + 1)}
		src.boards.jsonEntries[k] = boardJSONMemoEntry{lastUsed: uint64(i + 1)}
	}
	src.boards.accessSeq = uint64(boardMemoMax + 5)
	src.boards.mu.Unlock()

	langs := []string{"ko", "ja", "fr", "de", "es", "it", "pt", "zh"}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan string, 16)

	// Hit-bump goroutines exercising dashboard_page.go:278-285 and dashboard_board_json.go:146-151.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for i := 0; i < 10; i++ {
				if _, ok, err := src.ReadPageLangTiming(reg, "en", nil); !ok || err != nil {
					errs <- fmt.Sprintf("hit html worker %d iter %d: ok=%t err=%v", id, i, ok, err)
					return
				}
				if _, ok, err := src.ReadPageBoardJSON(reg, "en", nil); !ok || err != nil {
					errs <- fmt.Sprintf("hit json worker %d iter %d: ok=%t err=%v", id, i, ok, err)
					return
				}
			}
		}(w)
	}

	// Eviction goroutines exercising dashboard_page.go:374-383 and dashboard_board_json.go:211-220.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for _, lang := range langs[id*2 : id*2+2] {
				if _, ok, err := src.ReadPageLang(reg, lang); !ok || err != nil {
					errs <- fmt.Sprintf("evict html worker %d lang %s: ok=%t err=%v", id, lang, ok, err)
					return
				}
				if _, ok, err := src.ReadPageBoardJSON(reg, lang, nil); !ok || err != nil {
					errs <- fmt.Sprintf("evict json worker %d lang %s: ok=%t err=%v", id, lang, ok, err)
					return
				}
			}
		}(w)
	}

	close(start)
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}

	src.boards.mu.Lock()
	defer src.boards.mu.Unlock()
	if got := len(src.boards.entries); got > boardMemoMax {
		t.Fatalf("entries len=%d exceeds boardMemoMax=%d", got, boardMemoMax)
	}
	if got := len(src.boards.jsonEntries); got > boardMemoMax {
		t.Fatalf("jsonEntries len=%d exceeds boardMemoMax=%d", got, boardMemoMax)
	}
}

func TestBoardNodeCacheDirectSizing(t *testing.T) {
	t.Parallel()

	var c boardNodeCache
	framed := wswhiteboard.NodeRender{
		Fragment: wswhiteboard.RenderedFragment{
			Hash: "h1",
			Kind: wswhiteboard.FragmentFramedDoc,
			HTML: "<div>frame</div>",
			Frame: &wswhiteboard.FramedDocSpec{
				Key:     "k1",
				Topic:   "topic-a",
				Entry:   "e1",
				Sandbox: "allow-scripts",
				Relay:   []string{"img1.png", "img2.png"},
			},
		},
	}
	watch := []string{"/a/b/img1.png", "/a/b/img2.png"}
	wantBytes := len("node-key") +
		len("h1") + len(wswhiteboard.FragmentFramedDoc) + len("<div>frame</div>") + 64 +
		len("k1") + len("topic-a") + len("e1") + len("allow-scripts") + 96 +
		len("img1.png") + 16 + len("img2.png") + 16 +
		256 +
		len(watch[0]) + 16 + len(watch[1]) + 16

	c.put("node-key", framed, watch)
	if c.bytes != wantBytes {
		t.Fatalf("c.bytes=%d, want %d", c.bytes, wantBytes)
	}

	// Verify eviction keeps bytes <= boardNodeCacheMaxBytes.
	for i := 0; i < 40; i++ {
		big := wswhiteboard.NodeRender{
			Fragment: wswhiteboard.RenderedFragment{
				Kind: wswhiteboard.FragmentNode,
				HTML: strings.Repeat("x", 1<<20),
			},
		}
		c.put(fmt.Sprintf("big-%d", i), big, nil)
		if c.bytes > boardNodeCacheMaxBytes || len(c.entries) > boardNodeCacheMaxEntries {
			t.Fatalf("cap exceeded at i=%d: bytes=%d entries=%d", i, c.bytes, len(c.entries))
		}
	}
	if _, _, ok := c.get("node-key"); ok {
		t.Fatal("small old entry survived byte-cap churn")
	}

	// Oversized single entry is dropped without evicting existing entries.
	small := wswhiteboard.NodeRender{Fragment: wswhiteboard.RenderedFragment{Kind: "node", HTML: "keep"}}
	var c2 boardNodeCache
	c2.put("keep", small, nil)
	oversized := wswhiteboard.NodeRender{Fragment: wswhiteboard.RenderedFragment{Kind: "node", HTML: strings.Repeat("z", boardNodeCacheMaxBytes+1)}}
	c2.put("huge", oversized, nil)
	if _, _, ok := c2.get("keep"); !ok {
		t.Fatal("oversized insert evicted existing entry")
	}
	if _, _, ok := c2.get("huge"); ok {
		t.Fatal("oversized entry was cached")
	}
}

func TestBoardMemoStreamingHashInvalidation(t *testing.T) {
	origAlive := markerAlive
	alive := true
	markerAlive = func(int) bool { return alive }
	t.Cleanup(func() { markerAlive = origAlive })

	emptyInstr := ""
	nonEmptyInstr := "do step"
	baseRecord := func() sessionRecord {
		return sessionRecord{
			Todos: []todoItem{
				{Key: "s1", Title: "First", Status: todoWip, Instruction: nil},
			},
			Agenda: map[string]json.RawMessage{
				"b": json.RawMessage(`{"n":2}`),
				"a": json.RawMessage(`{"n":1}`),
			},
		}
	}
	baseReasked := map[int]int64{10: 100, 2: 200}
	marker := wsmailbox.ListeningMarker{PID: 1234}

	ref := boardMemoSharedBaseWithMarker(baseRecord(), "en", baseReasked, "replies-1", marker, true)

	// Determinism: Agenda and reasked map order independence.
	reordered := baseRecord()
	reordered.Agenda = map[string]json.RawMessage{
		"a": json.RawMessage(`{"n":1}`),
		"b": json.RawMessage(`{"n":2}`),
	}
	if got := boardMemoSharedBaseWithMarker(reordered, "en", map[int]int64{2: 200, 10: 100}, "replies-1", marker, true); got != ref {
		t.Fatalf("hash depended on map iteration order: %s != %s", got, ref)
	}

	// Empty vs nil Instruction must differ.
	withEmptyInstr := baseRecord()
	withEmptyInstr.Todos[0].Instruction = &emptyInstr
	if got := boardMemoSharedBaseWithMarker(withEmptyInstr, "en", baseReasked, "replies-1", marker, true); got == ref {
		t.Fatal("nil vs empty Instruction produced same hash")
	}

	// Empty vs non-empty Instruction must differ.
	withInstr := baseRecord()
	withInstr.Todos[0].Instruction = &nonEmptyInstr
	if got := boardMemoSharedBaseWithMarker(withInstr, "en", baseReasked, "replies-1", marker, true); got == boardMemoSharedBaseWithMarker(withEmptyInstr, "en", baseReasked, "replies-1", marker, true) {
		t.Fatal("empty vs non-empty Instruction produced same hash")
	}

	// Todo key/title/status changes must invalidate.
	todoChanged := baseRecord()
	todoChanged.Todos[0].Status = todoDone
	if got := boardMemoSharedBaseWithMarker(todoChanged, "en", baseReasked, "replies-1", marker, true); got == ref {
		t.Fatal("Todo status change did not invalidate hash")
	}

	// Agenda value change must invalidate.
	agendaChanged := baseRecord()
	agendaChanged.Agenda["a"] = json.RawMessage(`{"n":9}`)
	if got := boardMemoSharedBaseWithMarker(agendaChanged, "en", baseReasked, "replies-1", marker, true); got == ref {
		t.Fatal("Agenda value change did not invalidate hash")
	}

	// Agenda key change must invalidate.
	agendaKeyChanged := baseRecord()
	delete(agendaKeyChanged.Agenda, "a")
	agendaKeyChanged.Agenda["c"] = json.RawMessage(`{"n":1}`)
	if got := boardMemoSharedBaseWithMarker(agendaKeyChanged, "en", baseReasked, "replies-1", marker, true); got == ref {
		t.Fatal("Agenda key change did not invalidate hash")
	}

	// Reasked value and key changes must invalidate.
	if got := boardMemoSharedBaseWithMarker(baseRecord(), "en", map[int]int64{2: 200, 10: 101}, "replies-1", marker, true); got == ref {
		t.Fatal("reasked value change did not invalidate hash")
	}
	if got := boardMemoSharedBaseWithMarker(baseRecord(), "en", map[int]int64{2: 200, 11: 100}, "replies-1", marker, true); got == ref {
		t.Fatal("reasked key change did not invalidate hash")
	}

	// Lang, replies, marker presence, marker PID, and liveness must invalidate.
	if boardMemoSharedBaseWithMarker(baseRecord(), "ko", baseReasked, "replies-1", marker, true) == ref {
		t.Fatal("lang change did not invalidate hash")
	}
	if boardMemoSharedBaseWithMarker(baseRecord(), "en", baseReasked, "replies-2", marker, true) == ref {
		t.Fatal("replies change did not invalidate hash")
	}
	if boardMemoSharedBaseWithMarker(baseRecord(), "en", baseReasked, "replies-1", marker, false) == ref {
		t.Fatal("hasMarker change did not invalidate hash")
	}
	if boardMemoSharedBaseWithMarker(baseRecord(), "en", baseReasked, "replies-1", wsmailbox.ListeningMarker{PID: 5678}, true) == ref {
		t.Fatal("marker PID change did not invalidate hash")
	}
	alive = false
	if boardMemoSharedBaseWithMarker(baseRecord(), "en", baseReasked, "replies-1", marker, true) == ref {
		t.Fatal("marker liveness change did not invalidate hash")
	}
	alive = true

	// Empty Agenda/reasked/Todos parity.
	emptyRec := sessionRecord{}
	emptyHash := boardMemoSharedBaseWithMarker(emptyRec, "en", nil, "", marker, false)
	emptyNonNil := sessionRecord{Todos: []todoItem{}, Agenda: map[string]json.RawMessage{}}
	if got := boardMemoSharedBaseWithMarker(emptyNonNil, "en", map[int]int64{}, "", marker, false); got != emptyHash {
		t.Fatal("empty nil vs initialized collections differed unexpectedly")
	}

	// boardMemoBaseWithMarker vs boardMemoSharedBaseWithMarker separation:
	// boardStampedTopics and boardHeld change base without changing sharedBase.
	rec1 := baseRecord()
	rec1.Whiteboard = &wswhiteboard.State{Seq: 1}
	rec1.boardHeld = []int{1}
	rec1.boardStampedTopics = []string{"a"}
	rec2 := baseRecord()
	rec2.Whiteboard = &wswhiteboard.State{Seq: 1}
	rec2.boardHeld = []int{1, 2}
	rec2.boardStampedTopics = []string{"a", "b"}
	s1 := boardMemoSharedBaseWithMarker(rec1, "en", baseReasked, "r", marker, true)
	s2 := boardMemoSharedBaseWithMarker(rec2, "en", baseReasked, "r", marker, true)
	if s1 != s2 {
		t.Fatal("boardHeld/boardStampedTopics leaked into boardMemoSharedBaseWithMarker")
	}
	b1 := boardMemoBaseWithMarker(rec1, "en", baseReasked, "r", marker, true)
	b2 := boardMemoBaseWithMarker(rec2, "en", baseReasked, "r", marker, true)
	if b1 == b2 {
		t.Fatal("boardHeld/boardStampedTopics did not invalidate boardMemoBaseWithMarker")
	}
	if b1 != boardMemoBaseFromShared(s1, rec1) {
		t.Fatal("boardMemoBaseWithMarker did not match boardMemoBaseFromShared")
	}
}

func TestBoardMemoServedClosedTopicsParity(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}

	var commands strings.Builder
	for i := 1; i <= wswhiteboard.ClosedCap+6; i++ {
		fmt.Fprintf(&commands,
			`<wb:topic name="c%02d"><wb:panel name="summary" title="Summary %d">Panel body %d</wb:panel><wb:add class="technical"><wb:title>Question %d</wb:title></wb:add></wb:topic><wb:answer id="%d" value="ok">done %d</wb:answer><wb:topic name="c%02d"><wb:close result="Finished %d."/></wb:topic>`,
			i, i, i, i, i, i, i, i,
		)
	}
	commands.WriteString(`<wb:topic name="open"><wb:panel name="design" title="Design">Open body</wb:panel><wb:add class="technical"><wb:title>Active</wb:title></wb:add></wb:topic>`)
	f.update(t, commands.String())

	htmlPage, ok, err := src.ReadPageLang(reg, "en")
	if err != nil || !ok {
		t.Fatalf("ReadPageLang failed: ok=%t err=%v", ok, err)
	}
	jsonPage, ok, err := src.ReadPageBoardJSON(reg, "en", nil)
	if err != nil || !ok || jsonPage.BoardProjection == nil {
		t.Fatalf("ReadPageBoardJSON failed: ok=%t err=%v", ok, err)
	}
	gotJSON := string(wswhiteboard.ThemeFrames(template.HTML(jsonPage.BoardProjection.AssembleBoardHTML()), ""))
	wantHTML := string(pageBoardHTML(htmlPage))
	if gotJSON != wantHTML {
		i := 0
		for i < len(gotJSON) && i < len(wantHTML) && gotJSON[i] == wantHTML[i] {
			i++
		}
		t.Fatalf("HTML vs JSON board differ at %d (len %d/%d): got=%q want=%q",
			i, len(gotJSON), len(wantHTML),
			gotJSON[max(0, i-40):min(len(gotJSON), i+120)],
			wantHTML[max(0, i-40):min(len(wantHTML), i+120)],
		)
	}
	if htmlPage.Board.Panels != jsonPage.Board.Panels {
		t.Fatal("rendered panels differ between HTML and JSON paths")
	}

	closed, ok := src.ReadClosedTopics(reg, "en", wswhiteboard.ClosedCap, 6)
	if !ok || len(closed) == 0 {
		t.Fatalf("ReadClosedTopics failed: ok=%t len=%d", ok, len(closed))
	}
	if !strings.Contains(string(closed), "c01") || !strings.Contains(string(closed), "Summary 1") {
		t.Fatalf("ReadClosedTopics missing oldest deferred topic content: len=%d", len(closed))
	}
}

func BenchmarkBoardNodeCachePut(b *testing.B) {
	var c boardNodeCache
	value := wswhiteboard.NodeRender{
		Fragment: wswhiteboard.RenderedFragment{
			Hash: "0123456789abcdef0123456789abcdef",
			Kind: wswhiteboard.FragmentFramedDoc,
			HTML: strings.Repeat("<p>whiteboard node content</p>", 8),
			Frame: &wswhiteboard.FramedDocSpec{
				Key:     "frame-key-1",
				Topic:   "topic-alpha",
				Entry:   "e42",
				Sandbox: "allow-scripts",
				Relay:   []string{"assets/a.png", "assets/b.png"},
			},
		},
		Mermaid: true,
	}
	watch := []string{"/repo/assets/a.png", "/repo/assets/b.png"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.put("bench-key", value, watch)
	}
}

func BenchmarkBoardMemoSharedBaseWithMarker(b *testing.B) {
	origAlive := markerAlive
	markerAlive = func(int) bool { return true }
	b.Cleanup(func() { markerAlive = origAlive })

	instr := "Follow the playbook carefully."
	rec := sessionRecord{
		Todos: []todoItem{
			{Key: "step-1", Title: "Read files", Status: todoDone, Instruction: &instr},
			{Key: "step-2", Title: "Edit code", Status: todoWip},
			{Key: "step-3", Title: "Run tests", Status: todoPending},
		},
		Agenda: map[string]json.RawMessage{
			"scope": json.RawMessage(`{"mode":"implement","branch":"impl/develop/test"}`),
			"plan":  json.RawMessage(`{"steps":3,"ready":true}`),
		},
	}
	reasked := map[int]int64{1: 1000, 12: 1200, 3: 1300}
	marker := wsmailbox.ListeningMarker{PID: 4242}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = boardMemoSharedBaseWithMarker(rec, "en", reasked, "replies-print", marker, true)
	}
}
