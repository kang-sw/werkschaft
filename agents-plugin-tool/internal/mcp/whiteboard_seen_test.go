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

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type whiteboardCompactionCounter struct{ count atomic.Int64 }

func (c *whiteboardCompactionCounter) CompactionCount(string) (int, bool) {
	return int(c.count.Load()), true
}

const staleAskPanel = `<wb:topic name="t"><wb:panel recap="progress">progress</wb:panel></wb:topic>`
const staleAskSeed = `<wb:topic name="t"><wb:add class="technical"><wb:title>First ask</wb:title></wb:add><wb:add class="technical"><wb:title>Second ask</wb:title></wb:add></wb:topic>`

func staleAskLine(t *testing.T, text string) string {
	t.Helper()
	line := ""
	for _, s := range strings.Split(text, "\n") {
		if strings.Contains(s, "already had open asks before this edit") {
			if line != "" {
				t.Fatalf("duplicate reminder: %s", text)
			}
			line = s
		}
	}
	if line == "" {
		t.Fatalf("missing reminder: %s", text)
	}
	if strings.Count(text, whiteboardAppliedInfo) != 1 || !strings.HasSuffix(text, whiteboardAppliedInfo+"\n") {
		t.Fatalf("final applied contract: %s", text)
	}
	return line
}

func TestWhiteboardStaleAsksCompactionEpoch(t *testing.T) {
	f := newWhiteboardFixture(t)
	epoch := &whiteboardCompactionCounter{}
	f.s.whiteboardSeen = NewWhiteboardSeen(epoch)
	f.update(t, staleAskSeed)
	ids := `info: topic t already had open asks before this edit: (01), (02) — if any are now stale, patch or supersede them.`
	titled := `info: topic t already had open asks before this edit: (01) "First ask", (02) "Second ask" — if any are now stale, patch or supersede them.`
	if got := staleAskLine(t, f.update(t, staleAskPanel)); got != ids {
		t.Fatalf("after add: %s", got)
	}
	epoch.count.Store(1)
	if got := staleAskLine(t, f.update(t, staleAskPanel)); got != titled {
		t.Fatalf("after compaction: %s", got)
	}
	if got := staleAskLine(t, f.update(t, staleAskPanel)); got != ids {
		t.Fatalf("second edit: %s", got)
	}
	// Replacing a connection keeps daemon-owned memory.
	next := NewServerWithOptions(ServerOptions{Root: f.root, BoardOwner: true, Boards: f.s.sessions.boards, WhiteboardSeen: f.s.whiteboardSeen})
	t.Cleanup(next.Close)
	f.s = next
	if got := staleAskLine(t, f.update(t, staleAskPanel)); got != ids {
		t.Fatalf("new connection: %s", got)
	}
}

func TestWhiteboardStaleAsksExternalColdAndQuery(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"none", "item", "topics", "discovery", "invalid"} {
		t.Run(query, func(t *testing.T) {
			f := newParallelWhiteboardFixture(t)
			f.update(t, staleAskSeed)
			// Simulate a cold process seeing a board populated by an earlier daemon.
			f.s.whiteboardSeen = NewWhiteboardSeen(nil)
			if query != "none" {
				payload := map[string]any{}
				switch query {
				case "item":
					payload["id"] = 1
				case "topics":
					payload["topic"] = "t"
					payload["depth"] = "topics"
				case "invalid":
					payload["depth"] = "invalid"
				}
				response := f.call(t, "whiteboard.query", map[string]any{"payload": payload})
				if isToolError(response) != (query == "invalid") {
					t.Fatalf("query: %s", response)
				}
			}
			got := staleAskLine(t, f.update(t, staleAskPanel))
			first := `(01) "First ask"`
			if query == "item" {
				first = "(01)"
			}
			if !strings.Contains(got, first+`, (02) "Second ask"`) {
				t.Fatalf("first edit: %s", got)
			}
			got = staleAskLine(t, f.update(t, staleAskPanel))
			if !strings.Contains(got, "(01), (02) —") {
				t.Fatalf("second edit: %s", got)
			}
		})
	}
}

func TestWhiteboardStaleAsksTouchedItemsSeen(t *testing.T) {
	t.Parallel()
	for _, command := range []string{
		`<wb:patch id="1" status="open"/>`,
		`<wb:answer id="1" value="yes">yes</wb:answer><wb:patch id="1" status="open"/>`,
	} {
		f := newParallelWhiteboardFixture(t)
		f.update(t, staleAskSeed)
		epoch := &whiteboardCompactionCounter{}
		epoch.count.Store(1)
		f.s.whiteboardSeen = NewWhiteboardSeen(epoch)
		got := staleAskLine(t, f.update(t, staleAskPanel+command))
		if strings.Contains(got, "(01)") || !strings.Contains(got, `(02) "Second ask"`) {
			t.Fatalf("touched excluded: %s", got)
		}
		got = staleAskLine(t, f.update(t, staleAskPanel))
		if !strings.Contains(got, "(01), (02) —") {
			t.Fatalf("touch wasn't seen: %s", got)
		}
	}
}

func TestWhiteboardStaleAsksRefusedAndPartialBatches(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, staleAskSeed)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	for _, command := range []string{`<wb:patch id="1" status="invalid"/>`, staleAskPanel + `<wb:patch id="1" status="invalid"/>`, staleAskPanel + `<wb:topic`} {
		response := f.call(t, "whiteboard.update", map[string]any{"commands": command})
		if !isToolError(response) || strings.Contains(toolText(t, response), "already had open asks") {
			t.Fatalf("failed batch reminder: %s", response)
		}
	}
	got := staleAskLine(t, f.update(t, staleAskPanel))
	if !strings.Contains(got, `(01) "First ask", (02) "Second ask"`) {
		t.Fatalf("failed batch marked seen: %s", got)
	}
}

func TestWhiteboardStaleAsksTitleFormattingAndOrder(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	title := "  漢\t字\n" + strings.Repeat("猫", 65)
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>`+title+`</wb:title></wb:add><wb:state value="implementing" owner="w" eta_minutes="30"/></wb:topic>`)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	text := f.update(t, staleAskPanel+`<wb:topic name="t"><wb:state value="waiting"/></wb:topic>`)
	got := staleAskLine(t, text)
	want := `(01) "漢 字 ` + strings.Repeat("猫", 56) + `…"`
	if !strings.Contains(got, want) {
		t.Fatalf("title=%s want=%s", got, want)
	}
	if strings.Index(text, "waiting_without_implementing") > strings.Index(text, "already had open asks") || !strings.Contains(text, "waiting_without_implementing") {
		t.Fatalf("info order: %s", text)
	}
}

func TestWhiteboardSeenBoundsEpochConcurrencyZeroIO(t *testing.T) {
	epoch := &whiteboardCompactionCounter{}
	tracker := NewWhiteboardSeen(epoch)
	asks := []wswhiteboard.TopicOpenAsks{{Topic: "t", Items: []wswhiteboard.OpenAsk{{ID: 1, Title: "Ask"}}}}
	before := wsstate.FileIOCounters()
	tracker.observe("key", []int{1})
	epoch.count.Store(1)
	var wg sync.WaitGroup
	var titled atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if strings.Contains(tracker.remind("key", asks), `"Ask"`) {
				titled.Add(1)
			}
		}()
	}
	wg.Wait()
	if titled.Load() != 1 {
		t.Fatalf("titles emitted %d times", titled.Load())
	}
	// A stale read of the epoch must not reset current visibility.
	epoch.count.Store(0)
	if strings.Contains(tracker.remind("key", asks), `"Ask"`) {
		t.Fatal("regressing epoch reset visibility")
	}
	for i := 1; i <= whiteboardSeenItemCap+100; i++ {
		tracker.observe("key", []int{i})
	}
	if len(tracker.sessions["key"].seen) > whiteboardSeenItemCap {
		t.Fatal("unbounded items")
	}
	for i := 0; i <= whiteboardSeenSessionCap; i++ {
		tracker.observe(fmt.Sprint(i), []int{1})
	}
	if len(tracker.sessions) > whiteboardSeenSessionCap {
		t.Fatal("unbounded sessions")
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("tracker performed file I/O: before=%v after=%v", before, after)
	}
	t.Log("tracker observe/remind, epoch reset, concurrent calls and eviction: 0 additional instrumented file operations")
}

func TestWhiteboardStaleAsksSubleadQueryIsolation(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	epoch := &whiteboardCompactionCounter{}
	f.s.whiteboardSeen = NewWhiteboardSeen(epoch)
	f.update(t, staleAskSeed)
	epoch.count.Store(1)
	sub := mintSublead(t, f.s, f.root, f.key, "reviewer")
	response := f.call(t, "whiteboard.query", map[string]any{"session_key": sub, "payload": map[string]any{"id": 1}})
	if isToolError(response) || !strings.Contains(toolText(t, response), "First ask") {
		t.Fatalf("sub-lead query: %s", response)
	}
	response = f.call(t, "whiteboard.update", map[string]any{"session_key": sub, "commands": staleAskPanel})
	if isToolError(response) || strings.Contains(toolText(t, response), "already had open asks") {
		t.Fatalf("sub-lead status: %s", response)
	}
	line := staleAskLine(t, f.update(t, staleAskPanel))
	if !strings.Contains(line, `(01) "First ask", (02) "Second ask"`) {
		t.Fatalf("sub-lead consumed lead visibility: %s", line)
	}
}

func TestWhiteboardStaleAsksLoadResetsVisibility(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	f.update(t, staleAskSeed)
	other, err := f.s.sessions.mint(f.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	response := f.call(t, "whiteboard.update", map[string]any{"session_key": other, "commands": `<wb:topic name="t"><wb:add class="technical"><wb:title>Different ask</wb:title></wb:add></wb:topic>`})
	if isToolError(response) {
		t.Fatal(response)
	}
	path := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(path, exportTestWhiteboard(t, f, other), 0600); err != nil {
		t.Fatal(err)
	}
	response = f.call(t, "whiteboard.load", map[string]any{"path": path})
	if isToolError(response) {
		t.Fatal(response)
	}
	line := staleAskLine(t, f.update(t, staleAskPanel))
	if !strings.Contains(line, `(01) "Different ask"`) {
		t.Fatalf("load reused old visibility: %s", line)
	}
}

func TestWhiteboardStaleAsksPlainTitle(t *testing.T) {
	t.Parallel()

	tracker := NewWhiteboardSeen(nil)
	asks := []wswhiteboard.TopicOpenAsks{{Topic: "topic-stem", Items: []wswhiteboard.OpenAsk{{ID: 1, Title: "<b>First</b><br> ask"}}}}
	text := tracker.remind("plain-title", asks)
	if !strings.Contains(text, `topic topic-stem already had open asks before this edit: (01) "First ask"`) {
		t.Fatal(text)
	}
}

func TestWhiteboardQueryByteCapOnlyMarksPrintedTitlesSeen(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, staleAskSeed)
	f.update(t, `<wb:patch id="1"><wb:title>`+strings.Repeat("Large first ask ", 200)+`</wb:title></wb:patch>`)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	response := f.call(t, "whiteboard.query", map[string]any{"topic": "t", "depth": "items", "max_bytes": 1024})
	text := toolText(t, response)
	if isToolError(response) || len(text) > 1024 || !strings.Contains(text, "truncated:") || strings.Contains(text, "Second ask") {
		t.Fatalf("capped query: %s", text)
	}
	line := staleAskLine(t, f.update(t, staleAskPanel))
	// Even the first title is incomplete, so neither item was seen.
	if !strings.Contains(line, `(01) "Large first ask`) || !strings.Contains(line, `(02) "Second ask"`) {
		t.Fatalf("unprinted titles marked seen: %s", line)
	}
}

func TestWhiteboardQueryPageOnlyMarksPrintedItemsSeen(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, staleAskSeed)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	response := f.call(t, "whiteboard.query", map[string]any{"topic": "t", "offset": 1, "limit": 1, "max_bytes": 1024})
	text := toolText(t, response)
	if isToolError(response) || !strings.Contains(text, "showing 2-2 of 2") || strings.Contains(text, "First ask") || !strings.Contains(text, "Second ask") {
		t.Fatalf("flat page: %s", text)
	}
	line := staleAskLine(t, f.update(t, staleAskPanel))
	if !strings.Contains(line, `(01) "First ask", (02) —`) {
		t.Fatalf("page visibility: %s", line)
	}
}

// holdBoardItems places user holds on the fixture board's open items.
func (f *whiteboardFixture) holdBoardItems(t *testing.T, ids ...int) {
	t.Helper()
	if err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return fmt.Errorf("fixture has no board")
		}
		_, _, err := slot.board.SetHolds(ids, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// User-held asks are deferred by the user: the stale-ask reminder never
// names them, and a topic whose open asks are all held is not reminded.
func TestWhiteboardStaleAsksSkipHeldItems(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, staleAskSeed)
	f.holdBoardItems(t, 1)
	if got := staleAskLine(t, f.update(t, staleAskPanel)); strings.Contains(got, "(01)") || !strings.Contains(got, "edit: (02) —") {
		t.Fatalf("held ask in reminder: %s", got)
	}
	f.holdBoardItems(t, 2)
	if text := f.update(t, staleAskPanel); strings.Contains(text, "already had open asks before this edit") {
		t.Fatalf("all-held topic reminded:\n%s", text)
	}
}
