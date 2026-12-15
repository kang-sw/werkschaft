//go:build timing

package wsagent

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestCollectionTimeoutUsesRealSealedWindow(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 1)
	m := collectionKey(g, "first-key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	hold.FinishPost()
	collectionKey(g, "pending")
	time.Sleep(1100 * time.Millisecond)
	select {
	case <-sub.Hard():
		t.Fatal("unexpected collection wake")
	default:
	}
	if !hold.Held() || !g.deadline.IsZero() {
		t.Fatal("collection expired during enrollment")
	}
	sealed := time.Now()
	g.seal()
	if !hold.Held() {
		t.Fatal("collection released at seal")
	}
	select {
	case <-sub.Hard():
		t.Fatal("unexpected collection wake")
	default:
	}
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case <-sub.Hard():
		if time.Since(sealed) < time.Second || hold.Held() {
			t.Fatal("early expiry or mail still held")
		}
	case <-timer.C:
		t.Fatal("sealed timeout did not wake parent")
	}
}
