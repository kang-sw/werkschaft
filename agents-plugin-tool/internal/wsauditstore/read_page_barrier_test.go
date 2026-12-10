package wsauditstore

import (
	"context"
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Hold the real writer at its dispatch boundary, then dispatch the barrier
// submitted by public ReadPage while retention is pending. Inspect before the
// writer's batch-end retention can obscure which barrier serviced the pressure.
func TestReadPagePendingRetentionPublicBarrier(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	entered, writerDone, readDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	dispatch := make(chan job, 1)
	observed := make(chan error, 1)
	if err := s.control(job{kind: jobReadHistory, fn: func() {
		defer close(writerDone)
		close(entered)
		j, ok := <-dispatch
		if !ok {
			return
		}
		s.retentionStall = nil
		s.retentionPending = true
		start := s.retentionPasses.Load()
		s.handle(j)
		if s.retentionPasses.Load() != start || !s.retentionPending {
			observed <- fmt.Errorf("ReadPage barrier serviced pending retention")
		} else {
			observed <- nil
		}
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(dispatch); wstestutil.WaitSignal(t, "writer released", writerDone) })
	wstestutil.WaitSignal(t, "writer dispatch held", entered)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer close(readDone)
		page, err := s.ReadPage(ctx, "parked", EventReadQuery{EventID: "ev-14", MaxRecords: 1})
		if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ev-14" {
			t.Errorf("ReadPage events=%v err=%v", page.Events, err)
		}
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "reader joined", readDone) })
	var barrier job
	wstestutil.Wait(t, "public read barrier queued", func() (bool, string) {
		s.qmu.Lock()
		defer s.qmu.Unlock()
		if len(s.queue) == 0 {
			return false, "queue empty"
		}
		barrier = s.queue[0]
		s.queue = s.queue[1:]
		return true, ""
	})
	dispatch <- barrier
	wstestutil.WaitSignal(t, "writer dispatched read barrier", writerDone)
	if err := <-observed; err != nil {
		t.Error(err)
	}
	wstestutil.WaitSignal(t, "ReadPage completed", readDone)
}
