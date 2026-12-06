package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestDashboardTopicRangeMemoDependencies(t *testing.T) {
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	q := wsdashboard.TopicRangeQuery{Before: true, Cursor: 1000, Limit: 7}
	writeTicket(t, f.root, "todo", "261206-feat-range", "Range")
	mustWrite(t, f.root, "shots/range.png", "image-one")
	f.update(t, `<wb:topic name="A" tickets="261206-feat-range"><wb:panel recap="plan">first ![image](shots/range.png)</wb:panel><wb:log>latest</wb:log></wb:topic>`)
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
