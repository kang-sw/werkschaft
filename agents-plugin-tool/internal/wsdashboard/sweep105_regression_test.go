package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The fixture reads board existence from disk, independently of the pending
// index projection, as the production session source does.
type coldBoardSource struct {
	root  string
	reads map[string]int
}

func (s *coldBoardSource) ReadSession(reg Registration) (SessionData, bool, error) {
	s.reads[reg.ReplyID]++
	_, err := os.Stat(filepath.Join(s.root, reg.ReplyID))
	return SessionData{HasBoard: err == nil}, true, nil
}
func (s *coldBoardSource) QueryBoard(reg Registration, _ any) (string, bool, []string, error) {
	b, err := os.ReadFile(filepath.Join(s.root, reg.ReplyID))
	return string(b), err == nil, nil, err
}
func TestConvBoardHydratesOnlyRequestedColdSession(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	src := &coldBoardSource{root: t.TempDir(), reads: map[string]int{}}
	if err := os.WriteFile(filepath.Join(src.root, "boardcold"), []byte("topic: cold"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"boardcold", "emptycold", "othercold"} {
		register(t, dir, id, project, time.Now().Add(-time.Hour))
	}
	x := NewIndex(IndexOptions{Dir: dir, Source: src})
	t.Cleanup(x.Close)
	x.hydrationStep = func(_ string, stop <-chan struct{}) bool { <-stop; return false }
	x.Refresh()
	d := &Daemon{index: x, source: src}
	for range 2 {
		res, err := d.ConvBoard(context.Background(), ConvBoardRequest{SessionID: "boardcold"})
		if err != nil || res.Board != "topic: cold" || !res.HasBoard {
			t.Fatalf("peek=%+v err=%v", res, err)
		}
	}
	res, err := d.ConvBoard(context.Background(), ConvBoardRequest{SessionID: "emptycold"})
	if err != nil || res.HasBoard || res.Board != "" {
		t.Fatalf("empty=%+v err=%v", res, err)
	}
	if src.reads["boardcold"] != 1 || src.reads["emptycold"] != 1 || src.reads["othercold"] != 0 {
		t.Fatalf("reads=%v", src.reads)
	}
}

type coldMemoSource struct{ builds, reads int }

func (s *coldMemoSource) ReadSession(reg Registration) (SessionData, bool, error) {
	return s.ReadSessionSweep(reg, nil)
}
func (s *coldMemoSource) ReadSessionSweep(reg Registration, sweep *RefreshSweep) (SessionData, bool, error) {
	s.reads++
	sweep.MemoString("ticketBoard:"+reg.Project, func() string { s.builds++; return "tickets" })
	return SessionData{}, true, nil
}
func TestColdDrainSharesAndBoundsProjectMemo(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	src := &coldMemoSource{}
	for i := 0; i < 65; i++ {
		register(t, dir, fmt.Sprintf("cold%03d", i), project, time.Now().Add(-time.Hour))
	}
	x := NewIndex(IndexOptions{Dir: dir, Source: src})
	t.Cleanup(x.Close)
	x.Refresh()
	x.Settle()
	if src.reads != 65 || src.builds != 2 {
		t.Fatalf("reads=%d project scans=%d, want 65/2", src.reads, src.builds)
	}
	register(t, dir, "newcold", project, time.Now().Add(-time.Hour))
	x.mu.Lock()
	x.sessions["newcold"] = &indexEntry{pendingHydration: true}
	x.publishRowsForTest()
	x.mu.Unlock()
	x.startHydration([]string{"newcold"})
	x.Settle()
	if src.builds != 3 {
		t.Fatalf("independent drain reused stale memo: %d", src.builds)
	}
}
