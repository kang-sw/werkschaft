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
	"io"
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
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "3" || got.CountPolicy != 0 || got.OpenUnheldAskIDs != "" {
		t.Fatalf("mixed board hold: %+v", got)
	}
	ctx.reasked = map[int]int64{1: 200}
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "1 3" || got.CountPolicy != 1 || got.OpenUnheldAskIDs != "1" {
		t.Fatalf("reask: %+v", got)
	}
	if _, err := wsinbox.Drain(dir); err != nil {
		t.Fatal(err)
	}
	ctx.settled = 200
	if got := c.railOpenAsks(s, dir, ctx); got.OpenAskIDs != "1 2 3" || got.CountPolicy != 2 || got.OpenUnheldAskIDs != "1 2" {
		t.Fatalf("settled note: %+v", got)
	}
}

// OpenUnheldAskIDs loses answered IDs like OpenAskIDs; fresh board holds
// recompute it from the kept raw IDs, and data-unheld-asks renders beside the
// unchanged raw data-asks whenever the two differ.
func TestRailOpenAsksUnheldProjection(t *testing.T) {
	dir := wsinbox.Dir(t.TempDir())
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: "ok", SentAt: 100}}}, time.UnixMilli(100)); err != nil {
		t.Fatal(err)
	}
	c := newEntryFiles()
	s := Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "1 2 3", OpenUnheldAskIDs: "1 2", CountPolicy: 2, CountUnheldAcks: 1, OpenAckIDs: "4"}
	if got := c.railOpenAsks(s, dir); got.OpenAskIDs != "2 3" || got.OpenUnheldAskIDs != "2" {
		t.Fatalf("session projection: %+v", got)
	}
	// A withheld (hydrated) projection is rebuilt from fresh board holds.
	s.OpenUnheldAskIDs = ""
	got := c.railOpenAsks(s, dir, railAskContext{held: map[int]bool{2: true}})
	if got.OpenAskIDs != "2 3" || got.OpenUnheldAskIDs != "3" || got.CountPolicy != 1 {
		t.Fatalf("board holds: %+v", got)
	}
	row := railRow(railInput{Session: got}, true, time.Now())
	if row.OpenAskIDs != "2 3 4" || row.OpenUnheldAskIDs != "3 4" {
		t.Fatalf("row: %+v", row)
	}
	contains(t, "unheld rail row", renderNamed(t, "rrow", row), `data-asks="2 3 4" data-unheld-asks="3 4"`)
	contains(t, "unheld notification row", renderNamed(t, "r-notif-row", row), `data-asks="2 3 4" data-unheld-asks="3 4"`)
	// Every ask held still renders the attribute, empty, so clients never
	// fall back to raw data-asks.
	got = c.railOpenAsks(Session{Registration: Registration{ReplyID: "rail"}, OpenAskIDs: "2", CountPolicy: 0}, dir, railAskContext{held: map[int]bool{2: true}})
	contains(t, "all-held rail row", renderNamed(t, "rrow", railRow(railInput{Session: got}, true, time.Now())), `data-asks="2" data-unheld-asks=""`)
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

func TestRailOpenAsksPeriodicPartialRecovery(t *testing.T) {
	for _, kind := range []string{"held", "drained", "claimed"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Now()
			stats := &streamStats{}
			d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}, entryFiles: newEntryFiles(), workspaces: openWorkspaceStore(filepath.Join(t.TempDir(), "workspaces.json"))}
			project := "/rail-inbox-retry-test"
			if _, err := d.workspaces.add(project, false); err != nil {
				t.Fatal(err)
			}
			d.broker.after = func(time.Duration, func()) {}
			d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
			reg := Registration{ReplyID: "session", Project: project, Harness: "pi", HeartbeatAt: stampFor(now)}
			d.index.sessions[reg.ReplyID] = &indexEntry{session: Session{Registration: reg, Rev: 1, HasBoard: true, OpenAskIDs: "1", CountPolicy: 1}}
			d.index.publishRowsForTest()
			d.snapshots.files.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
			d.snapshots.load = func(string) (parsedSnapshot, error) {
				return parsedSnapshot{snap: wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: reg.LastSeen().UnixMilli(), HeartbeatMs: 3600000}, docOK: true}, nil
			}
			inbox := sessionInbox(d.dir, reg.ReplyID)
			name, _, err := wsinbox.Send(inbox, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "1", Answer: "ok"}}}, now)
			if err != nil {
				t.Fatal(err)
			}
			folder := inbox
			switch kind {
			case "drained":
				if _, err := wsinbox.Drain(inbox); err != nil {
					t.Fatal(err)
				}
				folder = wsinbox.DrainedDir(inbox)
			case "claimed":
				held, err := wsinbox.Held(inbox)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := wsinbox.ClaimInputs(inbox, held); err != nil {
					t.Fatal(err)
				}
				folder = wsinbox.ClaimDir(inbox)
			}
			path := filepath.Join(folder, name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, entries: d.entryFiles, now: func() time.Time { return now }}
			src := d.railSource(pages, "en", "")
			cache := newPageCache(d.broker, stats)
			cache.now = func() time.Time { return now }
			cache.wait = func(delay time.Duration) { now = now.Add(delay) }
			page := cache.acquire(src.key)
			defer cache.release(src.key, page)
			first, _ := cache.get(page, src, false)
			if !strings.Contains(string(first.regions[regionRail].HTML), `data-asks="1"`) || !d.railInputs.retryPending() {
				t.Fatal("partial render did not retain ask and retry state")
			}
			stableStamp, ok := pages.indexStamp()
			if !ok {
				t.Fatal("index stamp not valid")
			}
			if _, ok := src.stamp(refreshInputs{}); ok {
				t.Fatal("partial rail stamp became reusable")
			}
			at, rev := d.broker.current(), wsinbox.Revision(inbox)
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			now = now.Add(sseRefreshInterval)
			recovered, _ := cache.get(page, src, true)
			if d.broker.current() != at || wsinbox.Revision(inbox) != rev {
				t.Fatal("recovery required a wake or inbox mutation")
			}
			if current, ok := pages.indexStamp(); !ok || current != stableStamp {
				t.Fatal("index stamp changed during recovery")
			}
			if d.railInputs.retryPending() || strings.Contains(string(recovered.regions[regionRail].HTML), `data-asks="1"`) || strings.Contains(string(recovered.regions[regionRail].HTML), `class="qbn"`) {
				t.Fatal("periodic refresh did not recover partial inbox")
			}
			// Establish the successful stamp, then exercise ordinary refresh ticks.
			now = now.Add(sseRefreshInterval)
			cache.get(page, src, true)
			if !page.stampOK {
				t.Fatal("recovered stamp not reusable")
			}
			before := wsstate.FileIOCounters()["file_io_total"]
			for i := 0; i < 3; i++ {
				now = now.Add(sseRefreshInterval)
				cache.get(page, src, true)
			}
			if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
				t.Fatalf("warm periodic refresh file ops: %d", after-before)
			}
		})
	}
}

func TestRailAckOpenCount(t *testing.T) {
	dir := wsinbox.Dir(t.TempDir())
	s := Session{Registration: Registration{ReplyID: "rail"}, CountPolicy: 1, OpenAskIDs: "1", CountUnheldAcks: 3, OpenAckIDs: "2 3 4"}
	if _, _, err := wsinbox.Send(dir, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "2", Answer: "ok"}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := newEntryFiles().railOpenAsks(s, dir, railAskContext{held: map[int]bool{3: true}})
	if got.CountPolicy != 1 || got.OpenAskIDs != "1" || got.CountUnheldAcks != 1 || got.OpenAckIDs != "4" {
		t.Fatalf("filtered: %+v", got)
	}
	row := railRow(railInput{Session: got}, true, time.Now())
	if row.CountRailOpen() != 2 || row.Hover.OpenAsks != 2 || row.OpenAskIDs != "1 4" {
		t.Fatalf("row: %+v", row)
	}
	html := renderNamed(t, "rrow", row)
	contains(t, "rail acknowledgement badge", html, `data-asks="1 4"`, `class="qbn"`, `>×2</span>`)
	// Equal unheld and raw sets omit data-unheld-asks; clients fall back.
	if strings.Contains(html, `data-unheld-asks`) {
		t.Fatalf("unchanged unheld set rendered data-unheld-asks:\n%s", html)
	}
}
