package wsdashboard

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"net/http"
	"os"
	"path/filepath"
)

func TestRailOpenAsksInbox(t *testing.T) {
	for _, drained := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "sent"}[drained], func(t *testing.T) {
			dir := wsinbox.Dir(t.TempDir())
			c := newEntryFiles()
			s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "19 44 45 46 51 70", CountPolicy: 6}
			entry := wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "44", Answer: "ok"}, {ID: "45", Answer: "ok"}, {ID: "46", Answer: "ok"}, {ID: "51", Answer: "ok"}, {ID: "19", Note: "note"}, {ID: "99", Answer: "ok"}}, Topics: []wsinbox.TopicNote{{Topic: "topic", Note: "comment"}}}
			block := wsinbox.AnswerBlock(entry.Chips, entry.Topics)
			if !strings.Contains(block, "44..46,51,99=ok") || !strings.Contains(block, "19=^note") {
				t.Fatalf("answer serialization: %s", block)
			}
			name, _, err := wsinbox.Send(dir, entry, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if drained {
				if _, err := wsinbox.Drain(dir); err != nil {
					t.Fatal(err)
				}
			}
			got := c.railOpenAsks(s, dir)
			if got.OpenAskIDs != "70" || got.CountPolicy != 1 {
				t.Fatalf("filtered: %+v", got)
			}
			if s.OpenAskIDs != "19 44 45 46 51 70" || s.CountPolicy != 6 {
				t.Fatal("canonical session changed")
			}
			beforeHeld, beforeDrained := c.heldReads, c.drainedLists
			beforeIO := wsstate.FileIOCounters()["file_io_total"]
			var wg sync.WaitGroup
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); c.railOpenAsks(s, dir) }()
			}
			wg.Wait()
			if after := wsstate.FileIOCounters()["file_io_total"]; after != beforeIO {
				t.Fatalf("steady sweep file ops: %d", after-beforeIO)
			}
			if c.heldReads != beforeHeld || c.drainedLists != beforeDrained {
				t.Fatal("steady sweep read inbox again")
			}
			other := wsinbox.Dir(t.TempDir())
			if _, _, err := wsinbox.Send(other, wsinbox.Entry{Parts: []string{"unrelated session"}}, time.Now()); err != nil {
				t.Fatal(err)
			}
			c.railOpenAsks(s, dir)
			if c.heldReads != beforeHeld || c.drainedLists != beforeDrained {
				t.Fatal("another session invalidated this inbox")
			}
			s.OpenAskIDs += " 71"
			s.CountPolicy++
			if got := c.railOpenAsks(s, dir); got.OpenAskIDs != "70 71" {
				t.Fatalf("new ask: %+v", got)
			}
			if !drained {
				if _, err := wsinbox.Cancel(dir, name); err != nil {
					t.Fatal(err)
				}
				if got := c.railOpenAsks(s, dir); got.OpenAskIDs != s.OpenAskIDs {
					t.Fatalf("cancel: %+v", got)
				}
			}
			c.drop(s.ReplyID)
			if len(c.railAnswers) != 0 {
				t.Fatal("session cache retained")
			}
		})
	}
}

func TestRailOpenAsksEmptySkipsInbox(t *testing.T) {
	c := newEntryFiles()
	c.railOpenAsks(Session{}, "must-not-read")
	if c.heldReads != 0 || c.drainedLists != 0 || len(c.railAnswers) != 0 {
		t.Fatal("empty asks read inbox")
	}
}

func TestRailOpenAsksTopicAndNonMatching(t *testing.T) {
	dir := wsinbox.Dir(t.TempDir())
	_, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "99", Answer: "ok"}}, Topics: []wsinbox.TopicNote{{Topic: "topic", Note: "comment"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "1 2", CountPolicy: 2}
	if got := newEntryFiles().railOpenAsks(s, dir); got.OpenAskIDs != s.OpenAskIDs || got.CountPolicy != 2 {
		t.Fatalf("unrelated: %+v", got)
	}
}

func TestRailOpenAsksReaskSettledAndBoardHolds(t *testing.T) {
	dir := wsinbox.Dir(t.TempDir())
	c := newEntryFiles()
	_, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: "ok", SentAt: 100}, {ID: "2", Note: "note", SentAt: 100}}}, time.UnixMilli(100))
	if err != nil {
		t.Fatal(err)
	}
	s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "1 2 3", CountPolicy: 2}
	ctx := railAskContext{held: map[int]bool{3: true}}
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "3" || got.CountPolicy != 0 {
		t.Fatalf("mixed board hold: %+v", got)
	}
	ctx.reasked = map[int]int64{1: 200}
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "1 3" || got.CountPolicy != 1 {
		t.Fatalf("reask: %+v", got)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	ctx.settled = 200
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "1 2 3" || got.CountPolicy != 2 {
		t.Fatalf("settled note: %+v", got)
	}
}

func TestRailOpenAsksLiveSubmitProjection(t *testing.T) {
	b := newTestBoardDB(t, `<wb:topic name="design"><wb:add class="policy"><wb:title>Choose</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
	d, base, _ := startHoldDaemonFixture(t, map[string]*wswhiteboard.BoardDB{"sessone": b})
	writeSnapshot(t, d.dir, "sessone", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000})
	d.invalidateSnapshot("sessone")
	pages := d.pagesIn("en")
	src := d.railSource(pages, "en", "")
	page := d.cache.acquire(src.key)
	defer d.cache.release(src.key, page)
	first, _ := d.cache.get(page, src, false)
	if !strings.Contains(string(first.regions[regionRail].HTML), `data-asks="1"`) {
		t.Fatal("initial ask absent")
	}
	if code, _, raw := postJSON(t, base+"/s/sessone/message", base, `{"chips":[{"id":"1","answer":"a"}]}`); code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	second, _ := d.cache.get(page, src, false)
	html := string(second.regions[regionRail].HTML)
	if second.regions[regionRail].Hash == first.regions[regionRail].Hash || strings.Contains(html, `class="qbn"`) || strings.Contains(html, `data-asks="1"`) || strings.Contains(html, `class="chip policy"`) || strings.Contains(html, `class="rhc-metric asks"`) {
		t.Fatalf("answer did not update rail: %s", html)
	}
	canonical, _ := d.index.Session("sessone")
	if canonical.OpenAskIDs != "1" || canonical.CountPolicy != 1 {
		t.Fatalf("canonical changed: %+v", canonical)
	}
}

// An invalid entry deterministically exercises the same skipped-read path as
// transient access errors on every platform. Repair it in place without any
// inbox operation, name change, or generation invalidation.
func TestRailOpenAsksPartialReadRecovery(t *testing.T) {
	for _, kind := range []string{"held", "drained", "claimed"} {
		t.Run(kind, func(t *testing.T) {
			dir := wsinbox.Dir(t.TempDir())
			now := time.Now()
			name, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: "ok"}}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "2", Answer: "ok"}}}, now); err != nil {
				t.Fatal(err)
			}
			folder := dir
			switch kind {
			case "drained":
				if _, err := wsinbox.Drain(dir); err != nil {
					t.Fatal(err)
				}
				folder = wsinbox.DrainedDir(dir)
			case "claimed":
				records, err := wsinbox.Held(dir)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := wsinbox.ClaimInputs(dir, records); err != nil {
					t.Fatal(err)
				}
				folder = wsinbox.ClaimDir(dir)
			}
			path := filepath.Join(folder, name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			revision := wsinbox.Revision(dir)
			c := newEntryFiles()
			s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "1 2", CountPolicy: 2}
			if got := c.railOpenAsks(s, dir); got.OpenAskIDs != "1" || got.CountPolicy != 1 {
				t.Fatalf("partial entries not usable: %+v", got)
			}
			if _, ok := c.railAnswers[s.ReplyID]; ok {
				t.Fatal("partial generation published")
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if wsinbox.Revision(dir) != revision {
				t.Fatal("repair changed inbox generation")
			}
			if got := c.railOpenAsks(s, dir); got.OpenAskIDs != "" || got.CountPolicy != 0 {
				t.Fatalf("recovery missed answer: %+v", got)
			}
			if _, ok := c.railAnswers[s.ReplyID]; !ok {
				t.Fatal("complete generation not published")
			}
			before := wsstate.FileIOCounters()["file_io_total"]
			for i := 0; i < 10; i++ {
				c.railOpenAsks(s, dir)
			}
			if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
				t.Fatalf("warm recovery file ops: %d", after-before)
			}
		})
	}
}

func TestRailOpenAsksEmptyInboxCache(t *testing.T) {
	dir := wsinbox.Dir(t.TempDir())
	c := newEntryFiles()
	s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "1", CountPolicy: 1}
	c.railOpenAsks(s, dir)
	if _, ok := c.railAnswers[s.ReplyID]; !ok {
		t.Fatal("empty inbox not cached")
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	c.railOpenAsks(s, dir)
	if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
		t.Fatalf("empty inbox warm file ops: %d", after-before)
	}
}
