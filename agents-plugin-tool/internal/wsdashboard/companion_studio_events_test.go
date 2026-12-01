package wsdashboard

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionStudioSavedOrdersSnapshotAndPublishWithNotify(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["expr","happy",0.2]`))
	session := companionStudioBind(t, f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	hub := f.d.companionStudioHub("studio")
	seq, _, _ := hub.since(0)
	before := f.rev(t)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	// Hold the publication boundary. Saved must retain scanMu while blocked
	// here; Notify must not install a newer pack ahead of that publication.
	hub.mu.Lock()
	locked := true
	defer func() {
		if locked {
			hub.mu.Unlock()
		}
	}()
	saved := make(chan struct{})
	go func() { f.d.companionStudioSaved("studio", "hello", "put"); close(saved) }()
	waitHeld := func(mu *sync.Mutex, what string) {
		t.Helper()
		for mu.TryLock() {
			mu.Unlock()
			select {
			case <-ctx.Done():
				t.Fatalf("%s did not reach the blocked publication boundary: %v", what, ctx.Err())
			default:
				runtime.Gosched()
			}
		}
	}
	waitHeld(&f.d.companionPacks.scanMu, "PUT echo")
	agent := companionTestClipV2("hello", `["expr","happy",0.8]`)
	companionStudioWriteClip(t, f, "hello", agent)
	notified := make(chan error, 1)
	go func() { notified <- f.d.NotifyCompanionStudioFiles(session.ReplyID) }()
	waitHeld(&f.d.companionPacks.installMu, "agent scan")
	if got := f.d.companionPacks.active.Load().byID["studio"].info.Rev; got != before {
		t.Fatalf("Notify installed %s ahead of blocked PUT echo %s", got, before)
	}
	hub.mu.Unlock()
	locked = false
	select {
	case <-saved:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-notified:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, records, _ := hub.since(seq)
	if len(records) != 2 || records[0].seq+1 != records[1].seq {
		t.Fatalf("ordered PUT/agent records: %+v", records)
	}
	events := make([]companionStudioEvent, len(records))
	for i, rec := range records {
		if err := json.Unmarshal(rec.data, &events[i]); err != nil {
			t.Fatal(err)
		}
	}
	latest := f.rev(t)
	if events[0].Source != "put" || events[0].ETag != before || events[1].Source != "agent" || events[1].ETag != latest || latest == before || string(events[1].Clip) != agent {
		t.Fatalf("SSE revision order: %+v", events)
	}
	if w := f.author("PUT", companionTestClipV2Path("hello"), events[1].ETag, companionTestPutBody(agent, companionTestClipV2Entry("hello"))); w.Code != 200 {
		t.Fatalf("last SSE ETag must be usable for next PUT: %d %s", w.Code, w.Body)
	}
}
